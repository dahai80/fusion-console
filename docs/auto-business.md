我们要把业务扩展到所有的官网：
一、 国际综合竞标与服务平台（与 Freelancer 最相似）平台名称官网域名核心模式特点与定位Upworkupwork.com竞标 + 邀请全球体量最大，中大型软件开发与长期远程单最集中Fiverrfiverr.com标准化服务货架（Gig）卖家打包标准化服务明码标价，买家直接下单Guruguru.com竞标老牌综合外包，抽成较低，支持多种灵活结算协议PeoplePerHourpeopleperhour.com竞标 + 定价服务英国起家，欧洲中小企业客户占比高Contracontra.com作品集展示 + 接单面向独立开发者与创意人，对自由职业者 0 抽成Truelancertruelancer.com竞标 + 服务包侧重印度、南亚及全球中小型软件与设计外包Workanaworkana.com竞标拉丁美洲及西班牙语区最大的综合外包平台Twinetwine.net竞标 / 匹配偏向设计、视频剪辑、音视频与前端/创意开发二、 中高端技术与远程开发专属平台平台名称官网域名核心模式特点与定位Toptaltoptal.com严选 + 平台派单筛选极严，主攻欧美高预算企业开发与架构单Turingturing.com考核 + AI 匹配专注硅谷及欧美科技公司的长期远程软件/AI 岗位Braintrustusebraintrust.com人才网络匹配去中心化平台，对开发者 0 佣金，AI 与企业级项目多Arc.devarc.dev考核 + 岗位匹配专注全栈、后端、AI/ML 远程开发，兼顾全职与兼职Gun.iogun.io严选匹配面向北美企业的资深软件工程师外包网络Lemon.iolemon.io严选匹配主打为欧美初创公司快速匹配经过验证的远程开发者Flexipleflexiple.com严选匹配聚焦软件工程师与 UI/UX 设计师的高端外包平台Codementorcodementor.io按时辅导 + 短期任务适合 1 对 1 技术排障、代码审查与短平快 BugfixX-Teamx-team.com长期驻场/外派面向大型科技公司提供长期远程开发团队三、 代码悬赏与开源 Bounty 平台（需求边界最清晰）   这类平台直接以具体 Issue / PR 为交付和验收标的，没有冗长的商务谈判，非常适合工程化、确定性交付。平台名称官网域名核心模式特点与定位Algoraalgora.ioGitHub Issue 现金悬赏将赏金和支付直接集成在 GitHub Issue/PR 流程中，合并代码即结算IssueHuntissuehunt.io开源 Bugfix / 功能悬赏面向开源仓库的 Issue 悬赏与众筹修复平台Gitcoingitcoin.co赏金任务 + 生态资助侧重 Web3、加密协议及开源基础设施的开发任务四、 区域主力外包平台（欧洲 / 日本）平台名称官网域名覆盖区域特点与定位Maltmalt.com法国、德国、西班牙等欧洲区欧洲极主流的自由职业者平台，IT 开发与数据咨询需求旺盛Freelancermapfreelancermap.com德语区（德国/奥地利/瑞士）专注 IT、软件工程与嵌入式项目的垂直自由职业市场Lancerslancers.jp日本日本头部综合众包平台，含大量系统开发与 Web 项目CrowdWorkscrowdworks.jp日本与 Lancers 并列日本两大综合外包平台，品类全面五、 AI 训练、代码评估与专家任务平台   平台名称官网域名核心模式特点与定位Mercormercor.com面试筛选 + 专家派单招募资深软件与 AI 工程师参与前沿模型评估与开发任务Outlieroutlier.ai技能测评 + 按小时任务面向代码生成评估、复杂推理验证和 RLHF 的弹性任务平台Scale AIscale.com专家网络任务大模型厂商核心数据与评测合作方，常年开放技术专家项目
下一步需要做的事情是完善和优化我们现有的方案：
这些网站哪些允许api获取线索和投标？

绝大多数主流自由职业平台为了防止“全自动垃圾标书（Spam Bidding）”泛滥，对“获取线索（读取项目）”和“提交投标（写操作）”采取了截然不同的权限控制。   
Freelancer

截至 2026 年底，只有极少数平台提供完整的官方读写 API，其余平台通常分为“仅允许通过 MCP/授权助手半自动操作”、“仅开放只读线索”或“完全封闭”三类。

一、 完整支持“读取线索 + 自动投标”的平台
1. Freelancer.com（官方 REST API 最开放）   
Freelancer
Freelancer.com 是主流平台中唯一官方完整开放“项目检索 + 程序化投标” REST API 的平台。   
Freelancer

