# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

fusion-console — single Go binary (server + embedded SPA) exposing a browser
console for cloud/local LLM chat and headless coding agents (claude,
fusion-code, codex, opencode). Design docs live in the fusion monorepo:
`insight/fusion-console-design-2026-11.md` and
`insight/fusion-console-remote-access-plan-2026-11.md`.

Hard boundaries (from the design doc): no orchestration (that is
fusion-cowork / fusion-agent-studio), no PTY terminal (v2), no public internet
exposure — remote access is Tailscale only, app auth always on.

## Commands

```bash
make web          # build SPA (bun) into internal/server/webdist (go:embed)
make build        # host binary -> bin/fusion-console
make cross        # darwin/linux/windows amd64+arm64
make test         # go test ./... -count=1
make vet / fmt    # go vet / gofmt

go test ./internal/agent -run TestClaude -count=1   # single package/test
cd web && bun run build        # tsc -b + vite build (CI lint runs `bunx tsc -b --force`)
node --test web/test/feedback.test.mjs                  # feedback E2E unit tests (CI)
python3 -m unittest discover -s scripts -p 'test_*.py'  # updater script tests (CI)
./scripts/smoke.sh       # auth/conversation/dashboard smoke vs bin/fusion-console (port 11481)
./scripts/e2e.sh         # full e2e on an ephemeral port with its own gateway; never touches :11432

./scripts/build-web.sh   # SPA only (required before go build; embed needs webdist)
./scripts/package.sh vNX # release packages; bundle the matching fusion-gateway binary
./scripts/start.sh       # console service lifecycle: start|stop|status|restart [--open]
./scripts/startup.sh     # release/bootstrap: gateway+console, browser auto-login
```

Run: `./bin/fusion-console` → `http://127.0.0.1:11480` (port registered in
the monorepo `architecture/port-registry.yaml`; validate changes with
`python scripts/check-ports.py` from the repo root). `--open` launches the
OS default browser at `/?fc_token=<one-time token>` which redeems itself via
`POST /api/autologin`.

Data dir `~/.fusion/fusion-console` (override: `FUSION_CONSOLE_DIR`). First run
creates `admin` with the factory default password `fusion-admin-2026`
(override before first start: `FUSION_CONSOLE_ADMIN_PASSWORD`). API keys and
the gateway admin credentials resolve from env
`FUSION_CONSOLE_APIKEY_<KEY_ID_UPPERCASE>` first, then OS keychain — env
override exists for CI/headless hosts.

## Architecture

Two abstractions only:

- `internal/chat.Provider` — `ChatStream(ctx, model, apiKey, msgs) -> Event
  channel` (delta/usage/error/done). Implementations: OpenAI-compatible SSE
  (also used by fusion-gateway), Anthropic-compatible SSE.
- `internal/agent.Adapter` — `Run(ctx, RunOpts) -> Event channel`
  (text/tool/result/usage/error/done). One thin JSONL parser per CLI; claude
  and fusion-code share the stream-json parser. `process.go` owns subprocess
  lifecycle: process-group kill, 30min timeout, budget-cap kill (cost arrives
  on the `result` event for claude, not only `usage`).

Events flow to the browser over SSE (`fetch` + ReadableStream parsing in
`web/src/api.ts`). Sessions/messages/cost rows persist in SQLite
(`internal/store`, modernc.org pure-Go driver — keep it cgo-free so
cross-compilation keeps working).

`internal/server/webdist` is build output committed to the embed; the server
binary must be rebuilt after `make web` or it serves stale assets.

## Orchestration (M1+M2)

