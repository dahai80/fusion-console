# Auto Business V2.2.1 · 01 平台权限与数据保留

[修订稿](../auto-business-v2.2-design.md) · `factory-ai` 管理策略，执行器和模型网关各自强制校验。

## 每动作策略

`AccessPolicy` 按 `tenant, platform, account, channel, action, version` 版本化，保存 `mode, allowed_origins, allowed_fields, retention_days, model_scope, quota, evidence_ref, reviewed_by, reviewed_at, expires_at, revoked_at`。`disabled / manual / read / prepare / execute` 不跨动作继承。平台许可、本人审批、资源归属和真实能力缺一不可。自动化未获准时只保留允许的人工路径。

领取、交接和 [BeginDispatch](operation-recovery.md) 均核验策略。撤销后不继续操作；只读许可也撤销时只能让本人提供允许保存的凭证。共享邮箱跳过规则见 [07](resource-ownership.md)。

## 单一生效版本

以下是独立验证用的策略键投影。用显式发布状态限制至多一个当前版本，不在部分索引里使用动态时间。

```sql
CREATE TABLE access_policy (
    tenant_id TEXT NOT NULL,
    platform TEXT NOT NULL,
    account_id TEXT NOT NULL,
    channel TEXT NOT NULL,
    action TEXT NOT NULL,
    version INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('draft', 'active', 'retired', 'revoked')),
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (tenant_id, platform, account_id, channel, action, version)
);
CREATE UNIQUE INDEX one_active_policy
    ON access_policy(tenant_id, platform, account_id, channel, action)
    WHERE status = 'active';
```

发布以预期版本为条件，在同一短事务先退役原版本、再激活新版本，失败整体回滚。每次使用要求 `active`、未撤销且 `expires_at` 严格晚于当前 UTC 秒。过期即拒绝，不等清理任务，不回退历史版本。

## 模型使用范围

P1 人工试点不调用 `run.dispatch`。仅导入已经确认公开、允许复用的材料；使用模型还须所有实际可达路由及缓存均获准。公开不等于许可。网关强绑定就绪前，`no_llm`、严格本机限定、范围未知或含受限数据的来源在试点导入前拦下，不上传、不自动处理。可由本人在原站处置。无法核实路由时禁模型，仅对获准材料用人工与确定性规则。下列约束适用于所有受管派工。

- `run.dispatch` 固定 `tenant, run_id, policy_version, model_scope, allowed_backends`，来源与合同取权限交集。任务、子任务、摘要、重试及所有模型请求继承，不得扩大。只允许通过受控网关出站，禁止直接调供应商。网关从可信任务绑定复核；缺失、伪造、过期、能力未启用或请求标签与绑定冲突一律拒绝。
- `no_llm`：调度前即禁止构造模型请求，网关二次拒绝，不把原文送去判断是否可用模型。`local_only`：复用 `X-Fusion-Privacy: local_only`，核实隐私约束实际生效；若要求本机 MLX，还须限定具体本机后端，不允许可信局域网代替本机。任何重试或降级都不能转云端。其他模式仅允许明确列出的后端。
- 现有网关开关与 Header 不是强制任务绑定的证明。上线测试包含删除标签、改写标签、节点不可用和重试，均须验证无未授权出站。不能落实时走人工或纯规则处理。

- 策略要求 `no_cache` 时，网关和实际推理端都必须禁用响应缓存、跨请求前缀复用和持久 KV，验证重试与备用节点同样生效。不能证明不留存就不送该材料。既有副本按下述期限清理。

## 保留、保全与清理

SQLite 优先只存引用与必要字段，不把原文复制进日志、全文索引或事件。必须存敏感字段时，写连接预先开启并核验 `PRAGMA secure_delete=ON`。清理覆盖索引副本、历史空闲页、WAL、缓存、快照与备份；在维护窗口排空旧读者，核验 checkpoint 与 WAL 截断，必要时重建库。备份隔离到期销毁，恢复后先重放清除记录再开放。逻辑删除、页覆盖和截断均不能证明 SSD 或快照物理擦除；无法满足期限则禁止落盘。

默认按字段和用途最短期限保存。合同活跃、款项未清、争议或适用的冲正窗口触发保全评估。只在有合法依据的范围内设置 `hold_type, basis_ref, owner, review_at, expires_at`；不假定固定天数或无限延期。与强制删除期限冲突时暂停相关自动处理，交授权负责人在期限内裁决，不能用内部保全覆盖法定义务。

清理前复核所有引用、授权和保全。先登记待清除，再幂等删除原文、派生副本及到期备份，确认后写墓碑 `purged_at, original_sha256, policy_version, purge_reason`，摘要也仅在允许保留时存储。审计事件不含敏感正文。中断后恢复清理；回放能区分合法清除、清理未完成和无记录丢失。共享内容还有合法保全引用时，不得破坏该引用，也不得继续向已撤权方提供访问。
