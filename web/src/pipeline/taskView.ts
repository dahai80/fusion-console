import type { PipelineStage, PipelineTask } from "./config";

// One user-facing status per card. The daemon state machine has more
// states; the workbench only ever shows these five.
export type TaskKind = "ai" | "wait" | "stuck" | "idle" | "done" | "rejected";

export type TaskAction =
    | "approve" // pass the open stage's gate (or advance a gate-less stage)
    | "reject" // terminal: drop the requirement
    | "dispatch" // (re)start the stage's AI run
    | "resume" // clear a budget pause
    | "open"; // nothing to click inline, open the drawer

export type TaskView = {
    kind: TaskKind;
    label: string; // short card line
    reason?: string; // longer explanation (drawer / tooltip)
    primary?: TaskAction;
    approveText?: string;
    rejectText?: string;
    price?: boolean; // the approve carries an editable quote price
};

const ACTIVE = new Set(["running", "queued", "pending", "dispatched"]);
const FAILED = new Set(["error", "failed", "timeout", "cancelled"]);

// What the human decides at each seeded gate stage.
const gateAsk: Record<string, { label: string; approve: string; reject: string; price?: boolean }> = {
    S0: { label: "确认是否接单", approve: "接", reject: "不接" },
    S1: { label: "批准报价", approve: "批准报价", reject: "放弃", price: true },
    S3: { label: "确认开发结果", approve: "通过", reject: "终止" },
    S4: { label: "确认验收", approve: "通过", reject: "终止" },
    S5: { label: "确认交付", approve: "确认交付", reject: "终止" },
};

// Known agent-studio failures, in words that say what to do next.
const RUN_ERRORS: [RegExp, string][] = [
    [/privacy local-only: no local model/i, "这个角色设为仅本地，但没有可用的本地模型：在设置 → 团队里改成可用云模型，或接入本地网关后重试"],
    [/no (?:model|provider) (?:available|configured)/i, "执行团队没有可用的模型：在 Setup 页接入模型后重试"],
    [/budget|token cap/i, "这一阶段的 token 预算用完了"],
    [/timed? ?out|deadline exceeded/i, "执行超时：可在设置 → 团队里调大这个角色的超时后重试"],
    [/connection refused|no such file|socket/i, "执行团队服务没连上：系统状态里点修复后重试"],
];

export function humanRunError(raw: string): string {
    for (const [re, msg] of RUN_ERRORS) if (re.test(raw)) return msg;
    return raw;
}

function humanGateReason(raw: string | undefined): string {
    if (!raw || raw === "gate blocked" || /review verdict\s+"fail"/i.test(raw)) {
        return "自动评审没有通过，可重做当前阶段或前序阶段后重新评审";
    }
    return raw;
}

export function taskView(t: PipelineTask, stage: PipelineStage | undefined, roleLabel: string, stages?: PipelineStage[]): TaskView {
    if (t.state === "done") return { kind: "done", label: "已完成" };
    if (t.state === "rejected") return { kind: "rejected", label: "已终止", reason: t.detail };
    const run = t.runs?.[t.stageId];
    if (t.paused || run?.status === "capped") {
        return { kind: "stuck", label: "暂停：预算用完", reason: "这一阶段的 token 预算用完了，恢复后由你决定是否继续派工", primary: "resume" };
    }
    if (run && ACTIVE.has(run.status)) {
        return { kind: "ai", label: `AI 在做 · ${roleLabel}` };
    }
    const rework = Object.entries(t.runs ?? {}).find(([sid, r]) => sid !== t.stageId && ACTIVE.has(r.status));
    if (rework) {
        const reworkName = stages?.find((s) => s.id === rework[0])?.name ?? rework[0];
        return { kind: "ai", label: `AI 返工中 · ${reworkName}` };
    }
    if (run && FAILED.has(run.status)) {
        return { kind: "stuck", label: "卡住：AI 执行出错", reason: humanRunError(run.error || run.summary || "执行出错"), primary: "dispatch" };
    }
    if (t.state === "gated") {
        return { kind: "stuck", label: "卡住：评审没通过", reason: humanGateReason(t.detail), primary: "dispatch" };
    }
    if (t.state === "approval") {
        if (!run) return { kind: "idle", label: "待开始", reason: "这一阶段还没派工", primary: "dispatch" };
        const ask = gateAsk[t.stageId] ?? { label: "确认这一阶段", approve: "通过", reject: "终止" };
        return { kind: "wait", label: `等你：${ask.label}`, primary: "approve", approveText: ask.approve, rejectText: ask.reject, price: ask.price };
    }
    // gate-less stage
    if (!run) return { kind: "idle", label: "待开始", reason: "这一阶段还没派工", primary: "dispatch" };
    return {
        kind: "wait",
        label: `等你：${stage?.name ?? t.stageId}完成，进入下一阶段`,
        primary: "approve",
        approveText: "进入下一阶段",
        rejectText: "终止",
    };
}

export const kindTone: Record<TaskKind, { dot: string; ring: string; text: string }> = {
    ai: { dot: "bg-indigo-500", ring: "ring-indigo-200 dark:ring-indigo-900", text: "text-indigo-600 dark:text-indigo-300" },
    wait: { dot: "bg-amber-500", ring: "ring-amber-300 dark:ring-amber-800", text: "text-amber-700 dark:text-amber-300" },
    stuck: { dot: "bg-red-500", ring: "ring-red-300 dark:ring-red-900", text: "text-red-600 dark:text-red-400" },
    idle: { dot: "bg-zinc-400", ring: "ring-zinc-200 dark:ring-zinc-800", text: "text-zinc-500" },
    done: { dot: "bg-emerald-500", ring: "ring-zinc-200 dark:ring-zinc-800", text: "text-emerald-600" },
    rejected: { dot: "bg-zinc-300", ring: "ring-zinc-200 dark:ring-zinc-800", text: "text-zinc-400" },
};

export const fmtTokens = (n: number) => (n >= 1e6 ? `${(n / 1e6).toFixed(1)}M` : n >= 1e3 ? `${Math.round(n / 1e3)}k` : String(n));

export const totalTokens = (t: PipelineTask) => Object.values(t.runs ?? {}).reduce((a, r) => a + (r.tokens_spent || 0), 0);

// Audit event types -> plain words for the drawer timeline.
export const eventLabel: Record<string, string> = {
    "lead.created": "收到需求",
    "project.created": "立项",
    "stage.started": "进入阶段",
    "stage.completed": "完成阶段",
    "stage.paused": "预算暂停",
    "stage.resumed": "恢复",
    "gate.failed": "评审未通过",
    "gate.passed": "评审通过",
    "approval.requested": "请求审批",
    "approval.decided": "已审批",
    "run.dispatched": "派给 AI",
    "artifact.recorded": "产出文件",
    "review.submitted": "评审结论",
    "retro.recorded": "复盘记录",
    "run.started": "AI 开始",
    "run.finished": "AI 完成",
    "run.failed": "AI 出错",
    "outbound.drafted": "生成外发草稿",
    "outbound.sent": "已外发",
    "outbound.accepted": "客户确认",
    "project.archived": "归档",
    "project.rejected": "终止",
};
