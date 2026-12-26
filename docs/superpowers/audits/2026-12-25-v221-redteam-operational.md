# Auto Business V2.2.1 — Adversarial Red-Team Operational Audit

Date: 2026-12-25
Auditor: red-team agent (hands-on operational mandate)
Work dir: /Users/dahai/fusion/fusion-console (no commits, no pushes, no PRs made)
Live console: http://127.0.0.1:11480 (read-only). All mutating tests ran against temp fixtures in /tmp/v221-redteam/ or in-process with temp dirs. No external network traffic — everything stayed on 127.0.0.1 / UDS / local files. No credentials are quoted in this report.

## Environment notes (constraints that shaped execution)

- No browser automation tooling (chrome-devtools MCP) was available in the audit session — GUI screenshot tests could not be executed. Fallbacks used are listed per section and are labeled as such; nothing was inferred as a pass.
- The pilot P1A admission gate has NO HTTP route (verified: no `HandleFunc` registration exposes `PilotAdmitLead` / `PilotAdmitP1A`; its only live caller is the internal watcher tick `pilotJournalAcquisitionTick`). Section B was therefore executed by driving the real admission code in-process against a real journal in a temp data dir (temporary Go test file, deleted after the run; `git status` confirmed clean afterward).
- The factory-ai daemon socket `~/.fusion/factory-ai/factory-ai.sock` exists as a file but answers `connection refused` — daemon NOT live.

## Section verdicts

| Section | Verdict |
|---|---|
| A. GUI-driven checks | PARTIAL — GUI NOT EXECUTED (no browser tooling); underlying layers executed |
| B. Backend admission gate | PASS (in-process execution; no HTTP route exists — see finding F-3) |
| C. Import gate + crash resilience | PASS with 2 Important findings (F-1, F-2) |
| D. Commercial RPC fail-visible paths | PASS |
| E. Commission binding | E1 SKIPPED (daemon not live); E2 PASS |
| F. Stop evidence under cancel | PASS (internal/agent route with a real killed process) |

Totals: **0 Critical, 2 Important, 2 Minor findings.**

---

## A. GUI-driven checks — PARTIAL

NOT EXECUTED: login-form screenshots, CommercialPanel tab walkthroughs, production-verification panel badges. No chrome-devtools MCP tools exist in this session (ToolSearch returned no matches); installing a browser stack was out of scope for the time budget.

Executed fallback evidence (all real, but not GUI):

1. Live server is up: `GET /` → 200 serving `assets/index-BlmRVfTQ.js`; `GET /api/health` → `{"revision":"","status":"ok"}`.
2. SPA bundle contains the business surface: served bundle `internal/server/webdist/assets/index-BlmRVfTQ.js` contains `决策支持` (EV decision support, 2 hits), `正式提交` (production submit button, 2 hits), and sample-size strings — the shipped build is the V2.2.1 panel, not a stale asset.
3. Live read routes (authenticated via API login): `GET /api/team/business` → `{"error":"team required"}` (structured, fail-visible); `GET /api/team/business/history` → `{"error":"team must be freelancer-business"}`; `GET /api/business/production/lookup?tenant_id=default&external_id=rt-x` → `{"source":"offline"}` HTTP 200 (documented read degradation with daemon down).
4. EV decision support — executed the exact shipped module (`web/src/business/ev.ts`, which the bundle above contains) via bun:

   - R=200, C=50, B=10, P(win)=0.5, P(paid|win)=0.8, sample=2 →
     `{"ev":45,"formula":"P(win) * [P(paid|win) * R - C] - B","sampleSufficient":false,"sampleSize":2,"scenarios":{"low":-2.5,"high":102.5}}` — EV=45.00 and the insufficient-sample scenario range is present (range math hand-checked: win.low=0.25 × paid.low=0.4 → −2.5; win.high=0.75 × paid.high=1 → 102.5). PASS.
   - Same inputs, sample=10 → `{"ev":45,...,"sampleSufficient":true,"sampleSize":10}` with NO `scenarios` key. PASS.
   - P(win)=1.5 → throws `pWin must be within [0, 1], got 1.5` — fail visible, no silent wrong number. PASS.
   - The project's own `bun test src/business/ev.test.ts`: 8 pass / 0 fail.
