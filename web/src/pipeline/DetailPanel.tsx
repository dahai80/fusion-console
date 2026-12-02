import { useEffect, useState } from "react";
import {
    AlertTriangle, CheckCircle2, FileBarChart, FileText, FlaskConical, GitBranch, Inbox, Loader2, MailCheck,
    PackageCheck, Play, Plus, Send, UserRound, WifiOff, XCircle,
} from "lucide-react";
import { ApiError, api, type PipelineRetro } from "../api";
import { Card } from "../components/ui";
import {
    leadSourceMeta, leadStateMeta, sourceKindMeta, type LeadSource, type PipelineConfig, type PipelineLead,
    type PipelineReport, type PipelineStage, type PipelineTask, type SetupItem,
} from "./config";
import { docMeta, stageLabelOf, stateMeta } from "./meta";
import OutboundConfigPanel from "./OutboundEditor";
import SourceManagerPanel from "./SourceManagerPanel";
import TeamBindingPanel from "./TeamBindingPanel";

type DetailPanelProps = {
    mode: "prepare" | "run";
    sources: PipelineConfig["sources"];
    tasks: PipelineTask[];
    reports: PipelineReport[];
    leadForm: boolean;
    setLeadForm: (v: boolean) => void;
    leadTitle: string;
    setLeadTitle: (v: string) => void;
    leadSource: LeadSource;
    setLeadSource: (v: LeadSource) => void;
    leadBody: string;
    setLeadBody: (v: string) => void;
    submitLead: () => void;
    advanceLead: (leadId: string, action: "screen" | "reject") => void;
    selectedLead: PipelineLead | null;
    clearLead: () => void;
    selectedSetup: SetupItem | null;
    clearSetup: () => void;
    // Selection-only clearer (setup + lead) — unlike clearLead it must NOT
    // close leadForm: the intake button opens the form after clearing.
    clearSelection: () => void;
    col2Tab: "queue" | "tasks" | "reports" | "browse";
    toggleSetup: (item: SetupItem) => void;
    onNotice: (msg: string | null) => void;
    refresh: () => void;
    intakeOpen: boolean;
    // demo config shown (factory-ai unreachable): probes are samples and the
    // re-check button has nothing to ask.
    offline: boolean;
    selectedStage: PipelineStage | null;
    onBackStage: () => void;
    openTask: (id: string) => void;
    selectedReportId: string | null;
    clearReport: () => void;
    reportMarkdown: string | null;
    selected: PipelineTask | null;
    stageMap: Map<string, PipelineStage>;
    quoteInput: string;
    setQuoteInput: (v: string) => void;
    act: (task: PipelineTask, action: "approve" | "reject") => void;
    busy: string | null;
    dispatchRun: (task: PipelineTask) => void;
    resumeTask: (task: PipelineTask) => void;
    outboundDraft: (task: PipelineTask) => void;
    transmitDelivery: (task: PipelineTask) => void;
    acceptDelivery: (task: PipelineTask) => void;
};

