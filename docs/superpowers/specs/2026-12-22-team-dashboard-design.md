# Team Operations and Global Dashboard Design

## Intent

Extend fusion-console with the approved GUI prototype: a global operational and commercial overview plus a read-only Team operations surface. Console aggregates authoritative data; it does not dispatch work, infer business outcomes, or create another team/usage store.

Scope is local and uncommitted. No team execution, bidding, payment, delivery, external publication, scheduler, or supervisor change is authorized by this design.

## Decisions

- Add `Projects` and `Teams` tabs to the existing Dashboard. Preserve its usage `Overview` and `Failures` tabs and their data-source controls.
- Extend TeamPage with task-flow counts, task board, member workload/tokens, recent runs, and the existing RunDrawer. Existing pause/resume/lead controls remain separate and are not started by Dashboard reads.
- A Team member's internal `name` remains immutable. Console stores only a presentation `display_name`, keyed by `(team_name, member_name)` in a unique SQLite row. Blank alias removes the override. `PUT` writes a trimmed alias of 1–64 Unicode characters and rejects blank keys; `DELETE` is unnecessary.
- No roster mutation, delete/re-register rename, or upstream rename RPC. Alias writes validate the immutable member exists in the current roster and affect no task, run, budget, or attribution keys. Concurrent alias writes are last-write-wins on the same presentation row.
- Team spend comes from `teams.spend`. Per-attempt usage comes from `teams.run_usage` only on demand for a visible task, with bounded concurrency of four and a maximum of 100 tasks. Spend is authoritative for member/team totals; attempt tokens are a separate labeled series, never added to spend. A failed read yields an explicit per-member/per-attempt unavailable marker, never zero.
- Recent activity uses `teams.run_messages` for the latest task attempts with recorded runs, bounded to the same 100-task cap and concurrency of four. It shows recorded events rather than inventing start/end durations. Existing RunDrawer remains the detailed history view.
- Team aliases and operations reads return independent status blocks. A spend failure does not make tasks unavailable; stale Team snapshots always show their `fetched_at` age and error.

## Global projects and finance

- Only open factory-ai projects appear: exclude `archived`, `rejected`, and `lost_bid`, plus unknown non-open statuses by an explicit open allowlist (`active`). Closed cards are not merely moved into a hidden column.
- Progress derives from existing pipeline event/run read models: current stage, state, completed stages, tokens, creation date, and available quote. No fabricated percentages from token use.
- Order count means projects entering delivery with an approved machine-readable G1 quote. Order amount sums only valid approved numeric quote prices and shows quote coverage. Missing/invalid prices remain unavailable, not zero.
- Model cost means factory-ai `costs.report` rows' stored `est_cost`, scoped to real `project_id`. The summary shows both the recorded sum and coverage: number of projects with costs versus all projects. It is an estimate, not complete business cost or an invoice.
- Actual received revenue is `unavailable`: factory-ai has no payment ledger. Other costs are `unavailable`: no structured labor/tool/fee ledger exists. Profit and profit margin are `not_computable` until actual payment and all costs are available. Accepted/sent delivery is not payment.
- Do not parse prose quotes or use harness global usage as Team/project spend.

## Batch and access approach

Use one `costs.report` aggregate read for all projects, avoiding per-project cost requests. Current factory-ai `approval.list` omits the project-bound quote snapshot and `retro.get` serves only archived projects, so neither can provide an active project's approved quote. Until factory-ai#19 supplies that read contract, Console leaves order counts and quote amounts unknown and marks finance partial. Console must not read factory-ai's database or filesystem directly.

A Dashboard projects read is authenticated but not Pipeline invite-gated: this is a read-only overview and must not unlock Pipeline mutations. If factory-ai is disabled/unreachable, return source `offline` and no project/financial numbers. Locked Pipeline pages remain unchanged.

## Wire shapes

`GET /api/dashboard/projects`:

```json
{"source":"api","fetched_at":"RFC3339","projects":[{"project_id":"p1","code":"ai-0001","title":"Internal title","status":"active","state":"running","stage_id":"S4","stage_name":"Build","worker":"rnd","completed_stages":3,"total_stages":6,"tokens_in":100,"tokens_out":20,"model_cost":1.25,"cost_recorded":true,"quote_price":null,"created_at":"RFC3339","warnings":[]}],"finance":{"order_count":0,"quoted_project_count":0,"project_count":1,"order_amount":null,"currency":"CNY","model_cost":1.25,"cost_project_count":1,"revenue":null,"other_costs":null,"profit":null,"profit_margin":null,"status":"partial"},"warnings":["Open-project approved quotes and order counts are unavailable until factory-ai#19 provides the read contract"]}
```

Omit `order_amount` when no quote exists; omit `model_cost` when cost RPC fails. Null financial values mean unavailable, not zero. Stage totals come from configured factory-ai stages, not a hardcoded six.

`GET /api/team/display-names?team=<name>` returns `{team, aliases: {member_id: display_name}}`. `PUT /api/team/display-names` accepts `{team, member_name, display_name}` and returns the same effective map. Routes use existing auth; aliases contain no member capabilities.

`GET /api/team/operations?team=<name>` returns `{team, snapshot, aliases, spend: {source:"api|offline", values:{...}, error?:string}, attempts: {source, tasks:[{task_id,attempts:[{attempt,member,status,usage,error?}]}], error?:string}, activity:{source,runs:[{task_id,attempt,member,status,started_at?,finished_at?,tokens_in?,tokens_out?,error?}],error?:string}}`. Partial subsource errors never clear successful blocks. No mutation occurs while assembling this read model.

## UI and accessibility

Follow DESIGN.md: macOS-native restrained surfaces, SF fonts, 4px grid, no gradients/glows/chart library. Use pure CSS/div progress and sequential indigo magnitude bars. Member names use text tokens, not series colors. Bars have exact adjacent text and a table equivalent; no color-only identity. Support dark/light, keyboard focus, Chinese source labels with complete English locale mappings, and responsive layouts.

Refresh visible Dashboard/Team reads every 15 seconds; stop while the document is hidden and refresh on visibility. Manual refresh never dispatches work. Show loading, partial, offline, empty, and stale states distinctly. Prototype sample numbers are never API fallback values.

## Alternatives

1. Upstream member rename: rejected because it breaks task/inbox/run/budget identity.
2. Team aliases in agent-studio: deferred; it would expand this Console-only GUI into upstream identity changes. Console presentation metadata is the smallest boundary.
3. Finance via per-project `retro.get` for open projects: rejected because that read returns retrospectives only for archived projects. Active approved quotes require factory-ai#19.
4. Estimated profit from quote minus model cost: rejected as misleading business reporting.
5. Replace the existing Dashboard: rejected; existing usage/failure features remain.

## Non-goals and verification

No Team dispatch, finance ledger, payments, quote edits, Pipeline invite behavior changes, scheduler, or upstream file/SQLite reads. Test pure aggregations, persistence, malformed/missing fields, RPC partial failures, no closed projects, no zeros for missing values, bounded concurrency, API auth, and preserved Dashboard routes. Build SPA and binary, run all Go and frontend tests, exercise real authenticated read paths, inspect actual UI in dark/light and offline/partial states, then update README.md and README_CN.md.
