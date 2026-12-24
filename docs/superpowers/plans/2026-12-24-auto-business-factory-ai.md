# Auto Business V2.2.1 factory-ai Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Execute Tasks 1–10 in order; each task is independently reviewed before integration.

**Parent:** `2026-12-24-auto-business-v2.2.1-full-implementation.md`; its Global Constraints, Spec, and Review Focus apply verbatim.

**Repository:** `/Users/dahai/fusion/factory-ai`.

**Test baseline:** `go test ./... -count=1`. Use real temporary SQLite databases and UDS integration tests. Never print commercial payloads or credentials in logs.

### Task 1: Store integrity and versioned access policy

**Files:**
- Modify: `internal/store/store.go`, `internal/store/store_test.go`
- Create: `internal/store/migrations/0009_access_policy.sql`, `internal/accesspolicy/{types.go,service.go,retention.go}`, matching `*_test.go`

**Interfaces:**
- Produces: `PolicyKey{TenantID,Platform,AccountID,Channel,Action string; Version int64}`, `Policy`, `Service.Publish(ctx, expectedPrevious int64, draft Policy) (Policy,error)`, `Service.Authorize(ctx,key PolicyKey,now time.Time) (Policy,error)`, `Service.Intersect(a,b ModelScope) (ModelScope,error)`, `Service.Purge(ctx, request PurgeRequest) (PurgeReceipt,error)`.
- Policy fields exactly include `mode,allowed_origins,allowed_fields,retention_days,model_scope,quota,evidence_ref,reviewed_by,reviewed_at,expires_at,revoked_at`.
- `PurgeReceipt{PendingID,TombstoneHash string; Completed bool}`; receipts contain hashes/references, never source text.

- [ ] **RED:** tests prove two independent DB connections cannot publish two active versions; expiry equality rejects; revoked/old versions never fall back; `disabled/manual/read/prepare/execute` never inherit; publish rollback restores prior state.
- [ ] Run `go test ./internal/accesspolicy ./internal/store -count=1`; expect missing package/migration failure.
- [ ] **GREEN:** add migration tables/indexes for policy, holds, pending purges, tombstones, and retention references. Implement expected-version publication in one short write transaction and strict authorization. No dynamic time in indexes.
- [ ] Verify write-pool serialization, separate read pool, foreign keys, WAL, busy timeout, and per-write-connection `synchronous=FULL`; sensitive writes check `secure_delete=ON` before insertion. External I/O stays outside transactions.
- [ ] Add retention tests for minimum field/purpose periods, scoped holds with basis/owner/review/expiry, conflicting mandatory deadlines stopping automation, resumable idempotent purge, WAL/checkpoint and backup expiry evidence, shared retained references, and no physical-erasure claim.
- [ ] Add model tests for `no_llm`, explicit backends, strict loopback physical scope, `no_cache`, inheritance intersection, and unknown capability rejection. Model use is blocked until gateway proof exists.
- [ ] Run focused tests, then `go test ./... -count=1`; record output and preserve existing worktree changes.

### Task 2: Commercial state authority and uniqueness

**Files:**
- Create: `internal/store/migrations/0010_commercial.sql`, `internal/commercial/{types.go,store.go,service.go}`, matching tests

**Interfaces:**
- Produces: `CreateBid`, `CreateDelivery`, `CreateExternalAction`, `Transition`, `Freeze`, `RegisterProduction` methods on `commercial.Service`; all mutation requests carry tenant, actor, expected aggregate version, evidence reference, and idempotency key.
- States and unique keys match contract 02 exactly. Production identity is `(tenant_id,milestone_id,contract_version,build_version)`.

- [ ] **RED:** cover cross-account active-bid collision, all bid terminal exceptions, accepted-delivery permanent occupancy, new delivery rounds, external target/action separation, one live operation placeholder, and unique production registration.
- [ ] **GREEN:** production migrations add all contract columns plus immutable normalized keys, evidence, aggregate version, timestamps, parent references, and event foreign keys. Enable foreign keys and reject deletes/overwrites through the service.
- [ ] Implement version-checked transitions, affected-row assertions, same-tenant parent checks, pending-action closure checks, prior-intent same-opportunity references, and platform-permission policy checks before reopening bids.
- [ ] Add dispute/change/cancel tests: accepted milestones never regress; accepted-unpaid retains read-only reconciliation; unaccepted work freezes; late results cannot unfreeze; scope changes create milestones; rejection requires evidence and no unfinished prior round.
- [ ] Run focused tests with concurrent writers and full factory-ai suite.

### Task 3: Production correlation and executor recovery facade

