# Auto Business V2.2.1 P0 Local Acceptance

## Status and boundary

Date: 2026-12-24.

This batch is locally implemented, integrated, and verified with fake external services. The worktree remains uncommitted from committed baseline `52cc066`. No commit, push, pull request, release, production deployment, production ownership claim, scheduler change, or external issue was performed.

No real Freelancer bid, message, delivery, profile mutation, client negotiation, payment, GUI action, or QQ mailbox mutation was performed. No production Console service was started or restarted. Live Freelancer and QQ verification remains unrun. Upwork remains excluded.

Local test and build success is not production completion. P1 is read-only reconnaissance only; P2 unified control plane, P3 real fulfillment, and P4 Mac GUI automation are not implemented or activated by this batch.

## Implemented code paths

- Scout canonical evidence: `scripts/freelancer_email.py`, `scripts/freelancer_scout.py`, `internal/server/businessscout.go`, and `internal/server/businessdaily.go`.
- Bid operations, preflight, account serialization, and official read-only reconciliation: `internal/server/businessbids.go`, `internal/server/businessbidguard.go`, and `internal/server/businesswatch.go`.
- Notification-versus-delivery facts and historical review: `internal/server/businessdelivery.go`, `internal/server/teambusiness.go`, and `web/src/team/BusinessWorkbench.tsx`.
- Shared ownership and protected entry points: `internal/server/businessownership.go`, `internal/server/businesswatch.go`, `cmd/console/business_ownership.go`, `scripts/freelancer_execution_guard.py`, and `scripts/freelancer_business_team.py`.
- Build and test runner integration: `web/bunfig.toml`, `internal/server/webdist`, and `bin/fusion-console`.

Detailed operator guidance is in `p0-execution-ownership.md` and `p0-delivery-migration.md`. The P1/P1B source-only inventory is in `p1-readonly-capability-report.md`; it is not runtime readiness evidence.

## Seven fake P0 scenarios

All commands used isolated temporary data and fake adapters. Logs are retained under `.superpowers/sdd/2026-12-23-auto-business-v2.2.1-p0-implementation/`.

### 1. Dual-source canonical deduplication

`test_unified_leads_api_and_email_share_one_canonical_project` and `test_unified_leads_first_seen_survives_late_and_reordered_evidence` verify one canonical identity, retained API/email observations, and immutable earliest `first_seen_at`. `TestBusinessDailyEvidenceFirstSeenSurvivesRescrapeAndDuplicateRows` verifies one daily count despite duplicate rows and mixed-source evidence.

### 2. Partial source failure preserves good evidence

`test_api_failure_preserves_previous_unified_output`, `test_email_failure_keeps_good_api_output_and_fails_visibly`, and `test_email_opt_in_continues_after_api_failure` verify fail-visible source errors. A failed source cannot overwrite the previous good unified generation with partial success; an independently successful source remains recorded.

### 3. Historical INR draft is blocked at final preflight

`TestBidSubmitRejectsINRBeforeProfileMutation` verifies the existing local draft remains recorded while new submission is denied before profile mutation. No history rewrite, external withdrawal, or alternate submission occurs.

### 4. Empty Bid ID remains unresolved

`TestBidMissingReceiptBlocksRetry` verifies that a missing/empty official receipt cannot produce `bid_submitted`, settle the operation, or authorize retry. Positive Bid ID and receipt persistence are required for success.

### 5. Lost response and restart require official reconciliation

`TestBidOutcomeUnknownSurvivesRestartAndBlocksRetry` verifies persistent `manual_verify` and submission denial after restart. `TestBidUnknownOutcomeReconcilesFromOfficialReadWithoutReceipt` verifies recovery only through an official read-only response with a matching positive Bid ID. Missing remote records do not prove non-submission.

### 6. Notification is not formal delivery

`TestDeliveryConfirmMessageOnlyRequiresVerification` verifies message success enters `delivery_verification`. `TestHistoricalDeliveredWithoutFormalEvidenceRequiresVerification` verifies historical local assertions require review. `TestDeliveryPendingFactsBlockResendAfterRawStageRollback` verifies pending facts survive a raw-stage rollback and block resend. No upload, formal submission, client acceptance, payment, or income is fabricated.

### 7. Delayed ownership denial and valid-lease auto-Builder

