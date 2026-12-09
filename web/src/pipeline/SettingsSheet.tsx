import { useEffect, useState } from "react";
import { CircleDot, Crown, KeyRound, Loader2, Mail, RotateCw, Sparkles, X } from "lucide-react";
import { api, type PipelineSetup } from "../api";
import { Button, Input } from "../components/ui";
import type { PipelineConfig, PipelineReport } from "./config";
import { SetupError, SetupSteps } from "./Onboarding";
import InvitesPanel from "./InvitesPanel";
import OutboundConfigPanel from "./OutboundEditor";
import ReportsPanel from "./ReportsPanel";
import SourceBrowsePanel from "./SourceBrowsePanel";
import TeamEditor from "./TeamEditor";

import { tl } from "../i18n";
const TABS = ["团队", "渠道", "外发", "周报", "邀请", "系统"] as const;
type Tab = (typeof TABS)[number];

type Props = {
    config: PipelineConfig;
    setup: PipelineSetup;
    onSetup: (s: PipelineSetup) => void;
    onClose: () => void;
    refresh: () => void;
    toast: (t: string, tone?: "ok" | "err" | "info") => void;
    onRewizard: () => void;
};

export default function SettingsSheet({ config, setup, onSetup, onClose, refresh, toast, onRewizard }: Props) {
    const [tab, setTab] = useState<Tab>("团队");
    // 邀请 only exists on consoles unlocked with an admin code.
    const tabs = TABS.filter((t) => t !== "邀请" || setup.access.role === "admin");
    return (
        <>
            <div className="fixed inset-0 z-40 bg-zinc-950/20 [animation:pl-fade_.2s_ease-out] dark:bg-zinc-950/50" onClick={onClose} />
            <aside className="fixed inset-x-0 bottom-0 z-50 flex max-h-[92vh] flex-col rounded-t-2xl border border-zinc-200/80 bg-white shadow-2xl [animation:pl-up_.28s_cubic-bezier(.2,.8,.2,1)] dark:border-zinc-800 dark:bg-zinc-900 md:inset-y-0 md:left-auto md:right-0 md:max-h-none md:w-[min(920px,92vw)] md:rounded-none md:rounded-l-2xl md:[animation:pl-left_.28s_cubic-bezier(.2,.8,.2,1)]">
                <div className="flex items-center gap-1 border-b border-zinc-100 px-3 pt-3 dark:border-zinc-800">
                    <div className="flex min-w-0 flex-1 gap-1 overflow-x-auto">
                        {tabs.map((t) => (
                            <button key={t} type="button" onClick={() => setTab(t)}
                                className={`relative whitespace-nowrap px-3 pb-2.5 pt-1 text-sm transition ${tab === t ? "font-medium text-zinc-900 dark:text-zinc-100" : "text-zinc-500 hover:text-zinc-700 dark:hover:text-zinc-300"}`}>
                                {tl(t)}
                                <span className={`absolute inset-x-2 bottom-0 h-0.5 rounded-full bg-indigo-600 transition-transform duration-200 ${tab === t ? "scale-x-100" : "scale-x-0"}`} />
                            </button>
                        ))}
                    </div>
                    <button type="button" onClick={onClose} className="mb-2 rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-800" aria-label={tl("关闭")}><X size={16} /></button>
                </div>
                <div className="min-h-0 flex-1 overflow-y-auto p-4" key={tab}>
                    <div className="[animation:pl-fade_.2s_ease-out]">
                        {tab === "团队" && <TeamEditor mode="settings" onSaved={refresh} />}
                        {tab === "渠道" && <ChannelsTab config={config} refresh={refresh} toast={toast} />}
                        {tab === "外发" && <OutboundConfigPanel onChanged={refresh} />}
                        {tab === "周报" && <ReportsTab />}
                        {tab === "邀请" && <InvitesPanel toast={toast} />}
                        {tab === "系统" && <SystemTab setup={setup} onSetup={onSetup} toast={toast} refresh={refresh} onRewizard={() => { onClose(); onRewizard(); }} />}
                    </div>
                </div>
            </aside>
        </>
    );
}

function ChannelsTab({ config, refresh, toast }: { config: PipelineConfig; refresh: () => void; toast: (t: string, tone?: "ok" | "err" | "info") => void }) {
    const sources = config.sources ?? [];
    const browsable = sources.filter((s) => s.kind === "email");
    const [tab, setTab] = useState<string | null>(browsable[0]?.id ?? null);
    const [tick, setTick] = useState(0);
    const [busy, setBusy] = useState<string | null>(null);
    return (
        <div className="space-y-4">
            <ul className="grid gap-2 sm:grid-cols-2">
                {sources.map((s) => (
                    <li key={s.id} className="flex items-center gap-2.5 rounded-xl bg-zinc-50 px-3 py-2.5 dark:bg-zinc-800/40">
                        <CircleDot size={14} className={s.status === "ok" ? "text-emerald-500" : s.status === "fail" ? "text-red-500" : "text-zinc-400"} />
                        <div className="min-w-0 flex-1">
                            <div className="truncate text-sm text-zinc-800 dark:text-zinc-200">{s.name}</div>
                            {s.detail && <div className="truncate text-xs text-zinc-500" title={s.detail}>{s.detail}</div>}
                        </div>
                    </li>
                ))}
            </ul>
            {browsable.length > 0 ? (
                <SourceBrowsePanel sources={browsable} browseTab={tab} selectTick={tick}
                    onSelectTab={(id) => { setTab(id); setTick((n) => n + 1); }} busy={busy} setBusy={setBusy}
                    onNotice={(m) => m && toast(m, /失败|错误/.test(m) ? "err" : "info")} onRefresh={refresh} onOpenLead={() => undefined} />
            ) : (
                <div className="flex items-center gap-2 rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-sm text-zinc-500 dark:border-zinc-700">
                    <Mail size={15} />{tl("还没接邮箱，需求先在工作台手动录入")}
                </div>
            )}
        </div>
    );
}

