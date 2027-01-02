# fusion-console

[English](README.md) | [中文](README_CN.md) · [Start guide](docs/START_GUIDE.md) · [Phone access](deploy/TAILSCALE_QUICKSTART.md) · [Releases](https://github.com/dahai80/fusion-console/releases)

A browser console for coding agents, shipped as one Go binary. Run it on any
office machine (macOS, Ubuntu, Windows), open it from a desktop browser or your
phone, chat with cloud or local LLMs, and let the chat model hand real coding
work to the agent CLIs installed on that machine — Claude Code, Codex,
OpenCode, fusion-code.
Self-hosted, local-first agent operations console in Go: browser and phone access, chat delegation to coding-agent CLIs, one token ledger, private by design (loopback + Tailscale).


- **One binary, no runtime to install.** Server and web UI are embedded; data
  is a SQLite file and a JSON config.
- **Chat that can delegate.** With cowork dispatch enabled (v1.6), a chat
  turn can hand the task to the fusion-cowork orchestrator: it runs the
  workflow, waits for your approval at human gates and streams the run back
  into the conversation.
- **Real agents, real repos.** Workers are local CLIs bound to a directory, a
  git worktree or a GitHub repository, each with its own budget cap.
- **One gateway, one ledger.** Model keys live in the bundled
  [fusion-gateway](https://github.com/dahai80/fusion-gateway); the console
  only holds a gateway key in the OS keychain. Token usage for chat and
  every worker shows up on one dashboard, fed by the harness usage ledger.
- **Private by design.** Listens on `127.0.0.1` only. Remote use goes through
  Tailscale (with an optional self-hosted relay); login is always on.

## Contents

- [How it fits together](#how-it-fits-together)
- [Quick start](#quick-start)
- [First-run wizard](#first-run-wizard)
- [Everyday use](#everyday-use)
- [Remote access from your phone](#remote-access-from-your-phone)
- [Orchestration in depth](#orchestration-in-depth)
- [Pipeline page (domain-factory integration)](#pipeline-page-domain-factory-integration)
- [Freelancer lead Scout](#freelancer-lead-scout)
- [Configuration reference](#configuration-reference)
- [Adding models to fusion-gateway by hand](#adding-models-to-fusion-gateway-by-hand)
- [Build and develop](#build-and-develop)
- [Security model](#security-model)
- [Troubleshooting](#troubleshooting)
- [Scope](#scope)

## How it fits together

```
 Browser (desktop / phone)
        │  HTTPS via tailscale serve, or http://127.0.0.1:11480 locally
        ▼
 fusion-console :11480 ──────────────► fusion-gateway :11432 ──► cloud LLMs (DeepSeek, Qwen,
   chat · runs · dashboard               one key, one ledger      Kimi, Claude, OpenRouter …)
   SQLite + config.json                                       └─► local engines (fusion-mlx …)
        │
        └─ spawns headless agent CLIs (workers) in their own workspaces
             claude · codex · opencode · fusion-code
```

Optional add-ons, each installed only when you click it: fusion-rag
(knowledge base), fusion-code, fusion-mlx (local models on Apple Silicon),
fusion-agent-studio (teams).

## Quick start

### Option A — release package (recommended)

Download the package for your machine from
[Releases](https://github.com/dahai80/fusion-console/releases/latest):

| Machine | File |
|---|---|
| macOS (Apple Silicon or Intel) | `fusion-console-<version>-darwin-universal.dmg` |
| macOS, tarball | `fusion-console-<version>-darwin-arm64.tar.gz` / `-darwin-amd64.tar.gz` |
| Linux x86_64 / arm64 | `fusion-console-<version>-linux-amd64.tar.gz` / `-linux-arm64.tar.gz` |
| Windows x64 | `fusion-console-<version>-windows-amd64.zip` |

Each package contains `fusion-console`, the matching `fusion-gateway`, the
a ready-to-run gateway `config.yaml` and a start script.

```bash
# macOS / Linux: unpack, then from the package folder
./startup.sh          # starts gateway + console, opens the browser already signed in
# Windows: double-click startup.cmd
```

The browser lands in the setup wizard. Five minutes later you can chat.

### Option B — from source

Requires Go 1.26+ and [Bun](https://bun.sh).

```bash
git clone https://github.com/dahai80/fusion-console && cd fusion-console
make web && make build           # SPA into internal/server/webdist, binary into bin/
./scripts/start.sh start --open  # or just ./bin/fusion-console
```

A source build does not include `fusion-gateway`; the wizard offers to
download it, or run `./scripts/package.sh` to produce the same bundle as a
release.

### Sign in

Open `http://127.0.0.1:11480` and sign in as `admin` / `fusion-admin-2026`
(factory default; when opened on the same machine the login form fills it in).
Set `FUSION_CONSOLE_ADMIN_PASSWORD` before the first start to choose your own,
and change the factory password before allowing any remote access — see
[Security model](#security-model).

## First-run wizard

The wizard opens by itself when no model is configured, and any time later
from the avatar menu (top right), which also shows how far setup has got.
Each step checks live state, so a re-run ticks off what is already done and
jumps to the first open step.

| Step | What it does |
|---|---|
| 1. Start the gateway | Starts (or installs) the bundled fusion-gateway and creates the console's gateway API key in one click. The key goes to the OS keychain and a gateway model source is added automatically. |
| 2. Add a model | Pick a vendor (DeepSeek, Qwen/DashScope, Kimi, Zhipu, MiniMax, OpenRouter, Anthropic or any OpenAI-compatible endpoint), paste its API key and model ids. Vendor presets fill the base URL. |
| 3. Try it | Sends a short test prompt. A reply means gateway, key and model work end to end. |
| 4. Workers *(optional)* | Choose how dispatches are approved, see which agent CLIs were detected, and add workers. |

After that: **Start chatting**.

## Everyday use

The top bar has five pages: **Work · Agents · Dashboard · Pipeline · Setup**.
`Cmd/Ctrl+K` opens a command palette that jumps to any page, chat session,
live run or pending gate. Global shortcuts: `g` then `w`/`a`/`d`/`p`/`s`
switches pages, `n` starts a new chat.

- **Work** — streaming conversations; switch model per conversation from the
  header. Attach files, use voice input on supported browsers.
- **`@worker`** — mention a worker to send it a task straight away in the
  background. Tick **Requires Git repository** when the task needs a checkout.
- **Cowork runs** — with cowork dispatch enabled, a chat turn streams the
  cowork run into the conversation: live state, artifact chips, and an
  approval card whenever the run waits at a human gate.
- **Task rail** — running and queued dispatches with their stage, collapsible
  to a status bubble on phones.
- **Weekly report** — per-worker runs, outcomes, tokens, cost and task titles
  for any date range, narrowed to the workers you name. Same data is available at
  `GET /api/report/weekly?start=YYYY-MM-DD&end=YYYY-MM-DD&worker=<name>`.
  Dates are calendar days in the console host's time zone. Runs dismissed
  from the task rail still count; tokens and cost are the usage booked to
  each worker, so they also include foreground dispatches.
- **Agents** — detected CLIs, the worker fleet and the live team boards
  (Workers / Teams tabs) in one surface; today's aggregate cost shows in the
  page header.
  **Skills → Market** browses the [fusion-skills](https://github.com/dahai80/fusion-skills)
  catalog; skills install in one click into `~/.claude/skills/` (pinned
  artifact checked against its sha256, or the in-repo folder at a pinned
  commit). Symlinked skills are never replaced; a same-name local skill is
  replaced only after you confirm.
- **Dashboard** — the existing Overview keeps dispatch, worker and token-usage
  views. **Projects** adds read-only cards for open domain-factory projects only:
  stage progress and recorded model costs. Closed, archived,
  rejected and unknown-status projects are excluded. Approved active-project quotes
  and order counts remain unavailable until domain-factory exposes the read contract
  tracked by domain-factory#19; the dashboard never substitutes archive retrospectives.
  Received revenue and other
  costs have no authoritative source yet, so they, profit and margin show as
  unknown rather than zero. **Teams** adds read-only task progress, cumulative
  member token spend and recent runtime activity; **Failures** keeps the MAST
  failure log.
- **Pipeline** — delivery-pipeline board backed by the local domain-factory daemon,
  always visible in the top bar;
  see [Pipeline page (domain-factory integration)](#pipeline-page-domain-factory-integration).
  On the gate approval list: `j`/`k` move the selection, `Enter` opens,
  `a` approves, `r` rejects.
- **Setup** — one surface for configuration: **Gateway** (status, keys, cloud
  backends), **Models** (model sources, including direct
  OpenAI/Anthropic-compatible endpoints that bypass the gateway),
  **Knowledge Base** (one-click fusion-rag install; chats then get
  `kb_search` / `kb_ask` tools) and **Code** (fusion-code CLI settings).
- **Updates (macOS)** — the update button beside the theme switch installs new
  builds; see [deploy/README.md](deploy/README.md#macos-user-installation-with-updates).

## Remote access from your phone

fusion-console never opens a public port. To use it away from the office:

1. Install Tailscale on the office machine and your phone, same account.
2. Publish the console inside your tailnet: `tailscale serve --bg 11480`.
3. Open `https://<machine>.<tailnet>.ts.net` on the phone and sign in.

When the phone sits behind mobile-carrier NAT, traffic falls back to a relay.
Tailscale's shared relays can be slow from mainland China, so the guide also
shows how to run your own relay (DERP) on a small Hong Kong VPS with one
script, [`deploy/tailscale/setup-derp.sh`](deploy/tailscale/setup-derp.sh).

First time: **[quickstart](deploy/TAILSCALE_QUICKSTART.md)** · **[小白版](deploy/TAILSCALE_QUICKSTART_CN.md)**.
Full walkthrough: **[deploy/TAILSCALE.md](deploy/TAILSCALE.md)** ·
**[中文版](deploy/TAILSCALE_CN.md)** (more detailed).

## Orchestration in depth

**Local execution ownership.** Interactive turns, background dispatches, builders and auditors share one in-process host per Console server. It rejects a second launch for the same active execution key. Cancellation requests a stop; the host waits for the adapter stream to close before releasing ownership. A timed-out or failed dispatch can return while the host still drains its stream. This does not confirm process exit. Each server allows up to four background dispatches, counting preparation, execution and streams still draining. At capacity, a queued dispatch that reaches this check fails before workspace preparation or engine launch. The local updater cannot restart Console while a dispatch is still draining. If an adapter reports a successful start but returns no stream, or its stream never closes, the dispatch keeps its slot and blocks the update. Reconcile the original process before intervening.

Interactive keys combine the conversation ID with the validated turn ID (a client correlation value or a server-generated fallback). Dispatch keys use a separate namespace and the persisted row ID when available. Distinct requests can still run concurrently. This is not durable request deduplication, a workspace lock or a new permission grant. After a restart or lost response, reconcile the original execution before retrying.

v1.6 moves orchestration out of the console: chat is plain model chat, and
runs, HITL approvals and team execution belong to [fusion-cowork](../fusion-cowork);
teams and workers live in [fusion-agent-studio](../fusion-agent-studio); budget
gates and the authoritative usage ledger live in the shared
[fusion-harness](../fusion-harness) service; all inference goes through
fusion-gateway :11432.

**Chat dispatch (opt-in).** With `features.cowork_dispatch` enabled and an
explicit `cowork.chat_workflow_id` in `config.json` (a real upstream
template id — builtins or a JSON file under `~/.fusion-cowork/templates/`),
a chat turn dispatches a cowork run over the cowork web plane
(`cowork.web_url`, default `http://127.0.0.1:11461`). Run state streams back
over cowork SSE; upstream reopens every connection with a fresh snapshot, so
reconnects self-heal. The run bar labels every cowork run state (queued,
running, waiting for approval, succeeded, succeeded with warnings, failed,
cancelled, approval expired, rejected). The upstream daemon does not yet
expose an approval decision endpoint for workflow runs: the pending-approval
list returns empty and a decide call answers `502` until that gap lands
upstream. Cowork routes fail visible: when the daemon is down you see the
error, never fake data.

**Workers.** Each worker is an agent CLI plus a workspace, in one of three
modes:

| Mode | Behaviour |
|---|---|
| `standalone` | One fixed directory per worker, shared across tasks |
| `worktree` | Each dispatch gets a fresh detached `git worktree` of a whitelisted local repo |
| `github` | Bound to a repository URL: cloned on first dispatch, fetched and fast-forwarded later; a dirty tree or local commits are reported, never overwritten |

Workers are repo-bound: a dispatch to a repository the worker does not own
is refused. Each worker can be pinned to a model source and model (the
console injects provider variables from the keychain) and keeps notes in
`NOTES.md` by default (or fusion-memory, or off).

**Managed local worktrees.** With `features.managed_agent` enabled, background `worktree` dispatches require a worker bound to a trusted local checkout and a nonempty `orchestrator.repos` allowlist. Console pins the checkout's commit when it queues the task. Moving the branch later does not change this baseline. The worker starts in a separate detached worktree without staged, unstaged or untracked changes from the source. Console retains the locked checkout under `<console config dir>/managed-worktrees/run-<row ID>-<random>/checkout`, including on failure. The adjacent `owner` file records the run ID and baseline commit. There is no automatic cleanup or expansion of artifact access.

Keep the retention directory outside the source checkout. Pinned worker processes do not inherit `GIT_*` overrides. Direct managed background requests that specify or require a repository must resolve to a configured worker. Direct retries can use an unnamed GitHub or standalone worker bound to the requested repository. This does not relax the MCP rules below.

For managed MCP handoffs, name the worker explicitly. Without a worker name, a repository hint must exactly match one enabled local worktree binding for that CLI. Legacy path and remote aliases are not inferred. Personal runs without managed mode keep the existing work-in-progress snapshot behavior. Linked worktrees share Git metadata: trust the local Git configuration and do not use this as a filesystem sandbox or a write-set authorization mechanism.

**Managed CLI runs (opt-in).** With `features.managed_agent` enabled, every
dispatched claude-family run is gated: the console generates a per-run
`--settings` file whose catch-all `PreToolUse` hook calls
`fusion-console tooladmit`, which asks the harness service (`tool_admit`) —
exit 0 allows the tool call, exit 2 denies, and anything else denies
fail-closed. A pending approval long-polls until the 60 s deadline, then
denies. Bypass flags (`--dangerously-skip-permissions`, `--yolo`) are
rejected, the permission mode is pinned to `default`, and the child runs as
a process-group leader so a cancel or timeout kills the whole group.

**Guardrails and budgets.** Per-worker enable switch and budget cap;
background runs share a bounded pool (4 at a time by default) with a 48-hour
per-run timeout. Pre-LLM/post-LLM budget enforcement belongs to
fusion-gateway in v1.6; the console reads the harness ledger for its
reports. A task can report a missing prerequisite with a final
`{"status":"blocked","reason":"…"}`; the dispatch card then shows
**blocked** instead of a false success.

**Usage and cost reporting.** Dashboard, cost report and worker spend read
raw usage rows from the harness service over its UDS socket
(`FUSION_HARNESS_SOCKET`, then `$FUSION_HOME/run/harness.sock`) and
aggregate them in the viewer's time zone. When the harness service is
unreachable the dashboard/costs pages show an offline badge instead of
numbers — never zeros presented as truth.

**Artifacts.** Attachments you upload stream straight into the cowork Core
Artifact Blob Store and the console keeps only an `artifact_id` reference —
no duplicate copy on the console host. Reads walk the blob in segments, so
large artifacts never buffer whole in memory. Artifact chips on a reply show
the run's produced artifacts (name and size).

**Teams.** Team definitions, task boards, run history and token spend live in
fusion-agent-studio; the console never stores or garbage-collects them.
`GET /api/team/operations` is a read-only aggregate: task progress and runtime
activity, authoritative cumulative member spend from `teams.spend`, and
latest-attempt usage shown separately (never added to cumulative spend).
Partial daemon failures stay visible. Members can have console-owned display
aliases through `GET/PUT /api/team/display-names`; the alias key is the
immutable `(team, member)` ID pair, the current roster is validated before a
write, and blank aliases remove the override. Aliases never rename upstream
members or change assignment, inbox, run-history or budget identity. `POST
/api/team/send` delivers a message into the team mailbox and, when
`cowork.team_session_workflow_id` is set, dispatches execution to the cowork
`team_session` workflow — delivery always stands, even if the execution
dispatch fails (the error is surfaced in the response).

**Agent runs.** Both interactive and background requests to `POST /api/agent/run`
require a conversation owned by the signed-in user. A missing conversation or
one owned by another user returns `404` before work starts.

**Fusion Code results.** With `claude-stream-json`, partial assistant text and
exit code 0 are not enough. Console requires one `result` event with
`subtype: "success"`, `is_error: false` and a string `result` (possibly empty),
then a clean process exit. Missing, malformed or duplicate results fail the
run. A blank final result is valid on the wire, but dispatch marks it
`blocked` instead of treating progress text as the deliverable. Partial
replies from failed runs can remain visible but must not enter worker memory.
Attempt receipts retain usage observed before failure; they do not replace
Gateway accounting. For interactive runs, the usage event includes the CLI
session ID when supplied. The reconnect snapshot retains terminal usage even
when earlier progress is truncated. After a restart, the conversation owner can read
that ID and observed usage from the saved assistant message metadata even
when the verified reply is empty. Reading history does not resume a session.

On `GET /api/workers/status`, Fusion Code's `adapter_capabilities`
distinguishes CLI `--resume` from unsupported ACP `session/load`. The CLI
flag describes the adapter for a detected command, not a probe of installed
flags, a recoverable session or authorization to resume.

**Accounting.** Planner/chat turns are booked as `chat:<provider>`,
dispatched runs as `agent:<name>` in the harness ledger. Failures are
tagged with the MAST taxonomy (`fc1_brief`, `fc2_handoff`, `fc3_tool`) and
exportable as JSONL from Dashboard → Failures.

**Work-item attribution (RFC-012 stage 1b).** Retries of the same
conversation+worker+task share one work item id (`WI-<n>`, one bill per
item; resolved counts once). When a background run or its auto-continue
turn talks to a forced gateway/anthropic provider, the console stamps
`X-Fusion-Work-Item` / `X-Fusion-Attempt-Id` / `X-Fusion-Correlation-Id`
onto every LLM request (role `brain` vs `worker`; claude reads
`ANTHROPIC_CUSTOM_HEADERS`, fusion-code reads `FUSION_CUSTOM_HEADERS`). The
task bill shows the parent total as the sum of the gateway's **unique
requests** — never a console aggregate — split by role, with per-attempt
rows. Requirements on the gateway side: `correlation.enabled: true`, and
the console's key listed under `correlation.trusted_task_keys` (task
headers from untrusted keys are ignored, and that usage stays
unattributed). When the correlation store is off or unreachable the bill
says so and the console-side numbers stand alone; usage that cannot be
correlated is never estimated.

## Pipeline page (domain-factory integration)

The **Pipeline** tab is a thin console proxy to the local domain-factory control
plane (the business delivery pipeline daemon, M0 baseline + M1 delivery
loop; the daemon lives at
[github.com/dahai80/domain-factory](https://github.com/dahai80/domain-factory) and
is public). The console stores
no pipeline
state: every request is forwarded as JSON-RPC 2.0 over the daemon's Unix
domain socket and adapted into the page's `PipelineConfig` shape, so the
board shows real leads, gates and projects.

**Installing the daemon.** The easiest path is the console itself: open
**Setup → Pipeline**, click 安装 (the card probes for a workspace checkout,
PyPI and Homebrew and offers whichever is available), then 启动. Manual
equivalents:

```bash
pip install fusion-domain-factory        # wheels bundle the Go binary + sidecar (0.1.3+)
brew install dahai80/fusion-mlx/domain-factory
# or build from a workspace checkout: cd domain-factory && go build ./cmd/domain-factory
```

First start seeds default config templates into `~/.fusion/domain-factory/config`
(data dir override: `FUSION_DOMAIN_FACTORY_DIR`). The full wire contract (36
JSON-RPC methods, framing and error semantics) is documented in the
domain-factory repository's README — the console side (`pipelineclient.go`,
`pipelinehandlers.go`) is reviewable against it without any private repo.

| Console route | domain-factory RPC | Purpose |
|---|---|---|
| `GET /api/pipeline/state` | `config.get` + `readiness.status` + `lead.list` + `project.list` + `audit.query` + `run.list` | Aggregated snapshot for the board |
| `POST /api/pipeline/lead` | `lead.create` | Lead intake, including text attachments |
| `POST /api/pipeline/lead/{id}/op` | `project.create` | 立项 (create a project from a lead) |
| `POST /api/pipeline/task/{id}/gate` | `approval.request` → `approval.decide` → `project.transition` | Gate approve / reject |
| `POST /api/pipeline/task/{id}/run` | `run.dispatch` | Async dispatch of one stage run (派工) |
| `POST /api/pipeline/project/{id}/outbound` | `outbound.send` | Render an email draft for a stage artifact |
| `POST /api/pipeline/project/{id}/accept` | `outbound.accept` | Record customer acceptance (G5b) |
| `GET /api/pipeline/project/{id}/audit` | `audit.query` | Project event trail (task detail pane) |

**Dispatch, outbound, acceptance (M1).** Each stage row has a 派工 button
(with confirm) beside 推进 — the run executes headlessly in the daemon
(async `run.dispatch`; the console just polls state) and the stage shows its
latest run status line (status + tokens spent). On S5, 出库草稿 renders an
email draft from `delivery-package.md` (draft-only — nothing is ever sent,
no SMTP in M1) and 确认验收 records customer acceptance. The state snapshot
now includes `runs: {<stage>: {status, tokens_spent, error, summary}}`
(newest run per stage). This requires a domain-factory daemon at M1 level
(`2eb37ca` or later, i.e. release v0.1.2+): `run.list` and the enriched
`outbound.list` rows are part of the
mandatory state aggregation, so an older daemon fails the state route (502)
instead of degrading.

**Access and setup.** Pipeline is invite-only. Open the invite link
(`/?pipeline_invite=<code>`) or paste the code on the locked page; the console
verifies the Ed25519 signature offline and stores it as `domain_factory.invite`.
Owners mint codes with `go run ./cmd/pipeline-invite -role admin|member -days <n>`
(signing seed from `FUSION_PIPELINE_INVITE_KEY`). An admin code also opens the
Settings → 邀请 tab, where that console mints, copies and removes member codes;
a member code unlocks Pipeline only. After unlocking, a
three-step wizard installs the pinned domain-factory engine (checksum-verified
release download, pip fallback), starts the control plane and agent-studio
(using the first enabled local gateway provider as the model), registers the
role team, lets you edit roles (executor, model family, privacy, tier, budget,
concurrency, timeout, permissions, tools, context) and finishes with the
intake channels. A background supervisor restarts the daemon / agent-studio
if they die. No manual `config.json` edit is needed.

The socket path resolves in this order: `FUSION_DOMAIN_FACTORY_SOCKET` environment
variable, then `socket_path` from the config, then the default
`~/.fusion/domain-factory/domain-factory.sock`.

**Degraded mode.** When the daemon is unreachable, `GET /api/pipeline/state`
returns `{"source":"offline"}` and the page falls back to the built-in demo
data with an offline (离线) badge — the GUI never breaks. A 示例数据 banner
marks every source, probe result and task on the page as sample data, the
readiness/probe alerts in the header are hidden, and the per-item 重新检测
(re-check) button is disabled until the daemon answers.

**Daemon lifecycle.** The 启动 / 停止 buttons spawn / stop the managed
domain-factory binary, falling back to `domain_factory.start_script` (default:
`DefaultDomainFactoryStartScriptPath` in `internal/server/pipelinedaemon.go`)
with `start` / `stop` for checkout installs. A missing engine and script returns 412 naming the path and the
config key; a failing script returns 502 with its last output line in the
error text.

**Boundaries (M1).** The sources panel is read-only until M2 (no runtime
source registration yet); outbound is draft-only — the daemon renders `.eml`
files + delivery rows, never sends (real send is the M2 channel-bridge);
review runs stay record-only (gates consume review verdicts); task documents
render as declared outputs from `pipeline.yaml` (dispatch write-back lands
in the project `docs/` tree, not in an artifact-list RPC).

## Freelancer lead Scout

Design only (not deployed): [Auto Business V2.2.1 review draft (Chinese)](docs/auto-business-v2.2-design.md) narrows the initial Freelancer fixes and separates free lead and bounty trials from the control-plane migration. It preserves the [V2.1 baseline (Chinese)](docs/auto-business-v2-design.md) and does not change live Builder behavior.

`scripts/freelancer_scout.py` is a standalone, read-only collector for the
business team's lead intake. It calls only the official active-project API
with HTTPS GET requests, saves the original response envelopes, and merges
leads by stable project ID. It never bids, sends messages, creates projects,
makes payments, or changes a Freelancer account. It requires Python 3.11+ and
uses only the standard library.

Public project search needs no credential for a basic smoke run. If an OAuth
token is needed, set `FREELANCER_OAUTH_TOKEN` in the process environment, or
store it in the macOS login keychain (the placeholder below must be replaced
interactively; never put a real token in a repository, script, or command
history):

Run this command without `-w` and enter the token when prompted; the token
never enters shell history:

```bash
security add-generic-password -U -s freelancer -a oauth -w
```

Add QQ email collection explicitly. The authorization code resolves from
`QQ_EMAIL_AUTH_CODE`, then keychain service `fusion-console` / account
`qq-email-auth-code`:

```bash
security add-generic-password -U -s fusion-console -a qq-email-auth-code -w
python3 scripts/freelancer_scout.py --query 'python django' --pages 1 --email \
  --email-scan-limit 500 --email-fetch-limit 50
```

Email is disabled by default. The default account is `121743945@qq.com`;
`--email-address` and `--email-mailbox` override it. Only senders at
`freelancer.com` or its subdomains with an official HTTPS Freelancer project
link are accepted. Each bounded scan uses read-only `EXAMINE` and fetches
only routing headers (`BODY.PEEK[HEADER.FIELDS (FROM TO CC SUBJECT DATE
MESSAGE-ID)]`) for at most `--email-scan-limit` newest messages; the full
`BODY.PEEK[]` is fetched only after the header-first policy route
(`scripts/business_mail_policy.py`) authorizes processing, and at most
`--email-fetch-limit` normalized Freelancer leads are accepted (maximum 1000;
`0` fetches no messages). It never marks seen, replies, deletes, moves,
appends, or stores mailbox flags. Email content remains untrusted input, not
a verified project.

Header-first policy gates (V2.2.1):

- **Ownership**: an active lease at
  `<data-root>/business-team/ownership/imap/<mailbox>.json` (written by the
  console) is required; without one every message is skipped fail-closed and
  only the aggregate `skipped_by_policy` count advances.
- **UIDVALIDITY**: a changed UIDVALIDITY stops the automatic rescan and
  requires operator intervention; different UIDVALIDITY values never merge
  evidence.
- **Structural quarantine**: three consecutive same-parser parse failures
  stop the scan fail-visible.
- **Cursor**: advancement only crosses a contiguous stored/skipped/quarantined
  prefix; a gap (vanished message) stops it.
- Optional operator policy: `<data-root>/business-team/mail_policy.json`
  with `{"prohibited_senders": ["..."]}` skips matching senders before any
  body fetch. Fill `scripts/mail-live-verification-template.md` after each
  bounded live run (counts only — never credentials or message content).

One collection of up to 20 matching projects:

```bash
python3 scripts/freelancer_scout.py --query 'python django' --pages 1
```

Poll every 30 minutes (the default) until interrupted with Ctrl-C:

```bash
python3 scripts/freelancer_scout.py --query 'python django' \
  --iterations 0
```

Override the interval in seconds when needed: `--interval 1800`.

Use `--iterations N` for a bounded run, `--limit` (1–100) and `--pages`
(1–100) to bound each collection, and `--min-budget` / `--max-budget` for
Freelancer's average-price filters. `--data-dir` overrides the default data
root `${FUSION_CONSOLE_DIR:-~/.fusion/fusion-console}/business-team/scout`.
The optional keychain lookup falls back to anonymous public access; set
`FREELANCER_KEYCHAIN_REQUIRED=1` to fail instead when no environment or
keychain token is available.

Outputs are `raw/*.json` (unmodified successful API envelopes),
`leads.jsonl` (one record per distinct project ID), `latest.json` (latest
snapshot), `state.json` (seen IDs), and `scout.log` (operational events).
Email adds `raw/email/*.eml` (accepted original messages), `email_leads.jsonl`,
`email_latest.json`, and `email_state.json`. `unified_leads.jsonl` merges API
and email observations by numeric Freelancer project ID while preserving both
raw sources; email-only messages retain stable Message-ID or UID-based keys.
`email_state.json` records scanned and rejected UIDs plus bounded-scan
truncation under the current UIDVALIDITY. Individual files are replaced
atomically with mode `0600`; grouped writes restore previous outputs and remove
new raw evidence after a handled write exception, but process-crash-atomic
multi-file generation switching is not implemented. The collector itself does
no scoring, pricing, bidding, or team creation.

### Business workbench

Open **Agents → Teams → freelancer-business**, or the Dashboard's **Business**
tab (independent mount; no Team switcher). The workbench shows the six-role
flow as clickable statistic cards: **Lead → Scout → Analyst → Bidder → Builder
→ Acceptor**. Each card shows the count of leads currently in that stage and
the count that have completed it (funnel semantics: Scout = ingested but not
yet analyzed, Analyst = analyzed without quote, Bidder = quote drafted,
Builder = building/builder done, Acceptor = accepted or delivery
verification awaiting operator verification; awarded leads remain in the Bid
card until Builder starts). Clicking a card swaps
the lower grid to a two-column layout: a filtered queue on the left and the
selected lead's requirement detail (sanitized evidence + provenance) on the
right. The selected queue row keeps an indigo outline and a 3px left accent
bar, including dark mode. Queue rows and the detail pane label the official
platform independently of the acquisition evidence: both `freelancer:` and
`freelancer_email:` identities display **Freelancer**. Unknown namespaces are
preserved rather than silently labeled Freelancer; adding an official platform
still requires its own evidence adapter and validation.
`GET /api/team/business?team=freelancer-business` reads only the local
`unified_leads.jsonl` plus analysis/quote artifacts; it does not invoke the
collector, access the mailbox or Freelancer, query the team daemon, or execute
business work. Numeric `freelancer:<project_id>` and email-only
`freelancer_email:<lead_id>` identities remain distinct. The lead list is
paginated: `offset` (default 0) and `limit` (default 100, max 500) select the
page, the response echoes `offset`/`limit`/`truncated`, and the workbench
shows a pager so every valid lead is reachable, not only the first 100. Role
and card counts always cover the full evidence set regardless of the page.
Empty, partial, offline, and truncated evidence is labeled rather
than replaced with samples.

### Sales Copilot panel

With the domain-factory integration enabled, the workbench detail pane shows
a **Sales Copilot** panel for the selected lead: the client conversation
thread, capability-driven reply drafts (draft → operator edit → Mark Sent),
pitch refine, the requote flow, and outcome recording — plus a **Quote
learning** panel with calibration state and rollback. The panel is a thin
proxy over the daemon's `sales.*` JSON-RPC surface (`/api/team/business/sales/*`);
reads degrade to an offline note, mutations fail visible, and the panel hides
entirely without the integration. Boundaries: the panel makes no Freelancer
writes and has no upstream send path — Mark Sent is an operator attestation
only, and real bids still go through the explicit G1 confirm checkbox.

### Analyst via fusion-gateway

Selecting leads and clicking **Run Analyst** advances them from Scout to
Analyst by writing `business-team/analysis/<basename>.json` artifacts. The
Analyst calls fusion-gateway's OpenAI-compatible `POST /v1/chat/completions`
endpoint with a strict-JSON system prompt; it never calls upstream model
providers directly. Model selection reuses the console's existing provider
configuration: add a `[business]` block to `~/.fusion/fusion-console/config.json`:

```json
"business": {
  "provider_id": "gateway-1794539036",
  "model": "glm-5.3-flash"
}
```

`provider_id` must match a configured provider (`providers[].id`). If `model`
is omitted the matching provider's default model is used; if `provider_id` is
omitted the first enabled gateway provider is used; if no gateway provider
exists the first enabled provider's default is used. The gateway URL and API
key come from the console's existing `gateway-key` keychain entry (or
`FUSION_CONSOLE_APIKEY_GATEWAY_KEY` env) and the matching provider's
`base_url`. Each analysis artifact carries `analyst_mode: "llm"` and
`analyst_model` so the Dashboard can display what produced it. On LLM error
the script falls back to deterministic rules and records `llm_error` in the
artifact's `reasons`.

Analysis is local-only: artifacts land under the console data dir. No team
task is dispatched, no bid is placed, no employer is contacted.

### Bidder (local draft only)

The Analyst also returns a `quote_suggestion` block (`amount`, `currency`,
`duration_days`, `pitch`, `rationale`) inside each analysis artifact. The
Bidder form is pre-filled from that suggestion; the reviewer only edits what
they disagree with and supplies an approver name. Submitting the form writes
the (possibly edited) draft to `business-team/quotes/<basename>.json`. Drafts
are local files; nothing is submitted to Freelancer until the explicit bid
approval gate below.

### Reviewer actions (Reject / Rework / History)

The Lead Detail pane exposes reviewer-only actions on top of the existing
Approve flow:

- **Approve** — existing; moves `analyzed` → `quote_drafted` via the Bidder
  form.
- **Reject** — terminal. Available from `analyzed` or `quote_drafted`.
  Writes `business-team/rejected/<cid>.json` (a fast tombstone) and archives
  any live analysis/quote to
  `business-team/history/<cid>/vNNN/{analysis.json,quote.json,reject.json}`.
  Rejected leads never re-enter Analyst or Bidder: the advance endpoint
  answers **HTTP 409** and the read model projects them under the dedicated
  **Rejected** card. The "all" filter excludes them; the Rejected filter
  isolates them.
- **Rework** — only from `quote_drafted`. Archives the current
  analysis+quote into the next `vNNN/` directory together with a
  `rework.json` audit, deletes the live artifacts, and returns the lead to
  `scouted`. Use this when the analyst should re-run with different inputs;
  an `analyzed`-but-not-quoted lead is redone by simply running Analyst
  again (which also archives the previous analysis before overwriting).
- **History** — expandable per-lead version list, newest-first. Each entry
  shows whether that version carries analysis and/or quote, plus any
  `rework.json` / `reject.json` audit (reason, actor, timestamp).

State machine:

```
scouted ──Run Analyst──> analyzed ──Approve──> quote_drafted
   ▲                       │                      │
   │                       │                      │
   │                    Reject                 Reject
   │                       │                      │
   │                       ▼                      ▼
   │                    rejected              rejected
   │                   (terminal)            (terminal)
   │                                              │
   └────────────── Rework ────────────────────────┘
                  (only from quote_drafted)
```

Filesystem layout under `${FUSION_CONSOLE_DIR}/business-team/`:

```
scout/unified_leads.jsonl         # Scout collector output (read model input)
analysis/<basename>.json          # live Analyst artifacts (one per lead)
quotes/<basename>.json            # live Bidder drafts
history/<cid>/v001/analysis.json  # archived analysis (per version)
history/<cid>/v001/quote.json     # archived quote (when present)
history/<cid>/v001/rework.json    # rework audit (when triggered)
history/<cid>/v001/reject.json    # reject audit (when triggered)
history/<cid>/v002/...            # later versions
rejected/<cid>.json               # fast tombstone for the rejected filter
```

`<cid>` is the canonical id with `:` replaced by `_` (e.g.
`freelancer:40877696` → `freelancer_40877696`). Versions use zero-padded
three-digit numbering (`v001`, `v002`, …); a byte-identical re-archive
reuses the latest version rather than writing a new one.

All reviewer actions are local-only. Reject and Rework never dispatch Team
tasks, never contact Freelancer or any employer, never move money, and never
touch the mailbox.

### End-to-end freelancer pipeline (bid → build → deliver)

Beyond quote drafting, the workbench supports an approved lead through local
build, acceptance, and a delivery-notification attempt. It does not establish
formal delivery, upload, client acceptance, or payment. Every external write
requires an explicit per-project human action and a valid execution lease;
nothing bids, messages, or delivers on a schedule. A valid lease preserves the
existing award-to-Builder automatic execution path.

State machine (post-bid stages are tracked in the project work directory's
`project.json`, which overrides the legacy artifact derivation):

```
quote_drafted ──approved bid──> bid_submitted ──manual award check──> awarded
    ▲                                                                     │
    │                                                                     ▼
 rejected                                              building ──> builder_done
 (terminal)                                                            │
     ▲                                    ┌──────rework────────────────┤
     │                                     ▼                            ▼
  builder rework                      building                acceptor pass ──> accepted
                                                          (acceptor fail stays builder_done)
                                                                             │
                                     closed <──close── delivery_verification <──notification
```

`SendMessage` is notification evidence only. P0 does not have a trusted path
that proves artifact upload or formal submission, so local historical
`delivered` records without independent formal evidence resolve to
`delivery_verification`; no local declaration can promote them. Employer-
accepted close is unavailable without verified formal evidence. Manual close
is an explicitly labeled local disposition, not proof of client acceptance.

Project work directories live under
`${FUSION_CONSOLE_DIR:-~/.fusion/fusion-console}/projects/`, one directory per
lead named `freelancer_<id>_<slug>` (email leads:
`freelancer_email_<safe>_<slug>`), with role subdirectories
`scout/ analyst/ bidder/ bid/ award/ builder/ acceptor/ delivery/`, a
`project.json` stage record, and an append-only `events.jsonl` audit (secret
keys such as tokens/passwords/cookies are redacted on write). Legacy
`business-team/analysis|quotes|history` artifacts migrate into the project
directory on first touch and remain readable in place.

Pipeline stages and their routes (all `POST`, auth-wrapped):

- **Bid** (`/api/team/business/bid`) — from `quote_drafted`, requires
  `approved: true` plus approver name, amount, duration, pitch in the request;
  the UI adds a confirmation checkbox on top. Calls Freelancer
  `POST /api/projects/0.1/bids/` through `internal/server/freelancerapi`; the
  receipt lands in `bid/receipt.json`, the stage becomes `bid_submitted` only
  after a positive official Bid ID and receipt persistence. Final preflight
  rereads the project, currency, profile skills, and ownership. INR, unknown
  currencies, deleted/closed projects, and read failures block submission. A
  transport failure never implies success. Email-only leads cannot be bid on
  (no project id).
  An unknown post-dispatch outcome persists `manual_verify` and blocks a second
  submission, including after restart. Only the official read-only award check
  with a matching positive Bid ID can reconcile it; an absent remote record
  does not prove non-submission. Pre-dispatch crash residue becomes
  `aborted_preflight`, which requires a fresh explicit approval.
- **Award check** (`/api/team/business/bid/award-check`) — available manually
  and through the 120-minute Watcher for already-submitted bids. The read-only
  `GET /api/projects/0.1/bids/{id}/` response decides the
  transition: the stage moves to `awarded` only when Freelancer itself reports
  `awarded`; the API receipt is kept under `award/`.
- **Builder** (`/api/team/business/builder/run`) — runs the console-managed
  `fusion-code` CLI agent (adapter `s.agents["fusion-code"]`) in a fresh
  `builder/vNNN/` work directory, seeded with the requirement, analysis, and
  quote. The run is complete only when `deliverables.json` exists, declaring
  the produced files plus English and Chinese summaries
  (`summary.en.md` / `summary.zh.md` — every role document ships in both
  languages). Agent stdout/stderr is captured to `run.log`. `/builder/rework`
  returns a `builder_done` project to `building` with a recorded reason.
- **Acceptor** (`/api/team/business/acceptor/run`) — runs
  `scripts/freelancer_acceptor.py` against the latest builder version: checks
  `deliverables.json` parses, every declared file exists and is non-empty, and
  both summaries are present; without `--light` it also fails on `FATAL` lines
  in `run.log`, requires an `acceptance.json` evidence map (each quoted
  criterion bound to a produced file), and compiles every declared
  `.py`/`.js` (plus `go build` when a `go.mod` exists) — an empty-shell
  deliverable cannot pass on structure alone. Reports land in
  `acceptor/vNNN/report.json` + `report.en.md` + `report.zh.md`; a fail keeps
  the stage at `builder_done`.
- **Independent audit** — an acceptor pass chains a second agent from a
  different adapter family (claude/codex/opencode; the builder's own
  fusion-code family can never audit itself) that semantically reviews the
  builder output against the requirement, quote scope, and acceptance
  evidence. A fail keeps `builder_done` with findings surfaced; a pass
  promotes to `accepted`. `POST /api/team/business/audit/run` re-runs the
  leg alone (and can pull an accepted project back for rework on fail).
  Reports land in `auditor/vNNN/audit.json` + `audit.md`. Delivery build and
  confirm hard-gate on the latest audit verdict (`audit_required` /
  `audit_failed`), so nothing ships without an independent pass.
- **Delivery notification** — `/api/team/business/delivery/build` zips the
  latest builder version into `delivery/vNNN/package.zip` (local only).
  `/api/team/business/delivery/confirm` requires `confirmed: true` plus a
  message, then sends a notification through Freelancer
  `POST /api/projects/0.1/messages/`. Success enters
  `delivery_verification`, never `delivered`; unknown outcomes block resend.
  Facts separately record `message_sent`, `artifact_uploaded`,
  `delivery_submitted`, `client_accepted`, and `payment_confirmed`.
- **Close** (`/api/team/business/close`) — from delivery verification with
  independent formal evidence for `employer_accepted`, or `manual` with a
  reason for local disposition only. P0 supplies no trusted formal-evidence
  write path. `closed` is terminal.

The Freelancer OAuth token resolves from `FREELANCER_OAUTH_TOKEN`, then the
macOS Keychain service `freelancer` / account `oauth`; it is
never logged, persisted, or echoed in errors. Payments, employer negotiation
beyond bid + delivery messages, and mailbox mutations remain out of scope: the
adapter implements exactly `SubmitBid`, `BidStatus`, and `SendMessage`.

Bid submission follows the official docs (`usecasesBidOnProject`): a JSON
`POST /api/projects/0.1/bids/` body of `project_id`, `bidder_id` (resolved via
`GET /api/users/0.1/self/`, cached on the client), `amount`, `period`,
`milestone_percentage`, and `description`. `milestone_percentage` is required
upstream; the console form defaults it to 50 and the server falls back to 50
for legacy payloads. The earlier form-encoded `bid_amount` variant is rejected
405 by the API.

### Execution ownership

Protected Builder/profile/bid/delivery/team mutations require a valid
`freelancer_account` ownership lease. Missing, corrupt, expired, rolled-back,
mismatched, revoked, draining, unowned, and quarantined records fail closed at
entry and immediately before the effect. Read-only collection, local analysis,
and local drafting do not require a lease. The default lease is seven days;
`business-owner status` reports renewal warnings within 48 and 24 hours.

Production activation is a separate operator action; the Watcher never claims
ownership automatically. Example only (not run by the P0 verification):

```bash
./bin/fusion-console business-owner claim \
  --data-dir ~/.fusion/fusion-console \
  --resource-type freelancer_account \
  --resource-key freelancer:authenticated-user \
  --owner <operator-id> --epoch 1 --activate
```

Use `business-owner status|renew|revoke` for lifecycle management. Protected
account effects serialize across projects with an in-process mutex and sidecar
file lock. A valid lease preserves award-to-Builder execution; ownership is
not a manual-only switch. See
[ownership operations](docs/auto-business-v2.2/p0-execution-ownership.md) and
[local P0 acceptance](docs/auto-business-v2.2/p0-acceptance.md).

### Pilot journal and import (V2.2.1)

The pilot journal (`<data-dir>/business-team/pilot/<tenant_id>/events.jsonl`)
is the append-only local record of commercial facts: acquisition, P1A
admission verdicts, G1/G2 decisions, and later operations and payments.
Event IDs are stable per source + fact; every append is fsynced. A malformed
or torn line is quarantined (never deleted) and the read cursor does not
advance past it. P1A/P1B admission only classifies and creates review
candidates — neither phase ever calls `run.dispatch` or starts a Builder
enforced by tests, including with cowork dispatch enabled. Award evidence
creates a delivery-intent candidate only after every outstanding review item
for the opportunity has resolved; the award notification itself is never a
delivery.

`scripts/pilot_import.py` reconciles journal totals (events / minutes /
per-currency amounts) against operator-supplied expected totals, dedupes
across API/email by stable event ID, merges canonical opportunities, and
pauses (exit 2) when the same event ID reappears with different content. The
legacy journal is made read-only only after an exact totals match. Run:

```bash
python3 scripts/pilot_import.py --journal <events.jsonl> \
  --checkpoint <checkpoint.json> --expected <expected.json> [--apply]
```

### Commercial workbench API (V2.2.1)

`/api/business/*` is an authenticated thin proxy to the domain-factory commercial
RPC plane (policy view via `policy.authorize`, intent create/transition,
operation reserve/preflight/dispatch/manual-handoff/reconcile, compliance
scan/approve/recheck, ownership, ledger, reports). The console stores no
commercial state of its own: daemon results pass through unchanged (typed
`conflict` / `manual_verify` / review states and evidence references stay on
the wire). Reads degrade to `{"source":"offline"}` on transport failure and
never invent facts; mutations always fail visible with the daemon message
(502), never an offline or demo envelope. Every request must carry the
console's configured `tenant_id` (`domain_factory.tenant_id`, default `default`) —
mismatches are rejected locally with 403 and never proxied; platform
`upwork` is rejected locally with 400. Legacy business routes keep working
unchanged until per-resource cutover.

### Production verification workbench (V2.2.1)

The Dashboard business tab renders a production verification panel next to the
commercial workbench. It is a view over the G3 (build → acceptance → delivery)
binding state machine: `web/src/business/production.ts` tracks the
sowHash/buildId/verificationHash/artifactHash quad plus separate
acceptance-pass and delivery-ready facts, and the panel shows executor
support badges (`unsupportedExecutor`, `ownershipMissing`); per-operation
receipts (artifact upload / formal submit / delivery notify) are recorded
independently in the binding state machine. Delivery is gated (`deliveryAllowed`): a dispute freezes
delivery into reconciliation read-only, and G3 approval invalidates when any
bound byte hash changes. `recordVerification` requires rerun evidence — a
pass without evidence is rejected as self-attestation. The panel only
presents daemon-verbatim lookups; it never claims acceptance, payment, or
income from fixtures or tests.

### Cutover runbook (V2.2.1)

`scripts/business_cutover.py` is the per-resource ownership cutover
controller behind
[docs/auto-business-v2.2.1-cutover-runbook.md](docs/auto-business-v2.2.1-cutover-runbook.md):
it issues a cutover manifest only when all eight gates are present with
sha256-hex-valid declaration and database hashes, claims the authority
register refusing stale owners or epoch regressions, supports a read-only
shadow comparison (ordering documented in the runbook), and refuses global
rollback of shared resources (per-resource rollback restores legacy
read-only ownership; exact count/minutes/currency reconciliation of journal
migration is denied on any mismatch). Fault-injection rehearsal
covers interrupted migration, duplicate schedulers, partial new state, and
late legacy runs.

### P4 acceptance harness (V2.2.1)

[docs/auto-business-v2.2.1-p4-acceptance.md](docs/auto-business-v2.2.1-p4-acceptance.md)
documents the bounded local P4 run: a loopback-only fixture site
(`fusion-osagent/tests/p4_fixture_site.py`, per-run isolation marker,
independent operation receipts, upload requires a live selection receipt)
drives the lease-gated execution chain in `fusion-osagent/os_agent/p4_acceptance.py`
— policy check → operation preflight → worker gates (lease/epoch/origin) →
select → upload → submit → notify → acceptance → payment, plus fault
injections (revoke-before-click, lease expiry, worker crash, duplicate
click, forbidden origin, downstream unavailable). Recovery semantics:
crashed workers quarantine until an operator review confirms the drain;
revoked commands never execute after the revoke lands. Local/test only —
no real platform is ever contacted.

### Local six-role bootstrap

`scripts/freelancer_business_team.py` is a separate local-only bootstrap. Its
default is a dry run. `--apply --roles-only` creates and verifies the ordered
Lead, Scout, Analyst, Bidder, Builder, and Acceptor role agents; `--apply`
reuses exact matching roles before registering `freelancer-business`. Each role
contract includes inputs, deliverables, completion criteria, handoffs, rework,
version linkage, least-privilege tools, and forbidden actions. Registration
starts no Lead, dispatches no tasks, and grants no authority to bid, accept a
contract, contact an employer, pay, or deliver externally.

```bash
python3 scripts/freelancer_business_team.py
python3 scripts/freelancer_business_team.py --apply --roles-only
python3 scripts/freelancer_business_team.py --apply
```

On 2026-12-22, all six roles were created and read back before the team was
registered. After agent-studio UDS recovery, authenticated `teams.status`
returned the six members, lifecycle `ACTIVE`, and an empty task queue. A
read-only Playwright run against an isolated temporary Console instance also
rendered all six member names, zero tasks, zero running tasks, and
`lead_status.running=false`; no execution control was clicked and no production
Console credential was changed. `ACTIVE` means registered configuration, not
running work.

Runtime uses copied `TeamMember` contracts: member context, role, tools,
permissions, budgets, and turn limits supply the execution prompt and
`SubagentSpec`. `metadata.role_agent_ids` is informational only; agent-studio
does not resolve those IDs when running a member. Source inspection verified
this binding without executing a member. No workflow execution, bid, employer
contact, payment, external delivery, scheduler, or continuous business loop is
implemented.

Run the tests with:

```bash
python3 -m unittest discover -s scripts -p 'test_*.py'
```

## Configuration reference

**Files.** Data directory `~/.fusion/fusion-console/` (override with
`FUSION_CONSOLE_DIR`): `config.json` (users, model sources, agents,
orchestration — never key material), `console.db` (SQLite), `log/`.

**Environment variables**

| Variable | Purpose |
|---|---|
| `FUSION_CONSOLE_DIR` | Data directory |
| `FUSION_CONSOLE_ADMIN_PASSWORD` | Initial `admin` password, read on the very first start only |
| `FUSION_CONSOLE_APIKEY_<KEY_ID>` | API key for a keychain id (uppercase; e.g. `..._GATEWAY_KEY`) — for headless hosts without a keychain |
| `FUSION_HARNESS_SOCKET` | shared fusion-harness service UDS socket (default `$FUSION_HOME/run/harness.sock`) |
| `FUSION_STUDIO_SOCKET` | agent-studio daemon socket (default `/tmp/fusion-studio.sock`) |
| `FUSION_DOMAIN_FACTORY_SOCKET` | domain-factory daemon UDS socket (default `~/.fusion/domain-factory/domain-factory.sock`) |
| `FUSION_BUSINESS_CONFIG_ROOT` | domain-factory config tree root (default `<domain-factory data dir>/config`) — must match the daemon's `--config-root` flag, or gate artifact resolution reads the wrong tree and fails visible |
| `FUSION_BUSINESS_DIR` | domain-factory data dir (default `~/.fusion/business`) — must match the daemon's `--dir` flag (owns the leads tree and the socket) |
| `FUSION_CODE_DOWNLOAD_URL` | Alternate download source for the fusion-code installer |

**Ports** (all bound to `127.0.0.1`)

| Port | Service |
|---|---|
| 11480 | fusion-console |
| 11432 | fusion-gateway |
| 11434 | fusion-mlx (optional) |
| 11436 | fusion-rag (optional) |
| 11441 / 11482 | fusion-code API / web (optional) |

**Command line.** `fusion-console` starts the server and opens the browser
with a one-time sign-in link; use `-open=false` on headless hosts.
`fusion-console tooladmit -socket <path> -timeout <seconds>` is the
managed-run PreToolUse hook (reads the tool-call JSON on stdin, exits 0
allow / 2 deny); it is generated into run settings, not invoked by hand.

**Feature flags** (`config.json` `features`, all default off): `cowork_dispatch`
routes chat/team execution to fusion-cowork (needs explicit
`cowork.chat_workflow_id` / `cowork.team_session_workflow_id`), and
`managed_agent` gates dispatched claude-family runs through the harness
`tool_admit` hook.

**Auto-start.** launchd (macOS), systemd (Linux) and Task Scheduler
(Windows) recipes are in [deploy/README.md](deploy/README.md).

## Adding models to fusion-gateway by hand

`scripts/gateway-config.yaml` enables `fusion-mlx` without starting it. Load `glm-5` separately or change the supply and alias to match your local model. Check `/health` for `model_loaded: true` and the expected model in `loaded_models`, then `/readyz` for `mode: full`. HTTP 200 alone can mean degraded service.

The wizard and the Gateway page cover the common case. For anything else,
edit the gateway's `config.yaml` (next to the gateway binary) and restart it.

```yaml
backends:                        # where models actually run
  deepseek:
    type: deepseek               # or openai-compatible, anthropic, zhipu, dashscope, …
    base_url: https://api.deepseek.com   # without /v1 — the gateway appends it
    api_key: sk-...              # the real vendor key lives here, never in the console
    enabled: true

models:
  supply:                        # model id -> backends (list = failover order)
    deepseek-chat: [deepseek]

routing:
  cloud_models: [deepseek-chat]  # allowlist of cloud model ids (wildcards like claude-* work)
  fallback:
    enabled: true
    cloud_default: deepseek-chat # unknown cloud model ids land here
```

Check what the console will see:

```bash
curl -s http://127.0.0.1:11432/v1/models -H "Authorization: Bearer <gateway-key>" | grep '"id"'
```

## Build and develop

```bash
make web      # build the SPA (bun) into internal/server/webdist (go:embed)
make build    # bin/fusion-console for this machine
make cross    # darwin / linux / windows, amd64 + arm64
make test     # go test ./... -count=1
make vet fmt
./scripts/package.sh vX.Y.Z   # release bundles, including the matching fusion-gateway
```

`internal/server/webdist` is committed build output: run `make web` before
`go build`, or the binary serves stale UI.

The five-core integration check boots isolated cowork and agent-studio
instances (both from trunk) and a console test instance on dedicated ports:

```bash
./scripts/e2e5.sh             # mock LLM; no GPU required
E2E5_PROVIDER_BASE_URL=http://127.0.0.1:11432/v1 \
E2E5_PROVIDER_API_KEY=<gateway-client-key> \
E2E5_PROVIDER_MODEL=<loaded-or-loadable-model> \
./scripts/e2e5.sh             # real gateway + MLX chat acceptance
```

The real-provider mode requires all three environment variables and verifies
an assistant text delta, the done frame, and the persisted assistant message.
The cowork and agent-studio sources are refreshed from their `origin/main`;
set `E2E5_COWORK_REVISION` or `E2E5_STUDIO_SRC` only for a pinned revision or
an existing studio checkout. The test leaves the running services and their
data alone; temporary test data is removed on success.

```
cmd/console/        entry point (server, `tooladmit` subcommand)
internal/server/    HTTP routes, SSE, cowork/team/pipeline proxies, embedded SPA
internal/chat/      model sources: OpenAI-compatible, Anthropic-compatible, gateway
internal/agent/     agent CLI adapters, subprocess lifecycle, managed-run gating
internal/harness/   shared fusion-harness service client (UDS JSON-RPC)
internal/config/    config.json and OS keychain
internal/auth/      bcrypt login, cookie sessions
internal/store/     SQLite (conversations, messages)
web/                React + Tailwind source
deploy/             launchd / systemd units, remote access guides, relay script
docs/               start guide, design notes
```

## Security model

- The server binds `127.0.0.1:11480`. Nothing is exposed to the internet;
  never use `tailscale funnel` or port forwarding for it.
- Login is required for every request, including inside the tailnet.
  Passwords are bcrypt hashes in `config.json`.
- **Change the factory password** before any remote use: generate a hash
  with `htpasswd -bnBC 10 "" 'new-password' | tr -d ':\n'`, put it in the
  `password_hash` of the `admin` entry in `config.json`, restart. Add more
  users the same way.
- API keys live in the OS keychain (Keychain / DPAPI / libsecret) or
  `FUSION_CONSOLE_APIKEY_*`, never in config files.
- Agents run in their declared workspaces with budget caps; keep the
  approval mode on *confirm* if you dispatch from a phone.

## Troubleshooting

| Symptom | Fix |
|---|---|
| Forgot the console password | Write a new hash into `config.json` (see Security model) and restart; or delete `config.json` to reset to the factory admin (this also resets other settings) |
| Wizard: creating the API key fails | The gateway admin password was changed — save the new admin credentials in the wizard's help section, then retry |
| `401 auth_error` from the gateway | Wrong or deleted gateway key — recreate it from the avatar menu |
| `model not allowed` / model missing | The model id is not in the gateway, or misspelled; ids must match the vendor's exactly |
| Backend added but its models never appear | Wrong base URL (do not include `/v1`), wrong key, or the vendor is unreachable from this machine |
| Agent greyed out | CLI not on PATH; install it or set an absolute `command` in `config.json` |
| Agent exits immediately | Wrong work dir, or the CLI needs its own login on this machine |
| Worker starts in a strange `～/…` directory | A Chinese IME turned `~` into full-width `～`; paste absolute paths |
| Worker stalls with no output | Headless runs cannot answer prompts; use `permission_mode: bypassPermissions` for unattended workers and rely on the budget cap |
| Copy button does nothing on the phone | The page is served over plain HTTP; use `tailscale serve --bg 11480` (HTTPS) as in the remote access guide |

## Scope

Deliberately out of scope: multi-level DAG orchestration and issue queues
(those are fusion-cowork and fusion-agent-studio; the console proxies runs
and teams), an interactive PTY terminal (planned for v2), public internet
exposure, SSO and cloud sync.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
