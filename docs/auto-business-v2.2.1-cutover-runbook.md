# Auto Business V2.2.1 — Per-Resource Cutover Runbook (Sanitized)

Scope: one resource (account/mailbox/schedule/script/data set) at a time.
Shared resources (shared IMAP owners, global budgets) are never cut over
or rolled back as a group. No Upwork or other-platform expansion; the
existing Freelancer valid-lease auto-Builder stays on the old authorized
path until its individual cutover is proven.

## Authority model

`scripts/business_cutover.py`:

- `CutoverManifest` — resource identity, epoch, gate states, declaration
  and database hashes (sha256 hex; anything else is corrupt and denied).
- `CutoverController.issue()` — refuses to issue unless **all** gates pass
  and the declaration/database hashes are present and well-formed.
- `AuthorityRegister` — the issued owner at its recorded epoch is the only
  legitimate claimant. A delayed old publisher presenting a larger epoch
  number is denied as stale authority, not accepted.
- `rollback()` — scoped to one (account, resource); restores only the
  intended old owner, keeps unknown state read-only, records reconciled
  increments. Shared resources are always denied.

## Sequence (per resource)

1. **Inventory** the account, mailboxes, resources, schedules, scripts and
   data; produce a backup and a reconciliation baseline.
2. **Shadow** — run the new publisher read-only and compare stable ids,
   classifications, dedupe keys, evidence and decisions
   (`shadow_compare`); zero effects may be duplicated.
3. **Pre-issue gates** (all must be true before `issue()`):
   acquisitions stopped · runs drained · schedules disabled · manual
   entries disabled · old epoch revoked · credentials/environment isolated
   · old paths proven fail-closed · declaration and database hashes match.
4. **Issue** the new owner with the matching declaration/database.
5. **Journal migration** only after exact count/minutes/currency
   reconciliation; the legacy journal is marked read-only
   (`migrate_journal` refuses any mismatch).

## Rollback (one account/resource)

Stop the new endpoint, reconcile increments, keep unknown state read-only,
restore only the intended old owner (`rollback()`). Rollback voids the
authority register for the resource (owner becomes `rolled_back`), so a late
run arriving after rollback is denied at `claim()` — no later epoch, old or
new, can regain authority. Shared resource classes (`shared_imap`,
`shared_mailbox`, `global_budget`) are refused at both `issue()` and
`rollback()`, independent of the caller flag.

## Fault matrix (all deny or stay manual_verify)

| Fault | Outcome |
|---|---|
| Missing/corrupt declaration | issue denied |
| Expired lease | claim denied |
| Old binary without epoch guard | path marked unsafe |
| Delayed old-script publish after cutover | denied (stale authority) |
| Interrupted journal migration | manual_verify |
| Duplicate scheduler | manual_verify |
| Partial new state | manual_verify |
| Post-rollback late run | denied |

## Tests

`scripts/test_business_cutover.py` (20 cases) covers every gate, epoch
authority, shadow comparison, rollback scoping, the full fault matrix and
exact-reconciliation journal migration. Real protected business mutations
are never invoked to prove denial — the controller is a pure state
machine exercised by tests.
