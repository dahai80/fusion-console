import { useState } from "react";
import { AlertTriangle, ArrowRight, CircleCheck, CircleX, FileText, Loader2, RotateCw, ScrollText } from "lucide-react";
import type { PipelineFile, PipelineFilesRes, PipelineStageTrace, PipelineTraceRes } from "../api";
import type { PipelineStage, PipelineTask } from "./config";
import { docFile, fmtSize } from "./ProjectFiles";
import { roleLabels } from "./TeamEditor";
import { fmtTokens, humanRunError } from "./taskView";

import { tl } from "../i18n";
// Each stage the AI ran, as what actually flowed through it: the inputs it
// was given, the files it really opened, what it wrote, and the independent
// reviewer's verdict. A green check means the reviewer passed the artifact —
// not merely that the AI replied.

type Props = {
    task: PipelineTask;
    stages: PipelineStage[];
    trace: PipelineTraceRes | null;
    files: PipelineFilesRes | null;
    onOpen: (f: PipelineFile) => void;
    onRedo?: (stage: PipelineStage) => void;
    redoDisabled?: boolean;
};

// Last path segment; for a glob, from the directory the pattern starts in.
const base = (p: string) => {
    const segs = p.split("/").filter(Boolean);
    const star = segs.findIndex((x) => x.includes("*"));
    return star > 0 ? segs.slice(star - 1).join("/") : segs.pop() ?? p;
};

export default function StageFlow({ task, stages, trace, files, onOpen, onRedo, redoDisabled }: Props) {
    const ran = stages.filter((s) => task.runs?.[s.id]);
    if (ran.length === 0) return null;
    return (
        <section>
            <h3 className="mb-2 text-xs font-medium text-zinc-500">{tl("AI 执行")}</h3>
            <ol className="space-y-2">
                {ran.map((s, i) => (
                    <StageCard key={s.id} stage={s} index={i} run={task.runs![s.id]} tr={trace?.stages[s.id]} files={files} onOpen={onOpen} onRedo={onRedo} redoDisabled={redoDisabled} />
                ))}
            </ol>
        </section>
    );
}

