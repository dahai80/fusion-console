# Auto Business V2.2.1 P0 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Tasks 1-4 and 6 are independent module assignments; the controller owns integration, every task review, and final acceptance.

**Goal:** Fix five live Freelancer safety defects and produce evidence-based P1/upstream capability findings, while preserving authorized award-to-Builder automation.

**Architecture:** Keep the existing authenticated Console routes, versioned project evidence, read-only Scout, and explicit per-project bid approval. Add a shared resource lease/epoch guard at execution entry points; persist bid operations before the external write; separate message notification from formal delivery. Use independent file ownership for parallel work; the controller integrates shared Server fields, adapters, frontend delivery truth, and tests. P1 work is read-only reconnaissance, not pilot activation.

**Tech Stack:** Go net/http + modernc SQLite (existing Console), Python standard-library unittest, React/TypeScript/Tailwind, local httptest fakes, local evidence files.

**Spec:** `docs/auto-business-v2.2-design.md` plus the seven contracts in `docs/auto-business-v2.2/`. Primary P0 contracts: `resource-ownership.md`, `operation-recovery.md`, `outbound-compliance.md`, `execution-capability.md`. The target SQLite commercial store is not implemented by this first batch.

## Global Constraints

- Work in the existing `/Users/dahai/fusion/fusion-console` working tree on `feat/freelancer-scout`; preserve every unrelated uncommitted change. No reset, checkout overwrite, bulk staging, or destructive cleanup.
- No commit, push, PR, release, deployment, scheduler installation, or external issue without separate explicit authorization. Replace normal per-task commit steps with a file-level diff and test evidence report.
- Never print, persist, or transmit Freelancer credentials, QQ authorization codes, Console passwords, session cookies, tokens, keychain values, or ntfy credentials. Tests use fake credentials only.
- No live bids, deliveries, messages, profile mutations, mailbox mutations, bounty claims, GitHub writes, or GUI automation. All new external behavior is exercised against local fakes. IMAP remains read-only.
- Bid submission still requires `approved=true` and a nonempty `approved_by` for each project. No automatic, batch, scheduled, or retry bidding.
- Preserve `businesswatch.go` award detection calling `runBusinessBuilder` on an awarded bid under a valid ownership lease. Do not disable that authorized automation, silently change it to manual-only, or gate it behind the unimplemented P2 control plane.
- Upwork is excluded: no collection, account validation, bidding, probing, or testing. P1B has no automatic claiming, pushes, PR publication, or external issue creation.
- P1A/P1B do not call `run.dispatch`. P2 unified control plane, P3 real fulfillment, and P4 GUI automation are not delivered by this plan and must not be represented as working.
- Source comments, logs, errors, tests, and documentation produced by this plan are English-only; existing user-facing Chinese strings are updated through both locale dictionaries. Go uses gofmt. No docstrings. Log execution denials and evidence outcomes without sensitive payloads.
- New file over 80 lines: create a skeleton first, then fill it in short Edit turns. Read adjacent files before editing. Use TDD: every production behavior change needs a test observed failing before the fix.
- Test artifacts go under per-task temporary directories and are removed afterward; retain source tests, final reports, and logs only. Do not run live smoke tests in this batch.
- Parallel implementers may touch only their assigned files. A required shared-file change is reported to the controller, not made concurrently. No implementer dispatches subagents.

## Review Focus

- Restart after the bid HTTP request may have succeeded but before its response: the new attempt must be blocked for read-only reconciliation, never resubmitted.
- Profile-skill read failure: submission must fail closed, not bypass the skill gate; account-level serialization must cover both skill mutation and bid write.
- Unknown or INR currency on a newly read project immediately before submission: block the write, including a project that became stale or was deleted after analysis.
- A successful `SendMessage` with a local ZIP but no upload/formal-submission evidence: show notification/manual-verification truth, not `delivered`; do not fabricate historical acceptance, income, or resend.
- Delayed old Watcher/CLI/HTTP execution with a missing, malformed, expired, rolled-back, or mismatched lease: reject both on entry and immediately before execution; an invalid current lease must not stop legitimate Builder work.