Chat-as-main-brain: the `orchestrate` toggle (per-turn consent) gives the chat
model native tool-calls and a bounded planner loop (`maxOrchestratorTurns = 8`)
in `internal/server/orchestrator.go`. Tools (see the `case` switch there):
`list_agents` / `run_agent` / `read_artifact` / `read_attachment`,
`weekly_report`, feedback triage (`list_feedback_issues` / `suggest_feedback`),
team tools (Teams section below), and `kb_search` / `kb_ask` when fusion-rag is
installed. Two brain implementations via `brain_mode` in config.json: `chat`
(default, the chat model plans) and `agent` (each orchestrated turn runs a
`claude` session with the dispatch tools exposed over MCP — `fusion-console
mcp`). Each agent runs in its own dedicated
workspace (`config.ResolveWorkDir`: per-agent `work_dir` override or
`~/.fusion/fusion-console/agents/<name>`); `read_artifact` is sandboxed to the agents
root. Guards run the real fusion-harness via the Python sidecar
`sidecar/harnessd.py` (stdio JSON-RPC; `internal/harness/client.go` spawns it,
respawn-on-next-use on failure): `pre_llm` = budget gate + compaction before
every LLM call, `post_llm` = accounting, `tool_admit` = deny-first admission on
every dispatch — fail-closed when the sidecar is down. Sidecar interpreter
lookup: `FUSION_CONSOLE_HARNESS_PYTHON`, then install/workspace venvs, then
`python3`/`python` on PATH; the `fusion_harness` kernel package is not
bundled, and without it tool admission denies fail-closed while the planner
still answers (easy to miss). Wire format gotchas:
OpenAI tools must be nested `{"type":"function","function":{...}}` (flat
entries are silently ignored and the model hallucinates results); gateways may
emit usage chunks twice per stream (partial on finish chunk + full trailing
chunk) — take the max, never the sum. Cost rows: planner `chat:<provider>` vs
dispatched `agent:<name>` kept separate.

## Teams (agent-studio integration)

Teams live entirely in the agent-studio daemon (UDS JSON-RPC on
`/tmp/fusion-studio.sock`, overridable via `FUSION_STUDIO_SOCKET`); the console
is a thin proxy and stores no team state. Two creation paths share one pipeline
(`teamCreateCore`): the TeamPage wizard (`POST /api/team/create`) and the
chat-side brain tool `create_team` (same register -> add_task -> optional
lead_start order; per-task/lead errors stay visible, register failure aborts).

Lifecycle:
- **View**: TeamPage (sidebar Team tab) — the switcher lists every live team
  from `teams.list`; `?team=<name>` deep-links. Chat-created teams appear
  automatically with the next refresh.
- **Converse**: chat tools `team_send` (one TeamMessage into the mailbox,
  from/to must be existing members — register a console/operator member with
  `create_team_member` first) and `team_inbox` (non-draining mailbox read).
  Mailbox-async by design: no synchronous chat-to-lead round trip.
- **Operate**: pause/resume/disband + lead start/stop/status from TeamPage or
  via `/api/team/op`; disband confirms with member/open-task counts.
- **Maintenance**: state persists on the daemon side (inbox files, task board,
  playbook store under the studio teams dir); disband is the only removal —
  paused teams keep their state across daemon restarts. The console never
  garbage-collects teams.

## Pipeline (factory-ai integration)

The Pipeline page is a thin proxy to the local factory-ai control plane
(business delivery pipeline daemon, M0 baseline + M1 delivery loop); the
console stores no pipeline state. The daemon lives at
github.com/dahai80/factory-ai (extracted from the internal business repo).
`internal/server/pipelineclient.go` dials the daemon's UDS socket
(newline-delimited JSON-RPC 2.0, no auth; factory-ai error codes are JSON
NUMBERS on the wire — `pipelineRPCError` decodes them as int, unlike the
harness `rpcError` string codes), and `pipelinehandlers.go` adapts RPC
results into the PipelineConfig shape for `web/src/pipeline/`.

