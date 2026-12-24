# Freelancer Scout design — local only

## Intent

Collect Freelancer project leads from the official API and Freelancer email notifications in a local QQ mailbox. Produce deterministic, auditable inputs for later human analysis. Never bid, message, pay, mutate Freelancer data, or mutate mailbox state.

## Local-only and credential boundaries

- All dedicated plans, code, tests, configuration, generated documentation, and outputs stay local: no commits, pushes, or pull requests.
- Freelancer API: optional `FREELANCER_OAUTH_TOKEN`, then the existing Freelancer keychain entry.
- QQ authorization code: `QQ_EMAIL_AUTH_CODE`, then macOS keychain service `fusion-console`, account `qq-email-auth-code`. Missing credentials fail visibly when email input is enabled.
- Never log or persist authorization codes, OAuth tokens, full IMAP commands, or connection exception strings that may contain them.
- The configured mailbox address is `121743945@qq.com`; it may be overridden by an explicit local CLI option, never by message content.

## Sources and read-only behavior

- Freelancer API remains HTTPS GET-only against `https://www.freelancer.com/api/projects/0.1/projects/active/`.
- QQ Mail uses `imap.qq.com:993` with SSL and the standard library `imaplib`.
- Open the mailbox read-only with `imaplib.select(..., readonly=True)`, which emits `EXAMINE` on the wire; `imaplib` has no separate `examine()` method. Fetch with `BODY.PEEK[]`. Never send, append, delete, expunge, move, copy, mark seen, or store flags.
- Process only messages whose parsed sender domain is `freelancer.com` or a subdomain, and whose subject/body contains an explicit `freelancer.com` project URL. Reject unrelated mail even if it mentions Freelancer incidentally.
- Sender authenticity is not assumed from the sender header. URLs are parsed structurally; only HTTPS `www.freelancer.com` / `freelancer.com` project links are retained. Email leads are untrusted intake, not verified projects or orders.
- A bounded scan covers the newest selected messages. The implemented QQ filter fetches each selected message once with `BODY.PEEK[]` and filters locally over decoded text/plain and text/html, because project links can exist only in HTML. Both scan and fetch limits bound this work; no full-message content is persisted for rejected mail. Header-first fetching is not implemented in this local iteration.

## Outputs

The existing API outputs remain unchanged: `raw/*.json`, `leads.jsonl`, `latest.json`, and `state.json`.

Email has separate evidence and state so API numeric IDs cannot collide with email identities:

- `raw/email/<safe-stable-id>.eml`: exact RFC 822 bytes of accepted Freelancer messages, mode `0600`, atomic replacement, never overwritten by a different message ID.
- `email_leads.jsonl`: one normalized lead per stable email identity.
- `email_latest.json`: latest accepted email leads and source metadata.
- `email_state.json`: last successful scan, scanned/rejected UIDs bounded to the selected mailbox UID validity, truncation metadata, and accepted identities. `last_scan` retains selected, scanned and rejected UIDs and whether the fetch limit truncated the selected set. Rejected messages contribute scan metadata only, never lead records or raw bodies.
- `scout.log`: operational counts and errors without credentials or message bodies.

Normalized email lead fields: schema version, `source="freelancer_email"`, stable `lead_id`, `message_id` when present, UID and UID validity for local resume, sender display/address, subject, date, plain-text body, extracted canonical project URLs, project IDs when unambiguous, attachment filenames only, raw locator, and collection time. HTML is converted to bounded text without executing anything; attachments are not opened or saved separately.

Stable identity is the normalized RFC `Message-ID`; if absent, use `(UIDVALIDITY, UID)` with a clear prefix. A changed UID validity starts a new safe scan rather than associating old UIDs with new messages. Re-running the same mailbox does not duplicate leads.

## Cross-source project deduplication

API and email observations of the same Freelancer project are one business lead, not two. An unambiguous numeric project ID extracted from an official `/projects/.../<id>` path is the shared canonical key `freelancer:<project_id>`. Email links that contain only an SEO slug and no numeric ID are not guessed into an ID; they retain their email identity until an official project API observation can be linked deterministically.

Add `unified_leads.jsonl` as the cross-source intake view. Each canonical project record retains normalized project fields when available plus `sources`: API observations and email observations with their independent raw locators, message IDs, collection times, and extracted URLs. Re-collection updates evidence in place without duplicate canonical keys. API-only and email-only raw/normalized files remain intact for audit and compatibility. Email messages without a project ID use `freelancer_email:<message-id-or-uid-key>` as provisional canonical keys; they never overwrite a real project record.

If one email contains multiple distinct project IDs, create one canonical association per project while retaining the same raw EML once. If conflicting data arrives, preserve both observations and prefer API project facts over email text; never merge merely by title, sender, budget, or fuzzy text similarity.

## CLI

- Existing one-shot and polling behavior remains. Default interval is 1800 seconds.
- API-only remains the default. Explicit `--email` adds QQ input alongside the API; there is no separate `--source` selector in the implemented CLI.
- Optional `--email-address`, `--email-mailbox`, `--email-scan-limit`, and `--email-fetch-limit` control bounded collection.
- A single iteration collects each enabled source independently. A failure in one source is visible in its source status and process exit; it does not erase prior good outputs from the other source.

