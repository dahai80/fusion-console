import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
    AlertTriangle, Check, ChevronRight, CircleDot, Coins, Flag, Inbox, Loader2, MoreHorizontal,
    Paperclip, Play, RotateCw, Send, Settings, Sparkles, Square,
} from "lucide-react";
import { api, type PipelineSetup } from "../api";
import { Button, Card, ConfirmDialog } from "../components/ui";
import { loadPipelineConfig, type PipelineConfig, type PipelineTask } from "./config";
import { SetupError, SetupSteps } from "./Onboarding";
import SettingsSheet from "./SettingsSheet";
import TaskDrawer from "./TaskDrawer";
import { agoText } from "../agents/workerModel";
import { roleLabelOf, roleLabels } from "./TeamEditor";
import { fmtTokens, kindTone, taskView, totalTokens, type TaskView } from "./taskView";
import { usePipelineActions } from "./usePipelineActions";

import { tl } from "../i18n";
type Toast = { id: number; text: string; tone: "ok" | "err" | "info" };

export default function Workbench({ setup, onSetup, onRewizard }: { setup: PipelineSetup; onSetup: (s: PipelineSetup) => void; onRewizard: () => void }) {
    const [config, setConfig] = useState<PipelineConfig | null>(null);
    const [offline, setOffline] = useState(false);
    const [selectedId, setSelectedId] = useState<string | null>(null);
    const [settingsOpen, setSettingsOpen] = useState(false);
    const [statusOpen, setStatusOpen] = useState(false);
    const [toasts, setToasts] = useState<Toast[]>([]);
    const [text, setText] = useState("");
    const [sending, setSending] = useState(false);
    const [prices, setPrices] = useState<Record<string, string>>({});
    const [acting, setActing] = useState<string | null>(null);
    const [focus, setFocus] = useState(0);
    const [fresh, setFresh] = useState<Set<string>>(new Set());
    const [rejectAsk, setRejectAsk] = useState<{ task: PipelineTask; view: TaskView } | null>(null);
    const [dragOver, setDragOver] = useState(false);
    const seenInbox = useRef<Set<string> | null>(null);
    const fileRef = useRef<HTMLInputElement>(null);

    const toast = useCallback((text: string, tone: Toast["tone"] = "ok") => {
        const id = Date.now() + Math.random();
        setToasts((t) => [...t.slice(-2), { id, text, tone }]);
        setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), 4200);
    }, []);

    const refresh = useCallback(() => {
        void loadPipelineConfig().then(({ config: cfg, source }) => {
            setOffline(source !== "api");
            setConfig(cfg);
        });
    }, []);

    useEffect(() => {
        refresh();
        const t = setInterval(refresh, 4000);
        const s = setInterval(() => api.pipelineSetup().then(onSetup).catch(() => undefined), 15000);
        return () => { clearInterval(t); clearInterval(s); };
    }, [refresh, onSetup]);

    const actions = usePipelineActions(refresh);
    useEffect(() => { if (actions.notice) toast(actions.notice, /失败|错误/.test(actions.notice) ? "err" : "info"); }, [actions.notice, toast]);

    // Role display names follow the team editor (custom roles included).
    const [teamLabels, setTeamLabels] = useState<Record<string, string>>({});
    useEffect(() => {
        if (settingsOpen) return;
        api.pipelineTeam().then((r) => setTeamLabels(Object.fromEntries(r.team.workers.map((w) => [w.name, roleLabelOf(w)])))).catch(() => undefined);
    }, [settingsOpen]);
    const roleName = useCallback((role: string) => teamLabels[role] ?? roleLabels[role] ?? role, [teamLabels]);
    const stageMap = useMemo(() => new Map((config?.stages ?? []).map((s) => [s.id, s])), [config]);
    const roleOf = useCallback((t: PipelineTask) => roleName(stageMap.get(t.stageId)?.role ?? ""), [stageMap, roleName]);
    const views = useMemo(() => {
        const m = new Map<string, TaskView>();
        for (const t of config?.tasks ?? []) m.set(t.id, taskView(t, stageMap.get(t.stageId), roleOf(t), config?.stages));
        return m;
    }, [config, stageMap, roleOf]);
    const live = useMemo(() => (offline ? [] : (config?.tasks ?? [])), [config, offline]);
    const inbox = useMemo(() => live.filter((t) => {
        const k = views.get(t.id)?.kind;
        return k === "wait" || k === "stuck" || k === "idle";
    }).sort((a, b) => (views.get(a.id)!.kind === "wait" ? -1 : 0) - (views.get(b.id)!.kind === "wait" ? -1 : 0)), [live, views]);
    const counts = useMemo(() => ({
        active: live.filter((t) => !["done", "rejected"].includes(views.get(t.id)?.kind ?? "")).length,
        ai: live.filter((t) => views.get(t.id)?.kind === "ai").length,
        done: live.filter((t) => views.get(t.id)?.kind === "done").length,
        tokens: live.reduce((a, t) => a + totalTokens(t), 0),
    }), [live, views]);

    // Flash rows that just entered the inbox (not on first load).
    useEffect(() => {
        const ids = new Set(inbox.map((t) => t.id));
        if (seenInbox.current) {
            const added = [...ids].filter((id) => !seenInbox.current!.has(id));
            if (added.length) {
                setFresh(new Set(added));
                setTimeout(() => setFresh(new Set()), 1600);
            }
        }
        seenInbox.current = ids;
    }, [inbox]);

    const submit = () => {
        const body = text.trim();
        if (!body || sending) return;
        setSending(true);
        api.pipelineIntake(body)
            .then((res) => {
                setText("");
                if (res.duplicate) toast(tl("和「{0}」是同一需求，已合并", res.title), "info");
                else if (res.dispatch && res.dispatch !== "dispatched") toast(tl("「{0}」已立项，但 {1}", res.title, res.dispatch), "err");
                else toast(tl("「{0}」已立项，AI 开始{1}", res.title, res.stage_name ?? tl("处理")));
                if (res.code) setSelectedId(null);
                refresh();
            })
            .catch((e: unknown) => toast(tl("提交失败：{0}", e instanceof Error ? e.message : String(e)), "err"))
            .finally(() => setSending(false));
    };

    const readFiles = (files: FileList | null) => {
        if (!files?.length) return;
        void Promise.all([...files].slice(0, 5).map((f) => f.size > 512 * 1024 ? Promise.resolve(tl("[{0} 超过 512KB，未读入]", f.name)) : f.text().then((s) => `# ${f.name}\n${s}`)))
            .then((parts) => setText((cur) => [cur.trim(), ...parts].filter(Boolean).join("\n\n")));
    };

    const run = (task: PipelineTask, v: TaskView, action: "approve" | "reject" | "dispatch" | "resume", confirmed = false) => {
        if (action === "dispatch") { actions.dispatchRun(task, task.stageId, stageMap.get(task.stageId)?.name); return; }
        if (action === "resume") { actions.resumeTask(task); return; }
        if (action === "approve" && task.stageId === "S5" && !confirmed) {
            actions.setConfirmReq({ title: tl("确认交付并归档？"), body: tl("记录客户已收到「{0}」，项目随后归档。", task.title), confirmLabel: tl("确认交付"), onConfirm: () => { actions.setConfirmReq(null); run(task, v, action, true); } });
            return;
        }
        setActing(task.id);
        const price = action === "approve" && v.price ? (prices[task.id] ?? "").trim() : "";
        api.pipelineGate(task.id, { action, auto_run: action === "approve", ...(price ? { price } : {}) })
            .then((res) => {
                const r = res as typeof res & { stage?: string; dispatch?: string };
                if (action === "reject") toast(tl("「{0}」已终止", task.title), "info");
                else if (r.stage && stageMap.get(r.stage)) {
                    const failed = r.dispatch && r.dispatch !== "dispatched";
                    toast(failed ? tl("已进入{0}，但派工失败：{1}", stageMap.get(r.stage)!.name, r.dispatch) : tl("已进入{0}，AI 接着做", stageMap.get(r.stage)!.name), failed ? "err" : "ok");
                } else toast(task.stageId === "S5" ? tl("「{0}」已交付归档", task.title) : tl("「{0}」已通过", task.title));
                setPrices((p) => { const n = { ...p }; delete n[task.id]; return n; });
                refresh();
            })
            .catch((e: unknown) => toast(tl("操作失败：{0}", e instanceof Error ? e.message : String(e)), "err"))
            .finally(() => setActing(null));
    };

    // j/k/a/r on the inbox (desktop), Esc closes the drawer.
    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            const el = e.target as HTMLElement;
            if (el.closest("input, textarea, select, [contenteditable]")) return;
            if (e.key === "Escape") { setSelectedId(null); setSettingsOpen(false); setStatusOpen(false); return; }
            if (!inbox.length || e.metaKey || e.ctrlKey || e.altKey) return;
            const i = Math.min(focus, inbox.length - 1);
            const t = inbox[i];
            const v = views.get(t.id)!;
            if (e.key === "j") setFocus(Math.min(i + 1, inbox.length - 1));
            else if (e.key === "k") setFocus(Math.max(i - 1, 0));
            else if (e.key === "a" && v.primary) run(t, v, v.primary === "open" ? "approve" : v.primary);
            else if (e.key === "r" && v.kind === "wait") setRejectAsk({ task: t, view: v });
            else return;
            e.preventDefault();
        };
        window.addEventListener("keydown", onKey);
        return () => window.removeEventListener("keydown", onKey);
    }); // eslint-disable-line react-hooks/exhaustive-deps

    const selected = config?.tasks.find((t) => t.id === selectedId) ?? null;
    const healthy = setup.daemon_running && setup.studio_running;
    const fixing = setup.running;

    if (!config) {
        return <div className="flex h-full items-center justify-center text-sm text-zinc-500"><Loader2 className="mr-2 h-4 w-4 animate-spin" />{tl("加载 Pipeline…")}</div>;
    }

    return (
        <div className="mx-auto flex min-h-full max-w-[1600px] flex-col gap-3 p-3 sm:gap-4 sm:p-4">
            {/* header */}
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <h1 className="text-lg font-semibold text-zinc-900 dark:text-zinc-100">{tl("Pipeline")}</h1>
                <div className="relative">
                    <button type="button" onClick={() => setStatusOpen((v) => !v)}
                        className="flex items-center gap-1.5 rounded-full border border-zinc-200/80 bg-white px-2.5 py-1 text-xs text-zinc-600 transition hover:bg-zinc-50 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800">
                        <span className={`h-2 w-2 rounded-full ${fixing ? "animate-pulse bg-indigo-500" : healthy && !offline ? "bg-emerald-500" : "bg-red-500"}`} />
                        {fixing ? tl("正在修复") : offline ? tl("控制面没连上") : healthy ? tl("运行正常") : !setup.daemon_running ? tl("控制面已停止") : tl("执行团队服务未运行")}
                    </button>
                    {statusOpen && <StatusPopover setup={setup} onSetup={onSetup} onClose={() => setStatusOpen(false)} toast={toast} refresh={refresh} />}
                </div>
                <div className="flex items-center gap-3 text-xs text-zinc-500">
                    <span>{tl("进行中")} <b className="text-zinc-800 dark:text-zinc-200">{counts.active}</b></span>
                    <span>{tl("AI 在做")} <b className="text-indigo-600 dark:text-indigo-300">{counts.ai}</b></span>
                    {counts.tokens > 0 && <span className="hidden sm:inline">{tl("累计")} <b className="text-zinc-800 dark:text-zinc-200">{fmtTokens(counts.tokens)}</b> tok</span>}
                </div>
                <div className="ml-auto flex items-center gap-1">
                    <Button variant="outline" className="px-3 py-1.5" onClick={() => setSettingsOpen(true)}><Settings size={15} />{tl("设置")}</Button>
                    <MoreMenu onRewizard={onRewizard} />
                </div>
            </div>

            {/* intake + inbox */}
            <div className="grid grid-cols-[minmax(0,1fr)] gap-3 sm:gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
                <Card className={`relative flex min-h-[168px] flex-col p-3 transition ${dragOver ? "ring-2 ring-indigo-400" : ""}`}
                    onDragOver={(e) => { e.preventDefault(); setDragOver(true); }} onDragLeave={() => setDragOver(false)}
                    onDrop={(e) => { e.preventDefault(); setDragOver(false); readFiles(e.dataTransfer.files); }}>
                    <textarea value={text} onChange={(e) => setText(e.target.value)} disabled={offline}
                        onKeyDown={(e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); submit(); } }}
                        placeholder={offline ? tl("控制面没连上，点上方状态修复") : tl("新需求：粘贴需求描述或客户邮件，也可以把文件拖进来")}
                        className="min-h-[112px] w-full flex-1 resize-none bg-transparent text-sm text-zinc-800 outline-none placeholder:text-zinc-400 dark:text-zinc-100" />
                    <div className="flex items-center gap-2 pt-2">
                        <button type="button" onClick={() => fileRef.current?.click()} title={tl("读入文件")} className="rounded-lg p-1.5 text-zinc-400 transition hover:bg-zinc-100 hover:text-zinc-600 dark:hover:bg-zinc-800">
                            <Paperclip size={16} />
                        </button>
                        <input ref={fileRef} type="file" multiple accept=".txt,.md,.eml,.csv,.json,text/*" className="hidden" onChange={(e) => { readFiles(e.target.files); e.target.value = ""; }} />
                        <span className="hidden text-[11px] text-zinc-400 sm:inline">{tl("⌘↵ 提交")}</span>
                        <Button className="ml-auto px-3 py-1.5" onClick={submit} disabled={!text.trim() || sending || offline}>
                            {sending ? <Loader2 size={15} className="animate-spin" /> : <Send size={15} />}{tl("提交")}
                        </Button>
                    </div>
                </Card>

                <Card className="flex min-h-[168px] flex-col p-3">
                    <div className="mb-2 flex items-center gap-2">
                        <span className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{tl("待你处理")}</span>
                        {inbox.length > 0 && <span key={inbox.length} className="rounded-full bg-amber-500 px-1.5 text-xs font-semibold text-white [animation:pl-pop_.3s_ease-out]">{inbox.length}</span>}
                        <span className="ml-auto hidden text-[11px] text-zinc-400 lg:inline" title={tl("j / k 选择 · a 通过 · r 拒绝")}>j k a r</span>
                    </div>
                    {inbox.length === 0 ? (
                        <div className="flex flex-1 items-center justify-center gap-2 text-sm text-zinc-400">
                            <Inbox size={16} />{counts.ai > 0 ? tl("AI 正在处理 {0} 个需求", counts.ai) : tl("没有要你处理的事")}
                        </div>
                    ) : (
                        <ul className="-mx-1 max-h-[260px] space-y-1.5 overflow-y-auto px-1">
                            {inbox.map((t, i) => {
                                const v = views.get(t.id)!;
                                return (
                                    <InboxRow key={t.id} task={t} view={v} stageName={stageMap.get(t.stageId)?.name ?? t.stageId}
                                        focused={i === Math.min(focus, inbox.length - 1)} fresh={fresh.has(t.id)} busy={acting === t.id || actions.busy !== null}
                                        price={prices[t.id] ?? ""} setPrice={(p) => setPrices((x) => ({ ...x, [t.id]: p }))}
                                        onOpen={() => setSelectedId(t.id)}
                                        onApprove={() => v.primary && run(t, v, v.primary === "open" ? "approve" : v.primary)}
                                        onReject={() => setRejectAsk({ task: t, view: v })} />
                                );
                            })}
                        </ul>
                    )}
                </Card>
            </div>

            {/* board */}
            <div className="grid flex-1 grid-cols-[minmax(0,1fr)] gap-2 sm:gap-3 md:grid-cols-3 xl:grid-cols-6">
                {config.stages.map((s) => {
                    const cards = live.filter((t) => t.stageId === s.id && views.get(t.id)?.kind !== "done" && views.get(t.id)?.kind !== "rejected");
                    return (
                        <section key={s.id} className={`flex min-h-0 flex-col rounded-2xl bg-zinc-100/70 p-2 dark:bg-zinc-900/60 ${cards.length === 0 ? "md:min-h-[120px]" : ""}`}>
                            <div className="flex items-baseline gap-1.5 px-1.5 pb-2 pt-0.5">
                                <span className="text-sm font-semibold text-zinc-800 dark:text-zinc-200">{s.name}</span>
                                <span className="text-xs text-zinc-400">{cards.length}</span>
                                <span className="ml-auto truncate text-[11px] text-zinc-400">{roleName(s.role)}</span>
                            </div>
                            <div className="space-y-2">
                                {cards.map((t) => (
                                    <TaskCard key={t.id} task={t} view={views.get(t.id)!} selected={t.id === selectedId} onClick={() => setSelectedId(t.id)} />
                                ))}
                            </div>
                        </section>
                    );
                })}
            </div>

            {(counts.done > 0 || live.some((t) => views.get(t.id)?.kind === "rejected")) && (
                <DoneBar tasks={live.filter((t) => ["done", "rejected"].includes(views.get(t.id)?.kind ?? ""))} onOpen={setSelectedId} />
            )}

            {offline && (
                <div className="flex items-center gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                    <AlertTriangle size={14} />{tl("控制面没连上，看板暂时为空。")}
                    <button type="button" className="ml-auto font-medium underline-offset-2 hover:underline" onClick={() => api.pipelineSetupStart().then(onSetup)}>{tl("修复")}</button>
                </div>
            )}

            {selected && (
                <TaskDrawer task={selected} view={views.get(selected.id)!} stages={config.stages} actions={actions} acting={acting === selected.id}
                    price={prices[selected.id] ?? ""} setPrice={(p) => setPrices((x) => ({ ...x, [selected.id]: p }))}
                    onAct={(a) => (a === "reject" ? setRejectAsk({ task: selected, view: views.get(selected.id)! }) : run(selected, views.get(selected.id)!, a))}
                    onClose={() => setSelectedId(null)} />
            )}
            {settingsOpen && <SettingsSheet config={config} setup={setup} onSetup={onSetup} onClose={() => setSettingsOpen(false)} refresh={refresh} toast={toast} onRewizard={onRewizard} />}

            <ConfirmDialog
                request={rejectAsk ? {
                    title: `${rejectAsk.view.rejectText ?? tl("终止")}「${rejectAsk.task.title}」？`,
                    body: tl("这个需求会结束，不能再继续推进。"),
                    confirmLabel: rejectAsk.view.rejectText ?? tl("终止"),
                    danger: true,
                    onConfirm: () => { const r = rejectAsk; setRejectAsk(null); run(r.task, r.view, "reject"); },
                } : actions.confirmReq}
                onCancel={() => { setRejectAsk(null); actions.setConfirmReq(null); }} />

            <div className="pointer-events-none fixed inset-x-0 bottom-4 z-50 flex flex-col items-center gap-2 px-4">
                {toasts.map((t) => (
                    <div key={t.id} className={`pointer-events-auto flex max-w-lg items-center gap-2 rounded-xl px-3.5 py-2 text-sm text-white shadow-lg [animation:pl-rise_.25s_ease-out] ${t.tone === "err" ? "bg-red-600" : "bg-zinc-900 dark:bg-zinc-700"}`}>
                        {t.tone === "err" ? <AlertTriangle size={14} className="shrink-0" /> : t.tone === "info" ? <Flag size={14} className="shrink-0 text-amber-300" /> : <Check size={14} className="shrink-0 text-emerald-300" />}
                        <span className="min-w-0">{t.text}</span>
                    </div>
                ))}
            </div>
        </div>
    );
}

