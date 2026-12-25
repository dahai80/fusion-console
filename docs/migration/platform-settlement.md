# Platform settlement — console cleanup inventory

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