---

### Task 1: Canonical Scout Evidence and Nested Watcher Counts

**Files:**
- Modify: `scripts/freelancer_scout.py`
- Modify: `scripts/freelancer_email.py`
- Modify: `scripts/test_freelancer_scout.py`
- Modify: `scripts/test_freelancer_email.py`
- Create: `internal/server/businessscout.go`
- Create: `internal/server/businessscout_test.go`

**Interfaces:**
- Consumes: `ScoutStore.collect(...) -> {collected,new,updated,pages,total}`; `EmailStore.save(...) -> {accepted,new,updated,total}`; `--email` stdout `{api:<summary|null>,email:<summary>}`.
- Produces: `businessScoutSummary{Collected, New, Total int}` from pure Go `aggregateScoutSummary(raw []byte, canonicalTotal int) (businessScoutSummary, error)` and Python unified lead field `first_seen_at` (UTC ISO timestamp); existing record identity and raw evidence paths remain compatible. `EmailStore.save` changes its `new` field to canonical-new after comparison with prior unified evidence. Go sums API `collected` plus email `accepted`, takes canonical `new` from the email summary, and uses the explicitly supplied unique unified-record count as `total`. The controller reads that count from the Watcher's isolated data directory and wires the helper into `businessScoutTick` and `businesswatch_test.go`.

- [ ] **Step 1: Write failing Python tests for API/email canonical deduplication and immutable first-seen evidence**
  - Test `test_unified_leads_api_and_email_share_one_canonical_project`: an API lead and an email lead for project 42 become exactly one `freelancer:42` record; source count is two.
  - Test `test_unified_leads_first_seen_survives_late_and_reordered_evidence`: an older API observation arriving after a newer email observation yields the older timestamp; reordering observations produces the same value; later observations do not replace it.
  - Test `test_scout_store_preserves_first_seen_and_reports_canonical_new`: recollecting an existing project has `new=0`; a project already known only through email is not counted as a new canonical project when first seen by API.
  - Test `test_email_store_first_seen_survives_rescan`: same mailbox UID identity keeps the earliest canonical observation timestamp; raw message identity and read-only behavior are unchanged.
  - Legacy records without `first_seen_at` derive it from the earliest valid `collected_at` in their sources; no source timestamp uses the first successful write time without claiming it is the original discovery.

- [ ] **Step 2: Run the new tests and verify RED**

Run: `python3 -m unittest scripts.test_freelancer_scout scripts.test_freelancer_email -v`
Expected: failures naming missing canonical first-seen/deduplication behavior; all previously passing unrelated tests remain passing.

- [ ] **Step 3: Implement canonical first-seen merging with minimal persistence changes**
  - Add an internal merge helper taking existing unified records, API records, and email records. Merge by `freelancer:<positive project_id>` before source-specific identity. Preserve both source observations; compute `first_seen_at` once from prior unified evidence and all candidate sources. Do not reset it on updates.
  - Change Scout's canonical-new calculation to consider canonical IDs in both prior API and email stores. Source-specific `new` may remain in `EmailStore.save`; the aggregate used by Console counts canonical additions only.
  - Keep atomic/rollback writes, immutable raw evidence, UIDVALIDITY/UID email identity, `readonly=True`, and `BODY.PEEK[]`. Do not claim header-only mailbox filtering, which is not current behavior.

- [ ] **Step 4: Add the failing nested-summary Go test**

In `businessscout_test.go`, call `aggregateScoutSummary([]byte(...), 8)`: `{api:{collected:2,new:1,total:8},email:{accepted:2,new:1,total:3}}` returns `{Collected:4, New:1, Total:8}`; API `null` is rejected for this scheduled combined run rather than treated as success; malformed nested JSON or negative totals return an error. Use a separately tested canonical-ID counter over an isolated temporary unified-evidence fixture; never read the live store.

