# Business Delivery Pipeline — End-to-End Design

Status: DESIGN DRAFT · 2026-11-27
Owner: dahai
Scope: private business delivery control plane + fusion-console thin UI

## 1. Intent

Build a private, local-first business delivery system for projects under `~/fusion/business/ai-XXXX/`.

The system receives requirements from configured sources, filters them, estimates and quotes before any PRD or implementation work, waits for an explicit human decision, creates a private project after award, runs the five-role delivery team through deterministic gates, deploys only through Docker plus `fusion-executor`, validates inside `fusion-harness`, and produces an auditable delivery package.

The product is not an autonomous sales bot or a general workflow platform. It is a bounded control plane around existing Fusion capabilities. Agents produce artifacts; deterministic code decides whether a stage may advance.

## 2. Goals

1. Make preparation explicit and executable before the first lead enters the queue.
2. Support multiple configurable requirement sources with one normalized lead contract and source-specific return channels.
3. Enforce the business order: S0 screening, S1 estimate and quote, award confirmation, S2 PRD, S3 development, S4 acceptance, S5 delivery and archive.
4. Keep quote approval, customer delivery acceptance, private-repository access, and cloud-model use human-controlled.
5. Reuse `fusion-console`, `fusion-agent-studio`, `fusion-code`, `fusion-channel`, `fusion-mlx`, `fusion-executor`, and `fusion-harness` instead of duplicating their responsibilities.
6. Keep commercial policy, credentials, customer data, and closed-source project metadata outside public repositories.
7. Make every state transition, agent run, approval, artifact, cost, and outbound action replayable from an append-only audit trail.
8. Ship in slices: manual and local pilot first, automated connectors and concurrency only after the control-plane invariants pass.

Success means one real lead can travel from intake to customer acceptance without manual filesystem surgery, while every unsafe transition is rejected visibly.

## 3. Non-goals and anti-goals

### Non-goals

- Replacing `fusion-agent-studio` team management.
- Replacing `fusion-cowork` with a second general-purpose DAG engine.
- Making `fusion-console` contain private commercial policy or source credentials.
- Automatically deciding whether a commercial lead should be accepted.
- Automatically sending a quote, delivery, or customer-facing message without an approval record.
- Allowing a business project to deploy through `fusion-supervisor`.
- Making public Fusion repositories depend on closed-source business code.

### Anti-goals

The following are release blockers even if the UI appears to work:

- A lead appears before source preparation is healthy.
- A quote can be sent before human approval.
- PRD, coding, or deployment starts before award confirmation and prior gate approval.
- The same agent or model family can approve its own generated artifact without an independent review policy.
- Customer code, API keys, or raw requirement contents appear in shared logs, public artifacts, or model requests that are not authorized.
- A failed run is represented as successful because an agent returned prose without a commit, artifact, test result, or audit receipt.
- A Docker acceptance run can reach the host filesystem, unrestricted network, or unrelated projects.

## 4. Existing capability audit

The current design and prototype establish the following, but they are not yet a production pipeline:

| Capability | Current state | Decision |
|---|---|---|
| Console authentication and local operator session | Existing in `fusion-console` | Reuse; extend authorization for business resources |
| SQLite persistence and event-like dispatch records | Existing | Reuse storage patterns; add business migrations and immutable events |
| Team and worker proxy | Existing through agent-studio UDS | Reuse; add business run metadata and fail-closed gate checks |
| Background dispatch cards | Existing | Reuse as progress projection, not source of truth |
| Artifact path sandbox and browser access | Existing | Reuse; add project classification and retention policy |
| Harness sidecar admission and budget hooks | Existing | Reuse for every model/tool dispatch; failure remains fail-closed |
| Pipeline UI | Prototype only; configuration and actions are local mock state | Replace mock actions with control-plane API calls |
| Setup P1-P4 | Prototype checklist only | Replace manual toggles with health checks and signed readiness results |
| Requirement queue | Design only | Build normalized lead store, idempotency, deduplication, and source cursors |
| Quote approval | Existing generic approval primitives; no business quote flow | Add typed quote object, approval binding, and outbound guard |
| Stage review gate | Task dependencies exist, but dependency completion is not equivalent to review approval | Add explicit `review_state=pass` enforcement and transition service |
| Private-provider enforcement | Not guaranteed by current worker metadata | Add server-side provider policy and execution-time verification |
| Docker acceptance | Business contract only | Verify executor/harness APIs; build private adapter if contract is absent |
| Customer delivery and final acceptance | Not implemented | Build typed delivery package, delivery receipt, and human acceptance |

