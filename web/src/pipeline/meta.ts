import { CheckCircle2, CircleDashed, Eye, Hourglass, Loader2, PauseCircle, XCircle } from "lucide-react";
import type { DocState, PipelineTaskState } from "./config";

import { tl } from "../i18n";
export const stateMeta: Record<PipelineTaskState, { label: string; icon: typeof Loader2; cls: string }> = {
    running: { get label() { return tl("运行中"); }, icon: Loader2, cls: "text-indigo-500" },
    gated: { get label() { return tl("闸门等待"); }, icon: Hourglass, cls: "text-amber-500" },
    approval: { get label() { return tl("审批"); }, icon: PauseCircle, cls: "text-amber-500" },
    done: { get label() { return tl("完成"); }, icon: CheckCircle2, cls: "text-emerald-500" },
    rejected: { get label() { return tl("已筛掉"); }, icon: XCircle, cls: "text-zinc-400" },
};

export const docMeta: Record<DocState, { icon: typeof Loader2; cls: string; label: string }> = {
    pending: { icon: CircleDashed, cls: "text-zinc-400", get label() { return tl("未产出"); } },
    review: { icon: Eye, cls: "text-indigo-500", get label() { return tl("审中"); } },
    pass: { icon: CheckCircle2, cls: "text-emerald-500", label: "pass" },
    reject: { icon: XCircle, cls: "text-red-500", get label() { return tl("打回"); } },
};

// Display-only stage labels: domain-factory M0 sends name = stage ID; the demo
// config carries real names, so a non-ID name always wins over the map.
const stageNameLabels: Record<string, string> = {
    get analyzed() { return tl("需求筛选"); },
    get quote_drafted() { return tl("工作量评估"); },
    get building() { return tl("立项PRD"); },
    get builder_done() { return tl("开发"); },
    get delivery_verification() { return tl("验收"); },
    get delivered() { return tl("交付归档"); },
};

export const stageLabelOf = (id: string, name?: string): string =>
    name && name !== id ? name : stageNameLabels[id] ?? id;