- [ ] **Step 5: Run the Go test and verify RED**

Run: `go test ./internal/server -run TestAggregateScoutSummary -count=1 -v`
Expected: undefined helper failure.

- [ ] **Step 6: Implement `aggregateScoutSummary` and rerun both suites**

Run: `python3 -m unittest scripts.test_freelancer_scout scripts.test_freelancer_email -v && go test ./internal/server -run TestAggregateScoutSummary -count=1 -v`
Expected: all named tests pass. The helper rejects missing/invalid totals; it must not add API and email `total` or `new` for a shared project.

- [ ] **Step 7: Report the uncommitted module diff**

Report changed files, exact RED and GREEN commands/results, canonical-new semantics, and any shared integration required. No commit.

### Task 2: Bid Intent Recovery, Account Serialization, and Currency Preflight

**Files:**
- Modify: `internal/server/businessbids.go`
- Modify: `internal/server/businessbids_test.go`
- Create: `internal/server/businessbidguard.go`
- Create: `internal/server/businessbidguard_test.go`
- Create: `internal/server/freelancerapi/project.go`
- Create: `internal/server/freelancerapi/project_test.go`
- Modify: `internal/server/freelancerapi/client.go`
- Modify: `internal/server/freelancerapi/client_test.go`

**Interfaces:**
- Consumes: existing `handleTeamBusinessBid`, `SubmitBid`, `BidStatus`, `ProfileJobs`, `ProjectJobs`, `osWriteBusinessFile`, project lock and `scoutScriptRunner` test conventions; controller-provided shared `guardBusinessExecution(ctx, resourceType, resourceKey, action)` and `lockBusinessAccount(accountID) (unlock func())` interfaces.
- Produces: persisted local operation states `reserved`, `preflight_check`, `dispatch_started`, `manual_verify`, `succeeded`, `aborted_preflight`, `confirmed_not_sent` under `<project>/bid/operations/<operation_id>/`; `BidReceipt.BidID > 0` always on success; `ProjectPreflight{Status string, CurrencyCode string, Deleted bool}`; no retries or release of a `manual_verify` reservation. The guard signature is `guardBusinessExecution(ctx context.Context, resourceType, resourceKey, action string) error`.

- [ ] **Step 1: Write failing bid-ID and current-project preflight tests**
  - `TestSubmitBidRejectsMissingOrNonPositiveBidID` table: `{}`, `{"id":0}`, `{"id":-1}` return errors even with HTTP 200. A valid positive ID retains its receipt. `TestBidStatusRejectsMissingOrNonPositiveBidID` likewise never returns a fabricated successful status.
  - `TestProjectPreflightRejectsINRUnknownDeletedAndClosed`: the new read method returns current status/currency/deletion truth; the route table rejects `INR`, empty/unknown currency, deleted projects, and non-open status before POST. Preserve the existing historical-INR cleanup exclusion; never withdraw existing bids.
  - `TestProjectPreflightReadFailsClosed`: malformed response, missing currency, or read error means zero bid writes. Add current-project routing to httptest fakes instead of returning a bid receipt for every API path.

- [ ] **Step 2: Run focused adapter tests and verify RED**

Run: `go test ./internal/server/freelancerapi -run 'Test(SubmitBid|BidStatus|ProjectPreflight)' -count=1 -v`
Expected: missing/nonpositive-ID and missing preflight behavior failures, not test fixture compile errors.

- [ ] **Step 3: Implement strict receipts and a read-only `ProjectPreflight` method**
  - Keep `SubmitBid` non-retrying. Validate the required result and positive integer ID before constructing `BidReceipt`.
  - Read the current project with `GET /api/projects/0.1/projects/{id}/` and only documented query parameters. Do not infer deletion from an arbitrary transport failure; a read failure is still a submission blocker.
  - Supported submit currencies are an explicit positive allowlist shared with existing quote support, at minimum `USD`, `EUR`, `GBP`, `AUD`, `CAD`, `NZD`, `SGD`, `HKD`. Any absent/unrecognized value, including INR, blocks. Do not silently convert the submitted amount into another currency.