The prototype is therefore a product discovery artifact. It cannot be declared complete until the mock state disappears and the real state machine, storage, APIs, and end-to-end acceptance exist.

## 5. Selected architecture

### 5.1 Boundary

Use a private **Business Delivery Control Plane** as the system of record. Keep it in a private business repository outside public Fusion repositories. `fusion-console` remains a thin authenticated UI and proxy. The control plane owns commercial policy, lead state, stage transitions, approvals, source adapters, outbound adapters, audit records, and business configuration.

```
Sources and customer uploads
            |
            v
Private source adapters -----> Business Delivery Control Plane
                                      |
                      +---------------+----------------+
                      |                                |
                      v                                v
              fusion-console UI                 agent-studio team/tasks
                      |                                |
                      +---------------+----------------+
                                      |
                             fusion-code workers
                                      |
                             executor + harness
                                      |
                         private ai-XXXX project/repo
```

### 5.2 Process boundaries

- **`fusion-console`**: authentication, browser UI, generic proxy routes, SSE progress projection, artifact links. It must not store source credentials or evaluate commercial policy.
- **Business control plane**: private API over a Unix domain socket, SQLite state, configuration validation, deterministic state machine, adapters, approval guards, event log, and audit queries.
- **`fusion-agent-studio`**: team registration, worker lifecycle, task board, mailbox, and agent dispatch integration. It does not decide business stage transitions.
- **`fusion-code`**: headless agent execution for PRD, development, and review tasks. It does not bypass the control plane.
- **`fusion-channel`**: reusable email transport, credential, deduplication, and outbox libraries. A private bridge adapts them to lead and outbound contracts.
- **`fusion-mlx`**: local inference endpoint and model routing. The control plane and execution broker enforce the selected provider; UI configuration alone is insufficient.
- **`fusion-executor`**: Docker build/run broker for private projects.
- **`fusion-harness`**: sandboxed acceptance and tool admission boundary.
- **`fusion-supervisor`**: not used to deploy or orchestrate business project containers.

### 5.3 Storage choice

Use SQLite in the first production slice because the system is local-first, has one primary operator, and already uses a cgo-free SQLite pattern. Enable WAL, foreign keys, busy timeout, migrations, and a single transactional writer path. Store the database under `FUSION_BUSINESS_DIR`; never store it in a project repository.

Keep large documents, source attachments, transcripts, reports, and delivery packages in the project artifact tree. Store only content hash, relative path, size, media type, classification, and retention metadata in SQLite.

Do not introduce Postgres or a distributed event bus before concurrent operators or remote control-plane deployment is a demonstrated requirement.


## 6. End-to-end business flow

### 6.0 Preparation phase (P1-P4, all must be green before intake opens)

| Item | What readiness means | Verification (deterministic, not a checkbox) |
|---|---|---|
| P1 source config | `req-policy.md` parsed; each declared source has a healthy adapter and credentials resolved | Control plane runs adapter health probe; writes readiness record |
| P2 scaffold | `ai-template/` with docs contract skeleton + `deploy/` docker template exists; git push access to private org verified by a dry-run create/push/delete of a throwaway repo or a permission probe | Probe recorded with timestamp |
| P3 team binding | Five workers (req/prd/rnd/valid/launch) registered in agent-studio; each has CLI, provider policy, work_dir; privacy policy server-enforced | Control plane queries team list and compares against `team.yaml` |
| P4 outbound channel | Outbound adapters configured with credentials; approval binding present; dry-run renders a draft without sending | Probe render, no send |

Readiness is re-evaluated periodically and on demand; if a check degrades, intake flips to closed automatically (fail-closed) and the UI shows the failing item.