`TestBusinessOwnershipRejectsInvalidStates`, `TestBusinessOwnershipRejectsRolledBackEpoch`, `TestDelayedWatcherCannotExecuteAfterOwnershipChange`, and `TestAccountMutexSpansDifferentProjects` verify fail-closed delayed execution and cross-project account serialization. `TestBusinessOwnershipTornRenewAndRevokeFailClosed` covers strict torn renew/revoke behavior; `TestBusinessOwnershipHigherEpochRepairsTornClaimAfterRestart` repairs floor epoch 2 with a still-unexpired lease epoch 1 by claiming epoch 3. `TestValidOwnershipPreservesAutomaticBuilder` verifies a valid lease still permits automatic Builder execution. `TestBuilderRunIndependentServersExecuteDistinctVersions` verifies two independent Servers serialize manual Builder execution and produce distinct `v001`/`v002` artifacts. Python `test_legacy_entry_*` cases verify entry and immediate pre-effect guard behavior for legacy scripts.

## Reproduction commands

Scenario-specific Go run:

```bash
go test ./internal/server -run 'Test(BusinessDailyEvidenceFirstSeenSurvivesRescrapeAndDuplicateRows|BidSubmitRejectsINRBeforeProfileMutation|BidMissingReceiptBlocksRetry|BidOutcomeUnknownSurvivesRestartAndBlocksRetry|BidUnknownOutcomeReconcilesFromOfficialReadWithoutReceipt|DeliveryConfirmMessageOnlyRequiresVerification|HistoricalDeliveredWithoutFormalEvidenceRequiresVerification|DeliveryPendingFactsBlockResendAfterRawStageRollback|DelayedWatcherCannotExecuteAfterOwnershipChange|ValidOwnershipPreservesAutomaticBuilder|BusinessOwnershipRejectsInvalidStates|BusinessOwnershipRejectsRolledBackEpoch|AccountMutexSpansDifferentProjects|BusinessOwnershipTornRenewAndRevokeFailClosed|BusinessOwnershipHigherEpochRepairsTornClaimAfterRestart|BuilderRunIndependentServersExecuteDistinctVersions)$' -count=1 -v
```

Result: 16/16 top-level tests passed. Final log: `test-logs/seven-scenarios-go-final-task5.log`. The broader final Builder/reconciliation/delivery/ownership regression contains 42 passing subtests in `test-logs/c1-builder-focused-final.log`.

Scenario-specific Python run:

```bash
source ../.venv/bin/activate
python3 -m unittest -v scripts.test_freelancer_email.EmailStoreTest.test_unified_leads_api_and_email_share_one_canonical_project scripts.test_freelancer_email.EmailStoreTest.test_unified_leads_first_seen_survives_late_and_reordered_evidence scripts.test_freelancer_scout.CLITest.test_api_failure_preserves_previous_unified_output scripts.test_freelancer_scout.CLITest.test_email_failure_keeps_good_api_output_and_fails_visibly scripts.test_freelancer_scout.CLITest.test_email_opt_in_continues_after_api_failure scripts.test_freelancer_email_migration.UnifiedMigrationTests.test_multiple_projects_do_not_duplicate_or_cross_copy scripts.test_freelancer_execution_guard.ExecutionGuardTests.test_legacy_entry_denies_invalid_lease scripts.test_freelancer_execution_guard.ExecutionGuardTests.test_legacy_entry_requires_snapshot_on_pre_effect_check scripts.test_freelancer_execution_guard.ExecutionGuardTests.test_legacy_entry_accepts_valid_lease
```

Result: 9/9 tests passed. Final log: `test-logs/seven-scenarios-python-final-task5.log`.

## Repository validation

Run from the repository root unless noted:

| Check | Result | Log |
|---|---|---|
| Canonical `gofmt -l` on all 56 changed/untracked Go files | Passed with empty output | `test-logs/gofmt-final-c1builder.log` |
| `go vet ./...` | Passed after final source changes | `test-logs/go-vet-final-task5.log` |
| `go test ./... -count=1` | All packages passed after final source changes; `internal/server` 112.092s | `test-logs/go-all-final-task5.log` |
| `source ../.venv/bin/activate && python3 -m unittest discover -s scripts -p 'test_*.py'` | 174/174 passed after final source changes | `test-logs/python-final-task5.log` |
| `node --test web/test/*.test.mjs` | 11/11 passed, including Playwright dispatch-float | `test-logs/frontend-final-task5.log` |
| `cd web && bun test` | 47/47 passed | `test-logs/frontend-final-task5.log` |
| `cd web && bunx tsc -b --force` | Passed | `test-logs/frontend-final-task5.log` |
| `cd web && bun run build` | Passed; existing chunk-size warning only | `test-logs/frontend-final-task5.log` |
| `make build` after final SPA build and C1 Builder fix | Passed; binary contains final `index-B7RcozvR.css` and `index-C-fCA9xf.js` assets | `test-logs/make-build-final-task5.log` |
| Windows amd64/arm64 cross-build after C1 Builder fix | Both passed with explicit nonempty markers; generated binaries removed | `test-logs/cross-build-final-c1builder.log` |
| `git diff --check` on tracked changes | Passed | `test-logs/git-diff-check-final.log` |

