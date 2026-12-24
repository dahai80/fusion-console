# Auto Business V2.2.1 — P4 Own-Site End-to-End Acceptance (Local/Test Only)

Status: local/test deployment evidence. This document records the P4
acceptance harness and its results. It is **not** production-platform
activation: every receipt below is fixture data stamped `source=fixture`
and tenant-isolated under `p4-fixture`.

## Harness

- Fixture site: `fusion-osagent/tests/p4_fixture_site.py` — loopback-only
  HTTP server (binds `127.0.0.1` exclusively). Endpoints with independent
  receipts: `/select`, `/upload`, `/submit`, `/notify`, `/acceptance`,
  `/payment`. Every request must carry the per-run `X-Isolation-Marker`;
  missing marker → 403. Upload requires a valid selection receipt; submit
  requires an unrevoked upload receipt (revoked → 409).
- Acceptance runner: `fusion-osagent/os_agent/p4_acceptance.py`.
- Tests: `fusion-osagent/tests/test_p4_acceptance.py` (22 cases).
  Lease machinery: `os_agent/lease_worker.py` / `os_agent/lease_adapter.py`
  (Task 21).

## RED lines verified

1. Acceptance refuses a non-loopback target (`P4AcceptanceError`, host or
   non-loopback IP both rejected) and a missing isolation marker.
2. A bare CDP/DOM acknowledgement never verifies as an upload receipt —
   `verify_upload_receipt` demands an endpoint receipt id.
3. A lease revoked before the queued click yields zero site effects
   (`site.effects_count() == 0`, `no_post_revocation_effect`).

## GREEN path

Full own-site chain, each stage with its own receipt and evidence key:
policy/owner (allowlist WorkerPolicy, no ambient authority) →
operation/preflight (health gate, fail-visible) → worker (three lease
gates: enqueue / dequeue / pre-effect) → selection → upload → formal
submit → notification → acceptance → payment. Six distinct receipts;
`data_source=fixture`, `tenant_isolation=p4-fixture` — fixture facts
cannot feed a live commercial dashboard.

## Injections (expected outcomes)

| Injection | Expected | Result |
|---|---|---|
| revoke_before_click | zero post-revocation effects | no_post_revocation_effect |
| lease_expiry | fail-visible, no effect | manual_verify |
| worker_crash | quarantine + operator review (verified: fresh lease denied while quarantined) | quarantined / operator_review_required |
| duplicate_click | second gate pass of the same step denied by the supervisor replay guard; exactly one effect | executed_once |
| ownership_epoch_rollback | whole epoch banned, gate denied | denied |
| cancellation_timeout | queued step cancelled while queued, never executes | denied |
| blank_screenshot | sensitive action without screenshot evidence denied at policy layer | denied |
| forbidden_origin | denied before queueing | denied, zero effects |
| downstream_unavailable | fail-visible manual_verify | ok=false |

No blind retry anywhere: every denial surfaces as an explicit state.

Recovery semantics: `unquarantine` requires operator review AND a drain
verified from supervisor state — queued leases for the session are cancelled
at unquarantine and cancelled leases can never execute afterwards. The
supervisor records each step that passes pre-effect; re-gating the same step
id is a replay and is denied at every gate.

## Recovery

Unquarantine requires `operator_review=True` **and** `drained=True`;
refusals are logged. After recovery, old commands never resume: revoked
leases and banned epochs stay in force, and startup reconciliation kills
adopted stale process groups and quarantines their sessions. Only a fresh
epoch/lease passes the gates afterward.

## Cleanup

The fixture server is started per test and stopped in teardown
(`stop()` closes the listener); no temporary files or residual process
groups are left behind.