线索获取：支持通过 REST API 按关键词、技能标签、预算范围、时间过滤实时查询新发布的项目列表（Projects）和竞赛（Contests）。   
Freelancer

程序化投标：提供正式的投标端点（Bids endpoints），支持直接通过 OAuth 2.0 携带报价金额、交付周期和定制 Proposal 文本提交投标，并支持后续通过 API 收发消息和管理里程碑。   
Freelancer

开发支持：官方提供完整的开发者门户（developers.freelancer.com）和独立的 Sandbox（沙盒环境）供测试，不会消耗真实投标次数或触发风控。   
Freelancer

二、 支持“读取线索”，但“投标”受限或走 MCP 协议的平台
2. Upwork（官方 GraphQL 仅只读 + 官方 MCP 需人工确认）   
Vibeworker
Upwork 的权限切分得非常严格，针对自动化有两种官方路径：   
Vibeworker

官方 GraphQL API（仅支持获取线索，不支持自动投标）：

你可以调用 marketplaceJobPostingsSearch 等查询接口检索项目详情、预算和雇主历史数据，但 GraphQL Schema 中完全没有“提交 Proposal”或“消耗 Connects”的 Mutation 接口。   
GigRadar

申请门槛较高：新账号通常无法直接申请 API Key，官方审核通常要求账号具备历史成交额（如累计收入/支出达到 $25,000）以及 90% 以上的 Job Success Score（JSS），或属于企业级合作伙伴。   
Upwork

官方 MCP Server（支持起草与投标，但强制 Human-in-the-loop）：

Upwork 在 2026 年推出了官方的 MCP（Model Context Protocol）Server，面向所有普通账号免费开放。

你可以将其接入自己的 AI Agent（如 Claude、Cursor 或自建 MCP 客户端），实现自动搜索匹配项目、读取详情、根据你的简历生成定制 Proposal 并提交；但安全机制规定，最终点击提交并扣除 Connects 的动作必须由你在交互界面中手动确认，无法在后台完全无人值守静默群发。


Vibeworker
+ 1
替代方案：部分第三方商业聚合工具（如 GigRadar、Vibeworker 等）通过提供实时 Webhook 推送新单线索，或通过 Upwork Agency 的 Business Manager 代理授权模式实现自动投递。   
GigRadar

三、 几乎不开放公开投标 API 的平台（原因与现状）
平台名称	线索获取方式	自动投标 API 支持度	原因与替代方案
Fiverr	无官方公开搜索 API	不支持	Fiverr 采用“卖家上架 Gig 等买家下单”的货架模式，不存在传统竞标流程，官方仅提供联盟营销（Affiliate）接口。
Toptal / Turing / Braintrust / Arc.dev	内部系统匹配派单	不支持	属于严格筛选制人才网络，通过面试后由平台算法或客户经理直接推单给你，不存在公开的项目大厅供外部程序抓取或抢单。
Guru / PeoplePerHour	网页端 / 有限 RSS	无公开开发者 API	均未向个人开发者提供开放的 OAuth 投标接口，强行使用 Playwright/Selenium 模拟登录抓包或自动投递极易触发反爬风控导致封号。
国内平台（程序员客栈、码市、猪八戒等）	网页端 / 微信推送	无公开 API	国内平台普遍采用封闭生态，部分平台（如程序员客栈）采用“平台派单+预约制”，不提供面向个人接单者的 OpenAPI。
自动化接单架构建议
如果你想搭建一套“自动监控线索 → AI 评估匹配度与利润率 → 自动生成定制技术方案 → 投递”的工程化流水线，目前最稳妥、合规的技术组合是：   
Freelancer

全自动闭环首选（Freelancer.com）：直接对接 Freelancer 官方 REST API + Webhook/轮询，结合 LLM 对项目描述进行评分过滤，高分项目自动生成针对性技术方案并调用 Bids API 投递，低分项目直接丢弃。   
IMO Talent
+ 1

高客单价半自动流（Upwork）：利用低延迟的线索聚合 Feed（或 RSS/Webhook）在项目发布 1–3 分钟内捕获高价值需求，交由本地 Agent 生成方案草稿，通过 Upwork 官方 MCP Server 或推送到 Telegram/飞书卡片，人工审阅后一键确认投递。   
Ruul
+ 1

我如果通过fusion-osagent模拟人工操作的话，是否可行

技术上可行，但仅适合做“低频辅助/草稿填充”，不建议用于无人值守全自动抢单或大规模群发投标。