- [ ] **Step 4: Write failing durable-operation and account-lock tests**
  - `TestBidSubmitWritesDispatchStartedBeforeExternalPost`: fake server blocks the POST and observes that local operation state is already `dispatch_started`; approval, payload hash, project/currency preflight, and ownership evidence are bound to the operation.
  - `TestBidOutcomeUnknownSurvivesRestartAndBlocksRetry`: fake transport accepts a request and loses the response; operation becomes `manual_verify`; recreate Server with the same data dir and submit again; status 409 `manual_verify_required`, POST count remains one, no blind retry.
  - `TestBidReconcileWithPositiveIDSettlesOnce`: the explicit existing read-only award-check path can mark `succeeded` only with a positive ID matching the reservation; missing record is not `confirmed_not_sent`.
  - `TestBidAndSkillMutationShareAccountMutex`: concurrent operations for different project IDs but the same account cannot overlap between profile skill check/mutation and bid write; unrelated accounts are not serialized.
  - `TestBidSkillReadFailureBlocksWrite`: a `ProfileJobs` error returns fail-visible conflict/502 with zero writes; remove the current `missing=nil` fail-open path. Automatic skill changes retain their existing separate user authorization and are not enabled by this task.

- [ ] **Step 5: Run route tests and verify RED**

Run: `go test ./internal/server -run 'TestBid(OutcomeUnknown|SubmitWritesDispatch|Reconcile|AndSkill|SkillRead)' -count=1 -v`
Expected: the current process-local/retry/fail-open implementation fails each named case.

- [ ] **Step 6: Implement the local operation journal and atomic final checks**
  - Generate a random, nonsecret operation UUID at reservation and persist its full immutable binding before any write; include the approved project, pitch/payload, amount, period, bidder account, current contract evidence, and preflight hash. Write `reserved`, then `preflight_check`, then `dispatch_started` with `osWriteBusinessFile` before external POST. Do not derive operation IDs from mutable external state or expose secret-bearing payload material.
  - On transport error, missing receipt, or post-write crash recovery, persist `manual_verify` with due/owner metadata and return fail-visible outcome unknown. Keep the intent occupied across restarts. Reconciliation uses only official read methods; `confirmed_not_sent` additionally requires a deterministic pre-send failure or a valid owner/epoch-bound executor attestation that the old execution ended before its side effect. An ordinary missing-record read or expired lease is not such an attestation. A new submission requires a new explicit approval and operation, never reuse of `dispatch_started`.
  - Before creating a new intent, block on any existing active or unresolved operation for the same canonical opportunity, even when the payload differs. After a positive-ID success, do not open another active intent for that opportunity without an explicit business rejection/withdrawal/abandonment record and a new human approval.
  - Hold the account lock for the whole skill-check/optional authorized skill mutation/recheck/final-preflight/POST sequence. The controller connects the shared account lock and resource guard at integration.
  - Record `message_id`/tokens never; preserve sanitized receipts. Same local final approval and current-project currency checks apply to every write attempt.

- [ ] **Step 7: Run the complete bid and adapter suites**

Run: `go test ./internal/server/freelancerapi -count=1 && go test ./internal/server -run 'TestBid|TestProjectPreflight' -count=1`
Expected: all pass, including approval and historical-INR regressions. Report the controller integration points and test evidence; no commit.

### Task 3: Delivery Facts, Historical Verification, and Frontend Truth

**Files:**
- Modify: `internal/server/businessdelivery.go`
- Modify: `internal/server/businessdelivery_test.go`
- Modify: `internal/server/businessprojects.go`
- Modify: `web/src/team/business.ts`
- Modify: `web/src/team/BusinessWorkbench.tsx`
- Modify: `web/src/team/BusinessWorkbench.e2e.test.tsx`
- Modify: `web/src/locales/en.ts`
- Modify: `web/src/locales/zh.ts`
- Create: `docs/auto-business-v2.2/p0-delivery-migration.md`

