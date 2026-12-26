# Auto Business V2.2.1 Console and Collection Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Execute Tasks 15–18 against factory-ai and execution APIs; review every task.

**Parent:** `2026-12-24-auto-business-v2.2.1-full-implementation.md`; its Global Constraints, Spec, and Review Focus apply verbatim.

**Repository:** `/Users/dahai/fusion/fusion-console`.

**Boundaries:** authenticated human workbench only. No autonomous bidding, employer negotiation, payments, production ownership activation, mailbox mutation, or platform expansion. Existing Freelancer valid-lease award-to-Builder behavior remains unchanged until per-resource cutover.

### Task 15: Commercial RPC client and authenticated workbench API

**Files:**
- Create: `internal/server/businesscommercialclient.go`, `businesscommercialclient_test.go`
- Modify: `internal/server/server.go`, `internal/server/static.go`, route tests, `web/src/api.ts`

**Interfaces:**
- Consumes: factory-ai numeric JSON-RPC errors and methods from factory-ai Task 10.
- Produces authenticated Console routes under `/api/business/` for policy view, intent create/transition, operation reserve/preflight/dispatch/manual/reconcile, compliance scan/approve/recheck, ownership, ledger/report, and reconciliation projections.
- Server-side client sends only documented fields and validates tenant/resource ownership before proxying.

- [ ] **RED:** unauthenticated requests reject; daemon unknown fields/transport errors fail visible; mutation routes never return offline/demo success; tenant mismatch and unsupported platform reject locally and upstream.
- [ ] **GREEN:** one thin client, no duplicate commercial state in Console SQLite. Responses retain typed conflict/manual_verify/review states and evidence references. Read projections may indicate offline but never invent business facts.
- [ ] Preserve legacy business routes through explicit compatibility adapters until cutover. They cannot bypass active factory-ai guard once the resource is cut over.
- [ ] `POST /api/team/op` lead-start/status/read semantics remain read or explicitly authorized operations; no page-load business mutation.
- [ ] Run Go focused/full tests and `scripts/smoke.sh` against a temporary Console data root and fake factory-ai UDS daemon.

### Task 16: Human gates, operation recovery UI, and honest dashboard

**Files:**
- Modify: `web/src/team/BusinessWorkbench.tsx`, `web/src/TeamPage.tsx`, `web/src/Dashboard.tsx`, `web/src/locales/{zh,en}.ts`
- Create: focused components under `web/src/business/`, tests under `web/test/`

**Interfaces:**
- Consumes: Task 15 routes. Every operation action supplies immutable channel, operation ID, expected version, and evidence hash; no generic retry button.
- Produces G1/G2/G3 forms, policy/lease display, deterministic findings, review acknowledgement, immutable handoff choices, manual verification/reconciliation, payment records, labor input, and honest report views.

- [ ] **RED:** double-click sends one reserve/begin request; channel cannot change after preflight; final payload mutation invalidates approval; `manual_verify` offers no resend/channel switch; accepted delivery cannot reopen.
- [ ] **GREEN:** UI shows actual final account/currency/deadline/payment slots, rule version/field paths/review IDs, approval validity, ownership/lease status, execution channel, and separate selection/upload/delivery/notification/acceptance/payment evidence.
- [ ] Manual handoff displays human-only instructions and explicit receipt entry. Timeout/unknown result stays pending verification; confirmed-not-sent requires evidence and new G2 for reattempt.
- [ ] P3 UI separates `client_accepted` and `payment_confirmed`, records post-paid reversals, and does not turn acceptance into income. Labor quality selector distinguishes exact/estimated/lower-bound with descriptions.
- [ ] Reports separate cash profit/economic contribution and show time completeness. Missing/lower-bound labor never produces exact hourly ranking.
- [ ] Use Tailwind v4/zinc/indigo/lucide, dark/light support, bilingual exact-match entries. Preserve lead selection/platform-label changes.
- [ ] Run node tests, `bunx tsc -b --force`, SPA build, Go full suite, then authenticated Chromium interaction against fake daemon fixtures. No real business mutation.

