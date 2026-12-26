# Auto Business V2.2.1 Production and GUI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Execute Tasks 19–22 only against isolated local/own-site fixtures. Review every task.

**Parent:** `2026-12-24-auto-business-v2.2.1-full-implementation.md`; its Global Constraints, Spec, and Review Focus apply verbatim.

**Repositories:** `factory-ai`, `fusion-console`, `fusion-cowork`, `fusion-osagent`, `fusion-browser`, and actual input endpoints. Preserve each repository's existing language and test conventions.

**Hard boundary:** isolated tests never target Freelancer/Upwork/employer production UI. No production ownership activation, real upload, bid, formal delivery, payment, or external commercial claim.

### Task 19: Isolated production registration and dependency acceptance

**Files:**
- Create: `factory-ai/internal/production/{registration.go,isolation.go,dependencies.go}` and migrations/tests
- Modify: Console production setup runner and cowork production workflow entry points
- Create: production acceptance config/schema and sanitized logs

**Interfaces:**
- Consumes: factory-ai production identity, access policy, ownership/lease, executor capability, and evidence store.
- Produces: isolated run registration before start, per-run root/environment manifest, dependency lock/hashes, vulnerability report, build hash, verification hash, and artifact hash.

- [ ] **RED:** production start without unique registration, valid owner, supported executor, policy or isolated root rejects. Duplicate `(tenant,milestone,contract_version,build_version)` starts zero additional runs.
- [ ] **GREEN:** register production before dispatch; bind executor/budget/policy and start under CorrelationRegistry. Late starts consult tombstones; same identity and same input remain idempotent.
- [ ] Freeze production version with `sow_hash`, target OS/architecture/libc/runtime ABI, base-image digest, dependency-declaration hash, input hash, budget reservation, and correlation ID. Changed managed inputs create a linked immutable build version and retain cumulative cost.
- [ ] Every run uses a new empty workspace, separate dependency/cache/temp directories, and no ambient credentials/home config. Only approved public package origins may be contacted during `deps-resolve`; commercial endpoints remain disabled. Disable install scripts and unapproved source builds; never reuse a macOS host cache for Linux artifacts.
- [ ] Resolve dependencies from reviewed declarations, verify hashes/signatures/digests/licenses, and publish immutable target-specific lock/cache plus SBOM. Dependency changes require review, a new lock/cache, rescan and offline restore.
- [ ] Vulnerability scanning uses a pinned scanner plus separately synced, checksummed, non-expired, time-bounded database. Prove offline empty scans before use; baseline and changed sets use the same snapshot. Missing/incomplete/expired scans and new/worsened/prohibited/unapproved high-risk findings block.
- [ ] Build with network denied, read-only lock/cache, isolated writable output, no host credentials/desktop/production access, trimmed host paths, and no bytecode/cache artifacts. Prove offline clean rebuild performs zero network requests.
- [ ] At most two dependency additions per work milestone; changing run IDs does not reset the cap. Enforce declared file count/bytes and classify generated caches/build outputs separately from submitted files.
- [ ] Independent acceptance consumes built artifact and tests G3 behavior in a fresh environment, not the Builder's own claims. Retain sanitized build/test logs and hashes.
- [ ] Run focused tests plus each touched repository's full suite; clean process fixtures and retain final reports.

### Task 20: SOW, build, independent G3 verification, and artifact binding

**Files:**
- Modify: `internal/server/businessbuilder.go` only where isolated G3 integration is required; Console production API/UI and cowork workflow nodes
- Create: `web/src/business/ProductionVerification.tsx` or focused equivalent, tests

**Interfaces:**
- Consumes: Task 19 manifests and factory-ai evidence/compliance APIs.
- Produces final G3 binding `sow_hash + build_id + verification_hash + artifact_hash`, separate `acceptance_pass` and `delivery_ready` facts.

