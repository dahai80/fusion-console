# Team Operations and Global Dashboard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add immutable-ID member aliases, read-only Team operations, and an open-project Dashboard with honest finance coverage.

**Architecture:** Console composes agent-studio Team snapshots and spend, factory-ai batch costs and open-project retros, and its own alias table. Frontend adds focused components without changing upstream ownership or existing usage views.

**Tech Stack:** Go, SQLite via existing store, React, TypeScript, Tailwind v4, `node:test`, Go `httptest`.

**Spec:** `docs/superpowers/specs/2026-12-22-team-dashboard-design.md`

## Global Constraints

- Everything stays local/uncommitted: replace every usual commit step with a working-tree checkpoint; no push, PR, or release.
- Read-only execution: no task dispatch, Team execution, bid, employer contact, payment, or outbound mutation.
- Team state stays in agent-studio; commercial records stay in factory-ai; global usage stays in fusion-harness. Never read upstream SQLite/files directly.
- Only project status `active` is open for Dashboard cards. Exclude `archived`, `rejected`, `lost_bid`, unknown statuses, and rejected/closed tasks.
- Cumulative current scope only; no fabricated historical/payment series.
- Missing quote, revenue, costs, or spend is unknown, not zero. Accepted/sent is not revenue; order amount minus model cost is not profit.
- `teams.spend` is authoritative member/team token spend. Attempt usage is separate and never added to it. Never match global harness usage to worker names.
- Up to 100 tasks/open projects, concurrency four; every overflow is explicit.
- No color-only statuses; all meters have text; dark/light and `DESIGN.md` are required.
- Code comments/logs are English; UI copy receives complete `en.ts` and `zh.ts` entries.
- Go uses gofmt; no unrelated refactors or changes to Scout/supervisor/stashes.

## Review Focus

- Batch cost returns a closed project whose current project row is stale: omit that project and sum only included open cards.
- More than 100 open projects/tasks: never silently truncate; totals state partial coverage and UI exposes overflow.
- A project retro is `-32000` but costs are positive: show model cost with missing quote, not zero quote or a fabricated profit.
- Alias contains only whitespace or exceeds 64 Unicode characters: reject the write without changing member identity.
- Last activity timestamp is zero/missing: render unknown time, never Unix epoch or `NaN` age.
- Upstream daemon offline: successful independent blocks survive; no demo numbers replace live values.

---

### Task 1: Console-Owned Display Name Persistence

**Files:**
- Modify: `internal/store/store.go` schema near line 195
- Create: `internal/store/teamdisplayname.go`
- Test: `internal/store/teamdisplayname_test.go`

**Interfaces:**
- Produces: `func (s *Store) SetTeamDisplayName(team, member, alias string) error`; blank deletes, nonblank upserts `(team,member)` unique row.
- Produces: `func (s *Store) TeamDisplayNames(team string) (map[string]string, error)`; no zero team/member keys or missing rows.
- Callers must trim/validate alias and validate immutable roster membership before calling.

- [ ] **Step 1: Write failing persistence tests**

`TestTeamDisplayNameRoundTrip` saves Chinese alias for `team-alpha/member_1`, replaces it, reads the only effective alias, then deletes using `""`. `TestTeamDisplayNamesIsolatedByTeamAndMember` ensures same member ID under two teams remains independent.

- [ ] **Step 2: Verify RED**

Run: `go test ./internal/store -run TestTeamDisplay -count=1`
Expected: compile fails, methods undefined.

- [ ] **Step 3: Add schema and minimal methods**

Create `team_display_names(team TEXT NOT NULL, member TEXT NOT NULL, alias TEXT NOT NULL, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY(team,member))`. Implement transactional upsert/delete and query; normalize blank input to delete. Log persistence errors using existing store patterns.

- [ ] **Step 4: Verify GREEN and checkpoint**