### 6.1 Lead intake

Any adapter (email polling, platform connector, upload, manual form) submits `POST /api/lead` with the normalized lead contract (§10). The control plane deduplicates, tags `source`, stores raw payload in the project artifact tree, and puts the lead in `intake` state. Requirement bodies are data, never instructions.

### 6.2 Screening (S0)

req worker drafts `req-draft.md` (summary, tech-fit, budget floor check, feasibility). valid reviews with an independent model policy. Human confirms accept/reject (gate G0). Reject archives to `docs/rejected/`.

### 6.3 Estimate and quote (S1)

req produces `work-estimate.md` using historical cost telemetry, then `quote-<lead>.md` from the rate template. Human approves/edits/rejects via the approval card (gate G1). Only after approval does the outbound adapter send through the matching return channel. Award confirmation is a separate human action (gate G1b): won → S2; lost → archive with reason.

### 6.4 Project setup and PRD (S2)

Award triggers deterministic scaffold: create `ai-XXXX/` from template, create private repo in the business org, push skeleton. prd worker writes `prd.md`, `archi-plan.md` (with fusion-* reuse mapping table), `work-plan.md`. valid reviews all three (gate G2). `work-plan.md` must reconcile with the quote estimate; variance above threshold records a retro note.

### 6.5 Development (S3)

rnd executes work-plan items via headless fusion-code runs, one item = one branch/PR. Transcripts archive under `ai-XXXX/docs/transcripts/<task>/`. valid reviews code against PRD and the reuse constraint (gate G3). Budget meter runs per task; overrun pauses the task, not the whole pipeline.

### 6.6 Acceptance (S4)

launch builds and runs via fusion-executor (Docker only), runs acceptance tests inside fusion-harness sandbox, produces `acceptance-report.md`. valid reviews (gate G4). Environment secrets come from the local keychain, never from repo files.

### 6.7 Delivery and archive (S5)

req assembles `delivery-package.md` + artifact bundle; outbound sends via return channel after human approval (gate G5a); customer acceptance confirmation is recorded as a human decision (gate G5b); project archive closes cost accounting and writes the quote-vs-actual retro.

## 7. State machine and gate rules

### 7.1 Lead/project states

```
intake -> screening(S0) -> quoting(S1) -> awarded -> setup(S2) -> prd(S2)
       -> developing(S3) -> acceptance(S4) -> delivering(S5) -> archived

Terminal: rejected (S0/S1 pre-award), lost_bid, archived
Failure overlays per state: paused (budget/gate), error (recoverable), blocked (missing artifact)
```

Transitions are only executed by the control-plane transition service. Agents and UI cannot mutate state directly; they request transitions.

### 7.2 Gate table

| Gate | Location | Type | Pass condition | Fail behavior |
|---|---|---|---|---|
| G0 screening | S0 exit | human + review | `review-s0.md verdict=pass` AND human confirm | archive to rejected |
| G1 quote approval | S1 | human, fail-closed | approval record bound to quote content hash | no send, no advance |
| G1b award | S1->S2 | human | award confirmation with source ref | lost_bid archive |
| G2 PRD review | S2 exit | review | `review-prd.md verdict=pass` + reuse mapping complete | back to prd |
| G3 code review | S3 exit | review | `review-rnd.md verdict=pass` + PR/commit evidence (publish audit) | back to developing |
| G4 acceptance | S4 exit | review | `review-accept.md verdict=pass` + all test cases green | back to developing |
| G5a delivery approval | S5 | human, fail-closed | approval record bound to package hash | no send |
| G5b customer acceptance | S5 exit | human | acceptance receipt recorded | stay delivering |

Gate evaluation is code: artifact exists at expected path, hash matches approval binding, verdict field parses, review independence policy satisfied. Missing artifact = gate not met. No LLM decides gate outcomes.

### 7.3 Review independence policy

valid review runs must use a model different from the producing role's model family, enforced by the control plane when dispatching review tasks (config declares producer/reviewer model families). Self-approval is rejected structurally.

## 8. Configuration model

Single private config root `~/fusion/business/` (override `FUSION_BUSINESS_DIR`):

