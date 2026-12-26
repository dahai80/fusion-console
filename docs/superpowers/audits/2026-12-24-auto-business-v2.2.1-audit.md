# Auto Business V2.2.1 — Fresh Independent Requirement-to-Runtime Audit

- Date: 2026-12-25
- Auditor: fresh independent reviewer (not an implementer); fills this file and the evidence matrix.
- Status: COMPLETE-AS-AUDIT — final verdict INCOMPLETE (3 unimplemented clauses, 0 false activation claims; see Step 6)
- Binding authority: the eight source documents listed below. The auditor MUST NOT change, reinterpret, or narrow any requirement; a gap is a finding, never a silent scope reduction.

## Binding source documents

1. `docs/auto-business-v2.2-design.md`
2. `docs/auto-business-v2.2/access-policy.md`
3. `docs/auto-business-v2.2/commercial-store.md`
4. `docs/auto-business-v2.2/state-transition.md`
5. `docs/auto-business-v2.2/operation-recovery.md`
6. `docs/auto-business-v2.2/outbound-compliance.md`
7. `docs/auto-business-v2.2/execution-capability.md`
8. `docs/auto-business-v2.2/resource-ownership.md`

Supporting (non-binding): implementation design `docs/auto-business-v2-design.md`, master plan `docs/superpowers/plans/2026-12-24-auto-business-v2.2.1-full-implementation.md`, module plans under `docs/superpowers/plans/`, SDD ledger `.superpowers/sdd/2026-12-24-auto-business-console-pilot/progress.md` (including all `Ruling:` lines), deployment evidence in the same ledger (Task 24 entry).

## Scope

- Repos: fusion-console, factory-ai (local checkout), fusion-cowork, fusion-harness, fusion-osagent, fusion-browser, fusion-gateway surfaces touched by the plan.
- Working tree only (no commits exist; diff vs HEAD includes untracked files).
- Local/test deployment claims only; production ownership activation, real bids, employer messages, payments, and publication are separately gated and must be reported as inactive/unverified, never inferred from fixtures or tests.

## Evidence matrix

Machine-readable matrix: `2026-12-24-auto-business-v2.2.1-audit-matrix.csv`
Columns: `requirement_id,source_doc,clause,code_entry_point,runtime_route,test_red_first,test_regression,deployment_evidence,result,artifact_path`
Result vocabulary: `pass | fail | not_externally_verifiable | deferred`.

## Step 1 — Requirement-per-row matrix

Matrix: `2026-12-24-auto-business-v2.2.1-audit-matrix.csv` — 85 rows: **73 pass / 6 fail / 5 not_externally_verifiable / 1 deferred**.

Counts per document (rows): main design 36, access-policy 12, commercial-store 7, state-transition 7, operation-recovery 8, outbound-compliance 15, execution-capability 8, resource-ownership 14.

`pass` was only given where both a code entry point and runtime wiring exist (HTTP route / RPC method / daemon schema / CLI+data evidence). `test_red_first` is recorded as "ledger L<n>" — the SDD ledger claims RED→GREEN per task; this audit did not observe the RED runs themselves (no transcripts exist).

The 6 fails:

| Row | Clause | Why it fails |
|---|---|---|
| D-04 | design §2 "default acquisition cycle 120 minutes" | `scripts/freelancer_scout.py:323` defaults `--interval` to 1800 s (30 min), not 7200 s |
| D-08 / AP-06 | design §2/§3 + contract 01 "no_llm / strict-local / unknown-scope / restricted materials blocked before pilot import" | No gate exists: `internal/server/businesspilot.go` `PilotAdmitLead` classifies fit/budget only; `scripts/pilot_import.py` has no material-scope check |
| D-17 | design §4 EV = P(win)×[P(paid\|win)×R − C] − B with scenario ranges | No EV computation exists anywhere in `web/src/business/`, `internal/server/`, or `scripts/` |
| D-18 | design §4 tiered-commission quote binding (client_ref, billing period, cumulative amount, rate version) | Not implemented |
| ST-04 | contract 03 "local Adapter, cowork, agent-studio each verify stop interface; record request/receipt/terminal-state/cost" | cowork verified (correlation.py); agent-studio and the console local adapter have no stop-evidence recording |

