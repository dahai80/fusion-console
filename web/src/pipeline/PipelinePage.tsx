import { useEffect, useMemo, useState } from "react";
import { Inbox, Info, ListChecks, Loader2, Play, Rocket, Square } from "lucide-react";
import { Card, ConfirmDialog } from "../components/ui";
import { api } from "../api";
import {
    leadSourceMeta, leadStateMeta, loadPipelineConfig, type LeadSource, type PipelineConfig, type PipelineReport,
    type PipelineSource, type PipelineTask, type SetupItem,
} from "./config";
import DetailPanel from "./DetailPanel";
import GatesPanel from "./GatesPanel";
import ReportsPanel from "./ReportsPanel";
import SourceBrowsePanel from "./SourceBrowsePanel";
import StageColumn from "./StageColumn";
import { usePipelineActions } from "./usePipelineActions";

const failMsg = (err: unknown): string => (err instanceof Error ? err.message : String(err));

// PipelinePage: data loading + composition. The stage/setup column, the task
// gate list, the per-source browse panel and the detail column live in their
// own files; run-mode mutations live in usePipelineActions. The gate act()
// stays here because it reads the quote-price input owned by this page.
export default function PipelinePage({ gateKeys = false }: { gateKeys?: boolean }) {
    const [config, setConfig] = useState<PipelineConfig | null>(null);
    const [source, setSource] = useState<PipelineSource>("offline");
    const [mode, setMode] = useState<"prepare" | "run">("prepare");
    const [setupId, setSetupId] = useState<string | null>(null);
    const [col2Tab, setCol2Tab] = useState<"queue" | "tasks" | "reports" | "browse">("queue");
    // M2 task 10: weekly report ledger + the opened report's markdown.
    const [reports, setReports] = useState<PipelineReport[]>([]);
    // Reports fetch health: "offline" = factory-ai integration disabled
    // (offline envelope), "error" = daemon RPC failed (502). Both render a
    // distinct degraded note on the reports tab — a 502 must never look like
    // an empty ledger.
    const [reportsState, setReportsState] = useState<"ok" | "offline" | "error">("ok");
    const [selectedReportId, setSelectedReportId] = useState<string | null>(null);
    const [reportMarkdown, setReportMarkdown] = useState<string | null>(null);
    const [selectedLeadId, setSelectedLeadId] = useState<string | null>(null);
    const [leadForm, setLeadForm] = useState(false);
    const [leadTitle, setLeadTitle] = useState("");
    const [leadSource, setLeadSource] = useState<LeadSource>("manual");
    const [leadBody, setLeadBody] = useState("");
    const [selectedId, setSelectedId] = useState<string | null>(null);
    const [stageId, setStageId] = useState<string | null>(null);
    const [quoteInput, setQuoteInput] = useState("");
    // M4 S0 browse: the parent keeps only the active source tab and a
    // selection tick; the browse fetch state and rows moved into
    // SourceBrowsePanel (Task 8 extraction).
    const [browseTab, setBrowseTab] = useState<string | null>(null);
    const [browseTick, setBrowseTick] = useState(0);
    // Daemon lifecycle controls: daemonDown = integration enabled but the
    // UDS socket does not answer (start button shows); busy while a start/
    // stop round trip is in flight; daemonError surfaces a failed start/stop
    // verbatim — never a silent no-op.
    const [daemonDown, setDaemonDown] = useState(false);
    // integration switch as reported by the server: tells the offline
    // banner whether to point at config.json or at the start button.
    const [daemonEnabled, setDaemonEnabled] = useState(false);
    const [daemonBusy, setDaemonBusy] = useState(false);
    const [daemonError, setDaemonError] = useState<string | null>(null);

    const checkDaemon = () => {
        api.pipelineDaemonStatus()
            .then((res) => { setDaemonEnabled(res.enabled); setDaemonDown(res.enabled && !res.running); })
            .catch(() => setDaemonDown(false));
    };

    const startDaemon = () => {
        setDaemonBusy(true);
        setDaemonError(null);
        api.pipelineDaemonStart()
            .then(() => {
                refresh();
                checkDaemon();
            })
            .catch((err) => setDaemonError(failMsg(err)))
            .finally(() => setDaemonBusy(false));
    };

    const stopDaemon = () => {
        if (!window.confirm("停止 factory-ai daemon？运行中的流水线状态保留，但轮询和探针暂停。")) return;
        setDaemonBusy(true);
        setDaemonError(null);
        api.pipelineDaemonStop()
            .then(() => {
                refresh();
                checkDaemon();
            })
            .catch((err) => setDaemonError(failMsg(err)))
            .finally(() => setDaemonBusy(false));
    };

    useEffect(() => {
        void loadPipelineConfig().then(({ config: cfg, source: src }) => {
            setConfig(cfg);
            setSource(src);
            setSelectedId(cfg.tasks.find((t) => t.state === "approval")?.id ?? cfg.tasks[0]?.id ?? null);
        });
        refreshReports();
        checkDaemon();
    }, []);

    // M2 task 10: refresh the report ledger (sent_at flips once the daemon's
    // self-send completes). Degraded legs are tracked and rendered: the
    // offline envelope (integration disabled) and a failed fetch (daemon RPC
    // error / transport down) each show their own degraded note — never an
    // indistinguishable "no reports" empty state.
    const refreshReports = () => {
        api.pipelineReports()
            .then((res) => {
                if (res.reports == null) {
                    setReportsState("offline");
                    setReports([]);
                    return;
                }
                setReportsState("ok");
                setReports(res.reports);
            })
            .catch(() => {
                setReportsState("error");
                setReports([]);
            });
    };

    const refresh = () => {
        void loadPipelineConfig().then(({ config: cfg, source: src }) => {
            setConfig(cfg);
            setSource(src);
            setSelectedId((cur) => (cur && cfg.tasks.some((t) => t.id === cur)
                ? cur
                : cfg.tasks.find((t) => t.state === "approval")?.id ?? cfg.tasks[0]?.id ?? null));
        });
        refreshReports();
        checkDaemon();
    };

    const {
        notice, setNotice, busy, setBusy, confirmReq, setConfirmReq,
        dispatchRun, outboundDraft, transmitDelivery, acceptDelivery, resumeTask,
    } = usePipelineActions(refresh);

    const stageMap = useMemo(() => new Map((config?.stages ?? []).map((s) => [s.id, s])), [config]);
    const openGates = useMemo(
        () => (config?.tasks ?? []).filter((t) => t.state === "gated" || t.state === "approval").length,
        [config],
    );
    const selected = config?.tasks.find((t) => t.id === selectedId) ?? null;
    const selectedStage = config?.stages.find((s) => s.id === stageId) ?? null;
    const selectedSetup = config?.setup.find((p) => p.id === setupId) ?? null;
    const selectedLead = config?.leads?.find((l) => l.id === selectedLeadId) ?? null;
    const setupDone = (config?.setup ?? []).filter((p) => p.status === "done").length;
    const probeFails = (config?.setup ?? []).filter((p) => p.probe?.status === "fail").length;
    const intakeOpen = setupDone === (config?.setup ?? []).length && probeFails === 0;
    const queueLeads = config?.leads ?? [];
    if (!config) {
        return <div className="flex h-full items-center justify-center text-sm text-zinc-500"><Loader2 className="mr-2 h-4 w-4 animate-spin" />加载 pipeline 配置…</div>;
    }

    const act = (task: PipelineTask, action: "approve" | "reject") => {
        // M3a quote price capture at G1: a non-blank quote-card input rides
        // the approve as price_override (latest approval wins); blank keeps
        // the legacy no-price decide.
        const price = task.state === "approval" ? quoteInput.trim() : "";
        setNotice(`${task.id} 闸门${action === "approve" ? "批准" : "打回"}处理中…`);
        api.pipelineGate(task.id, { action, ...(action === "approve" && price !== "" ? { price } : {}) })
            .then((res) => {
                setNotice(`${task.id} 闸门${action === "approve" ? "批准" : "打回"}成功 · ${res.notice}`);
                setQuoteInput("");
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 闸门操作失败：${err instanceof Error ? err.message : String(err)}`);
            });
    };

    const openTask = (id: string) => {
        setSelectedId(id);
        // Quote price input belongs to the selected task only — never carry a
        // typed price across a task switch (would attach to the wrong quote).
        setQuoteInput("");
        setStageId(null);
        setSelectedLeadId(null);
        setLeadForm(false);
        setSelectedReportId(null);
    };

    const openSetup = (id: string) => {
        setSetupId(id);
        setStageId(null);
        setSelectedId(null);
        setSelectedLeadId(null);
        setLeadForm(false);
        setSelectedReportId(null);
    };

    const openLead = (id: string) => {
        setSelectedLeadId(id);
        setLeadForm(false);
        setStageId(null);
        setSelectedId(null);
        setSelectedReportId(null);
    };

    // M2 task 10: open one report — fetch its stored markdown (fail visible
    // in the notice; report.get is never silently degraded to empty content).
    const openReport = (id: string) => {
        setSelectedReportId(id);
        setReportMarkdown(null);
        setStageId(null);
        setSelectedId(null);
        setSelectedLeadId(null);
        setLeadForm(false);
        setSetupId(null);
        setNotice(`${id} 报告加载中…`);
        api.pipelineReport(id)
            .then((res) => {
                setReportMarkdown(res.markdown);
                setNotice(null);
            })
            .catch((err: unknown) => {
                setNotice(`${id} 报告读取失败：${failMsg(err)}`);
                setSelectedReportId(null);
            });
    };

    const submitLead = () => {
        if (!leadTitle.trim()) return;
        setNotice("需求提交中…");
        api.pipelineLeadSubmit({ source: leadSource, title: leadTitle.trim(), raw: leadBody.trim() || undefined })
            .then((res) => {
                setNotice(`${res.id} 已入队（source=${leadSource}）— factory-ai lead.create 幂等键 (source, external_ref)`);
                setLeadTitle(""); setLeadBody(""); setLeadForm(false);
                setCol2Tab("queue");
                setSelectedLeadId(res.id);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`需求提交失败：${err instanceof Error ? err.message : String(err)}`);
            });
    };

    const advanceLead = (leadId: string, action: "screen" | "reject") => {
        const op = action === "screen" ? "project" : action;
        setNotice(`${leadId} ${action === "screen" ? "立项处理中…" : "筛掉处理中…"}`);
        api.pipelineLeadOp(leadId, op)
            .then((res) => {
                setNotice(`${leadId} 已立项 · ${res.code}`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${leadId} 操作失败：${err instanceof Error ? err.message : String(err)}`);
            });
    };

    // Readiness and probes are computed by factory-ai; the setup button only
    // re-fetches them (it never marks anything locally).
    const toggleSetup = (item: SetupItem) => {
        setNotice(`${item.id} ${item.name} — 已重新检测：就绪状态与探针由 factory-ai 服务端计算`);
        refresh();
    };
    const offline = source === "offline";

    // M4 S0 browse: run-mode S0 click replaces the old stage-detail flow with
    // the per-source browse panel (middle column, tab pattern of 需求队列/
    // 项目任务/周报). S1-S5 keep the stage detail panel untouched. The tick
    // rides selection so SourceBrowsePanel refetches on every (re)selection.
    const selectBrowseTab = (srcId: string | null) => {
        setBrowseTab(srcId);
        if (srcId) setBrowseTick((n) => n + 1);
    };

    const openBrowse = () => {
        setStageId(null);
        setSelectedId(null);
        setSelectedLeadId(null);
        setLeadForm(false);
        setSelectedReportId(null);
        setSetupId(null);
        setCol2Tab("browse");
        selectBrowseTab(browseTab ?? config?.sources?.[0]?.id ?? null);
    };

    return (
        <div className="mx-auto flex h-full max-w-[1600px] flex-col gap-4 p-4">
            <div className="flex flex-wrap items-center gap-3">
                <h1 className="text-lg font-semibold text-zinc-900 dark:text-zinc-100">Pipeline · {config.name}</h1>
                <span className="rounded-full border border-zinc-200/80 bg-white px-2 py-0.5 text-xs text-zinc-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">
                    {source === "api" ? "API · factory-ai 控制面" : "离线 · 内置 demo 配置"}
                </span>
                {source === "api" && !daemonDown && (
                    <button type="button" onClick={stopDaemon} disabled={daemonBusy} title="停止 factory-ai daemon"
                        className="flex items-center gap-1 rounded-lg border border-zinc-200/80 px-2 py-1 text-xs text-zinc-500 transition hover:bg-zinc-100 disabled:opacity-50 dark:border-zinc-800 dark:text-zinc-400 dark:hover:bg-zinc-800">
                        {daemonBusy ? <Loader2 size={12} className="animate-spin" /> : <Square size={11} />}停止 daemon
                    </button>
                )}
                {source === "offline" && daemonDown && (
                    <span className="flex items-center gap-2 rounded-xl border border-red-300 bg-red-50 px-2.5 py-1 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                        factory-ai daemon 未运行
                        <button type="button" onClick={startDaemon} disabled={daemonBusy}
                            className="flex items-center gap-1 rounded-lg bg-indigo-600 px-2 py-0.5 text-xs font-medium text-white transition hover:bg-indigo-500 disabled:opacity-50">
                            {daemonBusy ? <Loader2 size={12} className="animate-spin" /> : <Play size={11} />}启动
                        </button>
                    </span>
                )}
                {daemonError && (
                    <span className="rounded-xl border border-red-300 bg-red-50 px-2.5 py-1 text-xs text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                        {daemonError}
                    </span>
                )}
                <div className="flex overflow-hidden rounded-xl border border-zinc-200/80 text-xs dark:border-zinc-800">
                    <button type="button" onClick={() => { setMode("prepare"); setStageId(null); setLeadForm(false); setSelectedLeadId(null); setSelectedReportId(null); setCol2Tab("queue"); }}
                        className={`flex items-center gap-1.5 px-3 py-1.5 transition ${mode === "prepare" ? "bg-indigo-600 text-white" : "bg-white text-zinc-600 hover:bg-zinc-100 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"}`}>
                        <ListChecks size={13} />准备工作
                        <span className={mode === "prepare" ? "text-indigo-200" : "text-zinc-400"}>{setupDone}/{config.setup.length}</span>
                    </button>
                    <button type="button" onClick={() => { setMode("run"); setSetupId(null); setLeadForm(false); }}
                        className={`flex items-center gap-1.5 border-l border-zinc-200/80 px-3 py-1.5 transition dark:border-zinc-800 ${mode === "run" ? "bg-indigo-600 text-white" : "bg-white text-zinc-600 hover:bg-zinc-100 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"}`}>
                        <Rocket size={13} />运行中
                    </button>
                </div>
                {!offline && mode === "prepare" && setupDone < config.setup.length && (
                    <span className="rounded-xl border border-amber-300 bg-amber-50 px-2.5 py-1 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                        准备未完成：需求源 / 脚手架 / 团队 / 外发通道就绪后，需求才会流入流水线
                    </span>
                )}
                {!offline && probeFails > 0 && (
                    <span className="rounded-xl border border-red-300 bg-red-50 px-2.5 py-1 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                        探针失败 {probeFails} 项 — intake fail-closed（fail-closed 闸门关闭）
                    </span>
                )}
                {!offline && <span className="ml-auto text-xs text-zinc-500">闸门 open: <b className="text-amber-500">{openGates}</b></span>}
            </div>
            {offline && (
                // The demo config ships fake probe failures, sources and tasks;
                // without this banner they read as the user's own environment.
                <div className="flex items-start gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-xs leading-relaxed text-amber-800 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200">
                    <Info size={14} className="mt-0.5 shrink-0" />
                    <div>
                        <b>示例数据</b>：未连接 factory-ai 控制面，下面的需求源、探针结果和任务都是内置演示，不代表你的环境，无需处理。
                        {daemonEnabled
                            ? " 连接后显示真实状态：点上方「启动」拉起 factory-ai daemon。"
                            : <> 要接真实数据：在 config.json 加 <code className="font-mono">{'"factory_ai": {"enabled": true}'}</code> 并装好 factory-ai daemon，见 README「Pipeline page」。</>}
                    </div>
                </div>
            )}
            {notice && (
                <div className="rounded-xl border border-indigo-200/60 bg-indigo-50 px-3 py-2 text-xs text-indigo-600 dark:border-indigo-900 dark:bg-indigo-950/40 dark:text-indigo-300">{notice}</div>
            )}
            <div className={`grid min-h-0 flex-1 grid-cols-1 gap-4 ${mode === "run" ? "lg:grid-cols-[240px_1fr_360px]" : "lg:grid-cols-[240px_1fr]"}`}>
                {/* column 1: setup flow (prepare) / stage machine (run) */}
                <StageColumn
                    config={config} mode={mode} setupId={setupId} stageId={stageId} col2Tab={col2Tab}
                    selectedStageId={selected?.stageId ?? null}
                    openSetup={openSetup} openStage={setStageId} openBrowse={openBrowse}
                />

                {/* column 2: task list (run only — prepare mode drops the middle column) */}
                {mode === "run" && (
                <Card className="min-h-0 overflow-y-auto p-3">
                        <>
                            <div className="mb-2 flex items-center gap-1">
                                <button type="button" onClick={() => setCol2Tab("queue")}
                                    className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${col2Tab === "queue" ? "bg-indigo-600 text-white" : "text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"}`}>
                                    需求队列 {queueLeads.length > 0 && <span className={col2Tab === "queue" ? "text-indigo-200" : "text-zinc-400"}>{queueLeads.length}</span>}
                                </button>
                                <button type="button" onClick={() => setCol2Tab("tasks")}
                                    className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${col2Tab === "tasks" ? "bg-indigo-600 text-white" : "text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"}`}>
                                    项目任务 {config.tasks.length > 0 && <span className={col2Tab === "tasks" ? "text-indigo-200" : "text-zinc-400"}>{config.tasks.length}</span>}
                                </button>
                                <button type="button" onClick={() => { setCol2Tab("reports"); refreshReports(); }}
                                    className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${col2Tab === "reports" ? "bg-indigo-600 text-white" : "text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"}`}>
                                    周报 {reports.length > 0 && <span className={col2Tab === "reports" ? "text-indigo-200" : "text-zinc-400"}>{reports.length}</span>}
                                </button>
                                <button type="button" onClick={openBrowse}
                                    className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${col2Tab === "browse" ? "bg-indigo-600 text-white" : "text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"}`}>
                                    源浏览
                                </button>
                            </div>
                            {col2Tab === "queue" && (
                                <ul className="space-y-2">
                                    {queueLeads.map((l) => {
                                        const sm = leadSourceMeta[l.source];
                                        return (
                                            <li key={l.id}>
                                                <button type="button" onClick={() => openLead(l.id)}
                                                    className={`w-full rounded-xl border px-3 py-2.5 text-left transition ${l.id === selectedLeadId
                                                        ? "border-indigo-300 bg-indigo-50/60 dark:border-indigo-800 dark:bg-indigo-950/30"
                                                        : "border-zinc-200/80 bg-white hover:border-zinc-300 dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-zinc-700"}`}>
                                                    <div className="flex items-center gap-2">
                                                        <Inbox size={15} className="text-zinc-400" />
                                                        <span className="font-mono text-xs text-zinc-400">{l.id}</span>
                                                        <span className="flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{l.title}</span>
                                                        <span className={`rounded-lg px-1.5 py-0.5 text-xs ${sm.cls}`}>{sm.label}</span>
                                                    </div>
                                                    <div className="mt-1 flex items-center gap-2 pl-6 text-xs text-zinc-500">
                                                        <span>{leadStateMeta[l.state].label}</span>
                                                        <span>· {l.receivedAt}</span>
                                                        {l.dedup === "duplicate" && <span className="rounded-lg bg-amber-100 px-1.5 py-0.5 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">去重合并</span>}
                                                    </div>
                                                    {l.note && <div className="mt-0.5 pl-6 text-xs text-zinc-400">{l.note}</div>}
                                                </button>
                                            </li>
                                        );
                                    })}
                                </ul>
                            )}
                            {col2Tab === "tasks" && (
                                <GatesPanel
                                    tasks={config.tasks} stageMap={stageMap} selectedId={selectedId}
                                    gateKeys={gateKeys} openTask={openTask} act={act}
                                />
                            )}
                            {col2Tab === "reports" && (
                                <ReportsPanel
                                    reports={reports} reportsState={reportsState}
                                    selectedReportId={selectedReportId} openReport={openReport}
                                />
                            )}
                            {col2Tab === "browse" && (
                                <SourceBrowsePanel
                                    sources={config.sources ?? []} browseTab={browseTab} selectTick={browseTick}
                                    onSelectTab={selectBrowseTab} busy={busy} setBusy={setBusy}
                                    onNotice={setNotice} onRefresh={refresh} onOpenLead={openLead}
                                />
                            )}
                        </>
                </Card>
                )}

                {/* column 3: requirement detail / prepare overview */}
                <DetailPanel
                    mode={mode} sources={config.sources} tasks={config.tasks} reports={reports}
                    leadForm={leadForm} setLeadForm={setLeadForm}
                    leadTitle={leadTitle} setLeadTitle={setLeadTitle}
                    leadSource={leadSource} setLeadSource={setLeadSource}
                    leadBody={leadBody} setLeadBody={setLeadBody}
                    submitLead={submitLead} advanceLead={advanceLead}
                    selectedLead={selectedLead}
                    clearLead={() => { setLeadForm(false); setSelectedLeadId(null); }}
                    selectedSetup={selectedSetup} clearSetup={() => setSetupId(null)}
                    clearSelection={() => { setSetupId(null); setSelectedLeadId(null); }}
                    col2Tab={col2Tab}
                    toggleSetup={toggleSetup} onNotice={setNotice} refresh={refresh}
                    intakeOpen={intakeOpen} offline={offline}
                    selectedStage={selectedStage} onBackStage={() => setStageId(null)}
                    openTask={openTask}
                    selectedReportId={selectedReportId} clearReport={() => setSelectedReportId(null)}
                    reportMarkdown={reportMarkdown}
                    selected={selected} stageMap={stageMap}
                    quoteInput={quoteInput} setQuoteInput={setQuoteInput}
                    act={act} busy={busy}
                    dispatchRun={dispatchRun} resumeTask={resumeTask}
                    outboundDraft={outboundDraft} transmitDelivery={transmitDelivery} acceptDelivery={acceptDelivery}
                />
            </div>
            <ConfirmDialog request={confirmReq} onCancel={() => setConfirmReq(null)} />
        </div>
    );
}
