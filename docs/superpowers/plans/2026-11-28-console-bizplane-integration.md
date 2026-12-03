# Console↔bizplane Integration (Pipeline page real data) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Rewire the fusion-console Pipeline page from demo config to the real bizplane M0 control plane over UDS, keeping the prototype GUI visually identical. Lead intake (with attachments), gate approvals, project transitions become real.

**Architecture:** Console Go server gains a UDS JSON-RPC client (`pipelineclient.go`) + thin proxy handlers (`pipelinehandlers.go`) that ADAPT bizplane RPC results into the prototype's `PipelineConfig` JSON shape, so the 712-line `PipelinePage.tsx` renders unchanged with only its data calls swapped. Frontend keeps demo fallback when bizplane is offline (badge shows 离线).

**Tech Stack:** Go 1.22+ (net/http mux, UDS), React/TypeScript + bun, modernc-free (no new deps).

**Spec:** external workspace file (not in this repo) — `<fusion workspace>/business/docs/plans/2026-11-27-business-delivery-pipeline-design.md` §18 M0 ("console proxy + Pipeline page rewiring to real API (mock state removed), lead form + upload intake"). The successor public spec is `docs/superpowers/specs/` in github.com/dahai80/factory-ai.

**Recon sheets (implementers MUST read the ones their task names):**
- `~/.claude`-scratch recon sheets from the original planning run (`.superpowers/plan2/bizplane-rpc-sheet.md`, `console-survey.md`) are session artifacts and were not committed; the authoritative RPC contract is now the factory-ai repository's README (36 methods, wire framing, error semantics) at github.com/dahai80/factory-ai — read that instead.

## Global Constraints

- GUI pixel-identical: ZERO JSX/className changes in `web/src/pipeline/PipelinePage.tsx`. Only data-source calls and the five action functions change. All `*Meta` label/class maps, layout, mode/tab/selection machinery untouched.
- Error code on the wire is a JSON NUMBER (bizplane `-32000` business errors are normal); console's existing `rpcError.Code string` (harness) is a DIFFERENT type — the new client decodes numeric codes.
- bizplane params decode with `DisallowUnknownFields` — console client sends only documented fields.
- `approval.decide` takes the int64 rowid from `approval.request`'s result, never a string ref.
- Every `/api/pipeline/*` route is `s.auth.Require(...)`-wrapped; registered before the SPA fallback (`server.go:248`).
- No new Go module dependencies. No secrets in config.json.
- Comments/logs/CI English-only; README.md (EN) + README_CN.md (CN) updated together.
- Any `web/src/**` change requires `make web` BEFORE `go build` (embed constraint, Makefile:3-9).
- No push / no PR without explicit user approval. All commits end `Co-Authored-By: Claude Code <noreply@anthropic.com>`.

## Rulings (controller decisions, binding unless user overrides)

1. **Sources panel is read-only.** M0 bizplane has no source-registration RPC (config is files on disk read at startup). Add/remove buttons keep their GUI position but show an honest notice (「M2 开放运行时注册 — 需 adapter 探针」). Cost: source add/remove not demoable until M2.
2. **Offline mode = demo fallback.** When the bizplane socket is unreachable, `GET /api/pipeline/state` returns `{source:"offline"}` and the frontend falls back to `demoConfig` with badge 离线 — GUI never breaks. Cost: stale-looking demo data when service is down; badge disambiguates.
3. **Gate actions auto-resolve reviewers.** `human+review`/`review` gates: console picks the first team.yaml worker whose `model_family` differs from the stage producer's family (deployed config: `valid`(kimi)). No reviewer picker in GUI (prototype has none). Cost: reviewer choice not manual until M1.
4. **Human-gate approve = one atomic handler call**: `approval.request` → `approval.decide(approve)` → `project.transition(next)`. Any step failing returns the bizplane error string; transition failure marks run `blocked` (recoverable by re-approve). Cost: no two-step approval review in UI (approval.list still records everything).
5. **`subject_hash` computed by console** = lowercase hex sha256 of the artifact file bytes. Path resolution: lead-scope `~/.fusion/business/leads/<lead-id>/<name>` for screen-accept; project-scope `~/fusion/business/ai-XXXX/docs/<artifact>` for award. Config root from `~/fusion/business` default, overridable `FUSION_BUSINESS_CONFIG_ROOT`. Cost: console must read bizplane's tree; acceptable same-host.
6. **Task docs shown as declared-only.** No artifact-list RPC exists in M0; task board renders each stage's declared outputs (from pipeline.yaml) as 未产出. Live doc states arrive M1 (reviewed_hash gap already ledgered in M0). Cost: doc states static; gates/leads/projects are real.
7. **Lead ops on bare leads:** only 立项 (`project.create`). Reject/lose buttons on a lead with no project surface the bizplane error via the existing notice strip (fail visible). Cost: none — honest reflection of M0 lead states (`intake` only).
8. **Prototype's leadState enum stays visual**: real M0 leads are all `intake`; UI maps `status:"intake"` → `intake`. Screening/quoting states appear when bizplane M1 adds them.