Notable not_externally_verifiable rows: D-02 (auto-start continuity is a runtime behavior claim), D-06 (P1B platform-side PR/maintainer screens need live data), AP-10 (live unauthorized-outbound probe not performed), AP-11 (inference-end cache behavior not observable from the gateway), RO-13 (credential rotation never performed). Deferred: D-05 (P1A PeoplePerHour/Guru stage not reached).

## Step 2 — Review Focus classes

### (a) UTC / expiry / period / identity boundaries

- Policy expiry is a strict UTC-second comparison with no cleanup-task dependency and no historical fallback: `factory-ai/internal/accesspolicy/service.go:151-154` (`policy.ExpiresAt <= now.UTC().Unix()` → reject). Single active version is a partial index on explicit `status='active'`, not a dynamic-time index — matches contract 01's "not in a partial index using dynamic time" (`migrations/0009_access_policy.sql:23-25`).
- Ledger pools are period-scoped with settlement against the original pool and original FX snapshot; late settlement does not rewrite history (`internal/ledger/settle.go:69-103`, `fx.go`). The contract's worked example (reserve 6000 / actual 6350 → settle 6000, overrun 350, release 0) is implemented as `overrun := actual − frozen − fxDelta` clamped at 0.
- Daily business report is scoped to one UTC calendar day with immutable `first_seen_at` (`internal/server/businessdaily.go:16,63-86`; test asserts a re-imported later `first_seen_at` does not move the first-seen day).
- Review/receipt/reconcile windows are explicit constants (7200/120/7200 s, `internal/operations/types.go:41-43`) with an overdue sweep that escalates to `manual_verify` rather than auto-closing (`operations/reconcile.go:105-124`).

No boundary violations found. One cosmetic edge: console tenant default `"default"` (`businesscommercialclient.go:65-70`) — mismatch is rejected locally 403 (fail closed), which is acceptable but means a misconfigured tenant silently names a different tenant on a different console; ledger L10 records the same risk.

### (b) Adversarial bytes / truncated writes / hostile archives

- Archive scanner streams, counts entries against caps, blocks on encrypted/unreadable archives, links and special files, never trusts headers (`internal/compliance/artifacts.go:178-296`); depth gate with a single SOW-declared extra layer (`artifacts.go:165-174`, `scanGzip` multistream off at 287-296).
- Junk metadata and host paths blocked at every level including binary metadata (`artifacts.go:103-119`); `.env*` default-block with exact-name exceptions and full-file credential scanning (`patterns.go:48-50`).
- Amount parsing handles the contract fixtures (German `1.500,00 EUR`, Japanese `50万円`) and blocks unresolvable amounts (`scan.go:296-316`).
- Pilot journal: single `Write` per line under `O_APPEND`, fsync before confirm, torn/malformed line quarantined and cursor not advanced (`internal/server/businesspilot.go:86-121`). Live journal audited: 40 events, 0 malformed.
- Evidence publish: `.tmp` same-fs → length+SHA-256 verify → fsync → atomic no-overwrite publish → parent dir fsync → only then commit reference (`internal/evidence/publish.go:57-71`).
- Mail: header-only routing fetch (`BODY.PEEK[HEADER.FIELDS ...]`) before any body; vanished-message headers counted skipped-by-policy, not silently dropped (ledger L40 ruling).

No gaps found in this class.

### (c) Concurrent independent processes / restarts

- Store: WAL + FK + busy-timeout, single write connection, `synchronous=FULL` per connection (`internal/store/store.go:48,71`); writes are version-conditional `UPDATE ... WHERE state=? AND no_redispatch=0` with exactly-one-row semantics (`operations/dispatch.go:62`, `manual.go:100`, `preflight.go:52-60`).
- Cross-process mutual exclusion for legacy entries: account locks plus a persisted epoch floor the executor cannot self-renew (`scripts/freelancer_execution_guard.py:71-88`; `internal/server/server.go:61-64`).
- Restart safety: cowork correlation is a durable store where a tombstone beats everything including input comparison, and a post-restart start against a tombstone refuses (`fusion-cowork/fusion_cowork/server/correlation.py:200-202,297-315,345`).
- Console pilot review tracker is in-memory (ledger L32 ruling) — a restart re-arms the award gate, which is the fail-safe direction; acceptable for the pilot phase but must become durable before P2.