Run: `go test ./internal/store -count=1 && gofmt -w internal/store/teamdisplayname.go internal/store/teamdisplayname_test.go`
Expected: PASS. Record Task 1 complete in execution ledger; do not commit.

### Task 2: Authenticated Alias Routes

**Files:**
- Create: `internal/server/teamdisplaynames.go`
- Modify: `internal/server/server.go` Team route block around line 240
- Test: `internal/server/teamdisplaynames_test.go`

**Interfaces:**
- Consumes: Task 1 store methods.
- Produces: `GET /api/team/display-names?team=<name>` returns `{team, display_names}`; `PUT` body `{team, member_name, display_name}` returns the effective map.
- Valid alias length: trimmed 1–64 Unicode code points; empty trims to deletion. Unknown immutable member is 400; daemon transport/RPC failures are 502.

- [ ] **Step 1: Write failing handler tests**

Build a fake agent-studio UDS with `teams.status` roster `worker-1`; test read empty, write `实现工程师`, read effective alias, blank delete. Test >64 runes 400, unknown member 400, no `register_member` calls, missing team 400, unauthenticated request rejected by existing middleware.

- [ ] **Step 2: Verify RED**

Run: `go test ./internal/server -run TestTeamDisplayName -count=1`
Expected: route/handler missing or 404.

- [ ] **Step 3: Implement validation and routes**

Use existing `s.teamCall` and auth. Extract immutable `name` from `teams.status`; no identity mutation RPC. `PUT` returns store failure visibly. Register GET/PUT alongside Team routes, before SPA fallback.

- [ ] **Step 4: Verify GREEN and checkpoint**

Run: `go test ./internal/server -run TestTeamDisplayName -count=1 && go test ./internal/store -count=1 && gofmt -w internal/server/teamdisplaynames.go internal/server/teamdisplaynames_test.go`
Expected: PASS. Ledger checkpoint, no commit.

### Task 3: Team Operations Read Model

**Files:**
- Create: `internal/server/teamoperations.go`
- Modify: `internal/server/server.go`
- Test: `internal/server/teamoperations_test.go`

**Interfaces:**
- Produces: `GET /api/team/operations?team=<name>` independent `{fetched_at, team, snapshot, display_names, spend, attempts, activity, warnings}` blocks.
- Task order matches snapshot; latest attempt per task; no active tasks yields no task RPC fan-out. Snapshot/poller does not issue these reads.
- Attempt shape: `{task_id, title, status, assignee, latest_attempt, run_status, event_count, usage_available, tokens_in?, tokens_out?, error?}`.
- Activity shape: `{task_id, title, attempt, member_name, timestamp?, type, summary}`. Use recorded event timestamp and a bounded text rendering; do not infer start/end durations.

- [ ] **Step 1: Write failing aggregation tests**

Fake `teams.status`, `teams.spend`, `teams.runs_list`, `teams.run_usage`, `teams.run_messages`. Include queued/running/done/failed tasks, two attempts with newer usage, timestamped events, and missing run usage. Assert run statuses/assignees, separate usage, latest activity ordering, and aliases. Add tests where spend fails but snapshot/attempts succeed, one task's messages fail but other tasks remain, no tasks invokes only snapshot/spend/aliases, and zero timestamp serializes null.

- [ ] **Step 2: Verify RED**

Run: `go test ./internal/server -run TestTeamOperations -count=1`
Expected: handler not defined/route 404.

- [ ] **Step 3: Implement bounded independent aggregation**

Call spend via existing daemon contract and preserve unavailable as `null`. Concurrent task reads cap 100/four; add explicit warning on truncation. `runs_list` remains task-scoped; usage does not modify spend. Keep failures in their own block/warnings. Use a shared buffered concurrency worker pattern local to this aggregate; no generic framework.

- [ ] **Step 4: Verify GREEN and checkpoint**

Run: `go test ./internal/server -run 'TestTeamOperations|TestTeamDisplayName' -count=1 && gofmt -w internal/server/teamoperations.go internal/server/teamoperations_test.go`
Expected: PASS. Ledger checkpoint, no commit.