- Invite-only: every `/api/pipeline/*` route except `/api/pipeline/access`
  is wrapped in `s.requirePipeline` (403 `{code:"pipeline_locked"}`) until an
  Ed25519-signed invite (format and tiers in `internal/pipelineinvite`,
  verified offline against `pipelineInvitePubKeys` / `pipelineMemberPubKeys`
  in `pipelineaccess.go`) is redeemed via `POST /api/pipeline/access` (or
  opening `/?pipeline_invite=<code>`); it is stored as `factory_ai.invite`.
  Two tiers: an admin code (root-signed, carries the member-signing seed)
  also unlocks the Settings 邀请 tab (`GET/POST /api/pipeline/invites`,
  `DELETE /api/pipeline/invites/{id}`, `s.requirePipelineAdmin`), which mints
  member codes recorded in `factory_ai.issued`; a member code unlocks
  Pipeline only and does not replace a stored admin code unless the redeem
  body sets `force`. Legacy `fpi1.` codes count as member codes. Mint with
  `go run ./cmd/pipeline-invite -role admin|member -days <n>` (root seed in
  `FUSION_PIPELINE_INVITE_KEY`, never committed; `-days 0` = no expiry).
  v2 codes avoid substrings dashboards redact (`eyJ…`, `sk-…`, `gh?_…`).
- One-click setup (`pipelinesetup.go`, `GET/POST /api/pipeline/setup`):
  engine (pinned factory-ai release download + sha256 check into
  `<console-dir>/engines/factory-ai/<ver>`, pip fallback into the managed venv
  `<console-dir>/engines/pyenv`) → daemon spawn → agent-studio install/spawn
  (model env from the first enabled loopback provider; refuses in plain
  language when none) → `team.sync`. pip/Go downloads inherit the macOS system
  proxy (scutil) and fall back to the tuna PyPI mirror. A supervisor
  (`StartPipelineSupervisor`, 90s) self-heals daemon/studio unless the user
  stopped the daemon. `factory_ai.enabled` is set by setup — no manual
  config.json edit.
- Team / intake: `GET/POST /api/pipeline/team` (proxies `team.get` /
  `team.update` plus local executors and stage names), `POST
  /api/pipeline/intake` (lead.create → project.create → first-stage
  transition → run.dispatch, deduped by text hash).
- Gate approve with `auto_run: true` dispatches the next stage. Unpatterned
  approval legs (G0 screen-accept) bind to the stage's review artifact under
  `<config-root>/<code>/docs`; S5 approve fills in the outbound draft +
  acceptance rows G5b needs before archiving.
- Socket resolution: `FUSION_FACTORY_AI_SOCKET` env → `socket_path` →
  default `~/.fusion/factory-ai/factory-ai.sock`.
- Routes (all `s.auth.Require`-wrapped, registered before the SPA fallback):
  `GET /api/pipeline/state`, `POST /api/pipeline/lead`,
  `POST /api/pipeline/lead/{id}/op`, `POST /api/pipeline/task/{id}/gate`,
  `POST /api/pipeline/task/{id}/run` (body `{stage}`, async `run.dispatch`),
  `POST /api/pipeline/project/{id}/outbound` (body `{artifact}`,
  `outbound.send`), `POST /api/pipeline/project/{id}/transmit`
  (`outbound.transmit` — real send or draft-mode fallback, fail visible),
  `POST /api/pipeline/project/{id}/accept`
  (`outbound.accept`), `GET /api/pipeline/project/{id}/audit`,
  `POST /api/pipeline/project/{id}/resume`
  (`project.resume` — clears the budget-pause overlay, no auto re-dispatch),
  `GET /api/pipeline/project/{id}/retro` (`retro.get` — quote-vs-actual retro,
  read leg: -32000 no-retro → clean 404, transport down → offline envelope),
  `GET /api/pipeline/reports`, `GET /api/pipeline/report/{id}` (read leg
  offline-degradable, get leg fail visible),
  `GET /api/pipeline/source/{id}/browse` (M4a per-source browse),
  `POST /api/pipeline/source/{id}/ingest` (M4a one-message ingest),
  `POST /api/pipeline/source/{id}/feedback` (M4b accept/reject markup,
  mutations never degrade), `GET /api/pipeline/source/{id}/rules/propose`
  (M4b deterministic induction read, offline-degradable),
  `POST /api/pipeline/source/{id}/rules/apply` (M4b persist rules into the
  source yaml, fail visible),
  `GET/POST /api/pipeline/outbound/config` (M4c P4 outbound editor — get is
  read leg offline-degradable, update is a validated daemon-side mutation,
  fail visible),
  `GET /api/pipeline/install/status` + `POST /api/pipeline/install`
  (Setup-tab factory-ai bootstrap — probe-based install source
  workspace/brew/pypi, consented background install with the studio
  job-state shape; `pipelineinstall.go` mirrors `studio.go`), plus
  `GET /api/pipeline/daemon/status` and `POST /api/pipeline/daemon/start|stop`
  (lifecycle via the factory-ai `scripts/start.sh`; with no script —
  PyPI/Homebrew installs — start is a detached nohup of the resolved
  binary and stop is a pkill on the exact path; socket-answering is the
  liveness truth, script exit 0 without a live socket is a 502).
