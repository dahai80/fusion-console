# RFC-012 Worker Attribution End-to-End Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Carry the dispatched worker identity from Console through Gateway into the shared Harness ledger so the Console dashboard classifies worker spend as `worker`, not `brain`.

**Architecture:** Three coordinated PRs, one per repo. Console emits a trusted `X-Fusion-Agent: <worker-name>` header on worker dispatches. Gateway parses that header from trusted callers only and stamps it onto the post_llm `TraceContext.AgentName`. Harness records `source = "agent:<name>"` (instead of provider) when the agent name is present, and exposes `post_llm` on the same shared UDS daemon that already serves `usage.query`. No prompt-text or correlation-id inference — unattributed traffic stays unattributed.

**Tech Stack:** Go (console, gateway); Python stdlib (harness: socket/threading/sqlite3). No new third-party deps.

**Spec:** Issue bodies are the spec:
- `dahai80/fusion-console#201` — consumer contract: `source = "agent:<configured-worker>"`, tenant/work-item/attempt preserved, retries idempotent.
- `dahai80/fusion-gateway#902` — producer contract: explicit `completion_tokens`, `prompt_total`, tenant, `TraceContext.AgentName` + `BrainMode`.
- `dahai80/fusion-harness#416` — single shared UDS daemon accepting both `post_llm` (gateway) and `usage.query` (console); restart/replay must not change totals.

## Global Constraints

- All GitHub artifacts (issues, PRs, commits, comments, reviews) English-only.
- Code comments and log lines English-only.
- Go: gofmt (tabs) wins over monorepo 4-space rule. Python: 4-space multiples, no docstrings, always log.
- No new third-party dependencies in any repo (harness must stay pure stdlib).
- Cross-repo PRs merge order: harness first (accepts new field, backward-compat), gateway second (emits new field), console third (emits new header). Each PR must be self-contained and mergeable without the others being merged yet.
- Trusted-caller gate for `X-Fusion-Agent` mirrors the existing `correlation.trusted_task_keys` whitelist; untrusted callers must not be able to forge worker attribution.
- No push/PR/merge without explicit user approval.

## Review Focus

1. **Untrusted caller sends `X-Fusion-Agent: fake-worker`.** Expected: gateway ignores the header, ledger records `source=provider`, console shows it as brain. Test in Task 5.
2. **Legacy WAL entry without `agent_name` field is replayed after the gateway upgrade.** Expected: ledger still parses, `source=provider`, no crash. Test in Task 4.
3. **Worker attempt fails and retries.** Expected: two events with the same `work_item_id`, different `attempt`, both keep the same `agent:<name>` source, dashboard totals count both. Test in Task 8.
4. **Two daemons (HarnessService, UdsIngestServer) started on the same socket.** Expected: the second one refuses with a clear error instead of unlinking the first one's socket. Test in Task 6.
5. **Brain turn (no `X-Fusion-Agent`) and worker turn hit the same conversation.** Expected: brain lands in `brain_tokens`, worker in `worker_tokens`; totals reconcile. Test in Task 8.

---

### Task 1: Harness ledger accepts `agent_name` and `tenant_id` from event payload

**Files:**
- Modify: `fusion-harness/fusion_harness/usage_query.py:83-130`
- Test: `fusion-harness/tests/test_rfc012_worker_attribution.py`

**Interfaces:**
- Consumes: existing `UsageLedger.record_post_llm(payload, tenant_id="")` signature.
- Produces: when `payload["trace_context"]["agent_name"]` is non-empty, `source = "agent:" + agent_name`; otherwise unchanged (`source = provider`). `tenant_id` keyword still works; new behavior reads `payload["tenant_id"]` as a fallback when the kwarg is empty.

- [ ] **Step 1: Write the failing test**