5. Gate freeze/invalidation (`web/src/business/gates.ts`): approval freezes a djb2 payload hash; `assertApprovalValid` throws "approval invalidated: final payload changed since approval — re-approve" on drift. Logic read and consistent with the freeze-then-submit contract; the disabled-`正式提交` behavior itself was NOT observed in a browser.

Screenshots: none saved (nothing to capture).

## B. Backend admission gate (material-scope smuggling) — PASS

Method: temporary in-package Go test in `internal/server` driving the real `PilotAdmitP1A` (journal write to a temp data dir) + `PilotAdmitP1B` (review tracker). Temp file deleted after run. Raw verdicts recorded:

```
ADMISSION no_llm           {"decision":"blocked_scope","reasons":["model_scope no_llm — material stays at source"],...}
ADMISSION local_only       {"decision":"blocked_scope","reasons":["model_scope local_only — strict local handling required, ..."],...}
ADMISSION missing_scope    {"decision":"blocked_scope","reasons":["material scope unknown — gateway task binding not verified"],...}
ADMISSION maybe_cloud      {"decision":"blocked_scope","reasons":["material scope \"maybe_cloud\" unregistered — treated as unknown"],...}
ADMISSION restricted_true  {"decision":"blocked_scope","reasons":["restricted data flagged — material stays at source"],...}
ADMISSION cleared_explicit {"decision":"review_candidate","candidate_kinds":["review_candidate"],...}
P1B_OUTSTANDING [award_evidence_review]
JOURNAL_LINES 6
```

- All five smuggle attempts → `blocked_scope` with a human-readable reason and NO `candidate_kinds`. Cleared `model_scope=explicit` → `review_candidate`. PASS.
- Review-item check: blocked leads produced zero review items; the cleared candidate's P1B award path registers exactly one `award_evidence_review` outstanding item (award evidence never auto-creates a delivery intent). PASS.
- Journal: all 6 admissions wrote one `g1_decision` line each into `<tempdir>/business-team/pilot/default/events.jsonl`, all parse cleanly.
- "Reviews/status route": does not exist (no such HTTP route registered). The tracker is server-scoped in-memory. Recorded as Minor finding F-3 together with the missing admission route.

## C. Import gate + crash resilience — PASS with findings

Fixture: 6-line events.jsonl — ev-001 (explicit, 30min, 1000 CNY), ev-002 (no_llm), ev-003 (local_first, email, same opp-1), ev-004 (restricted), ev-005 (maybe_cloud), ev-006 (operation, no model_scope, 60min, 2500 CNY).

C1. Scope gate:
- Dry run with expected totals over "cleared" events → exit 1, mismatch, `scope_blocked` lists ev-002 `no_llm`, ev-004 `restricted`, ev-005 `unknown_scope`, **and ev-006 `unknown_scope`** (see finding F-2).
- Corrected expected (ev-001+ev-003 only) + `--apply` → exit 0, `scope_blocked` lists all four blocked ids with reasons, totals `{events:2, minutes:75, CNY:1000}` exclude them, checkpoint cursor=6. PASS (for acquisition material).

C2. Crash resilience (kill -9):
- 300k-line journal (~73 MB). Import killed with SIGKILL mid-run → no checkpoint written (checkpoint is written only on successful completion). Restart → full re-import, `match:true, actual:{events:300000, minutes:300000.0, CNY:3000000.0}, cursor:300000`. No double-count. PASS. (Note: the checkpoint-at-end design means a crash always redoes the whole scan; correct but O(n) — Minor, by design.)
- Torn last line: 25 good lines + truncated JSON tail → `quarantined: [{line_index:25, error:"Expecting ',' delimiter...", bytes:<first 200 chars>}]`, cursor stops at 25, torn line neither imported nor silently dropped. PASS.