## Route map (console HTTP ↔ bizplane RPC)

| Console route | bizplane RPC | Purpose |
|---|---|---|
| `GET /api/pipeline/state` | `config.get` + `readiness.status` + `lead.list` + `project.list` + `audit.query` | Aggregated snapshot, adapter → PipelineConfig shape |
| `POST /api/pipeline/lead` | `lead.create` | Lead intake incl. text attachments (idempotent on source+external_ref) |
| `POST /api/pipeline/lead/{id}/op` | `project.create` (`op:"project"`) | 立项 |
| `POST /api/pipeline/task/{id}/gate` | `approval.request`+`approval.decide`+`project.transition` / `review.submit`+… | Gate approve/reject per type |
| `GET /api/pipeline/project/{id}/audit` | `audit.query` (entity_id filter) | Project detail event trail (task detail pane) |

`run.dispatch`/`outbound.send` are `-32000 "not implemented until M1"` — never called by console in this plan.

---

### Task 1: bizplane UDS client + config section

**Files:**
- Create: `internal/server/pipelineclient.go`
- Modify: `internal/config/config.go` (add `BizplaneConfig` + defaults merge)
- Test: `internal/server/pipelineclient_test.go`

**Interfaces:**
- Consumes: nothing new (stdlib net/net-json).
- Produces:
  - `type BizplaneConfig struct { Enabled bool; SocketPath string }` with json tag `"bizplane"`; defaults: Enabled true when section present, SocketPath default `~/.fusion/business/bizplane.sock`; absent section = Enabled false (opt-in, mirrors AgentStudioConfig idiom).
  - `func bizplaneSocketPath(cfg *config.Config) string` — env `FUSION_BIZPLANE_SOCKET` first, then cfg, then default.
  - `type bizplaneClient struct { mu sync.Mutex; cfg *config.Config }` on Server as field `bizplane *bizplaneClient`.
  - `(c) call(method string, params any, result any) error` — per-call `net.DialTimeout("unix", path, 3s)`, 10s deadline, newline JSON-RPC 2.0, NO `_auth` injection (bizplane has none).
  - `type pipelineRPCError struct { Code int; Message string }` — decoded from numeric `error.code`; `Error()` returns `"bizplane rpc <method>: code <n>: <msg>"`.
  - Typed wrappers used by Task 2: `configGet() (map[string]any, error)`, `readinessStatus()`, `leadList()`, `projectList()`, `leadCreate(...)`, `projectCreate(leadID)`, `projectTransition(projectID, toState, reason)`, `approvalRequest(subjectType, subjectHash, action) (int64, error)`, `approvalDecide(id int64, decision string)`, `reviewSubmit(projectID, stage, artifact, verdict, reviewer string)`, `auditQuery(entity, entityID string, afterSeq int64, limit int)`.

**Steps:**
- [ ] Write failing test: fake UDS listener (tmpdir socket) answering scripted newline JSON-RPC lines; assert numeric error decode (`-32000` → `pipelineRPCError`), result decode into typed structs, unknown-field params NOT sent, dial failure error.
- [ ] Run `go test ./internal/server/ -run TestBizplaneClient -v` → FAIL (undefined).
- [ ] Implement client + config section (config defaults merge via the `bytes.Contains` idiom at config.go:466-476).
- [ ] Tests pass; `go vet ./...`, `gofmt -l .` clean; commit `feat(server): bizplane UDS client + config section`.

### Task 2: proxy handlers + PipelineConfig adapter

**Files:**
- Create: `internal/server/pipelinehandlers.go`
- Modify: `internal/server/server.go` (Server field + 5 routes before SPA fallback)
- Test: `internal/server/pipelinehandlers_test.go`

