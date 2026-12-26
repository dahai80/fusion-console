# 海外 Freelancer 类平台盘点与自动化经营策略

日期:2026-12-26
范围:freelancer.com 之外的海外接单平台,评估接入 factory_ring(`工厂商业环`)的可行性
结论先行:见 §5 优先级矩阵

## 1. 平台分档清单

### A 档 — 官方支持程序化投标(可全自动接入)

| 平台 | API 面 | 抽成 | 备注 |
|---|---|---|---|
| **Freelancer.com** | 公开 REST API(api.freelancer.com,OAuth2),projects/bids/contests/messages 全覆盖,官方 SDK:Python/Node/PHP/.NET | 10%(或 $5 最低) | 唯一官方支持程序化投标的主流平台。但 T&C 要求 bot 经官方白名单授权("accessing the Freelancer API without permission"违规)——已接入的 console `businessbids.go` 属白名单诉求范围 |
| **Braintrust**(Web3/人才网络) | 有 API/Webhook 面 | 人才 0%,客户端 ~10% | 非传统竞标制,项目邀请制;可做只读 scout + 邀请响应 |

### B 档 — 只读 API(可自动 scout,投标必须人工)

| 平台 | API 面 | 抽成 | 备注 |
|---|---|---|---|
| **Upwork** | GraphQL API(jobs search/offers/contracts/messaging);**明确禁止 API 投标** | 10% flat + Connects 竞标付费 | 经营者决策(2026-12-26):**成本过高降级**——10% 抽成 + Connects 军备竞赛,单均获客成本全表最高;不投入接入,见 §5 |
| **PeoplePerHour** | 有限 API(offerings/orders/users),无投标端点 | 服务费分层 | 欧洲市场,只读 scout 可行 |
| **Guru** | 基础 API(workroom/invoice 查询),无投标 | ~5-9% 按会员档 | 只读面太薄,优先级低 |
| **聚合器**(Adzuna、Jooble、Theirstack 等 job board API) | RSS/API 关键词订阅 | — | 零投标能力,纯 scout 货架:多平台线索汇入统一 admit 门 |

### C 档 — 无 API(灰区自动化,不接)

| 平台 | 现状 | 备注 |
|---|---|---|
| **Fiverr** | 无卖方 API;2025 末 Gig Products API 仅限企业伙伴 | 一切"bots"均违反 ToS,封号风险。不接 |
| **Toptal** | 无自助 API,邀请审核制 | 模式不匹配(高端猎头式),不接 |
| **Malt** | 欧洲强(法/德/西),抽成 ~10% 起,无公开投标 API | 只读爬取违反 ToS;暂不接,观察官方面 |
| **Contra** | 0% 抽成,无公开 API | 规模小;人工运营观察 |
| **Legiit / SEOClerks** | SEO/营销垂类,~10% 抽成,无 API | 垂类窄,暂缓 |

## 2. 合规红线(ToS 实证)

- **Upwork**:API 条款原文禁止"automated posting of jobs, sending of proposals, or sending of messages"及一切 scraping/harvesting;AI 批量投递政策同样禁止。执行:轻则 24h 停号,重则封号;主动监测 JobsBitez/WorkerBee 类工具。
- **Freelancer.com**:T&C 禁止批量 spam 投标、bot 操纵平台活动、多账号;**API 自动化需官方白名单**。违规罚没余额 20%(上限 $100)+ 停号。
- **通用结论**:所有主流平台的"自动投标 bot"都踩 ToS;安全区只有两种形态——①官方 API + 白名单授权的投标(Freelancer.com 独此一家);②只读 scout + **人工投标**(任何平台都合法)。

**本系统现状恰好踩在安全区**:factory_ring 设计为 G1 人工审批后才投标、禁止批量/定时投标、邮件只读 IMAP——这不仅是商业审慎,也是平台合规的必要形态。

## 3. 自动化经营策略(factory_ring 映射)

factory_ring 8 环对平台的适配:

| 环节 | 自动化边界 | 策略 |
|---|---|---|
| stage_scout | **全自动**(只读) | 多源聚合:Freelancer API(A 档)+ Upwork GraphQL 只读(B 档)+ 聚合器 API/RSS(B 档)+ 邮件 IMAP(现有)。统一线索格式入 factory-ai leads |
| stage_admit | **全自动**(guard 材料门) | scope 白名单 + 适配件类过滤,拒绝即记 evidence(blocked_scope 拒绝事件已有链上留痕) |
| gate_g1 | **人工 HITL** | 每项目授权,平台无关,不可绕过 |
| stage_bid | **半自动**:标书草稿 LLM 生成,提交按平台分档 | A 档 API 提交(白名单内);B 档生成草稿 → 人工粘贴/浏览器半自动;C 档不投标 |
| stage_build | **全自动**(agent 执行) | cowork/agent-studio 承接,预算闸门现有 |
| stage_deliver | **全自动** | 交付物走 artifact store + 平台交付 API(A 档)或人工上传(B 档) |
| stage_accept | **人工确认 + 自动记账** | 验收属商业决策;收款对账自动化 |
| stage_watch | **全自动**(只读) | 奖励/消息/评分轮询:A 档 API,其余邮件通知解析 |

核心原则:**自动化只做读取、过滤、草稿、执行;花钱的对外承诺(投标/交付/验收)永远有人批。** 平台分档决定"人批之后是 API 提交还是人工提交"。