如果你在 fusion-* 体系里用 fusion-osagent 接管浏览器或桌面去做自由职业平台的线索抓取与投标，核心瓶颈不在“能不能点按钮”，而在反自动化风控、账号资产安全和真实转化率。

一、 为什么说“可行但受限”
风控与封号风险远高于 API

Upwork、Freelancer、Fiverr 等平台普遍部署设备指纹、TLS 指纹、行为轨迹与速率检测。即使用 OS Agent 模拟鼠标移动和输入，只要出现固定轮询频率、高频跨页、复制粘贴模板或夜间批量提交，仍会触发验证码、限流、冻结 Connects/Bid 权限甚至封号。

自由职业账号绑定了身份认证、税务/收款信息和历史口碑（如 JSS），一旦因自动化封号，沉没成本远大于普通爬虫。

UI 结构漂移与鉴权维护成本高

前端 DOM、弹窗、二次验证和登录态失效会频繁打断执行链。相比官方 API 或 MCP，OS Agent 需要更强的状态回滚、截图校验和人工接管兜底。

竞标类平台对“纯自动投递”的 ROI 偏低

很多低价/模糊需求即使抢到首屏也很难成交；真正能拿高客单价的标书，往往需要结合雇主历史评价、预算真实性和针对性方案做二次取舍。

二、 更稳妥的落地方式：分层拆分（OS Agent 只做最后一步）
如果你要把 fusion-osagent 纳入 fusion-* 流水线，建议把“读”和“写”拆开，而不是让 OS Agent 全程盯屏：

线索发现层（尽量避开 OS Agent）：优先用官方 API、MCP、RSS 或低频 Webhook 聚合新项目；对封闭平台，也建议只做低频只读巡检并落库去重。

评估与起草层（本地/网关侧完成）：在 fusion-cowork / fusion-gateway 侧做预算、雇主历史、技术栈匹配打分，生成定制 Proposal 草稿与报价建议。

执行与确认层（fusion-osagent 半自动）：仅在高分项目触发时拉起 fusion-osagent 填入表单、附带案例链接并停在提交前，由人工确认后再点击发送（或对沙盒/低风险账号做受控灰度）。

三、 工程化接入时的硬约束建议
会话与环境隔离：固定独立浏览器 Profile 与出口 IP，避免与日常开发/收款会话混用；执行前校验登录态与验证码状态，失败立即中止而非盲目重试。

节流与预算熔断：设置日投递上限、最小间隔随机抖动以及 Connects/投标配额保护，防止异常循环把账号余额打空。

审计留痕：每次 OS Agent 操作记录项目 ID、草稿哈希、截图与最终动作，方便回溯是否触发过风控提示。

主要是获取lead，lead获取之后，其他的都可以通过fusion-*系列来做

如果目标仅仅是“只读获取 Lead（线索）”，后面的需求拆解、匹配评估、生成 PRD/报价、定制 Proposal 全部交给你的 fusion-* 系列（如 fusion-cowork、fusion-agent-studio、fusion-gateway）处理，那 fusion-osagent 方案不仅可行，而且风险降到了最低，工程性价比极高。

原因很简单：绝大多数平台的反爬与风控重灾区都在“高频写入（自动群发投标、发私信）”和“敏感交易操作”，而低频、模拟真人浏览节奏的只读列表采集，风控阈值要宽松得多。

结合你现有的 fusion-* 架构，建议按以下架构来落地这条 Lead 采集与转化流水线：

一、 线索采集分层策略（能走 API 的不走 GUI）
为了兼顾稳定性和维护成本，建议不要把所有平台都压在 fusion-osagent 上，而是做双通道采集：

通道 A：轻量接口/协议层（优先走这里，零 GUI 开销）

Freelancer.com：直接调用官方 REST API 的 projects/active 接口轮询，最稳定、结构化最好。

Upwork：如果你已有权限，直接挂接 Upwork 官方 MCP Server 或 GraphQL 只读查询；如果没有 API 权限，再降级到通道 B。

垂直聚合源：部分第三方平台（如 RemoteOK、WeWorkRemotely 等）本身提供公开 JSON/RSS Feed，可直接用简单脚本拉取。

通道 B：fusion-osagent 拟人只读采集（专攻封闭网页端）

适用目标：没有公开 API 的 Upwork 账号、Fiverr 买家需求区、PeoplePerHour、程序员客栈、码市等。

运行策略：

只读不写：只执行“打开预设搜索页 → 模拟滚动加载 → 提取列表/详情文本 → 翻页”，绝对不触发任何提交或私信动作。

