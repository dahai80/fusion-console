import { CheckCircle2, CircleDashed, Eye, Hourglass, Loader2, PauseCircle, XCircle } from "lucide-react";
import type { DocState, PipelineTaskState } from "./config";

export const stateMeta: Record<PipelineTaskState, { label: string; icon: typeof Loader2; cls: string }> = {
    running: { label: "运行中", icon: Loader2, cls: "text-indigo-500" },
    gated: { label: "闸门等待", icon: Hourglass, cls: "text-amber-500" },
    approval: { label: "审批", icon: PauseCircle, cls: "text-amber-500" },
    done: { label: "完成", icon: CheckCircle2, cls: "text-emerald-500" },
    rejected: { label: "已筛掉", icon: XCircle, cls: "text-zinc-400" },
};

export const docMeta: Record<DocState, { icon: typeof Loader2; cls: string; label: string }> = {
    pending: { icon: CircleDashed, cls: "text-zinc-400", label: "未产出" },
    review: { icon: Eye, cls: "text-indigo-500", label: "审中" },
    pass: { icon: CheckCircle2, cls: "text-emerald-500", label: "pass" },
    reject: { icon: XCircle, cls: "text-red-500", label: "打回" },
};

// Display-only stage labels: factory-ai M0 sends name = stage ID; the demo
// config carries real names, so a non-ID name always wins over the map.
const stageNameLabels: Record<string, string> = {
    S0: "需求筛选",
    S1: "工作量评估",
    S2: "立项PRD",
    S3: "开发",
    S4: "验收",
    S5: "交付归档",
};

export const stageLabelOf = (id: string, name?: string): string =>
    name && name !== id ? name : stageNameLabels[id] ?? id;