function InboxRow({ task, view, stageName, focused, fresh, busy, price, setPrice, onOpen, onApprove, onReject }: {
    task: PipelineTask; view: TaskView; stageName: string; focused: boolean; fresh: boolean; busy: boolean;
    price: string; setPrice: (p: string) => void; onOpen: () => void; onApprove: () => void; onReject: () => void;
}) {
    const tone = kindTone[view.kind];
    const Icon = view.kind === "stuck" ? AlertTriangle : view.price ? Coins : view.kind === "idle" ? Play : Flag;
    const primaryText = view.primary === "dispatch" ? (view.kind === "idle" ? tl("让 AI 开始") : tl("重试")) : view.primary === "resume" ? tl("恢复") : view.approveText ?? tl("通过");
    return (
        <li className={`flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border px-3 py-2 transition-colors duration-700 ${
            fresh ? "border-amber-300 bg-amber-50 dark:border-amber-800 dark:bg-amber-950/30" : focused ? "border-indigo-200 bg-indigo-50/40 dark:border-indigo-900 dark:bg-indigo-950/20" : "border-zinc-200/70 dark:border-zinc-800"}`}>
            <span className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-zinc-50 dark:bg-zinc-800 ${tone.text}`}><Icon size={14} /></span>
            <button type="button" onClick={onOpen} className="min-w-0 flex-1 basis-40 text-left">
                <div className="truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{task.title}</div>
                <div className={`truncate text-xs ${view.kind === "stuck" ? tone.text : "text-zinc-500"}`} title={view.reason}>
                    {stageName} · {view.label.replace(/^等你：|^卡住：/, "")}{view.reason && view.kind === "stuck" ? ` · ${view.reason}` : ""}
                </div>
            </button>
            <div className="ml-auto flex items-center gap-1.5">
                {view.price && (
                    <input value={price} onChange={(e) => setPrice(e.target.value)} placeholder={task.quote?.amount ? tl("改价 {0}", task.quote.amount) : tl("改价（可空）")}
                        className="w-28 rounded-lg border border-zinc-200 bg-white px-2 py-1 text-xs outline-none focus:ring-2 focus:ring-indigo-500/40 dark:border-zinc-700 dark:bg-zinc-900" />
                )}
                {view.kind === "wait" && <Button variant="outline" className="px-2.5 py-1 text-xs" onClick={onReject} disabled={busy}>{view.rejectText ?? tl("终止")}</Button>}
                <Button className="px-2.5 py-1 text-xs" onClick={onApprove} disabled={busy}>
                    {busy ? <Loader2 size={13} className="animate-spin" /> : view.primary === "dispatch" && view.kind === "stuck" ? <RotateCw size={13} /> : null}{primaryText}
                </Button>
            </div>
        </li>
    );
}

function TaskCard({ task, view, selected, onClick }: { task: PipelineTask; view: TaskView; selected: boolean; onClick: () => void }) {
    const tone = kindTone[view.kind];
    const tokens = totalTokens(task);
    return (
        <button type="button" onClick={onClick}
            className={`group relative w-full overflow-hidden rounded-xl bg-white p-2.5 text-left shadow-sm ring-1 transition hover:-translate-y-px hover:shadow-md dark:bg-zinc-900 [animation:pl-rise_.3s_ease-out] ${selected ? "ring-2 ring-indigo-500" : tone.ring}`}>
            <div className="truncate text-sm font-semibold text-zinc-900 dark:text-zinc-100">{task.title}</div>
            <div className={`mt-1.5 flex items-center gap-1.5 text-xs ${tone.text}`}>
                <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${tone.dot} ${view.kind === "ai" ? "animate-pulse" : ""}`} />
                <span className="truncate">{view.label}</span>
            </div>
            <div className="mt-1 flex items-center gap-1.5 font-mono text-[11px] text-zinc-400">
                <span>{task.id}</span>
                {tokens > 0 && <><span>·</span><span>{fmtTokens(tokens)} tok</span></>}
                {task.quote?.amount && <><span>·</span><span>{task.quote.amount}</span></>}
            </div>
            {view.kind === "ai" && <span className="pointer-events-none absolute inset-x-0 bottom-0 h-0.5 overflow-hidden"><span className="block h-full w-1/3 bg-gradient-to-r from-transparent via-indigo-500 to-transparent [animation:pl-sweep_1.6s_ease-in-out_infinite]" /></span>}
        </button>
    );
}

