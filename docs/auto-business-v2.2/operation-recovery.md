# Auto Business V2.2.1 · 04 外发恢复与人工升级

[修订稿](../auto-business-v2.2-design.md) · 以下状态只属于 [02](commercial-store.md) 的 `operation`。通道创建后不可变。投标必须本人逐项目确认，不允许定时、批量或队列自动投标。

## 公共前检

1. `reserved`：锁定本人本次审批、最终目标和预算，在同一事务创建或复用业务意图，建立独立操作并预占各项资产。已经成功的上传不因后续提交失败而回退。
2. `preflight_check` 只读核验账号、目标、已有记录、截止时间、额度、合同、执行能力及策略。按 [05](outbound-compliance.md) 对最终字节重检。受信记录绑定 `operation_id, channel, target, payload_hash, approval_id, policy_version, rules_version, contract_version, expected_version, epoch, verdict, valid_until`；机器另验 `lease_id`，人工另验已登录本人会话。自动保存、改技能和上传必须独立授权，不属于前检。
3. 两条通道均以短事务重读上述绑定，检查最新有效 `pass`、版本、预算、归属及未冻结状态。条件更新必须恰好一行，状态与审计同事务。冲突或提交结果未知时先读权威状态，失败调用者不能释放胜出者的预占。已有远端记录只核对，不再外发。

## 机器通道

`BeginDispatch` 只允许 `preflight_check` 变为 `dispatch_started`，同时写禁止重派标记。仅明确提交成功的当次执行者可在事务外立即执行一次。重复请求只返回状态，禁止传输层重试或换通道。平台支持时使用稳定幂等键。失焦、撤权立即停输入，已越过临界点则待核。

## 人工通道

- 前检通过后为 `awaiting_manual_submit`。查看、复制或打开原站只记预览，不记机器外发，不进入发送队列，不启动机器回执计时。本人明确确认未操作、无相反证据时可直接放弃，原子记 `aborted_preflight` 并释放未用预占。仅关闭窗口或超时不能推断未提交。
- 本人点击“去提交”时重跑最终检查；`BeginManualHandoff` 仅从 `awaiting_manual_submit` 条件进入 `manual_handoff_in_progress`，保留互斥、待回填，永不授予机器发送权。检查不通过则禁止交接。本人返回后提交原站凭证，按 [06](execution-capability.md) 核实。
- 若本人已在站外操作却未先点交接，直接登记已操作事实并核对，结果不明转 `manual_verify`。不倒签审批，不再提示提交。人工交接超出核对期限仍未知也转待核，无须证明不存在的机器进程已停。

## 恢复与升级

- 临界点前遇 `block / review`、权限失效或取消，只有确定未交接、无外部动作才可 `aborted_preflight` 并同事务释放本次未用预占。否则保留待核。重审使用原业务轮次、新操作 ID。
- `dispatch_started` 后租约失效、断网、空回执、超时或崩溃均转 `manual_verify`。两条路径待核时仅获准只读对账。确认成功记 `succeeded` 并只结算一次；明确未提交且机器路径已确认旧执行端停止时，记 `confirmed_not_sent`、冲销未用预占。再发须新审批。查无记录不是未执行证明。
- `bid_review / delivery_review` 到期退回重审。审批上限建议 2 小时且不晚于业务截止；机器回执等待建议 120 秒。每项待办指定 `owner`，审批设 `review_due_at`，机器设 `receipt_due_at`，人工交接和待核设 `reconcile_due_at`。通知失败保留未读，逾期升级，不自动结案。

验收：仅预览后项目关闭可确认放弃；已复制且结果不明不释放；双击交接只有一次成功；机器崩溃重启不补发；同一回执只结算一次。
