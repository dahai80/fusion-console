# Freelancer End-to-End Business Pipeline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Complete the Freelancer business pipeline end to end: real bid submission after per-project human approval, award detection from real evidence, fusion-code Builder execution, Acceptor verification, and human-confirmed external delivery — all outputs organized in per-project work directories under `~/fusion/business`.

**Architecture:** Go server owns the state machine and all external calls: a new `internal/server/freelancerapi` package is the single Freelancer HTTP adapter; new handler files (`businessprojects.go`, `businessbids.go`, `businessbuilder.go`, `businessdelivery.go`) extend `teambusiness.go`. Builder runs through the existing `internal/agent` Adapter registry (`s.agents["fusion-code"]`). Acceptor is a deterministic Python script in the existing `scripts/freelancer_*.py` family. The React workbench (`web/src/team/`) gets real stage counts and per-stage actions. Stage truth for post-bid stages lives in each project's `project.json`; pre-bid stages keep the existing artifact-derivation logic.

**Tech Stack:** Go (net/http, modernc-free — stdlib + existing deps), Python 3 (stdlib, existing script family), React + TypeScript + Tailwind v4, Bun test for frontend, `go test` for backend.

**Spec:** `docs/superpowers/specs/2026-12-23-freelancer-end-to-end-design.md`

## Global Constraints