function ReportsTab() {
    const [reports, setReports] = useState<PipelineReport[]>([]);
    const [state, setState] = useState<"ok" | "offline" | "error">("ok");
    const [sel, setSel] = useState<string | null>(null);
    const [md, setMd] = useState<string | null>(null);
    useEffect(() => {
        api.pipelineReports()
            .then((r) => { if (r.reports == null) { setState("offline"); return; } setReports(r.reports); })
            .catch(() => setState("error"));
    }, []);
    const open = (id: string) => { setSel(id); setMd(null); api.pipelineReport(id).then((r) => setMd(r.markdown)).catch(() => setMd(tl("读取失败"))); };
    return (
        <div className="grid gap-4 md:grid-cols-[260px_minmax(0,1fr)]">
            <ReportsPanel reports={reports} reportsState={state} selectedReportId={sel} openReport={open} />
            {sel && (
                <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-xl bg-zinc-50 p-3 text-xs text-zinc-700 dark:bg-zinc-800/50 dark:text-zinc-300">
                    {md ?? tl("读取中…")}
                </pre>
            )}
        </div>
    );
}

function SystemTab({ setup, onSetup, toast, refresh, onRewizard }: {
    setup: PipelineSetup; onSetup: (s: PipelineSetup) => void; toast: (t: string, tone?: "ok" | "err" | "info") => void; refresh: () => void; onRewizard: () => void;
}) {
    const [busy, setBusy] = useState(false);
    const [swap, setSwap] = useState<string | null>(null);
    const exp = setup.access.expires ? new Date(setup.access.expires * 1000) : null;
    const admin = setup.access.role === "admin";
    const redeem = () => {
        if (!swap?.trim()) return;
        setBusy(true);
        api.pipelineAccessRedeem(swap, true)
            .then(() => api.pipelineSetup().then(onSetup))
            .then(() => { setSwap(null); toast(tl("邀请码已更换"), "ok"); })
            .catch((e: unknown) => toast(e instanceof Error ? e.message : String(e), "err"))
            .finally(() => setBusy(false));
    };
    const toggle = () => {
        setBusy(true);
        (setup.daemon_running ? api.pipelineDaemonStop() : api.pipelineDaemonStart())
            .then(() => api.pipelineSetup().then(onSetup))
            .catch((e: unknown) => toast(e instanceof Error ? e.message : String(e), "err"))
            .finally(() => { setBusy(false); refresh(); });
    };
    return (
        <div className="max-w-xl space-y-4">
            <div className="rounded-xl bg-zinc-50 px-3 py-3 dark:bg-zinc-800/40">
                <div className="flex items-center gap-3">
                    {admin ? <Crown size={16} className="text-amber-500" /> : <KeyRound size={16} className="text-indigo-500" />}
                    <div className="min-w-0 truncate text-sm text-zinc-700 dark:text-zinc-300">
                        {admin ? tl("超级邀请码") : tl("普通邀请码")}{setup.access.holder ? ` · ${setup.access.holder}` : ""}
                    </div>
                    <div className="ml-auto shrink-0 text-xs text-zinc-500">{exp ? tl("有效期至 {0}-{1}-{2}", exp.getFullYear(), String(exp.getMonth() + 1).padStart(2, "0"), String(exp.getDate()).padStart(2, "0")) : tl("长期有效")}</div>
                    {swap === null && <button type="button" onClick={() => setSwap("")} className="shrink-0 text-xs text-indigo-600 hover:underline dark:text-indigo-400">{tl("更换")}</button>}
                </div>
                {swap !== null && (
                    <form className="mt-2.5 flex gap-2 [animation:pl-fade_.2s_ease-out]" onSubmit={(e) => { e.preventDefault(); redeem(); }}>
                        <Input value={swap} onChange={(e) => setSwap(e.target.value)} autoFocus placeholder={tl("粘贴新的邀请码或邀请链接")} className="min-w-0 flex-1" />
                        <Button type="submit" disabled={busy || !swap.trim()}>{busy ? <Loader2 size={15} className="animate-spin" /> : tl("更换")}</Button>
                        <Button type="button" variant="ghost" onClick={() => setSwap(null)}>{tl("取消")}</Button>
                    </form>
                )}
            </div>
            <div>
                <SetupSteps steps={setup.steps.map((s) => s.id === "engine" && setup.engine_version && !s.detail ? { ...s, detail: `v${setup.engine_version}` } : s)} />
                <SetupError setup={setup} />
            </div>
            <div className="flex flex-wrap gap-2">
                <Button onClick={() => api.pipelineSetupStart().then(onSetup)} disabled={setup.running}>
                    {setup.running ? <Loader2 size={15} className="animate-spin" /> : <RotateCw size={15} />}{tl("检查并修复")}
                </Button>
                <Button variant="outline" onClick={toggle} disabled={busy || setup.running}>{setup.daemon_running ? tl("停止控制面") : tl("启动控制面")}</Button>
                <Button variant="ghost" onClick={onRewizard}><Sparkles size={15} />{tl("重走开通向导")}</Button>
            </div>
        </div>
    );
}