```python
def test_agent_name_becomes_source():
    ledger = UsageLedger()
    event = {
        "request_id": "r1", "provider": "fusion-mlx", "model": "glm-5",
        "metered_tokens": 11, "completion_tokens": 3, "cached_tokens": 0,
        "raw_tokens": 11,
        "trace_context": {"work_item_id": "WI-1", "dispatch_id": "a1", "agent_name": "worker-x"},
        "tenant_id": "team-t",
    }
    ledger.record_post_llm(event)
    rows = ledger.query(session_id="WI-1")["rows"]
    assert len(rows) == 1
    assert rows[0]["source"] == "agent:worker-x"
    assert rows[0]["tokens_in"] == 8
    assert rows[0]["tokens_out"] == 3
    assert rows[0]["tenant_id"] == "team-t"


def test_no_agent_name_keeps_provider_source():
    ledger = UsageLedger()
    event = {
        "request_id": "r2", "provider": "fusion-mlx", "model": "glm-5",
        "metered_tokens": 11, "completion_tokens": 3, "cached_tokens": 0,
        "raw_tokens": 11,
        "trace_context": {"work_item_id": "WI-2"},
    }
    ledger.record_post_llm(event)
    rows = ledger.query(session_id="WI-2")["rows"]
    assert rows[0]["source"] == "fusion-mlx"
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py::test_agent_name_becomes_source -x -q`
Expected: FAIL — `source` is `fusion-mlx`, not `agent:worker-x`.

- [ ] **Step 3: Implement agent_name → source in `record_post_llm`**

In `fusion_harness/usage_query.py` `record_post_llm`, after `trace = payload.get("trace_context", {})`:
```python
agent_name = str(trace.get("agent_name", "") or "")
source = "agent:" + agent_name if agent_name else str(payload.get("provider", "") or "")
```
Replace `source=payload.get("provider", "")` with `source=source`. For `tenant_id`, prefer the kwarg but fall back: `tenant_id = tenant_id or str(payload.get("tenant_id", "") or "")`.

- [ ] **Step 4: Run tests to verify both pass**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py -q`
Expected: 2 passed.

- [ ] **Step 5: Run full harness suite to confirm no regression**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/ -q -k "usage or ingest or service"`
Expected: all pass.

- [ ] **Step 6: Commit**

```bash
cd /Users/dahai/fusion/fusion-harness
git add fusion_harness/usage_query.py tests/test_rfc012_worker_attribution.py
git commit -m "feat(usage): record agent_name as source for worker attribution (#416)"
```

---

### Task 2: Harness service.py dispatches `post_llm` method

**Files:**
- Modify: `fusion-harness/fusion_harness/service.py:161-203` (dispatch_line)
- Test: `fusion-harness/tests/test_rfc012_worker_attribution.py` (extend)

**Interfaces:**
- Consumes: Task 1 ledger with agent_name support.
- Produces: `HarnessService.dispatch_line` accepts `{"method":"post_llm", "params":{...}}` and writes through `self.ledger.record_post_llm(params)`. Returns `{jsonrpc, id, result:{ok:true, event_id, deduped}}` JSON-RPC envelope (matches existing service.py shape, not uds_ingest shape).

- [ ] **Step 1: Write the failing test**

```python
def test_service_dispatch_post_llm():
    from fusion_harness.service import HarnessService
    svc = HarnessService(socket_path="/tmp/unused-rfc012-test.sock")
    req = json.dumps({
        "jsonrpc": "2.0", "id": 1, "method": "post_llm",
        "params": {
            "request_id": "r3", "provider": "fusion-mlx", "model": "glm-5",
            "metered_tokens": 11, "completion_tokens": 3, "cached_tokens": 0,
            "raw_tokens": 11,
            "trace_context": {"work_item_id": "WI-3", "agent_name": "worker-y"},
            "tenant_id": "team-t",
        },
    }).encode()
    resp = svc.dispatch_line(req)
    assert resp.get("result", {}).get("ok") is True
    assert resp["result"]["event_id"] == "r3"
    rows = svc.ledger.query(session_id="WI-3")["rows"]
    assert len(rows) == 1
    assert rows[0]["source"] == "agent:worker-y"
    # Replay must not double-count
    resp2 = svc.dispatch_line(req)
    assert resp2["result"].get("deduped") is True
    rows = svc.ledger.query(session_id="WI-3")["rows"]
    assert len(rows) == 1
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py::test_service_dispatch_post_llm -x -q`
Expected: FAIL — `error.code == "method_not_found"`.

- [ ] **Step 3: Add `post_llm` to dispatch_line and a handler**

