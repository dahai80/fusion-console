// Pipeline prototype — config-driven stage machine. A pipeline (roles,
// stages, gate artifacts, task board, setup checklist) is fully described by
// a PipelineConfig: live data comes from the domain-factory control plane via
// GET /api/pipeline/state; when domain-factory is unreachable the embedded demo
// config keeps the GUI working (source "offline", Ruling 2).

import { api } from "../api";

import { tl } from "../i18n";
export type GateVerdict = "pass" | "reject";

export type PipelineGate = {
    artifact: string;
    verdict: GateVerdict;
    human?: boolean;
};

export type PipelineStage = {
    id: string;
    name: string;
    role: string;
    docs: string[];
    gate?: PipelineGate;
    desc?: string;
    entry?: string;
    exit?: string;
};

export type SetupItem = {
    id: string;
    name: string;
    desc?: string;
    how?: string[];
    refs?: string[];
    status: "pending" | "done";
    probe?: { status: "ok" | "fail"; at: string; detail?: string };
};

export type LeadSource = "email" | "platform" | "upload" | "manual";

export type LeadState = "intake" | "screening" | "quoting" | "rejected" | "lost";

export type PipelineLead = {
    id: string;
    title: string;
    source: LeadSource;
    state: LeadState;
    receivedAt: string;
    dedup?: "new" | "duplicate";
    attachments?: string[];
    body?: string;
    note?: string;
};

export type DocState = "pending" | "review" | "pass" | "reject";

export type PipelineTaskState = "running" | "gated" | "approval" | "done" | "rejected";

export type PipelineTask = {
    id: string;
    title: string;
    stageId: string;
    worker: string;
    state: PipelineTaskState;
    detail?: string;
    elapsed?: string;
    docs: Record<string, DocState>;
    quote?: { amount: string; margin?: string };
    project_id?: string;
    // When a done / rejected project ended (ISO); orders the done bar.
    finished_at?: string;
    // M3a per-task budget pause: the project's open stage overlay is paused
    // (stage.paused with no resume after it) — the 恢复 button wires on this.
    paused?: boolean;
    // M2 task 4: latest delivery still pending (not accepted, no transmit
    // receipt) + its G5a approval binding against the current artifact hash.
    delivery_id?: string;
    delivery_approved?: boolean;
    // M2 task 10: per-project runs attribution — latest run per stage for
    // THIS project (the config-level runs map is aggregated across projects).
    runs?: Record<string, PipelineRunStatus>;
};

// M1 run.list latest-per-stage summary (GET /api/pipeline/state).
export type PipelineRunStatus = {
    status: string;
    tokens_spent: number;
    error?: string;
    summary?: string;
};

export type PipelineConfig = {
    name: string;
    setup: SetupItem[];
    sources?: SourceConfig[];
    stages: PipelineStage[];
    tasks: PipelineTask[];
    leads?: PipelineLead[];
    runs?: Record<string, PipelineRunStatus>;
};

// M2 task 10: weekly commercial report ledger row (GET /api/pipeline/reports).
// sent_at is "" until the daemon's self-send to the operator address actually
// completed (sidecar down = artifact-only, fail-visible).
export type PipelineReport = {
    id: string;
    generated_at: string;
    sent_at: string;
};

export const leadSourceMeta: Record<LeadSource, { label: string; cls: string }> = {
    email: { get label() { return tl("邮箱"); }, cls: "bg-sky-100 text-sky-700 dark:bg-sky-900/40 dark:text-sky-300" },
    platform: { get label() { return tl("平台"); }, cls: "bg-violet-100 text-violet-700 dark:bg-violet-900/40 dark:text-violet-300" },
    upload: { get label() { return tl("上传"); }, cls: "bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300" },
    manual: { get label() { return tl("录入"); }, cls: "bg-zinc-200 text-zinc-700 dark:bg-zinc-800 dark:text-zinc-300" },
};

