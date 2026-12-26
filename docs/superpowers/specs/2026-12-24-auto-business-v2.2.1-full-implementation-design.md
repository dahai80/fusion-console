# Auto Business V2.2.1 Full Implementation Design

2026-12-24 · Implementation design for the approved main design and all seven contracts.

## 1. Intent and binding scope

Implement every V2.2.1 capability end to end in the components named by the approved documents, wire it into the Console workbench and the intended local/test runtimes, verify it, and perform a fresh requirement-to-runtime audit.

The source documents remain binding and unchanged:

- `docs/auto-business-v2.2-design.md`
- `docs/auto-business-v2.2/access-policy.md`
- `docs/auto-business-v2.2/commercial-store.md`
- `docs/auto-business-v2.2/state-transition.md`
- `docs/auto-business-v2.2/operation-recovery.md`
- `docs/auto-business-v2.2/outbound-compliance.md`
- `docs/auto-business-v2.2/execution-capability.md`
- `docs/auto-business-v2.2/resource-ownership.md`

This document resolves implementation choices only. It does not relax any gate, permission, isolation, receipt, accounting, or recovery requirement. A requirement conflict requires explicit user confirmation before changing a source document.

## 2. Approaches and decision

### A. Continue extending Console first

This would reuse current JSONL evidence and watcher paths fastest, but places commercial authority, budget settlement, lifecycle recovery, and cutover in the wrong component. It also leaves multiple competing writers. Rejected.

### B. Implement all repositories independently, integrate last

This maximizes parallel coding but delays interface proof and makes per-resource cutover unsafe. Rejected.

### C. Authority-first, vertical integration, per-resource activation — selected

Build factory-ai policy, commercial, compliance, ledger, recovery, and ownership foundations first. Prove downstream correlation/cancellation and gateway enforcement next. Then integrate Console pilot/workbench, P1 collection/import, isolated production, and P4 GUI workers in dependency order. Activate only controlled local/test resources after their failure matrix passes; preserve authorized existing Freelancer behavior until its explicit resource cutover.

This follows the named ownership boundaries and makes each increment testable without presenting an off switch as full deployment.

## 3. Goals

- Every contract rule has a production implementation, a failing-first regression, an API or runtime wiring point, and final audit evidence.
- factory-ai is the sole P2 authority for commercial state, intent exclusivity, operation transitions, ledger entries, approvals, compliance, production registration, and new ownership leases.
- Console supplies authenticated human decisions, pilot facts, final-package inspection, receipts, labor facts, and operational views. It does not invent commercial authority or external success.
- P1A/P1B support real human-led imports and deterministic/local-isolated work without `run.dispatch`, unapproved material ingestion, automatic claims, pushes, PRs, or bids.
- Executors persist correlation-key mappings before starting work, support lookup and cancellation, and honor cancel-before-start tombstones across restart.
- Gateway enforces trusted task-policy bindings, exact model/backend scope, physical local routing where required, and cache/no-retention gates before inference.
- Production uses isolated dependency resolution, vulnerability snapshots, offline builds, independent acceptance, immutable artifacts, and separate notification/upload/delivery/acceptance/payment evidence.
- GUI work uses one lease-owned worker/process group per active lease, downstream epoch/step validation, cancellation, quarantine, and real effect receipts.
- Deploy the completed local/test control plane and Console integration, run end-to-end acceptance, then commission an independent full audit.

## 4. Non-goals and anti-goals

- No Upwork account verification, collection, bidding, or enablement.
- No automatic, batch, or scheduled bidding. No weakening of per-project G1.
- No automatic bounty claim, Git push, PR creation, employer negotiation, payment action, refund, or external publication.
- No mailbox write, move, mark-read, rule creation, or full-body fetch before routing and permission.
- No test fixture reported as a real client, award, acceptance, payment, income, or hourly-return result.
- No production ownership activation without the required resource cutover and operator authorization.
- No model decision for eligibility, amount, permission, deterministic compliance, acceptance, or payment.
- No commits, pushes, PRs, releases, or external issues without explicit authorization.
- No global cutover, history rewrite, destructive cleanup, or overwrite of unrelated worktree changes.

## 5. Repository responsibilities and file structure

### 5.1 factory-ai: authoritative commercial control plane

Add focused packages, then register their RPC methods in the existing service and `cmd/factory-ai` wiring:

