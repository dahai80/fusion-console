# Auto Business V2.2.1 Full Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement and deploy every missing Auto Business V2.2.1 capability across factory-ai, Console, execution, gateway, production isolation, and GUI, then complete an independent requirement-to-runtime audit.

**Architecture:** factory-ai owns policy, commercial state, operations, compliance, evidence, budgets, ownership, and production registration. Console owns authenticated human work and pilot facts. Executors persist correlation and cancellation semantics; gateway enforces policy; isolated workers perform production and lease-scoped GUI effects.

**Tech Stack:** Go 1.26.3 and cgo-free SQLite in factory-ai/Console; React + TypeScript + Tailwind v4 in Console; Python 3.12 in cowork/harness/osagent; Go gateway; Swift fusion-browser; Rust/Python executor. Use existing repository dependencies and UDS/HTTP transports; no new third-party dependency without approval.

**Spec:** `docs/superpowers/specs/2026-12-24-auto-business-v2.2.1-full-implementation-design.md`, plus the binding `docs/auto-business-v2.2-design.md` and all seven files under `docs/auto-business-v2.2/` listed there.

**Module plans:**

- `2026-12-24-auto-business-factory-ai.md` — Tasks 1–10, authoritative control plane.
- `2026-12-24-auto-business-execution-gateway.md` — Tasks 11–14, correlation, cancellation, and model enforcement.
- `2026-12-24-auto-business-console-pilot.md` — Tasks 15–18, pilot, workbench, IMAP, and reporting integration.
- `2026-12-24-auto-business-production-gui.md` — Tasks 19–22, isolated production and GUI execution.
- `2026-12-24-auto-business-deployment-audit.md` — Tasks 23–25, cutover, deployment, and independent audit.

## Global Constraints

- The main design and seven contracts are immutable unless the user explicitly approves a document change. No silent scope reduction.
- Upwork remains excluded. Existing authorized Freelancer award-to-Builder behavior remains unchanged until a verified resource cutover; it never expands to another platform.
- Every bid requires an explicit per-project human G1. No automatic, batch, scheduled, or retry-driven bid.
- No unauthorized bounty claim, push, PR, release, publication, employer negotiation, payment, refund, mailbox mutation, or external GUI action.
- P1A/P1B never call `run.dispatch`; only permitted public/reusable fields and references are imported.
- Only active, unrevoked policy with `expires_at > current UTC seconds` is valid. Missing action permission never inherits from another action.
- `client_accepted` is irreversible and retains its unique delivery slot. Successful effect keys are retained permanently.
- External I/O never runs inside a database transaction. Unknown outcomes never trigger blind resend, retry, channel switching, or budget release.
- `no_llm`, local backend scope, and `no_cache` fail closed before provider traffic, including retries and fallback.
- Email collection uses read-only `EXAMINE` and header-first routing; prohibited/unowned mail persists no message content or per-message record.
- GUI mutation is unavailable until downstream enqueue/dequeue/effect lease checks and cancellation are verified. Empty file-input acknowledgement is `unsupported`.
- No test result may be described as real acceptance, payment, income, or validated hourly return.
- Preserve all pre-existing tracked and untracked work. No reset, clean, checkout-overwrite, broad staging, or destructive cleanup.
- No commits, pushes, PRs, releases, or external issue creation without explicit user approval. Checkpoints are repository-local diffs and test logs, not implicit commits.
- Python commands run after `source /Users/dahai/fusion/.venv/bin/activate`; Go uses gofmt; comments/logs/errors are English-only; no docstrings; meaningful logging required.
- README.md is English-only, README_CN.md Chinese. All GitHub artifacts, if later authorized, are English-only.
- Every behavior task uses RED-GREEN-REFACTOR, runs its repository's full relevant suite, and fixes/reports every encountered failure.
- Temporary test business data is removed after evidence is captured; final logs and reports remain under the owning plan workspace.

## Review Focus