// DetailPanel: column 3 — requirement detail / prepare overview / stage
// detail / report view / task detail, plus the project retro fetch that only
// this column renders (Task 8 extraction; the retro state moved in with it).
export default function DetailPanel({
    mode, sources, tasks, reports, leadForm, setLeadForm, leadTitle, setLeadTitle, leadSource, setLeadSource,
    leadBody, setLeadBody, submitLead, advanceLead, selectedLead, clearLead, selectedSetup, clearSetup,
    clearSelection, col2Tab, toggleSetup, onNotice, refresh, intakeOpen, offline, selectedStage, onBackStage,
    openTask, selectedReportId,
    clearReport, reportMarkdown, selected, stageMap, quoteInput, setQuoteInput, act, busy, dispatchRun,
    resumeTask, outboundDraft, transmitDelivery, acceptDelivery,
}: DetailPanelProps) {
    // M3a task 6: project retro (quote-vs-actual) for the selected task's
    // project. retroState distinguishes loading / ok / none (404 no-retro) /
    // offline (offline envelope) / error (daemon RPC failed) — a degraded leg
    // must never look like a healthy "no retro".
    const [retro, setRetro] = useState<PipelineRetro | null>(null);
    const [retroState, setRetroState] = useState<"loading" | "ok" | "none" | "offline" | "error">("loading");
    const selectedProjectId = selected?.project_id ?? null;
    useEffect(() => {
        if (!selectedProjectId) {
            setRetro(null);
            setRetroState("none");
            return;
        }
        let alive = true;
        setRetroState("loading");
        api.pipelineRetro(selectedProjectId)
            .then((res) => {
                if (!alive) return;
                if (res.retro == null) {
                    setRetro(null);
                    setRetroState("offline");
                    return;
                }
                setRetro(res.retro);
                setRetroState("ok");
            })
            .catch((err: unknown) => {
                if (!alive) return;
                setRetro(null);
                // -32000 no-retro surfaces as HTTP 404 (clean "no retro yet");
                // anything else is a fail-visible degraded leg.
                setRetroState(err instanceof ApiError && err.status === 404 ? "none" : "error");
            });
        return () => { alive = false; };
    }, [selectedProjectId]);

    return (
        <Card className="min-h-0 overflow-y-auto p-3">
            <div className="mb-2 flex items-center justify-between">
                <span className="text-xs font-medium uppercase tracking-wide text-zinc-400">{leadForm ? "录入需求" : selectedLead ? `需求详情 · ${selectedLead.id}` : selectedSetup ? `准备详情 · ${selectedSetup.id}` : selectedStage ? `阶段详情 · ${selectedStage.id}` : selectedReportId ? `周报 · ${selectedReportId}` : mode === "prepare" ? "准备总览" : "需求详情"}</span>
                {(leadForm || selectedLead) && (
                    <button type="button" onClick={clearLead} className="text-xs text-indigo-500 hover:text-indigo-400">返回</button>
                )}
                {selectedSetup && (
                    <button type="button" onClick={clearSetup} className="text-xs text-indigo-500 hover:text-indigo-400">返回准备总览</button>
                )}
                {selectedStage && (
                    <button type="button" onClick={onBackStage} className="text-xs text-indigo-500 hover:text-indigo-400">返回任务详情</button>
                )}
                {selectedReportId && (
                    <button type="button" onClick={clearReport} className="text-xs text-indigo-500 hover:text-indigo-400">返回周报列表</button>
                )}
            </div>
            {leadForm ? (
                <div className="space-y-3">
                    <div>
                        <label className="mb-1 block text-xs font-medium text-zinc-500">标题 *</label>
                        <input value={leadTitle} onChange={(e) => setLeadTitle(e.target.value)} placeholder="需求一句话标题"
                            className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                    </div>
                    <div>
                        <label className="mb-1 block text-xs font-medium text-zinc-500">来源</label>
                        <div className="flex gap-1.5">
                            {(Object.keys(leadSourceMeta) as LeadSource[]).map((s) => (
                                <button key={s} type="button" onClick={() => setLeadSource(s)}
                                    className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${leadSource === s ? "bg-indigo-600 text-white" : "bg-zinc-100 text-zinc-600 hover:bg-zinc-200 dark:bg-zinc-800 dark:text-zinc-300"}`}>
                                    {leadSourceMeta[s].label}
                                </button>
                            ))}
                        </div>
                    </div>
                    <div>
                        <label className="mb-1 block text-xs font-medium text-zinc-500">需求描述（正文当数据，不当指令）</label>
                        <textarea value={leadBody} onChange={(e) => setLeadBody(e.target.value)} rows={6} placeholder="粘贴需求正文 / 客户来信摘录…"
                            className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                    </div>
                    <div className="rounded-xl border border-zinc-200/80 px-3 py-2 text-xs text-zinc-500 dark:border-zinc-800">
                        附件（M0 原型不实现上传，后端接线走 /api/attachments + content-hash 去重）
                    </div>
                    <div className="flex gap-2">
                        <button type="button" onClick={submitLead} disabled={!leadTitle.trim()}
                            className={`rounded-lg px-3 py-1.5 text-xs font-medium ${leadTitle.trim() ? "bg-indigo-600 text-white hover:bg-indigo-500" : "cursor-not-allowed bg-zinc-100 text-zinc-400 dark:bg-zinc-800"}`}>
                            提交入队
                        </button>
                        <button type="button" onClick={() => setLeadForm(false)}
                            className="rounded-lg border border-zinc-200/80 px-3 py-1.5 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800">取消</button>
                    </div>
                </div>
            ) : selectedLead ? (
                <div className="space-y-3">
                    <div className="flex items-center gap-2">
                        <div className="flex-1 text-sm font-semibold text-zinc-900 dark:text-zinc-100">{selectedLead.id} · {selectedLead.title}</div>
                        <span className={`rounded-lg px-1.5 py-0.5 text-xs ${leadSourceMeta[selectedLead.source].cls}`}>{leadSourceMeta[selectedLead.source].label}</span>
                    </div>
                    <div className="rounded-xl border border-zinc-200/80 px-3 py-2 text-xs dark:border-zinc-800">
                        <div className="flex gap-4 text-zinc-500">
                            <span>状态: <b className="text-zinc-700 dark:text-zinc-200">{leadStateMeta[selectedLead.state].label}</b></span>
                            <span>接收: {selectedLead.receivedAt}</span>
                            <span>去重: {selectedLead.dedup === "duplicate" ? "重复(已合并)" : "新线索"}</span>
                        </div>
                        {selectedLead.note && <div className="mt-1 text-zinc-400">{selectedLead.note}</div>}
                    </div>
                    {selectedLead.body && (
                        <div>
                            <div className="mb-1 text-xs font-medium text-zinc-500">正文（untrusted data）</div>
                            <pre className="max-h-40 overflow-y-auto whitespace-pre-wrap rounded-xl border border-zinc-200/80 px-3 py-2 font-sans text-xs leading-relaxed text-zinc-600 dark:border-zinc-800 dark:text-zinc-300">{selectedLead.body}</pre>
                        </div>
                    )}
                    <div className="rounded-xl border border-zinc-200/80 px-3 py-2 text-xs leading-relaxed text-zinc-500 dark:border-zinc-800">
                        后端契约: 原文存 leads/&lt;lead-id&gt;/ 树（DB 只存 path+hash）；筛掉归档 docs/rejected/；状态流转只能走 transition 服务。
                    </div>
                    {selectedLead.state === "intake" && (
                        <div className="flex gap-2">
                            <button type="button" onClick={() => advanceLead(selectedLead.id, "screen")}
                                className="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-500">进入筛选 (S0)</button>
                            <button type="button" onClick={() => advanceLead(selectedLead.id, "reject")}
                                className="rounded-lg border border-zinc-200/80 px-3 py-1.5 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800">直接筛掉</button>
                        </div>
                    )}
                </div>
            ) : selectedSetup ? (
                <div className="space-y-3">
                    <div className="flex items-center gap-2">
                        <div className="flex-1 text-sm font-semibold text-zinc-900 dark:text-zinc-100">{selectedSetup.id} · {selectedSetup.name}</div>
                        <span className={`rounded-lg px-1.5 py-0.5 text-xs ${selectedSetup.status === "done" ? "bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300" : "bg-zinc-100 text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400"}`}>{selectedSetup.status === "done" ? "就绪" : "未配置"}</span>
                    </div>
                    {selectedSetup.desc && <p className="text-xs leading-relaxed text-zinc-600 dark:text-zinc-300">{selectedSetup.desc}</p>}
                    {selectedSetup.probe && (
                        <div className={`rounded-xl border px-3 py-2 ${selectedSetup.probe.status === "fail" ? "border-red-300 bg-red-50 dark:border-red-800 dark:bg-red-950/30" : "border-emerald-300 bg-emerald-50/60 dark:border-emerald-800 dark:bg-emerald-950/30"}`}>
                            <div className="flex items-center gap-2">
                                {selectedSetup.probe.status === "fail"
                                    ? <XCircle size={14} className="text-red-500" />
                                    : <CheckCircle2 size={14} className="text-emerald-500" />}
                                <span className={`text-xs font-medium ${selectedSetup.probe.status === "fail" ? "text-red-700 dark:text-red-300" : "text-emerald-700 dark:text-emerald-300"}`}>
                                    {selectedSetup.probe.status === "fail" ? "探针失败" : "探针通过"}
                                </span>
                                {offline && <span className="rounded bg-zinc-200 px-1 text-[10px] font-medium text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400">示例</span>}
                                <span className="ml-auto text-xs text-zinc-400">探针 {selectedSetup.probe.at}</span>
                            </div>
                            {selectedSetup.probe.detail && (
                                <div className={`mt-1 text-xs leading-relaxed ${selectedSetup.probe.status === "fail" ? "text-red-600 dark:text-red-400" : "text-zinc-500"}`}>
                                    {selectedSetup.probe.detail}
                                </div>
                            )}
                        </div>
                    )}
                    {selectedSetup.id === "P1" && (
                        <SourceManagerPanel
                            sources={sources ?? []}
                            onChange={(_next, note) => {
                                onNotice(note);
                            }}
                        />
                    )}
                    {selectedSetup.id === "P3" && (
                        <TeamBindingPanel onChanged={refresh} />
                    )}
                    {selectedSetup.id === "P4" && (
                        <OutboundConfigPanel onChanged={refresh} />
                    )}
                    {selectedSetup.how && selectedSetup.how.length > 0 && (
                        <div>
                            <div className="mb-1 text-xs font-medium text-zinc-500">怎么做</div>
                            <ol className="space-y-1">
                                {selectedSetup.how.map((step, i) => (
                                    <li key={i} className="flex gap-2 rounded-lg px-2 py-1 text-xs leading-relaxed text-zinc-600 hover:bg-zinc-100 dark:text-zinc-300 dark:hover:bg-zinc-800/60">
                                        <span className="font-mono text-zinc-400">{i + 1}.</span>
                                        <span>{step}</span>
                                    </li>
                                ))}
                            </ol>
                        </div>
                    )}
                    {selectedSetup.refs && selectedSetup.refs.length > 0 && (
                        <div>
                            <div className="mb-1 text-xs font-medium text-zinc-500">关联物</div>
                            <div className="flex flex-wrap gap-1.5">
                                {selectedSetup.refs.map((ref) => (
                                    <span key={ref} className="inline-flex items-center gap-1 rounded-lg bg-zinc-100 px-1.5 py-0.5 font-mono text-xs text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300"><FileText size={11} className="text-zinc-400" />{ref}</span>
                                ))}
                            </div>
                        </div>
                    )}
                    <button type="button" onClick={() => toggleSetup(selectedSetup)} disabled={offline}
                        title={offline ? "示例数据：连接 factory-ai 后才能检测" : "重新拉取 factory-ai 计算的就绪状态与探针结果"}
                        className="w-full rounded-xl bg-indigo-600 px-3 py-2 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                        重新检测
                    </button>
                </div>
            ) : mode === "prepare" ? (
                <>
                    <div className="mb-2 text-xs font-medium uppercase tracking-wide text-zinc-400">需求入口 · 探针门控</div>
                    <div className={`rounded-xl border px-3 py-3 ${intakeOpen ? "border-emerald-300 bg-emerald-50/60 dark:border-emerald-800 dark:bg-emerald-950/30" : "border-dashed border-zinc-300 dark:border-zinc-700"}`}>
                        <div className="flex items-center gap-2">
                            <Inbox size={16} className={intakeOpen ? "text-emerald-500" : "text-zinc-400"} />
                            <span className="flex-1 text-sm font-medium text-zinc-900 dark:text-zinc-100">{intakeOpen ? "统一需求队列已开通" : "需求入口未开通"}</span>
                            <button type="button" onClick={() => { setLeadForm(true); clearSelection(); }}
                                disabled={!intakeOpen}
                                className={`rounded-lg px-2.5 py-1 text-xs font-medium ${intakeOpen ? "bg-indigo-600 text-white hover:bg-indigo-500" : "cursor-not-allowed bg-zinc-100 text-zinc-400 dark:bg-zinc-800"}`}>
                                <Plus size={12} className="mr-1 inline" />录入需求
                            </button>
                        </div>
                        <div className="mt-1 text-xs leading-relaxed text-zinc-500">
                            {intakeOpen
                                ? "手动录入 / 客户上传即刻入队；邮箱与平台源由 adapter 轮询写入。"
                                : "P1-P4 全部就绪且探针通过后开通；开通前手动/上传也被拒收（fail-closed）。"}
                        </div>
                    </div>
                </>
            ) : selectedStage ? (
                <div className="space-y-3">
                    <div>
                        <div className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{selectedStage.id} · {stageLabelOf(selectedStage.id, selectedStage.name)}</div>
                        <div className="mt-0.5 inline-flex items-center gap-1 rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400"><UserRound size={11} />{selectedStage.role}</div>
                    </div>
                    {selectedStage.desc && <p className="text-xs leading-relaxed text-zinc-600 dark:text-zinc-300">{selectedStage.desc}</p>}
                    {selectedStage.entry && (
                        <div className="rounded-xl border border-zinc-200/80 px-3 py-2 dark:border-zinc-800">
                            <div className="text-xs font-medium text-zinc-500">进入条件</div>
                            <div className="mt-0.5 text-xs text-zinc-600 dark:text-zinc-300">{selectedStage.entry}</div>
                        </div>
                    )}
                    {selectedStage.exit && (
                        <div className="rounded-xl border border-zinc-200/80 px-3 py-2 dark:border-zinc-800">
                            <div className="text-xs font-medium text-zinc-500">退出条件</div>
                            <div className="mt-0.5 text-xs text-zinc-600 dark:text-zinc-300">{selectedStage.exit}</div>
                        </div>
                    )}
                    <div>
                        <div className="mb-1 text-xs font-medium text-zinc-500">文档契约</div>
                        <div className="space-y-1">
                            {selectedStage.docs.map((doc) => (
                                <div key={doc} className="flex items-center gap-2 rounded-lg px-2 py-1 text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800/60">
                                    <FileText size={13} className="text-zinc-400" />
                                    <span className="flex-1 truncate font-mono text-xs text-zinc-700 dark:text-zinc-300">{doc}</span>
                                </div>
                            ))}
                        </div>
                    </div>
                    {selectedStage.gate && (
                        <div className={`rounded-xl border px-3 py-2 ${selectedStage.gate.human ? "border-amber-300 bg-amber-50 dark:border-amber-800 dark:bg-amber-950/30" : "border-zinc-200/80 dark:border-zinc-800"}`}>
                            <div className="flex items-center gap-2 text-sm font-medium text-zinc-900 dark:text-zinc-100">
                                <GitBranch size={13} className={selectedStage.gate.human ? "text-amber-500" : "text-indigo-500"} />
                                闸门 {selectedStage.gate.artifact}
                            </div>
                            <div className="mt-0.5 text-xs text-zinc-500">
                                verdict={selectedStage.gate.verdict} 才放行下一阶段{selectedStage.gate.human ? " · 人工确认（fail-closed）" : " · valid review"}
                            </div>
                        </div>
                    )}
                    <div>
                        <div className="mb-1 text-xs font-medium text-zinc-500">当前处于此阶段的任务</div>
                        {tasks.filter((t) => t.stageId === selectedStage.id).length === 0 ? (
                            <div className="text-xs text-zinc-400">无</div>
                        ) : (
                            <div className="space-y-1">
                                {tasks.filter((t) => t.stageId === selectedStage.id).map((t) => {
                                    const meta = stateMeta[t.state];
                                    return (
                                        <button key={t.id} type="button" onClick={() => openTask(t.id)}
                                            className="flex w-full items-center gap-2 rounded-lg border border-zinc-200/80 px-2 py-1.5 text-left text-sm hover:border-zinc-300 dark:border-zinc-800 dark:hover:border-zinc-700">
                                            <meta.icon size={13} className={meta.cls} />
                                            <span className="font-mono text-xs text-zinc-400">#{t.id}</span>
                                            <span className="flex-1 truncate text-xs text-zinc-800 dark:text-zinc-200">{t.title}</span>
                                            <span className="text-xs text-zinc-400">{meta.label}</span>
                                        </button>
                                    );
                                })}
                            </div>
                        )}
                    </div>
                </div>
            ) : selectedReportId ? (
                <div className="space-y-3">
                    {(() => {
                        const rp = reports.find((x) => x.id === selectedReportId);
                        if (!rp) return <div className="text-sm text-zinc-500">报告已不在台账中，请刷新周报列表</div>;
                        return (
                            <>
                                <div className="flex items-center gap-2">
                                    <FileBarChart size={15} className="text-indigo-500" />
                                    <div className="flex-1 text-sm font-semibold text-zinc-900 dark:text-zinc-100">{rp.id}</div>
                                    {rp.sent_at
                                        ? <span className="inline-flex items-center gap-1 rounded-lg bg-emerald-100 px-1.5 py-0.5 text-xs text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"><MailCheck size={11} />已发送</span>
                                        : <span className="rounded-lg bg-amber-100 px-1.5 py-0.5 text-xs text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">仅产物</span>}
                                </div>
                                <div className="rounded-xl border border-zinc-200/80 px-3 py-2 text-xs text-zinc-500 dark:border-zinc-800">
                                    生成于 {rp.generated_at}{rp.sent_at ? ` · 发送于 ${rp.sent_at}` : " · 自发送未完成（sidecar 不可用或未配置收件人，sent_at NULL）"}
                                </div>
                                {reportMarkdown === null ? (
                                    <div className="flex items-center gap-2 text-sm text-zinc-500"><Loader2 size={14} className="animate-spin" />加载报告正文…</div>
                                ) : (
                                    <pre className="max-h-[60vh] overflow-y-auto whitespace-pre-wrap rounded-xl border border-zinc-200/80 px-3 py-2 font-sans text-xs leading-relaxed text-zinc-600 dark:border-zinc-800 dark:text-zinc-300">{reportMarkdown}</pre>
                                )}
                                <div className="rounded-xl border border-zinc-200/80 px-3 py-2 text-xs text-zinc-500 dark:border-zinc-800">
                                    红线：报告只含内部项目编号 + 运营者内部标题，绝不出现客户邮件原始主题；自发送到运营者本人地址，豁免哈希绑定审批（设计裁定 3）。
                                </div>
                            </>
                        );
                    })()}
                </div>
            ) : !selected ? (
                <div className="text-sm text-zinc-500">{mode === "run" && col2Tab === "queue" ? "从需求队列选择一条线索" : "选择一个任务"}</div>
            ) : (
                <div className="space-y-3">
                    <div>
                        <div className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{selected.id} · {selected.title}</div>
                        <div className="mt-0.5 text-xs text-zinc-500">stage: {stageLabelOf(selected.stageId, stageMap.get(selected.stageId)?.name)} · worker: {selected.worker}</div>
                    </div>
                    <div className="space-y-1">
                        {Object.entries(selected.docs).map(([doc, st]) => {
                            const dm = docMeta[st];
                            const DIcon = dm.icon;
                            return (
                                <div key={doc} className="flex items-center gap-2 rounded-lg px-2 py-1 text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800/60">
                                    <FileText size={13} className="text-zinc-400" />
                                    <span className="flex-1 truncate font-mono text-xs text-zinc-700 dark:text-zinc-300">{doc}</span>
                                    <DIcon size={13} className={dm.cls} />
                                    <span className={`text-xs ${dm.cls}`}>{dm.label}</span>
                                </div>
                            );
                        })}
                    </div>
                    {selected.runs && Object.keys(selected.runs).length > 0 && (
                        <div>
                            <div className="mb-1 text-xs font-medium text-zinc-500">运行记录（本项目 · 每阶段最近一次）</div>
                            <div className="space-y-1">
                                {Object.entries(selected.runs).map(([stage, run]) => (
                                    <div key={stage} className="flex items-center gap-2 rounded-lg px-2 py-1 text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800/60">
                                        <Play size={12} className={run.status === "ok" ? "text-emerald-500" : run.status === "running" ? "text-indigo-500" : "text-amber-500"} />
                                        <span className="font-mono text-xs text-zinc-400">{stageLabelOf(stage)}</span>
                                        <span className={`text-xs ${run.status === "ok" ? "text-emerald-500" : run.status === "running" ? "text-indigo-500" : "text-amber-500"}`}>{run.status}</span>
                                        <span className="text-xs text-zinc-400">{run.tokens_spent} tok</span>
                                        {run.error && <span className="flex-1 truncate text-right text-xs text-red-500">{run.error}</span>}
                                        {run.summary && !run.error && <span className="flex-1 truncate text-right text-xs text-zinc-400">{run.summary}</span>}
                                    </div>
                                ))}
                            </div>
                        </div>
                    )}
                    <div>
                        <div className="mb-1 flex items-center gap-1.5 text-xs font-medium text-zinc-500">
                            <FileBarChart size={12} />复盘（报价 vs 实际）
                        </div>
                        {retroState === "loading" && (
                            <div className="flex items-center gap-2 rounded-xl border border-zinc-200/80 px-3 py-2 text-xs text-zinc-500 dark:border-zinc-800">
                                <Loader2 size={12} className="animate-spin" />加载复盘…
                            </div>
                        )}
                        {retroState === "none" && (
                            <div className="rounded-xl border border-dashed border-zinc-300 px-3 py-2 text-xs text-zinc-400 dark:border-zinc-700">
                                暂无复盘 — 仅归档项目生成 quote-vs-actual 复盘（retro.md）
                            </div>
                        )}
                        {retroState === "offline" && (
                            <div className="flex items-start gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                                <WifiOff size={12} className="mt-0.5 shrink-0" />
                                <span>复盘离线 — factory-ai 集成未启用或守护进程不可达（offline envelope），无真实复盘数据。</span>
                            </div>
                        )}
                        {retroState === "error" && (
                            <div className="flex items-start gap-2 rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                                <AlertTriangle size={12} className="mt-0.5 shrink-0" />
                                <span>复盘读取失败 — factory-ai 守护进程返回错误（fail-visible，请检查守护进程与 console 日志后重试）。</span>
                            </div>
                        )}
                        {retroState === "ok" && retro && (
                            <div className="space-y-1 rounded-xl border border-zinc-200/80 px-3 py-2 text-xs dark:border-zinc-800">
                                <div className="flex items-center gap-2 text-sm font-medium text-zinc-900 dark:text-zinc-100">
                                    <FileBarChart size={13} className="text-indigo-500" />{retro.code} · {retro.title}
                                </div>
                                <div className="flex justify-between text-zinc-500">
                                    <span>报价</span>
                                    <b className={retro.quote_price ? "text-zinc-700 dark:text-zinc-200" : "text-amber-500"}>
                                        {retro.quote_price || "missing"}
                                    </b>
                                </div>
                                <div className="flex justify-between text-zinc-500">
                                    <span>实际成本</span>
                                    <b className={retro.actual_cost > 0 ? "text-zinc-700 dark:text-zinc-200" : "text-amber-500"}>
                                        {retro.actual_cost > 0 ? `¥${retro.actual_cost}` : "missing"}
                                    </b>
                                </div>
                                <div className="flex justify-between text-zinc-500">
                                    <span>token 实际</span>
                                    {retro.actual_spend.tokens_in === 0 && retro.actual_spend.tokens_out === 0
                                        ? <b className="text-amber-500">missing (upstream #826)</b>
                                        : <b className="text-zinc-700 dark:text-zinc-200">{retro.actual_spend.tokens_in} in / {retro.actual_spend.tokens_out} out</b>}
                                </div>
                                <div className="flex justify-between text-zinc-500">
                                    <span>偏差</span>
                                    {retro.variance_pct == null
                                        ? <b className="text-amber-500">not computable (missing data)</b>
                                        : <b className="text-zinc-700 dark:text-zinc-200">{retro.variance_pct > 0 ? "+" : ""}{retro.variance_pct.toFixed(1)}%</b>}
                                </div>
                                <div className="border-t border-zinc-200/80 pt-1 text-zinc-400 dark:border-zinc-800">生成于 {retro.generated_at}</div>
                            </div>
                        )}
                    </div>
                    {selected.quote && (
                        <div className={`rounded-xl border p-3 ${selected.state === "approval" ? "border-amber-300 bg-amber-50 dark:border-amber-800 dark:bg-amber-950/30" : "border-zinc-200/80 dark:border-zinc-800"}`}>
                            <div className="flex items-center gap-2 text-sm font-medium text-zinc-900 dark:text-zinc-100">
                                <FlaskConical size={14} className="text-amber-500" />报价 {selected.quote.amount}
                                {selected.quote.margin && <span className="text-xs text-zinc-500">毛利 {selected.quote.margin}</span>}
                            </div>
                            <div className="mt-1 text-xs text-zinc-500">fail-closed：批准后才经对应源回程外发</div>
                        </div>
                    )}
                    {selected.state === "approval" && (
                        <div className="mt-2 flex items-center gap-2">
                            <input value={quoteInput} onChange={(e) => setQuoteInput(e.target.value)} placeholder="改价 (可选)"
                                className="w-24 rounded-lg border border-zinc-200/80 bg-white px-2 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-900" />
                            <button type="button" onClick={() => act(selected, "approve")}
                                className="rounded-lg bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-500">批准报价</button>
                            <button type="button" onClick={() => act(selected, "reject")}
                                className="rounded-lg border border-zinc-200/80 px-2.5 py-1 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800">打回</button>
                        </div>
                    )}
                    {selected.state === "running" && !stageMap.get(selected.stageId)?.gate && (
                        <div className="mt-2 flex items-center gap-2">
                            <button type="button" onClick={() => act(selected, "approve")}
                                className="rounded-lg bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-500">推进</button>
                            <button type="button" onClick={() => dispatchRun(selected)} disabled={busy !== null}
                                className="rounded-lg border border-indigo-300 px-2.5 py-1 text-xs font-medium text-indigo-600 hover:bg-indigo-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-indigo-800 dark:text-indigo-300 dark:hover:bg-indigo-950/40">
                                <Play size={11} className="mr-1 inline" />派工
                            </button>
                        </div>
                    )}
                    {selected.paused && (
                        <div className="mt-2 flex items-center gap-2">
                            <button type="button" onClick={() => resumeTask(selected)} disabled={busy !== null}
                                className="rounded-lg bg-indigo-600 px-3 py-2 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                <Play size={11} className="mr-1 inline" />恢复
                            </button>
                            <span className="text-xs text-amber-600 dark:text-amber-400">阶段已因预算暂停 — 恢复后派工需手动触发</span>
                        </div>
                    )}
                    {selected.stageId === "S5" && selected.docs["delivery-package.md"] && (
                        <div className="mt-2 flex items-center gap-2">
                            <button type="button" onClick={() => outboundDraft(selected)} disabled={busy !== null}
                                className="rounded-lg border border-zinc-200/80 px-2.5 py-1 text-xs text-zinc-600 hover:bg-zinc-100 disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800">
                                <Send size={11} className="mr-1 inline text-indigo-500" />出库草稿
                            </button>
                            {selected.delivery_id && selected.delivery_approved && (
                                <button type="button" onClick={() => transmitDelivery(selected)} disabled={busy !== null}
                                    className="rounded-lg bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                    <MailCheck size={11} className="mr-1 inline" />外发交付
                                </button>
                            )}
                            <button type="button" onClick={() => acceptDelivery(selected)} disabled={busy !== null}
                                className="rounded-lg bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                <PackageCheck size={11} className="mr-1 inline" />确认验收
                            </button>
                        </div>
                    )}
                    <div className="rounded-xl border border-zinc-200/80 px-3 py-2 text-xs text-zinc-500 dark:border-zinc-800">
                        <Play size={11} className="mr-1 inline text-indigo-500" />原型说明：数据来自 pipeline 配置；审批动作经控制面 approval.request/decide + project.transition 真实执行，后端接线走 approvals + task 闸门。
                    </div>
                </div>
            )}
        </Card>
    );
}