In `service.py` `dispatch_line`, add before the method_not_found fallback:
```python
if method == "post_llm":
    return self._result(msg_id, self._post_llm(params))
```
Add handler on HarnessService:
```python
def _post_llm(self, params):
    event_id = str(params.get("request_id", "") or params.get("event_id", "") or "")
    if not event_id:
        raise ValueError("missing request_id/event_id")
    inserted = self.ledger.record_post_llm(params)
    return {"ok": True, "event_id": event_id, "deduped": not inserted}
```
`record_post_llm` already returns False on duplicate via `_seen` set; reuse it. Add `"post_llm"` to the `hello` capabilities list.

- [ ] **Step 4: Run tests to verify both pass**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py -q`
Expected: 3 passed.

- [ ] **Step 5: Commit**

```bash
cd /Users/dahai/fusion/fusion-harness
git add fusion_harness/service.py tests/test_rfc012_worker_attribution.py
git commit -m "feat(service): accept post_llm on shared UDS daemon (#416)"
```

---

### Task 3: uds_ingest.py dispatches `usage.query` with JSON-RPC envelope

**Files:**
- Modify: `fusion-harness/fusion_harness/uds_ingest.py:160-182` (_dispatch_line)
- Test: `fusion-harness/tests/test_rfc012_worker_attribution.py` (extend)

**Interfaces:**
- Consumes: Task 1 ledger.
- Produces: `UdsIngestServer._dispatch_line` accepts `usage.query` and returns a JSON-RPC 2.0 envelope `{"jsonrpc":"2.0","id":...,"result":{"rows":[...],"total":N}}` matching the console client decoder. All other methods keep the legacy `{ok:...}` shape (gateway contract is unchanged).

- [ ] **Step 1: Write the failing test**

```python
def test_ingest_dispatch_usage_query_returns_jsonrpc_envelope():
    from fusion_harness.uds_ingest import UdsIngestServer
    from fusion_harness.usage_query import UsageLedger
    ledger = UsageLedger()
    ledger.record_post_llm({
        "request_id": "r4", "provider": "fusion-mlx", "model": "glm-5",
        "metered_tokens": 11, "completion_tokens": 3,
        "trace_context": {"work_item_id": "WI-4", "agent_name": "worker-z"},
    })
    srv = UdsIngestServer(socket_path="/tmp/unused-rfc012-ingest.sock", ledger=ledger)
    resp = srv._dispatch_line(json.dumps({
        "jsonrpc": "2.0", "id": 7, "method": "usage.query",
        "params": {"session_id": "WI-4"},
    }).encode())
    assert resp.get("jsonrpc") == "2.0"
    assert resp.get("id") == 7
    rows = resp["result"]["rows"]
    assert len(rows) == 1
    assert rows[0]["source"] == "agent:worker-z"
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py::test_ingest_dispatch_usage_query_returns_jsonrpc_envelope -x -q`
Expected: FAIL — currently returns `{"ok": false, "error": "unknown method 'usage.query'"}`.

- [ ] **Step 3: Add `usage.query` branch in `_dispatch_line`**

Before the unknown-method fallback in `uds_ingest.py`:
```python
if method == "usage.query":
    out = self.ledger.query(
        session_id=str(params.get("session_id", "")),
        trace_id=str(params.get("trace_id", "")),
        user=str(params.get("user", "")),
        since=float(params.get("since", 0.0) or 0.0),
        until=float(params.get("until", 0.0) or 0.0),
        granularity=str(params.get("granularity", "") or ""),
        tenant_id=str(params.get("tenant_id", "")),
    )
    rows = [{**r, "ts": r.get("timestamp", 0.0), "session_id": r.get("session_id", "")} for r in out["rows"]]
    return {"jsonrpc": "2.0", "id": msg_id, "result": {"rows": rows, "total": out["total"]}}
```
Add `"usage.query"` to the hello capabilities list. If `self.ledger is None`, return a JSON-RPC error envelope with code `internal_error` and message `"usage.query requires a ledger"`.

- [ ] **Step 4: Run tests to verify both pass**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py -q`
Expected: 4 passed.

- [ ] **Step 5: Commit**

```bash
cd /Users/dahai/fusion/fusion-harness
git add fusion_harness/uds_ingest.py tests/test_rfc012_worker_attribution.py
git commit -m "feat(ingest): serve usage.query with JSON-RPC envelope on ingest socket (#416)"
```

---

### Task 4: Gateway parses trusted `X-Fusion-Agent` header into TraceContext