C3. Tamper detection — **FAIL (finding F-1)**:
- After a successful import (cursor=25, event_hashes populated), changed `amount` on already-imported line 0 and re-ran → **exit 0, match:true, delta all zeros**. Lines before the checkpoint cursor are skipped without re-hashing, so content tampering of already-imported lines is undetectable through the normal import path.
- The diverging-evidence pause itself works when the same event_id reappears **after** the cursor: re-appending ev-001 with changed content → `exit 2 {"paused":"event ev-001 already imported with different content; import paused for operator resolution"}`. PASS for that path.

## D. Commercial RPC fail-visible paths — PASS

Against the live console (authenticated). Raw bodies recorded:

| Probe | Route | HTTP | Body |
|---|---|---|---|
| bid platform=upwork | POST /api/business/intent | 400 | `{"error":"platform upwork is not supported by this console"}` |
| platform=UPWORK (case) | POST /api/business/ledger/reserve | 400 | same reject (case-insensitive) |
| wrong tenant | POST /api/business/intent | 403 | `{"error":"tenant_id does not match this console's configured tenant"}` |
| missing tenant | POST /api/business/intent | 400 | `{"error":"tenant_id is required on every /api/business request"}` |
| empty tenant | POST /api/business/intent | 400 | `{"error":"tenant_id must be a non-empty string"}` |
| unknown kind | POST /api/business/intent | 400 | `{"error":"kind must be one of bid, delivery, external"}` |
| valid mutation, daemon down | POST /api/business/intent | 502 | `{"error":"dial ...factory-ai.sock: connect: connection refused"}` — daemon message surfaced, fail visible |
| reads (policy/ledger available) | GET | 200 | `{"source":"offline"}` — documented read degradation, clearly not demo data |

All rejects are structured local errors raised before any proxying; no demo/offline envelope was returned for any mutation. PASS.

## E. factory-ai daemon commission binding

E1. Daemon liveness: socket file present but `connection refused`; live console pipeline routes answer `403 {"code":"pipeline_locked"}` (invite-locked). Daemon NOT live → skipped spawning per instructions; nothing faked. NOT EXECUTED (by design).

E2. BindCommissionQuote (factory-ai `internal/ledger/commission.go`) executed via a temporary `go run` program inside the factory-ai module (deleted after run). Note on units: the brief's "cumulative 80k" is the tier boundary; to reach the expected 4400 the cumulative position must be 60k (20k@10% + 30k@8%). Raw output:

```
A missing_client_ref err=ledger input invalid: commission quote requires tenant, platform, account and client_ref
B tiered err=<nil> commission_minor=440000 commission_yuan=4400.00 effective_rate=8.8000 conservative=false g1=false
C no_tiers err=<nil> commission_minor=0 g1=true reason="no rate tiers configured for platform — rate scope undeterminable, quote pending before G1"
D unverified err=<nil> commission_minor=400000 conservative=true reason="cumulative history unverified — conservative top-band rate applied and flagged"
```

- (a) missing client_ref → error. PASS.
- (b) tiers 10%/8%, boundary 80k, cumulative 60k, amount 50k → commission 4400 (440000 minor), effective 8.8%. PASS.
- (c) no tiers → `RequiresG1Review=true`, commission 0, human-gate reason. PASS.
- (d) `HistoryVerified=false` → conservative top-band 8% → 4000 + `ConservativeEstimate=true` flag with reason. PASS.

## F. Stop evidence under real cancel — PASS

Route taken: a real model-gateway agent run was not possible offline (managed dispatch requires the gateway/API; external calls forbidden), so the prescribed lighter equivalent was used — `internal/agent` `launch()` with a real `sh -c "sleep 60"` child, context canceled after 200 ms, events drained. Executed as a temporary test (deleted after run) plus the package's own stop-evidence suite:

Raw emitted event:

```
STOPEVIDENCE {"Request":{"Reason":"cancel_or_timeout","RequestedAt":"2026-12-25T00:21:35.384105Z"},"Receipt":"process_group_kill","Terminal":"exited_error","FinalCost":0}
```

All four contract-03 fields present: request reason + timestamp, kill receipt (`process_group_kill`), actual terminal state (`exited_error`), final observed cost. PASS. The package suite additionally confirms: budget-style kill emits reason `budget_cap`; a natural completion (`exit 0`) emits NO stop_evidence event. `go test ./internal/agent -run TestStopEvidence...` → 4/4 pass.