### Task 17: Pilot journal, P1A/P1B admission, and safe import

**Files:**
- Create: `internal/server/businesspilot.go`, `businesspilot_test.go`, `scripts/pilot_import.py`, pilot tests
- Modify: `internal/server/businesswatch.go`, business lead projection, README files

**Interfaces:**
- Produces journal at `<ConsoleDataDir>/business-team/pilot/<tenant_id>/events.jsonl`; event IDs stable per source/fact, Unicode-safe JSON, fsync/atomic append protocol, import checkpoint.
- Admission uses policy + structured fit/budget/quota; P1A/P1B only create review candidates and never call `run.dispatch`.

- [ ] **RED:** malformed/truncated journal quarantines without advancing cursor; same event ID/different content pauses import; P1A/P1B tests assert no run.dispatch even when dispatch feature is enabled.
- [ ] **GREEN:** record acquisition, filtering, G1/G2 decisions, operations, receipts, disputes, acceptance, payments, handling time with quality and source references. No credentials/full commercial payload in logs.
- [ ] G1 verifies account/platform policy, identity, budget, fit, skills, deadline and bid pool; creates bid intent only after explicit per-project human decision. Award alone never creates formal delivery.
- [ ] Award notification remains distinct from formal delivery. Existing authorized Freelancer award-to-Builder behavior is preserved through current owner until its resource cutover; no other platform gains it.
- [ ] P1B award evidence and read-only polling create delivery-intent candidates only after all outstanding review items resolve. G2 generates SOW, package fields, actual requirements, validation and acceptance; no formal submit from preview.
- [ ] Import to factory-ai reconciles counts/minutes/currency totals, dedupes across API/email, merges canonical opportunities, and makes legacy journal read-only only after exact totals match.
- [ ] Run Go/Python full suites, restart/interrupted-import tests, and real Console process verification with temporary roots.

### Task 18: Header-first shared IMAP and live failure closure

**Files:**
- Modify: `scripts/freelancer_email.py`, `scripts/freelancer_scout.py`, related tests
- Create: `scripts/business_mail_policy.py`, focused tests and live-verification log template

**Interfaces:**
- Consumes: ownership Resource IMAP policy; factory-ai evidence store for permitted messages.
- Produces header-only routing decision, authorized body fetch, quarantine records, contiguous cursor, and transactional `skipped_by_policy_count` without per-message sensitive logs.

- [ ] **RED:** prohibited/unowned messages persist no headers/body/summary/per-message log; UIDVALIDITY change stops automatic rescan; three consecutive same-parser structural failures quarantine; gaps prevent cursor advancement.
- [ ] **GREEN:** shared mailbox `EXAMINE`, bounded UID candidate scan, `BODY.PEEK[HEADER.FIELDS (FROM TO CC SUBJECT DATE MESSAGE-ID)]` only for routing. Persist policy-rejected count in one transaction and advance across stored/skipped/quarantined contiguous prefixes only.
- [ ] Fetch `BODY.PEEK[]` only after account/policy/header route authorizes body processing. Store raw evidence before facts/cursor; no flag change, append, expunge, or reply.
- [ ] Structural quarantine requires same parser version and three consecutive failures. Different identity/UIDVALIDITY can never merge evidence. Operator intervention required after UIDVALIDITY change.
- [ ] Keep shared `.evidence-store.lock`, network outside lock, fresh post-lock merge, stable canonical API/email keys, and `.split("\n")` readers.
- [ ] Reproduce existing live failures read-only with bounded candidates and sanitized logs: diagnose Freelancer HTTPS `URLError` at TLS/DNS/proxy/environment boundary; diagnose email cross-UIDVALIDITY identity reuse from persisted records. Fix root cause with regression tests, never auto-rescan changed UIDVALIDITY or print credentials.
- [ ] After fixes, run bounded live read-only Scout only if existing credential authorization remains valid. Success requires both sources error-free and fresh evidence counts/log timestamps; otherwise report exact remaining external/environment blocker. Do not claim old 91 records as new live success.
- [ ] Run full Python suite and real read-only IMAP protocol fixtures, clean temporary data, retain final logs only.