**Files:**
- Modify: `fusion-gateway/internal/server/task_context.go:31-67` (taskContext struct + parseTaskContext)
- Modify: `fusion-gateway/internal/harness/spool.go:38-43` (TraceContext already has AgentName; ensure emit)
- Modify: `fusion-gateway/internal/server/harness_hooks.go:127-134` (populate AgentName)
- Test: `fusion-gateway/internal/server/task_context_rfc012_test.go`

**Interfaces:**
- Consumes: nothing new from earlier tasks (harness PR is mergeable independently).
- Produces: `taskContext.AgentName string`; `parseTaskContext` reads `X-Fusion-Agent` (max 256 chars, trimmed); `taskContextForSink` keeps the existing trust gate. `TraceContext.AgentName` is populated in `emitHarnessPost` from `task.AgentName`.

- [ ] **Step 1: Write the failing test**

```go
func TestParseTaskContextAgentHeader(t *testing.T) {
    req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
    req.Header.Set("X-Fusion-Work-Item", "WI-X")
    req.Header.Set("X-Fusion-Agent", "worker-alpha")
    got := parseTaskContext(req)
    if got.AgentName != "worker-alpha" {
        t.Fatalf("AgentName = %q, want worker-alpha", got.AgentName)
    }
}

func TestTaskContextForSinkUntrustedDropsAgentName(t *testing.T) {
    req := httptest.NewRequest("POST", "/", nil)
    req.Header.Set("X-Fusion-Work-Item", "WI-X")
    req.Header.Set("X-Fusion-Agent", "fake-worker")
    ctx := withTaskContext(req, parseTaskContext(req)).Context()
    got := taskContextForSink(ctx, "untrusted", false, nil)
    if got.AgentName != "" {
        t.Fatalf("untrusted caller's agent header leaked: %q", got.AgentName)
    }
}

func TestTaskContextForSinkTrustedKeepsAgentName(t *testing.T) {
    req := httptest.NewRequest("POST", "/", nil)
    req.Header.Set("X-Fusion-Work-Item", "WI-X")
    req.Header.Set("X-Fusion-Agent", "worker-alpha")
    ctx := withTaskContext(req, parseTaskContext(req)).Context()
    got := taskContextForSink(ctx, "trusted-key", false, []string{"trusted-key"})
    if got.AgentName != "worker-alpha" {
        t.Fatalf("trusted caller's agent name lost: %q", got.AgentName)
    }
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd /Users/dahai/fusion/fusion-gateway && go test ./internal/server -run "TestParseTaskContextAgentHeader|TestTaskContextForSink.*AgentName" -v`
Expected: compile FAIL — `taskContext` has no field `AgentName`.

- [ ] **Step 3: Add AgentName to taskContext and parseTaskContext**

In `task_context.go`:
- Add `taskHeaderAgent = "X-Fusion-Agent"` to the const block.
- Add `AgentName string` to the `taskContext` struct.
- In `parseTaskContext`, add `AgentName: grab(taskHeaderAgent),`.
- In `taskContextForSink`, the existing trust gate already returns the zero struct for untrusted callers, so `AgentName` is dropped automatically — no extra logic needed.

- [ ] **Step 4: Populate TraceContext.AgentName in emitHarnessPost**

In `harness_hooks.go` `emitHarnessPost`, change the TraceContext literal:
```go
TraceContext: harness.TraceContext{WorkItemID: task.WorkItemID, DispatchID: task.AttemptID, AgentName: task.AgentName},
```

- [ ] **Step 5: Run tests to verify all pass**

Run: `cd /Users/dahai/fusion/fusion-gateway && go test ./internal/server -run "TestParseTaskContext|TestTaskContextForSink" -v`
Expected: all PASS.

- [ ] **Step 6: Run full gateway suite**

Run: `cd /Users/dahai/fusion/fusion-gateway && go test ./... -count=1 2>&1 | tail -20`
Expected: no new failures.

- [ ] **Step 7: Commit**

```bash
cd /Users/dahai/fusion/fusion-gateway
git add internal/server/task_context.go internal/server/harness_hooks.go internal/server/task_context_rfc012_test.go
git commit -m "feat(server): parse trusted X-Fusion-Agent into TraceContext.AgentName (#902)"
```

---

### Task 5: Gateway emits explicit `completion_tokens`, `prompt_total`, `tenant_id` on PostLLMEvent

