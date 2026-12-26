# Auto Business V2.2.1 · 06 执行能力与回执

[修订稿](../auto-business-v2.2-design.md) · 按执行器版本、动作、环境记录 `unsupported / unverified / verified`、验证时间和依据。只有许可与实测均有效才执行；升级、页面漂移或探测失败即暂停复验。

## GUI 每租约独立子进程

- `fusion-osagent` Supervisor 只管理授权和生命周期，禁止在自身线程池运行商业桌面动作。每个活动 GUI 租约用 `spawn` 启动独立短命 Worker，`start_new_session=True` 建专属进程组。Worker 不能复用到下一租约，禁止让可持续输入的后代脱离监管。每步核验会话、账号、窗口、焦点、动作与代次。
- 正常退出也要回收。超时、崩溃或心跳丢失，先撤销后续输入权限、隔离会话，再仅对已核实归属的专属 PGID 请求 `SIGTERM`，宽限后必要时 `SIGKILL`。`waitpid` 只证明直接子进程退出，另核实进程组和实际动作执行端均已静止，不杀共享桌面、用户浏览器或无关服务。
- 线程超时、进程死亡均不能撤回已排队的输入和在途请求。不确定时按 [04](operation-recovery.md) 待核；按 [07](resource-ownership.md) 保持桌面 `quarantined`。登录、验证和接管由本人执行，不抢焦点、不绕过限制。专用活动桌面或经实测 VM 才可用，快速用户切换不等于隔离。

## 在实际执行端撤销排队动作

- 受管 App、浏览器实例和会话只能由 Supervisor 创建、登记与销毁。短命 Worker 禁止通过 `open`、`NSWorkspace`、LaunchServices 或其他途径启动常驻 App；只提交经授权的单步命令。无法限制下游执行范围则能力为 `unsupported`。
- 每条命令携带 `session_id, epoch, lease_id, operation_id, step_id, expires_at`。`fusion-browser` 和实际 AX/输入端在入队、出队及产生副作用前核对当前代次、租约和目标，重复步骤不重放。执行端重启后旧队列默认失效。
- Supervisor 撤销时先封禁旧代次，再向所有下游发送幂等 `Cancel`。执行端持久拒绝旧代次、清空未执行步骤，区分已取消、已执行和结果未知。即使 Worker 已退出，缺下游确认或有在途结果未知也保持会话隔离。不得把取消应答视为平台未收到请求。

验收：常驻浏览器暂停出队，排入动作后终止 Worker 并撤销租约，再恢复出队；旧步骤执行次数为零。若动作已发出则只核对。

## 回执标准

| 动作 | 最低证据 |
|---|---|
| 投标 | 有效非空投标 ID（Freelancer 为正整数），与己方账号、项目和报价匹配；HTTP 成功不够 |
| 选择文件 | 回读选择与批准制品匹配，不等于上传。当前 `fusion-browser` 的 `DOM.setFileInputFiles` 只返回空确认，记 `unsupported` |
| 上传 | `artifact_uploaded` 需匹配目标的远端附件凭证，不能用本地 ZIP、截图或成功提示替代 |
| 正式交付 | `delivery_submitted` 需满足平台制品要求和正式提交凭证。附件已确认后不可重复上传 |
| 通知、验收、到账 | `message_sent`、`client_accepted`、`payment_confirmed` 各自取证，互不替代 |

验收：自有测试站注入空成功、错误附件、失焦、线程超时后迟到点击、上传成功但正式提交失败。不得重复提交或虚报交付；同机获准只读任务不受 GUI 隔离影响。