### (d) Partial downstream capability / unknown cancellation

- Cancel-first persistence: authorized cancel with task absent commits `cancel_tombstone` before confirming; late/retried/restarted starts refuse (`correlation.py` above). This is exactly contract 03's fault test (cancel → restart → deliver same start twice → zero starts).
- `start_unknown` paths return without blind redispatch and demand key-based lookup (`internal/production/executor.go:96-111`).
- Lease revocation bans the epoch globally first, then idempotent downstream cancel; endpoint restart invalidates old queues (`os_agent/lease_worker.py:66-104`, `lease_adapter.py`, `LeaseQueue.swift:139-156`). Quarantine lifts only with operator review AND drained queues.
- DOM file-select is hard-`unsupported` (`CDPServer.swift:1016-1019`) so an empty ack can never count as upload; P4 acceptance verifies upload receipts against the fixture site, rejecting DOM-ack-only (`os_agent/p4_acceptance.py`).

### (e) Honest time / currency / economics

- Report splits cash profit vs economic contribution and surfaces time completeness rather than inventing precision (web `CommercialPanel.tsx` report section; browser-verified Task 16, ledger L19).
- Hourly return computed only from exact minutes; lower-bound-only labor never produces a precise hourly figure or ranking (web `operations.ts`, per design §9 bounds rule; tests in `web/test/business-commercial.test.ts`).
- Post-paid reversal appends a negative entry; `payment_confirmed` never overwritten (`internal/ledger/types.go:26-31`, `payments.go`).
- FX differences are recorded as `fx_adjustment`, never folded into overrun (`settle.go:18,69-73`); provisional rates flagged (`fx.go:24-31`).

Gap: because EV (D-17) and tiered commission (D-18) are absent, the *decision-support* half of §4 economics is not honest — it is missing. The accounting half is implemented.

## Step 3 — Runtime wiring inspection

- **factory-ai sole commercial authority**: 24 console routes proxy to 24+ daemon RPC methods (`internal/server/businesscommercialclient.go:35-60` ↔ `factory-ai/internal/rpc/commercial.go` method literals verified: policy.authorize/publish, commercial.bid/delivery/external_action/freeze/register_production/transition, operation.*, compliance.*, ledger.*, ownership.*, production.*, business.report). Reads degrade to `{"source":"offline"}`; mutations fail visible 502 with the daemon message. Daemon owns the SQLite schema (migrations 0009/0010/0021) — the console adds no commercial tables (`git diff internal/store/store.go` contains no commercial DDL).
- **Console stores no hidden commercial state**: the only console-side durable business artifact is the pilot journal (design-mandated, single-writer, manual facts only — 40 `g1_decision` events audited on disk). Bid/delivery/operation/ledger/policy state lives exclusively in the daemon. Console pilot review tracker is in-memory (ledger L32).
- **Executor durable correlation**: cowork exposes a durable `(tenant_id, run_id)` registry with tombstones (`fusion_cowork/server/correlation.py:88+`); factory-ai registers frozen production versions and maps correlation to executor runs (`internal/production/correlation.go`, `registration.go`); the cowork runner wires `production_register` as a station executor before any build (`fusion_cowork/factory/runner.py`, ledger L49).
- **Gateway route/cache behavior**: task-policy bindings fail closed (unknown scope, missing tenant/run_id/policy_version, missing no_cache all rejected — `taskpolicy.go:60-80`); `no_llm` returns before provider selection (`task_policy.go:111-114`); `local_only` restricts to the local backend class with the explicit comment that a loopback-looking URL on a cloud decision never counts as local (`taskpolicy.go:84-91`); `no_cache` marks the request context so exact and semantic cache sites bypass (`semantic_cache.go:157-163`, `task_policy.go:31-42`). Caveat: this protects managed dispatch via `X-Fusion-Task-Policy`; the older header-only `X-Fusion-Privacy: local_only` pin blocks public cloud but is not a task binding — consistent with the design doc §3 caveat, not a violation for managed dispatch.
- **GUI downstream checks are real, not decorative**: gates run at three points (enqueue, dequeue, pre-effect) in both osagent (`lease_worker.py:99-104`) and the browser (`LeaseQueue.swift` gates; CDP `dispatch()` wraps `Input.*` and `DOM.setFileInputFiles`, error `-32000 lease_denied`); `Lease.banEpoch`/`Lease.revoke` are live CDP methods (`CDPServer.swift:1001-1013`). The P4 fixture-site acceptance (18 tests, rerun per ledger L96) drives the real chain including injections.
- **Immutable evidence/ledger**: evidence publish is fsync-then-atomic-no-overwrite (`evidence/publish.go`); ledger entries are idempotent append-only keyed by source-fact id (`ledger/settle.go:102` idempotency key suffixes; `payments.go` append-only facts). Deployment artifacts verified: `webdist/index.html` sha256 `c0c1ee3c…72417b` and `bin/fusion-console` sha256 `70ce708f…b237ef` both match ledger L93 exactly; served bundle `index-am-ihVVB.js` present in webdist.