**Files:**
- Modify: `fusion-gateway/internal/harness/spool.go:45-56` (PostLLMEvent struct)
- Modify: `fusion-gateway/internal/server/harness_hooks.go:128-134` (populate new fields)
- Test: `fusion-gateway/internal/harness/spool_rfc012_test.go`

**Interfaces:**
- Consumes: Task 4 (AgentName populated).
- Produces: `PostLLMEvent` gains `CompletionTokens int64 json:"completion_tokens,omitempty"`, `PromptTotal int64 json:"prompt_total,omitempty"`, `TenantID string json:"tenant_id,omitempty"`. `emitHarnessPost` sets all three from existing locals (completionTokens, promptTokens, harnessIdentity(ctx) tenant). `omitempty` preserves missing-usage semantics — zero means "not measured", never an invented measured zero.

- [ ] **Step 1: Write the failing test**

```go
func TestPostLLMEventCarriesCompletionAndTenant(t *testing.T) {
    ev := harness.PostLLMEvent{
        RequestID: "r1", Provider: "fusion-mlx", Model: "glm-5",
        MeteredTokens: 11, CompletionTokens: 3, PromptTotal: 8, TenantID: "team-t",
        TraceContext: harness.TraceContext{WorkItemID: "WI-1", AgentName: "worker-alpha"},
    }
    b, err := json.Marshal(ev)
    if err != nil { t.Fatal(err) }
    var m map[string]any
    if err := json.Unmarshal(b, &m); err != nil { t.Fatal(err) }
    if m["completion_tokens"] != float64(3) { t.Fatalf("completion_tokens missing: %v", m) }
    if m["prompt_total"] != float64(8) { t.Fatalf("prompt_total missing: %v", m) }
    if m["tenant_id"] != "team-t" { t.Fatalf("tenant_id missing: %v", m) }
    tc := m["trace_context"].(map[string]any)
    if tc["agent_name"] != "worker-alpha" { t.Fatalf("agent_name missing: %v", tc) }
}

func TestPostLLMEventOmitsEmptyOptionals(t *testing.T) {
    ev := harness.PostLLMEvent{RequestID: "r2", Provider: "p", Model: "m"}
    b, _ := json.Marshal(ev)
    var m map[string]any
    _ = json.Unmarshal(b, &m)
    if _, ok := m["completion_tokens"]; ok { t.Fatal("zero completion_tokens must be omitted") }
    if _, ok := m["tenant_id"]; ok { t.Fatal("empty tenant_id must be omitted") }
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd /Users/dahai/fusion/fusion-gateway && go test ./internal/harness -run TestPostLLMEvent -v`
Expected: compile FAIL — no field `CompletionTokens`.

- [ ] **Step 3: Add new fields to PostLLMEvent**

In `spool.go` `PostLLMEvent`, after `CachedTokens`:
```go
CompletionTokens int64  `json:"completion_tokens,omitempty"`
PromptTotal      int64  `json:"prompt_total,omitempty"`
TenantID         string `json:"tenant_id,omitempty"`
```

- [ ] **Step 4: Populate new fields in emitHarnessPost**

In `harness_hooks.go` `emitHarnessPost`, the `event :=` literal gains:
```go
CompletionTokens: int64(completionTokens),
PromptTotal:      int64(promptTokens),
TenantID:         func() string { _, t, _ := harnessIdentity(ctx); return t }(),
```
Move the `_, tenantID, _ := harnessIdentity(ctx)` line up above the event literal and use it directly (the trailing `RecordUsage` call already resolves it; hoist it).

- [ ] **Step 5: Run tests to verify all pass**

Run: `cd /Users/dahai/fusion/fusion-gateway && go test ./internal/harness ./internal/server -count=1 2>&1 | tail -10`
Expected: all PASS.

- [ ] **Step 6: Commit**

```bash
cd /Users/dahai/fusion/fusion-gateway
git add internal/harness/spool.go internal/server/harness_hooks.go internal/harness/spool_rfc012_test.go
git commit -m "feat(harness): emit completion_tokens, prompt_total, tenant_id on post_llm (#902)"
```

---

### Task 6: Single-daemon guard — refuse to start on an in-use socket

