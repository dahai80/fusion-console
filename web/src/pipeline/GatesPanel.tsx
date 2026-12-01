import { useState } from "react";
import type { PipelineStage, PipelineTask } from "./config";
import { stateMeta } from "./meta";

type GatesPanelProps = {
    tasks: PipelineTask[];
    stageMap: Map<string, PipelineStage>;
    selectedId: string | null;
    gateKeys: boolean;
    openTask: (id: string) => void;
    act: (task: PipelineTask, action: "approve" | "reject") => void;
};

// GatesPanel: the 项目任务 list. Carries the Task 7 gate-list keyboard keys —
// focus flag + roving selection index over the task list. Buttons stay the
// source of truth — j/k move the highlight AND open the row (ring == detail
// selection); Enter/a/r act on the currently selected task so the keyboard
// and the detail pane can never disagree.
export default function GatesPanel({ tasks, stageMap, selectedId, gateKeys, openTask, act }: GatesPanelProps) {
    const [gateFocus, setGateFocus] = useState(false);
    const [gateIdx, setGateIdx] = useState(0);
    const gateIdxClamped = Math.min(gateIdx, Math.max(0, tasks.length - 1));
    const gateListKeyDown = (e: React.KeyboardEvent) => {
        const k = e.key.toLowerCase();
        if (k !== "j" && k !== "k" && e.key !== "Enter" && k !== "a" && k !== "r") return;
        if (tasks.length === 0) return;
        // a/r target: the task shown in the detail pane (selectedId), falling
        // back to the ring position when the selection is not a task row.
        const task = tasks.find((t) => t.id === selectedId) ?? tasks[gateIdxClamped];
        if (k === "j" || k === "k") {
            e.preventDefault();
            const nextIdx = Math.min(tasks.length - 1, Math.max(0, gateIdxClamped + (k === "j" ? 1 : -1)));
            setGateIdx(nextIdx);
            openTask(tasks[nextIdx].id);
            return;
        }
        if (e.key === "Enter") {
            e.preventDefault();
            openTask(task.id);
            return;
        }
        if (task.state !== "approval") return;
        e.preventDefault();
        act(task, k === "a" ? "approve" : "reject");
    };

    return (
        <>
            {gateKeys && gateFocus && tasks.length > 0 && (
                <div className="mb-1.5 rounded-lg bg-zinc-100 px-2 py-1 text-xs text-zinc-500 dark:bg-zinc-800/60">
                    j/k move · ⏎ open · a approve · r reject
                </div>
            )}
            <ul
                tabIndex={gateKeys ? 0 : -1}
                aria-label="Pipeline task list"
                onFocus={() => setGateFocus(true)}
                onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setGateFocus(false); }}
                onKeyDown={gateListKeyDown}
                className="space-y-2 outline-none">
                {tasks.map((t, i) => {
                    const meta = stateMeta[t.state];
                    const Icon = meta.icon;
                    const st = stageMap.get(t.stageId);
                    return (
                        <li key={t.id}>
                            <button type="button" onClick={() => openTask(t.id)}
                                className={`w-full rounded-xl border px-3 py-2.5 text-left transition ${t.id === selectedId
                                    ? "border-indigo-300 bg-indigo-50/60 dark:border-indigo-800 dark:bg-indigo-950/30"
                                    : "border-zinc-200/80 bg-white hover:border-zinc-300 dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-zinc-700"}${gateKeys && gateFocus && i === gateIdxClamped ? " ring-2 ring-indigo-500" : ""}`}>
                                <div className="flex items-center gap-2">
                                    <Icon size={15} className={`${meta.cls} ${t.state === "running" ? "animate-spin" : ""}`} />
                                    <span className="font-mono text-xs text-zinc-400">#{t.id}</span>
                                    <span className="flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{t.title}</span>
                                    <span className="rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400">[{st?.id ?? t.stageId}]</span>
                                </div>
                                <div className="mt-1 flex items-center gap-2 pl-6 text-xs text-zinc-500">
                                    <span>{meta.label}</span>
                                    <span>· {t.worker}</span>
                                    {t.elapsed && <span>· {t.elapsed}</span>}
                                    {t.state === "approval" && <span className="ml-auto rounded-lg bg-amber-100 px-1.5 py-0.5 font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">⏸ APPROVAL</span>}
                                </div>
                                {t.detail && <div className="mt-0.5 pl-6 text-xs text-zinc-400">{t.detail}</div>}
                            </button>
                        </li>
                    );
                })}
            </ul>
        </>
    );
}