## Step 4 — No commercial side effects / no false activation

Verified from on-disk state (read-only inspection, 2026-12-25):

- **Production ownership inactive**: `~/.fusion/fusion-console/business-team/ownership/` contains only `freelancer_account/` with a single `.state.json.lock` and **no issued lease document** — no active ownership epoch for any resource. No `imap` lease exists.
- **No commercial mutations**: pilot journal holds 40 events, all `kind=g1_decision` (manual facts), no bid/submit/dispatch/payment event kinds. Factory-ai daemon is not recorded as holding any live commercial state in the audit window (no dispatch/ledger activity claimed; ledger L99 explicitly scopes the wave to local/test).
- **Scout stayed bounded read-only**: `business-team/scout/live-verification-2026-12-25.md` records EXAMINE + BODY.PEEK only, 20/20 skipped-by-policy (unowned fail-closed), zero body fetches, zero mailbox mutations, cursor 20, `skipped_by_policy_count=20` cumulative; Freelancer API read of 16 projects with the honesty note that 130 pre-existing records are not claimed as new.
- **P4 fixture acceptance never reported as real**: `docs/auto-business-v2.2.1-p4-acceptance.md` and ledger L76/L96 describe loopback-only fixture-site receipts with `source=fixture` on every response; no claim of real client acceptance or payment appears anywhere in the ledger or READMEs.
- **Not externally verifiable from this machine**: absence of real outbound email/messages/bids on the platforms themselves (Freelancer employer messages, Algora bounty claims, any PR publication). Nothing in the ledger or data dirs claims them; the audit found no evidence any occurred, but platform-side absence cannot be proven locally, so these external facts remain unestablished rather than disproven.

## Step 5 — Re-graded findings and fix wave

This audit only re-grades; per the task constraints nothing is fixed here — the fix wave is a separate pass.

### Critical

None. No finding shows a false activation claim, a commercial side effect, or an enforcement hole in an active guard path (all guards reviewed are wired and fail closed).

### Important