**Files:**
- Modify: `fusion-harness/fusion_harness/service.py:81-95` (start)
- Modify: `fusion-harness/fusion_harness/uds_ingest.py` (start method)
- Test: `fusion-harness/tests/test_rfc012_worker_attribution.py` (extend)

**Interfaces:**
- Consumes: nothing new.
- Produces: Both `start()` methods probe the socket before unlinking. If the socket is live (a connection succeeds), raise `RuntimeError("harness socket already in use: <path>")`. Only unlink if the socket file exists but no one answers (stale after a crash).

- [ ] **Step 1: Write the failing test**

```python
def test_second_daemon_on_live_socket_refuses():
    import socket as _socket
    from fusion_harness.service import HarnessService
    sock_path = "/tmp/rfc012-live-test.sock"
    try:
        os.unlink(sock_path)
    except FileNotFoundError:
        pass
    first = HarnessService(socket_path=sock_path)
    first.start()
    try:
        second = HarnessService(socket_path=sock_path)
        try:
            second.start()
            assert False, "second start must refuse on a live socket"
        except RuntimeError as e:
            assert "already in use" in str(e)
        # First daemon still answers after the refused second start
        c = _socket.socket(_socket.AF_UNIX, _socket.SOCK_STREAM)
        c.connect(sock_path)
        c.sendall(b'{"jsonrpc":"2.0","id":1,"method":"hello"}\n')
        data = c.recv(4096)
        assert b"fusion-harness" in data
        c.close()
    finally:
        first.stop()
        try:
            os.unlink(sock_path)
        except FileNotFoundError:
            pass
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py::test_second_daemon_on_live_socket_refuses -x -q`
Expected: FAIL — second daemon unlinks first's socket and the first daemon stops answering.

- [ ] **Step 3: Add liveness probe before unlink in service.py**

In `service.py` `start()`, before `os.unlink(self.socket_path)`:
```python
if os.path.exists(self.socket_path):
    probe = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    probe.settimeout(0.5)
    try:
        probe.connect(self.socket_path)
        probe.close()
        raise RuntimeError("harness socket already in use: %s" % self.socket_path)
    except (ConnectionRefusedError, FileNotFoundError, OSError):
        pass
    finally:
        try:
            probe.close()
        except OSError:
            pass
    os.unlink(self.socket_path)
```
Mirror the same probe in `uds_ingest.py` `start()`.

- [ ] **Step 4: Run tests to verify all pass**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_worker_attribution.py -q`
Expected: 5 passed.

- [ ] **Step 5: Commit**

```bash
cd /Users/dahai/fusion/fusion-harness
git add fusion_harness/service.py fusion_harness/uds_ingest.py tests/test_rfc012_worker_attribution.py
git commit -m "fix(service): refuse to start on a live socket instead of unlinking (#416)"
```

---

### Task 7: Console traceContext carries worker name; emit `X-Fusion-Agent` header

**Files:**
- Modify: `fusion-console/internal/server/tracecontext.go:19-46`
- Modify: `fusion-console/internal/server/dispatch.go:500-503` (set WorkerName on the traceContext)
- Test: `fusion-console/internal/server/tracecontext_rfc012_test.go`

**Interfaces:**
- Consumes: nothing new (gateway header parse is Task 4; PRs merge independently).
- Produces: `traceContext` gains `WorkerName string`. `headers()` appends `{"X-Fusion-Agent", WorkerName}` when `Role == "worker"` and `WorkerName != ""`. Brain turns and empty names emit no header.

- [ ] **Step 1: Write the failing test**

```go
func TestWorkerHeadersIncludeAgentName(t *testing.T) {
    tc := traceContext{WorkItem: "WI-1", Attempt: 2, Role: "worker", WorkerName: "fusion-web-shell"}
    hs := tc.headers()
    found := false
    for _, h := range hs {
        if h[0] == "X-Fusion-Agent" && h[1] == "fusion-web-shell" {
            found = true
        }
    }
    if !found {
        t.Fatalf("X-Fusion-Agent missing from worker headers: %v", hs)
    }
}

func TestBrainHeadersOmitAgentName(t *testing.T) {
    tc := traceContext{WorkItem: "WI-1", Role: "brain"}
    for _, h := range tc.headers() {
        if h[0] == "X-Fusion-Agent" {
            t.Fatalf("brain turn must not emit X-Fusion-Agent: %v", h)
        }
    }
}