const RECENT_DONE = 2;

// Done / rejected projects. The newest deliveries stay visible next to the
// header so a project that just shipped is one click away; the rest fold.
function DoneBar({ tasks, onOpen }: { tasks: PipelineTask[]; onOpen: (id: string) => void }) {
    const [open, setOpen] = useState(false);
    const done = tasks.filter((t) => t.state === "done").length;
    const sorted = useMemo(() => [...tasks].sort((a, b) => (Date.parse(b.finished_at ?? "") || 0) - (Date.parse(a.finished_at ?? "") || 0)), [tasks]);
    const recent = sorted.filter((t) => t.state === "done").slice(0, RECENT_DONE);
    const rest = sorted.filter((t) => !recent.includes(t));
    const label = (
        <>
            <Check size={13} className="text-emerald-500" />{tl("已完成")} <b className="text-zinc-700 dark:text-zinc-300">{done}</b>
            {tasks.length - done > 0 && <> {tl("· 已终止")} {tasks.length - done}</>}
        </>
    );
    return (
        <div className="text-xs text-zinc-500">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                {rest.length > 0 ? (
                    <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} title={open ? tl("收起") : tl("展开其余 {0} 个", rest.length)}
                        className="flex items-center gap-1.5 hover:text-zinc-700 dark:hover:text-zinc-300">
                        {label}
                        <ChevronRight size={12} className={`transition-transform ${open ? "rotate-90" : ""}`} />
                    </button>
                ) : <span className="flex items-center gap-1.5">{label}</span>}
                {recent.map((t) => (
                    <button key={t.id} type="button" onClick={() => onOpen(t.id)}
                        title={t.finished_at ? tl("{0} 交付", new Date(t.finished_at).toLocaleString("zh-CN", { hour12: false })) : undefined}
                        className="flex max-w-[260px] items-center gap-1.5 rounded-lg border border-emerald-200 bg-emerald-50/70 px-2 py-1 text-zinc-700 transition-colors [animation:pl-rise_.25s_ease-out] hover:border-emerald-400 hover:bg-emerald-50 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-zinc-300 dark:hover:border-emerald-700">
                        <span className="truncate">{t.title}</span>
                        {t.finished_at && <span className="shrink-0 text-zinc-400">{agoText(t.finished_at)}</span>}
                    </button>
                ))}
            </div>
            {open && rest.length > 0 && (
                <div className="mt-2 flex flex-wrap gap-1.5">
                    {rest.map((t) => (
                        <button key={t.id} type="button" onClick={() => onOpen(t.id)}
                            className={`rounded-lg border px-2 py-1 ${t.state === "done" ? "border-emerald-200 text-zinc-700 dark:border-emerald-900 dark:text-zinc-300" : "border-zinc-200 text-zinc-400 line-through dark:border-zinc-800"}`}>
                            {t.title}
                        </button>
                    ))}
                </div>
            )}
        </div>
    );
}