## 4. 分平台接入策略

### Freelancer.com(现有,深挖)
- 现状:console `businessbids.go` 已接 API 投标(G1 门后),scout 走 API + 邮件。
- 动作:①向平台申请 API bot 白名单,把现有 G1 门形态备案为合规形态;②contest 赛道接入(API 支持);③watch 环补 messages/评分轮询。

### Upwork(降级:成本过高,仅被动观察)
- 现状:投标已排除(ToS 禁);经营者决策(2026-12-26):成本模型过贵——10% 抽成 + Connects 竞标付费 + boosted proposals 军备竞赛,单均获客成本显著高于 A 档;列为**非优先**,不做接入投入。
- 触发复核条件:费率政策放松或出现免费只读合法抓取面。在此之前线索获取走 §5 P1/P2 替代源。

### 聚合器货架(新增量,零风险)
- 动作:接 1-2 个聚合 API(Adzuna/Theirstack 类)+ RSS 关键词订阅,作为平台外 scout 源;线索统一走 guard admit,原创客平台接到哪单跟哪单。这是**边际成本最低的线索增量**,不需要任何平台谈判。

### Fiverr(反向模式:开店不接单)
- 无投标制;策略改为"gig 店铺 + 站内响应人工化"。自动化仅限:订单通知 → IMAP/邮件解析 → 建线索 → 人工响应。不做任何店内自动化。

### 暂不接(C 档)
- Toptal/Malt/Contra/Legiit:API 缺失或模式不匹配;文档留档,官方 API 出现再评估。

## 5. 优先级矩阵与落地路线

| 优先级 | 动作 | 理由 |
|---|---|---|
| P0 | Freelancer.com 白名单申请 + watch 环补齐 | 现有环的最短合规加固,10% 抽成已含在在途模式里 |
| P1 | 聚合器 API/RSS scout 源 2-3 个(Adzuna 免费档、Theirstack、Remotive/WeWorkRemotely RSS) | 零平台抽成(单子直签客户)、零谈判成本、零 ToS 风险;直签意味着 **0% 平台费**——对冲 Upwork 成本模型 |
| P2 | PeoplePerHour 只读 scout + 人工提案 | 抽成分层低于 Upwork,欧洲买家;只读接入合规 |
| P3 | Braintrust / Contra(0% 抽成)人工运营观察 | 无投标军备竞赛,高净值客户;量小但单均毛利最高 |
| P4 | Fiverr 店铺人工响应管线(邮件→线索) | 反向模式验证,不碰店内自动化;20% 抽成仅成交单发生 |
| 暂缓 | Upwork(成本)、其余 C 档 | Upwork 费率政策放松再评估;C 档等 API 面 |

成本模型对比(单笔 $1000 项目净得口径):

| 渠道 | 平台费 | 竞标成本 | 净得 |
|---|---|---|---|
| Freelancer.com | 10% | API 白名单后≈0 | $900 |
| 聚合器直签 | 0% | 订阅费摊薄≈0 | **$1000** |
| PeoplePerHour | 分层(约 7.5-20%) | 人工时间 | $800-925 |
| Braintrust/Contra | 0%(客户端付费) | 邀请制等待 | $1000 |
| Fiverr | 20% | — | $800 |
| Upwork | 10% + Connects 付费竞标 | 每提案 $0.15-6+,boost 军备竞赛 | **最低且不确定** |

落地载体:每接一源 = factory-ai 新 source connector(sources/*.yaml 已有 email/manual/platform/upload 四型,加 platform 类 connector)+ console 零改动(环不感知源数)。

## 6. 风险与护栏

1. **封号是单点故障**:同一平台多账号 = Freelancer.com 明令违规;每平台一账号,凭证走 keychain,不做账号池。
2. **白名单未批前,Freelancer.com 投标频率保守**:现有 G1 人工单发形态即护身符,不叠加任何批量/定时逻辑(系统已硬编码禁止)。
3. **平台抽成变化**:抽成表每季度核对一次(本文档 §1);竞标报价公式(`rates.yaml`)按平台净得重算。
4. **AI 内容披露**:Upwork/Fiverr 均要求披露 AI 生成内容;标书草稿人工审改后提交,保留审改记录。
5. **证据链**:每笔投标/交付在 fusion-evidence 留痕(已落地),纠纷时可自证合规。
6. **汇率/税务**:多币种收入走 factory-ai `rates.yaml` 记账;税务合规超出系统边界,人工处理。

## 7. 来源

- [Freelancer API 官方文档](https://developers.freelancer.com) — REST API、SDK、投标端点
- [Upwork API Terms of Use](https://developers.upwork.com) — 自动投标禁令原文
- [Upwork AI 政策](https://support.upwork.com) — AI/bot 批量投递限制
- [Freelancer.com T&C](https://www.freelancer.com/legal/terms) — bot 白名单与处罚条款
- 平台抽成:Fiverr 20% flat、Upwork 10% flat(2023 起)、Freelancer.com 10%/$5 最低、Guru 5-9% 分层、Malt ~10% 起、Contra/Braintrust 人才 0%(各平台官方费率页,2026-12 检索)
- 注:费率与条款随时间变化,接入前须复核当期官方页面;本文档费率为 2026-12 检索快照