Bun hosts only its compatible tests through `web/bunfig.toml`; Node source tests and Playwright E2E remain on Node. No application behavior was changed to accommodate Bun's nested `node:test` limitation.

## Review evidence and integration rulings

Task review reports are retained as `task-1-review.md` through `task-6-review.md`. The whole-worktree review is `final-review.md`; fix-round review is `task-5-fix-round-1-re-review.md`. The final narrow Builder/M-1 review is `task-5-builder-c1-re-review.md`: **APPROVED**, all five scoped items ADDRESSED, no concrete remaining lock inversion, deadlock, or duplicate Builder version path in inspected code. Its only residual code note was stale test assertion wording, corrected before the final full test run; no behavior changed. The execution ledger records RED/GREEN evidence and deviations.

The scoped fix-round review approved C2, C3, I1, and Python per-mutation guards but rejected incomplete C1 coverage because manual Builder lacked retained account serialization. The final fix now acquires account serialization before the lead lock, retains it through version selection and adapter execution, and adds independent-Server coverage plus static lock-order coverage. RED evidence in `test-logs/c1-builder-red.log` shows both the lock-order failure and a real shared-project temporary-file collision; GREEN evidence is in `test-logs/c1-builder-green.log` and `test-logs/c1-builder-focused-final.log` (19 top-level tests passed).

The whole-worktree M-1 finding was reproduced before fixing: receipt-only reconciliation advanced the stage and then panicked on a nil manual operation (`test-logs/m1-receipt-only-red.log`). The nil-safe operation ID fix passes receipt-only and cross-server reconciliation regressions (`test-logs/m1-receipt-only-green.log`, `test-logs/c1-builder-focused-final.log`). No operation identity is fabricated.

Controller integration rulings and residual tradeoffs:

- `fetch_limit` bounds accepted normalized email leads; rejected messages consume `scan_limit`; `fetch_limit=0` performs no message fetches.
- Bid reconciliation uses account-before-lead lock order and fresh stage/receipt/operation/Bid-ID reads after both locks. Two official read-only HTTP 200 responses are legitimate, but independent-Server regression requires exactly one durable settlement and one `bid_reconciled` event. No separate CAS inside `reconcileBidOperation` is claimed.
- Delivery confirmation likewise rereads delivery facts and stage after account and lead locks. Independent-Server regression requires one notification success, one conflict, and exactly one fake `SendMessage`.
- Static AST coverage checks selected account-before-lead paths; it is not a proof against every runtime scheduling interleaving. Cross-server runtime regressions cover manual Builder, reconciliation, and delivery; no synthetic runtime ABBA reproduction is claimed.
- Account serialization remains held across automatic and manual Builder execution, including revocation waits and potentially the 30-minute Builder timeout. This conservative exclusion can delay other account operations; shortening it requires a separately designed authorization/execution model.
- Pre-dispatch `aborted_preflight` residue is pruned after 24 hours, retaining the newest record; post-dispatch `manual_verify` is not pruned into retry permission.
- A successful bid permanently retains its success effect key. P0 has no rejection/withdrawal/abandonment workflow that authorizes another bid for the same opportunity. This is intentional under design section 7.1 (“successful effect keys are not released”), not an unfinished re-bid feature.

Deferred minors: the unused fail-open `CheckBidSkills` helper remains dead code (the live route uses fail-closed `MissingBidSkills`); an explicit unrelated-account overlap regression is not included; the Python positive-epoch rollback fixture can be strengthened; aborted-preflight newest-record retention is intentional audit behavior.

## Remaining gaps and unrun checks

- No live Freelancer API, real human approval click, real bid, real award, real Builder artifact acceptance against a client, real message, or formal delivery was tested.
- No live QQ IMAP smoke test was run in this acceptance pass. Email tests use fake read-only IMAP and local evidence.
- `SendMessage` does not upload an artifact or prove formal submission. P0 has no trusted write path for verified formal delivery facts. Employer-accepted close therefore remains unavailable in the normal P0 flow; manual close is local disposition only.
- Ownership is not activated in production. The activation command is documentation only. Execution without a valid production lease fails closed.
- Read-only P1 capability conclusions require the listed upstream/runtime verification before activation. No bounty claim, external issue, `run.dispatch`, model routing, or GUI automation was authorized or performed.
- P2/P3/P4 remain outside this batch.