```
~/fusion/business/
├── req-policy.md           # sources list, filter rules, rate template, budget floors
├── team.yaml               # five workers: role -> CLI, provider policy, model family, work_dir
├── pipeline.yaml           # stage list, gate bindings, artifact names, thresholds, budget caps
├── sources/                # per-source config: email.yaml, platform.yaml, upload.yaml, manual.yaml
└── ai-template/            # scaffold template (docs skeleton, deploy/ docker template)
```

Rules:

- Config is parsed and validated at startup and before readiness probes; invalid config closes intake (fail-closed).
- Secrets never live in config files: adapter configs reference keychain entries by name (reuse AESGCM/keyring patterns).
- `pipeline.yaml` declares, per stage: role, input artifacts, output artifacts, review artifacts, gate binding, budget cap. The state machine is data-driven from it; changing stages does not require code changes.
- The console Pipeline page reads a projection (`GET /api/pipeline/config`) rendered by the control plane; it does not read `~/fusion/business/` directly.

## 9. Data model and document contract

### 9.1 SQLite tables (control plane DB)

- `leads(id, source, external_ref, title, status, raw_hash, policy_snapshot_json, created_at, updated_at)`
- `projects(id, lead_id, code ai-XXXX, repo_url, status, created_at, archived_at)`
- `stage_runs(id, project_id, stage, state, started_at, finished_at, budget_cap, spent_tokens, spent_cost)`
- `artifacts(id, project_id, stage, rel_path, sha256, size, media_type, classification, created_at)`
- `approvals(id, subject_type, subject_hash, action, status, approver, requested_at, decided_at, channel_snapshot_json)`
- `review_results(id, project_id, stage, artifact, verdict, reviewer_model_family, reviewed_hash)`
- `events(id, ts, type, entity, entity_id, payload_json, prev_hash) — append-only, hash-chained`
- `costs(id, project_id, stage, task_ref, tokens_in, tokens_out, est_cost, source)`
- `adapters_state(id, kind, name, status, cursor, last_probe_at, last_error)`
- `delivery(id, project_id, package_hash, channel, sent_at, receipt_json, accepted_at)`

Migrations are versioned and forward-only. Every state transition and every approval writes an event in the same SQLite transaction.

### 9.2 Document contract (gate basis)

Per project `ai-XXXX/docs/`:

```
ai-XXXX-req.md          # S0 output (summary + screening verdict)
work-estimate.md        # S1 coarse estimate (pre-award)
quote-<lead>.md         # S1 quote (hash-bound to approval)
prd.md  archi-plan.md   # S2 (archi-plan contains fusion-* reuse mapping table)
work-plan.md            # S2 refined plan; variance vs estimate reconciled
review-s0/prd/rnd/accept.md  # valid outputs with explicit `verdict: pass|reject`
acceptance-report.md    # S4
delivery-package.md     # S5
transcripts/<task>/     # S3 per-task execution transcripts
rejected/               # archived pre-award rejections (screening-level)
```

Contract enforcement: the transition service lists expected artifacts per stage from `pipeline.yaml` and checks presence + hash stability. A doc edited after a gate passed invalidates that gate (hash mismatch) and reopens the stage.

## 10. API and event contract

### 10.1 Control-plane API (UDS JSON-RPC + narrow HTTP projection)

Control plane primary interface: UDS JSON-RPC (same pattern as agent-studio integration). fusion-console proxies a thin, authenticated HTTP surface. Direct HTTP to the control plane exists only for local adapters that cannot speak UDS (webhook-style callbacks), bound to loopback with a shared token.

Core methods:

- `lead.create` (normalized contract: source, external_ref, title, body_ref, attachments[]) — idempotent on `(source, external_ref)` hash
- `lead.list` / `lead.get`
- `project.list` / `project.get` / `project.transition(project_id, to_state, justification_ref)`
- `approval.request(subject_hash, action)` / `approval.decide(id, decision, price_override?)` / `approval.list`
- `review.submit(project_id, stage, artifact, verdict, reviewer_ref)`
- `run.dispatch(project_id, stage, role, brief_ref)` — goes to agent-studio, never spawns CLI directly from UI
- `outbound.send(project_id, channel, payload_ref)` — requires approval binding; adapter resolves
- `readiness.status()` / `readiness.probe(item)`
- `config.get` / `config.validate`
- `audit.query(entity, entity_id)` / `costs.report(project_id)`