1. **D-08 / AP-06 — no material-scope gate at pilot import** (design §2/§3; contract 01 "materials with `no_llm`, strict local-only, unknown scope, or restricted data must be intercepted before pilot import"). `internal/server/businesspilot.go:215-233` classifies only fit/budget; `scripts/pilot_import.py` has no scope check. User effect: restricted or no_llm material could enter the pilot journal and later feed model-assisted steps without the contract-required interception.
2. **D-17 — EV decision support absent** (design §4 EV formula, scenario ranges, sample size). No implementation in `web/src/business/`, `internal/server/`, or `scripts/`. User effect: bid/no-bid decisions get no expected-value or sample-size framing, so the "verify payback first" primary metric lacks its quantitative instrument.
3. **ST-04 — stop-interface evidence recording missing for agent-studio / console local adapter** (contract 03: "local Adapter, cowork, agent-studio each verify the stop interface; record the four evidence items: request, receipt, actual terminal state, final cost"). cowork is implemented and tested; the other two executors record nothing. User effect: a frozen run against those executors cannot produce the four-item stop evidence contract 03 requires before budget release.
4. **D-18 — tiered-commission quote binding absent** (design §4: commission tier binding to tenant/platform/account/client_ref/period/cumulative/rate version; conservative-rate flagging). User effect: any future quote with tiered platform fees has no mechanism to bind rates to verifiable inputs, inviting wrong fee math. (Graded Important because quoting is the next pilot stage; no current case is affected.)

### Minor (explicitly deferred)

- **D-04** — scout default `--interval` 1800 s vs design's 120-minute default cycle (`scripts/freelancer_scout.py:323`); one-line default change or explicit operator flag.
- **Console pilot review tracker is in-memory** (ledger L32 ruling) — restart re-arms the award gate (fail-safe); must be durable before P2.
- **Console tenant default `"default"`** (`businesscommercialclient.go:65-70`) — mismatch fails closed, but a silent default tenant invites cross-console confusion; consider requiring explicit config.
- **AP-11 inference-end cache** — gateway enforces no_cache on its own cache sites; proving the inference engine retains nothing requires an upstream check outside this audit's reach.

## Step 6 — Final report

**Implemented and deployed (verified):** the full factory-ai commercial plane (policy/commercial/operations/compliance/ledger/ownership/production, migrations 0009/0010/0021) behind 24 wired console routes; console pilot journal with fsync + quarantine + P1A/P1B admission gates that never call `run.dispatch`; `pilot_import.py` idempotent P2 import; header-first bounded read-only mail collection with policy-gated bodies, quarantine, and contiguous cursors (live-verified fail-closed); ownership declaration CLI + execution guards on legacy entries (epoch floor, cannot self-renew); gateway task-policy binding with no_llm/local_only/explicit scope checks and physical no_cache bypass; cowork durable correlation with cancel-first tombstones; osagent lease workers (per-lease subprocess, three-gate lease checks, epoch ban, quarantine, pgid-scoped kill) and fusion-browser lease-gated CDP with `setFileInputFiles` hard-unsupported; P4 fixture-site acceptance harness (18 tests, rerun green); cutover/rollback state machine; production registration/isolation/dependency/scan gates. Deployment evidence: build checksums match ledger L93 (`c0c1ee3c…` webdist, `70ce708f…` binary), smoke PASS, e2e PASS, all suites green per ledger L92.

**Failures (must fix):** D-08/AP-06 material-scope gate; D-17 EV support; ST-04 stop-evidence for agent-studio/local adapter; D-18 tiered commission; D-04 scout default interval (minor).

**External facts NOT established** (must not be inferred from fixtures/tests): any real client acceptance, real payment or income, real hourly return, real bid placed or employer message sent, bounty claim, PR publication, real cutover or credential rotation, live P1B platform screening, live unauthorized-outbound probe, inference-end cache retention. All acceptance/payment data in this wave is fixture-sourced (`source=fixture`); the live Scout run was bounded read-only and produced no body fetches.

**Deferred:** D-05 (P1A PeoplePerHour/Guru stage — pilot not reached; no parser built, consistent with "start with a single source first").

**Rulings weighed from the ledger** (agree unless noted):
- L8 policy-view-as-authorize-proxy — agree; documented divergence risk is the right tradeoff until a read RPC exists.
- L10 tenant default "default" — agree with the fail-closed mismatch, but flagged Minor above.
- L28 P1B self-registering award review — agree; closes a vacuous-gate hole.
- L32 in-memory review tracker — agree for pilot phase; flagged Minor with a P2 precondition.
- L38 no-per-message-log scope — agree; uid-only log lines are operator-auditable and content-free.
- L40 vanished-header counted skipped-by-policy — agree, bounded by quarantine.
- L51/L53 start-gate placement and frozen-manifest policy binding — agree; re-validation at Start would duplicate the mutation gate.
- L55 production_register as station executor — agree with the noted deployment-side caveat (a no-op default executor would silently weaken the gate if deployed unwired — this belongs on the P3 checklist).
- L63/L64 freeze-vs-delivery separation, receipts as records with UI-level gating — agree for the pilot; enforcement currently lives in the UI layer, so any non-console client would bypass it until server-side gating lands (noted as watch item, not a violation of the pilot plan).
- L72-74 browser lease binding optional + epoch strictness at endpoint restart — agree; matches the contract's restart clause.
- L81 duplicate_click single-gated-pass oracle — agree; site counter is a legitimate effect oracle.