拟人节流：轮询间隔加入随机抖动（例如每 15–35 分钟巡检一次，每次翻页间隔 3–8 秒），避开凌晨高频空转。

独立会话隔离：使用专用的只读观察小号（Read-only Scout Account）和独立浏览器 Profile 运行 fusion-osagent，即使极端情况下触发验证码或临时限流，也完全不波及你用来接单、收款的主账号。

二、 与 fusion-* 生态的无缝衔接流水线
采集到原始 Lead 后，整个后续链路都可以标准化为你现有的状态机与合约驱动：

归一化与去重落库（SQLite / JSON Contract）

无论来自 API 还是 fusion-osagent 抓取的 DOM/文本，统一清洗为标准 Lead Schema（包含 source、project_id、title、budget_range、client_history、skills、raw_description、captured_at）。

基于 (source, project_id) 做哈希去重，避免重复消耗下游 LLM Token。

初筛与价值评估（本地模型路由，高 TPRT）

先用规则引擎过滤掉明显不匹配的关键词和低预算垃圾单。

再通过 fusion-gateway 路由到本地轻量模型做初筛打分（评估需求清晰度、技术栈契合度、预算含金量、外包诈骗特征）。

深度方案与报价生成（fusion-cowork + fusion-agent-studio）

只有高分 Lead 才进入重型编排：自动拉起 product / architect 角色生成定制化的 Proposal 草稿、技术实现切入点、工期拆解和报价区间。

甚至可以结合你现有的软件工厂链路，直接附带一份针对该客户痛点的轻量级架构图或 Demo 思路，大幅提高中标率。

人工最后一公里（Human-in-the-Loop）

将高分 Lead 卡片 + 生成好的 Proposal 草稿推送到你的工作台（如 fusion-web-shell 或飞书/Telegram），你审阅修改后，在主账号浏览器里复制粘贴并点击发送。

三、 fusion-osagent 采集端的关键防坑点
验证码与异常熔断：一旦 fusion-osagent 检测到页面出现 Cloudflare 盾、滑块验证码或登录态过期，立即挂起当前源的采集任务并发送告警通知，不要让 Agent 盲目重试刷屏。

提取方式优先读 DOM / Accessibility Tree：在浏览器中采集列表时，尽量通过结构化节点或页面文本提取，减少高频全屏截图走多模态模型的耗时与算力开销，仅在页面结构异常时回退到视觉识别。

也不是完全这样理解，我的理解是fusion-osagent获取线索，交给fusion-*组建的流水线，然后进行lead分析和筛选，然后给出quota，给到fusion-osagent，fusion-osagent进行投标，和跟进是否中标，中标后交给fusion-*流水线进行生产和验证，通过后fusion-osagent进行交付，你觉得这个方案是否可行

从系统架构看，这是一个完整的“无人化软件工厂”闭环；但放到真实外包平台的商业与风控环境下，“100% 无人值守闭环”不可行，而“核心生产全自动 + 3 个商业边界加人工闸门 + 严格限定品类”完全可行。

原因不在于技术上连不通，而在于外包业务里最容易爆雷的环节集中在“主号风控”和“非结构化商务博弈”，这两点恰好落在 fusion-osagent 负责的写操作上。

一、 五个环节的真实可行性拆解
阶段	执行方	可行度	核心断点与真实世界风险
1. 线索获取	fusion-osagent	高	只要坚持只读小号隔离 + 拟人低频轮询，风控风险很低。
2. 分析筛选与报价	fusion-*	中高	外包需求贴往往只写了 30% 的真实信息，缺乏隐性上下文容易报出亏本价，或漏掉无法自动交付的坑点。
3. 投标与中标跟进	fusion-osagent	极低（最大断点）	
① 封号毁号风险：投标和发私信必须操作主号（绑定 KYC、收款与历史评分），OS Agent 长期执行写操作极易触发风控。


② 商务博弈断层：中大型单极少“报价即中标”，客户会追问细节、砍价、要求语音通话或加需求。纯 Agent 沟通一旦产生幻觉承诺，会直接导致纠纷（Dispute）和差评。

4. 生产与验证	fusion-*	中高（强依赖品类）	面对开放式模糊定制项目极易失控；但面对 I/O 边界清晰、可跑自动化测试的标准化交付物，这是你最强的效率护城河。
5. 最终交付	fusion-osagent	中低	“通过内部确定性验证”不等于“客户验收通过”。外包交付常涉及客户私有环境部署、临时小改动和口头约定核对，盲目点击提交里程碑极易引发退款争议。
二、 如何改造才能真正跑通赚钱
不需要推翻这个架构，只要把“端到端全自动”调整为“核心研发与方案全自动，商业与资金边界设闸门”，整个系统的稳定性和盈利能力会提升一个量级。