function StageCard({ stage, index, run, tr, files, onOpen, onRedo, redoDisabled }: {
    stage: PipelineStage;
    index: number;
    run: NonNullable<PipelineTask["runs"]>[string];
    tr?: PipelineStageTrace;
    files: PipelineFilesRes | null;
    onOpen: (f: PipelineFile) => void;
    onRedo?: (stage: PipelineStage) => void;
    redoDisabled?: boolean;
}) {
    const [readsOpen, setReadsOpen] = useState(false);
    const [textOpen, setTextOpen] = useState(false);
    const active = ["running", "queued", "pending", "dispatched"].includes(run.status);
    const bad = run.status === "error" || run.status === "capped";
    const rv = tr?.review;
    const judged = rv && tr?.current;
    const reads = tr?.reads ?? [];
    const failedReads = reads.filter((r) => !r.ok).length;
    const icon = active ? <Loader2 size={14} className="animate-spin text-indigo-500" />
        : bad ? <AlertTriangle size={14} className="text-red-500" />
        : judged && rv.verdict === "pass" ? <CircleCheck size={14} className="text-emerald-500" />
        : judged && rv.verdict === "fail" ? <CircleX size={14} className="text-red-500" />
        : <ScrollText size={14} className="text-zinc-400" />;
    const text = run.error ? humanRunError(run.error) : run.summary;

    return (
        <li className="rounded-xl border border-zinc-200/70 bg-zinc-50/60 px-3 py-2.5 text-sm [animation:pl-rise_.3s_ease-out_both] dark:border-zinc-800 dark:bg-zinc-800/40"
            style={{ animationDelay: `${index * 45}ms` }}>
            <div className="flex items-center gap-2">
                {icon}
                <span className="font-medium text-zinc-800 dark:text-zinc-200">{stage.name}</span>
                <span className="text-xs text-zinc-400">{roleLabels[stage.role] ?? stage.role}</span>
                <span className="ml-auto font-mono text-xs text-zinc-400">{fmtTokens(run.tokens_spent || 0)} tok</span>
                {onRedo && !active && (
                    <button
                        type="button"
                        disabled={redoDisabled}
                        onClick={() => onRedo(stage)}
                        title={tl("重新让 AI 做「{0}」", stage.name)}
                        aria-label={tl("重做{0}", stage.name)}
                        className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] text-zinc-500 transition-colors hover:bg-zinc-200/70 hover:text-zinc-900 disabled:opacity-40 dark:text-zinc-400 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100"
                    >
                        <RotateCw size={11} />{tl("重做")}
                    </button>
                )}
            </div>

            {tr && (tr.inputs.length > 0 || tr.outputs.length > 0) && (
                <div className="mt-2 flex flex-wrap items-center gap-1">
                    {tr.inputs.map((n) => <DocChip key={`i-${n}`} name={n} files={files} onOpen={onOpen} muted />)}
                    {tr.inputs.length > 0 && (
                        <ArrowRight size={12} className={`mx-0.5 shrink-0 ${active ? "text-indigo-400 [animation:pl-breathe_1.2s_ease-in-out_infinite]" : "text-zinc-300 dark:text-zinc-600"}`} />
                    )}
                    {tr.outputs.map((n) => <DocChip key={`o-${n}`} name={n} files={files} onOpen={onOpen} />)}
                </div>
            )}

            {reads.length > 0 && (
                <div className="mt-1.5">
                    <button type="button" onClick={() => setReadsOpen((v) => !v)} className="text-[11px] text-zinc-500 underline-offset-2 hover:underline">
                        {tl("打开了")} {reads.length} {tl("个文件")}{failedReads > 0 && <span className="text-red-500"> · {failedReads} {tl("次失败")}</span>}
                    </button>
                    {readsOpen && (
                        <ul className="mt-1 space-y-0.5 [animation:pl-fade_.2s_ease-out]">
                            {reads.map((r, i) => (
                                <li key={i} title={`${r.tool} ${r.path}`} className={`flex items-center gap-1.5 truncate font-mono text-[11px] ${r.ok ? "text-zinc-500" : "text-red-500"}`}>
                                    <span className="shrink-0">{r.ok ? "✓" : "✗"}</span>
                                    <span className="truncate">{base(r.path)}</span>
                                </li>
                            ))}
                        </ul>
                    )}
                </div>
            )}
            {tr && tr.reads !== null && reads.length === 0 && !active && !bad && tr.inputs.length > 0 && (
                <div className="mt-1.5 text-[11px] text-amber-600 dark:text-amber-400">{tl("没有打开任何输入文件")}</div>
            )}

            {rv && (
                <div className={`mt-2 rounded-lg px-2.5 py-1.5 text-xs ${!tr?.current ? "bg-zinc-100 text-zinc-500 dark:bg-zinc-800" : rv.verdict === "pass" ? "bg-emerald-50 text-emerald-800 dark:bg-emerald-950/30 dark:text-emerald-300" : "bg-red-50 text-red-700 dark:bg-red-950/30 dark:text-red-300"}`}
                    title={`${rv.reviewer} · ${rv.model}`}>
                    <span className="font-medium">{!tr?.current ? tl("评审针对旧版本") : rv.verdict === "pass" ? tl("评审通过") : tl("评审没通过")}</span>
                    <span className="opacity-70"> · {rv.reviewer}</span>
                    {rv.summary && <span>：{rv.summary}</span>}
                    {tr?.current && rv.verdict === "fail" && rv.issues && rv.issues.length > 0 && (
                        <ul className="mt-1 list-disc space-y-0.5 pl-4">{rv.issues.map((x, i) => <li key={i}>{x}</li>)}</ul>
                    )}
                </div>
            )}

            {text && (
                <div role="button" tabIndex={0} onClick={() => setTextOpen((v) => !v)} onKeyDown={(e) => e.key === "Enter" && setTextOpen((v) => !v)} title={textOpen ? tl("收起") : tl("展开全文")}
                    className={`mt-1.5 cursor-pointer whitespace-pre-wrap break-words text-xs ${textOpen ? "" : "line-clamp-3"} ${bad ? "text-red-600 dark:text-red-400" : "text-zinc-500"}`}>
                    {text}
                </div>
            )}
        </li>
    );
}

function DocChip({ name, files, onOpen, muted }: { name: string; files: PipelineFilesRes | null; onOpen: (f: PipelineFile) => void; muted?: boolean }) {
    const f = docFile(files, name.replace(/\.md$/, ""));
    return (
        <button type="button" disabled={!f} onClick={() => f && onOpen(f)} title={f ? f.path : tl("还没写出")}
            className={`flex max-w-[11rem] items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] transition-shadow enabled:hover:shadow-[0_0_0_1px_rgba(99,102,241,.45)] disabled:cursor-default ${muted ? "bg-white text-zinc-500 dark:bg-zinc-900" : f ? "bg-indigo-50 text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300" : "bg-zinc-100 text-zinc-400 dark:bg-zinc-800"}`}>
            <FileText size={11} className="shrink-0" />
            <span className="truncate">{name.replace(/\.md$/, "")}</span>
            {f && !muted && <span className="shrink-0 font-mono opacity-60">{fmtSize(f.size)}</span>}
        </button>
    );
}
