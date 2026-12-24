# Auto Business V2.2.1 · 02 商业存储与账本

[修订稿](../auto-business-v2.2-design.md) · `factory-ai` 目标约束。以下 SQLite 最小示例可独立验证互斥，不是生产迁移或完整状态转换器。

## 互斥按业务对象，不按页面状态

```sql
CREATE TABLE bid_intent (
    id TEXT PRIMARY KEY NOT NULL,
    tenant_id TEXT NOT NULL,
    opportunity_id TEXT NOT NULL,
    account_id TEXT NOT NULL,
    prior_intent_id TEXT CHECK (prior_intent_id <> id),
    state TEXT NOT NULL CHECK (state IN (
        'approved', 'submitted', 'awarded', 'rejected', 'expired', 'lost', 'withdrawn', 'abandoned'
    )),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, opportunity_id, id),
    FOREIGN KEY (tenant_id, opportunity_id, prior_intent_id)
        REFERENCES bid_intent(tenant_id, opportunity_id, id)
);
CREATE UNIQUE INDEX one_active_bid ON bid_intent(tenant_id, opportunity_id)
    WHERE state NOT IN ('rejected', 'expired', 'lost', 'withdrawn', 'abandoned');

CREATE TABLE delivery_intent (
    id TEXT PRIMARY KEY NOT NULL,
    tenant_id TEXT NOT NULL,
    milestone_id TEXT NOT NULL,
    delivery_round INTEGER NOT NULL CHECK (delivery_round > 0),
    state TEXT NOT NULL CHECK (state IN (
        'draft', 'awaiting_delivery', 'artifact_uploaded', 'pending_acceptance',
        'change_review', 'rejected', 'withdrawn', 'client_accepted'
    )),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, milestone_id, delivery_round)
);
CREATE UNIQUE INDEX one_active_delivery ON delivery_intent(tenant_id, milestone_id)
    WHERE state NOT IN ('rejected', 'withdrawn');

CREATE TABLE external_action_intent (
    id TEXT PRIMARY KEY NOT NULL,
    tenant_id TEXT NOT NULL,
    target_ref TEXT NOT NULL,
    action_type TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('approved', 'completed', 'abandoned')),
    UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX one_external_action ON external_action_intent(tenant_id, target_ref, action_type)
    WHERE state <> 'abandoned';

CREATE TABLE operation (
    id TEXT PRIMARY KEY NOT NULL,
    tenant_id TEXT NOT NULL,
    bid_id TEXT,
    delivery_id TEXT,
    external_id TEXT,
    action_key TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN (
        'reserved', 'preflight_check', 'awaiting_manual_submit', 'manual_handoff_in_progress',
        'dispatch_started', 'manual_verify', 'aborted_preflight', 'confirmed_not_sent', 'succeeded'
    )),
    CHECK ((bid_id IS NOT NULL) + (delivery_id IS NOT NULL) + (external_id IS NOT NULL) = 1),
    FOREIGN KEY (tenant_id, bid_id) REFERENCES bid_intent(tenant_id, id),
    FOREIGN KEY (tenant_id, delivery_id) REFERENCES delivery_intent(tenant_id, id),
    FOREIGN KEY (tenant_id, external_id) REFERENCES external_action_intent(tenant_id, id)
);
CREATE UNIQUE INDEX one_live_operation ON operation(tenant_id, bid_id IS NOT NULL,
    delivery_id IS NOT NULL, coalesce(bid_id, delivery_id, external_id))
    WHERE state NOT IN ('aborted_preflight', 'confirmed_not_sent', 'succeeded');
CREATE UNIQUE INDEX one_effect ON operation(tenant_id, action_key)
    WHERE state NOT IN ('aborted_preflight', 'confirmed_not_sent');

CREATE TABLE production_run (
    run_id TEXT PRIMARY KEY NOT NULL,
    tenant_id TEXT NOT NULL,
    milestone_id TEXT NOT NULL,
    contract_version INTEGER NOT NULL,
    build_version INTEGER NOT NULL,
    UNIQUE (tenant_id, milestone_id, contract_version, build_version)
);
```

