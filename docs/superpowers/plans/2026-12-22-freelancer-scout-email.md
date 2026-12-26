# Freelancer Scout QQ Email Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add bounded, read-only QQ mailbox ingestion of genuine Freelancer project-notification emails to the existing local Scout.

**Architecture:** Keep API collection unchanged. Add a focused standard-library email module with injected IMAP transport, MIME parsing, strict sender/project URL filtering, and separate atomic raw/normalized/state files. Wire an opt-in email source into the existing 30-minute CLI loop.

**Tech Stack:** Python 3.11+, standard library (`imaplib`, `email`, `ssl`, `urllib.parse`), unittest.

**Spec:** `docs/superpowers/specs/2026-12-22-freelancer-scout-design.md`

## Global Constraints

- Local-only: no commits, pushes, pull requests, or external account/team mutations.
- QQ IMAP uses `imap.qq.com:993` and `EXAMINE`; `BODY.PEEK[]` only. Never issue `SELECT`, `STORE`, `COPY`, `MOVE`, `EXPUNGE`, `APPEND`, or SMTP operations.
- Authorization code comes from `QQ_EMAIL_AUTH_CODE`, then keychain `fusion-console/qq-email-auth-code`; never print or persist it.
- Accept only parsed sender domains `freelancer.com` / subdomains plus an explicit official HTTPS Freelancer project link.
- Default polling interval remains 1800 seconds; email remains opt-in to preserve API-only behavior.
- `unified_leads.jsonl` is the canonical cross-source view. Numeric Freelancer project ID is the only cross-source merge key; email-only records use provisional email identity. Preserve both raw evidence references and never fuzzy-merge.
- Four-space indentation, no docstrings, English source/log messages, operational logging, atomic `0600` outputs.
- Real smoke is bounded and read-only; remove temporary smoke outputs after recording evidence.

## Review Focus

- Forged display names or lookalike domains must not pass sender filtering; test `freelancer.com.evil.test` and unrelated senders with Freelancer text.
- UID validity changes must not attach old normalized data to new messages; test two mailboxes reusing UID 1.
- MIME multipart/HTML/malformed messages must not crash the entire scan or execute/open attachments; test encoded subjects, HTML links, and an invalid message.
- A mailbox with more messages than scan/fetch limits must terminate deterministically; test ordering and caps.
- Credential-bearing IMAP exceptions must not expose secrets; test sanitized error text and logs.

---

### Task 1: Email credential and message normalization

**Files:**
- Create: `scripts/freelancer_email.py`
- Create: `scripts/test_freelancer_email.py`

**Interfaces:**
- Produces: `EmailError(RuntimeError)`; `load_qq_authorization_code(environ=None, run=subprocess.run) -> str`; `normalize_message(raw: bytes, uid: int, uidvalidity: int, collected_at: str) -> dict`; `is_freelancer_sender(address: str) -> bool`; `extract_project_urls(text: str) -> list[str]`.
- `normalize_message` returns `None` for unrelated messages; accepted output includes `lead_id`, `message_id`, `uid`, `uidvalidity`, `from`, `subject`, `date`, `body`, `project_urls`, `project_ids`, `attachments`, and `collected_at`.

- [ ] **Step 1: Write failing credential/filter/MIME tests**

Cover environment precedence and trimmed values, keychain success/failure without revealing code, exact sender-domain matching, canonical project URL extraction and rejection of non-HTTPS/lookalike/non-project links, RFC `Message-ID` identity, missing-ID UIDVALIDITY identity, multipart text and HTML extraction, encoded headers, attachment filename-only retention, and unrelated mail returning `None`.

- [ ] **Step 2: Run focused tests and verify failure**

Run: `python3 -m unittest discover -s scripts -p 'test_freelancer_email.py' -v`
Expected: import failure because `freelancer_email.py` does not exist.

- [ ] **Step 3: Implement credential resolution and normalization**

Use `email.parser.BytesParser(policy=default)`, `email.utils.parseaddr`, `urllib.parse.urlsplit`, safe MIME decoding, bounded text extraction, SHA-256 stable IDs for raw file naming, and no credential-bearing exception text.