### Task 4: Batch Factory-AI Cost Client

**Files:**
- Modify: `internal/server/pipelineclient.go` after `retroGet`
- Test: `internal/server/pipelineclient_test.go`

**Interfaces:**
- Produces `type projectCostSummary struct { TokensIn, TokensOut int64; ModelCost float64; Recorded bool }`.
- Produces `func (c *factoryAIClient) costsReport() (map[string]projectCostSummary, error)` calling `costs.report` with no `project_id`, aggregating stored rows only.
- No currency conversion or price recomputation; `est_cost` is model cost as recorded upstream.

- [ ] **Step 1: Write failing client tests**

JSON-RPC fixture has two rows for `p-open`, one for `p-closed`, and a row lacking project ID. Assert p-open sums and `Recorded=true`; p-closed remains present for later filtering; malformed/missing `rows` fails visibly rather than zero total.

- [ ] **Step 2: Verify RED**

Run: `go test ./internal/server -run TestFactoryAICostsReport -count=1`
Expected: costsReport undefined.

- [ ] **Step 3: Implement exact wire types and call**

Decode `{rows:[{project_id,tokens_in,tokens_out,est_cost}], totals...}`. Sum valid project rows in a map; empty project IDs get a decoding error. `Recorded=true` means rows exist, not a positive cost.

- [ ] **Step 4: Verify GREEN and checkpoint**

Run: `go test ./internal/server -run 'TestFactoryAICostsReport|TestFactoryAI.*Retro' -count=1 && gofmt -w internal/server/pipelineclient.go internal/server/pipelineclient_test.go`
Expected: PASS or report existing test-selector mismatch. Ledger checkpoint, no commit.

### Task 5: Open Project and Honest Finance Read Model

**Files:**
- Create: `internal/server/dashboardprojects.go`
- Modify: `internal/server/server.go`
- Test: `internal/server/dashboardprojects_test.go`

**Interfaces:**
- Consumes: `configGet`, `projectList`, `runList`, `outboundList`, `approvalList` via existing `buildPipelineConfig`; Task 4 batch costs; `retroGet` for open projects only.
- Produces: authenticated `GET /api/dashboard/projects`, no Pipeline invite gate or unlock mutation.
- Project card shape: `{project_id, code, title, status, state, stage_id, stage_name, worker, completed_stages, total_stages, tokens_in, tokens_out, model_cost, cost_recorded, quote_price?, created_at, warnings}`.
- Finance: `order_count`, `quoted_project_count`, `project_count`, optional `order_amount`, optional `model_cost`, `cost_project_count`, null `revenue/other_costs/profit/profit_margin`, and `status` (`partial` when unavailable).
- `order_amount` is the numeric sum of present decimal quote strings only; quotes without valid decimal values are missing with warnings. No cost rows yields card cost `0` with `cost_recorded:false` but aggregate model cost `0` only when batch cost RPC succeeded. Batch RPC failure omits aggregate model cost.

- [ ] **Step 1: Write failing tests**

Fixtures include active `p-open`, archived/rejected/lost-bid/unknown projects, six configured stages, p-open quote `12000`, one active project with `-32000` missing retro and positive cost, costs for an excluded project, and accepted delivery. Assert exactly open projects, stage-derived total, accepted delivery not revenue, excluded cost not summed, positive model cost plus missing quote, and null revenue/profit. Add batch-cost failure, retro RPC failure, and >100-open coverage tests.

- [ ] **Step 2: Verify RED**

Run: `go test ./internal/server -run TestDashboardProjects -count=1`
Expected: handler undefined/route 404.

- [ ] **Step 3: Implement pure open-finance adapter plus handler**

