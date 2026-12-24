# Auto Business V2.1 · 02 商业存储、唯一约束和账本

[设计基线](../auto-business-v2-design.md) · `factory-ai` 为迁移后的唯一商业写入者。以下为目标约束，不是可直接执行的迁移脚本。

## 事务边界

沿用 WAL、外键、忙等待。关键商业写连接采用 `synchronous=FULL`；读池独立，写操作串行。先排查嵌套取连接，事务内只使用同一事务句柄。需要提前获得写锁时验证驱动的 `BEGIN IMMEDIATE` 行为。每个连接均须验证配置。

1. 事务外获取并校验证据，按内容摘要暂存不可变文件。事务内只写引用、商机、首见事件和游标。崩溃后仅清理确认无引用且超过保留期的暂存文件。
2. 短事务校验 `expected_version`、消费审批、预占预算、创建唯一意图和 Outbox。外发前另一次短事务校验归属和版本，提交 `dispatch_started` 后才执行一次外部动作。
3. 事务外读取远端回执。短事务中按操作 ID 去重，写证据、事件、业务状态、结算和 Outbox 完成标志。严禁在写事务中等待文件、IMAP、HTTP、模型或桌面操作。

## 核心唯一约束示例

`bid_intent` 的索引列均为非空内部键。阶段用受限枚举，新增阶段须同步检查索引。一个意图可关联多个操作，但不能借新报价版本绕过原意图。

```sql
CREATE UNIQUE INDEX one_active_bid
    ON bid_intent(tenant_id, opportunity_id)
    WHERE state IN ('approved', 'reserved', 'awaiting_manual_submit',
                    'dispatch_started', 'manual_verify', 'submitted', 'awarded');
```

商机按业务空间和平台归一，索引默认连不同账号也互斥。投标结束后仅在平台允许、关联 `prior_intent_id` 并重新审批时可再投。交付意图按业务空间、里程碑、交付轮次唯一；上传、正式提交、通知各有独立操作 ID。

## 事件与账本

事件保存 `event_id, aggregate_id, version, operation_id, type, occurred_at, evidence_ref`，聚合版本唯一。核心事件：`lead_first_seen, approval_consumed, dispatch_started, manual_verify, bid_submitted, award_detected, builder_done, artifact_uploaded, delivery_submitted, client_accepted, payment_confirmed, post_paid_reversal`。手动与定时入口共用同一事件去重键。

预算预占、释放、实际支出、回款和冲正分别追加，保留币种及原币最小单位。冲正关联原结算，按外部凭证去重，不能覆盖历史。验收：并发双击、重启、重复到账通知和部分退款后，逐笔回放与余额一致；不确定外发仍占用额度。