1. 品类硬约束：只打“可确定性验收”的细分单
外包自动化最大的敌人是需求发散。不要让流水线去接“从零开发一个完整 SaaS”这类高度模糊的单子，而是通过 fusion-* 筛选引擎做硬性品类白名单，只承接输入输出明确、可独立打包、可用测试套件自证正确的任务：

高胜率品类：特定网站数据管道/爬虫、第三方 API 集成与中间件、CLI 工具/自动化脚本、明确复现路径的 Bugfix、前端独立组件/落地页、自动化测试套件补全。

直接拒单品类：需要深度介入客户私有内网/遗留代码库、需求描述含糊且拒绝拆解里程碑、需要高频同步会议对接的项目。

2. 设立 3 个不可绕过的“商业熔断闸门（Human Gates）”
闸门 1：投标与接口路由门禁

能走 API 绝不走 OS Agent 写操作：比如 Freelancer.com 的投标和查状态直接走官方 REST API；只有在没有 API 的平台上，才由 fusion-osagent 辅助填单。

额度保护：fusion-* 生成完报价和定制 Proposal 后，对高客单价或高 Connects 消耗的项目，推送卡片由人工花 10 秒点确认，防止筛选误判把投标额度打空。

闸门 2：中标沟通与需求冻结门禁（SOW Lock）

客户回复咨询后，可由 fusion-* 读取上下文并起草专业回复与成本重算，但最终谈妥价格、确认接单（Accept Offer）必须由人拍板。

拍板的同时，将聊天记录收敛成一份机器可读的 Spec / 验收合约（SOW Contract），锁死需求边界后再喂给生产流水线，防止中途需求蔓延导致无限返工。

闸门 3：交付验收门禁

fusion-* 在隔离沙盒中跑通所有测试，打包出代码仓库、部署文档和演示录屏/验证报告。

人工花 1–2 分钟抽检（确认无敏感信息泄露、符合客户私信里提过的额外小要求），确认无误后再提交里程碑。

3. 读写账号隔离与全链路 ROI 账本
物理与身份隔离：fusion-osagent 抓线索永远使用独立的只读探针小号和隔离浏览器环境；承接投标、收款、积累 JSS 口碑的主账号严格限制自动化写操作频率，不让自动化脚本直接裸奔操作资金和核心账号权限。

算清自动化经济账：在流水线里埋点核算单笔成本，包含 筛选与报价 Token 消耗 + 平台投标配额（Connects）成本 + 生产与验证算力成本 + 返工耗时。定期根据各品类的实际中标率和净毛利，动态调整筛选器的打分权重。

这套方案真正能拉开商业差距的核心壁垒，并不在于“用 fusion-osagent 替人点掉投标和交付那两下鼠标”，而在于用 fusion-* 流水线把线索初筛、定制方案报价、工程生产和自动化验证的边际成本压缩到极低。把 95% 的分析与开发人力彻底自动化，把最后 5% 决定账号生死、利润安全和客户信任的商业决策留给人来把关，才是目前最稳健、能真正跑出正向现金流的落地形态。

请设计一套融合 fusion-osagent 与内部生产流水线的端到端状态机，明确线索采集、投标审批、SOW 需求冻结、沙盒生产验证和交付验收的状态流转与异常熔断机制。

这套端到端状态机的核心设计原则是“控制面确定性流转、执行面无状态隔离、商业边界强制门禁”：状态机引擎（运行在 fusion-cowork / fusion-harness 层）持有唯一事实来源（SQLite 状态表 + 不可变事件日志），fusion-osagent 仅作为无商业决策权的外部执行器，而内部研发流水线只消费经过哈希锁定的 SOW 合约，严禁直接面对非结构化的外部聊天上下文。

一、 五阶段主干生命周期
整个闭环由 5 个核心阶段组成，其中包含 3 个不可绕过的人工审批门禁（Gate 1–3），用来隔离账号风控、需求蔓延与交付纠纷。

1
线索采集与去重入库
双通道只读采集 · 严禁使用接单主号探针
fusion-osagent（运行在独立只读小号与隔离浏览器 Profile 中）或官方 API 按随机抖动频率拉取项目列表，经归一化与 (source, external_id) 哈希去重后写入状态库（LEAD_DISCOVERED → LEAD_NORMALIZED）。随后规则引擎与本地轻量模型执行白名单品类过滤与欺诈剔除，筛出高胜率线索（LEAD_QUALIFIED），不达标则直接归档（LEAD_REJECTED）。