**Interfaces:**
- Consumes: existing `MessageReceipt`, accepted stage, `delivery/vNNN/package.zip`, confirmed message approval, and close handler.
- Produces: `DeliveryFacts{MessageStatus string, MessageID int64, PackageSHA256 string, FormalSubmissionStatus string, VerificationStatus string}` in the lead payload; new stage `delivery_verification`; API confirm response field `notification_only: true` and `stage: "delivery_verification"` after a message with no formal-submission evidence. No current Freelancer formal-delivery/upload capability is implied.

- [ ] **Step 1: Write failing semantic and history tests**
  - Change `TestDeliveryConfirmHappyPath` into `TestDeliveryConfirmMessageOnlyRequiresVerification`: SendMessage success retains the message receipt and `accepted` business approval, but stage is `delivery_verification`, never `delivered`; response explicitly says notification only.
  - `TestDeliveryConfirmUnknownMessageOutcomeDoesNotClaimDelivery`: transport/invalid receipt persists verification-needed truth and does not resend on restart or close as delivered.
  - `TestHistoricalDeliveredWithoutFormalEvidenceRequiresVerification`: a fixture with legacy `delivered`, package, and message receipt but no positive formal-submission/upload evidence reads as `delivery_verification` plus `historical_review_required`; no file mutation or external request occurs during read.
  - `TestCloseRequiresFormalDeliveryEvidence`: message-only current and legacy records cannot close as employer accepted. An explicit manual close with a reason remains supported as local operator disposition, without asserting client acceptance or income.
  - `TestVerifiedFormalDeliveryEvidencePreservesDelivered`: only an independently validated, project/milestone-bound formal-submission record can retain `delivered`; this task does not invent such a record for real history.

- [ ] **Step 2: Run focused backend tests and verify RED**

Run: `go test ./internal/server -run 'Test(Delivery|Historical|Close|VerifiedFormal)' -count=1 -v`
Expected: legacy `SendMessage` success writing `delivered` and close eligibility fail the new assertions.

- [ ] **Step 3: Implement delivery fact separation and read-compatible migration**
  - Persist `delivery/vNNN/facts.json` with package hash, message outcome, formal-submission status `unverified`, and verification owner/due time. `MessageReceipt` proves a message only.
  - Derive legacy review state from existing evidence during reads; do not auto-rewrite all project files, backdate evidence, fabricate upload/formal-submission receipts, resend, or add revenue. Preserve valid existing formal evidence if present.
  - Update close validation and all backend stage derivations that enumerate `delivered`; keep local acceptance distinct from delivery. Document exact evidence requirements and migration limits in the new migration note.

- [ ] **Step 4: Add failing frontend tests and update the visible flow**
  - E2E: message confirmation renders `Notification sent; formal delivery requires verification`, not Delivered. Legacy delivered-without-evidence renders a verification badge and cannot employer-accept close. The message text area and confirm checkbox remain explicit per-project authorization.
  - Add `delivery_verification` to types, filters, stage labels, and both locale dictionaries. Keep raw API `message_id` out of logs and UI unless already required for reconciliation.
  - Do not add an upload, fake delivery-success, or automated message retry button.

- [ ] **Step 5: Run backend, frontend, and type checks**

Run: `go test ./internal/server -run 'Test(Delivery|Historical|Close|VerifiedFormal|Acceptor)' -count=1 && cd web && bun test src/team/BusinessWorkbench.e2e.test.tsx && bunx tsc -b --force`
Expected: all pass. Report old-history limits explicitly; no commit.

### Task 4: Shared Resource Ownership Guard and Entry-Point Wiring

**Files:**
- Modify: `internal/server/server.go` (sole implementer owner; Tasks 1-3 and 6 must not modify it)
- Create: `internal/server/businessownership.go`
- Create: `internal/server/businessownership_test.go`
- Create: `cmd/console/business_ownership.go`
- Create: `cmd/console/business_ownership_test.go`
- Modify: `cmd/console/main.go`
- Create: `scripts/freelancer_execution_guard.py`
- Create: `scripts/test_freelancer_execution_guard.py`
- Create: `docs/auto-business-v2.2/p0-execution-ownership.md`