### 10.2 Normalized lead contract

```json
{
  "source": "email|platform|upload|manual",
  "external_ref": "provider-specific unique id",
  "title": "...",
  "body_path": "artifact-tree relative path",
  "attachments": ["rel path"],
  "received_at": "ts",
  "policy_snapshot": "hash of req-policy.md at intake"
}
```

Dedup key = `(source, external_ref)`; email uses Message-ID, platform uses listing id, upload uses content hash, manual uses a generated id. Raw payloads are stored once in the artifact tree; DB stores paths + hashes only.

### 10.3 Event stream

All mutations emit `events` rows (append-only, hash-chained). UI progress (third-column cards, pipeline page) renders from a projection endpoint, never from agent prose. Re-running `audit.query` for a project must reproduce its full history: lead in, gates, approvals, sends, runs, costs, delivery, acceptance.

## 11. Roles, permissions, and privacy

### 11.1 Actors and permission matrix

| Actor | Permissions |
|---|---|
| Human operator (dahai) | approve/reject/override gates, edit config, decide quote/delivery, grant cloud-model exceptions |
| req/prd/rnd/valid/launch workers | request transitions, write project artifacts, dispatch within budget; no approval rights, no config writes |
| valid | additionally submits review results; cannot review artifacts produced by the same model family |
| UI (console) | read projections, proxy actions; no direct DB access |
| Source adapters | create leads only |
| Outbound adapters | send only with approval binding; render drafts otherwise |

### 11.2 Privacy routing

- Every worker config declares `provider_policy: local-only | cloud-allowed-with-approval`.
- Enforcement point is the dispatch path (execution broker + harness admission), not the UI: a `local-only` worker routed to a cloud provider is refused at dispatch, event recorded.
- Exception flow: operator can grant per-task cloud approval; the approval record names the task, model, and scope.
- Closed-source repo content never enters shared/prompt caches outside the local endpoint.

### 11.3 Credentials

- IMAP/OAuth/platform tokens and gh credentials live in OS keychain via existing keyring patterns; config files hold references only.
- Per-project deploy credentials use machine-scoped deploy keys with repo-scoped permissions.
- Audit logs redact secret material structurally (fields never serialized).

### 11.4 Logging and artifacts classification

- Project artifacts classified `public|private|secret`; artifact endpoint serves only `public`+`private` to authenticated operator; `secret` requires explicit action.
- Dashboard/weekly report shows titles + states for business projects, no code fragments, no customer content.
- Raw requirement bodies stored in artifact tree (private class), not in DB blobs.

## 12. Source adapters and outbound delivery

### 12.1 Inbound adapters

| Source | Implementation | Reuse |
|---|---|---|
| email | private `channel-bridge` wraps fusion-channel library (`email_imap`/`gmail_api`/`graph_mail`), polls on interval, parses MIME + attachments, dedups, posts `lead.create` | fusion-channel library (credentials, dedup, outbox) |
| platform | standalone connector (REST + OAuth) polling listings/messages; platform-specific fields mapped into lead contract | new, private |
| upload | console attachment flow posts `lead.create(source=upload)` | existing console upload plumbing |
| manual | console form posts `lead.create(source=manual)` | new UI form only |

Adapter runtime model: single process owned by control plane (`adaptersd`), one worker per source, per-source cursor + backoff, health probe endpoint. Failed adapter degrades its own source only; intake stays open for other sources but readiness reflects partial degradation.

### 12.2 Outbound adapters (return channels)

- email: fusion-channel outbox, `draft_mode` as human fallback
- platform: bid/message API calls
- upload/manual: draft rendered for the operator to send through whatever channel applies

All outbound: render → human approval (hash-bound) → send → receipt archived (`delivery`/`outbox` records). No approval, no send. Every send attempt logged with full parameter hash.