**Files:**
- Create: `internal/production/{correlation.go,executor.go,capability.go}`, `internal/store/migrations/0011_production_correlation.sql`, tests

**Interfaces:**
- Consumes: Task 2 `RegisterProduction`.
- Produces: `Executor interface { Start(context.Context,StartRequest)(RunRef,error); Lookup(context.Context,CorrelationKey)(RunFact,error); Cancel(context.Context,CorrelationKey)(CancelFact,error) }`.
- `StartRequest` contains tenant/run/contract/milestone/build/executor/budget/input hash/policy binding. `RunFact` distinguishes absent/registered/started/terminal/unknown; `CancelFact` separately records request/receipt/terminal/final cost.

- [ ] **RED:** same production identity registers once; same correlation/same input is idempotent; same correlation/different input rejects; cancel-before-start writes durable `cancelled_tombstone`; restart plus duplicate late start executes zero times.
- [ ] **GREEN:** serialize start/lookup/cancel per `(tenant_id,run_id)` in SQLite before external calls. Register mapping before start. Persist tombstones before acknowledgement; no reuse of run IDs.
- [ ] Start transport loss commits `start_unknown`, then only correlation lookup is allowed. No retry or alternate executor. Freeze without executor ID still requests correlation cancellation.
- [ ] Store local/cowork/agent-studio capability status `unsupported/unverified/verified`, verified-at, environment, action, executor version, and evidence. Unsupported cancellation excludes unattended production.
- [ ] Late terminal facts append evidence and cost only. They cannot release disputed/frozen budgets or grant delivery eligibility.
- [ ] Run restart/concurrency/fault-injection tests and full suite.

### Task 4: Operation machine and human recovery

**Files:**
- Create: `internal/store/migrations/0012_operations.sql`, `internal/operations/{types.go,store.go,preflight.go,dispatch.go,manual.go,reconcile.go}`, tests

**Interfaces:**
- Consumes: Tasks 1–3 and Task 8 reservation API (define request/result in this task, implement ledger in Task 8).
- Produces: `Reserve`, `PreflightCheck`, `BeginDispatch`, `BeginManualHandoff`, `RecordPreview`, `AbandonPreview`, `Reconcile`, `ExpireReviews`.
- Operation states and channel values match contract 04. `PreflightBinding` persists the full binding listed in the design, including payload/rules/policy/contract/expected versions, epoch, and optional lease.

- [ ] **RED:** one live operation per intent, retained successful effect keys, upload vs submit vs notify distinct keys, double-click handoff has one winner, and accepted deliveries reject new operations.
- [ ] **GREEN:** reserve creates/reuses intent, consumes one human approval, atomically creates operation and reservations. Channel is immutable. Preflight is read-only except its binding record; no hidden upload/save/skill mutation.
- [ ] `BeginDispatch` conditionally updates exactly `preflight_check -> dispatch_started` and marks no-redispatch. Only the winner may execute once. Duplicate callers return state without transport retry.
- [ ] Manual preview/copy/open stays `awaiting_manual_submit`; explicit abandonment requires no contrary evidence. Handoff reruns final checks and conditionally enters `manual_handoff_in_progress`; it never grants machine send rights.
- [ ] Crash/network/empty receipt/timeout/lease loss after dispatch enters `manual_verify`. Off-channel possible human effects also enter `manual_verify`. No blind resend/channel switch; “not found” is not proof of not sent.
- [ ] Deadlines persist owner/review_due_at/receipt_due_at/reconcile_due_at. Expiry triggers review/verification, never terminal remote inference. Notification failure leaves unread escalation.
- [ ] Reconcile success settles once; confirmed-not-sent releases only after machine endpoint stop evidence and no contrary effect. Reattempt requires new approval and operation ID.
- [ ] Run focused race/restart tests and full suite.

### Task 5: Deterministic outbound compliance

**Files:**
- Create: `internal/compliance/{types.go,scan.go,artifacts.go,review.go,rules_v1.json}`, tests and fixtures under `internal/compliance/testdata/`

**Interfaces:**
- Produces: `Scanner.Scan(ctx, ScanRequest) (Verdict,error)`, `Service.Approve(ctx, ApprovalRequest) (Approval,error)`, `Service.Recheck(ctx, RecheckRequest) (Verdict,error)`.
- `Verdict{Decision,RulesVersion,PolicyVersion,PayloadHash string; RuleIDs,FieldPaths,CurrentReviewIDs,AcknowledgedReviewIDs []string; ValidUntil int64}`; decision is exactly `block/review/pass`.