**Interfaces:**
- Consumes: `resource-ownership.md` resource tuple `resource_type, resource_key, owner, epoch, lease_until, status`; existing Server data dir and authenticated business routes.
- Produces: `BusinessLease{ResourceType, ResourceKey, Owner string, Epoch uint64, LeaseUntil int64, Status string}`; `guardBusinessExecution(ctx, resourceType, resourceKey, action) error`; `lockBusinessAccount(accountID) (unlock func())`; management CLI `console business-owner claim|renew|revoke|status`; shared file `<ConsoleDataDir>/business-team/ownership/<resource_type>/<safe_resource_key>.json`.

- [ ] **Step 1: Inventory actual entries before changing execution**
  - Record registered Console HTTP routes, `StartBusinessAwardWatcher`, automatic award-to-Builder, manual Builder/Acceptor/delivery routes, Python executable scripts with `main`, and actual cron/launchd configuration if readable without secrets. Read-only inventory only: do not inspect or print credential material, alter system schedulers, or infer nonexistent jobs.
  - Classify read-only Scout collection separately from mutating profile/bid/delivery actions and authorized Builder execution. A guard must not turn Scout into a write operation or revoke current Builder authorization.

- [ ] **Step 2: Write failing ownership and delayed-entry tests**
  - `TestBusinessOwnershipRejectsInvalidStates` table: missing, malformed JSON, wrong publisher/resource, nonpositive/rolled-back epoch, expired `lease_until`, `draining`, `unowned`, `quarantined`, and revoked lease. All deny with sanitized stable error codes.
  - `TestBusinessOwnershipClaimRenewRevokeMonotonic`: first claim persists active owner/epoch/TTL; renewal cannot reduce epoch or extend a revoked/quarantined lease; revocation cannot be bypassed by stale state. Default TTL 7 days, expiry strictly `lease_until > now Unix seconds`.
  - `TestDelayedWatcherCannotExecuteAfterOwnershipChange`: pass a guard snapshot to a blocked fake entry, change lease/epoch before release, and verify the immediate pre-execution check rejects. Process restart with an old lease also rejects.
  - `TestValidOwnershipPreservesAutomaticBuilder`: a valid lease allows the existing `TestAwardTickDetectsAwardAndAutoRunsBuilder` path to call Builder; it is not converted to manual or suppressed.
  - `TestAccountMutexSpansDifferentProjects` and Python `test_legacy_entry_denies_invalid_lease` verify shared account serialization and fail-closed script behavior without running real scripts or services.

- [ ] **Step 3: Run focused tests and verify RED**

Run: `go test ./internal/server -run 'Test(BusinessOwnership|DelayedWatcher|ValidOwnership|AccountMutex)' -count=1 -v && go test ./cmd/console -run TestBusinessOwnership -count=1 -v && python3 -m unittest scripts.test_freelancer_execution_guard -v`
Expected: missing guard/CLI/helper failures.

- [ ] **Step 4: Implement monotonic local ownership state and management CLI**
  - Use atomically replaced, mode-0600 lease records plus a per-resource persisted epoch floor/tombstone so deletion/rollback cannot resurrect ownership. Reject malformed identity and unsafe resource-key paths. Lock the mutation across processes with a nonsecret sidecar lock file.
  - `claim` requires explicit resource, key, owner and affirmative activation; it is not invoked by the Watcher or tests against the live data dir. `renew` and `revoke` require the current owner and epoch. Log state transitions with identifiers only.
  - Publish a valid test lease only in test data dirs. Every test Server exercising execution installs a short-lived valid test lease and ownership clock fake; no default test bypass or production auto-claim. Production activation requires the operator's separate CLI invocation; no automatic production claim, deployment, or scheduler change. Until then a missing production lease is an explicit execution block, while read-only inspection and local drafting remain available.
  - Wire the guard at both route/watcher/script entry and immediately before actual Builder/profile/bid/delivery execution. Use the controller's integration pass for Task 2 call sites and Task 3 delivery call sites; this task owns the shared guard, Server fields, watcher, and standalone executable entry wrappers.

