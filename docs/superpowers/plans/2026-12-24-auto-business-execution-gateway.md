# Auto Business V2.2.1 Execution and Gateway Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Execute Tasks 11–14 after factory-ai interfaces are frozen; each task is independently reviewed.

**Parent:** `2026-12-24-auto-business-v2.2.1-full-implementation.md`; its Global Constraints, Spec, and Review Focus apply verbatim.

**Repositories:** `fusion-cowork`, `fusion-executor`, `fusion-harness`, `fusion-gateway` under `/Users/dahai/fusion/`.

**Environment:** `source /Users/dahai/fusion/.venv/bin/activate` before Python work. Python JSONL readers use `.split("\n")`. No new external harness dependency.

### Task 11: Durable cowork correlation and cancellation

**Files:**
- Create: `fusion_cowork/server/correlation.py`, `fusion_cowork/server/correlation_rpc.py`, tests
- Modify: `fusion_cowork/server/work_items.py`, `fusion_cowork/server/daemon.py`, relevant dispatch entry points and README files

**Interfaces:**
- Consumes: factory-ai `StartRequest`, `RunFact`, `CancelFact` shapes; verified local/cowork capability records.
- Produces: `CorrelationRegistry.start(request) -> RunRef`, `.lookup(tenant_id,run_id) -> RunFact`, `.cancel(tenant_id,run_id) -> CancelFact`; UDS methods `execution.start`, `execution.lookup`, `execution.cancel`, `execution.capability`.
- Registry persists before execution under per-tenant/run lock and uses atomic JSON/SQLite storage plus fsync; storage is not work-item labels.

- [ ] **RED:** same key/same input returns original run; same key/different input rejects; cancel-before-start and restart+late duplicate start produce zero actual starts.
- [ ] **GREEN:** durable records include tenant/run/production identity/input hash/executor/budget/policy binding/status/cancel tombstone/final cost. Dispatch cannot bypass registry.
- [ ] Start response loss becomes `start_unknown`; only lookup proceeds. No immediate retry. Startup reconciliation queries existing IDs before any new work.
- [ ] Cancellation stores tombstone first, then issues idempotent downstream cancellation. Unknown executor never assumes cancelled. Separate request, receipt, terminal, final cost; late completion does not resume cancelled/disputed work.
- [ ] Local unsupported execution stays `unsupported`, not silent success. Machine execution requires factory-ai recorded verified capability.
- [ ] Independent reader remains possible while writers are busy; lock timeouts fail visibly and never leak child processes.
- [ ] Run focused tests, `pytest tests/` for cowork, and a real daemon restart/cross-client correlation test.

### Task 12: Executor recovery and downstream lease/epoch enforcement

**Files:**
- Modify: executor dispatch/queue/worker lifecycle files identified by repository map, `fusion_cowork/fusion_browser.py`, `fusion_cowork/managed_browser.py`
- Create: shared small standard-library execution-gate module in each runtime boundary (no unverified cross-repo import), tests

**Interfaces:**
- Consumes: `CorrelationRegistry`, GUI binding `{session_id,epoch,lease_id,operation_id,step_id,expires_at}`.
- Produces: enqueue/dequeue/pre-effect gate results and cancellation by operation/lease/epoch, with auditable denial reasons.

- [ ] **RED:** worker killed after enqueue does not remove queued downstream action; revocation first bans epoch then cancels; queued GUI action cannot fire after lease expiry or ownership rollback.
- [ ] **GREEN:** persist queue records before process launch. Check binding at enqueue, dequeue, and immediately before the actual browser/input effect. Duplicate step IDs are idempotent and never repeated after revocation.
- [ ] Replace singleton commercial execution with independent short-lived process group per lease. Stop tracks process group and children; startup/exit reconciliation detects leftovers and fails closed.
- [ ] Browser process config no longer grants blanket commercial capabilities from requested origins. CDP remote origins are restricted to explicit test/own-site configuration; browser upload acknowledgement is not delivery evidence.
- [ ] Downstream cancellation never interprets transport timeout as terminal. Record request/receipt separately; `start_unknown` recovery uses registry lookup.
- [ ] Run executor full tests, cowork browser tests, process-group fault injection, and offline UDS integration. Do not send real platform actions.

### Task 13: Harness trusted task-policy binding

**Files:**
- Create: `fusion_harness/task_policy.py`, `tests/test_task_policy.py`
- Modify: `fusion_harness/__init__.py`, lifecycle/tool admission integration only where binding is consumed, README files

**Interfaces:**
- Consumes: signed/trusted policy snapshot from gateway/factory-ai; no model-provided authority fields.
- Produces: `TaskPolicyBinding` immutable value with tenant/task/action/model/backend/no-cache/lease/epoch/allowed_origins/allowed_fields; `bind_task_policy`, `intersect_policy`, `verify_task_context`.
- Harness remains standard-library only.

- [ ] **RED:** model text cannot elevate task/action, allowed fields, backend, origins, lease, or no-cache; tool retry/fallback/subtask/summary cannot escape parent intersection.
- [ ] **GREEN:** bind policy before pre-LLM admission, propagate immutable context to lifecycle/tool_admit, and persist hash/reference in usage/gate events without sensitive content.
- [ ] `no_llm` rejects all model/tool inference paths; explicit `no_cache` is required at model call boundary. Unknown task policy fails closed rather than defaulting to chat permissions.
- [ ] Retry/fallback/subtask/summary bindings are explicit actual routes and intersect caller, task, and platform scope. Contradictory contexts fail with actionable English error.
- [ ] Run `python -m unittest` / repository-declared harness suite and API compatibility tests.

### Task 14: Gateway physical routing and inference-side no-cache

**Files:**
- Modify: `internal/harness/gate.go`, `manager.go`, `cache.go`, provider routing/config/auth paths and tests
- Create: focused task-policy/routing tests and acceptance doc

**Interfaces:**
- Consumes: trusted `TaskPolicyBinding`; factory-ai `ModelScope` values `auto/no_llm/local_first/cloud_first/local_only/cloud_only/explicit`.
- Produces: selected backend/route evidence and fail-closed errors. Inference request carries actual `no_cache` behavior, not only a metadata label.

- [ ] **RED:** loopback URL does not prove local model; cloud fallback under local-only rejects; explicit route falls back only to explicitly allowed targets; cache lookup/store still occurs when policy says no-cache.
- [ ] **GREEN:** `run.dispatch` binds `tenant, run_id, policy_version, model_scope, allowed_backends` from server-resolved trusted policy, intersected with source contract. Only controlled gateway egress is permitted; direct provider calls reject. Missing/forged/expired/revoked/conflicting/disabled bindings reject before provider traffic. Resolve physical provider/endpoint and model identity before admission; verify actual route after selection and again before request.
- [ ] Implement all scopes plus `allowed_backends`, `max_daily_tokens`, and mandatory `no_cache`. `no_llm` returns before provider selection; quotas count subtasks/retries/fallbacks/summaries.
- [ ] no-cache must bypass response lookup, semantic/exact cache, prefix reuse, persistent KV and write-back/spool reuse for the bound request. Require verified inference-side no-retention capability for every reachable backend, including retries/fallbacks; unknown capability fails closed. Prove provider/request evidence without logging prompts or secrets.
- [ ] Preserve trusted-caller rules for worker attribution; task policy cannot be self-asserted by arbitrary clients. Auth failure, absent binding, route mismatch, or exhausted quota fails closed.
- [ ] Run gateway `go test ./... -count=1`, vet/gofmt, real local daemon with fake loopback/cloud providers, no-cache counter assertions, and cross-restart policy enforcement.
