# Platform settlement — console cleanup inventory

Status 2026-12-25: P1 fusion-evidence#1 ACCEPTED (library+CLI, HTTP surface deferred);
P4 source ready fusion-commerce#19 ACCEPTED; P6 source ready fusion-channel#10 ACCEPTED;
flow nodes ready fusion-flow#8 ACCEPTED; P3 fusion-harness#474 ACCEPTED (13/13 CAS +
stop-evidence contract tests, suite 2039/2039, v0.74.0). P2 (fusion-guard#62) open.

P3 consumer cutovers blocked on fusion-harness#477: emit_stop_evidence requires
bool terminal but contract-03 ships a terminal-state string ("exited_error"/
"cancelled"); forcing bool loses evidence. Also needs daemon RPC methods
(gates.create/query/decide + stop-evidence) before the Go consumers (console,
factory-ai) can integrate.

## Completed upstream

| Phase | Issue | Status |
|---|---|---|
| P1 evidence | dahai80/fusion-evidence#1 | accepted (35/35, CLI tamper/resume proven) |
| P4 commerce | dahai80/fusion-commerce#19 | accepted (7 contract cases + idempotent bind) |
| P6 channel | dahai80/fusion-channel#10 | accepted (252 tests; scout source, email IMAP, ntfy sink, ingest) |
| P7 flow nodes | dahai80/fusion-flow#8 | accepted (127 tests, 90.5% cov; admit/gate/evidence/scout nodes) |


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
| `businessbids/delivery/watch` orchestration (~150K source) | P7: cowork DAG template |
| `businesscommercialclient.go` + `pipelineclient.go` direct proxies | P7: gateway-registered factory-ai surface |
| `businessownership.go` verification logic | P5: identity ownership API |

## Known defects fixed by the migration

- `ownership.get` 502 on missing resource (red-team audit 2026-12-25) -> structured
  `ownership_missing` via fusion-identity (P5, dahai80/fusion-identity#137).