- [ ] **Step 5: Run guard and automatic-Builder regressions**

Run: `go test ./cmd/console -count=1 && go test ./internal/server -run 'Test(BusinessOwnership|DelayedWatcher|ValidOwnership|AwardTick|AccountMutex)' -count=1 && python3 -m unittest scripts.test_freelancer_execution_guard -v`
Expected: all pass; old delayed entries deny, valid automatic Builder still executes. Report precise production activation commands without executing them; no commit.

### Task 5: Controller Integration and P0 End-to-End Fake Verification

**Files:**
- Modify only integration leftovers: `internal/server/businesswatch.go`, `internal/server/businesswatch_test.go`, `internal/server/businessdaily.go`, `internal/server/businessdaily_test.go`, `internal/server/teambusiness.go`, `internal/server/teambusiness_test.go`, `internal/server/businessreject_project_test.go`, `README.md`, `README_CN.md`.
- Create: `docs/auto-business-v2.2/p0-acceptance.md`.
- Review: every file from Tasks 1-4; no independent code ownership for implementers in this task.

**Interfaces:**
- Consumes: Task 1 `aggregateScoutSummary` and canonical `first_seen_at`; Task 2 durable bid operations/account lock/preflight; Task 3 delivery facts; Task 4 shared lease guard and CLI.

- [ ] **Step 1: Review each task against its brief and run its focused tests before merging behavior**
  - Inspect actual diff, not implementer summaries alone. Check both spec compliance and code quality. A Critical/Important finding returns to the owning implementer with a failing regression test; no self-approved untested fix.
  - Confirm no subagent changed unrelated files, committed anything, ran live external writes, or removed auto-Builder. Resolve overlapping integration edits serially in the controller.

- [ ] **Step 2: Wire the nested Scout summary, current daily-report semantics, and resource guard**
  - Replace flat `collected/new/total` decoding with Task 1 helper. Use real nested API/email fixtures in `businesswatch_test.go` and add the same canonical project arriving from both sources; daily new-lead counts count it once at immutable first-seen time.
  - Keep the current 120-minute serial Watcher and authorized award-to-Builder behavior under a valid lease. Fail visibly on malformed summary or ownership denial; no fabricated successful zero.
  - Complete guard checks for all mutating routes and local Python execution entry wrappers identified by Task 4. Do not add new automatic outbound actions.

- [ ] **Step 3: Add controller-owned integration regression tests for all seven P0 scenarios**
  - Dual-source duplicate: one canonical new lead and one daily count, stable first-seen across reordered evidence.
  - Partial failure: API/email one-side error is fail-visible and cannot overwrite the last good unified evidence with partial success.
  - Historical INR draft: remains recorded/local but final preflight blocks new submission; no withdrawal or history rewrite.
  - Empty Bid ID: no `bid_submitted`, no settled operation, no retry.
  - Request sent, response lost, process restarted: persistent `manual_verify`, second submit denied, official read-only reconciliation only.
  - Message without attachment/formal-submission proof: `delivery_verification`, historical review, no `delivered` claim, no resend, no revenue.
  - Delayed legacy execution: missing/malformed/expired/rolled-back/mismatched ownership denies; valid lease retains auto-Builder.

- [ ] **Step 4: Run all repository checks affected by this work**

Run: `gofmt -l` on changed Go files (expect no output), `go vet ./...`, `go test ./... -count=1`, `python3 -m unittest discover -s scripts -p 'test_*.py'`, `node --test web/test/*.test.mjs`, `cd web && bun test && bunx tsc -b --force && bun run build`, then `make build`.
Expected: every command succeeds. Any failure, including apparently unrelated failures, must be root-caused and fixed or explicitly block completion; do not hide it with a narrowed test run. Build refreshes the binary only locally; do not start/restart production or perform a live smoke test.

