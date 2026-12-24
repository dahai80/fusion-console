# Freelancer Scout Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a tested, usable, read-only Freelancer lead collector with raw evidence and deduplicated normalized leads.

**Architecture:** One standard-library Python CLI owns fixed-origin HTTPS GET collection, normalization, and atomic private persistence. Unit tests use an in-memory transport; the final check runs a real GET into temporary storage.

**Tech Stack:** Python 3.11+, unittest, urllib.request, JSON/JSONL.

**Spec:** `docs/superpowers/specs/2026-12-22-freelancer-scout-design.md`

## Global Constraints

- Read-only official API only: no bidding, messaging, employer contact, payments, or account mutation.
- Token only from `FREELANCER_OAUTH_TOKEN` or macOS keychain; never CLI arguments, repository files, logs, or output.
- Fixed origin `https://www.freelancer.com`; successful raw API envelopes are retained unchanged.
- Four-space indentation, no docstrings, operational logging, English source/comments/logs.
- No commit, push, PR, merge, or release without explicit approval.
- Default data root `${FUSION_CONSOLE_DIR:-~/.fusion/fusion-console}/business-team/scout`.

## Review Focus

- An API envelope containing an error or malformed result must fail visibly without replacing good saved leads.
- A project missing a valid numeric ID must be rejected rather than assigned a synthetic identity.
- Interrupted collection must not leave truncated JSON or JSONL at final paths.
- Empty pages and a short final page must terminate pagination without duplicate requests.
- Optional credentials must never appear in request URLs, exceptions, raw metadata, or logs.

---

### Task 1: Read-only collector and private persistence

**Files:**
- Create: `scripts/freelancer_scout.py`
- Test: `scripts/test_freelancer_scout.py`

**Interfaces:**
- Consumes: official `GET /api/projects/0.1/projects/active/`; optional environment/keychain token.
- Produces: `FreelancerClient.fetch_page(query, limit, offset, min_budget, max_budget) -> tuple[bytes, dict]`; `ScoutStore.collect(client, query, limit, pages, min_budget, max_budget) -> dict`; CLI `python3 scripts/freelancer_scout.py`.

- [ ] **Step 1: Write failing unit tests**

Test request behavior through a fake transport: exact HTTPS path, `full_description=true`, `job_details=true`, bounded limit, offset, filters, `Freelancer-OAuth-V1` header only when configured, GET method, timeout, and HTTP/API errors. Test normalization retains raw full description and canonical `https://www.freelancer.com/projects/{seo_url}` URL. Test two collections containing the same project ID produce one JSONL record, while the latest description is retained. Test short/empty page termination, invalid IDs, malformed JSON, and no partial output after errors. Test files are mode `0600` where supported.

- [ ] **Step 2: Run focused tests and verify failure**

Run: `python3 -m unittest scripts/test_freelancer_scout.py -v`
Expected: import failure because `scripts/freelancer_scout.py` does not exist.

- [ ] **Step 3: Implement collector**

Implement the interfaces above with a fixed-origin URL builder, injected transport for tests, JSON schema validation, stable-ID merge, UTC collection metadata, raw response retention, and atomic replacement of `leads.jsonl`, `latest.json`, and `state.json`. No scoring or generated summary is added.

- [ ] **Step 4: Run focused tests and verify pass**

Run: `python3 -m unittest scripts/test_freelancer_scout.py -v`
Expected: all Scout tests pass with no warnings.

### Task 2: CLI polling, operational documentation, and live acceptance

**Files:**
- Modify: `scripts/freelancer_scout.py`
- Modify: `scripts/test_freelancer_scout.py`
- Modify: `README.md`
- Modify: `README_CN.md`

**Interfaces:**
- Consumes: Task 1 client and store interfaces.
- Produces: CLI flags `--query`, `--limit`, `--pages`, `--interval`, `--iterations`, `--data-dir`, `--min-budget`, `--max-budget`; token environment `FREELANCER_OAUTH_TOKEN`; optional keychain item `fusion-console/freelancer-oauth-token`.

- [ ] **Step 1: Write failing CLI/polling tests**

Test defaults, bounds, one-shot behavior, bounded iterations, zero-iteration interruption, explicit keychain lookup failure, and absence of token in captured logs. Use temporary directories and injected sleep/client behavior; no real network in unit tests.

- [ ] **Step 2: Run tests and verify failure**

Run: `python3 -m unittest scripts/test_freelancer_scout.py -v`
Expected: failures for missing polling/CLI behavior.

- [ ] **Step 3: Implement polling and document usage**

Add bounded polling with a default interval of 1800 seconds (30 minutes), fail-visible errors, SIGINT-safe exit, and no retry storm. Add matching English/Chinese README sections with keychain setup, one-shot and scheduled commands, output layout, and explicit read-only boundary.

- [ ] **Step 4: Run full Python script suite**

Run: `python3 -m unittest discover -s scripts -p 'test_*.py' -v`
Expected: all script tests pass; any failing test is diagnosed and fixed.

- [ ] **Step 5: Verify real read-only collection and cleanup**

Run one real active-project GET using an isolated temporary `--data-dir`, one page and limit two, without a token if the endpoint permits public reads. Repeat collection and assert two or fewer distinct project IDs, unchanged raw envelopes, valid JSONL, no secrets in output/log text, and GET-only request behavior. Remove temporary smoke data and retain only final repository artifacts.