2
成本测算、方案起草与投标审批（Gate 1）
强制人工门禁 · 预占 Connects 与 Token 预算
内部流水线针对 LEAD_QUALIFIED 拆解技术边界，核算“预计 Token 算力 + 平台投标额度 + 返工缓冲”底价，生成报价区间与定制 Proposal 草稿（BID_DRAFTING → GATE1_AWAITING_BID_APPROVAL）。人工在工作台 10 秒内复核报价与风控评级并批准后，状态机签发一次性幂等凭证，交由官方 API 或 fusion-osagent 填入并提交投标（BID_SUBMITTING → BID_SUBMITTED）。

3
中标跟进与 SOW 需求冻结（Gate 2）
强制合约锁定 · 无 SOW Hash 严禁进入生产
fusion-osagent 低频轮询会话状态与 Offer 通知（NEGOTIATING → OFFER_RECEIVED）。客户追问由内部流水线读取上下文并生成回复草稿，人工确认发出。双方谈妥价格、里程碑与资金托管后，人工在 Gate 2 将零散对话收敛为结构化 SOW 合约 并签发 sow_hash（GATE2_SOW_LOCKING → SOW_FROZEN），同时确认平台 Escrow（托管资金）已到位。

4
沙盒生产与确定性验证
隔离 Git Worktree + 断网容器 + 自动化验收套件
SOW_FROZEN 触发内部软件工厂分配独立 Git Worktree 与 --network=none 执行沙盒（PROD_PROVISIONING）。多角色 Agent 按 SOW 编写代码并自动生成对应的验证套件（PROD_BUILDING → PROD_VERIFYING）。验证未通过时在重试预算内自动回退修复；全部断言通过后打包代码、部署说明、测试报告与运行录屏，生成带校验和的交付包（ARTIFACT_PACKAGED）。

5
交付审批与验收闭环（Gate 3）
人工终检后提交 · 自动留存验收证据链
交付包进入 Gate 3（GATE3_AWAITING_DELIVERY_APPROVAL），人工抽检是否泄露敏感凭据、是否遗漏客户口头微调要求。批准后由 fusion-osagent 或 API 上传附件并提交里程碑（DELIVERING → DELIVERED_PENDING_ACCEPTANCE）。客户确认释放款项则进入终态 ACCEPTED_CLOSED 并回写实际 ROI 账本；若提出修改则进入范围比对（REVISION_REQUESTED）。

二、 完整状态流转矩阵
所有状态变更必须通过乐观锁（version = current_version + 1）原子写入 SQLite，并附带 transition_id 与触发证据，确保进程崩溃或重放时不会出现重复投标或重复交付。

