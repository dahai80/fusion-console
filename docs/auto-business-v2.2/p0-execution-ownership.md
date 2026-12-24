# P0 Execution Ownership Operations

## Status

The shared ownership guard and management CLI are implemented. This document does not activate a lease, start a scheduler, submit a bid, mutate a Freelancer profile, send a delivery, or run a live business script.

## Lease records

The execution lease is stored at:

```text
<console-data-dir>/business-team/ownership/<resource-type>/<safe-resource-key>.json
```

The independent epoch-floor/tombstone record uses the same base name with `.state.json`. Both records are strict JSON, reject unknown fields, and use file mode `0600`; ownership directories use `0700`.

Lease fields:

- `resource_type`: currently `freelancer_account`.
- `resource_key`: canonical account key, normally `freelancer:authenticated-user`.
- `owner`: execution publisher, always `fusion-console`.
- `epoch`: positive monotonically increasing generation.
- `lease_until`: UTC Unix expiration second.
- `status`: `active` or `revoked`.

Floor fields are `resource_type`, `resource_key`, `epoch_floor`, `status`, and `manager`. The human/operator identity is stored only as `manager`; it is not the execution publisher.

The default TTL is seven days. A lease is active only when `lease_until > current UTC Unix seconds`; equality is expired. `status` returns warnings when the remaining lifetime is within 48 hours (`renew_within_48h`) or 24 hours (`renew_within_24h`). These are status metadata, not background notifications.

Mutation operations serialize through `<resource>.state.json.lock`. Protected account execution combines an in-process mutex with the same sidecar file lock across skill reads, authorized profile changes, verification, final project checks, and bid/notification effects. The in-process mutex is necessary because separate file descriptors in one process can deadlock on `flock`; the sidecar lock serializes cooperating processes. Snapshot rechecks run while the caller already holds the account lock, so they do not acquire the same file lock recursively. Per-project lead locks remain separate.

## Fail-closed validation

Protected execution validates at entry and again immediately before the effect using the entry snapshot. Missing, malformed, expired, rolled-back, mismatched, revoked, draining, non-active, wrong-publisher, and wrong-resource records deny execution. Denials use stable `ownership_*` codes without credential or record-content disclosure.

The floor is persisted before the lease. The pair is not transactionally atomic. If a process stops after the floor rename and before the lease rename:

- A torn revoke denies as `ownership_revoked` after restart.
- A fresh claim above the persisted floor repairs a torn floor/lease pair. A consistent active pair whose lease epoch matches the floor still blocks takeover until expiration. Same-epoch replay, stale-epoch renewal, and rollback remain denied.
- A torn renewal with the same epoch leaves the previous unexpired lease valid; no authorization is expanded.

Do not delete the floor or restore an old lease to recover. Inspect both records and issue an explicit fresh claim with an epoch greater than the persisted floor. Atomic file replacement includes file sync; directory-entry durability after rename is not separately synced.

## Protected versus local work

Protected effects include Builder subprocess execution, Freelancer profile mutation, bid submission, agent-studio team mutation, and outbound delivery notification. They require ownership.

Direct read-only Scout/API/email collection, local analysis, and local quote drafting do not mutate Freelancer profile/bid/delivery state and do not require an execution lease. Background Scout, analyst, and award-watcher execution, local Acceptor/delivery-build subprocesses, Builder/rework subprocesses, and all HTTP mutation routes use ownership-guarded entries and immediate pre-effect checks. A valid lease preserves automatic award-to-Builder behavior; execution is not manual-only.

`freelancer_business_team.py --apply` validates before constructing the daemon client and again immediately before each missing-role `agent.create` and missing-team `teams.register`. Its dry-run remains unguarded. `scripts/freelancer_execution_guard.py` is reusable for any future legacy executable entry: call `require_execution(...)` at entry, retain the returned snapshot, and call it again with `snapshot=snapshot` immediately before every protected effect.

## Management commands

Use a built console binary. Substitute the operator identity and data directory. These commands are examples only and were not executed against production.

```bash
./bin/fusion-console business-owner claim \
  --data-dir ~/.fusion/fusion-console \
  --resource-type freelancer_account \
  --resource-key freelancer:authenticated-user \
  --owner <operator-id> \
  --epoch 1 \
  --activate
```

```bash
./bin/fusion-console business-owner status \
  --data-dir ~/.fusion/fusion-console \
  --resource-type freelancer_account \
  --resource-key freelancer:authenticated-user
```

```bash
./bin/fusion-console business-owner renew \
  --data-dir ~/.fusion/fusion-console \
  --resource-type freelancer_account \
  --resource-key freelancer:authenticated-user \
  --owner <operator-id> \
  --epoch 1
```

```bash
./bin/fusion-console business-owner revoke \
  --data-dir ~/.fusion/fusion-console \
  --resource-type freelancer_account \
  --resource-key freelancer:authenticated-user \
  --owner <operator-id> \
  --epoch 1
```

After revocation, issue a new explicit claim with an epoch greater than the persisted floor. A torn higher-epoch claim/renewal may be repaired the same way while any still-valid lease epoch remains below the floor; a torn higher-epoch revoke denies until recovery is resolved. Do not renew a stale epoch. Executors never self-renew. No automatic production claim exists.

## Integration inventory

Controller integration covers the shared server guard, CLI, Python guard, and team-apply wrapper. Local fake tests verify:

- Bid routes recheck the entry snapshot immediately before `SwapBidSkills`, and `SubmitBid` has its own pre-effect check.
- Delivery confirmation checks ownership at entry and immediately before `SendMessage`.
- Builder delayed-worker ownership denial returns HTTP 409 without invoking an adapter; a valid lease preserves automatic execution.
- Acceptor/delivery fixtures install valid short-lived leases; if a pre-existing ownership record is present, fixture setup leaves it untouched and the test skips rather than treating an unusable record as valid.
- Future Python external-mutation entries must use the two-phase snapshot guard. Read-only collection and local drafting remain unguarded.

Entry-point inventory includes business list/read routes, local advance/reject/rework/history/retro/report routes, bid and award-check routes, Builder run/rework, Acceptor run, delivery build/confirm, close, the background Scout/analyst/award watcher, and automatic Builder. Only actual external/profile/subprocess/team effects require execution ownership. See `p0-acceptance.md` for the final local verification scope and unrun production checks.