**Interfaces:**
- Consumes: Task 1 client wrappers; recon sheets for exact shapes.
- Produces (HTTP):
  - `GET /api/pipeline/state` → `{"source":"api","config":<PipelineConfig-shaped JSON>}` or `{"source":"offline"}` (dial failure, HTTP 200). Adapter maps:
    - `config.get` (PascalCase keys!) `Pipeline.Stages[]` → `stages[]` `{id, name, role, docs: inputs+outputs merged (declared), gate per Gates[] binding, desc}`; `Sources{}` → `sources[]` `{id, kind}` (read-only); team workers → role labels.
    - `readiness.status items[]` → `setup[]` `{id:"P1".."P4", name, status: pass→done/fail→fail, detail}` (P1/P2/P3/P4 map to prototype's P1 需求源配置/P2 工程脚手架/P3 团队绑定/P4 外发通道 order).
    - `lead.list[]` → `leads[]` `{id, source, external_ref, title, state:"intake", created_at}`.
    - `project.list[]` + `audit.query(entity:"project")` event trail → `tasks[]` `{id: code, name: code, state: running|gated|approval|done|rejected, stage: currentStageId, docs: declared outputs}`. State derivation: last `stage.started` without `stage.completed` → running; `gate.failed` after start → gated; terminal `project.rejected`/`lost_bid` → rejected; `project.archived` → done. Active project in a stage whose stage binding has a human gate → `approval` when a pending approval exists for it in `approval.list`.
  - `POST /api/pipeline/lead` body `{source, external_ref, title, raw, attachments map[string]string}` → `lead.create`; returns bizplane result verbatim (`{id, created, status}`); errors → 502 `{"error": "<bizplane message>"}`.
  - `POST /api/pipeline/lead/{id}/op` body `{op:"project"}` → `project.create(lead_id)`; op reject/lose without project → 400 with honest message (Ruling 7).
  - `POST /api/pipeline/task/{id}/gate` body `{action:"approve"|"reject"|"review", artifact?, verdict?}` → Ruling 3/4 flow; returns `{ok, notice}` or 502 with gate reason string.
  - `GET /api/pipeline/project/{id}/audit` → `audit.query` entity_id passthrough.

**Steps:**
- [ ] Write failing httptest: fake bizplane UDS daemon scripted per test; assert state aggregation shapes (PascalCase→snake mapping, stage state derivation from events), offline path, lead submit passthrough, gate approve sequence (assert request order: approval.request → approval.decide → project.transition).
- [ ] Implement handlers + adapter + route registration (Server gets `bizplane` field initialized in `New()` when cfg enabled; handlers check Enabled/offline first).
- [ ] Tests pass; vet/gofmt clean; commit `feat(server): pipeline proxy handlers + PipelineConfig adapter`.

### Task 3: frontend data swap (GUI unchanged)

**Files:**
- Modify: `web/src/api.ts` (add endpoint one-liners + types)
- Modify: `web/src/pipeline/config.ts` (only `loadPipelineConfig()` body)
- Modify: `web/src/pipeline/PipelinePage.tsx` (only the five touchpoints + source badge value)
- Test: manual + `bun run build` type-check

**Interfaces:**
- Consumes: Task 2 HTTP shapes.
- Produces: `api.pipelineState()`, `api.pipelineLeadSubmit(body)`, `api.pipelineLeadOp(id, op)`, `api.pipelineGate(projectId, body)`, `api.pipelineProjectAudit(id)` on the `api` object.

**Steps:**
- [ ] `loadPipelineConfig()`: call `api.pipelineState()`; `source:"api"` → return `{config, source:"api"}`; `source:"offline"` or fetch error → `demoConfig` + `source:"offline"` (badge shows 离线; third value allowed by Ruling 2).
- [ ] Rewire exactly: `act()` → `api.pipelineGate` + refetch state; `submitLead()` → `api.pipelineLeadSubmit` (drop client-side `LD-` id; use bizplane id) + refetch; `advanceLead()` → `api.pipelineLeadOp` + refetch; `toggleSetup()` → refetch state (probes are server-computed now); `SourceManagerPanel.submit/remove` → notice only (Ruling 1); P1 onChange probe override removed (server truth).
- [ ] ALL JSX/className/*Meta untouched. `bun run build` clean (type-check).
- [ ] `make web && make build`; restart console (user-approved restart window); verify in browser at :11480 Pipeline tab: badge 原型→API, real leads visible, demo fallback by stopping bizplane.
- [ ] Commit `feat(web): pipeline page wired to bizplane control plane`.

### Task 4: docs + acceptance e2e

**Files:**
- Modify: `README.md`, `README_CN.md`, `CLAUDE.md` (bizplane integration section: env var, config section, degraded mode, route table)
- Test: real-service acceptance run

**Steps:**
- [ ] README/README_CN/CLAUDE.md updates (English/Chinese respectively).
- [ ] Acceptance script: with real bizplane running, via curl: login → `GET /api/pipeline/state` (real data) → `POST /api/pipeline/lead` → `lead/{id}/op project` → gate approve → state shows new task → cleanup test lead/project via bizplane RPC (or leave one demo project — user decides).
- [ ] Full `make test` green; commit `docs: bizplane integration`.

### Task 5: final whole-branch review

- [ ] `bash scripts/review-package` (superpowers SDD) over branch diff; dispatch reviewer (capable model); one fix wave if findings; re-review; report to user. NO push/PR.

## Review Focus

1. **PascalCase trap**: `config.get` returns Go field names (`ModelFamily`, `CLI`, `Gates[].ID`) — adapter mapping must not assume yaml snake_case. Test pins it.
2. **Numeric vs string error codes**: new client must decode `error.code` as JSON number; grep no reuse of harness `rpcError`.
3. **Unknown params = -32602**: every console→bizplane call sends only sheet-documented fields (e.g. `lead.create` has no `status` field).
4. **Gate approve ordering**: approval.request → decide → transition must be sequential (decide needs rowid; transition needs approval committed); a failed transition after successful approval must NOT be silently swallowed (run is `blocked`, error surfaces).
5. **Offline honesty**: offline fallback MUST carry `source:"offline"` end-to-end so the badge never shows API for demo data.