- [ ] **RED:** changing SOW, build, verification, or artifact after G3 invalidates approval; skipped verification cannot become pass; successful build cannot imply client acceptance.
- [ ] **GREEN:** G3 presents exact SOW diff, requirement/acceptance matrix, build ID, verification report, final package hash, amount/currency/deadline/account, and policy/compliance verdict. Human approval consumes once and binds immutable bytes.
- [ ] Independent verifier reruns declared acceptance cases and adversarial fixtures against final package. Evidence includes executor/version/environment, start/end, result, logs and artifact references; no self-attestation.
- [ ] Production disputes freeze new delivery but preserve read-only reconciliation and evidence. Scope changes create a new milestone/contract version and new production identity.
- [ ] Artifact upload, formal submit, and notification remain separate operation/action keys and separate receipts. Build/test completion grants none of them.
- [ ] UI uses existing Console design system and bilingual locales; shows unsupported executor/ownership states visibly.
- [ ] Run unit/integration/browser tests against local artifact server; no external delivery.

### Task 21: Lease-bound osagent and browser workers

**Files:**
- Modify: `fusion-osagent/os_agent/adapters/*`, agent lifecycle, `fusion-browser/Sources/FusionBrowser/*`, actual input endpoint adapters
- Create: per-lease worker coordinator and tests in owning repositories; no unreviewed cross-repo abstraction

**Interfaces:**
- Consumes: binding `{session_id,epoch,lease_id,operation_id,step_id,expires_at}` and downstream cancellation API.
- Produces: independent short-lived process group per lease, allowlisted GUI actions, evidence refs, cooperative cancellation, terminal/quarantine report.

- [ ] **RED:** missing/expired/rolled-back lease denies at enqueue, dequeue and immediately before effect; worker termination leaves no queued action able to execute; blank screenshot cannot authorize sensitive action.
- [ ] **GREEN:** actual input endpoint receives and persists binding with queued command. Recheck at all three points; cancellation first bans epoch globally, then sends idempotent downstream cancel.
- [ ] Spawn one independent osagent worker/process group per lease with `start_new_session=True`, unique session/epoch/lease binding, bounded lifetime, heartbeat, ownership registry, and full child/process-group reaping. Workers cannot launch persistent applications; only Supervisor creates/registers/destroys managed apps, browser instances, and sessions.
- [ ] Worker policy explicitly allowlists origins/fields/actions and carries no ambient authority. Sensitive actions require fresh pre-effect screenshot and deterministic element/field/target assertion; model cannot relax it.
- [ ] Process-group termination, startup reconciliation and timeout cleanup cover children. Unexpected extra window/origin, missing screenshot, ownership mismatch, or failed cancellation quarantines resource and blocks new effects.
- [ ] Browser Swift/executor changes use native tests/builds where available; osagent offline/stub tests must also drive actual adapter boundary with fake input daemon, not only test mocks.
- [ ] Browser upload response remains `unsupported` until real selection evidence and endpoint receipt exist. Never promote DOM acknowledgement into upload/delivery proof.
- [ ] Run full suites, race/crash/lease-expiry/duplicate-command tests, and sanitized acceptance logs.

### Task 22: Own-site end-to-end P4 acceptance and quarantine recovery

**Files:**
- Create: local own-site fixture server under an appropriate test directory, isolated acceptance scripts, `docs/auto-business-v2.2.1-p4-acceptance.md`
- Modify: only wiring defects exposed by acceptance

**Interfaces:**
- Consumes: Tasks 12, 19–21. Fixture site has selection, upload, submit, notification, acceptance and payment simulation endpoints with independent receipts, never external network.

- [ ] **RED:** acceptance refuses non-loopback target or missing isolation marker; direct CDP acknowledgement without endpoint receipt fails; revoked lease before queued click yields zero site effects.
- [ ] **GREEN:** execute complete own-site path: policy/owner -> operation/preflight -> isolated worker -> selection evidence -> real upload receipt -> formal submit receipt -> notification receipt -> independent acceptance/payment fixture facts.
- [ ] Verify each receipt independently and record distinct evidence keys. Simulated acceptance/payment remains explicitly fixture data and cannot feed live commercial dashboard without tenant/source isolation.
- [ ] Inject lease expiry, ownership epoch rollback, worker crash after queueing, duplicate click, cancellation timeout, blank screenshot, forbidden origin, and downstream unavailable. Expected: no post-revocation effect, fail-visible manual_verify/quarantine, no blind retry.
- [ ] Recovery requires operator review, fresh ownership/policy, drained queues/process groups, and explicit unquarantine. Old commands never resume automatically.
- [ ] Run all touched full suites and native browser/osagent integration. Stop fixture services/process groups, clean temporary files, retain final evidence/logs. P4 completion is local/test deployment only, not production-platform activation.