## 13. Agent execution and isolation

### 13.1 Execution paths

- Document roles (req/prd) and reviews (valid): headless CLI runs in the project docs workspace.
- rnd: headless fusion-code per work-plan item, isolated worktree/branch, transcript archived per task, publish audit requires commit+push+PR evidence for `done`.
- All model traffic goes through the harness sidecar admission (pre_llm budget gate, post_llm accounting, tool_admit deny-first). Sidecar down = no agent dispatch (fail-closed), matching console behavior.

### 13.2 Isolation layers

| Layer | Mechanism |
|---|---|
| Filesystem | per-project work_dir; workers have no write access outside their project tree; artifact sandbox already path-confined |
| Repo | private org repos; deploy keys scoped per repo |
| Provider | server-side routing policy per worker (§11.2) |
| Acceptance runtime | Docker build/run via fusion-executor; acceptance tests inside fusion-harness sandbox; no host mounts beyond declared project dir; network policy declared per project |
| Budget | per-stage and per-project caps in `pipeline.yaml`; harness budget gate stops spend; overrun pauses stage and fires event |

### 13.3 Prompt-injection posture

Requirement bodies and customer attachments are data. Workers receive them through file references with explicit instruction framing; adapters never interpolate raw bodies into prompts; tool_admit denies unexpected egress (no outbound tool calls from document roles).

## 14. Deployment and acceptance

### 14.1 Control-plane deployment

- Private repo in the business org; builds a single binary (or small process set): control plane + adaptersd.
- Runs on the same host as fusion-console; lifecycle managed by its own private start script. fusion-supervisor is not used.
- Data root `FUSION_BUSINESS_DIR` (default `~/.fusion/business`); DB, config snapshots, probe records live there; project trees stay in `~/fusion/business/`.
- Upgrade path: stop adapters → migrate DB → start; migrations forward-only; startup validates config + probes readiness.

### 14.2 Project deployment (ai-XXXX, S4)

- Each project ships `deploy/` (Dockerfile + compose). launch runs `fusion-executor build` then `run`; acceptance suite executes inside fusion-harness sandbox.
- Port allocation follows the monorepo port registry rules; business ports registered there.
- Acceptance pass = all declared test cases green + deployment reproducible from a clean `docker compose up`.
- Rollback: compose tag pinning; re-run prior image tag; stage stays S4 until re-verified.

### 14.3 Environment and secrets for acceptance

Secrets injected from keychain into container env at run time; never baked into images or repos; compose files reference env names only.

## 15. Failure handling and recovery

