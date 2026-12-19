# fusion-console

[English](README.md) | [中文](README_CN.md) · [启动指南](docs/START_GUIDE_CN.md) · [手机远程访问](deploy/TAILSCALE_QUICKSTART_CN.md) · [下载](https://github.com/dahai80/fusion-console/releases)

一个给编程 Agent 用的浏览器控制台，整个就是一个 Go 二进制。装在办公室任意一台机器上（macOS、Ubuntu、Windows），电脑浏览器或手机都能打开：和云端或本地大模型聊天，并让对话模型把真正的写代码工作交给这台机器上装好的 Agent 命令行——Claude Code、Codex、OpenCode、fusion-code。

- **一个文件，不用装运行时。** 服务端和网页都打包在里面；数据就是一个 SQLite 文件加一个 JSON 配置。
- **会派活的对话。** 开启 cowork 派工（v1.6）后，对话轮次可以把任务交给 fusion-cowork 编排器：它跑工作流、在人工闸门等你批准，并把运行过程流回对话。
- **真 Agent，真仓库。** Worker 是本机的 Agent 命令行，绑定一个目录、一个 git worktree 或一个 GitHub 仓库，各有预算上限。
- **一个网关，一本账。** 各家模型的 key 放在随包附带的 [fusion-gateway](https://github.com/dahai80/fusion-gateway) 里；console 只在系统钥匙串里存一把网关 key。对话和每个 Worker 的 Token 用量都在同一个看板上，数据来自 harness 用量账本。
- **默认私有。** 只监听 `127.0.0.1`。远程使用走 Tailscale（可选自建中继），登录始终开启。

## 目录

- [整体结构](#整体结构)
- [快速开始](#快速开始)
- [首次运行向导](#首次运行向导)
- [日常使用](#日常使用)
- [用手机远程访问](#用手机远程访问)
- [编排详解](#编排详解)
- [Pipeline 页（factory-ai 集成）](#pipeline-页factory-ai-集成)
- [配置参考](#配置参考)
- [手动给 fusion-gateway 加模型](#手动给-fusion-gateway-加模型)
- [构建与开发](#构建与开发)
- [安全模型](#安全模型)
- [排错](#排错)
- [不做什么](#不做什么)

## 整体结构

```
 浏览器（电脑 / 手机）
        │  远程：tailscale serve 提供的 HTTPS；本机：http://127.0.0.1:11480
        ▼
 fusion-console :11480 ──────────────► fusion-gateway :11432 ──► 云端模型（DeepSeek、通义、
   对话 · 运行 · 看板                     一把 key、一本账           Kimi、Claude、OpenRouter…）
   SQLite + config.json                                       └─► 本地引擎（fusion-mlx…）
        │
        └─ 在各自的工作区里拉起 Agent 命令行（Worker）
             claude · codex · opencode · fusion-code
```

可选组件都是点了才装：fusion-rag（知识库）、fusion-code、fusion-mlx（Apple Silicon 本地模型）、fusion-agent-studio（团队）。

## 快速开始

### 方式一：下载发布包（推荐）

到 [Releases](https://github.com/dahai80/fusion-console/releases/latest) 下载对应的包：

| 机器 | 文件 |
|---|---|
| macOS（Apple Silicon 或 Intel） | `fusion-console-<版本>-darwin-universal.dmg` |
| macOS 压缩包 | `fusion-console-<版本>-darwin-arm64.tar.gz` / `-darwin-amd64.tar.gz` |
| Linux x86_64 / arm64 | `fusion-console-<版本>-linux-amd64.tar.gz` / `-linux-arm64.tar.gz` |
| Windows x64 | `fusion-console-<版本>-windows-amd64.zip` |

每个包里有 `fusion-console`、配套的 `fusion-gateway`、开箱即用的网关 `config.yaml` 和启动脚本。

```bash
# macOS / Linux：解压后在包目录里
./startup.sh          # 启动网关和 console，并打开已登录的浏览器
# Windows：双击 startup.cmd
```

浏览器会直接进入新手引导，大约五分钟就能开始对话。

### 方式二：从源码构建

需要 Go 1.26+ 和 [Bun](https://bun.sh)。

```bash
git clone https://github.com/dahai80/fusion-console && cd fusion-console
make web && make build           # 前端构建到 internal/server/webdist，二进制在 bin/
./scripts/start.sh start --open  # 或者直接 ./bin/fusion-console
```

源码构建不带 `fusion-gateway`：向导里可以一键下载；或者运行 `./scripts/package.sh` 打出和发布包一样的目录。

### 登录

打开 `http://127.0.0.1:11480`，用 `admin` / `fusion-admin-2026` 登录（出厂密码；在本机打开时登录框会自动填好）。想一开始就用自己的密码，首次启动前设置 `FUSION_CONSOLE_ADMIN_PASSWORD`。开放远程访问之前一定要改掉出厂密码，见[安全模型](#安全模型)。

## 首次运行向导

还没配置任何模型时向导会自动打开；之后随时可以从右上角头像菜单进入，菜单里同时显示配置进度。每一步都读取实时状态，重新打开时已完成的会直接打勾，并跳到第一个没完成的步骤。

| 步骤 | 做什么 |
|---|---|
| 1. 启动网关 | 启动（或安装）随包附带的 fusion-gateway，一键给 console 创建网关 API key。key 存进系统钥匙串，并自动添加网关这个模型来源 |
| 2. 接入模型 | 选厂商（DeepSeek、通义/百炼、Kimi、智谱、MiniMax、OpenRouter、Anthropic，或任意 OpenAI 兼容地址），粘贴 API key 和模型名。常见厂商会自动填好 Base URL |
| 3. 试一次 | 发一句很短的测试。模型回答了，就说明网关、key、模型整条链都通 |
| 4. Worker（可选） | 选派工审批方式，查看本机检测到哪些 Agent 命令行，添加 Worker |

最后点 **开始对话**。

## 日常使用

顶栏共五个页面：**Work · Agents · Dashboard · Pipeline · Setup**。`Cmd/Ctrl+K`
打开命令面板，可跳转到任意页面、会话、进行中的派工或待审批闸门。全局快捷键：
`g` 后接 `w`/`a`/`d`/`p`/`s` 切换页面，`n` 新建会话。

- **Work**：流式输出；在顶部为每个会话切换模型；支持附件，支持的浏览器上可以语音输入。
- **`@Worker`**：点名某个 Worker，任务立刻在后台交给它。任务需要已有仓库时勾选 **Requires Git repository**。
- **Cowork 运行**：开启 cowork 派工后，对话轮次会把 cowork 运行流式展示在会话里：实时状态、产物条，以及运行停在人工闸门时的审批卡片。
- **任务栏**：运行中和排队的派工及其阶段；手机上可以收成一个状态气泡。
- **周报**：任意日期范围内每个 Worker 的派工数、结果、Token、花费和任务标题，可只选指定的 Worker。同一数据也开放为 `GET /api/report/weekly?start=YYYY-MM-DD&end=YYYY-MM-DD&worker=<名称>`。日期按 console 所在机器的时区算自然日；从任务栏移除的派工仍计入周报；Token 和花费取记在每个 Worker 名下的用量，因此也包含前台派工。
- **Agents**：检测到的命令行、Worker 列表和团队实时看板（Workers / Teams 两个内页）整合在一个页面，页头显示今日聚合花费。**Skills → Market** 浏览 [fusion-skills](https://github.com/dahai80/fusion-skills) 目录，技能一键装进 `~/.claude/skills/`（有固定安装包的按 sha256 校验，仓库内技能按固定提交拉取）；软链接的技能不会被替换，本地同名技能确认后才覆盖。
- **Dashboard**：派工队列、进行中的任务、Worker 可用情况、执行时间线，以及对话和每个 Worker 的 Token 用量（今日 / 近 7 天 / 近 30 天 / 全部，日历、柱状或表格视图）。
- **Pipeline**：由本地 factory-ai 守护进程支撑的交付流水线看板，顶栏常驻显示，见 [Pipeline 页（factory-ai 集成）](#pipeline-页factory-ai-集成)。闸门审批列表支持键盘操作：`j`/`k` 移动选择，`Enter` 打开，`a` 通过，`r` 驳回。
- **Setup**：配置集中在一个页面：**Gateway**（网关状态、key、云端后端）、**Models**（模型来源，也可添加不经网关的 OpenAI / Anthropic 兼容地址）、**Knowledge Base**（一键安装 fusion-rag，之后对话里多出 `kb_search` / `kb_ask` 工具）、**Code**（fusion-code 命令行设置）。
- **更新（macOS）**：主题切换旁的更新按钮安装新版本，见 [deploy/README.md](deploy/README.md#macos-user-installation-with-updates)。

## 用手机远程访问

fusion-console 从不开放公网端口。在办公室外使用：

1. 办公室机器和手机都装 Tailscale，登录同一个账号。
2. 在 tailnet 内发布 console：`tailscale serve --bg 11480`。
3. 手机打开 `https://<机器名>.<tailnet>.ts.net` 并登录。

手机在运营商 NAT 后面打不通洞时，流量会走中继。Tailscale 官方共享中继从大陆访问常常很慢，所以指南里也写了怎么用一个脚本 [`deploy/tailscale/setup-derp.sh`](deploy/tailscale/setup-derp.sh) 在一台香港小 VPS 上自建中继（DERP）。

第一次配置看小白版：**[deploy/TAILSCALE_QUICKSTART_CN.md](deploy/TAILSCALE_QUICKSTART_CN.md)**；完整步骤：**[deploy/TAILSCALE_CN.md](deploy/TAILSCALE_CN.md)**。

## 编排详解

v1.6 把编排从 console 移出：对话就是纯粹的模型对话；运行、HITL 审批和团队执行归 [fusion-cowork](../fusion-cowork)；团队和 Worker 状态归 [fusion-agent-studio](../fusion-agent-studio)；预算闸门和权威用量账本归共享的 [fusion-harness](../fusion-harness) 服务；所有推理都走 fusion-gateway :11432。

**对话派工（opt-in）。** `config.json` 里打开 `features.cowork_dispatch` 并显式配置 `cowork.chat_workflow_id`（必须是上游真实模板 id：内置模板或 `~/.fusion-cowork/templates/` 下的 JSON 文件）后，对话轮次通过 cowork web 平面（`cowork.web_url`，默认 `http://127.0.0.1:11461`）派发 cowork 运行。运行状态通过 cowork SSE 流回对话；上游每次重连都会先推一份新快照，断线自动自愈。运行条会显示每个 cowork 运行状态的人话标签（排队中、运行中、等待人工审批、已成功、已成功（有降级）、已失败、已取消、审批超时、已拒绝）。上游守护进程暂未提供工作流运行的审批决定接口：待审批列表返回空，决定调用返回 `502`，等上游补齐后自动可用。cowork 路由全部 fail visible：守护进程挂了就报错，绝不用假数据顶上。

**Worker。** 每个 Worker = 一个 Agent 命令行 + 一个工作区，三种模式：

| 模式 | 行为 |
|---|---|
| `standalone` | 每个 Worker 一个固定目录，跨任务共用 |
| `worktree` | 每次派工从白名单里的本地仓库新建一个 detached `git worktree` |
| `github` | 绑定仓库地址：首次派工 clone，之后 fetch 并 fast-forward；有未提交改动或本地领先提交时只报告，不覆盖 |

Worker 和仓库绑定：派给不属于它的仓库会被拒绝。每个 Worker 可以指定模型来源和模型（console 从钥匙串取 key 注入环境变量），默认把笔记记在 `NOTES.md`（也可以用 fusion-memory 或关闭）。

**托管 CLI 运行（opt-in）。** `features.managed_agent` 打开后，每个派出的 claude 系运行都被门控：console 为每次运行生成一个 `--settings` 文件，其中的兜底 `PreToolUse` 钩子调用 `fusion-console tooladmit`，向 harness 服务发起 `tool_admit`——退出码 0 放行、2 拒绝，其他任何情况一律拒绝（fail-closed）。等待审批会长轮询到 60 秒截止，然后拒绝。绕过类参数（`--dangerously-skip-permissions`、`--yolo`）直接拒收，权限模式钉死为 `default`，子进程是进程组长，取消或超时会整组清杀。

**护栏与预算。** 每个 Worker 可单独停用，各有预算上限；后台任务共用一个有界的执行池（默认同时 4 个），单次最长 48 小时。v1.6 起 pre-LLM/post-LLM 预算拦截归 fusion-gateway；console 从 harness 账本读报表。任务缺少前置条件时可以用最终回复 `{"status":"blocked","reason":"…"}` 上报，派工卡片显示 **blocked**，不会误报成功。

**用量与成本报表。** Dashboard、成本报表和 Worker 花费读的是 harness 服务 UDS（`FUSION_HARNESS_SOCKET`，其次 `$FUSION_HOME/run/harness.sock`）上的原始用量行，按查看者时区聚合。harness 服务不可达时，页面显示离线徽标而不是数字——绝不把零当成真实值展示。

**产物（Artifacts）。** 上传的附件直接流入 cowork 的 Core Artifact Blob Store，console 只保留 `artifact_id` 引用——本机不留副本。读取按段遍历 blob，大产物不会整块进内存。回复上的产物条显示该运行产出的产物（名字和大小）。

**团队。** 团队状态在 fusion-agent-studio；console 既不存储也不回收。`POST /api/team/send` 把消息投进团队信箱，并在 `cowork.team_session_workflow_id` 已配置时把执行派给 cowork 的 `team_session` 工作流——投递永远成立，即使执行派发失败（错误在响应体里可见）。

**记账。** 对话轮次记为 `chat:<来源>`，派出的任务记为 `agent:<名字>`，都记在 harness 账本。失败按 MAST 分类打标（`fc1_brief`、`fc2_handoff`、`fc3_tool`），可在 Dashboard → Failures 导出 JSONL。

**工作项归因（RFC-012 stage 1b）。** 同一对话+Worker+任务的重试共享一个工作项 id（`WI-<n>`，一件一账；resolved 只计一次）。后台任务及其自动续跑轮次在走强制的 gateway/anthropic 通道时，console 会给每一条模型请求打上 `X-Fusion-Work-Item` / `X-Fusion-Attempt-Id` / `X-Fusion-Correlation-Id` 头（区分 `brain` / `worker` 角色；claude 读 `ANTHROPIC_CUSTOM_HEADERS`，fusion-code 读 `FUSION_CUSTOM_HEADERS`）。任务账单里的父任务总量按网关**唯一请求**求和——从不叠加 console 侧的聚合值——并按角色拆分、按尝试列出。网关侧要求：`correlation.enabled: true`，且把 console 使用的 key 列入 `correlation.trusted_task_keys`（不可信 key 的任务头会被忽略，对应用量保持未归因）。关联存储关闭或不可达时，账单会注明，console 侧数字单独成立；无法关联的用量不做估值补齐。

## Pipeline 页（factory-ai 集成）

**Pipeline** 标签页是本地 factory-ai 控制面（业务交付流水线守护进程，M0 基座 + M1 交付闭环，守护进程现位于公开仓库 [github.com/dahai80/factory-ai](https://github.com/dahai80/factory-ai)）的薄代理。console 不保存任何流水线状态：每个请求都以 JSON-RPC 2.0 经守护进程的 Unix domain socket 转发，并适配成页面需要的 `PipelineConfig` 形状，看板上呈现的就是真实的线索、闸门和项目。

**安装守护进程。** 解锁后三步向导会自动安装固定版本引擎（见下方「开通」）。手动等价命令：

```bash
pip install fusion-factory-ai        # wheel 内置 Go 二进制 + sidecar（0.1.3+）
brew install dahai80/fusion-mlx/factory-ai
# 或从工作区 checkout 构建：cd factory-ai && go build ./cmd/factory-ai
```

首次启动会在 `~/.fusion/factory-ai/config` 播种默认配置模板（数据目录可用 `FUSION_FACTORY_AI_DIR` 覆盖）。完整线协议（36 个 JSON-RPC 方法、帧格式与错误语义）记录在 factory-ai 仓库的 README 中——console 侧（`pipelineclient.go`、`pipelinehandlers.go`）可直接对着它评审，不依赖任何私有仓库。

| Console 路由 | factory-ai RPC | 用途 |
|---|---|---|
| `GET /api/pipeline/state` | `config.get` + `readiness.status` + `lead.list` + `project.list` + `audit.query` + `run.list` | 看板聚合快照 |
| `POST /api/pipeline/lead` | `lead.create` | 线索登记（含文本附件） |
| `POST /api/pipeline/lead/{id}/op` | `project.create` | 立项 |
| `POST /api/pipeline/task/{id}/gate` | `approval.request` → `approval.decide` → `project.transition` | 闸门批准 / 打回 |
| `POST /api/pipeline/task/{id}/run` | `run.dispatch` | 异步派发一个阶段运行（派工） |
| `POST /api/pipeline/project/{id}/outbound` | `outbound.send` | 为阶段产物渲染邮件草稿 |
| `POST /api/pipeline/project/{id}/accept` | `outbound.accept` | 记录客户验收（G5b） |
| `GET /api/pipeline/project/{id}/audit` | `audit.query` | 项目事件轨迹（任务详情栏） |

**派工、外发与验收（M1）。** 每个阶段行在「推进」旁新增「派工」按钮（点击
先确认）—— 运行在守护进程内无头执行（异步 `run.dispatch`，console 只轮询
状态），阶段下方展示最近一次运行的状态行（status + token 消耗）。S5 上，
「出库草稿」依据 `delivery-package.md` 渲染邮件草稿（仅草稿 —— 不发送
任何内容，M1 不接 SMTP），「确认验收」记录客户验收。状态快照现在包含
`runs: {<stage>: {status, tokens_spent, error, summary}}`（每阶段最新一次
运行）。这要求 factory-ai 守护进程达到 M2 定稿水平（factory-ai 仓库
`2eb37ca` 及之后，即 v0.1.2+）：`run.list` 与 `outbound.list` 的富化行
已是状态聚合的必选 RPC，旧守护进程会让
state 路由直接失败（502），而不是降级。

**开通。** Pipeline 邀请制开放：打开邀请链接（`/?pipeline_invite=<邀请码>`）或在锁定页粘贴邀请码，console 离线校验 Ed25519 签名后存为 `factory_ai.invite`。发邀请：`go run ./cmd/pipeline-invite -role admin|member -days <天数>`（签名种子取自 `FUSION_PIPELINE_INVITE_KEY`）。超级邀请码（admin）开通后，设置里多一个「邀请」页，可生成、复制、删除普通邀请码；普通邀请码（member）只开通 Pipeline。解锁后三步向导自动安装固定版本的 factory-ai 引擎（发布包校验 sha256，失败回退 pip）、启动控制面和 agent-studio（模型取第一个启用的本机网关）、注册角色团队，并可编辑角色（执行器、模型族、隐私、档位、预算、并发、超时、权限、工具、上下文）；后台守护定时自愈。无需手改 `config.json`，下面的配置段仅供手动部署参考。

```json
"factory_ai": { "enabled": true, "socket_path": "~/.fusion/factory-ai/factory-ai.sock" }
```

socket 路径按以下顺序解析：环境变量 `FUSION_FACTORY_AI_SOCKET` → 配置里的 `socket_path` → 默认 `~/.fusion/factory-ai/factory-ai.sock`。

**降级模式。** 守护进程不可达时，`GET /api/pipeline/state` 返回 `{"source":"offline"}`，页面回退到内置演示数据并显示「离线」徽标——界面不会坏。页面顶部的「示例数据」横幅说明需求源、探针结果和任务都是演示；页头的就绪 / 探针告警隐藏，各准备项的「重新检测」按钮在守护进程连上前不可用。

**守护进程启停。** 「启动」/「停止 daemon」按钮以 `start` / `stop` 调用 `factory_ai.start_script`（默认值见 `internal/server/pipelinedaemon.go` 的 `DefaultFactoryAIStartScriptPath`）。脚本不存在返回 412，错误里写明路径和配置项；脚本失败返回 502，错误里带脚本输出的最后一行。

**边界（M1）。** 来源面板只读，M2 才开放运行时注册；外发仅草稿 —— 守护
进程只渲染 `.eml` 文件 + delivery 行，不发送任何内容（真实发送在 M2 通道
桥）；评审运行仍为仅记录（门禁消费评审结论）；任务文档仍按 `pipeline.yaml`
声明的产物展示（派发回写落在项目 `docs/` 树中，没有产物列表 RPC）。

## 配置参考

**文件。** 数据目录 `~/.fusion/fusion-console/`（用 `FUSION_CONSOLE_DIR` 改）：`config.json`（用户、模型来源、Agent、编排设置，不含任何 key）、`console.db`（SQLite）、`log/`。

**环境变量**

| 变量 | 用途 |
|---|---|
| `FUSION_CONSOLE_DIR` | 数据目录 |
| `FUSION_CONSOLE_ADMIN_PASSWORD` | `admin` 的初始密码，只在第一次启动时读取 |
| `FUSION_CONSOLE_APIKEY_<KEY_ID>` | 某个钥匙串 id 对应的 key（大写，非字母数字换成 `_`，如 `..._GATEWAY_KEY`），给没有钥匙串的无界面主机用 |
| `FUSION_HARNESS_SOCKET` | 共享 fusion-harness 服务 UDS socket（默认 `$FUSION_HOME/run/harness.sock`） |
| `FUSION_STUDIO_SOCKET` | agent-studio 守护进程 socket（默认 `/tmp/fusion-studio.sock`） |
| `FUSION_FACTORY_AI_SOCKET` | factory-ai 守护进程 UDS socket（默认 `~/.fusion/factory-ai/factory-ai.sock`） |
| `FUSION_BUSINESS_CONFIG_ROOT` | factory-ai 配置树根目录（默认 `<factory-ai 数据目录>/config`）——必须与守护进程 `--config-root` 一致，否则闸门产物解析会读错目录并直接报错 |
| `FUSION_BUSINESS_DIR` | factory-ai 数据目录（默认 `~/.fusion/factory-ai`）——必须与守护进程 `--dir` 一致（leads 树与 socket 所在目录） |
| `FUSION_CODE_DOWNLOAD_URL` | fusion-code 安装器的备用下载地址 |

**端口**（全部只绑定 `127.0.0.1`）

| 端口 | 服务 |
|---|---|
| 11480 | fusion-console |
| 11432 | fusion-gateway |
| 11434 | fusion-mlx（可选） |
| 11436 | fusion-rag（可选） |
| 11441 / 11482 | fusion-code API / 网页（可选） |

**命令行。** `fusion-console` 启动服务，并用一次性登录链接打开浏览器；无界面主机加 `-open=false`。`fusion-console tooladmit -socket <路径> -timeout <秒>` 是托管运行的 PreToolUse 钩子（从 stdin 读工具调用 JSON，退出码 0 放行 / 2 拒绝）；由运行设置自动生成，不需要手动调用。

**特性开关**（`config.json` 的 `features`，默认全关）：`cowork_dispatch` 把对话/团队执行路由给 fusion-cowork（需要显式配置 `cowork.chat_workflow_id` / `cowork.team_session_workflow_id`）；`managed_agent` 让派出的 claude 系运行经过 harness `tool_admit` 钩子门控。

**开机自启。** launchd（macOS）、systemd（Linux）、任务计划程序（Windows）的做法见 [deploy/README.md](deploy/README.md)。

## 手动给 fusion-gateway 加模型

向导和 Gateway 页覆盖了常见情况。其他情况编辑网关的 `config.yaml`（在网关二进制旁边），然后重启网关。

```yaml
backends:                        # 模型实际在哪里跑
  deepseek:
    type: deepseek               # 或 openai-compatible、anthropic、zhipu、dashscope…
    base_url: https://api.deepseek.com   # 不要带 /v1，网关会自己补
    api_key: sk-...              # 真正的厂商 key 只放在这里，不进 console
    enabled: true

models:
  supply:                        # 模型名 -> 后端（列表顺序即故障转移顺序）
    deepseek-chat: [deepseek]

routing:
  cloud_models: [deepseek-chat]  # 云端模型白名单（支持 claude-* 这类通配）
  fallback:
    enabled: true
    cloud_default: deepseek-chat # 请求了未知云端模型时落到这里
```

看 console 能看到哪些模型：

```bash
curl -s http://127.0.0.1:11432/v1/models -H "Authorization: Bearer <网关key>" | grep '"id"'
```

## 构建与开发

```bash
make web      # 用 bun 构建前端到 internal/server/webdist（go:embed）
make build    # 本机的 bin/fusion-console
make cross    # darwin / linux / windows，amd64 + arm64
make test     # go test ./... -count=1
make vet fmt
./scripts/package.sh vX.Y.Z   # 打发布包，带上配套的 fusion-gateway
```

`internal/server/webdist` 是提交进仓库的构建产物：`go build` 之前先 `make web`，否则二进制里是旧界面。

五核集成测试会启动隔离的 cowork、agent-studio（均使用主干代码）和 console 测试实例，使用专用测试端口：

```bash
./scripts/e2e5.sh             # mock 模型，不需要 GPU
E2E5_PROVIDER_BASE_URL=http://127.0.0.1:11432/v1 \
E2E5_PROVIDER_API_KEY=<网关客户端key> \
E2E5_PROVIDER_MODEL=<已加载或可加载的模型> \
./scripts/e2e5.sh             # 真实 gateway + MLX 对话验收
```

真实模型模式必须同时提供三个环境变量，并验证助手消息流式增量、done 帧和持久化的助手消息。cowork、agent-studio 默认刷新各自的 `origin/main`；仅在固定版本验证时设置 `E2E5_COWORK_REVISION` 或 `E2E5_STUDIO_SRC`。测试不修改运行中服务及其数据，成功后清理临时测试数据。

```
cmd/console/        入口（服务、tooladmit 子命令）
internal/server/    HTTP 路由、SSE、编排、派工、内嵌前端
internal/chat/      模型来源：OpenAI 兼容、Anthropic 兼容、网关
internal/agent/     Agent 命令行适配和子进程生命周期
internal/harness/   fusion-harness sidecar 客户端
internal/config/    config.json 与系统钥匙串
internal/auth/      bcrypt 登录、cookie 会话
internal/store/     SQLite（会话、消息、成本）
sidecar/            harnessd.py
web/                React + Tailwind 源码
deploy/             launchd / systemd 配置、远程访问指南、中继脚本
docs/               启动指南、设计笔记
```

## 安全模型

- 服务只绑定 `127.0.0.1:11480`，不对公网暴露；不要对它用 `tailscale funnel` 或端口转发。
- 每个请求都要登录，tailnet 内也一样。密码以 bcrypt 哈希存在 `config.json`。
- 远程使用前**改掉出厂密码**：`htpasswd -bnBC 10 "" '新密码' | tr -d ':\n'` 生成哈希，填进 `config.json` 里 `admin` 的 `password_hash`，重启。加用户同理。
- API key 只在系统钥匙串（Keychain / DPAPI / libsecret）或 `FUSION_CONSOLE_APIKEY_*` 里，从不写进配置文件。
- Agent 只在声明的工作区里运行，有预算上限；从手机派工时建议保持“每次派工先问我”。

## 排错

| 现象 | 处理 |
|---|---|
| 忘了 console 密码 | 按安全模型一节生成新哈希写进 `config.json` 并重启；或删掉 `config.json` 恢复出厂 admin（其他设置也会一起清空） |
| 向导里创建 API key 失败 | 网关管理员密码被改过：在向导的帮助区保存新的管理员账号密码后重试 |
| 网关返回 `401 auth_error` | 网关 key 错了或被删了，从头像菜单重新创建 |
| `model not allowed` / 找不到模型 | 网关里没有这个模型，或名字拼错；必须和厂商文档完全一致 |
| 后端加上了但模型一直不出现 | Base URL 不对（不要带 `/v1`）、key 不对，或这台机器访问不到厂商 |
| Agent 灰显 | 命令行不在 PATH 里；安装它，或在 `config.json` 里把 `command` 写成绝对路径 |
| Agent 一启动就退出 | 工作目录不对，或这个命令行需要先在本机登录 |
| Worker 跑到奇怪的 `～/…` 目录 | 中文输入法把 `~` 变成了全角 `～`；工作目录请粘贴绝对路径 |
| Worker 卡住没输出 | 无人值守时没人回答确认提示；给这类 Worker 用 `permission_mode: bypassPermissions`，靠预算上限兜底 |
| 手机上复制按钮没反应 | 页面走的是普通 HTTP；按远程访问指南用 `tailscale serve --bg 11480`（HTTPS） |

## 不做什么

刻意不做：多层 DAG 编排和 issue 队列（那是 fusion-cowork 和 fusion-agent-studio 的事，console 只代理运行和团队）、交互式 PTY 终端（v2 再评估）、公网暴露、SSO 和云同步。

## 许可

Apache License 2.0，见 [LICENSE](LICENSE)。