function StatusPopover({ setup, onSetup, onClose, toast, refresh }: {
    setup: PipelineSetup; onSetup: (s: PipelineSetup) => void; onClose: () => void; toast: (t: string, tone?: "ok" | "err" | "info") => void; refresh: () => void;
}) {
    const [busy, setBusy] = useState(false);
    const items = [
        { label: tl("Pipeline 引擎"), ok: !!setup.engine_version, detail: setup.engine_version ? `v${setup.engine_version}` : tl("未安装") },
        { label: tl("控制面"), ok: setup.daemon_running, detail: setup.daemon_running ? tl("运行中") : tl("已停止") },
        { label: tl("执行团队服务"), ok: setup.studio_running, detail: setup.studio_running ? tl("运行中") : tl("未运行") },
    ];
    const fix = () => { setBusy(true); api.pipelineSetupStart().then(onSetup).finally(() => setBusy(false)); };
    const toggle = () => {
        setBusy(true);
        (setup.daemon_running ? api.pipelineDaemonStop() : api.pipelineDaemonStart())
            .then(() => { toast(setup.daemon_running ? tl("控制面已停止") : tl("控制面已启动")); return api.pipelineSetup().then(onSetup); })
            .catch((e: unknown) => toast(e instanceof Error ? e.message : String(e), "err"))
            .finally(() => { setBusy(false); refresh(); });
    };
    return (
        <>
            <div className="fixed inset-0 z-30" onClick={onClose} />
            <Card className="absolute left-0 top-9 z-40 w-[min(320px,calc(100vw-24px))] p-2 [animation:pl-fade_.15s_ease-out]">
                {setup.running ? <SetupSteps steps={setup.steps} /> : (
                    <ul>
                        {items.map((i) => (
                            <li key={i.label} className="flex items-center gap-2.5 rounded-lg px-2 py-2 text-sm">
                                <CircleDot size={14} className={i.ok ? "text-emerald-500" : "text-red-500"} />
                                <span className="text-zinc-700 dark:text-zinc-300">{i.label}</span>
                                <span className="ml-auto text-xs text-zinc-400">{i.detail}</span>
                            </li>
                        ))}
                    </ul>
                )}
                <div className="px-1"><SetupError setup={setup} /></div>
                <div className="mt-1 flex gap-1.5 border-t border-zinc-100 px-1 pt-2 dark:border-zinc-800">
                    {(!setup.daemon_running || !setup.studio_running || setup.error) && !setup.running && (
                        <Button className="flex-1 py-1.5 text-xs" onClick={fix} disabled={busy}><RotateCw size={13} />{tl("修复")}</Button>
                    )}
                    {!setup.running && (
                        <Button variant="outline" className="flex-1 py-1.5 text-xs" onClick={toggle} disabled={busy}>
                            {busy ? <Loader2 size={13} className="animate-spin" /> : setup.daemon_running ? <Square size={12} /> : <Play size={12} />}
                            {setup.daemon_running ? tl("停止控制面") : tl("启动控制面")}
                        </Button>
                    )}
                </div>
            </Card>
        </>
    );
}

function MoreMenu({ onRewizard }: { onRewizard: () => void }) {
    const [open, setOpen] = useState(false);
    return (
        <div className="relative">
            <button type="button" onClick={() => setOpen(!open)} className="rounded-lg p-2 text-zinc-500 transition hover:bg-zinc-200/60 dark:hover:bg-zinc-800" aria-label={tl("更多")}>
                <MoreHorizontal size={16} />
            </button>
            {open && (
                <>
                    <div className="fixed inset-0 z-30" onClick={() => setOpen(false)} />
                    <Card className="absolute right-0 top-10 z-40 w-40 p-1 [animation:pl-fade_.15s_ease-out]">
                        <button type="button" onClick={() => { setOpen(false); onRewizard(); }}
                            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-sm text-zinc-700 hover:bg-zinc-100 dark:text-zinc-300 dark:hover:bg-zinc-800">
                            <Sparkles size={14} />{tl("重走开通向导")}
                        </button>
                    </Card>
                </>
            )}
        </div>
    );
}