- `internal/accesspolicy`: strict versioned policy model, publication, revocation, expiry, use-time validation, model scope intersection, retention holds, purge planning/tombstones.
- `internal/commercial`: bid/delivery/external intents, business transitions, disputes, change review, accepted milestones, and aggregate versions.
- `internal/operations`: reservation, read-only preflight binding, `BeginDispatch`, `BeginManualHandoff`, reconciliation, deadlines, and atomic receipt handling.
- `internal/compliance`: deterministic Tier 1 scanner, stable Tier 2 findings, acknowledgement delta, version-bound passes, final-byte recheck, bounded archive traversal.
- `internal/ledger`: per-asset pools/reservations, FX snapshots, settlement/release/overrun/FX adjustments, payment/reversal entries, idempotent facts.
- `internal/evidence`: exclusive temporary files, hash/length checks, file and parent-directory sync, no-overwrite atomic publication, orphan/quarantine handling.
- `internal/production`: unique production registrations, correlation lifecycle, executor adapters, isolation manifests, build versions, verification/acceptance records.
- `internal/ownership`: resource records, publisher restrictions, drain/cutover/rollback state, lease renewal/revocation and fail-closed snapshots.
- `internal/report`: extend existing reporting with UTC facts, labor quality, settlement, refunds/reversals, net contribution, completeness, and no-ranking rules.
- `internal/store/migrations`: forward-only commercial schema, indexes, foreign keys, migration checks, secure-delete and synchronous-full verification.

RPC surfaces use strict JSON decoding and the existing JSON-RPC error conventions. Names are grouped as `policy.*`, `commercial.*`, `operation.*`, `compliance.*`, `ledger.*`, `production.*`, `ownership.*`, and `business.report.*`. Existing pipeline RPC behavior remains compatible unless a contract explicitly supersedes it.

### 5.2 fusion-console: workbench, pilot journal, collection, deployment

- Add `internal/server/businesscommercialclient.go` for strict factory-ai RPC projection; mutations fail visible and never degrade to demo success.
- Add `internal/server/businesspilot.go` for single-writer tenant event journals, duplicate import, conflict detection, time/cost facts, P2 migration locks, and retention.
- Add workbench handlers for policy-backed G1/G2/G3 decisions, operation preflight/handoff/reconcile, isolation/build/acceptance evidence, labor entry, freeze/dispute, and settlement.
- Extend `web/src/team/BusinessWorkbench.tsx` and focused components rather than creating another business console. Show source health, policy/review blocks, pending human actions, verification state, receipts, incomplete labor, and commercial reporting without implying external success.
- Add `scripts/pilot_import.py` and deterministic P1B admission checks. P1 imports store only explicitly permitted fields/references and never dispatch production runs.
- Refactor `scripts/freelancer_email.py` into header routing, authorized body retrieval, cursor/quarantine persistence, and policy counters while retaining the existing canonical evidence schema and store lock.
- Preserve the existing authorized Freelancer award-to-Builder behavior behind its current ownership guard until that resource completes factory-ai cutover.
- Update bilingual README deployment/operator instructions and the final acceptance matrix.

### 5.3 fusion-cowork and executor adapters

- Add a persistent correlation registry keyed by `(tenant_id, run_id)` with canonical `input_hash`, executor run ID, start state, terminal state, cancellation evidence, and `cancelled_tombstone`.
- Start, lookup, and cancel serialize on that key. Same key/same input is idempotent; same key/different input fails. Cancel-before-start survives restart and blocks later duplicate starts.
- Start-response loss enters `start_unknown`; factory-ai looks up by correlation key and never blindly retries or changes executor.
- Cancellation propagates to actual execution and records request, receipt, terminal state, and final cost separately. Late results remain evidence/cost only and cannot unfreeze or qualify delivery.
- Validate the same semantics for the local adapter and agent-studio integration; unsupported backends remain excluded from unattended production and report that fact.

### 5.4 fusion-gateway and harness

- Add authenticated trusted task binding containing tenant, run/correlation ID, policy/version, model scope, allowed physical backends, privacy, cache, and expiry.
- Harness admits and issues only policy-derived bindings. The gateway resolves the binding server-side; client-supplied labels cannot widen or replace it.
- Reject missing, forged, expired, revoked, mismatched, or unsupported bindings before provider traffic. Tasks, children, summaries, retries, and fallbacks inherit the intersection.
- `no_llm` is enforced before dispatch and again at the gateway. `local_only` with a physical MLX requirement selects only verified loopback backends; LAN/cloud fallback is forbidden.
- `no_cache` disables gateway response/prefix reuse and requires an inference capability proving no persistent KV/retention for every reachable backend, including retries. Unknown capability fails closed.
- Tests remove and alter labels, exhaust local nodes, force retry/fallback, and assert zero unauthorized provider requests.

### 5.5 fusion-osagent, fusion-browser, and GUI execution

