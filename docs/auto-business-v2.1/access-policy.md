# Auto Business V2.1 · 01 平台权限与撤销

[设计基线](../auto-business-v2-design.md) · `factory-ai` 决策，Console 展示依据，执行端再次核对。

## AccessPolicy

- 主键：`tenant, platform, account, channel, action, version`。每个动作单独授权，不从读取推导上传或提交。
- 约束：`mode` 取 `disabled / manual / read / prepare / execute`，另存 `allowed_origins, allowed_fields, retention_days, model_scope, quota`。模式只作用于指定动作，不按大小继承权限。
- 证据：`evidence_ref, reviewed_by, reviewed_at, expires_at, revoked_at`。保留旧版本供审计；操作记录固定策略版本。
- 对平台操作必须同时满足有效策略、真实执行能力、资源归属和该动作所需的本人审批。缺许可时禁止自动访问；人工路径也必须符合使用和保存条款。

## 变更与验收

领取、交接及实际外发前重验。过期、撤销、目标变化或版本不符，尚未执行则阻断并作废旧审批；可能已执行则保留预占，进入 `manual_verify`。若读取许可也被撤销，只能由本人提供获准保留的凭证。

验收：只读账号无法代填；代填授权不能提交；审批后换账号被拒；撤销后不继续点击。邮件始终只读，不代聊、不操作资金，任何模式都不允许自动批量投标。