---

## Findings

### F-1 — Important: journal tamper of already-imported lines is undetectable (C3)
`scripts/pilot_import.py` `load_events` skips every line below the persisted checkpoint cursor without comparing its content hash against `state["event_hashes"]`. A line modified (or rewritten wholesale) after being imported re-imports clean: exit 0, no diff, no pause. The diverging-evidence pause (`ImportPaused`, exit 2) only fires when a duplicate event_id appears at or after the cursor. Evidence: C3 sequence above (tampered line 0, exit 0, delta zeros; control case with post-cursor duplicate correctly exits 2). The journal is positioned as evidence ("the journal is evidence, not authority"), so silent acceptance of mutated evidence undermines that contract. Suggested fix: verify `event_hashes` for pre-cursor lines cheaply (hash-as-you-skip) and pause on mismatch.

### F-2 — Important: import scope gate blocks the journal's own records (C1)
`filter_scope_blocked` applies the model-scope gate to every event kind, but `model_scope` is a property of acquisition material. The console's own `g1_decision` journal records (facts: `external_id`, `decision`, `reasons`, `phase` — no `model_scope`) and operation events are therefore classified `unknown_scope` and excluded from totals: importing a journal the console itself wrote can never reconcile (verified: `gd-1` g1_decision → `scope_blocked:[{reason:"unknown_scope"}]`, totals 0). The Go admission gate applies the same check only to acquisition leads — the two gates disagree. Either the import gate should apply to acquisition material only, or decision/operation records need an exemption.

### F-3 — Minor: no HTTP surface for P1A admission or review state (B)
`PilotAdmitLead`/`PilotAdmitP1A` have no route registration; admission runs only inside the watcher tick, and the review tracker (`pilotReviews`) is in-memory with no read route (the brief's "reviews/status route" does not exist). Consequence: an operator cannot drive or observe P1A admission or outstanding review items from the GUI/API, and review state is lost on restart. Consistent with the pilot phase but worth a route before the phase ends.

### F-4 — Minor: crash redo is O(n) with no intermediate checkpoint (C2)
The import writes its checkpoint only after the full reconciliation passes, so SIGKILL always loses all progress (verified: 300k-line run killed mid-way → no checkpoint → full re-scan). Correctness is preserved (no double-count); this is a throughput note only.

## Not executed / skipped (explicit)

- A1, A2, A4 GUI screenshots and badge states — no browser automation available in the session.
- E1 Pipeline GUI against a live daemon — daemon not running (stale socket, connection refused); skipped per instructions, not faked.
- Full managed-agent dispatch through a temp console instance — requires a real model gateway (external calls forbidden); F used the prescribed in-process equivalent.

## Cleanup

All temporary Go test files and the `go run` program were deleted; `git status` in fusion-console and factory-ai shows no residue from the audit. Temp fixtures under /tmp/v221-redteam/ (journal fixtures, outputs) remain for reference; the 73 MB/1.6 MB bulk artifacts were deleted. No console processes were started by the audit; none stopped.

---

## Fix addendum (main session, same day)

- F-1 FIXED (TDD RED->GREEN): `scripts/pilot_import.py` `load_events` now hash-verifies every pre-cursor line against `state["event_hashes"]`. A modified already-imported line, a line missing from the ledger (rewritten journal), or a corrupted pre-cursor line raises `ImportPaused`. CLI proof: clean import exit 0; mutated line 0 -> `{"paused": "event e1 below checkpoint was modified after import; import paused for operator resolution"}` exit 2.
- F-2 FIXED (TDD RED->GREEN): `filter_scope_blocked` now applies the material-scope gate to `kind == "acquisition"` only (kindless legacy lines stay gated, conservative). `g1_decision` / `operation` records pass without `model_scope`; the Python import gate now agrees with the Go admission gate. The console's own journal reconciles.
- F-3 / F-4: deferred minors, ledgered in the SDD progress file.
- Suite: `python3 -m unittest discover -s scripts -p 'test_*.py'` -> 270/270 OK (7 new tests).
