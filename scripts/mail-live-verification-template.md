# Shared mailbox live verification log (template)

Read-only IMAP verification record for the header-first scout (V2.2.1
Task 18). Copy this file to
`<data-dir>/business-team/scout/live-verification-<date>.md` and fill it in
after each bounded live run. Never record credentials, authorization codes,
cookies, tokens, or employer message content here — counts and statuses only.

```markdown
# Live verification — <YYYY-MM-DD HH:MM TZ>

- Operator: <name>
- Host: <hostname>
- Console build / branch: <git describe or branch>
- Scope: bounded read-only IMAP scan (EXAMINE, BODY.PEEK only)
- Scan bounds: scan_limit=<n> fetch_limit=<n>
- Credential source: keychain|env (presence only — never the value)
- Credential valid: yes|no (if no: exact error text from the log, redacted)

## Gate results

- Ownership lease present: yes|no (resource_type=imap, resource_key=<mailbox address>)
- Unowned fail-closed observed: yes|no (skipped_by_policy=<n>, body fetches=0)
- UIDVALIDITY gate: first_scan|unchanged|changed_stopped
  - stored=<uidvalidity> current=<uidvalidity>
  - operator intervention message logged: yes|no

## Outcome

- selected_uids=<n> scanned_uids=<n> stored=<n> skipped_by_policy=<n>
- structural_failures=<n> quarantine_triggered=yes|no
- cursor=<n> (contiguous prefix over scanned order)
- store state after run: skipped_by_policy_count=<n> cursor=<n>
- mailbox mutations: none (no STORE, APPEND, EXPUNGE, reply, flag change)

## External blockers

- <exact blocker text, e.g. ownership lease issuance is a gated production
  activation step; body-path live coverage pending lease>

## Old-evidence honesty note

- Prior store records present before this run: <n> (not claimed as new success)
- New records created by this run: <n>
```