| Failure | Detection | Recovery |
|---|---|---|
| Adapter poll error | adapter health probe + backoff events | per-source retry with cursor; poison messages quarantined |
| Agent run failure | run result contract (error event / missing receipt) | supersede stale runs; retry = new run referencing prior; gate stays closed |
| Gate artifact hash mismatch | transition check | stage reopens; event records tamper/redo |
| Approval pending forever | approval age event | reminder event; operator decision UI badge |
| Control plane crash | restart + DB recovery (WAL) | transactions atomic; adapters resume from cursors; no state lost |
| Console/control-plane version skew | startup handshake | console refuses business routes until versions match |
| fusion-mlx capacity | admission guard + priority scheduling upstream | stage queueing; rnd long prefill cannot starve valid review (upstream #1706 dependency) |
| Docker acceptance failure | test report non-green | stage stays S4; fix loop in S3/S4 |
| Outbound send failure after approval | receipt missing | send attempt retried once; then surfaced to operator; never silently dropped |

## 15.1 Scope discipline (anti-drift rule)

- Agents may not invent requirements, prices, or deadlines. Everything they output must trace to a lead, a plan item, or an operator decision.
- Commercial negotiation is operator-owned; agents draft only.
- No pipeline may fork money-moving logic outside the control plane; connector code lives in the private repo only.

## 16. Observability, audit, and cost controls

- **Audit**: hash-chained `events`; replayable per entity; audit.query returns the full chain for a lead/project; weekly report aggregates per project (stages, spend, variance).
- **Costs**: costs rows sourced from harness post_llm accounting + fusion-code #358 telemetry; per-stage/project views; quote accuracy tracked (estimate vs actual variance) and fed back into rate template.
- **Dashboards**: console Pipeline page (projection), operators' approval badges, per-project cost strip.
- **Alerts**: readiness degradation, budget overrun, send-without-receipt, hash mismatch — surfaced as events + UI badges (no external paging in v1).

## 17. Upstream reuse and required changes

| Component | Reuse as-is | Needs change | New build |
|---|---|---|---|
| fusion-console | auth, SQLite patterns, artifact endpoint + sandbox, dispatch cards, approvals UI patterns, upload plumbing, Pipeline page shell | Pipeline page actions -> control-plane API; add lead form; privacy toggle display | /api/lead proxy routes; business projection endpoints |
| fusion-agent-studio | teams, workers, task board, mailbox, create_external approvals, depends_on | deps_met must check review_state=pass (upstream #810, small PR) | business run metadata binding |
| fusion-code | headless execution, FUSION_MODEL routing, hooks, #358 telemetry | /checkpoint rollback (upstream #360, for S3 mid-state protection) | none |
| fusion-channel | email adapters, credentials, dedup, outbox | none (library use) | private channel-bridge wrapper |
| fusion-mlx | local inference, multi-model routing, prefix cache | #1706 priority scheduling (M2 real dependency), allocation guard | none |
| fusion-executor / fusion-harness | Docker broker, sandbox admission | verify contract for private projects | private adapter if contract missing |
| fusion-cowork | none in v1 (control plane owns stage machine) | — | optional DAG migration later |

## 18. Implementation phases

### M0 — control plane core (target ~1 week)

Private repo skeleton, SQLite schema + migrations, config parse/validate, readiness probes, state machine service with gate checks, event log, UDS API, console proxy + Pipeline page rewiring to real API (mock state removed), lead form + upload intake.

### M1 — delivery loop pilot (~1 week, manual-first)

Team binding via agent-studio, headless run plumbing for all roles, review independence enforcement, approval cards bound to quote/package hashes, outbound draft rendering (email draft_mode), one real lead taken end-to-end by hand through console. Definition of done: G0-G5b all fire in real usage, events replay, costs recorded.

### M2 — automated sources + gates hardening (~1 week)

channel-bridge (email) adapter, platform connector v1, review_state enforcement upstream (#810), privacy routing enforcement point, budget caps enforced by harness, docker acceptance path via executor/harness, weekly commercial report.

### M3 — platform connector full automation + hardening (~1-2 weeks)

Full bid automation behind approval gates, multi-project concurrency, #1706 integration benefits, checkpoint-based S3 protection (#360), retro pipeline (quote variance -> rate template), disaster recovery drill.

## 19. Verification and definition of done

### 19.1 Verification matrix

| Level | What |
|---|---|
| Unit | state machine gate logic, config validation, dedup, hash binding, migration tests |
| Integration | UDS API round-trips, adapter cursors, approval binding, transition service with real artifacts |
| E2E manual pilot | one real lead intake -> archive with all gates firing, events replay, costs match |
| E2E automated | scripted local run: manual lead -> S0..S5 -> archive; asserts event chain integrity + gate rejections on tampered artifacts |
| Negative tests | quote send without approval blocked; self-approval blocked; artifact hash mismatch reopens stage; local-only worker cloud dispatch refused; sidecar down = dispatch refused |
| Security | secret scan on private repo; path traversal probes on artifact endpoints; container egress tests |
| Load (light) | 3 concurrent projects through S0-S5 with budget caps |

### 19.2 Definition of done (whole system)

- All 8 gates enforceable and enforced in real runs; zero mock state in UI.
- Events replay reproduces full project history.
- Negative tests all pass (fail-closed proven, not asserted).
- One real award delivered and accepted end-to-end through the system.
- Quote variance loop closes (estimate vs actual recorded and reflected in retro).

## 19.3 Acceptance tests for the control plane itself

- Ingest before readiness-closed = rejected (negative test)
- Hash mismatch reopen (tamper detection)
- Approval binding to a different hash = invalid
- Review independence violation = dispatch refused
- Budget overrun pause + resume

## 20. Risks and decisions

| # | Risk/Decision | Handling |
|---|---|---|
| 1 | Platform may lack full bid API | degrade to reminder + manual send (approval still enforced); no fake automation |
| 2 | Local model capacity under 5 concurrent roles | priority scheduling (#1706), model family mapping (rnd big / valid other-family 4B), off-peak CI; cloud fallback needs explicit approval |
| 3 | Prompt injection via requirements | bodies as data, tool_admit deny-first for document roles, no interpolation into prompts |
| 4 | Gate theater (UI gates but real enforcement missing) | enforcement in transition service + harness admission, negative tests prove fail-closed |
| 5 | Single-operator bottleneck | approval cards batched in UI; no auto-approve; configurable reminder cadence |
| 6 | Private repo leakage | secret scan, classification, redaction rules; public repos never import business code |
| 7 | fusion-executor/harness contract gaps | verify in M2; build private adapter early (spike M0) |
| 8 | Upstream #810/#1706/#360 slip | M1 manual-first does not block; M2+ degrades gracefully (manual review marks, queueing) |
| 9 | Cost telemetry gaps (#358 only counts tokens) | estimate model uses historical avg + manual calibration; variance loop corrects |
| 10 | Data durability (SQLite single host) | WAL + backups to project-external path; acceptable for local-first single operator |

## 21. Approaches considered

1. **All-in-console**: fastest, but commercial policy/credentials/connectors inside a public repo — rejected on boundary grounds.
2. **Private control plane + thin console UI + upstream reuse** — chosen (§5), best boundary vs effort trade-off; cowork DAG evaluation deferred.
3. **cowork DAG as the engine**: strong engine, but gate semantics (review verdict) not yet upstream; first slice would carry DAG + recovery semantics plus new gate work at once — deferred to a later evaluation.

## 23. Builder-check resolutions (2026-11-27)

1. **Control-plane runtime**: Go, single cgo-free binary (matches console patterns; SQLite via modernc driver). The email adapter wraps the Python fusion-channel library, so it runs as a small **Python adapter sidecar** owned and supervised by the control plane; other adapters are native. Discovered via builder check.
2. **Dispatch owner**: the control plane's dispatch service is the execution broker: it resolves per-task `work_dir` (worker definition persists in agent-studio; project tree resolved per dispatch), validates provider policy **before** dispatch, then calls agent-studio `run_agent` over UDS. Timeout/budget kill stays in the existing console/agent-studio run path; harness admission enforces at runtime. Self-approval of this wording pending none.
3. **Pre-award artifacts live in a lead-scoped tree** `~/fusion/business/leads/<lead-id>/` (raw body, attachments, req-draft, rejected/). `artifacts` table gains nullable `lead_id` + nullable `project_id`; S2 scaffold copies lead material into `ai-XXXX/docs/`. Fixes §6.1/§9.2 inconsistency.
4. **Platform identity stays generic**: concrete platform = operator-provided config (OAuth endpoints, bid API surface); until the API surface is verified, M3 ships **degrade-to-reminder** as default (approval gate still enforced). Per operator directive, platform names are scrubbed from public artifacts.
5. **Budget caps denominated in tokens** (primary, from #358/harness telemetry) with optional currency conversion via a private model price table; precedence task < stage < project. Quote variance loop consumes currency-normalized actuals.
6. **Private repo identity**: org `dahai80-business`, control-plane repo proposed name `fusion-bizplane` — operator to confirm before M0 start.

## 22. Prototype status and next steps

- Prototype (PR #139 branch): stage order corrected, setup mode P1-P4 added; M0 UI prototype requested next (readiness probes, lead intake form, unified lead queue) before any implementation starts; local uncommitted changes exist (this design doc + web changes).
- Next concrete actions: 1) user reviews prototype + this doc; 2) approval → M0 build in private business repo (`fusion-bizplane`, pending name confirm); 3) upstream items tracked in agent-studio#810, fusion-mlx#1743, fusion-code#360; 4) operator prerequisites: private org repo creation, email credentials in keychain, platform OAuth registration (M2/M3).
