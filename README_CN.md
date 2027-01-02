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
- [Pipeline 页（domain-factory 集成）](#pipeline-页domain-factory-集成)
- [Freelancer 线索 Scout](#freelancer-线索-scout)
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
- **Dashboard**：Overview 保留原有派工、Worker 和 Token 用量视图；**Projects** 增加只读的 domain-factory 开放项目卡片，展示阶段进度和已记录模型成本，已关闭、归档、驳回及未知状态项目不展示。进行中项目的已批准报价和订单数量等待 domain-factory#19 提供读取接口，绝不使用仅适用于归档项目的复盘数据代替。已收收入和其他成本尚无权威来源，因此收入、其他成本、利润和利润率显示未知，绝不把缺失值当零；**Teams** 增加只读任务进度、成员累计 Token 消耗和近期运行活动；**Failures** 保留 MAST 失败日志。
- **Pipeline**：由本地 domain-factory 守护进程支撑的交付流水线看板，顶栏常驻显示，见 [Pipeline 页（domain-factory 集成）](#pipeline-页domain-factory-集成)。闸门审批列表支持键盘操作：`j`/`k` 移动选择，`Enter` 打开，`a` 通过，`r` 驳回。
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

**本地执行归属。** 每个 Console 服务实例内，交互轮次、后台派发、构建和审计共用一个进程宿主。相同执行键仍在运行时，宿主拒绝再次启动。取消只是停止请求；宿主等适配器事件流关闭后才释放占用。派发超时或报错时可先返回，宿主继续接收剩余事件；返回不表示进程已退出。每个服务实例最多同时处理四个后台派发，包括准备中、执行中和仍在接收剩余事件的派发。名额用尽时，排队任务到达这项检查就会失败，不会准备工作区或启动引擎。派发仍在接收剩余事件时，本地更新程序不能重启 Console。若适配器报告启动成功却未返回事件流，或事件流一直不关闭，该派发会持续占用名额并阻止更新。人工干预前须先核对原进程。

交互键由会话 ID 和已校验的轮次 ID（客户端关联值，缺失或无效时由服务端生成）组成。派发键使用独立命名空间，有持久化记录时使用其行号。不同请求仍可并行。这不提供持久化请求去重、工作区锁或额外权限。重启或响应丢失后，须先核对原执行再决定是否重试。

v1.6 把编排从 console 移出：对话就是纯粹的模型对话；运行、HITL 审批和团队执行归 [fusion-cowork](../fusion-cowork)；团队和 Worker 状态归 [fusion-agent-studio](../fusion-agent-studio)；预算闸门和权威用量账本归共享的 [fusion-harness](../fusion-harness) 服务；所有推理都走 fusion-gateway :11432。

**对话派工（opt-in）。** `config.json` 里打开 `features.cowork_dispatch` 并显式配置 `cowork.chat_workflow_id`（必须是上游真实模板 id：内置模板或 `~/.fusion-cowork/templates/` 下的 JSON 文件）后，对话轮次通过 cowork web 平面（`cowork.web_url`，默认 `http://127.0.0.1:11461`）派发 cowork 运行。运行状态通过 cowork SSE 流回对话；上游每次重连都会先推一份新快照，断线自动自愈。运行条会显示每个 cowork 运行状态的人话标签（排队中、运行中、等待人工审批、已成功、已成功（有降级）、已失败、已取消、审批超时、已拒绝）。上游守护进程暂未提供工作流运行的审批决定接口：待审批列表返回空，决定调用返回 `502`，等上游补齐后自动可用。cowork 路由全部 fail visible：守护进程挂了就报错，绝不用假数据顶上。

**Worker。** 每个 Worker = 一个 Agent 命令行 + 一个工作区，三种模式：

| 模式 | 行为 |
|---|---|
| `standalone` | 每个 Worker 一个固定目录，跨任务共用 |
| `worktree` | 每次派工从白名单里的本地仓库新建一个 detached `git worktree` |
| `github` | 绑定仓库地址：首次派工 clone，之后 fetch 并 fast-forward；有未提交改动或本地领先提交时只报告，不覆盖 |

Worker 和仓库绑定：派给不属于它的仓库会被拒绝。每个 Worker 可以指定模型来源和模型（console 从钥匙串取 key 注入环境变量），默认把笔记记在 `NOTES.md`（也可以用 fusion-memory 或关闭）。

**托管本地工作树。** 启用 `features.managed_agent` 后，后台 `worktree` 派发要求 Worker 绑定可信的本地仓库，且 `orchestrator.repos` 白名单不能为空。Console 在任务入队时固定提交，后续分支移动不改变基线。Worker 在独立的分离头工作树中启动，不带入源仓库的暂存、未暂存或未跟踪改动。锁定的工作树保留在 `<Console 配置目录>/managed-worktrees/run-<记录 ID>-<随机值>/checkout`，失败时也不删除。同级 `owner` 文件记录运行 ID 和基线提交。不会自动清理或扩大工件访问权限。

保留目录必须位于源仓库之外。固定修订的 Worker 进程不继承 `GIT_*` 环境变量。直接发起托管后台任务时，若指定或要求仓库，必须匹配已配置的 Worker。直接重试可以使用绑定到所请求仓库的匿名 GitHub 或 standalone Worker，不放宽下述 MCP 规则。

托管 MCP 派发请明确指定 Worker 名称。若只提供 CLI 和仓库，必须精确匹配唯一已启用的本地工作树绑定，不再根据旧路径或远程别名推断。非托管个人任务仍沿用原有的未提交快照行为。关联工作树共享 Git 元数据，只能使用可信的本地 Git 配置，不能代替文件系统沙箱或写集授权。

**托管 CLI 运行（opt-in）。** `features.managed_agent` 打开后，每个派出的 claude 系运行都被门控：console 为每次运行生成一个 `--settings` 文件，其中的兜底 `PreToolUse` 钩子调用 `fusion-console tooladmit`，向 harness 服务发起 `tool_admit`——退出码 0 放行、2 拒绝，其他任何情况一律拒绝（fail-closed）。等待审批会长轮询到 60 秒截止，然后拒绝。绕过类参数（`--dangerously-skip-permissions`、`--yolo`）直接拒收，权限模式钉死为 `default`，子进程是进程组长，取消或超时会整组清杀。

**护栏与预算。** 每个 Worker 可单独停用，各有预算上限；后台任务共用一个有界的执行池（默认同时 4 个），单次最长 48 小时。v1.6 起 pre-LLM/post-LLM 预算拦截归 fusion-gateway；console 从 harness 账本读报表。任务缺少前置条件时可以用最终回复 `{"status":"blocked","reason":"…"}` 上报，派工卡片显示 **blocked**，不会误报成功。

**用量与成本报表。** Dashboard、成本报表和 Worker 花费读的是 harness 服务 UDS（`FUSION_HARNESS_SOCKET`，其次 `$FUSION_HOME/run/harness.sock`）上的原始用量行，按查看者时区聚合。harness 服务不可达时，页面显示离线徽标而不是数字——绝不把零当成真实值展示。

**产物（Artifacts）。** 上传的附件直接流入 cowork 的 Core Artifact Blob Store，console 只保留 `artifact_id` 引用——本机不留副本。读取按段遍历 blob，大产物不会整块进内存。回复上的产物条显示该运行产出的产物（名字和大小）。

**团队。** 团队定义、任务看板、运行历史和 Token 账本都在 fusion-agent-studio；console 既不存储也不回收。`GET /api/team/operations` 是只读聚合接口：提供任务进度、运行活动、来自 `teams.spend` 的成员累计消耗，以及单独展示的最新一次运行用量（绝不累加进累计消耗）；部分上游读取失败会明确显示。成员可通过 `GET/PUT /api/team/display-names` 设置仅属于 console 的显示别名，键为不可变的 `(team, member)` ID 对；写入前校验当前团队名单，空别名删除覆盖值。别名不会重命名上游成员，也不改变任务分派、信箱、运行历史或预算使用的内部身份。`POST /api/team/send` 把消息投进团队信箱，并在 `cowork.team_session_workflow_id` 已配置时把执行派给 cowork 的 `team_session` 工作流——投递永远成立，即使执行派发失败（错误在响应体里可见）。

**Agent 运行。** `POST /api/agent/run` 的交互请求和后台请求都必须使用当前登录用户自己的对话。对话不存在或不属于当前用户时，服务端在启动作业前返回 `404`。

**Fusion Code 运行结果。** 使用 `claude-stream-json` 时，仅有部分回复和退出码 0 不算成功。Console 要求恰好一个 `result` 事件，且 `subtype` 为 `success`、`is_error` 为 `false`、`result` 为字符串（允许空串），随后进程正常退出。结果缺失、格式错误或重复均判为失败。协议允许空白结果，但派发时会标记为 `blocked`，不会把进度文本当成交付内容。失败时仍可显示部分回复，但不能将其写入 Worker 记忆。尝试记录保留失败前已收到的用量，不替代 Gateway 计费。交互运行时，如果 CLI 提供会话 ID，用量事件会携带该 ID。即使进度事件被截断，重连快照也会保留最终用量。即使已验证的回复为空，重启后对话所有者仍可从已保存的助手消息元数据读取会话 ID 和已收到的用量。读取历史不会恢复运行。

`GET /api/workers/status` 在 Fusion Code 的 `adapter_capabilities` 中区分 CLI `--resume` 与不支持的 ACP `session/load`。CLI 标志仅表示已检测到命令且适配器支持该参数，不代表已验证本机版本支持、会话可恢复或已获恢复授权。

**记账。** 对话轮次记为 `chat:<来源>`，派出的任务记为 `agent:<名字>`，都记在 harness 账本。失败按 MAST 分类打标（`fc1_brief`、`fc2_handoff`、`fc3_tool`），可在 Dashboard → Failures 导出 JSONL。

**工作项归因（RFC-012 stage 1b）。** 同一对话+Worker+任务的重试共享一个工作项 id（`WI-<n>`，一件一账；resolved 只计一次）。后台任务及其自动续跑轮次在走强制的 gateway/anthropic 通道时，console 会给每一条模型请求打上 `X-Fusion-Work-Item` / `X-Fusion-Attempt-Id` / `X-Fusion-Correlation-Id` 头（区分 `brain` / `worker` 角色；claude 读 `ANTHROPIC_CUSTOM_HEADERS`，fusion-code 读 `FUSION_CUSTOM_HEADERS`）。任务账单里的父任务总量按网关**唯一请求**求和——从不叠加 console 侧的聚合值——并按角色拆分、按尝试列出。网关侧要求：`correlation.enabled: true`，且把 console 使用的 key 列入 `correlation.trusted_task_keys`（不可信 key 的任务头会被忽略，对应用量保持未归因）。关联存储关闭或不可达时，账单会注明，console 侧数字单独成立；无法关联的用量不做估值补齐。

## Pipeline 页（domain-factory 集成）

**Pipeline** 标签页是本地 domain-factory 控制面（业务交付流水线守护进程，M0 基座 + M1 交付闭环，守护进程现位于公开仓库 [github.com/dahai80/domain-factory](https://github.com/dahai80/domain-factory)）的薄代理。console 不保存任何流水线状态：每个请求都以 JSON-RPC 2.0 经守护进程的 Unix domain socket 转发，并适配成页面需要的 `PipelineConfig` 形状，看板上呈现的就是真实的线索、闸门和项目。

**安装守护进程。** 解锁后三步向导会自动安装固定版本引擎（见下方「开通」）。手动等价命令：

```bash
pip install fusion-domain-factory        # wheel 内置 Go 二进制 + sidecar（0.1.3+）
brew install dahai80/fusion-mlx/domain-factory
# 或从工作区 checkout 构建：cd domain-factory && go build ./cmd/domain-factory
```

首次启动会在 `~/.fusion/domain-factory/config` 播种默认配置模板（数据目录可用 `FUSION_DOMAIN_FACTORY_DIR` 覆盖）。完整线协议（36 个 JSON-RPC 方法、帧格式与错误语义）记录在 domain-factory 仓库的 README 中——console 侧（`pipelineclient.go`、`pipelinehandlers.go`）可直接对着它评审，不依赖任何私有仓库。

| Console 路由 | domain-factory RPC | 用途 |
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
运行）。这要求 domain-factory 守护进程达到 M2 定稿水平（domain-factory 仓库
`2eb37ca` 及之后，即 v0.1.2+）：`run.list` 与 `outbound.list` 的富化行
已是状态聚合的必选 RPC，旧守护进程会让
state 路由直接失败（502），而不是降级。

**开通。** Pipeline 邀请制开放：打开邀请链接（`/?pipeline_invite=<邀请码>`）或在锁定页粘贴邀请码，console 离线校验 Ed25519 签名后存为 `domain_factory.invite`。发邀请：`go run ./cmd/pipeline-invite -role admin|member -days <天数>`（签名种子取自 `FUSION_PIPELINE_INVITE_KEY`）。超级邀请码（admin）开通后，设置里多一个「邀请」页，可生成、复制、删除普通邀请码；普通邀请码（member）只开通 Pipeline。解锁后三步向导自动安装固定版本的 domain-factory 引擎（发布包校验 sha256，失败回退 pip）、启动控制面和 agent-studio（模型取第一个启用的本机网关）、注册角色团队，并可编辑角色（执行器、模型族、隐私、档位、预算、并发、超时、权限、工具、上下文）；后台守护定时自愈。无需手改 `config.json`，下面的配置段仅供手动部署参考。

```json
"domain_factory": { "enabled": true, "socket_path": "~/.fusion/domain-factory/domain-factory.sock" }
```

socket 路径按以下顺序解析：环境变量 `FUSION_DOMAIN_FACTORY_SOCKET` → 配置里的 `socket_path` → 默认 `~/.fusion/domain-factory/domain-factory.sock`。

**降级模式。** 守护进程不可达时，`GET /api/pipeline/state` 返回 `{"source":"offline"}`，页面回退到内置演示数据并显示「离线」徽标——界面不会坏。页面顶部的「示例数据」横幅说明需求源、探针结果和任务都是演示；页头的就绪 / 探针告警隐藏，各准备项的「重新检测」按钮在守护进程连上前不可用。

**守护进程启停。** 「启动」/「停止 daemon」按钮以 `start` / `stop` 调用 `domain_factory.start_script`（默认值见 `internal/server/pipelinedaemon.go` 的 `DefaultDomainFactoryStartScriptPath`）。脚本不存在返回 412，错误里写明路径和配置项；脚本失败返回 502，错误里带脚本输出的最后一行。

**边界（M1）。** 来源面板只读，M2 才开放运行时注册；外发仅草稿 —— 守护
进程只渲染 `.eml` 文件 + delivery 行，不发送任何内容（真实发送在 M2 通道
桥）；评审运行仍为仅记录（门禁消费评审结论）；任务文档仍按 `pipeline.yaml`
声明的产物展示（派发回写落在项目 `docs/` 树中，没有产物列表 RPC）。

## Freelancer 线索 Scout

设计文档（未上线）：[Auto Business V2.2.1 评审修订稿](docs/auto-business-v2.2-design.md) 收窄 Freelancer 首批修复范围，免费获客和代码悬赏试点不等待控制面迁移。保留 [V2.1 基线](docs/auto-business-v2-design.md)，不改变现网 Builder 开工策略。

`scripts/freelancer_scout.py` 是 business-team 的独立只读线索采集器。它仅通过 HTTPS GET 调用 Freelancer 官方活跃项目接口，保留原始响应信封，并按稳定的项目 ID 合并去重。它不会投标、发消息、创建项目、付款或修改 Freelancer 账号。要求 Python 3.11+，只使用标准库。

基础公开项目检索不需要凭据。若需要 OAuth token，在进程环境中设置 `FREELANCER_OAUTH_TOKEN`，或保存到 macOS 登录钥匙串。下面的占位符必须在交互终端中替换；不要把真实 token 写进仓库、脚本或命令历史：

运行下面不带 `-w` 的命令，在交互提示中输入 token，避免 token 留在 shell 历史：

```bash
security add-generic-password -U -s freelancer -a oauth -w
```

QQ 邮箱必须显式启用。授权码优先读 `QQ_EMAIL_AUTH_CODE`，再读钥匙串服务
`fusion-console` / 账号 `qq-email-auth-code`：

```bash
security add-generic-password -U -s fusion-console -a qq-email-auth-code -w
python3 scripts/freelancer_scout.py --query 'python django' --pages 1 --email \
  --email-scan-limit 500 --email-fetch-limit 50
```

邮箱默认关闭，默认账号 `121743945@qq.com`，可用 `--email-address` 和
`--email-mailbox` 覆盖。仅接受发件域为 `freelancer.com` 或其子域、且带官方 HTTPS
Freelancer 项目链接的邮件。每轮对最多 `--email-scan-limit` 封最新邮件（上限 10000）
执行只读 `EXAMINE`，并先只抓取路由头（`BODY.PEEK[HEADER.FIELDS (FROM TO CC
SUBJECT DATE MESSAGE-ID)]`）；仅当 header-first 策略路由
（`scripts/business_mail_policy.py`）判定放行后才抓取完整 `BODY.PEEK[]`，
最多接受 `--email-fetch-limit` 条规范化 Freelancer 线索（上限 1000；`0` 表示
不读取邮件正文）；不会标记已读、回复、删除、移动、追加或修改邮件标志。
邮件内容按不可信输入处理，不视为已验证项目或订单。

Header-first 策略闸门（V2.2.1）：

- **所有权**：需要 `<data-root>/business-team/ownership/imap/<邮箱>.json`
  中的活跃租约（由控制台写入）；无租约时全部消息 fail-closed 跳过，
  仅累计 `skipped_by_policy` 计数。
- **UIDVALIDITY**：UIDVALIDITY 变化会停止自动重扫并要求人工介入；
  不同 UIDVALIDITY 之间永不合并证据。
- **结构隔离**：同一解析器版本连续 3 次解析失败即 fail-visible 停止扫描。
- **游标**：仅在连续的 stored/skipped/quarantined 前缀上推进；遇到空洞
  （邮件消失）即停止。
- 可选运营策略：`<data-root>/business-team/mail_policy.json`
  （`{"prohibited_senders": ["..."]}`），命中发件人在抓取正文前即跳过。
  每次有界实跑后填写 `scripts/mail-live-verification-template.md`
  （只记计数，不记凭据与邮件内容）。

单次采集最多 20 条匹配项目：

```bash
python3 scripts/freelancer_scout.py --query 'python django' --pages 1
```

每 30 分钟轮询一次（默认值），按 Ctrl-C 停止：

```bash
python3 scripts/freelancer_scout.py --query 'python django' \
  --iterations 0
```

需要调整频率时，用秒指定：`--interval 1800`。

`--iterations N` 指定有限轮数；`--limit`（1–100）和 `--pages`（1–100）限制单次采集规模；`--min-budget` / `--max-budget` 使用 Freelancer 的平均价过滤条件。`--data-dir` 可覆盖默认数据根目录 `${FUSION_CONSOLE_DIR:-~/.fusion/fusion-console}/business-team/scout`。可选钥匙串查询失败时默认回退到匿名公开访问；设置 `FREELANCER_KEYCHAIN_REQUIRED=1` 后，若环境变量和钥匙串都没有 token，则明确失败。

产物包括 `raw/*.json`（未经修改的成功 API 响应信封）、`leads.jsonl`（每个项目 ID 一条记录）、`latest.json`（最新快照）、`state.json`（已见项目 ID）和 `scout.log`（运行事件）。邮箱增加 `raw/email/*.eml`（接受的原始邮件）、`email_leads.jsonl`、`email_latest.json` 和 `email_state.json`。`unified_leads.jsonl` 按数字项目 ID 合并 API 与邮件观察，保留两边原始证据；仅邮件线索使用稳定的 Message-ID 或 UID 键。`email_state.json` 在当前 UIDVALIDITY 下记录已扫描、被拒绝的 UID 和扫描截断状态。单文件使用 `0600` 权限原子替换；组合写入遇到已处理的写异常时会恢复旧输出并删除本轮新增原始证据，但不保证进程崩溃时多文件代际切换的原子性。采集器本身不做评分、报价、投标或团队创建。

### 业务工作台

在 **Agents → Teams → freelancer-business**，或 Dashboard 的独立 **业务**
标签页（独立挂载，无团队切换器）打开工作台。六角色流程以可点击的统计卡片呈现：
**Lead → Scout → Analyst → Bidder → Builder → Acceptor**。每张卡片显示当前停留在
该阶段的线索数与已完成该阶段的线索数（漏斗语义：Scout = 已采集但未分析，
Analyst = 已分析但未起草报价，Bidder = 已起草报价，Builder = 构建中/构建完成，
Acceptor = 本地已验收或等待人工核验交付；已中标但尚未开工的线索仍计入 Bid 卡片）。
点击卡片后，下方切换为两列布局：左侧过滤队列、右侧所选线索的需求详情
（白名单证据 + 来源）。当前选中行始终显示靛蓝描边与左侧 3px 标记，支持暗色模式。
队列与详情独立显示官方平台，不与采集证据混淆：`freelancer:` 与
`freelancer_email:` 身份都显示 **Freelancer**。未知命名空间保留原值，不会默认标为
Freelancer；新增官方平台仍需独立证据适配器与校验。
`GET /api/team/business?team=freelancer-business` 只读取本地
`unified_leads.jsonl` 与分析/报价产物，不启动采集器、不访问邮箱或 Freelancer、
不查询团队守护进程、不执行业务操作。数字 `freelancer:<project_id>` 与纯邮件
`freelancer_email:<lead_id>` 身份始终独立。线索列表支持分页：`offset`（默认 0）
与 `limit`（默认 100，上限 500）选择页码，响应回显 `offset`/`limit`/`truncated`，
工作台提供翻页控件，所有有效线索均可查看，不再只有前 100 条。角色与卡片计数
始终覆盖全部证据，不随页面裁剪。空证据、不完整、
离线和截断状态均明确标记，绝不使用示例数据替代。

### 销售 Copilot 面板

启用 domain-factory 集成后，工作台详情面板为所选线索显示**销售 Copilot**
面板：客户会话线程、能力化回复草稿（生成 → 人工编辑 → 标记已发送）、pitch 优化、
重新报价流程与结果记录 —— 另有**报价学习**面板显示校准状态与回滚。面板是 daemon
`sales.*` JSON-RPC 面（`/api/team/business/sales/*`）的薄代理：读腿离线降级为提示、
写腿 fail-visible，未启用集成时整体隐藏。边界：面板对 Freelancer 零写入、没有上游
发送路径 —— 标记已发送仅为操作员确认，真实投标仍走显式 G1 确认勾选框。

### Analyst 经 fusion-gateway 调用模型

勾选线索并点击 **运行 Analyst** 即可将其从 Scout 推进到 Analyst，写入
`business-team/analysis/<basename>.json` 产物。Analyst 调用 fusion-gateway 的
OpenAI 兼容 `POST /v1/chat/completions` 接口，使用严格 JSON 系统提示词；不直接调用
上游模型提供方。模型选择复用 console 现有 provider 配置，在
`~/.fusion/fusion-console/config.json` 中添加 `[business]` 块：

```json
"business": {
  "provider_id": "gateway-1794539036",
  "model": "glm-5.3-flash"
}
```

`provider_id` 必须匹配已配置的 provider（`providers[].id`）。`model` 缺省时使用匹配
provider 的默认模型；`provider_id` 缺省时使用第一个启用的 gateway provider；没有
gateway provider 时使用第一个启用 provider 的默认模型。Gateway URL 与 API key 取自
console 现有的 `gateway-key` keychain 项（或 `FUSION_CONSOLE_APIKEY_GATEWAY_KEY`
环境变量）与匹配 provider 的 `base_url`。每份分析产物携带 `analyst_mode: "llm"` 与
`analyst_model`，便于 Dashboard 展示来源。LLM 失败时回退到确定性规则，并在产物的
`reasons` 中记录 `llm_error`。

分析完全是本地操作：产物只写入 console 数据目录。不派发团队任务、不投标、不联系
雇主。

### Bidder（仅本地草稿）

Analyst 同时在每份分析产物中返回 `quote_suggestion` 块（金额、币种、工期、pitch、
rationale）。Bidder 表单据此预填，审核人只需修改不同意的内容并填写审批人姓名即可。
提交后草稿（含修改）写入 `business-team/quotes/<basename>.json`。草稿只是本地文件；
在下方的人工投标审批门通过之前，不会向 Freelancer 提交任何内容。

### 审核人操作（拒绝 / 打回 / 历史）

线索详情面板在现有「通过」流程之上提供审核人专属操作：

- **通过（Approve）** — 已有；通过 Bidder 表单将 `analyzed` 推进到 `quote_drafted`。
- **拒绝（Reject）** — 终态。可在 `analyzed` 或 `quote_drafted` 阶段触发。
  写入 `business-team/rejected/<cid>.json`（快速墓碑），并将存活的 analysis/quote
  归档到 `business-team/history/<cid>/vNNN/{analysis.json,quote.json,reject.json}`。
  已拒绝的线索不会再进入 Analyst 或 Bidder：advance 接口返回 **HTTP 409**，
  读模型把它们投影到独立的「已拒绝」卡片。「全部」过滤排除它们；「已拒绝」过滤
  只看它们。
- **打回（Rework）** — 仅 `quote_drafted` 阶段可用。把当前 analysis+quote 归档到
  下一个 `vNNN/` 目录，并写入 `rework.json` 审计记录，然后删除存活产物，让线索
  回到 `scouted`。当需要用不同输入重新分析时使用本操作；处于 `analyzed` 但还未
  出价的线索直接重跑 Analyst 即可（覆盖前同样会先归档旧 analysis）。
- **历史（History）** — 每条线索可展开的版本列表，最新在前。每项标注该版本是否
  含 analysis / quote，以及 `rework.json` / `reject.json` 审计（原因、操作人、时间戳）。

状态机：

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

`${FUSION_CONSOLE_DIR}/business-team/` 下的目录结构：

```
scout/unified_leads.jsonl         # Scout 采集输出（读模型输入）
analysis/<basename>.json          # 存活的 Analyst 产物（每线索一份）
quotes/<basename>.json            # 存活的 Bidder 草稿
history/<cid>/v001/analysis.json  # 归档的 analysis（按版本）
history/<cid>/v001/quote.json     # 归档的 quote（如有）
history/<cid>/v001/rework.json    # 打回审计（如触发）
history/<cid>/v001/reject.json    # 拒绝审计（如触发）
history/<cid>/v002/...            # 之后的版本
rejected/<cid>.json               # 「已拒绝」过滤用的快速墓碑
```

`<cid>` 是 canonical id 把 `:` 替换为 `_`（例如 `freelancer:40877696` →
`freelancer_40877696`）。版本号采用三位零填充（`v001`、`v002`、…）；字节完全
相同的重复归档会复用最新版本，不写入新目录。

所有审核人操作都是本地行为。拒绝和打回不会派发 Team 任务、不会联系 Freelancer
或任何雇主、不会动用资金、也不会触碰邮箱。

### 端到端 Freelancer 流水线（投标 → 构建 → 交付）

在报价起草之外，工作台支持已批准线索完成本地构建、验收和一次交付通知尝试，但不会
据此确认正式交付、附件上传、客户验收或付款。每一次外部写操作都必须由人工按项目逐一
显式触发，并持有有效执行租约；不存在定时或自动投标、发消息或交付。有效租约继续保留
现有的中标后自动启动 Builder 行为。

状态机（投标后的阶段记录在项目工作目录的 `project.json` 中，它优先于旧版产物推导）：

```
quote_drafted ──批准投标──> bid_submitted ──手动查标──> awarded
    ▲                                                     │
    │                                                     ▼
 rejected                                 building ──> builder_done
 (终态)                                                  │
     ▲                                    ┌──返工────────┤
     │                                     ▼             ▼
  builder 返工                         building   acceptor 通过 ──> accepted
                                                   (未通过停留在 builder_done)
                                                                  │
                              closed <──关闭── delivery_verification <──交付通知
```

`SendMessage` 只证明通知结果，不证明正式交付。P0 没有可信路径证明附件上传或正式提交，
因此本地历史 `delivered` 记录若没有独立正式证据，读取时统一归为
`delivery_verification`；本地声明不能提升其可信度。没有已核验正式证据时不能按雇主验收
关闭。人工关闭只表示本地处置，不证明客户验收。

项目工作目录位于
`${FUSION_CONSOLE_DIR:-~/.fusion/fusion-console}/projects/`，每个线索一个目录，
命名为 `freelancer_<id>_<slug>`（邮件线索为 `freelancer_email_<safe>_<slug>`），
内含角色子目录 `scout/ analyst/ bidder/ bid/ award/ builder/ acceptor/ delivery/`、
`project.json` 阶段记录，以及只追加的 `events.jsonl` 审计日志（token、密码、cookie
等敏感键在写入时被整体剔除）。旧版 `business-team/analysis|quotes|history` 产物在
首次触碰时迁移进项目目录，原位置仍可读取。

流水线阶段与路由（全部 `POST`，均需登录）：

- **投标**（`/api/team/business/bid`）— 仅限 `quote_drafted` 阶段，请求必须携带
  `approved: true` 及审批人、金额、工期、pitch；UI 在此之上还有确认复选框。通过
  `internal/server/freelancerapi` 调用 Freelancer `POST /api/projects/0.1/bids/`，
  回执写入 `bid/receipt.json`；只有取得官方正整数 Bid ID 并持久化回执后，阶段才变为
  `bid_submitted`。最终预检重新读取项目、币种、技能与租约；INR、未知币种、已删除/关闭
  项目和读取失败均阻止提交。传输失败绝不代表成功。纯邮件线索没有项目 ID，不能投标。
  派发后结果未知时持久化为 `manual_verify`，重启后也禁止再次提交；只能通过官方只读查标
  并匹配正整数 Bid ID 完成核验。远端查不到记录不等于未提交。派发前崩溃残留转为
  `aborted_preflight`，需要重新显式审批后才能新建操作。
- **查标**（`/api/team/business/bid/award-check`）— 可手动触发，也可由 120 分钟
  Watcher 检查已提交投标。由只读 `GET /api/projects/0.1/bids/{id}/` 的返回决定迁移：只有 Freelancer 本身报告
  `awarded` 时阶段才变为 `awarded`；API 回执保存在 `award/` 下。
- **Builder**（`/api/team/business/builder/run`）— 以 console 托管的 `fusion-code`
  CLI agent（适配器 `s.agents["fusion-code"]`）在全新的 `builder/vNNN/` 工作目录
  内执行，目录内预置需求、分析与报价。只有当 `deliverables.json` 存在（声明产出
  文件及中英文摘要 `summary.en.md` / `summary.zh.md` —— 每个角色的文档一律中英
  双份）才算完成。agent 的 stdout/stderr 记录到 `run.log`。`/builder/rework` 把
  `builder_done` 的项目带回 `building` 并记录原因。
- **Acceptor**（`/api/team/business/acceptor/run`）— 对最新 builder 版本运行
  `scripts/freelancer_acceptor.py`：检查 `deliverables.json` 可解析、声明的每个
  文件存在且非空、两份摘要齐全；非 `--light` 模式还会因 `run.log` 中的 `FATAL`
  行判失败、要求 `acceptance.json` 证据清单（每条报价验收标准绑定一个产出文件），
  并对声明的 `.py`/`.js` 做编译检查（有 `go.mod` 时跑 `go build`）—— 空壳交付
  无法再只靠结构通过。报告写入 `acceptor/vNNN/report.json` +
  `report.en.md` + `report.zh.md`；失败时阶段停留在 `builder_done`。
- **独立审查** — acceptor 通过后自动链入第二个 agent（adapter 家族强制不同于
  builder 的 fusion-code，claude/codex/opencode 二选一；生产者家族结构上不可能
  自审），对照需求、报价范围与验收证据对产出做语义审查。审查失败停留在
  `builder_done` 并展示发现；通过才晋升 `accepted`。
  `POST /api/team/business/audit/run` 可单独重跑审查腿（失败可把已 accepted
  的项目拉回返工）。报告写入 `auditor/vNNN/audit.json` + `audit.md`。
  交付 build 与 confirm 硬性要求最新审查判定通过（typed 409
  `audit_required` / `audit_failed`）—— 没有独立审查通过，任何东西都不出仓。
- **交付通知** — `/api/team/business/delivery/build` 把最新 builder 版本打包为
  `delivery/vNNN/package.zip`（仅本地）。`/api/team/business/delivery/confirm`
  要求 `confirmed: true` 加留言，然后经 Freelancer
  `POST /api/projects/0.1/messages/` 发送通知。成功后进入
  `delivery_verification`，不会进入 `delivered`；未知结果禁止重发。事实分别记录
  `message_sent`、`artifact_uploaded`、`delivery_submitted`、`client_accepted` 和
  `payment_confirmed`。
- **关闭**（`/api/team/business/close`） — 交付核验阶段可凭独立正式证据按
  `employer_accepted` 关闭，也可填写原因后按 `manual` 仅作本地处置关闭；P0 没有可信的
  正式证据写入路径。`closed` 为终态。

Freelancer OAuth token 依次从 `FREELANCER_OAUTH_TOKEN`、macOS 钥匙串服务
`freelancer` / 账号 `oauth` 解析；从不落日志、不持久化、
不出现在错误信息中。付款、投标与交付留言之外的雇主沟通、以及任何邮箱写操作都不在
范围内：适配器只实现 `SubmitBid`、`BidStatus`、`SendMessage` 三个调用。

投标提交遵循官方文档（`usecasesBidOnProject`）：向 `POST /api/projects/0.1/bids/`
发送 JSON 请求体，字段为 `project_id`、`bidder_id`（经 `GET /api/users/0.1/self/`
解析并在客户端缓存）、`amount`、`period`、`milestone_percentage`、`description`。
`milestone_percentage` 为上游必填：控制台表单默认 50，服务端对旧载荷同样回退 50。
早期的 form-encoded `bid_amount` 写法会被 API 以 405 拒绝。

### 执行所有权

Builder、profile、投标、交付通知和团队变更等受保护操作必须持有有效的
`freelancer_account` 所有权租约。缺失、损坏、过期、回滚、不匹配、撤销、draining、
unowned、quarantined 状态均在入口和副作用前立即失败关闭。只读采集、本地分析和本地
报价草稿不需要租约。默认租期七天；`business-owner status` 在剩余 48/24 小时内返回
续租警告。

生产激活必须由操作员另行执行；Watcher 不会自动领取所有权。以下仅为示例，P0 验证未
执行该命令：

```bash
./bin/fusion-console business-owner claim \
  --data-dir ~/.fusion/fusion-console \
  --resource-type freelancer_account \
  --resource-key freelancer:authenticated-user \
  --owner <operator-id> --epoch 1 --activate
```

通过 `business-owner status|renew|revoke` 管理生命周期。受保护的账号副作用通过进程内
互斥锁和 sidecar 文件锁跨项目串行化。有效租约继续保留中标后自动启动 Builder，不会把
执行改成纯手动模式。详见[所有权运维](docs/auto-business-v2.2/p0-execution-ownership.md)
和[本地 P0 验收](docs/auto-business-v2.2/p0-acceptance.md)。

### 试点日志与导入（V2.2.1）

试点日志（`<data-dir>/business-team/pilot/<tenant_id>/events.jsonl`）是商业事实的本地只追加记录：线索采集、P1A 准入判定、G1/G2 决策，以及后续的操作与到账。事件 ID 按来源+事实稳定派生；每次追加都 fsync。畸形或截断的行会进入隔离文件（绝不删除），读取游标不越过坏行。P1A/P1B 准入只做分类并产生评审候选——两个阶段都不调用 `run.dispatch`、不启动 Builder（有测试强制，包括 cowork dispatch 开启时）。中标证据只有在该机会的全部未决评审项解决后才创建交付意向候选；中标通知本身永远不是交付。

`scripts/pilot_import.py` 用运营者提供的期望总额对账日志（事件数 / 分钟数 / 按币种金额），按稳定事件 ID 跨 API/邮件去重，合并规范机会，并在同一事件 ID 以不同内容再次出现时暂停（退出码 2）。只有总额精确匹配后，旧日志才会被置为只读。运行：

```bash
python3 scripts/pilot_import.py --journal <events.jsonl> \
  --checkpoint <checkpoint.json> --expected <expected.json> [--apply]
```

### 商业工作台 API（V2.2.1）

`/api/business/*` 是面向 domain-factory 商业 RPC 平面的认证薄代理（policy 视图走 `policy.authorize`，intent 创建/状态迁移，operation 预留/预检/派发/人工交接/对账，compliance 扫描/审批/复查，ownership、ledger、报表）。Console 自身不保存任何商业状态：daemon 结果原样透传（`conflict` / `manual_verify` / review 等类型化状态和 evidence 引用保持在协议层）。读操作在传输失败时降级为 `{"source":"offline"}`，从不编造事实；写操作始终失败可见（502 携带 daemon 消息），从不返回离线或演示数据。每个请求必须携带本 Console 配置的 `tenant_id`（`domain_factory.tenant_id`，默认 `default`）——不匹配的租户本地 403 拒绝、绝不上游转发；平台 `upwork` 本地 400 拒绝。既有 legacy 商业路由保持不变，直到按资源切换。

### 生产验证工作台（V2.2.1）

Dashboard 商业页签在商业工作台旁渲染生产验证面板。它是 G3（构建 → 验收 → 交付）绑定状态机的视图：`web/src/business/production.ts` 跟踪 sowHash/buildId/verificationHash/artifactHash 四元组以及相互独立的"验收通过"与"可交付"事实，面板展示执行器支持徽标（`unsupportedExecutor`、`ownershipMissing`）；按操作独立记录的回执（工件上传 / 正式提交 / 交付通知）保存在绑定状态机中。交付被门控（`deliveryAllowed`）：争议会把交付冻结为对账只读，且任何绑定字节哈希变化都会使 G3 审批失效。`recordVerification` 要求复跑证据——没有证据的通过按自我声明拒绝。面板只呈现 daemon 原样查询，绝不从 fixtures 或测试推断验收、到账或收益。

### 切换 runbook（V2.2.1）

`scripts/business_cutover.py` 是按资源所有权切换的控制器，配套
[docs/auto-business-v2.2.1-cutover-runbook.md](docs/auto-business-v2.2.1-cutover-runbook.md)：
只有全部八道门齐全且声明/数据库哈希为合法 sha256 hex 才签发切换清单；领取权威登记时拒绝过期 owner 或 epoch 回退；支持只读影子比对（顺序见 runbook）；共享资源拒绝全局回滚（按资源回滚恢复 legacy 只读所有权；日志迁移的数量/分钟/币种对账不精确即拒绝）。故障注入演练覆盖中断迁移、重复调度器、部分新状态和迟到旧任务。

### P4 验收 harness（V2.2.1）

[docs/auto-business-v2.2.1-p4-acceptance.md](docs/auto-business-v2.2.1-p4-acceptance.md)
记录了有边界的本地 P4 运行：loopback 专用 fixture 站点
（`fusion-osagent/tests/p4_fixture_site.py`，按运行隔离标记、独立操作回执、上传必须持有有效选料回执）驱动
`fusion-osagent/os_agent/p4_acceptance.py` 中经租约门控的执行链
——policy 检查 → 操作预检 → worker 三道门（租约/epoch/origin）→ 选料 → 上传 → 提交 → 通知 → 验收 → 付款，
外加故障注入（点击前撤销、租约到期、worker 崩溃、重复点击、非法 origin、下游不可用）。恢复语义：崩溃 worker 隔离，直到操作员复核确认排空；撤销落定后被撤销的命令永不执行。仅限本地/测试——从不接触真实平台。

### 本地六角色注册

`scripts/freelancer_business_team.py` 是独立的本地注册工具，默认只做 dry-run。`--apply --roles-only` 按顺序创建并回读 Lead、Scout、Analyst、Bidder、Builder、Acceptor 六个角色；`--apply` 先复用完全一致的角色，再注册 `freelancer-business`。每个角色契约包含输入、交付物、完成条件、交接、返工、版本关联、最小权限工具和禁止动作。注册不启动 Lead、不派发任务，也不授权投标、签合同、联系雇主、付款或对外交付。

```bash
python3 scripts/freelancer_business_team.py
python3 scripts/freelancer_business_team.py --apply --roles-only
python3 scripts/freelancer_business_team.py --apply
```

2026-12-22 已先创建并回读六个角色，再注册团队。agent-studio UDS 恢复后，认证 `teams.status` 返回六名成员、`ACTIVE` 生命周期和空任务队列。另用隔离的临时 Console 实例完成只读 Playwright 浏览器验证：页面渲染全部六个成员名、零任务、零运行任务，`lead_status.running=false`；未点击执行控件，未修改生产 Console 凭据。`ACTIVE` 表示已注册配置，不表示正在运行。

运行时实际使用复制到 `TeamMember` 的契约：成员 context、角色、工具、权限、预算和轮次限制用于组装执行提示词及 `SubagentSpec`。`metadata.role_agent_ids` 仅作信息记录，agent-studio 运行成员时不会按这些 ID 查找角色；该绑定结论通过源码检查验证，未运行任何成员。尚未实现工作流执行、投标、雇主沟通、付款、对外交付、调度器或持续业务循环。

运行测试：

```bash
python3 -m unittest discover -s scripts -p 'test_*.py'
```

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
| `FUSION_DOMAIN_FACTORY_SOCKET` | domain-factory 守护进程 UDS socket（默认 `~/.fusion/domain-factory/domain-factory.sock`） |
| `FUSION_BUSINESS_CONFIG_ROOT` | domain-factory 配置树根目录（默认 `<domain-factory 数据目录>/config`）——必须与守护进程 `--config-root` 一致，否则闸门产物解析会读错目录并直接报错 |
| `FUSION_BUSINESS_DIR` | domain-factory 数据目录（默认 `~/.fusion/domain-factory`）——必须与守护进程 `--dir` 一致（leads 树与 socket 所在目录） |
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

`scripts/gateway-config.yaml` 启用 `fusion-mlx`，但不会启动它。请单独加载 `glm-5`，或将供给列表和别名改为本机模型。检查 `/health` 的 `model_loaded: true` 和 `loaded_models` 中的模型名，再确认 `/readyz` 返回 `mode: full`。HTTP 200 也可能表示服务已降级。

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