- [ ] **Step 4: Run focused tests and verify pass**

Run the Step 2 command. Expected: all focused tests pass.

### Task 2: Read-only IMAP collection and persistence

**Files:**
- Modify: `scripts/freelancer_email.py`
- Modify: `scripts/test_freelancer_email.py`

**Interfaces:**
- Consumes: Task 1 normalization functions.
- Produces: `QQMailClient(address, authorization_code, host='imap.qq.com', port=993, mailbox='INBOX', factory=imaplib.IMAP4_SSL)` with `collect(scan_limit=500, fetch_limit=50) -> list[dict]`; `EmailStore(root).save(messages) -> dict`.
- Fake IMAP tests expose issued commands to assert only `login`, `examine`, `uid search/fetch`, `logout` occur.

- [ ] **Step 1: Write failing transport/store tests**

Use fake IMAP responses to assert EXAMINE and PEEK, UIDVALIDITY handling, newest-first bounded scans, full fetches capped at `fetch_limit`, malformed-message visibility, and no mutation commands. Test raw EML bytes, normalized lead fields/raw locator, repeat dedupe, changed UID validity isolation, atomic `0600` files, and preservation of previous good outputs on failure.

- [ ] **Step 2: Run focused tests and verify failure**

Run the Task 1 focused command. Expected: missing client/store behavior.

- [ ] **Step 3: Implement client and store**

Scan only bounded headers, download full messages only after sender plus subject/link prefilter, normalize full bodies, then save separate `raw/email`, `email_leads.jsonl`, `email_latest.json`, and `email_state.json`. Reuse an atomic private-write helper local to this module or a small shared helper without changing API semantics.

- [ ] **Step 4: Run focused tests and verify pass**

Run the focused command. Expected: all email tests pass.

### Task 3: CLI integration, documentation, and live read-only smoke

**Files:**
- Modify: `scripts/freelancer_scout.py`
- Modify: `scripts/test_freelancer_scout.py`
- Modify: `README.md`
- Modify: `README_CN.md`
- Modify: `docs/Freelancer-Business-Team-方案.docx` through a temporary local generator

**Interfaces:**
- Consumes: `QQMailClient`, `EmailStore`, `load_qq_authorization_code`.
- Produces: `--email`, `--email-address` default `121743945@qq.com`, `--email-mailbox` default `INBOX`, `--email-scan-limit` default 500, `--email-fetch-limit` default 50; per-source summary keys `api` and `email` when enabled.

- [ ] **Step 1: Write failing CLI tests**

Test API-only default, opt-in email, explicit email bounds, independent source success/failure and nonzero exit, 30-minute sleep between combined iterations, no credential in logs/output, and SIGINT-safe cleanup.

- [ ] **Step 2: Run Scout/email suites and verify failure**

Run: `python3 -m unittest discover -s scripts -p 'test_freelancer*.py' -v`
Expected: failures for missing email CLI options/wiring.

- [ ] **Step 3: Implement CLI and update bilingual docs/plan**

Collect enabled sources independently without deleting other-source state. Document local-only operation, keychain setup using interactive `security ... -w` prompt, read-only filtering, outputs, limits, and 30-minute polling. Update the Word plan to mark QQ Freelancer-only email intake implemented only after smoke passes.

- [ ] **Step 4: Run full Python script suite**

Run: `python3 -m unittest discover -s scripts -p 'test_*.py' -v`
Expected: all tests pass with pristine output apart from existing intentional CLI summaries.

- [ ] **Step 5: Real bounded QQ read-only smoke and cleanup**

Run one explicit email-only collection into a temporary data directory with scan limit 100 and fetch limit 2. Verify successful login/EXAMINE, only accepted Freelancer messages saved, canonical project URLs, raw/normalized consistency, repeat dedupe, file modes `0600`, and no credential in any output. Repeat once. Remove temporary smoke data; retain only sanitized counts/evidence in the local ledger.

- [ ] **Step 6: Independent whole-change review and TDD fixes**

Review API and email changes against both specs/plans, then fix Critical/Important findings with failing tests first. Keep all artifacts local and uncommitted.