1. **Time and identity boundaries:** exact policy expiry, UTC day boundaries, reused run IDs, UIDVALIDITY changes, and reused delivery rounds must never admit stale authority or duplicate effects. Pinned by Tasks 1, 3, 7, 11, 17, and 18.
2. **Adversarial bytes and interrupted writes:** archive truncation, hash changes, crash between evidence fsync/publication/reference commit, and final-payload replacement must fail closed without cursor movement or false success. Pinned by Tasks 5, 6, 20, and 22.
3. **Concurrent independent processes:** two daemons, CLI workers, or manual and scheduled entry points must preserve single-writer uniqueness and cancellation tombstones. Pinned by Tasks 2, 4, 7, 11, 15, and 23.
4. **Partial downstream capability:** missing cache metadata, unsupported cancellation, unknown effect receipts, missing physical backends, and incomplete isolation must remain visibly blocked rather than degrade to host execution or demo success. Pinned by Tasks 12, 13, 19, 21, and 22.
5. **Honest economics:** duplicate facts, late settlement, FX drift, lower-bound labor, disputes, reversals, and absent real receipts must not inflate contribution or hourly metrics. Pinned by Tasks 8, 9, 18, and 25.

## Task Map

### Tasks 1–10 — factory-ai authority

1. Store pools and access-policy lifecycle, model intersection, retention/hold/purge.
2. Commercial intents, production registration, state transitions, disputes, and aggregate versions.
3. Correlation lifecycle facade, `start_unknown`, cancellation evidence, and executor contract.
4. Operation reservation/preflight and machine/manual/recovery state machine.
5. Deterministic compliance and payload-bound review acknowledgement.
6. Immutable evidence publication and transactional fact/cursor/outbox handling.
7. Resource ownership, lease/epoch validation, per-resource cutover and rollback.
8. Multi-asset reservation, lifecycle settlement, FX, payment, and reversal ledger.
9. Pilot import, labor facts, commercial reporting, and economic contribution.
10. RPC wiring and factory-ai concurrency/restart fault-matrix acceptance.

### Tasks 11–14 — execution and gateway

11. Cowork persistent correlation registry, idempotent start/lookup/cancel, tombstones, restart proof.
12. Executor recovery, downstream lease/epoch enforcement, process-group cleanup, and browser capability restrictions.
13. Harness task-policy admission and signed trusted bindings with exact inherited scopes.
14. Gateway binding verification, physical local routing, no-LLM/no-cache enforcement, and retry/fallback tests.

### Tasks 15–18 — Console and collection

15. Console commercial RPC client and authenticated workbench API with fail-visible mutations.
16. Human G1/G2/G3, operation recovery UI, payment/labor inputs, and honest dashboard.
17. Tenant pilot journal, P1A/P1B deterministic admission, no-dispatch gates, and idempotent P2 import.
18. Shared IMAP header-first collector, policy skips, quarantine, contiguous cursor, and live-failure closure.

### Tasks 19–22 — production and GUI

19. Isolated production registration, dependency resolution, offline vulnerability verification, and bounded builds.
20. SOW/build/G3 independent acceptance, immutable artifact binding, and separate receipts.
21. fusion-browser/AX input epoch validation, durable step dedupe, downstream cancellation, per-lease osagent workers, and receipt validators.
22. Own-site P4 end-to-end acceptance, quarantine recovery, and no-external automation.

### Tasks 23–25 — activation and audit

23. Entry-point inventory, shadow comparison, single-resource cutover/rollback fault matrix, and preserved Freelancer authorization.
24. Build and deploy compatible local/test daemons and Console SPA; run authenticated browser/API end-to-end acceptance and bounded read-only live Scout diagnostics.
25. Full touched-repository suites, cleanup, bilingual documentation, fresh independent audit, and requirement evidence matrix.

## Execution Notes

Work from the approved design. Do not let an implementer substitute example SQL for production migrations, in-memory state for durable state, a disabled route for deployment, or a mocked adapter for the required real-process integration proof. Tasks 1–10 must expose interfaces before dependent modules begin. Independent module work may run in parallel only after those interfaces are frozen; integration and resource cutover remain serial.

No execution commits are authorized in this plan. Review packages therefore use recorded base/head revisions plus explicit untracked-file manifests and working-tree diffs. If the user later authorizes commits, make only narrow task-scoped commits after confirming exactly which pre-existing files belong to this work.