当前状态	触发事件 (Event)	守卫条件 (Guard)	目标状态	执行方与关键副作用
LEAD_DISCOVERED	normalize_ok	source:external_id 未命中去重表	LEAD_NORMALIZED	落库标准 Lead JSON；重复项直接丢弃
LEAD_NORMALIZED	score_passed	命中可验证品类白名单且综合评分达标	LEAD_QUALIFIED	写入优先级队列，预估初步利润率
LEAD_NORMALIZED	score_failed	命中黑名单、预算过低或需求极度模糊	LEAD_REJECTED	归档终态，不消耗下游重型模型 Token
LEAD_QUALIFIED	draft_ready	生成报价单、风险提示与定制 Proposal	GATE1_AWAITING_BID_APPROVAL	推送审批卡片；设置 2 小时超时自动过期
GATE1_AWAITING_BID_APPROVAL	human_approve_bid	投标配额与当日亏损熔断器均为 CLOSED	BID_SUBMITTING	两阶段账本预占（Reserve）Connects 与预算
BID_SUBMITTING	bid_ack_ok	平台返回 Bid ID 或提交成功 DOM 截图	BID_SUBMITTED	扣减账本（Commit）；记录截图与哈希审计
BID_SUBMITTING	submit_uncertain	超时、网络断开或状态未知	BID_MANUAL_VERIFY	禁止自动重试，挂起等人工核对防重复投标
BID_SUBMITTED	client_replied	轮询检测到新消息或面试邀请	NEGOTIATING	拉取对话上下文，生成回复草稿等待人工发出
NEGOTIATING	offer_detected	检测到正式 Offer 且客户已激活支付方式	GATE2_SOW_LOCKING	冻结谈判草稿，生成待确认 SOW 表单
GATE2_SOW_LOCKING	sow_signed	人工确认 SOW、Escrow 资金到位、计算 sow_hash	SOW_FROZEN	下发不可变合约，锁定生产阶段 Token 上限
SOW_FROZEN	sandbox_ready	Worktree 创建完成且隔离沙盒健康检查通过	PROD_BUILDING	启动 architect / dev / qa 角色编排
PROD_BUILDING	build_complete	代码提交完成且静态检查无阻断错误	PROD_VERIFYING	移交确定性测试套件与验收脚本执行
PROD_VERIFYING	verify_failed	retry_count 小于上限且 Token 余额充足	PROD_BUILDING	携带失败日志与 Diff 回退修复，retry_count + 1
PROD_VERIFYING	verify_exhausted	重试次数耗尽或触发 Token 预算硬顶	PROD_ESCALATED	暂停自动生产，打包现场转人工接管
PROD_VERIFYING	verify_passed	SOW 全部机器验收项 100% 通过	ARTIFACT_PACKAGED	生成交付压缩包、验证报告与 SHA-256 清单
ARTIFACT_PACKAGED	package_ready	敏感信息扫描（密钥/内网路径）为 0 命中	GATE3_AWAITING_DELIVERY_APPROVAL	推送交付预览卡片至工作台
GATE3_AWAITING_DELIVERY_APPROVAL	human_approve_delivery	人工抽检通过并签发交付凭证	DELIVERING	调度 fusion-osagent 或 API 上传产物并提交
DELIVERING	delivery_ack_ok	平台确认里程碑已提交并留存回执截图	DELIVERED_PENDING_ACCEPTANCE	启动验收超时追踪器
DELIVERED_PENDING_ACCEPTANCE	revision_asked	客户提出修改意见	REVISION_TRIAGE	与 sow_hash 逐条比对：范围内回 PROD_BUILDING，超范围转增项报价
DELIVERED_PENDING_ACCEPTANCE	payment_released	平台确认验收并释放款项	ACCEPTED_CLOSED	清理沙盒，结算真实净利润与 TPRT 指标
任意活跃状态	dispute_or_ban_alert	触发平台纠纷、退款申请或账号异常通知	DISPUTE_FROZEN	全局冻结该单所有自动化动作，P0 告警人工介入
三、 核心交接边界：SOW 需求冻结合约
外部客户沟通高度非结构化，而内部生产流水线需要确定性输入。Gate 2 产出的 sow_contract.json 是两者的唯一解耦面：下游流水线不允许读取原始聊天记录猜测需求，只认这份合约。

JSON

Tree

Code