- 使用非空、已归一的内部键。`negotiating` 属商机，`offer_received` 属合同；投标仍为 `submitted`，`awarded` 持续阻止重投。新枚举默认互斥。终态只能按有证据的允许转换写入，审批超时不是远端投标过期。
- `client_accepted` 为不可回退终态，仍占唯一槽位；只有有据拒收或撤回可开新轮，轮次号不复用。变更范围另建里程碑。开启外键；写入口禁止删除或覆盖历史。创建动作和关闭意图必须在同一写串行边界校验父状态、版本与未决动作，未决未清不得释放父锁，已验收不得再建交付动作。索引不替代转换检查。
- `operation.id` 即 `operation_id`。每次只关联同租户一个意图；按意图类型及 ID 互斥。服务端用规范化目标、意图、动作及受批业务对象生成稳定 `action_key`，不含审批或尝试编号。上传、正式提交、通知各自独立。一次上传成功、提交前检失败时，原轮仍为 `artifact_uploaded`；重过 G3 后绑定原附件，新建提交动作，不重传、不开新轮。`succeeded` 保留效果键，失败重审才可再试。
- 本人明确放弃、确认未发且无未决动作才允许 `abandoned`；重投须平台允许、同租户同商机前序引用及新 G1。`external_action_intent` 用平台规范目标区分订单确认记录、悬赏认领、推送指定版本、创建 PR，完成仍防重。外部签约、认领和发布不因建表获准。悬赏按仓库与 Issue 归一到唯一工作里程碑，不能靠换账号或重建本地 ID 重派。

## 原子性与证据

沿用 WAL、外键和忙等待。写池串行、读池分离，先排查嵌套取连接；逐连接核验关键写入 `synchronous=FULL`。审计驱动事务模式，写事务用版本条件更新，检查受影响行数。网络、模型、桌面和业务文件 I/O 全在事务外。

证据先在同文件系统、同隔离域独占创建 `.tmp`，写完校验长度和 SHA-256，`fsync` 文件，原子发布到摘要路径（禁止覆盖），同步父目录后才提交引用。目标已存在须重验，损坏则隔离报错。任一步失败不推进游标；仅回收无引用、无保全且超宽限期的孤儿文件。按 [01](access-policy.md) 区分合法清除和意外丢失。

采集事务提交证据引用、首见事件和游标。审批事务消费一次授权、创建或复用意图、预占各资产、写操作与事件。仅机器通道写受控 Outbox；按 [04](operation-recovery.md) 分别提交 `BeginDispatch` 或 `BeginManualHandoff`。回执事务按凭证去重，原子更新操作、业务状态、账本、事件及 Outbox。事件保留 `event_id, aggregate_id, version, operation_id, type, occurred_at, evidence_ref`，聚合版本唯一；手动和定时入口共享事实去重键。

## 预算按资产和生命周期冲销

- `acquisition_pool` 按租户、资产和日/月 `period_id` 管获客；`contract_fulfillment_pool` 按租户、资产、合同和里程碑生命周期挂账，不跨月重置。实际支出按发生时间报表，迟到结算不改历史事件。美元美分、平台账号配额次数、Token 分账，不可互抵，同一操作全部预占或全部回滚。合同应收不当作预算。
- 保存 `reservation_id, operation_id, pool_ref, asset, reserved_units`；货币腿另存 `orig_amount_minor, orig_currency, reserved_usd_minor, fx_snapshot_id`。先取有效报价；不可用时仅在策略允许下使用不超过 72 小时的缓存并标 `fx_provisional`，或由本人在 G1 确认有来源、时间及期限的快照。都缺失则只阻断需换汇的原子操作，不阻断独立纯配额动作或原币报价。禁止拆单规避预算。按原池、原快照冲销，末笔吸收舍入尾差。
- `reserved_units = 累计 reservation_settle + 累计 reservation_release + 剩余冻结量`。每次增量实际成本按锁定汇率计算，先从剩余冻结量转 `reservation_settle`，超出部分独立记 `overrun_debit`，结清时只释放确认未用余额。超支允许可用额为负，熔断该池新增预占，不拒记成本。预占 6000、实耗 6350 美分：核销 6000、超支 350、释放 0、冻结余量 0，成本 6350。
- 实际汇差单记 `fx_adjustment`，不再算超支。已耗配额不因落标释放。按租户、来源事实 ID、预占分腿或结算对象与分录类型幂等记账，重复回执不重复核销；`payment_confirmed`、`post_paid_reversal` 追加不覆盖。

验收：预占 EUR 10.00 折 1,100 美分和 1 次额度；下周期结算实际支出 1,150 美分时原预占归零、原期预算消耗 1,100、汇兑损益 −50、额度消耗 1 次。若确认从未执行则只释放原期 1,100 与 1 次，不产生汇差。两种结果都不增加新周期可用额。
