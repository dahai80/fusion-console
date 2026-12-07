import { useEffect, useState } from "react";
import { AlertTriangle, Check, FileText, Loader2, MailCheck, PackageCheck, Play, RotateCw, Send, X } from "lucide-react";
import { api, type PipelineFile, type PipelineRetro } from "../api";
import { Button } from "../components/ui";
import type { PipelineStage, PipelineTask } from "./config";
import ProjectFiles, { docFile, FileViewer, useProjectFiles } from "./ProjectFiles";
import { roleLabels } from "./TeamEditor";
import { eventLabel, fmtTokens, humanRunError, kindTone, totalTokens, type TaskView } from "./taskView";
import type { usePipelineActions } from "./usePipelineActions";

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
                    <button type="button" onClick={onClose} className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-800" aria-label="关闭"><X size={16} /></button>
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
                        {view.price && (
                            <label className="mt-2 flex items-center gap-2 text-xs text-zinc-500">
                                报价
                                <input value={price} onChange={(e) => setPrice(e.target.value)} placeholder={task.quote?.amount ?? "不改价可留空"}
                                    className="w-36 rounded-lg border border-zinc-200 bg-white px-2 py-1 text-sm outline-none focus:ring-2 focus:ring-indigo-500/40 dark:border-zinc-700 dark:bg-zinc-900" />
                                {task.quote?.margin && <span>毛利 {task.quote.margin}</span>}
                            </label>
                        )}
                        {view.primary && view.primary !== "open" && (
                            <div className="mt-3 flex gap-2">
                                {view.kind === "wait" && <Button variant="outline" className="py-1.5" onClick={() => onAct("reject")} disabled={busy}>{view.rejectText ?? "终止"}</Button>}
                                <Button className="flex-1 py-1.5" onClick={() => onAct(view.primary as "approve" | "dispatch" | "resume")} disabled={busy}>
                                    {busy ? <Loader2 size={14} className="animate-spin" /> : view.primary === "dispatch" ? (view.kind === "stuck" ? <RotateCw size={14} /> : <Play size={14} />) : <Check size={14} />}
                                    {view.primary === "dispatch" ? (view.kind === "idle" ? "让 AI 开始" : "重新让 AI 做") : view.primary === "resume" ? "恢复" : view.approveText}
                                </Button>
                            </div>
                        )}
                        {isDelivery && (
                            <div className="mt-3 flex flex-wrap gap-1.5 border-t border-zinc-200/60 pt-3 dark:border-zinc-800">
                                <Button variant="outline" className="py-1 text-xs" onClick={() => actions.outboundDraft(task)} disabled={busy}><FileText size={13} />生成交付邮件</Button>
                                {task.delivery_id && task.delivery_approved && <Button variant="outline" className="py-1 text-xs" onClick={() => actions.transmitDelivery(task)} disabled={busy}><Send size={13} />发给客户</Button>}
                                <Button variant="outline" className="py-1 text-xs" onClick={() => actions.acceptDelivery(task)} disabled={busy}><MailCheck size={13} />客户已确认</Button>
                            </div>
                        )}
                    </div>

                    <ProjectFiles code={task.id} res={files.res} failed={files.failed} expectProduct={expectProduct} onOpen={setViewing} />

                    {/* stage runs */}
                    {task.runs && Object.keys(task.runs).length > 0 && (
                        <section>
                            <h3 className="mb-2 text-xs font-medium text-zinc-500">AI 执行</h3>
                            <ul className="space-y-1.5">
                                {stages.filter((s) => task.runs?.[s.id]).map((s) => {
                                    const r = task.runs![s.id];
                                    const ok = r.status === "ok";
                                    const bad = r.status === "error" || r.status === "capped";
                                    return (
                                        <li key={s.id} className="rounded-lg bg-zinc-50 px-3 py-2 text-sm dark:bg-zinc-800/50">
                                            <div className="flex items-center gap-2">
                                                {ok ? <Check size={13} className="text-emerald-500" /> : bad ? <AlertTriangle size={13} className="text-red-500" /> : <Loader2 size={13} className="animate-spin text-indigo-500" />}
                                                <span className="text-zinc-800 dark:text-zinc-200">{s.name}</span>
                                                <span className="text-xs text-zinc-400">{roleLabels[s.role] ?? s.role}</span>
                                                <span className="ml-auto font-mono text-xs text-zinc-400">{fmtTokens(r.tokens_spent || 0)} tok</span>
                                            </div>
                                            {(r.summary || r.error) && <div className={`mt-1 line-clamp-3 text-xs ${bad ? "text-red-600 dark:text-red-400" : "text-zinc-500"}`} title={r.error || r.summary}>{r.error ? humanRunError(r.error) : r.summary}</div>}
                                        </li>
                                    );
                                })}
                            </ul>
                        </section>
                    )}

                    {/* documents of the current stage */}
                    {Object.keys(task.docs).length > 0 && (
                        <section>
                            <h3 className="mb-2 text-xs font-medium text-zinc-500">本阶段产出</h3>
                            <div className="flex flex-wrap gap-1.5">
                                {Object.entries(task.docs).map(([doc, st]) => {
                                    const f = docFile(files.res, doc);
                                    return (
                                        <button type="button" key={doc} disabled={!f} onClick={() => f && setViewing(f)} title={f ? f.path : "尚未写出"}
                                            className={`flex items-center gap-1 rounded-lg px-2 py-1 text-xs transition-shadow enabled:hover:shadow-[0_0_0_1px_rgba(99,102,241,.45)] disabled:cursor-default flex items-center gap-1 rounded-lg px-2 py-1 text-xs ${st === "pass" ? "bg-emerald-50 text-emerald-700 dark:bg-emerald-950/30 dark:text-emerald-300" : st === "reject" ? "bg-red-50 text-red-700 dark:bg-red-950/30 dark:text-red-300" : "bg-zinc-100 text-zinc-500 dark:bg-zinc-800"}`}>
                                            <FileText size={12} />{doc}
                                        </button>
                                    );
                                })}
                            </div>
                        </section>
                    )}

                    {retro && (
                        <section>
                            <h3 className="mb-2 text-xs font-medium text-zinc-500">复盘</h3>
                            <div className="grid grid-cols-3 gap-2 text-center">
                                <Stat label="报价" value={retro.quote_price || "—"} />
                                <Stat label="实际花费" value={`$${retro.actual_cost.toFixed(2)}`} />
                                <Stat label="偏差" value={retro.variance_pct == null ? "—" : `${retro.variance_pct > 0 ? "+" : ""}${retro.variance_pct.toFixed(0)}%`} />
                            </div>
                        </section>
                    )}

                    {/* timeline */}
                    <section>
                        <h3 className="mb-2 text-xs font-medium text-zinc-500">时间线</h3>
                        {events === null ? <Loader2 size={14} className="animate-spin text-zinc-400" /> : events.length === 0 ? <div className="text-xs text-zinc-400">暂无记录</div> : (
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

                    {task.state === "done" && <div className="flex items-center gap-1.5 text-xs text-emerald-600"><PackageCheck size={14} />已交付归档</div>}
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
