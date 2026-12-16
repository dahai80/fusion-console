# v1.6 Console Refactor Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Finish every console-local v1.6 phase so only live five-core integration testing remains.

**Architecture:** Console becomes authenticated thin UI/proxy: cowork owns runs and HITL, harness owns admission/usage, agent-studio owns static agent/team/task/skill state, Core Artifact Store owns bytes, gateway owns inference. Existing managed CLI helpers remain; the private planner and sidecar are removed.

**Tech Stack:** Go, SQLite, UDS JSON-RPC 2.0, SSE, React, TypeScript, Tailwind v4, Bun.

**Spec:** `docs/fusion-console-架构改造优化说明书-v1.6.docx`; extracted reference `/tmp/fusion-console-v16-spec.txt`.

## Global Constraints

- Modify fusion-console only; upstream gaps become GitHub issues.
- Feature flags `features.cowork_dispatch` and `features.managed_agent` default false, but every enabled path is fully wired.
- Cowork chat requires explicit `cowork.chat_workflow_id`; no guessed ID or planner fallback.
- All production inference traverses fusion-gateway; no direct `:11434` path.
- Fresh databases create no cost ledger tables and contain no cost writer.
- Go uses gofmt tabs; comments, logs, tests, commits, and GitHub text are English.
- React uses Tailwind v4, zinc neutrals, indigo accent, lucide-react, dark mode, and bilingual dictionaries.
- Fail visibly on transport/protocol errors; never silently degrade mutations or fabricate upstream data.
- Do not commit `.DS_Store` or the unrelated evolution-team design document.
- No push, PR, merge, or deployment without explicit approval.

## Review Focus

- Replay-window loss must recover from a status snapshot without duplicating events.
- Cancellation and process-group cleanup must terminate managed CLI children.
- Approval CAS conflicts must return 409 and never overwrite another decision.
- Artifact download failures and offline usage reads must remain visible, never empty-success.
- Managed hooks must deny on timeout and reject unsafe bypass arguments.

---

### Task 1: Cowork Run Contract and SSE Client

**Files:**
- Modify: `internal/server/coworkclient.go`
- Test: `internal/server/coworkclient_test.go`

**Interfaces:**
- Produces: run status, cancel, approval list/decision, SSE stream with `Last-Event-ID`, event sequence, snapshot recovery.

- [ ] Write failing UDS fixture tests for run status, cancel, pending approvals, CAS decision, numeric errors, SSE IDs, heartbeats, replay loss, and multiplexed agent/subagent events.
- [ ] Run `go test ./internal/server -run 'TestCowork(Run|Approval|Events)' -count=1`; expect missing-method failures.
- [ ] Implement the minimal client methods and strict wire decoding against the sealed URLs and bodies.
- [ ] Run the focused tests, then `go test ./internal/server -count=1`; expect PASS.
- [ ] Commit the cowork run client and tests.

### Task 2: Run Routes, Message Hydration, and Chat Streaming

**Files:**
- Modify: `internal/server/handlers.go`, `internal/server/server.go`, `internal/store/*.go`, `web/src/api.ts`
- Test: `internal/server/*run*test.go`, `internal/store/*test.go`

**Interfaces:**
- Consumes: Task 1 cowork client.
- Produces: authenticated run/SSE/cancel/approval routes and messages carrying `job_id` plus `artifact_ids[]`.

- [ ] Write failing tests for dispatch-to-terminal streaming, reconnect, cancellation, approval 409, and reload hydration.
- [ ] Run focused server/store tests; expect missing-route/schema failures.
- [ ] Add persistence and handlers, replacing submit-and-done behavior with cowork event forwarding.
- [ ] Extend frontend SSE parsing for `event`, `id`, comments, reconnect, and visible connection state.
- [ ] Run focused tests and full `go test ./... -count=1`; expect PASS.
- [ ] Commit run lifecycle and hydration.

### Task 3: Remove Private Planner, RAG Brain, and Direct MLX

**Files:**
- Modify: `internal/server/orchestrator.go`, `internal/server/handlers.go`, `internal/server/server.go`
- Test: `internal/server/orchestrator_test.go`, structural regression tests

**Interfaces:**
- Consumes: Task 2 cowork chat path.
- Produces: retained managed-worker helpers with no private planner loop or deleted tool registration.

