# Platform settlement — console cleanup inventory

Status 2026-12-25: P1 fusion-evidence#1 ACCEPTED (library+CLI, HTTP surface deferred);
P4 source ready fusion-commerce#19 ACCEPTED; P6 source ready fusion-channel#10 ACCEPTED;
flow nodes ready fusion-flow#8 ACCEPTED; P3 fusion-harness#474 ACCEPTED (13/13 CAS +
stop-evidence contract tests, suite 2039/2039, v0.74.0) and #477 ACCEPTED (contract-03
terminal string + UDS RPC, 2046/2046, v0.75.0). P2 fusion-guard#62 ACCEPTED
(40/40 compliance crate incl. differential fuzz, fg-ipc/fg-store/pyo3, v0.2.0-rc.19).

## Landed consumer cutovers (this branch)

- P3 (Python, agent-studio 271a71c): StopEvidenceRecorder emits through the
  harness LifecycleBus (`<studio_home>/stop_evidence_runs/<run_id>.jsonl`,
  reason mapped agent_cancel_task/operator_cancel → cancel_or_timeout, unknown
  fails visible, None final_cost → 0.0); enriched stop_evidence.jsonl stays as
  the local projection (executor/run_id).
- P3 (Go, console 33b16ed): EventStopEvidence forwards through
  `stop_evidence.report` on the harness daemon UDS (internal/harness client,
  cancel/timeout → cancel_or_timeout); forwarding failure never fails the
  run — the log line keeps the local record. Verified end to end after
  fusion-harness#482 fixed the daemon journal sink (v0.75.1): a daemon
  started with `--jsonl-dir`/`FUSION_HARNESS_JSONL_DIR` returns
  `{ok, emitted: true}` and the contract-03 record lands in the LifecycleBus
  journal. Deploy harness with the jsonl sink wherever stop-evidence
  consumers run.
- P2 Python (console 3af995c): `filter_scope_blocked` consults the guard daemon
  (fg-pyo3 NativeGuardClient); guard unavailability fails closed via
  ImportPaused; deprecated local duplicate kept behind `--scope-admit legacy`.
- P2 Go (console 0ce5051): `PilotAdmitLead` consults the guard-backed
  ScopeGate (internal/guard UDS client, FUSION_GUARD_SHARED_SECRET); nil gate
  or gate error = blocked_scope fail closed. Requires a running guard daemon
  wherever pilot intake is used.
- P2 E2E fixes (console 470e227): the lead projection now forwards
  `model_scope` to the guard authority (it previously dropped the field, so
  every acquisition ruled unknown_scope), `build_guard_admit` defaults tenant
  to `default` (matches the Go client and the daemon bootstrap) and takes
  `socket_path` for parity with `GuardConfig.SocketPath`.