- [ ] **RED:** encode every contract 05 fixture, including German/Japanese structured amounts, INR/missing currency/account/deadline mismatch, contact/off-platform payment/credentials, prohibited metadata, safe/unsafe env templates, hostile paths/links/archive limits, prompt injection, and Tier 2 ambiguity.
- [ ] **GREEN:** deterministic structured slot generation and parser checks run before any optional model review. Errors/unreadable/unknown/encrypted content block. Model output cannot modify Tier 1.
- [ ] Stable review IDs hash rule ID + semantic revision + field path + matched-content digest. Approvals bind actor/action/target/payload/policy/validity and persist acknowledgement IDs, never global exemptions.
- [ ] Recheck computes block first, then `current - acknowledged`. Rules-only upgrades preserve approval only on clean equivalent pass; content/target/policy/contract changes invalidate. Begin operations compare the latest pass atomically.
- [ ] Stream all package levels with shared limits: default 2000 entries, 512 MiB expanded bytes, depth 1; only SOW-declared licensed fixtures may add exactly one approved layer. Never extract to host paths.
- [ ] Run fixture/fuzz/concurrency tests, final-byte mutation tests through both begin methods, and full suite.

### Task 6: Immutable evidence and transactional facts

**Files:**
- Create: `internal/evidence/{store.go,publish.go,recover.go}`, `internal/store/migrations/0013_evidence_facts.sql`, tests

**Interfaces:**
- Produces: `Store.Publish(ctx, EvidenceInput) (EvidenceRef,error)`, `Store.CommitFacts(ctx, FactBatch) error`, `Store.Recover(ctx, now time.Time) (RecoveryReport,error)`.
- `EvidenceInput{TenantID,ExpectedSHA256 string; Length int64; Content io.Reader; HoldRefs []string}`.

- [ ] **RED:** existing digest refuses overwrite; mismatched length/hash quarantines; crash after fsync/publication but before DB reference leaves recoverable orphan and no cursor advancement; corrupted target blocks.
- [ ] **GREEN:** exclusive same-filesystem/same-isolation temp file, length/hash check, file fsync, no-overwrite atomic digest publication, parent-directory fsync, then DB reference. Network/model/file I/O remain outside DB transactions.
- [ ] FactBatch atomically stores evidence refs, first-seen events, dedupe keys, cursor, and outbox as applicable. Manual/scheduled entries share fact dedupe. Aggregate event version is unique.
- [ ] Recovery only removes unreferenced, unheld orphans beyond grace period; distinguishes legal purge/incomplete purge/unrecorded loss. Interrupted purges resume safely.
- [ ] Run multi-process/crash-point tests and full suite.

### Task 7: Ownership, leases, cutover, and rollback

**Files:**
- Create: `internal/ownership/{types.go,service.go,guard.go,cutover.go}`, `internal/store/migrations/0014_ownership.sql`, tests

**Interfaces:**
- Produces: `Resource{Type,Key,Owner,Status string; Epoch,LeaseUntil int64}`, `Service.Issue/Renew/Revoke/Authorize`, `Service.BeginDrain/CompareShadow/CompleteCutover/Rollback`.
- Publisher after P2 is exactly `factory-ai`. Status is `active/draining/unowned/quarantined`; authorization requires active owner, valid lease, epoch floor, and matching declaration/database.

- [ ] **RED:** missing/corrupt/expired/rollback/mismatched declaration denies; draining/unowned/quarantined denies new effects; expired owner cannot self-renew; old publisher cannot win with a larger epoch.
- [ ] **GREEN:** monotonic epoch and independent persistent floor, atomic declaration snapshots, 30-second renew/90-second expiry defaults, old seven-day manual publisher support only before cutover, and fail-closed guards reusable by Console/CLI.
- [ ] Cutover state machine requires inventory, backup/reconciliation, read-only shadow match, acquisition stop, drained tasks, disabled schedules/manual entries, revoked old epoch, credential-isolation evidence, and old-entry negative controls before new issue.
- [ ] Rollback stops the new endpoint, reconciles increments, and targets exactly one account/resource. Shared IMAP/budgets never roll back globally; unknown new states remain read-only.
- [ ] Fault tests include delayed old script, missing declaration, historical binary without guard, interrupted cutover, single-account rollback, and duplicate collection/effect prevention.
- [ ] Run focused and full suite.

### Task 8: Asset budgets, settlement, FX, and payments

**Files:**
- Create: `internal/ledger/{types.go,reserve.go,settle.go,fx.go,payments.go}`, `internal/store/migrations/0015_ledger.sql`, tests