Use `projectRow.Status == "active"` allowlist, existing task adapter, no extra ready/lead/audit reads. Costs are one batch call. Bounded retro concurrency four/100 open. Classify only daemon `-32000` as quote missing; other retro failures create warnings. Transport failure returns HTTP 200 `{"source":"offline"}` like pipeline read legs; enabled daemon RPC failure for project/cost data returns 502. Missing retro never blocks valid card/cost data. Preserve source `fetched_at` and warnings.

- [ ] **Step 4: Verify GREEN and checkpoint**

Run: `go test ./internal/server -run 'TestDashboardProjects|TestFactoryAICostsReport' -count=1 && gofmt -w internal/server/dashboardprojects.go internal/server/dashboardprojects_test.go`
Expected: PASS. Ledger checkpoint, no commit.

### Task 6: Team Operations Frontend and Alias Editor

**Files:**
- Modify: `web/src/api.ts`
- Modify: `web/src/TeamPage.tsx`
- Create: `web/src/team/OperationsPanel.tsx`
- Create: `web/src/team/operations.ts`
- Test: `web/src/team/operations.test.ts`
- Modify: `web/src/locales/en.ts`, `web/src/locales/zh.ts`

**Interfaces:**
- Consumes: Team operations response and alias PUT from Tasks 2–3.
- Produces: read-only board/workload/member-spend/activity views and `setTeamDisplayName`; TeamPage keeps current creation/lifecycle controls and RunDrawer.
- `formatMemberName(memberID, aliases)` returns alias if nonblank else immutable ID; immutable ID stays visible with alias and is used for budget keys.

- [ ] **Step 1: Write failing pure UI tests**

`operations.test.ts` asserts zero-denominator percentage does not emit NaN/Infinity, empty and populated task counts, unknown timestamp remains `"Unknown time"`, and alias fallback/keying. Add member with alias plus budget/spend verifies attribution remains keyed by internal ID.

- [ ] **Step 2: Verify RED**

Run: `node --test web/src/team/operations.test.ts`
Expected: module does not exist or expected helper missing.

- [ ] **Step 3: Implement helpers and OperationsPanel**

Board columns queued/running/done/failed/cancelled with text counts. Cards use explicit state label; task click opens existing RunDrawer using immutable `task_id`. Members show display alias plus internal ID, presence, assigned workload, budget usage with text percentage, separate `teams.spend` token count, and labeled attempt usage when present. Activity shows recorded type/time/member/task summary. Partial errors/offline use existing Badge/Banner; no zero substitution.

- [ ] **Step 4: Add alias modal and 15-second refresh**

Add per-member `Pencil` icon (lucide), Dialog input with 64-character hint and remove-alias action. PUT only after current roster validation server-side; never mutate `name`. Refresh operations while visible every 15 seconds and on visibility return; unmount cleans timer; avoid competing Team spend result overwriting newer operations state. Preserve five-second Team snapshot polling.

- [ ] **Step 5: Verify GREEN and checkpoint**

Run: `node --test web/src/team/operations.test.ts && cd web && bun run check`
Expected: PASS/typecheck clean. Ledger checkpoint, no commit.

### Task 7: Global Dashboard Projects and Teams Tabs

**Files:**
- Modify: `web/src/Dashboard.tsx`
- Modify: `web/src/api.ts`
- Create: `web/src/dashboard/ProjectsOverview.tsx`
- Create: `web/src/dashboard/TeamsOverview.tsx`
- Create: `web/src/dashboard/operations.ts`
- Test: `web/src/dashboard/operations.test.ts`
- Modify: `web/src/locales/en.ts`, `web/src/locales/zh.ts`

**Interfaces:**
- Consumes: `/api/dashboard/projects`, `/api/team/teams`, `/api/team/operations`; existing usage `overview`/`failures` remains unchanged.
- Produces: Dashboard tabs `Overview`, `Projects`, `Teams`, `Failures`. Clicking Team opens TeamPage via `onNavigate("team", teamName)`; project opens existing Pipeline page only, never dispatches.
- `financeMetric` differentiates number zero from `null/undefined`; never renders unavailable as zero.

- [ ] **Step 1: Write failing pure UI tests**