func TestWorkerWithEmptyNameOmitsAgentHeader(t *testing.T) {
    tc := traceContext{WorkItem: "WI-1", Attempt: 1, Role: "worker", WorkerName: ""}
    for _, h := range tc.headers() {
        if h[0] == "X-Fusion-Agent" {
            t.Fatalf("empty worker name must not emit X-Fusion-Agent: %v", h)
        }
    }
}

func TestAttributionEnvCarriesAgentHeader(t *testing.T) {
    tc := &traceContext{WorkItem: "WI-1", Attempt: 1, Role: "worker", WorkerName: "wk-x"}
    env := attributionEnv("claude", tc)
    got := env["ANTHROPIC_CUSTOM_HEADERS"]
    if !strings.Contains(got, "X-Fusion-Agent: wk-x") {
        t.Fatalf("attributionEnv missing agent header: %q", got)
    }
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd /Users/dahai/fusion/fusion-console && go test ./internal/server -run "TestWorkerHeaders|TestBrainHeaders|TestWorkerWithEmptyName|TestAttributionEnvCarriesAgentHeader" -v`
Expected: compile FAIL — `traceContext` has no field `WorkerName`.

- [ ] **Step 3: Add WorkerName field and emit header**

In `tracecontext.go`:
- Add `WorkerName string` to the `traceContext` struct (after `Role`).
- In `headers()`, after the Work-Item entry and the optional Attempt entry, append:
```go
if tc.Role == "worker" && tc.WorkerName != "" {
    h = append(h, [2]string{"X-Fusion-Agent", tc.WorkerName})
}
```

- [ ] **Step 4: Set WorkerName at the dispatch site**

In `dispatch.go` around line 502:
```go
tc = &traceContext{WorkItem: run.WorkItemID, Attempt: run.Attempt, Role: "worker", WorkerName: run.Worker}
```

- [ ] **Step 5: Run tests to verify all pass**

Run: `cd /Users/dahai/fusion/fusion-console && go test ./internal/server -run "TestWorkerHeaders|TestBrainHeaders|TestWorkerWithEmptyName|TestAttributionEnv" -v`
Expected: all PASS.

- [ ] **Step 6: Run full console suite**

Run: `cd /Users/dahai/fusion/fusion-console && make test 2>&1 | tail -10`
Expected: all pass.

- [ ] **Step 7: Commit**

```bash
cd /Users/dahai/fusion/fusion-console
git add internal/server/tracecontext.go internal/server/dispatch.go internal/server/tracecontext_rfc012_test.go
git commit -m "feat(dispatch): emit X-Fusion-Agent header carrying worker name (#201)"
```

---

### Task 8: End-to-end integration test — worker failed attempt + retry keeps attribution

**Files:**
- Create: `fusion-harness/tests/test_rfc012_integration.py`

**Interfaces:**
- Consumes: Tasks 1-3, 6 (harness). The gateway and console PRs are validated by their own unit tests; this task proves the harness side honors the full contract the way the gateway emits it and the console queries it.
- Produces: a real UDS integration test — start HarnessService on a temp socket, send two `post_llm` events for the same work item (one with `abort:true` for the failed attempt, one for the retry), then query through `usage.query` and assert both rows share the same `source = "agent:<name>"` and the same work_item_id with different attempt ids.

- [ ] **Step 1: Write the failing test**

```python
def test_worker_failed_attempt_and_retry_keep_attribution(tmp_path):
    import socket as _socket
    sock = str(tmp_path / "harness.sock")
    svc = HarnessService(socket_path=sock)
    svc.start()
    try:
        def rpc(method, params, msg_id):
            c = _socket.socket(_socket.AF_UNIX, _socket.SOCK_STREAM)
            c.connect(sock)
            c.sendall((json.dumps({"jsonrpc":"2.0","id":msg_id,"method":method,"params":params})+"\n").encode())
            data = b""
            while b"\n" not in data:
                chunk = c.recv(65536)
                if not chunk:
                    break
                data += chunk
            c.close()
            return json.loads(data.split(b"\n")[0].decode())

        common = {
            "provider": "fusion-mlx", "model": "glm-5",
            "metered_tokens": 11, "completion_tokens": 3,
            "cached_tokens": 0, "raw_tokens": 11,
            "tenant_id": "team-t",
        }
        rpc("post_llm", {**common, "request_id": "r-fail",
            "abort": True,
            "trace_context": {"work_item_id": "WI-X", "dispatch_id": "a1", "agent_name": "worker-p"}}, 1)
        rpc("post_llm", {**common, "request_id": "r-retry",
            "trace_context": {"work_item_id": "WI-X", "dispatch_id": "a2", "agent_name": "worker-p"}}, 2)
        resp = rpc("usage.query", {"session_id": "WI-X", "tenant_id": "team-t"}, 3)
        rows = resp["result"]["rows"]
        assert len(rows) == 2
        sources = {r["source"] for r in rows}
        assert sources == {"agent:worker-p"}
        attempts = {r["trace_id"] for r in rows}
        assert attempts == {"a1", "a2"}
        # Replay must not change totals
        rpc("post_llm", {**common, "request_id": "r-retry",
            "trace_context": {"work_item_id": "WI-X", "dispatch_id": "a2", "agent_name": "worker-p"}}, 4)
        resp2 = rpc("usage.query", {"session_id": "WI-X", "tenant_id": "team-t"}, 5)
        assert len(resp2["result"]["rows"]) == 2
    finally:
        svc.stop()
```

- [ ] **Step 2: Run test to verify it fails (or passes if Tasks 1-3 already cover it)**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/test_rfc012_integration.py -x -q`
Expected: PASS if Tasks 1-3 are complete (this is a verification test, not a new feature). If FAIL, the earlier tasks missed a contract piece — fix it there.

- [ ] **Step 3: Run the full harness suite**

Run: `cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/ -q -k "usage or ingest or service or rfc012"`
Expected: all pass.

- [ ] **Step 4: Commit**

```bash
cd /Users/dahai/fusion/fusion-harness
git add tests/test_rfc012_integration.py
git commit -m "test(rfc012): worker failed attempt + retry keeps attribution over UDS (#416)"
```

---

### Task 9: Documentation and cross-repo merge coordination

**Files:**
- Modify: `fusion-harness/README.md` (socket ownership section)
- Modify: `fusion-console/CLAUDE.md` (Harness section — note the new header)
- Modify: `fusion-console/docs/superpowers/plans/2026-12-21-rfc012-worker-attribution.md` (mark tasks done)

**Interfaces:**
- Consumes: all prior tasks.

- [ ] **Step 1: Document socket ownership in harness README**

Add a "Shared UDS daemon" section: launch command (`python -m fusion_harness.service`), default socket path `$FUSION_HOME/run/harness.sock`, supported methods (`hello`, `post_llm`, `pre_llm`, `usage.query`, `gates.query`, `tool_admit`, `approval.resolve`), single-owner rule (second start on a live socket refuses), and backward-compat note (older gateways without `agent_name` keep working — `source` falls back to provider).

- [ ] **Step 2: Update console CLAUDE.md Harness section**

One line: worker dispatches now emit `X-Fusion-Agent: <worker-name>` through `FUSION_CUSTOM_HEADERS` / `ANTHROPIC_CUSTOM_HEADERS`; the gateway honors it from trusted callers only; harness records `source = "agent:<name>"` so the dashboard separates brain from worker spend.

- [ ] **Step 3: Verify all three repos' suites pass**

Run each repo's full test command:
```bash
cd /Users/dahai/fusion/fusion-harness && /Users/dahai/fusion/.venv/bin/python -m pytest tests/ -q 2>&1 | tail -5
cd /Users/dahai/fusion/fusion-gateway && go test ./... -count=1 2>&1 | tail -5
cd /Users/dahai/fusion/fusion-console && make test 2>&1 | tail -5
```
Expected: all pass.

- [ ] **Step 4: Commit docs**

```bash
cd /Users/dahai/fusion/fusion-harness && git add README.md && git commit -m "docs: shared UDS daemon ownership and RFC-012 attribution (#416)"
cd /Users/dahai/fusion/fusion-console && git add CLAUDE.md docs/superpowers/plans/2026-12-21-rfc012-worker-attribution.md && git commit -m "docs: RFC-012 worker attribution plan and harness contract (#201)"
```

- [ ] **Step 5: Present PR plan to user for approval**

List the three PRs (harness first, gateway second, console third), their branches, and the merge order. Do not push or open PRs without explicit approval.
