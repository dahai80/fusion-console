# fusion-console

[English](README.md) | [中文](README_CN.md) · [Start guide](docs/START_GUIDE.md) · [Phone access](deploy/TAILSCALE_QUICKSTART.md) · [Releases](https://github.com/dahai80/fusion-console/releases)

A browser console for coding agents, shipped as one Go binary. Run it on any
office machine (macOS, Ubuntu, Windows), open it from a desktop browser or your
phone, chat with cloud or local LLMs, and let the chat model hand real coding
work to the agent CLIs installed on that machine — Claude Code, Codex,
OpenCode, fusion-code.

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
- [Pipeline page (factory-ai integration)](#pipeline-page-factory-ai-integration)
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
- **Dashboard** — dispatch queue, running tasks, worker availability, an
  execution timeline, and token usage for chat and each worker
  (today / 7 days / 30 days / all time, calendar, chart or table view).
- **Pipeline** — delivery-pipeline board backed by the local factory-ai daemon,
  always visible in the top bar;
  see [Pipeline page (factory-ai integration)](#pipeline-page-factory-ai-integration).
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

**Teams.** Team state lives in fusion-agent-studio; the console never
stores or garbage-collects it. `POST /api/team/send` delivers a message
into the team mailbox and, when `cowork.team_session_workflow_id` is set,
dispatches execution to the cowork `team_session` workflow — delivery
always stands, even if the execution dispatch fails (the error is surfaced
in the response).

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

## Pipeline page (factory-ai integration)

The **Pipeline** tab is a thin console proxy to the local factory-ai control
plane (the business delivery pipeline daemon, M0 baseline + M1 delivery
loop; the daemon lives at
[github.com/dahai80/factory-ai](https://github.com/dahai80/factory-ai) and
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
pip install fusion-factory-ai        # wheels bundle the Go binary + sidecar (0.1.3+)
brew install dahai80/fusion-mlx/factory-ai
# or build from a workspace checkout: cd factory-ai && go build ./cmd/factory-ai
```

First start seeds default config templates into `~/.fusion/factory-ai/config`
(data dir override: `FUSION_FACTORY_AI_DIR`). The full wire contract (36
JSON-RPC methods, framing and error semantics) is documented in the
factory-ai repository's README — the console side (`pipelineclient.go`,
`pipelinehandlers.go`) is reviewable against it without any private repo.

| Console route | factory-ai RPC | Purpose |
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
(newest run per stage). This requires a factory-ai daemon at M1 level
(`2eb37ca` or later, i.e. release v0.1.2+): `run.list` and the enriched
`outbound.list` rows are part of the
mandatory state aggregation, so an older daemon fails the state route (502)
instead of degrading.

**Access and setup.** Pipeline is invite-only. Open the invite link
(`/?pipeline_invite=<code>`) or paste the code on the locked page; the console
verifies the Ed25519 signature offline and stores it as `factory_ai.invite`.
Owners mint codes with `go run ./cmd/pipeline-invite -role admin|member -days <n>`
(signing seed from `FUSION_PIPELINE_INVITE_KEY`). An admin code also opens the
Settings → 邀请 tab, where that console mints, copies and removes member codes;
a member code unlocks Pipeline only. After unlocking, a
three-step wizard installs the pinned factory-ai engine (checksum-verified
release download, pip fallback), starts the control plane and agent-studio
(using the first enabled local gateway provider as the model), registers the
role team, lets you edit roles (executor, model family, privacy, tier, budget,
concurrency, timeout, permissions, tools, context) and finishes with the
intake channels. A background supervisor restarts the daemon / agent-studio
if they die. No manual `config.json` edit is needed.

The socket path resolves in this order: `FUSION_FACTORY_AI_SOCKET` environment
variable, then `socket_path` from the config, then the default
`~/.fusion/factory-ai/factory-ai.sock`.

**Degraded mode.** When the daemon is unreachable, `GET /api/pipeline/state`
returns `{"source":"offline"}` and the page falls back to the built-in demo
data with an offline (离线) badge — the GUI never breaks. A 示例数据 banner
marks every source, probe result and task on the page as sample data, the
readiness/probe alerts in the header are hidden, and the per-item 重新检测
(re-check) button is disabled until the daemon answers.

**Daemon lifecycle.** The 启动 / 停止 buttons spawn / stop the managed
factory-ai binary, falling back to `factory_ai.start_script` (default:
`DefaultFactoryAIStartScriptPath` in `internal/server/pipelinedaemon.go`)
with `start` / `stop` for checkout installs. A missing engine and script returns 412 naming the path and the
config key; a failing script returns 502 with its last output line in the
error text.

**Boundaries (M1).** The sources panel is read-only until M2 (no runtime
source registration yet); outbound is draft-only — the daemon renders `.eml`
files + delivery rows, never sends (real send is the M2 channel-bridge);
review runs stay record-only (gates consume review verdicts); task documents
render as declared outputs from `pipeline.yaml` (dispatch write-back lands
in the project `docs/` tree, not in an artifact-list RPC).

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
| `FUSION_FACTORY_AI_SOCKET` | factory-ai daemon UDS socket (default `~/.fusion/factory-ai/factory-ai.sock`) |
| `FUSION_BUSINESS_CONFIG_ROOT` | factory-ai config tree root (default `<factory-ai data dir>/config`) — must match the daemon's `--config-root` flag, or gate artifact resolution reads the wrong tree and fails visible |
| `FUSION_BUSINESS_DIR` | factory-ai data dir (default `~/.fusion/business`) — must match the daemon's `--dir` flag (owns the leads tree and the socket) |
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