export const leadStateMeta: Record<LeadState, { label: string }> = {
    intake: { get label() { return tl("待筛选"); } },
    screening: { get label() { return tl("筛选中"); } },
    quoting: { get label() { return tl("工作量评估"); } },
    rejected: { get label() { return tl("已筛掉"); } },
    lost: { get label() { return tl("未中标"); } },
};

export type SourceKind = "chat" | "upload" | "email" | "folder";

export type SourceConfig = {
    id: string;
    kind: SourceKind;
    name: string;
    status: "ok" | "fail" | "pending";
    detail?: string;
    // M4: raw domain-factory source kind (email|platform|upload|manual) kept beside
    // the mapped prototype kind — the source browse tabs label with the domain-factory
    // vocabulary (邮箱/平台/上传/录入), which the chat/upload mapping collapses.
    kind_raw?: string;
};

export const sourceKindMeta: Record<SourceKind, { label: string; cls: string }> = {
    chat: { get label() { return tl("对话框录入"); }, cls: "bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300" },
    upload: { get label() { return tl("文件上传"); }, cls: "bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300" },
    email: { get label() { return tl("邮箱接入"); }, cls: "bg-sky-100 text-sky-700 dark:bg-sky-900/40 dark:text-sky-300" },
    folder: { get label() { return tl("文件夹同步"); }, cls: "bg-violet-100 text-violet-700 dark:bg-violet-900/40 dark:text-violet-300" },
};

// M4 S0 browse tab labels: domain-factory source kind vocabulary (rpc-sheet §4).
// Falls back to sourceKindMeta labels for demo sources without kind_raw.
export const browseKindLabel: Record<string, string> = {
    get email() { return tl("邮箱"); },
    get manual() { return tl("录入"); },
    get platform() { return tl("平台"); },
    get upload() { return tl("上传"); },
};