- Supervisor spawns one short-lived worker per GUI lease with `start_new_session=True`, a unique session/epoch/lease binding, bounded lifetime, heartbeat, ownership registry, and complete child/process-group reaping.
- Workers cannot launch persistent applications. Only Supervisor creates/registers/destroys managed apps, browser instances, and sessions.
- Commands carry `session_id, epoch, lease_id, operation_id, step_id, expires_at`; browser and AX/input execution endpoints check at enqueue, dequeue, and immediately before effect. Duplicate steps do not replay and restart invalidates old queues.
- Revocation first bans the epoch, then sends idempotent cancel to every downstream, clears pending work, and distinguishes cancelled/effected/unknown. Timeout or uncertainty quarantines only the session.
- Selection, upload, submission, notification, acceptance, and payment use distinct receipt validators. Empty file-input acknowledgement remains `unsupported`; it never becomes upload or delivery evidence.
- Own-site fixtures test paused dequeue, worker death, revocation, late clicks, focus loss, empty success, wrong attachment, and upload-success/submit-failure. No external-site automation is used for these tests.

## 6. Detailed runtime contracts

### 6.1 Policy, retention, and purge

Only an active, unrevoked, strictly unexpired version is usable. Publication retires the prior version and activates the expected new version in one transaction. Every acquisition, handoff, dispatch, and effect rechecks it.

The policy evaluator computes the intersection of tenant, platform, account, channel, action, source contract, model scope, backends, and quotas. Missing permission never inherits from another action. Model use remains blocked until gateway enforcement is deployed and verified.

Sensitive writes verify `secure_delete=ON` before insertion. Purge jobs are resumable and cover references, derived artifacts, indexes, WAL, checkpoints, snapshots, and expiry-scoped backups. A legal hold records its basis, owner, review, and expiry; a conflict with a mandatory purge deadline stops automation for authorized human resolution. Physical SSD/snapshot erasure is never claimed from logical deletion alone.

### 6.2 Intent, operation, and state authority

Implement the contract schemas and additional immutable binding/evidence columns through migrations, not example-only tables. Foreign keys and partial unique indexes are backed by explicit state transition checks and affected-row assertions.

Accepted delivery occupies its milestone permanently. Rejection or withdrawal creates a new round only with evidence. Upload, submit, and notify have separate action keys; successful effect keys never become reusable. One intent has one live operation. Terminal states are evidence-driven, never inferred from approval expiry or missing remote search results.

Dispute/change/cancel transitions run against the same aggregate version as dispatch/handoff. Already accepted milestones do not regress. Accepted-unpaid contracts retain permitted read-only payment reconciliation while new production/outbound effects freeze.

### 6.3 Compliance and approval

G1, G3, and final preflight scan the actual rendered payload and final artifact bytes. Tier 1 always runs deterministically and cannot be overridden. Tier 2 produces stable findings; approval stores `acknowledged_review_ids` and binds operator, operation, target, payload hash, policy, and validity.

Final verdict is block first, then `current_review_ids - acknowledged_review_ids`; a nonempty delta requires review. A rules-only update reruns checks and preserves approval only on a clean equivalent pass. Any target/content/policy/contract change invalidates it. Both begin methods compare the current rules version and final payload hash conditionally.

The scanner covers structured locale amounts, exact account/currency/deadline slots, forbidden contact/payment/credential patterns, host paths, environment files, links/special files, collisions, traversal, changing hashes, binary metadata, archive nesting, and shared streaming limits. Unreadable/encrypted/unknown content blocks rather than passing by exception.

### 6.4 Ledger and economic reporting

Every multi-asset reservation succeeds or rolls back as a unit. Pools and periods are immutable references on settlement. FX uses a fresh quote, an explicitly allowed cache no older than 72 hours marked provisional, or a G1-bound operator snapshot. Missing FX blocks only operations that require conversion.

Settlement consumes the original reservation first, records excess as `overrun_debit`, releases only confirmed unused balance, and posts actual FX differences separately. Negative available balance trips new reservations but never suppresses cost recording. Duplicate external facts are idempotent by source fact ID and allocation/entry type. Payments and reversals append; they never overwrite history.

UTC reports separate first-seen, confirmed submission, awards, completed Builder projects, and rework. Labor records exact/estimated/lower-bound quality and deduplicates handling events. Cash profit, economic net contribution, refunds, reversals, acquisition costs, and production costs remain distinct. Missing or lower-bound hours never yield an exact hourly rate or ranking.

### 6.5 Shared IMAP and live failure closure

The collector uses `EXAMINE`, ordered `UIDVALIDITY + UID`, and `BODY.PEEK[HEADER.FIELDS ...]`. Routing permission precedes body retrieval. Disallowed or unowned mail produces no body/header/summary/per-message persistence; only an atomic skipped counter advances.

Only the continuous prefix of stored, explicitly skipped, or quarantined UIDs advances. Network/truncation/permission/storage failures do not increment structural parse failures. Three consecutive identical structural fingerprints for the same parser version quarantine without source content. UIDVALIDITY change stops automatic rescan and requires baseline reconciliation.