- P5 (console 7c075b2): commercial ownership routes (`GET
  /api/business/ownership`, `POST /api/business/ownership/issue`) cut over to
  the fusion-identity ownership plane (dahai80/fusion-identity#137) when
  `config.identity.base_url` is set — missing resource is a structured
  `ownership_missing` at HTTP 200 (red-team defect fixed), epoch regression
  relays 409 `epoch_below_floor`. Unconfigured consoles keep the legacy
  factory-ai proxy until the factory-ai side retires (factory-ai#21).

## Completed upstream

| Phase | Issue | Status |
|---|---|---|
| P1 evidence | dahai80/fusion-evidence#1 | accepted (35/35, CLI tamper/resume proven) |
| P4 commerce | dahai80/fusion-commerce#19 | accepted (7 contract cases + idempotent bind) |
| P6 channel | dahai80/fusion-channel#10 | accepted (252 tests; scout source, email IMAP, ntfy sink, ingest) |
| P7 flow nodes | dahai80/fusion-flow#8 | accepted (127 tests, 90.5% cov; admit/gate/evidence/scout nodes) |

## Open upstream blockers

| Gate | Blocker | Tracking |
|---|---|---|
| P1 leg A: evidence service surface | RESOLVED 2026-12-25 — UDS JSON-RPC shipped v0.1.1 (a7adac2), verified+accepted live (append/verify/status + -32001 auth probes) | dahai80/fusion-evidence#2 (closed) |
| P1 leg B: console pilot_import importer cutover | RESOLVED 2026-12-25 — evidence#3 shipped v0.1.2 (ImportResult + migrate_pilot_state); `migrate_pilot_state` defect found+fixed upstream (branch fix/pilot-state-migration f723b42); console cutover `--evidence-state` landed df3197f (35 pytest + 277 unittest green, parity checked) | dahai80/fusion-evidence#3 (closed) |
| P1 leg C: factory-ai blob-store cutover | RESOLVED 2026-12-26 — evidence#4 closed (v0.1.2 blob contract, live-verified); cutover landed UPSTREAM factory-ai 2dbab99 (PR #28, `FUSION_EVIDENCE_SOCK` switch) superseding the local branch `feat/p1-evidence-blob-cutover` 0f0aa51 (local branch retired) | dahai80/fusion-evidence#4 (closed) |
| P7 leg: gateway-registered factory-ai surface | HALF RESOLVED 2026-12-26 — factory-ai#27 closed: TCP HTTP control plane landed upstream (00c9e39, loopback 11519, JSON-RPC POST, numeric codes, loopback-bind enforcement) + stage REST (2a0f6d9); verified live (405/413/-32601 parity, non-loopback bind refuses, stages scout/watch/404), accepted comment 8088010568. Registration with fusion-gateway (request 2) NOT landed — consumer gap filed dahai80/fusion-gateway#949; console direct proxies stay until the route exists | dahai80/fusion-gateway#949 (open) |
| P7 leg: cowork factory-ring DAG template | RESOLVED 2026-12-26 — cowork#902 closed (v0.5.196 `factory_ring` built-in: 8 linear stages, G1 HITL before bid, guard delegate on admit, 45 factory tests green, accepted comment 8080721558) | dahai80/fusion-cowork#902 (closed) |

### P7 orchestration cutover (seam landed, deletion gated)

**Dispatch seam LANDED (291cf40)**: `features.business_cowork_dispatch` +
`cowork.business_workflow_id` (explicit-only). Flag on → `businessWatcherPass`
dispatches the upstream `factory_ring` template on the cowork web plane
(`project_ref` = configured tenant), records the run at
`<datadir>/business-team/cowork_runs/<run_id>.json`, and never runs the legacy
Go pass; flag on without a workflow id skips the pass fail-visible (config
error, no silent legacy fallback); flag off → legacy path byte-for-byte.
Tests: `businesscowork_test.go` (fake cowork web plane fixture, 3 cases),
full suite 864/864.

**Real-use validation (2026-12-26)**: `factory_ring` dispatched on the live
cowork web plane (0.5.197) in fixtures mode — 8/8 nodes success including both
HITL approvals (`gate_g1`, `stage_bid`) resolved via
`/api/permissions/pending/{id}/confirm {"once":true}` and the evidence chain
written; the console seam then dispatched the ring live at watcher startup
(`business ring dispatched to cowork workflow=factory_ring job=run_7cd2d49114f5`,
run record written, legacy pass never ran); missing-source fails visibly
(`factory stage 'scout' has no source`).

**Live stage source SHIPPED (factory-ai#30 option 1, PR #31 merged 2a0f6d9)**:
the daemon's loopback TCP plane serves `POST /v1/factory/stages/{stage}` — a
pure translation layer re-issuing each request as the mapped JSON-RPC method
(scout=`lead.list`, admit=guard `guard.admit.material` proxy,
bid/build/deliver/accept=`run.dispatch` S1..S4, watch=`project.get`/`list`),
live-verified against production. Ring wiring: `FUSION_FACTORY_API_URL=
http://127.0.0.1:11519` on the cowork daemon (loopback plane, no credential —
the cowork node sends none). Fixed en route: the compliance client never sent
the guard §12.1 shared secret — every compliance call was unauthorized against
a secret-bearing daemon (latent since the P2 cutover).

Skeleton deletion scope resolved (2026-12-26): `businessbids.go`/
`businessdelivery.go` are NOT dead skeleton — they are the live operator
workbench routes (bid submission, award check, delivery build, acceptor run)
wired in `server.go`, powering production flows the ring does not replicate.
Deleting them is an operator product call, not a settlement mechanical. The
deletable-on-cutover part is the legacy watcher scheduling loop
(`businessWatcherPass` internals: scout tick, award tick, auto-reject, daily
report) — it lands in the same commit as the production flag cutover. The
freelancer-scout source is the one real loss (factory-ai has no freelancer
connector; the M2 platform connector is dormant), so the cutover commit waits
on the operator accepting email-only intake or shipping the connector.

Watcher cutover SHIPPED (2026-12-26, fusion-console#208, squash-merged
4c919a6): the operator accepted email-only intake, and the legacy watcher
loop was deleted in the same change as the production flag cutover
(`features.business_cowork_dispatch: true` +
`cowork.business_workflow_id: "factory_ring"` in the live config). Deleted:
`businessscout.go`(+test), `scripts/freelancer_scout.py`(+test), the
`businessWatcherPass` legacy tail (scout tick, pilot journal acquisition
tick, auto-reject excluded-currency/low-fit, award tick, daily report
write), `writeDailyBusinessReportFor` (read route stays), the
`pilotJournalAcquisitionTick`/`businessLeadProjectionForPilot` pair, and
the `scoutScriptRunner` seam. Flag off now means no ring dispatch at all.
Live verification: console restart dispatches `factory_ring`
(`run_dc859fc3413a`...), scout reaches the factory-ai loopback plane and
then stops fail-visible at the evidence-sink requirement — the cowork
factory node expects an HTTP `POST /v1/evidence/append` surface that no
service serves (fusion-evidence is UDS-only); filed as
dahai80/fusion-cowork#916. Also fixed in the daemon env:
`NO_PROXY=127.0.0.1,localhost` — httpx honors the macOS system proxy for
loopback URLs and got 502 from the local proxy (:7897) for stage calls.
The remaining pending-deletions rows for the watcher internals are done;
`businessbids/delivery` workbench routes stay (operator product call).



Authoritative plan: monorepo `architecture/fusion-factory-platform-settlement-2026-12-25.md`.

Principle: nothing in use is deleted before its replacement service is live; each
deletion lands in the same commit as the new service call, with suites green.

## Deprecation markers added (this commit)

| Site | Target | Issue |
|---|---|---|
| `internal/server/businesspilot.go` `materialScopeBlocked` | fusion-guard material gate | dahai80/fusion-guard#62 |
| `internal/agent/stop.go` stop evidence | fusion-harness lifecycle hook | dahai80/fusion-harness#474 |
| `scripts/pilot_import.py` `filter_scope_blocked` / `_scope_block_reason` | fusion-guard + fusion-evidence | fusion-guard#62, fusion-evidence#1 |

## Pending deletions (gated)

| Item | Trigger |
|---|---|
| `pilotReviews` in-memory tracker | P3: harness gates + evidence persistence |
| EV client-side authority (`web/src/business/ev.ts` computes) | P4: commerce quote API (UI keeps rendering only) |
| `scripts/freelancer_scout.py` loop | P6: channel source + flow template |
| `internal/server/businessnotify.go` | P6: channel sink |
| `businesswatch.go` watcher internals + `businessscout.go` | DONE 2026-12-26 (#208) |
| `businesscommercialclient.go` + `pipelineclient.go` direct proxies | P7: gateway-registered factory-ai surface |
| `businessownership.go` verification logic | P5: identity ownership API |

## Known defects fixed by the migration

- `ownership.get` 502 on missing resource (red-team audit 2026-12-25) -> structured
  `ownership_missing` via fusion-identity (P5, dahai80/fusion-identity#137).