**Interfaces:**
- Produces: `Ledger.Reserve(ctx,[]ReservationLeg)(Reservation,error)`, `Settle(ctx,Settlement)(SettlementReceipt,error)`, `Release(ctx,ReleaseRequest)`, `RecordExternalFact(ctx,ExternalFact)`.
- Reservation legs distinguish minor currency, account quota, and tokens. Every operation reserves all legs or none.

- [ ] **RED:** reproduce exact contract example: EUR 10.00 reserves 1100 USD cents plus one quota; next-period actual 1150 yields original pool consumption 1100, FX adjustment -50, one quota consumed, no new-period credit. Confirmed-never-executed releases original 1100 and one quota without FX.
- [ ] **GREEN:** acquisition pools by tenant/asset/day/month; fulfillment pools by tenant/asset/contract/milestone; immutable period references. No receivable counts as budget and no cross-asset netting.
- [ ] FX selection uses fresh quote, policy-allowed <=72h cache marked provisional, or G1-bound operator source/time/expiry snapshot. Missing FX blocks only conversion-requiring atomic actions.
- [ ] Settlement uses original pool/snapshot, absorbs rounding in final leg, consumes reservation first, records `overrun_debit` separately, releases confirmed unused only, and allows negative balance to trip new reservations without dropping cost.
- [ ] Idempotency keys include tenant/source fact/allocation or settlement object/entry type. `payment_confirmed` and `post_paid_reversal` append without overwriting; consumed bid quota never releases on loss.
- [ ] Run cross-period/concurrent/idempotency/negative-balance tests and full suite.

### Task 9: Pilot import, labor, and economic reporting

**Files:**
- Create: `internal/pilot/{import.go,labor.go}`, `internal/report/business.go`, `internal/store/migrations/0016_business_reporting.sql`, tests

**Interfaces:**
- Consumes: Task 6 facts and Task 8 ledger.
- Produces: `pilot.Import(ctx, tenantID string, events io.Reader) (ImportReceipt,error)`, `pilot.RecordLabor(ctx,LaborFact)`, `report.Business(ctx,ReportQuery)(BusinessReport,error)`.
- Labor time quality exactly `exact/estimated/lower_bound`; report includes completeness and never invents exact hourly return.

- [ ] **RED:** same tenant/event ID imports once; same ID/different content pauses; opportunity keys merge; damaged tail quarantines; old `1h+` remains lower bound; duplicate handling events do not double-count.
- [ ] **GREEN:** durable import checkpoints and reconciliation of counts/minutes/currency totals before legacy journal becomes read-only. Import never dispatches runs or external actions.
- [ ] UTC reporting separates first seen, confirmed submitted, awarded, completed Builder, and rework. Late events carry revisions; day-close settlement preserves occurrence-time costs; pending is not failure.
- [ ] Per-source acquisition cost, quoteability, confirmed receipts, refunds/reversals, and labor remain separate. Cash profit and economic net contribution use distinct formulas; unconfirmed outcomes stay unverified.
- [ ] Hourly rates require complete nonzero exact hours. Estimates display separately and do not rank. Lower bounds yield only mathematically valid bounds and never exact values.
- [ ] Run focused and full suite.

### Task 10: RPC wiring and control-plane acceptance

**Files:**
- Modify: `internal/rpc/service.go`, `cmd/factory-ai/main.go`, README files
- Create: `internal/rpc/commercial.go`, `internal/rpc/commercial_test.go`, `docs/auto-business-v2.2.1-acceptance.md`

**Interfaces:**
- Produces strict methods `policy.publish/authorize/purge`, `commercial.*`, `production.start/lookup/cancel/capability`, `operation.*`, `compliance.scan/approve/recheck`, `evidence.publish/recover`, `ownership.*`, `ledger.*`, `pilot.import/labor`, and `business.report`.
- Responses expose references/status only, never sensitive bodies or credentials.

- [ ] **RED:** UDS tests require unknown-field rejection, same-tenant enforcement, typed conflicts, no nil backend success, and method availability after normal daemon construction.
- [ ] **GREEN:** wire all services into daemon startup and method map using existing numeric JSON-RPC error convention. Mutations fail visible; read projections never substitute demo data.
- [ ] Run real daemon with temporary config/data/socket roots. Exercise policy -> G1 -> reservation -> preflight -> handoff/dispatch test executor -> reconciliation -> ledger/report across restart and competing clients.
- [ ] Run P2 fault matrix across cross-account bid, accepted delivery, upload-then-submit abort, preview abandonment, freeze race, rules upgrade, cross-period FX, cancellation loss, and read-only payment reconciliation.
- [ ] Run `go test ./... -count=1`, `go vet ./...`, gofmt check. Document operator RPC/deployment behavior in English/Chinese README and retain acceptance logs.