- Route-id conventions follow the prefixes: `task/{id}/...` takes the
  project **code** (resolved to the factory-ai project id server-side);
  `project/{id}/...` take the factory-ai project id (emitted per task as
  `project_id` in the state payload).
- Degraded mode: daemon unreachable → `{"source":"offline"}` (HTTP 200) and
  the frontend falls back to demo data with an offline badge; never show
  demo data as API. Mutations (gate/run/outbound/accept) never degrade —
  daemon RPC error → 502 with the daemon message, fail visible.
- M1 state shape: snapshot includes
  `runs: {<stage>: {status, tokens_spent, error, summary}}` (newest run per
  stage, aggregated globally via `run.list` without project filter; since M2
  the adapter attributes the newest run per (project, stage) onto each task's
  `runs` map — first seen wins on the newest-first wire order). This
  requires an M1-level daemon (`5d93915`+): `run.list` is mandatory in the
  state aggregation, so an older daemon 502s the state route.
- Daemon version pin: this console (`4515b08`+) requires an M2-final
  factory-ai daemon (`dahai80/factory-ai` `2eb37ca`+): the state route hard-requires
  the `outbound.list` enriched rows (per-row accepted/sent/approved) and
  the weekly-reports additions — an older daemon 502s the state route.
  Deploy console + factory-ai daemon together.
- Boundaries (M1): sources read-only until M2; outbound is draft-only
  (`.eml` under the daemon data root) unless the daemon's `outbound.yaml`
  enables `transmit` — the transmit button surfaces the daemon's
  `{sent, draft_mode}` verdict either way; review
  runs stay record-only; task docs remain declared-only from pipeline.yaml.
- factory-ai decodes params with `DisallowUnknownFields` — send only the
  documented fields; `approval.decide` takes the int64 rowid from
  `approval.request`'s result, never a string ref.

## Conventions


- Go: gofmt (tabs) wins over the monorepo 4-space rule; CI enforces gofmt -l.
- Comments/logs/CI/GitHub: English only. User-facing docs bilingual:
  README.md (EN) + README_CN.md (CN).
- Config file never contains API key material — keychain references only
  (`internal/config/keyring.go`).
- Agent parse failures must fail visible (error events), never silently drop.
- Frontend: React + Tailwind v4 + shadcn-style tokens (zinc neutrals, indigo
  accent), `lucide-react` icons only, dark mode default with light toggle.
- Frontend i18n: source strings stay inline in components (mostly Chinese);
  `t()` in `web/src/i18n.ts` maps them via `web/src/locales/{zh,en}.ts`. A
  missing dictionary entry degrades to the source text, so a new UI string
  must get an `en.ts` entry (and exact-match `zh.ts` if the source isn't
  already the right Chinese).

## Testing

Unit tests cover both parsers with recorded fixtures (see
`internal/agent/agent_test.go`), provider SSE via httptest, auth round-trip,
SQLite store. Real E2E (done at implementation, rerun on protocol changes):
start server with temp `FUSION_CONSOLE_DIR`, login, stream chat through
fusion-gateway glm-5, run a real `claude` agent task in a temp workdir,
verify artifact + cost report, then clean up temp data.

## Design System

Read DESIGN.md before visual or UI work: it defines the fonts, colors, spacing, and
aesthetic direction. Ask the user before departing from it. When reviewing or QA-ing
UI, flag code that doesn't match DESIGN.md.