**Status: INCOMPLETE.** Blockers (exact):
1. Contract 01 / design §2-3 material-scope gate absent (D-08/AP-06).
2. Contract 03 stop-evidence recording absent for agent-studio and the console local adapter (ST-04).
3. Design §4 EV computation and tiered-commission binding unimplemented (D-17, D-18).

All three are unimplemented contract/design clauses; no false activation claim was found. Fix these in the next wave, then re-audit rows D-08, D-17, D-18, ST-04 (and D-04) before flipping to COMPLETE.

## Step 7 — Fix wave re-audit (2026-12-25)

All four Important blockers and the D-04 minor were fixed with RED→GREEN TDD and re-audited:

- **D-08 / AP-06 — material-scope gate**: `internal/server/businesspilot.go` `materialScopeBlocked` (new `blocked_scope` decision for `no_llm` / `local_only` / restricted flag / unknown-or-unregistered scope; allowlist mirrors the gateway task-policy vocabulary) plus `scripts/pilot_import.py` `filter_scope_blocked` (blocked events excluded from totals and opportunities, listed in the report's `scope_blocked` section). Tests: `TestPilotAdmissionBlocksUnapprovedMaterialScope` (Go, 5 subtests + cleared path), `MaterialScopeTests` (Python, 4). Console Go 844/844; scripts 263 OK.
- **D-17 — EV decision support**: `web/src/business/ev.ts` (`evBid` = P(win)×[P(paid|win)×R−C]−B; `evBounty` = P(reward)×R−C−B; probability validation; deterministic scenario range low=0.5×, high=min(1, 1.5×); `MIN_SAMPLE_SIZE=10` with sample-size framing when insufficient). Wired as an advisory "EV 决策支持" section in CommercialPanel; never decides a bid. 8 bun tests; suite 57/57; tsc clean. Ruling: threshold 10 chosen by implementer — design names no number.
- **ST-04 — stop evidence**: console local adapter `internal/agent/stop.go` + `EventStopEvidence` emitted before `done` on every forced stop (context cancel / timeout / budget cap), carrying request, group-kill receipt, actual terminal state, final cost; dispatch loop logs the record. agent-studio `agent_runtime/stop_evidence.py` persists the four items to `<home>/stop_evidence.jsonl`, wired into `agent.cancel_task` which now awaits the actual terminal state instead of trusting a status flip. cowork was already implemented. Tests: 4 Go + 3 Python (agent handlers suite 41 passed).
- **D-18 — tiered-commission quote binding**: factory-ai `internal/ledger/commission.go` `BindCommissionQuote` — required binding fields (tenant/platform/account/client_ref/period/as-of/rate-rule version) fail visible; marginal band computation across the cumulative boundary (cumulative nets refunds); verified minimum-fee floor; missing history → conservative top-band rate flagged `ConservativeEstimate`; no tiers → `RequiresG1Review` with zero commission. 7 tests; factory-ai 602/602; gofmt/vet clean.
- **D-04 — scout interval**: default `--interval` now 7200 s (120 min) per design §2; test updated. Freelancer scout suite 33 passed.

**Re-audit verdict: COMPLETE** for the previously failing rows (D-04, D-08, D-17, D-18, ST-04, AP-06). Remaining deferred minors unchanged (in-memory pilot review tracker; console tenant default; AP-11 inference-end cache proof; factory-ai Task 10 R1–R5 and earlier deferred lists).