{

Copy path
job_id
:
"job_20261223_upw_9481"

Copy path
source
:
"upwork"

Copy path
external_id
:
"187104922810"

Copy path
sow_version
:
1

Copy path
sow_hash
:
"sha256:9f84c2e1...a7b0"

Copy path
escrow_verified
:
true

Copy path
contract_value_usd
:
450

Copy path

deliverables
:
[

Copy path

0
:
{

Copy path
id
:
"deliv_1"

Copy path
type
:
"cli_tool"

Copy path
description
:
"CSV to Postgres incremental sync CLI in Python 3.12 with idempotent upsert"

Copy path
artifact_path
:
"dist/sync-cli.tar.gz"

Copy path

acceptance_criteria
:
[

Copy path

0
:
{

Copy path
id
:
"ac_1"

Copy path
kind
:
"pytest"

Copy path
command
:
"pytest tests/test_upsert_idempotency.py -q"

Copy path
expected
:
"exit_code == 0"

Copy path

1
:
{

Copy path
id
:
"ac_2"

Copy path
kind
:
"benchmark"

Copy path
metric
:
"rows_per_sec"

Copy path
threshold
:
"min_5000_on_sample_fixture"

Copy path

out_of_scope
:
[

Copy path
0
:
"Production AWS RDS VPC deployment"

Copy path
1
:
"Custom web dashboard UI"

Copy path

production_budget
:
{

Copy path
max_tokens
:
600000

Copy path
max_verify_retries
:
3

Copy path
hard_deadline_utc
:
"2026-12-26T12:00:00Z"

Copy path
approved_by
:
"human_operator"

Copy path
approved_at_utc
:
"2026-12-23T11:30:00Z"

Copy path
四、 四层独立异常熔断机制（Circuit Breakers）
为了防止单一异常演变成封号、资金失血或死循环烧 Token，系统必须维护 4 组相互独立的熔断器，采用标准的 CLOSED（正常）→ OPEN（熔断挂起）→ HALF_OPEN（人工确认后低频试探）三态模型。

1. 平台风控与 OS Agent 熔断（保护主账号资产）
触发条件：

fusion-osagent 连续 2 次检测到 Cloudflare 质询页、滑块验证码、异常登录重定向或账号受限提示。

目标页面关键 DOM / Accessibility Tree 锚点缺失，视觉兜底置信度低于阈值。

单账号写入频率接近安全红线（例如主号 1 小时内投标或发信超过预设阈值）。

熔断动作：

按平台维度立即置为 OPEN，暂停该平台所有 fusion-osagent 任务（包括只读采集与投标）。

严禁自动重试或暴力过码：保留现场截图与页面 HTML 快照，向管理员发送 P0 告警，必须人工登录检查账号状态并手工复位为 HALF_OPEN。

2. 经济账与配额熔断（保护现金流与 ROI）
触发条件：

两阶段预算账本余额不足（Connects 剩余低于安全水位，或当日/单月 LLM Token 预算触顶）。

连续 N 次投标（如连续 15 单）零回复，或近 7 天平均单笔获客成本超过历史均值的 1.5 倍（说明筛选模型漂移或报价失真）。

PROD_BUILDING 阶段实际 Token 消耗达到 contract_value_usd 折算毛利底线（例如超过合同额的 20%）。

熔断动作：

自动降级系统至 Read-Only 模式：允许继续采集和打分，但阻断所有 GATE1_AWAITING_BID_APPROVAL → BID_SUBMITTING 流转。

生产中触发毛利熔断时，立即挂起任务转入 PROD_ESCALATED，避免为了一个 $300 的单子烧掉 $100 算力或无限返工。

3. 沙盒生产与验证熔断（保护代码质量与宿主机安全）
触发条件：

PROD_VERIFYING 连续失败达到 max_verify_retries（建议设为 3 次），或相邻两次修复的报错指纹完全相同（判定为模型陷入死循环）。

沙盒容器触发 OOM、单步超时、尝试越权访问宿主机文件，或在 --network=none 环境下产生异常外联请求。

最终交付物扫描检出疑似 API Key、本地绝对路径或未授权 GPL 依赖。

熔断动作：

强制终止容器并回收算力租约，状态切入 PROD_ESCALATED，保留 Git Worktree 分支与完整测试日志供人工排障。

绝对禁止“跳过失败用例强行打包”：未通过 acceptance_criteria 的构建在状态机层没有通往 ARTIFACT_PACKAGED 的合法边。

4. 商业纠纷与需求蔓延熔断（保护口碑与 JSS 评分）
触发条件：

平台侧检测到 Dispute（争议）、Refund Request（退款请求）、Contract Paused（合约暂停）或 Escrow 未注资。

REVISION_TRIAGE 阶段比对客户修改意见，发现涉及 out_of_scope 清单内容，或返工次数超过 2 轮。

BID_SUBMITTING / DELIVERING 状态超过 Watchdog TTL（例如 120 秒）未收到明确回执。

熔断动作：

纠纷类立即触发单任务 DISPUTE_FROZEN，立刻切断该任务对 fusion-osagent 的所有发信与提交权限，防止 AI 回复产生不利法律/平台仲裁证据。

需求蔓延类自动转入 CHANGE_ORDER_REQUIRED，由内部流水线草拟增项报价与新里程碑方案，交人工与客户协商；协商一致后必须生成 sow_version: 2 与新的 sow_hash 才能重新拉起生产。

写操作超时类一律进入 *_MANUAL_VERIFY 人工核对态，绝不依赖普通重试机制二次点击提交按钮。

五、 工程落地时的两个关键防坑细节
写操作必须采用“本地事务出箱（Outbox）+ 外部幂等核验”
状态机决定进入 BID_SUBMITTING 或 DELIVERING 时，先在本地事务中写入 Outbox 指令与唯一 idempotency_key。fusion-osagent 在点击提交前，必须先检查目标项目页面是否已存在己方投标记录或已提交的里程碑回执；若已存在则直接回写成功，杜绝因为进程崩溃重启导致的“重复投标扣两次 Connects”或“重复交稿”。

明确隔离只读与写操作队列
把 fusion-osagent 的执行器拆成两个独立 Worker 池：scout_pool（绑定只读观察小号，高并发容忍、只执行列表与详情读取）和 operator_pool（绑定受控执行环境，单并发串行执行、强依赖 Gate 1–3 审批令牌）。即便 scout_pool 因目标网站改版全部熔断，也不会影响已在生产和交付通道中的订单正常履约。