- [ ] **Step 5: Update operator documentation and acceptance evidence**
  - README English and README_CN Chinese describe notification-vs-delivery truth, manual-verification bid recovery, ownership activation, and preserved valid-lease auto-Builder. No claim of P2/P3/P4 completion or production verification.
  - Acceptance report lists code paths, exact tests, local build evidence, unrun live Freelancer/QQ checks, remaining formal-delivery/upload capability gap, and the fact that no production activation was performed.
  - Remove only temporary artifacts created by this task. Leave unrelated user files, existing evidence, and all work uncommitted.

### Local Acceptance Record (2026-12-24)

Local P0 integration and read-only P1 reconnaissance are complete under the plan's Completion Boundary. No production/live work was authorized or performed. Independent narrow re-review approved the final manual-Builder serialization, helper contract, automatic-Builder preservation, receipt-only nil safety, and torn-ownership fixtures. Full repository checks and seven fake scenarios passed. See `docs/auto-business-v2.2/p0-acceptance.md` and the SDD ledger for exact evidence and deferred minors. Work remains local and uncommitted; all plan steps remain intentionally unchecked as historical planning steps rather than a false production checklist.

### Task 6: P1 and Upstream Read-Only Capability Reconnaissance

**Files:**
- Create: `docs/auto-business-v2.2/p1-readonly-capability-report.md`.
- Read only: local `../fusion-browser`, `../fusion-osagent`, `../fusion-gateway`, `../fusion-cowork`, `../factory-ai` source and existing test evidence; official public P1A/P1B terms/docs when network research is separately useful.
- No runtime code modifications, external account actions, or P1 event journal activation in this task.

**Interfaces:**
- Consumes: `access-policy.md`, `execution-capability.md`, and P1 boundaries in the main spec.

- [ ] **Step 1: Establish source and version evidence without external mutation**
  - Record local repository revision/path and exact source/test references for each capability. Read existing upstream issues read-only where available. Do not create issues, log into accounts, claim bounties, submit jobs, or probe prohibited endpoints.
  - P1A is limited to PeoplePerHour and Guru free/reusable public information. Upwork is not researched through account access, collection, validation, or testing. P1B is limited to Algora/GitHub permitted local/read-only analysis.

- [ ] **Step 2: Produce an evidence matrix for P1 permissions and current execution capability**
  - For each source: cost, permitted collection/reuse, AI/model terms, task-open/claim rules, required human action, retention/no-cache uncertainty, and `verified / unverified / unsupported / blocked` verdict. Public availability alone is not reuse permission.
  - Verify by source whether browser file-input confirmation proves actual file selection/upload; whether GUI timeout terminates queued work; whether downstream enforces epoch+lease and clears pending actions; whether worker launch avoids `open`/NSWorkspace/LaunchServices; whether gateway task binding/local-only/no-cache is enforced; whether cowork supports idempotent start/query/cancel by correlation key.
  - No `run.dispatch`, no live GUI action, no model request containing source material, no network mutation. Lack of a public API is not permission for UI automation.

- [ ] **Step 3: Review and publish the report with explicit next gates**
  - Cite exact file/line or official URL and date for every conclusion. Distinguish local source evidence from unexecuted runtime validation. Report missing upstream capabilities as blockers with proposed issue topics; external filing still needs user approval.
  - Recommend only deterministic/manual P1 next steps until permissions, routing/cache, and execution preconditions are verified. Do not label P1A/P1B, P2, P3, or P4 active or production-ready.

## Completion Boundary

This plan is complete only as a locally integrated, uncommitted P0 code-and-test batch plus a read-only capability report. It does not authorize production ownership activation, live bids/messages/deliveries, production deployment, or claims that the full V2.2.1 system is complete. Final user-facing status must name these limits and retain the full P2/P3/P4 phase gates.