- No git commits, pushes, PRs, or releases for this feature — implementation stays uncommitted on the local branch (user constraint, 2026-12-22, reaffirmed 2026-12-23). Commit steps in this plan are replaced by "verify working tree state" steps.
- Every bid requires explicit per-project human approval; every delivery requires Acceptor pass + explicit human confirmation. No scheduled/auto bidding exists.
- Payments, employer negotiation chat (beyond bid + delivery messages), and any mailbox mutation are forbidden.
- Freelancer token resolves from `FREELANCER_OAUTH_TOKEN` env then the existing keychain entry; never logged, never persisted, never written into any project file.
- Comments, logs, error messages, event payloads: English only. Role document outputs are bilingual (`.zh.md` + `.en.md` pairs) per spec.
- Go: gofmt tabs, fail-visible mutations (502 with the real error, never an offline envelope). Frontend: zinc neutrals + indigo accent, lucide-react icons only, dark mode support, `t()` i18n entries for every new user-facing string (en.ts required; zh.ts exact-match when source isn't already the right Chinese).
- TDD: every task writes the failing test first and observes RED before implementation.
- 4-space multiples indentation in Python/TS; gofmt in Go. No docstrings. Logging in every new module.
- Existing reviewer semantics unchanged: reject terminal, rework only from quote_drafted.

## Review Focus

- A bid submitted without the approval payload present for that exact canonical id — pinned by Task 4 test `TestBidSubmitRequiresPerProjectApproval`.
- Award inferred from anything but a real API award status or matching freelancer.com award email — pinned by Task 5 test `TestAwardCheckRequiresAwardedStatus`.
- Delivery button enabled without an Acceptor pass report — pinned by Task 7 test `TestDeliveryConfirmRequiresAcceptorPass`.
- Credentials leaking into receipts, events.jsonl, logs, or project files — pinned by Task 2 test `TestEventsAndReceiptsContainNoToken`.
- Stage counts showing zeros while artifacts exist (the original sin) — pinned by Task 9 frontend tests asserting real counts for builder/acceptor stages.

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/server/freelancerapi/client.go` | Freelancer HTTP adapter: token resolution, bid submit, bid status, project read, message send. The only outbound Freelancer caller. |
| `internal/server/businessprojects.go` | Project workdir manager: naming, creation, role subdirs, vNNN versions, project.json stage store, events.jsonl audit, legacy migration. |
| `internal/server/businessbids.go` | Bid approval/submit + award-check handlers. |
| `internal/server/businessbuilder.go` | Builder run/status/rework handlers via the fusion-code adapter. |
| `internal/server/businessdelivery.go` | Acceptor run, delivery package build, delivery confirm, employer acceptance/close handlers. |
| `internal/server/teambusiness.go` (modify) | Stage vocabulary extension, `businessLeadStageFor` reads project.json first, lead payload carries new stage fields. |
| `scripts/freelancer_acceptor.py` | Deterministic acceptance checker + bilingual report. |
| `web/src/team/business.ts` | New types + API functions. |
| `web/src/team/BusinessWorkbench.tsx` | Real counts, per-stage actions, bid/award/builder/acceptor/delivery UI. |
| `web/src/locales/{zh,en}.ts` | New i18n entries. |

State machine stages (full vocabulary): `scouted, analyzed, quote_drafted, bid_submitted, awarded, building, builder_done, accepted, delivered, closed, rejected`.

---

### Task 1: Project workdir manager (`businessprojects.go`)

**Files:**
- Create: `internal/server/businessprojects.go`
- Test: `internal/server/businessprojects_test.go`

**Interfaces:**
- Consumes: `s.cfg.Server.DataDir` (existing Server field); canonical-id validation from `teambusiness.go` (`businessCanonicalIdentity`).
- Produces:
  - `func projectDirName(canonicalID, title string) string` — `freelancer_<id>_<slug>` / `freelancer_email_<safe>_<slug>`; slug = lowercase alnum+dash, max 40 chars, trimmed dashes.
  - `func projectRoot(baseDir string) string` — `<baseDir>/projects`.
  - `func (s *Server) ensureBusinessProject(canonicalID, title string) (string, error)` — creates `<root>/<name>/` with `scout/ analyst/ bidder/ bid/ award/ builder/ acceptor/ delivery/` subdirs + `project.json` + empty `events.jsonl`, idempotent, returns dir. Rejects symlinked or existing non-project dir (fail closed).
  - `type businessProjectState struct { CanonicalID, Stage, DirName string; UpdatedAt string }` stored as `project.json` (`{"canonical_id":..., "stage":..., "dir_name":..., "updated_at":...}`).
  - `func (s *Server) readBusinessProjectStage(canonicalID string) (string, bool, error)` — stage from `project.json`; `(stage, found, err)`.
  - `func (s *Server) setBusinessProjectStage(canonicalID, dir, stage string) error` — atomic write (temp + rename), appends `{"ts":..., "action":"stage", "from":..., "to":..., "actor":"console"}` to `events.jsonl`.
  - `func (s *Server) appendBusinessEvent(dir, action string, payload map[string]any) error` — one JSON line per event, includes actor + ts; redacts any key whose name matches `(?i)token|auth|key|password|cookie` by dropping the value.

- [ ] **Step 1: Write failing tests** in `businessprojects_test.go`: dir naming for API id (`freelancer:40877696`, `Scan-to-Word Exact!` → `freelancer_40877696_scan-to-word-exact`), email id, slug length cap; ensure idempotent (second call no error, same dir); stage round-trip via project.json; events.jsonl redaction (`{"oauth_token":"x"}` dropped, `{"bid_id":123}` kept); symlinked target dir refused.
- [ ] **Step 2: Run** `go test ./internal/server -run TestBusinessProject -count=1` — Expected: FAIL, functions undefined.
- [ ] **Step 3: Implement** the functions above.
- [ ] **Step 4: Run** again — Expected: PASS. Then `go test ./internal/server -count=1` — Expected: all PASS.
- [ ] **Step 5: Verify working tree only added the two new files** (`git status --porcelain internal/server | grep -c businessprojects` == 2). No commit (local-only).

### Task 2: Freelancer HTTP adapter (`internal/server/freelancerapi`)

**Files:**
- Create: `internal/server/freelancerapi/client.go`
- Test: `internal/server/freelancerapi/client_test.go`

**Interfaces:**
- Produces:
  - `type Client struct { HTTP *http.Client; BaseURL string; Token string; Log *log.Logger }`
  - `func ResolveToken(toupper func(string) (string, error)) string` — env `FREELANCER_OAUTH_TOKEN` first, then keychain `security find-generic-password -s freelancer -w` via the injected runner; empty on failure.
  - `func (c *Client) SubmitBid(ctx, req BidRequest) (BidReceipt, error)` — `POST {BaseURL}/api/projects/0.1/bids/` form fields `project_id, bid_amount, period, milestone, description`; `BidRequest{ProjectID int64, Amount float64, PeriodDays int, Description string}`; `BidReceipt{BidID int64, Status, Raw json.RawMessage}`; auth header `Bearer <token>`; non-200 → error containing status code + truncated body (no token).
  - `func (c *Client) BidStatus(ctx, bidID int64) (BidReceipt, error)` — `GET /api/projects/0.1/bids/{id}/`.
  - `func (c *Client) SendMessage(ctx, projectID int64, body string) (MessageReceipt, error)` — `POST /api/projects/0.1/messages/`.
  - Bounded timeout: HTTP client `Timeout: 30s`; no retries on POST (writes are not idempotent); no retry logic at all in v1.
- [ ] **Step 1: Write failing tests** with `httptest.Server`: SubmitBid sends form fields + bearer header, parses `{"result":{"id":...,"status":"active"}}`; non-200 returns error with status, and error string does NOT contain the token; BidStatus parses awarded status `{"result":{"status":"awarded"}}`; ResolveToken prefers env over keychain runner.
- [ ] **Step 2: Run** `go test ./internal/server/freelancerapi -count=1` — Expected: FAIL.
- [ ] **Step 3: Implement** `client.go`.
- [ ] **Step 4: Run** — Expected: PASS.
- [ ] **Step 5: Verify** tree state; no commit.

### Task 3: Stage vocabulary + legacy stage override (`teambusiness.go`)

**Files:**
- Modify: `internal/server/teambusiness.go` (`businessLeadStageFor` at line 1144, lead payload assembly)
- Test: `internal/server/teambusiness_stage_test.go`

**Interfaces:**
- Consumes: Task 1 `readBusinessProjectStage`.
- Produces: `businessLeadStageFor` returns project.json stage when found (post-bid truth), else falls back to existing tombstone/quote/analysis derivation. Allowed stage set constant: `var businessStages = []string{"scouted","analyzed","quote_drafted","bid_submitted","awarded","building","builder_done","accepted","delivered","closed","rejected"}`. Lead JSON gains `"project_dir"` (dir name when workdir exists, else `""`).
- [ ] **Step 1: Failing test**: lead with project.json stage `bid_submitted` and no analysis/quote artifacts → stage `bid_submitted`; lead without project dir → unchanged legacy derivation; lead payload includes `project_dir` for a created project.
- [ ] **Step 2: Run** `go test ./internal/server -run TestBusinessLeadStage -count=1` — Expected: FAIL.
- [ ] **Step 3: Implement**.
- [ ] **Step 4: Run** full `go test ./internal/server -count=1` — Expected: all PASS (existing stage tests unaffected).
- [ ] **Step 5: Verify** tree; no commit.

### Task 4: Bid approval + submit route (`businessbids.go`)

**Files:**
- Create: `internal/server/businessbids.go`
- Modify: `internal/server/server.go` — route `POST /api/team/business/bid`, `POST /api/team/business/bid/award-check` (registered beside lines 256-260)
- Test: `internal/server/businessbids_test.go`

**Interfaces:**
- Consumes: Task 1 (ensureBusinessProject, setBusinessProjectStage, appendBusinessEvent), Task 2 (`freelancerapi.Client`).
- Produces:
  - Request `{"canonical_id", "approved": true, "approved_by", "amount" > 0, "duration_days" > 0, "pitch"}`. `approved` must be literally true; missing/false → 400 `approval_required`. Pitch = English bid text (external-facing).
  - Handler `func (s *Server) handleTeamBusinessBid(w, r)`: validates + locks per-lead (`s.businessLeadLockFor(id)` pattern from teambusiness.go), requires lead stage `quote_drafted`, ensures workdir, writes `bidder/` untouched, calls `SubmitBid`, stores `bid/receipt.json` + `bid/pitch.txt`, stage → `bid_submitted`, event `bid_submitted` with bid_id. Fail: 502 `{"error": <freelancer message>}`, no stage change, event `bid_failed`.
  - `func (s *Server) handleTeamBusinessAwardCheck(w, r)`: body `{"canonical_id"}`; requires stage `bid_submitted`; reads bid receipt for bid_id, calls `BidStatus`; status `awarded` → stage `awarded`, evidence `award/api_receipt.json`, event `awarded`; status anything else → 200 `{"stage":"bid_submitted","bid_status":"<status>"}` with event `award_check`; API error → 502.
  - Test seam: `var newFreelancerClient = func(s *Server) (*freelancerapi.Client, error)` — tests inject a client pointed at httptest.
- [ ] **Step 1: Failing tests**: missing approved → 400 `approval_required`; wrong stage → 409; happy path on httptest → receipt.json exists, project.json stage `bid_submitted`, events contain `bid_submitted` and NO token substring; SubmitBid transport error → 502 + stage still `quote_drafted`; award check with `awarded` → stage `awarded` + evidence file; award check with `active` → stage unchanged, 200.
- [ ] **Step 2: Run** `go test ./internal/server -run TestBusinessBid -count=1` — Expected: FAIL.
- [ ] **Step 3: Implement** handlers + route registration.
- [ ] **Step 4: Run** — Expected: PASS; then full server suite — Expected: PASS.
- [ ] **Step 5: Verify** tree; no commit.

### Task 5: Builder execution (`businessbuilder.go`)

**Files:**
- Create: `internal/server/businessbuilder.go`
- Modify: `internal/server/server.go` — `POST /api/team/business/builder/run`, `POST /api/team/business/builder/rework`
- Test: `internal/server/businessbuilder_test.go`

**Interfaces:**
- Consumes: `s.agents["fusion-code"]` (existing `map[string]agent.Adapter`), `agent.RunOpts` (Workdir, Task, Env, Timeout, MaxBudgetUSD), Task 1/4 state helpers.
- Produces:
  - `func (s *Server) handleTeamBusinessBuilderRun(w, r)`: body `{"canonical_id"}`; stage must be `awarded` or `builder_done` (re-run = new version); ensures workdir; creates `builder/v<N>/`; task text = requirement + analysis summary + quote scope + bilingual-output contract (instructs `.zh.md`/`.en.md` deliverables + `deliverables.json`); `RunOpts{Workdir: <version dir>, Managed: nil (unmanaged by default), Timeout: s dispatch timeout, Env: fusionCode provider env}`; drains event channel to a `builder/v<N>/run.log` until done/error; on done requires `deliverables.json` exists in version dir (else status `builder_incomplete` with error, stage unchanged); success → stage `builder_done`, event `builder_done` with version dir.
  - `func (s *Server) handleTeamBusinessBuilderRework(w, r)`: body `{"canonical_id", "reason"}`; stage `builder_done` → `building` + event `builder_rework`.
  - Runs execute synchronously within the request context (same pattern as cowork run dispatch); client disconnect cancels via ctx — event `builder_cancelled`, stage stays `awarded`/`building`.
  - Test seam: `var builderAdapterFor = func(s *Server) (agent.Adapter, error)` — tests inject a fake adapter emitting result+done events and pre-writing `deliverables.json`.
- [ ] **Step 1: Failing tests**: wrong stage → 409; fake adapter success → run.log exists, deliverables.json present, stage `builder_done`, event recorded; adapter without deliverables.json → 200 `{"status":"builder_incomplete"}` + stage unchanged; rework without reason → 400; rework happy path → stage `building` + version event.
- [ ] **Step 2: Run** `go test ./internal/server -run TestBusinessBuilder -count=1` — Expected: FAIL.
- [ ] **Step 3: Implement**.
- [ ] **Step 4: Run** full suite — Expected: PASS.
- [ ] **Step 5: Verify** tree; no commit.

### Task 6: Acceptor script (`scripts/freelancer_acceptor.py`)

**Files:**
- Create: `scripts/freelancer_acceptor.py`
- Test: `scripts/test_freelancer_acceptor.py`

**Interfaces:**
- Consumes: existing script conventions (`freelancer_bidder.py` argparse/output style, `FUSION_CONSOLE_DIR` env).
- Produces: CLI `freelancer_acceptor.py --project-dir <dir> [--code-project]` → writes `acceptor/v<N>/report.json` + `report.zh.md` + `report.en.md`, prints JSON `{"status":"pass"|"fail","report":<path>,"checks":[{name,ok,detail}]}`. Checks: (a) latest `builder/v*/deliverables.json` exists + parses; (b) every declared deliverable file exists in the version dir; (c) `summary.zh.md` and `summary.en.md` exist (bilingual contract); (d) run.log contains no `FATAL` lines; (e) package integrity = all deliverables non-empty. `--light` mode (non-code work): checks a, b (existence only), c, e. Exit 0 on pass, 2 on fail.
- [ ] **Step 1: Failing tests** (fake project dir fixtures): pass path with complete deliverables; fail when deliverable file missing; fail when `summary.en.md` missing; light mode skips build checks; version dir selection picks highest vNNN.
- [ ] **Step 2: Run** `python3 -m unittest scripts.test_freelancer_acceptor -v` — Expected: FAIL.
- [ ] **Step 3: Implement** script (logging via print to stderr `acceptor: ...`, English).
- [ ] **Step 4: Run** — Expected: PASS; plus existing `python3 -m unittest discover -s scripts -p 'test_*.py'` — Expected: all PASS.
- [ ] **Step 5: Verify** tree; no commit.

### Task 7: Acceptor + delivery + close routes (`businessdelivery.go`)

**Files:**
- Create: `internal/server/businessdelivery.go`
- Modify: `internal/server/server.go` — `POST /api/team/business/acceptor/run`, `POST /api/team/business/delivery/build`, `POST /api/team/business/delivery/confirm`, `POST /api/team/business/close`
- Test: `internal/server/businessdelivery_test.go`

**Interfaces:**
- Consumes: Task 5 builder output layout, Task 6 script via `runBusinessScript`, Task 2 `SendMessage`, Task 1 state helpers.
- Produces:
  - `handleTeamBusinessAcceptorRun`: body `{"canonical_id", "light": bool}`; stage must be `builder_done`; runs acceptor script; pass → stage `accepted` + event; fail → 200 `{"status":"fail","checks":[...]}`, stage stays `builder_done` (fail visible, not an error status).
  - `handleTeamBusinessDeliveryBuild`: stage `accepted`; zips latest builder version dir deliverables + acceptor report into `delivery/v<N>/package.zip`; 200 with package path; no external call.
  - `handleTeamBusinessDeliveryConfirm`: stage `accepted`; body `{"canonical_id", "confirmed": true, "message"}` — `confirmed` must be true (400 `confirm_required` otherwise, mirroring disband pattern); calls `SendMessage(projectID, message)`; stores `delivery/v<N>/receipt.json`; stage → `delivered`; Send error → 502 + event `delivery_failed`, stage unchanged.
  - `handleTeamBusinessClose`: stage `delivered`; body `{"canonical_id", "outcome": "employer_accepted"|"manual", "reason"}`; manual close requires reason; stage → `closed` (terminal); event recorded.
- [ ] **Step 1: Failing tests**: acceptor on wrong stage → 409; acceptor fail keeps stage + returns checks; delivery confirm without `confirmed:true` → 400 `confirm_required` and NO SendMessage; confirm happy path (fake client seam `newFreelancerClient`) → receipt + stage `delivered`; close manual without reason → 400; close happy → stage `closed`, further ops on closed lead → 409.
- [ ] **Step 2: Run** `go test ./internal/server -run TestBusinessDelivery|TestBusinessAcceptor|TestBusinessClose -count=1` — Expected: FAIL.
- [ ] **Step 3: Implement**.
- [ ] **Step 4: Run** full suite — Expected: PASS.
- [ ] **Step 5: Verify** tree; no commit.

### Task 8: Legacy migration

**Files:**
- Modify: `internal/server/businessprojects.go` (add `migrateBusinessLegacy`)
- Test: `internal/server/businessprojects_test.go` (add cases)

**Interfaces:**
- Consumes: Task 1; existing `businessLiveArtifactPaths` + history/reject layout (`business-team/analysis|quotes|history|rejected`).
- Produces: `func (s *Server) migrateBusinessLegacy(canonicalID string) error` — on first access inside `ensureBusinessProject`: copy (not move) existing analysis/quote/live artifacts into `analyst/v001/`, `bidder/v001/`; copy history trees into `analyst/`/`bidder/` version dirs; record `migrated_from` in `project.json`; writes a `legacy_readonly` marker file under the console data dir for that id. Old files remain (grace period); reads still work.
- [ ] **Step 1: Failing test**: fixture data dir with analysis+quote+history for one id → after ensureBusinessProject, analyst/v001/analysis.json exists, history copied, `migrated_from` recorded; idempotent (second call no dup).
- [ ] **Step 2: Run** — Expected: FAIL.
- [ ] **Step 3: Implement**.
- [ ] **Step 4: Run** full suite — Expected: PASS.
- [ ] **Step 5: Verify** tree; no commit.

### Task 9: Workbench frontend — types, API, actions (`web/src/team/`)

**Files:**
- Modify: `web/src/team/business.ts` (types + API fns)
- Modify: `web/src/team/BusinessWorkbench.tsx` (counts, filters, per-stage actions, detail evidence)
- Modify: `web/src/locales/en.ts`, `web/src/locales/zh.ts`
- Test: `web/src/team/BusinessWorkbench.e2e.test.tsx` (new)

**Interfaces:**
- Consumes: Task 4/5/7 routes.
- Produces:
  - `BusinessLead.stage` union extended with `bid_submitted | awarded | building | builder_done | accepted | delivered | closed`; new fields `project_dir?: string; bid?: {bid_id, amount, currency, submitted_at, status} | null`.
  - API fns: `api.teamBusinessBid({canonical_id, approved_by, amount, duration_days, pitch})`, `api.teamBusinessAwardCheck(canonical_id)`, `api.teamBusinessBuilderRun(canonical_id)`, `api.teamBusinessAcceptorRun(canonical_id, light)`, `api.teamBusinessDeliveryConfirm(canonical_id, message)`, `api.teamBusinessClose(canonical_id, outcome, reason)`.
  - `stageStats` counts real stages; `leadMatchesFilter` per real stage; builder/acceptor filter tabs enabled.
  - Per-stage action group in detail panel: `quote_drafted` → Bid approval form (amount/duration/pitch/approver + explicit confirm checkbox) + Reject; `bid_submitted` → Check award; `awarded`/`building` → Run Builder (+ rework w/ reason on builder_done); `builder_done` → Run Acceptor (light toggle); `accepted` → Build package + Confirm delivery (message textarea + confirm); `delivered` → Close (outcome select + reason for manual); `rejected` → no actions.
  - i18n: every new label gets en.ts + zh.ts entries.
- [ ] **Step 1: Failing tests** (`BusinessWorkbench.e2e.test.tsx`, mock api): quote_drafted lead shows bid form; submitting bid calls `teamBusinessBid` with payload; bid_submitted shows "Check award" calling award-check; builder_done shows Acceptor + rework; accepted shows delivery confirm disabled until message + confirm checked; delivered shows close; stageStats counts builder stages from real leads; rejected shows no actions.
- [ ] **Step 2: Run** `cd web && bun test src/team/BusinessWorkbench.e2e.test.tsx` — Expected: FAIL.
- [ ] **Step 3: Implement** business.ts + workbench changes + locales.
- [ ] **Step 4: Run** `bun test src/` — Expected: all PASS; `bunx tsc -b --force` — Expected: clean.
- [ ] **Step 5: Verify** tree; no commit.

### Task 10: Deploy + real verification

**Files:**
- Modify: `README.md`, `README_CN.md` (business pipeline section)
- No new source files.

**Interfaces:**
- Consumes: everything above.
- Produces: deployed binary with the full pipeline; documented feature.

- [ ] **Step 1:** `cd web && bun run build` then repo root `make web && make build` — Expected: clean build, new webdist assets embedded.
- [ ] **Step 2:** `./scripts/start.sh restart` — Expected: new PID serving :11480.
- [ ] **Step 3:** Real browser verification via `agent-browser`: business workbench shows real stage counts; select one analyzed lead → bid form visible with confirm gate; do NOT submit a real bid unless the user explicitly approves that exact project in the conversation. Award check/Builder/Acceptor exercised only against a lead the user authorizes; a real bid may be submitted ONLY on explicit user instruction naming that project.
- [ ] **Step 4:** Update README.md (EN) + README_CN.md (CN) with the end-to-end flow, per-project workdir layout, approval gates.
- [ ] **Step 5:** Verify `git status` shows only uncommitted feature files; no commit/push.

