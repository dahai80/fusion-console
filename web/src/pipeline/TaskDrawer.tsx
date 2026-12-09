import { useEffect, useState } from "react";
import { Check, FileText, Loader2, MailCheck, PackageCheck, Play, RotateCw, Send, X } from "lucide-react";
import { api, type PipelineFile, type PipelineRetro, type PipelineTraceRes } from "../api";
import { Button } from "../components/ui";
import type { PipelineStage, PipelineTask } from "./config";
import ProjectFiles, { FileViewer, useProjectFiles } from "./ProjectFiles";
import StageFlow from "./StageFlow";
import { eventLabel, fmtTokens, kindTone, totalTokens, type TaskView } from "./taskView";
import type { usePipelineActions } from "./usePipelineActions";

import { tl } from "../i18n";
type Props = {
    task: PipelineTask;
    view: TaskView;
    stages: PipelineStage[];
    actions: ReturnType<typeof usePipelineActions>;
    acting: boolean;
    price: string;
    setPrice: (p: string) => void;
    onAct: (a: "approve" | "reject" | "dispatch" | "resume") => void;
    onClose: () => void;
};

type AuditEv = { seq?: number; ts?: string; at?: string; type?: string; event?: string; payload?: Record<string, unknown> };

export default function TaskDrawer({ task, view, stages, actions, acting, price, setPrice, onAct, onClose }: Props) {
    const [events, setEvents] = useState<AuditEv[] | null>(null);
    const [retro, setRetro] = useState<PipelineRetro | null>(null);
    const pid = task.project_id ?? task.id;
    const [viewing, setViewing] = useState<PipelineFile | null>(null);
    const filesKey = `${task.state}|${task.stageId}|${Object.entries(task.runs ?? {}).map(([k, r]) => `${k}:${r.status}`).join(",")}`;
    const files = useProjectFiles(task.id, filesKey);
    const [trace, setTrace] = useState<PipelineTraceRes | null>(null);
    useEffect(() => {
        if (acting) return; // refetch once an action settles (a review may have run)
        let alive = true;
        api.pipelineTrace(task.id).then((t) => alive && setTrace(t)).catch(() => undefined);
        return () => { alive = false; };
    }, [task.id, filesKey, acting]);
    const curTrace = trace?.stages[task.stageId];
    const failedReview = curTrace?.current && curTrace.review?.verdict === "fail" ? curTrace.review : undefined;

    useEffect(() => {
        setEvents(null);
        setRetro(null);
        api.pipelineProjectAudit(pid).then((r) => setEvents(r.events as AuditEv[])).catch(() => setEvents([]));
        if (task.state === "done") api.pipelineRetro(pid).then((r) => setRetro(r.retro ?? null)).catch(() => undefined);
    }, [pid, task.state]);

    const idx = stages.findIndex((s) => s.id === task.stageId);
    const tone = kindTone[view.kind];
    const busy = acting || actions.busy !== null;
    const isDelivery = task.stageId === stages[stages.length - 1]?.id && view.kind !== "done" && view.kind !== "rejected";
    const expectProduct = view.kind === "done" || (idx >= 0 && idx >= stages.length - 2);

    return (
        <>
            <div className="fixed inset-0 z-40 bg-zinc-950/20 [animation:pl-fade_.2s_ease-out] dark:bg-zinc-950/50" onClick={onClose} />
            <aside className="fixed inset-x-0 bottom-0 z-50 flex max-h-[85vh] flex-col rounded-t-2xl border border-zinc-200/80 bg-white shadow-2xl [animation:pl-up_.28s_cubic-bezier(.2,.8,.2,1)] dark:border-zinc-800 dark:bg-zinc-900 md:inset-y-0 md:left-auto md:right-0 md:max-h-none md:w-[440px] md:rounded-none md:rounded-l-2xl md:[animation:pl-left_.28s_cubic-bezier(.2,.8,.2,1)]">
                <div className="flex items-start gap-3 border-b border-zinc-100 p-4 dark:border-zinc-800">
                    <div className="min-w-0 flex-1">
                        <h2 className="text-base font-semibold text-zinc-900 dark:text-zinc-100">{task.title}</h2>
                        <div className="mt-0.5 font-mono text-xs text-zinc-400">{task.id}{totalTokens(task) > 0 && ` · ${fmtTokens(totalTokens(task))} tok`}</div>
                    </div>
                    <button type="button" onClick={onClose} className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-800" aria-label={tl("关闭")}><X size={16} /></button>
                </div>

                <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-4">
                    {/* stage progress */}
                    <div className="flex items-center gap-1">
                        {stages.map((s, i) => {
                            const past = view.kind === "done" || i < idx;
                            const cur = i === idx && view.kind !== "done";
                            return (
                                <div key={s.id} className="min-w-0 flex-1" title={s.name}>
                                    <div className={`h-1.5 rounded-full transition-colors ${past ? "bg-indigo-500" : cur ? (view.kind === "stuck" ? "bg-red-400" : view.kind === "wait" ? "bg-amber-400" : "bg-indigo-300 [animation:pl-breathe_1.6s_ease-in-out_infinite]") : "bg-zinc-200 dark:bg-zinc-800"}`} />
                                    <div className={`mt-1 truncate text-[11px] ${cur ? "font-medium text-zinc-800 dark:text-zinc-200" : "text-zinc-400"}`}>{s.name}</div>
                                </div>
                            );
                        })}
                    </div>

                    {/* the one thing to do now */}
                    <div className={`rounded-xl border p-3 ${view.kind === "stuck" ? "border-red-200 bg-red-50/60 dark:border-red-900 dark:bg-red-950/20" : view.kind === "wait" ? "border-amber-200 bg-amber-50/60 dark:border-amber-900 dark:bg-amber-950/20" : "border-zinc-200/80 dark:border-zinc-800"}`}>
                        <div className={`flex items-center gap-1.5 text-sm font-medium ${tone.text}`}>
                            <span className={`h-2 w-2 rounded-full ${tone.dot} ${view.kind === "ai" ? "animate-pulse" : ""}`} />{view.label}
                        </div>
                        {view.reason && <div className="mt-1 whitespace-pre-wrap break-words text-xs text-zinc-600 dark:text-zinc-400">{view.reason}</div>}
                        {failedReview && (view.kind === "wait" || (view.kind === "stuck" && task.state === "gated")) && (
                            <div className="mt-2 rounded-lg bg-red-50 px-2.5 py-1.5 text-xs text-red-700 [animation:pl-rise_.25s_ease-out] dark:bg-red-950/30 dark:text-red-300">
                                <span className="font-medium">{tl("评审没通过")}</span>：{failedReview.summary}
                                {failedReview.issues && failedReview.issues.length > 0 && <ul className="mt-1 list-disc space-y-0.5 pl-4">{failedReview.issues.map((x, i) => <li key={i}>{x}</li>)}</ul>}
                            </div>
                        )}
                        {view.price && (
                            <label className="mt-2 flex items-center gap-2 text-xs text-zinc-500">
                                {tl("报价")}
                                <input value={price} onChange={(e) => setPrice(e.target.value)} placeholder={task.quote?.amount ?? tl("不改价可留空")}
                                    className="w-36 rounded-lg border border-zinc-200 bg-white px-2 py-1 text-sm outline-none focus:ring-2 focus:ring-indigo-500/40 dark:border-zinc-700 dark:bg-zinc-900" />
                                {task.quote?.margin && <span>{tl("毛利")} {task.quote.margin}</span>}
                            </label>
                        )}
                        {view.primary && view.primary !== "open" && (
                            <div className="mt-3 flex flex-wrap gap-2">
                                {(view.kind === "wait" || view.kind === "stuck") && <Button variant="outline" className="py-1.5" onClick={() => onAct("reject")} disabled={busy}>{view.rejectText ?? tl("终止")}</Button>}
                                {failedReview && view.kind === "wait" && <Button variant="outline" className="py-1.5" onClick={() => onAct("dispatch")} disabled={busy}><RotateCw size={14} />{tl("重新让 AI 做")}</Button>}
                                {view.kind === "stuck" && task.state === "gated" && <Button variant="outline" className="py-1.5" onClick={() => onAct("approve")} disabled={busy}><Check size={14} />{tl("重新评审")}</Button>}
                                <Button className="flex-1 py-1.5" onClick={() => onAct(view.primary as "approve" | "dispatch" | "resume")} disabled={busy}>
                                    {busy ? <Loader2 size={14} className="animate-spin" /> : view.primary === "dispatch" ? (view.kind === "stuck" ? <RotateCw size={14} /> : <Play size={14} />) : <Check size={14} />}
                                    {view.primary === "dispatch" ? (view.kind === "idle" ? tl("让 AI 开始") : tl("重新让 AI 做")) : view.primary === "resume" ? tl("恢复") : view.approveText}
                                </Button>
                            </div>
                        )}
                        {isDelivery && (
                            <div className="mt-3 flex flex-wrap gap-1.5 border-t border-zinc-200/60 pt-3 dark:border-zinc-800">
                                <Button variant="outline" className="py-1 text-xs" onClick={() => actions.outboundDraft(task)} disabled={busy}><FileText size={13} />{tl("生成交付邮件")}</Button>
                                {task.delivery_id && task.delivery_approved && <Button variant="outline" className="py-1 text-xs" onClick={() => actions.transmitDelivery(task)} disabled={busy}><Send size={13} />{tl("发给客户")}</Button>}
                                <Button variant="outline" className="py-1 text-xs" onClick={() => actions.acceptDelivery(task)} disabled={busy}><MailCheck size={13} />{tl("客户已确认")}</Button>
                            </div>
                        )}
                    </div>

                    <ProjectFiles code={task.id} res={files.res} failed={files.failed} expectProduct={expectProduct} onOpen={setViewing} />

                    <StageFlow
                        task={task}
                        stages={stages}
                        trace={trace}
                        files={files.res}
                        onOpen={setViewing}
                        onRedo={view.kind !== "done" && view.kind !== "rejected" && !task.paused ? (s) => actions.dispatchRun(task, s.id, s.name) : undefined}
                        redoDisabled={busy}
                    />

                    {retro && (
                        <section>
                            <h3 className="mb-2 text-xs font-medium text-zinc-500">{tl("复盘")}</h3>
                            <div className="grid grid-cols-3 gap-2 text-center">
                                <Stat label={tl("报价")} value={retro.quote_price || "—"} />
                                <Stat label={tl("实际花费")} value={`$${retro.actual_cost.toFixed(2)}`} />
                                <Stat label={tl("偏差")} value={retro.variance_pct == null ? "—" : `${retro.variance_pct > 0 ? "+" : ""}${retro.variance_pct.toFixed(0)}%`} />
                            </div>
                        </section>
                    )}

                    {/* timeline */}
                    <section>
                        <h3 className="mb-2 text-xs font-medium text-zinc-500">{tl("时间线")}</h3>
                        {events === null ? <Loader2 size={14} className="animate-spin text-zinc-400" /> : events.length === 0 ? <div className="text-xs text-zinc-400">{tl("暂无记录")}</div> : (
                            <ol className="relative space-y-2.5 border-l border-zinc-200 pl-4 dark:border-zinc-800">
                                {[...events].reverse().slice(0, 40).map((e, i) => {
                                    const type = String(e.type ?? e.event ?? "");
                                    const when = String(e.ts ?? e.at ?? "");
                                    const stage = (e.payload?.stage_id ?? e.payload?.stage) as string | undefined;
                                    const sname = stage ? stages.find((s) => s.id === stage)?.name ?? stage : "";
                                    return (
                                        <li key={`${e.seq ?? i}`} className="relative text-xs">
                                            <span className={`absolute -left-[21px] top-1 h-2 w-2 rounded-full ring-2 ring-white dark:ring-zinc-900 ${type.includes("fail") || type.includes("reject") ? "bg-red-400" : type.includes("paused") ? "bg-amber-400" : "bg-indigo-400"}`} />
                                            <span className="text-zinc-700 dark:text-zinc-300">{eventLabel[type] ?? type}{sname && ` · ${sname}`}</span>
                                            {when && <span className="ml-2 text-zinc-400">{fmtWhen(when)}</span>}
                                        </li>
                                    );
                                })}
                            </ol>
                        )}
                    </section>

                    {task.state === "done" && <div className="flex items-center gap-1.5 text-xs text-emerald-600"><PackageCheck size={14} />{tl("已交付归档")}</div>}
                </div>
            </aside>
            {viewing && <FileViewer code={task.id} file={viewing} onClose={() => setViewing(null)} />}
        </>
    );
}

function Stat({ label, value }: { label: string; value: string }) {
    return (
        <div className="rounded-lg bg-zinc-50 px-2 py-2 dark:bg-zinc-800/50">
            <div className="text-[11px] text-zinc-400">{label}</div>
            <div className="mt-0.5 text-sm font-semibold text-zinc-800 dark:text-zinc-200">{value}</div>
        </div>
    );
}

function fmtWhen(s: string): string {
    const d = new Date(s);
    if (Number.isNaN(d.getTime())) return s;
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