The recorded live Scout failure is resolved separately: the API `URLError` gets bounded transport diagnostics and no success claim; the cross-UIDVALIDITY identity conflict is investigated against mailbox/folder identity and cursor scoping. Collection cannot report success while either source reports an error. Historical evidence remains untouched unless an authorized, verified migration proves identity.

## 7. Isolated production and acceptance

Each production version freezes SOW hash, target OS/architecture/libc/runtime ABI, base image digest, dependency declaration hash, input hash, budget reservation, and correlation ID.

`deps-resolve` reads only reviewed declarations, allows only approved package origins, disables install scripts/unapproved source builds, verifies digests/licenses, and publishes an immutable target-specific lock/cache. No macOS host cache is reused for Linux artifacts.

Vulnerability scanning uses a separately synced, checksummed, time-bounded database and pinned scanner. Offline empty scans must be proven before use. Baseline and changed dependency sets use the same snapshot; new/worsened, prohibited, or unapproved high-risk findings block. Missing/expired/incomplete scans stop.

Builds run with no network, read-only lock/cache, isolated writable output, no host credentials/desktop/production access, trimmed host paths, and no bytecode/cache artifacts. Dependency additions require review, a new immutable lock/cache, rescan, and offline restore. At most two additions per work milestone; changing run IDs does not reset the count. Changed managed inputs create a linked build version and retain cumulative cost.

An independent Acceptor cannot modify the SOW/test baseline. It verifies integrity, reproducibility, regression, each acceptance item, and final hashes. G3 reopens the final package, reruns compliance, and binds `sow_hash + build_id + verification_hash + artifact_hash`. Notification alone never marks delivery, acceptance, or payment.

## 8. Cutover, rollback, and deployment

Inventory Go, HTTP, CLI, Python, watcher, cron, and launchd entry points before changing ownership. Existing P0 guards remain active.

For each resource: back up and reconcile history; run factory-ai read-only shadow comparison; stop acquisition; drain work; reconcile receipts/reservations; disable old manual/scheduling publishers; revoke old epochs; prove old credentials/entry points cannot act; then issue a new factory-ai epoch. Old publishers cannot regain authority by writing a larger epoch. Database/declaration disagreement fails closed.

Rollback targets one account/resource. Stop the new endpoint, reconcile increments, then grant a new epoch and controlled credential access only to that resource. Shared mailbox/budget ownership is never globally rolled back and historical actions are not replayed.

Deployment is staged on isolated temporary data roots first, then the intended local runtimes after suites and failure matrices pass. Console is rebuilt with the SPA and restarted only with the matching factory-ai daemon. Runtime health and negative-control checks are captured in the acceptance log. Real commercial activation remains a separate operator decision where the contracts require one.

## 9. Verification and final audit

All new behavior follows RED-GREEN-REFACTOR. Unit tests use real state/storage where practical; integration tests use real processes, UDS/HTTP wire protocols, restart, concurrency, and failure injection. Full existing suites in every touched repository must pass; any encountered failure is investigated and reported, not omitted.

The cross-repository matrix includes every acceptance item in main design section 11 plus:

- policy expiry/revocation/version race, label forgery, backend retry, no-cache capability loss;
- cross-account duplicate bid, accepted-delivery duplicate, operation double-click, lost response, preview abandonment, unknown human effect;
- rule upgrade acknowledgement delta, final-byte substitution, hostile archive, credential and path leakage;
- cross-period FX/overrun/release/reversal idempotency and incomplete labor reporting;
- prohibited mail between two permitted messages, parser isolation, non-contiguous cursor, UIDVALIDITY change;
- cancel-before-start/restart/duplicate start, start-response loss, dispute during dispatch, late results;
- offline missing package/addition cap/stale vulnerability DB/artifact replacement/independent acceptor;
- GUI queued-action revocation, late input, empty file acknowledgement, wrong receipt, quarantine isolation;
- interrupted cutover and single-resource rollback with no duplicate execution.

A fresh reviewer receives the approved documents, implementation plan, commit/diff ranges where available, test logs, runtime logs, and an explicit requirement matrix. The matrix maps each source requirement to implementation, API/UI wiring, automated evidence, deployed runtime evidence, and any genuinely external unresolved fact.

Completion requires no unimplemented contract clauses and no false activation claims. If a real external permission, client acceptance, or payment does not exist, the capability can be locally deployed and proven, but the audit states that the corresponding real commercial outcome is unverified rather than fabricating it.

## 10. Deliverables

- Cross-repository production code and migrations.
- Console workbench/API and bilingual operator documentation.
- Versioned policy/configuration examples containing no secrets.
- Own-site GUI and isolated production test fixtures.
- Full unit/integration/runtime test logs with temporary business data removed afterward.
- Deployed local/test Console and factory-ai integration using compatible builds.
- Fresh independent audit report with residuals and explicit external-permission boundaries.