Assert finance zero renders `0`, missing renders `—`, missing quote does not affect quoted count, only open cards received are rendered (no local demo closed-card reintroduction), progress with total zero has no NaN, and offline/empty/error states differ.

- [ ] **Step 2: Verify RED**

Run: `node --test web/src/dashboard/operations.test.ts`
Expected: module/helper absent.

- [ ] **Step 3: Implement project cards and finance strip**

Use Cards and pure div meters: `completed_stages/total_stages`, current stage/state/worker/updated source timestamp. Six finance cards: order count, order amount with quoted coverage, revenue unavailable, model cost with cost coverage, other costs unrecorded, profit/margin unavailable. No historical/payment fake series. Use `Intl.NumberFormat` with explicit CNY scope and decimal precision, quote parsing already done server-side. Render warnings and stale/offline states.

- [ ] **Step 4: Implement Teams overview and tab integration**

List Team selector from `teamTeams`; load operations for selected Team only. Reuse `OperationsPanel` compact/read-only mode. Keep Dashboard `overview`/`failures` subtabs exactly in place; new defaults `projects` only if design-approved Dashboard landing is chosen, otherwise preserve existing default and provide obvious Projects tab (executor ruling: preserve existing default to avoid unrelated behavior change). Poll selected view every 15 seconds, pause hidden.

- [ ] **Step 5: Verify GREEN and checkpoint**

Run: `node --test web/src/dashboard/operations.test.ts web/src/dashboard/overview.test.ts web/src/team/operations.test.ts && cd web && bun run check`
Expected: PASS/typecheck clean. Ledger checkpoint, no commit.

### Task 8: Integrated Build, Authenticated E2E, Visual States, Docs

**Files:**
- Modify: `README.md`, `README_CN.md` only after verification
- Test artifacts: `.superpowers/sdd/2026-12-22-team-dashboard/`

**Interfaces:**
- Consumes all routes/UI above.
- Produces local verification evidence and bilingual docs. No commit/push/release.

- [ ] **Step 1: Run complete static suites**

Run: `make test && node --test web/src/dashboard/overview.test.ts web/src/dashboard/operations.test.ts web/src/team/operations.test.ts && cd web && bun run check && cd .. && node --test web/test/feedback.test.mjs`
Expected: all PASS; any existing failure is identified and fixed per repo rule, not hidden.

- [ ] **Step 2: Build embedded production SPA and server**

Run: `make web && make build`
Expected: success. Required before live testing.

- [ ] **Step 3: Authenticate real Console and exercise reads**

Use `./scripts/start.sh restart` only for this Console; obtain one-time token through `--open`/existing auth without logging secrets. Exercise authenticated `/api/dashboard/projects`, `/api/team/display-names`, `/api/team/operations` with existing real daemons if available. Confirm zero mutation RPCs and no team execution. If source unavailable, capture offline/partial response honestly instead of seeding production/demo records.

- [ ] **Step 4: Verify real browser UI**

At 1440x1000 and 390x844 inspect Dashboard Projects/Teams, TeamPage operations, alias edit/clear/reload, existing Dashboard Overview/Failures, and dark/light. Use authenticated Chrome session; assert closed projects absent and finance unknown is not zero, alias keys remain immutable IDs, no console/network errors, no task dispatch. Screenshot normal and offline/partial states into plan workspace. Use actual screenshots for pixel review.

- [ ] **Step 5: Update docs and final verification**

README English and README_CN Chinese add concise Dashboard/Team read models, alias behavior, ownership, unavailable finance semantics. Clean transient test state while retaining final logs/screenshots. Run `git status --short` to prove no commits and unrelated files untouched; `git log -1` remains `52cc066`.

- [ ] **Step 6: Final ledger checkpoint**

Record commands, real responses sans secrets, screenshots, failures/fixes, and remaining unavailable upstream capabilities. No completion claim if actual Console/auth/UI verification is skipped.