- [ ] Add failing structural tests rejecting `maxOrchestratorTurns`, `runPlannerLoop`, `runAgentBrainTurn`, deleted tools, and direct `:11434` chat fallback.
- [ ] Run focused tests; expect prohibited symbols to be found.
- [ ] Delete planner/RAG-brain execution while preserving managed CLI helpers and retained UI-only routes.
- [ ] Run full Go tests and static searches; expect PASS and no prohibited production symbols.
- [ ] Commit private-brain removal.

### Task 4: Shared Harness UDS and Usage Dashboard

**Files:**
- Modify: `internal/harness/client.go`, `internal/config/config.go`, dashboard handlers/frontend
- Delete: `sidecar/harnessd.py`
- Test: `internal/harness/*test.go`, `internal/server/*dashboard*test.go`

**Interfaces:**
- Produces: shared harness UDS `usage.query`, `gates.query`, and managed `tool_admit`; no private pre/post-LLM sidecar.

- [ ] Write failing UDS tests for usage, gates, admission timeout/deny, and offline envelopes.
- [ ] Run focused harness/server tests; expect sidecar-only implementation failures.
- [ ] Replace sidecar transport, migrate reads, remove report/pre/post routes and references.
- [ ] Run full Go tests and sidecar reference searches; expect PASS and no references.
- [ ] Commit shared harness integration.

### Task 5: Managed CLI Hook and Cancellation

**Files:**
- Modify: `internal/agent/*.go`, `internal/server/orchestrator.go`, `internal/config/config.go`
- Test: `internal/agent/*test.go`, managed integration tests

**Interfaces:**
- Consumes: Task 4 `tool_admit`.
- Produces: dynamic PreToolUse settings, blocking HITL, timeout deny, safe argument validation.

- [ ] Write failing tests for generated hook settings, deny/approve/timeout, bypass rejection, and process-group cleanup.
- [ ] Run focused agent tests; expect managed-hook behavior missing.
- [ ] Implement managed runner wiring behind `features.managed_agent` without disabling the completed path.
- [ ] Run full Go tests and managed CLI fixture integration; expect PASS.
- [ ] Commit managed CLI controls.

### Task 6: Core Artifact Store Migration

**Files:**
- Modify: `internal/server/attachments.go`, run/message handlers, `web/src/api.ts`
- Test: `internal/server/attachments_test.go`

**Interfaces:**
- Produces: streaming upload/download by `artifact_id`, references only in console persistence.

- [ ] Write failing tests for streamed upload/download, size limits, invalid IDs, transport errors, and no local attachment bytes.
- [ ] Run focused tests; expect local-path behavior failures.
- [ ] Implement Core Artifact Store client/routes and artifact reference hydration.
- [ ] Run full Go tests and local artifact-store fixture integration; expect PASS.
- [ ] Commit artifact migration.

### Task 7: Cowork Teams and Generic Workflow/Run UI

**Files:**
- Modify: `internal/server/teamclient.go`, team handlers, `web/src/` team/workflow/run views, locales
- Test: server team tests and `web/test/*.test.mjs`

**Interfaces:**
- Consumes: Tasks 1–6 run, approval, artifact contracts.
- Produces: `workflow_id=team_session` execution, static agent-studio CRUD/read, generic RunState UI.

- [ ] Write failing tests proving execution dispatches to cowork while CRUD remains on agent-studio.
- [ ] Add frontend tests for all RunState values, approvals, multiplexed streams, artifacts, and offline state.
- [ ] Implement backend routing and generic views with English dictionaries.
- [ ] Run Go tests, `node --test web/test/*.test.mjs`, and `cd web && bun run build`; expect PASS.
- [ ] Commit team boundary and run UI.

### Task 8: Documentation, Full Verification, and Whole-Branch Review

**Files:**
- Modify: `CLAUDE.md`, `README.md`, `README_CN.md`, relevant docs
- Test: all repository verification commands

- [ ] Update architecture, configuration, migration, and operator documentation to match actual code.
- [ ] Run gofmt, `go vet ./...`, `go test ./... -count=1`, `go build ./...`, frontend typecheck/build, Node tests, and updater Python tests.
- [ ] Run isolated HTTP/UDS fixture smoke covering dispatch, SSE reconnect, cancel, HITL, artifacts, managed admission, and usage reads.
- [ ] Clean temporary test data, retaining only final outputs and logs.
- [ ] Run one fresh whole-branch review; fix every Critical/Important finding RED-to-GREEN and rerun all suites.
- [ ] Commit final documentation and verified fixes; leave only live five-core integration pending.
