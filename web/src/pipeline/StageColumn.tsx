import { CheckCircle2, CircleDashed, GitBranch, UserRound, XCircle } from "lucide-react";
import { Card } from "../components/ui";
import { stageLabelOf, } from "./meta";
import type { PipelineConfig } from "./config";

type StageColumnProps = {
    config: PipelineConfig;
    mode: "prepare" | "run";
    setupId: string | null;
    stageId: string | null;
    col2Tab: "queue" | "tasks" | "reports" | "browse";
    selectedStageId: string | null;
    openSetup: (id: string) => void;
    openStage: (id: string) => void;
    openBrowse: () => void;
};

// StageColumn: column 1 — the prepare-mode setup flow (P1-P4) or the
// run-mode stage machine (S0-S5, S0 opening the per-source browse).
export default function StageColumn({ config, mode, setupId, stageId, col2Tab, selectedStageId, openSetup, openStage, openBrowse }: StageColumnProps) {
    return (
        <Card className="min-h-0 overflow-y-auto p-3">
            {mode === "prepare" ? (
                <>
                    <div className="mb-2 text-xs font-medium uppercase tracking-wide text-zinc-400">准备流程 · 先于一切需求</div>
                    <ol className="space-y-1.5">
                        {config.setup.map((p, i) => {
                            const ProbeIcon = p.probe?.status === "fail" ? XCircle : p.probe?.status === "ok" || p.status === "done" ? CheckCircle2 : CircleDashed;
                            const probeCls = p.probe?.status === "fail" ? "text-red-500" : p.probe?.status === "ok" || p.status === "done" ? "text-emerald-500" : "text-zinc-300 dark:text-zinc-600";
                            return (
                                <li key={p.id}>
                                    <button type="button" onClick={() => openSetup(p.id)}
                                        className={`w-full rounded-xl px-2.5 py-2 text-left text-sm transition ${setupId === p.id
                                            ? "bg-indigo-100 dark:bg-indigo-900/50"
                                            : "hover:bg-zinc-100 dark:hover:bg-zinc-800/60"}`}>
                                        <div className="flex items-center gap-2">
                                            <span className="w-7 text-xs font-mono text-zinc-400">{p.id}</span>
                                            <span className="flex-1 text-zinc-800 dark:text-zinc-200">{p.name}</span>
                                            <ProbeIcon size={14} className={probeCls} />
                                        </div>
                                    </button>
                                    {i < config.setup.length - 1 && <div className="ml-3.5 h-1 w-px bg-zinc-200 dark:bg-zinc-800" />}
                                </li>
                            );
                        })}
                    </ol>
                    <div className="mt-3 rounded-xl border border-zinc-200/80 px-2.5 py-2 text-xs leading-relaxed text-zinc-500 dark:border-zinc-800">
                        全部就绪后切到「运行中」：需求才从已配置源流入 S0 筛选。
                    </div>
                </>
            ) : (
                <>
                    <div className="mb-2 text-xs font-medium uppercase tracking-wide text-zinc-400">阶段流水线</div>
                    <ol className="space-y-1.5">
                        {config.stages.map((s, i) => {
                            const run = config.runs?.[s.id];
                            return (
                                <li key={s.id}>
                                    <button type="button" onClick={() => (s.id === "S0" ? openBrowse() : openStage(s.id))}
                                        className={`w-full rounded-xl px-2.5 py-2 text-left text-sm transition ${stageId === s.id || (s.id === "S0" && col2Tab === "browse")
                                            ? "bg-indigo-100 dark:bg-indigo-900/50"
                                            : selectedStageId === s.id ? "bg-indigo-50 dark:bg-indigo-950/40" : "hover:bg-zinc-100 dark:hover:bg-zinc-800/60"}`}>
                                        <div className="flex items-center gap-2">
                                            <span className="w-7 text-xs font-mono text-zinc-400">{s.id}</span>
                                            <span className="flex-1 text-zinc-800 dark:text-zinc-200">{stageLabelOf(s.id, s.name)}</span>
                                            <span className="inline-flex items-center gap-1 rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400"><UserRound size={11} />{s.role}</span>
                                        </div>
                                    </button>
                                    {s.gate && (
                                        <div className="ml-9 mt-0.5 flex items-center gap-1.5 text-xs text-zinc-400">
                                            <GitBranch size={11} className={s.gate.human ? "text-amber-500" : "text-zinc-400"} />
                                            闸门 {s.gate.artifact}{s.gate.human ? " · 人工确认" : ""}
                                        </div>
                                    )}
                                    {run && (
                                        <div className="ml-9 mt-0.5 flex flex-wrap items-center gap-1.5 text-xs">
                                            <span className={run.status === "ok" ? "text-emerald-500" : run.status === "running" ? "text-indigo-500" : "text-amber-500"}>{run.status}</span>
                                            <span className="text-zinc-400">{run.tokens_spent} tok</span>
                                            {run.error && <span className="text-red-500">{run.error}</span>}
                                        </div>
                                    )}
                                    {i < config.stages.length - 1 && <div className="ml-3.5 h-1 w-px bg-zinc-200 dark:bg-zinc-800" />}
                                </li>
                            );
                        })}
                    </ol>
                </>
            )}
        </Card>
    );
}