## Implementation boundaries

- No email replies, bidding, employer contact, LLM scoring, project creation, or downstream Analyst/Bidder automation by the collector. A separate explicit local bootstrap may register the role/team configuration without executing it.
- No background daemon or OS scheduler is installed by this iteration. `--iterations 0` polls every 30 minutes while the local process runs.
- Unit tests use fake IMAP transports and local fixtures, never real credentials or network. Real smoke uses read-only mailbox opening, bounded full-message peek scans, and at most two fetched messages for the minimum bound; a separate explicitly bounded 100-message validation may verify real acceptance. Temporary outputs are removed after verification.

## Verification

- TDD for credential resolution, sender/project filtering, MIME decoding, HTML/attachment handling, stable dedupe, UID validity changes, bounded scans, malformed messages, read-only IMAP commands, and atomic private writes.
- Full Python script suite must pass.
- Real QQ smoke verifies authentication, read-only mailbox open, unrelated-message exclusion, accepted Freelancer URL extraction, raw/normalized integrity, repeat dedupe, `0600` permissions, and absence of credential leakage. No mailbox mutation.

## Verified implementation addendum — 2026-12-22

### Six roles, then team registration

`scripts/freelancer_business_team.py` is separate from collection. Its default dry run validates the six ordered role contracts. `--apply --roles-only` creates and reads back Lead, Scout, Analyst, Bidder, Builder and Acceptor before any team registration. `--apply` reuses exactly matching role agents, refuses conflicts, and only then registers `freelancer-business`.

Each role manifest includes purpose, inputs, deliverables, completion criteria, handoffs, rejection/rework, version linkage, tool allowlist and forbidden external actions. Team members mirror the same context and tool allowlist. Registration metadata records `role_agent_ids`, contract `0.1.0`, `local_only: true`, and `execution_enabled: false`.

Runtime binding is through the copied `TeamMember` contracts, not direct agent-definition IDs. Source inspection shows `team_runtime.run_member()` assembles the member prompt from team specification, member context and task objective, then constructs a generic `SubagentSpec` with the member tools, permission mode, budget and turn limits. `metadata.role_agent_ids` is informational only and has no consumer in `agent_runtime`. This was established by source inspection without executing any member.

Verified locally: six roles were created and read back before registration; a repeat bootstrap reused them without duplication. After recovery of the missing agent-studio UDS pathname, authenticated `teams.status` returned six members, lifecycle `ACTIVE`, and no tasks. An isolated temporary Console instance, using the same UDS and a random temporary password, then passed read-only Playwright verification: `/api/team/view` returned HTTP 200 with `connected=true`, the ordered six-member roster and `tasks=[]`; all six names were visible; `lead_status.running=false`; no page errors or mutation requests occurred. No execution control was clicked and the production Console account/configuration was not changed. Temporary Console data was removed. `ACTIVE` denotes available registered configuration, not running work.

The recovery restarted agent-studio after repeated zero active-execution/span gauges. Post-restart read-only SQLite inspection still showed the same aggregate historical rows: 18 running rows with empty owner, one API-owned pending row and one task-executor-owned pending row; no nonterminal Freelancer task exists. These rows were not mutated. Zero gauges and unchanged aggregate task state do not independently prove that every historical dependency path was ineligible before restart. Supervisor issue `dahai80/fusion-supervisor#232` tracks Core/T0 management and consumer-facing readiness; its implementation is owned outside this local Scout work.

### Review fixes and verification limits

The independent review identified one Critical and seven Important issues. Fixes cover cross-origin OAuth-header stripping, independent source failures, immutable evidence collision refusal, handled-exception output rollback, optional numeric-ID extraction, slug-only official project links, sanitized required-keychain errors, and rejected-message scan metadata. Minor fixes cover nested/attached MIME exclusion and email operational logging; documentation now matches the implemented `--email` CLI.

Final full Python suite: 82 tests passed. Focused suites: Scout 28, email 32, role/team bootstrap 7, plus the unrelated updater tests. Injected write-failure tests verify restoration and new-evidence cleanup after handled exceptions; this is not process-crash-atomic multi-file generation switching.

A post-change bounded real smoke collected 10 API projects and accepted 2 email messages from 10 fetched messages out of 30 selected candidates, with 8 rejected UIDs and `truncated: true`. It produced 13 canonical records. The explicit real-IMAP wrapper recorded only redacted login, `select(readonly=True)`/EXAMINE, UID search, ten UID `BODY.PEEK[]` fetches, and logout; no mutation commands occurred. The new scan envelope matched persisted `last_scan`, scanned UID state and private file modes. Temporary raw and normalized evidence was removed.

The real sample had `overlap: []`; real cross-source merging is therefore not proven by that run. Synthetic regressions cover canonical numeric project-ID merging and multi-project email association. Earlier broader real smoke accepted 5 email observations with API 10 projects and 18 canonical records, also without overlap; those counts describe different bounded samples and are not cumulative production totals.

All plans, implementation, generated documents and verification records remain local and uncommitted: no commit, push or pull request.
