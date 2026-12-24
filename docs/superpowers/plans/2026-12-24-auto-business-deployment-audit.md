# Auto Business V2.2.1 Deployment and Independent Audit Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Execute Tasks 23–25 after module integration; do not weaken requirements to obtain green results.

**Parent:** `2026-12-24-auto-business-v2.2.1-full-implementation.md`; its Global Constraints, Spec, and Review Focus apply verbatim.

**Repositories:** every touched repository. No commits, pushes, PRs, releases, external issues, ownership activation, or external commercial mutations without separate explicit user authorization.

### Task 23: Per-resource shadow, cutover, and rollback

**Files:**
- Create: `fusion-console/scripts/business_cutover.py`, cutover config schema/tests, sanitized runbook under `docs/`
- Modify: only integration defects in Console/factory-ai ownership guards and watcher routing

**Interfaces:**
- Consumes: factory-ai ownership state machine, Console legacy file publisher, existing resource inventory.
- Produces per-resource cutover manifest, shadow comparison, negative-control results, rollback receipt, and old-journal read-only record.

- [ ] **RED:** new publisher cannot issue before all gates; delayed old publisher with larger epoch cannot regain authority; one-account rollback cannot mutate another account/shared IMAP owner/global budget.
- [ ] **GREEN:** inventory account/mailbox/resources/schedules/scripts/data and backup/reconcile. Run read-only shadow and compare stable IDs, classifications, dedupe, evidence and decisions without duplicating effects.
- [ ] Before issue: stop acquisitions, drain runs, disable schedules/manual entries, revoke old epoch, isolate credentials/environment, prove old paths fail closed. Then issue new owner with matching declaration/database.
- [ ] Migrate pilot journal only after exact count/minutes/currency reconciliation. Mark legacy read-only. Existing Freelancer valid-lease auto-Builder remains on old authorized path until its individual cutover is proven; no Upwork or other-platform expansion.
- [ ] Test rollback for one account/resource: stop new endpoint, reconcile increments, keep unknown state read-only, restore only intended old owner. Shared resources never global rollback.
- [ ] Fault matrix: missing/corrupt declaration, expired lease, old binary without guard, delayed script, interrupted migration, duplicate scheduler, partial new state, and post-rollback late run. All protected effects deny or remain manual_verify.
- [ ] Run Go/Python failure-injection suites and real process tests with temporary resource roots. Never invoke real protected business mutation merely to prove denial.

### Task 24: Local/test deployment and end-to-end acceptance

**Files:**
- Create: `docs/auto-business-v2.2.1-deployment.md`, deployment manifests/checksums and acceptance logs
- Modify: bilingual README files in every touched repository for implemented operator behavior

**Interfaces:**
- Consumes: all module test evidence and Task 23 manifests.
- Produces running compatible local/test factory-ai, cowork/executor, harness/gateway, osagent/browser fixtures, and Console with embedded fresh SPA.

- [ ] **Step 1:** run baseline and final full test commands in every touched repository. Fix every failure encountered, including apparently unrelated failures; record commands, counts, failures and fixes.
- [ ] **Step 2:** build factory-ai/gateway Go binaries, cowork/executor/harness Python runtime as repository requires, native browser/osagent components, Console SPA and `make build`. Verify embedded asset checksum changes; never restart stale Console binary.
- [ ] **Step 3:** start isolated daemons with temporary data/config/socket roots and loopback-only fixtures. Do not alter live commercial configuration or activate production ownership. Health means actual socket/API response, not process exit alone.
- [ ] **Step 4:** authenticated API/browser acceptance covers P1A/P1B candidate-only flow, G1, bid intent, preflight/immutable channels, manual handoff, dispatch failure/manual_verify, reconciliation, G2/G3, ledger/FX, labor and reports. Assert no `run.dispatch` in P1A/P1B and no external network effects.
- [ ] **Step 5:** exercise policy revocation/expiry, no-LLM/no-cache/physical local-only routing, cross-process idempotency, restart/start_unknown, cancel-before-start, immutable evidence, compliance rules upgrade, retention/purge and ownership rollback.
- [ ] **Step 6:** run P4 own-site fixture acceptance from module plan. Verify process-group cleanup and no live platform endpoint configuration.
- [ ] **Step 7:** bounded read-only live Scout closure follows Console Task 18. Fresh success requires no API or email error; if environment/external blocker remains, deployment audit records not-passed live collection rather than substituting local evidence.
- [ ] **Step 8:** stop only temporary test services/processes, clean temporary fixtures and preserve final logs/manifests. Update README.md English and README_CN.md Chinese where applicable. No completion claim based on off flags or unconnected code.

### Task 25: Fresh independent requirement-to-runtime audit

**Files:**
- Create: `docs/superpowers/audits/2026-12-24-auto-business-v2.2.1-audit.md` and machine-readable evidence matrix
- Modify: confirmed Critical/Important defects only through new RED-GREEN fixes and rerun affected/full suites

**Reviewer:** fresh most-capable independent reviewer, not an implementer. Supply all eight binding source documents, approved implementation design, master/module plans, ledgers/rulings, working-tree diff including untracked files, test/deployment logs, and explicit prohibition on changing requirements.

- [ ] **Step 1:** build one row per requirement in main design and all seven contracts: exact clause, code entry point, runtime route/daemon/UI, failing-first/regression test, deployment evidence, result (`pass/fail/not externally verifiable`), and sanitized artifact path.
- [ ] **Step 2:** audit all five Review Focus classes: UTC/expiry/period/identity boundaries; adversarial bytes/truncated writes/hostile archives; concurrent independent processes/restarts; partial downstream capability/unknown cancellation; honest time/currency/economics.
- [ ] **Step 3:** inspect actual runtime wiring, not just package presence. Confirm factory-ai sole commercial authority, Console no hidden state, executor durable correlation, gateway actual route/cache behavior, GUI downstream checks, and immutable evidence/ledger.
- [ ] **Step 4:** verify no commercial side effects occurred and no fixture acceptance/payment was reported as real. Distinguish locally deployed pass from unverified external outcomes, unresolved live API/IMAP failures, and intentionally inactive production ownership.
- [ ] **Step 5:** re-grade findings by user effect. Critical/Important receive one TDD fix wave and complete affected/full reruns. Minor findings are explicitly deferred, not silently fixed or dropped.
- [ ] **Step 6:** final report lists implemented/deployed capabilities, every failure, external facts not established, deferred items, and rulings. Completion requires no unimplemented contract clauses and no false activation claims; otherwise status remains incomplete with exact blockers.