export const demoConfig: PipelineConfig = {
    name: "biz-delivery",
    setup: [
        {
            id: "P1", name: "需求源配置", status: "pending",
            desc: "五类需求入口全部在 GUI 配置：对话框录入、文件上传、邮箱接入（账号+密码，每个账号一个独立需求源，可加多个）、文件夹异步同步。添加源即注册 adapter 并探针，全部连通后 P1 才算就绪。",
            probe: { status: "ok", at: "14:20", detail: "4 个需求源已配置 · 邮箱 adapter 健康 · 凭证已解析" },
        },
        {
            id: "P2", name: "工程脚手架", status: "pending",
            desc: "工程先搭好：~/fusion/business/ 目录规范、ai-XXXX 项目模板（立项时自动套用）、docs/ 契约骨架、dahai80-business 私有仓创建约定。",
            how: [
                "建目录规范：ai-XXXX/{docs,src,deploy}，deploy 全 docker 化（Dockerfile + compose）",
                "准备 ai-XXXX 模板仓（含 docs/ 契约空文件与说明），立项时 req 复制生成",
                "确认 gh 对 dahai80-business 的建仓/推送权限（deploy key 或 gh auth）",
            ],
            refs: ["ai-XXXX-template/", "dahai80-business 权限"],
            probe: { status: "fail", at: "14:20", detail: "模板仓缺 deploy/（docker compose 未找到）— 探针失败，intake 保持关闭" },
        },
        {
            id: "P3", name: "团队绑定", status: "pending",
            desc: "五角色 worker 绑定：agent CLI（fusion-code headless）、provider（privacy: local-only 走 fusion-mlx，或显式授权云模型）、work_dir/repo、model 路由（rnd 大模型，valid 异家族小模型防互放过）。",
            how: [
                "console Agents > Workers 建 req / prd / rnd / valid / launch 五 worker",
                "rnd → fusion-code + 大模型（Qwen3.8-27B 或 8B+DSpine）；valid → 异家族 4B；其余聚合 4-8B 实例",
                "闭源仓 worker 勾 privacy: local-only（上云需显式授权）",
            ],
            refs: ["console Agents 页", "fusion-mlx#1743 映射"],
        },
        {
            id: "P4", name: "外发通道", status: "pending",
            desc: "报价回程通道：外部平台 OAuth（投标 API）、SMTP / gmail draft_mode（邮件回信）。均过审批卡，不批不发（fail-closed）。",
            how: [
                "注册外部接单平台 API 应用，OAuth 凭证入 keychain",
                "邮箱外发凭证配置（SMTP 或 gmail OAuth）",
                "审批卡接线 approvals / create_external（M2）",
            ],
            refs: ["外部平台 API keys", "fusion-channel outbox"],
        },
    ],
    sources: [
        { id: "SRC-1", kind: "chat", name: "对话框录入", status: "ok", detail: "内置通道 · 聊天页直接录入需求，即刻入队" },
        { id: "SRC-2", kind: "upload", name: "文件上传", status: "ok", detail: "内置 channel-file。控制台上传需求文档 / 附件，content-hash 去重" },
        { id: "SRC-3", kind: "email", name: "client@example.com", status: "ok", detail: "IMAP 轮询 5m · 凭证已入 keychain" },
        { id: "SRC-4", kind: "folder", name: "~/leads/inbox/", status: "ok", detail: "目录监听 · 新文件异步扫描入队，轮询 30s" },
    ],
    stages: [
        {
            id: "analyzed", name: "需求筛选", role: "req", docs: ["req-draft.md"],
            gate: { artifact: "review-s0.md", verdict: "pass", human: true },
            desc: "已配置的源（P1）把需求送进统一队列；req 按 req-policy 过滤：技术栈匹配、预算下限、排期可行性，给出接/不接结论与理由。",
            entry: "任一已启用源出现新需求",
            exit: "用户人工确认筛选结论（人工闸门）：值得投 → 进报价阶段；不接 → 归档 docs/rejected/",
        },
        {
            id: "quote_drafted", name: "工作量评估", role: "req", docs: ["work-estimate.md", "quote-ai-XXXX.md"],
            gate: { artifact: "quote-approval.md", verdict: "pass", human: true },
            desc: "干活之前先报价：req 粗估工作量 + 费率模板算价（参考 fusion-code #358 cost-per-task 遥测实证），生成报价单。用户批准后经对应源回程外发投标，等待中标。",
            entry: "需求筛选通过（review-s0.md verdict=pass）",
            exit: "用户批准报价（人工闸门，fail-closed）→ 外发投标 → 中标确认 → 进立项阶段；未中标 → 归档留痕",
        },
        {
            id: "building", name: "立项/PRD", role: "prd", docs: ["ai-XXXX-req.md", "prd.md", "archi-plan.md", "work-plan.md"],
            gate: { artifact: "review-prd.md", verdict: "pass" },
            desc: "中标后正式立项：套用 P2 脚手架建 ai-XXXX 仓（dahai80-business，闭源），req.md 沉淀需求；prd 输出 PRD、技术架构（必须逐条标注复用哪个 fusion-*，禁止重复造轮子）、详细工作计划（此时才能精确，报价阶段只做粗估）。",
            entry: "报价阶段中标确认",
            exit: "valid review 四份文档：PRD 可实现、archi-plan 复用映射完整、work-plan 拆解合理（与报价粗估偏差超阈值要回写复盘）",
        },
        {
            id: "builder_done", name: "开发", role: "rnd", docs: ["transcripts/"],
            gate: { artifact: "review-rnd.md", verdict: "pass" },
            desc: "rnd 按 work-plan 逐条交付，fusion-code headless 执行，per-task transcript 归档到 docs/transcripts/（artifact 端点聊天可回看）。一 issue 一 commit/PR。",
            entry: "立项阶段闸门通过（review-prd.md verdict=pass）",
            exit: "valid review 代码与 PR：符合 PRD、复用约束被遵守、publish audit 通过（commit+push+PR）",
        },
        {
            id: "delivery_verification", name: "验收测试", role: "launch", docs: ["acceptance-report.md"],
            gate: { artifact: "review-accept.md", verdict: "pass" },
            desc: "launch 用 docker 化部署（Dockerfile + compose），经 fusion-executor 执行 build/run，验收测试跑在 fusion-harness 沙箱，产出验收测试报告。",
            entry: "开发阶段闸门通过（review-rnd.md verdict=pass）",
            exit: "valid review acceptance-report.md：验收用例全过、部署可复现",
        },
        {
            id: "delivered", name: "交付/归档", role: "req", docs: ["delivery-package.md"],
            gate: { artifact: "delivery-confirm.md", verdict: "pass", human: true },
            desc: "按源回程交付（平台交付 / 邮件回执 / 直接交付客户），归档全过程文档与成本（tokens/工时），回写报价偏差复盘。",
            entry: "验收阶段闸门通过（review-accept.md verdict=pass）",
            exit: "客户确认收货（人工闸门）→ 项目归档 → 周报/复盘",
        },
    ],
    tasks: [
        {
            id: "ai-1024", title: "电商 ERP 对接", stageId: "builder_done", worker: "rnd", state: "running", elapsed: "42m",
            docs: { "ai-XXXX-req.md": "pass", "prd.md": "pass", "archi-plan.md": "pass", "work-plan.md": "pass", "review-prd.md": "pass", "review-rnd.md": "review", "transcripts/": "pending" },
        },
        {
            id: "ai-1023", title: "会员小程序", stageId: "quote_drafted", worker: "req", state: "approval",
            detail: "报价待人工批准，批准后外发投标",
            docs: { "req-draft.md": "pass", "work-estimate.md": "pass", "quote-ai-XXXX.md": "review" },
            quote: { amount: "$2,400", margin: "38%" },
        },
        {
            id: "ai-1021", title: "品牌官网", stageId: "delivery_verification", worker: "launch", state: "running", elapsed: "62m",
            docs: { "ai-XXXX-req.md": "pass", "prd.md": "pass", "archi-plan.md": "pass", "work-plan.md": "pass", "review-prd.md": "pass", "review-rnd.md": "pass", "acceptance-report.md": "review" },
        },
        {
            id: "ai-1020", title: "数据爬虫", stageId: "analyzed", worker: "req", state: "rejected",
            detail: "rejected · 预算不足（req-policy.md 下限）",
            docs: { "req-draft.md": "reject" },
        },
    ],
    leads: [
        { id: "LD-104", title: "ERP 二期：对账模块", source: "email", state: "quoting", receivedAt: "14:02", dedup: "new" },
        { id: "LD-103", title: "小程序需求文档 v2（客户回件）", source: "upload", state: "screening", receivedAt: "13:47", dedup: "duplicate", note: "与 LD-098 内容哈希重复，已合并线索" },
        { id: "LD-102", title: "品牌官网改版询价", source: "platform", state: "intake", receivedAt: "13:31", dedup: "new" },
        { id: "LD-101", title: "数据爬虫需求（预算不足）", source: "manual", state: "rejected", receivedAt: "11:20", dedup: "new", note: "预算低于 req-policy 下限，归档 docs/rejected/" },
    ],
};

export type PipelineSource = "api" | "offline";

export async function loadPipelineConfig(): Promise<{ config: PipelineConfig; source: PipelineSource }> {
    try {
        const res = await api.pipelineState();
        const cfg = res.config as Partial<PipelineConfig> | undefined;
        if (res.source === "api" && cfg && Array.isArray(cfg.stages) && Array.isArray(cfg.tasks)) {
            return { config: cfg as PipelineConfig, source: "api" };
        }
    } catch {
        // domain-factory unreachable / transport failure — fall through to the embedded demo config
    }
    return { config: demoConfig, source: "offline" };
}
