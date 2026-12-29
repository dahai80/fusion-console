import { useEffect, useState } from "react";
import {
    AlertTriangle, ChevronDown, ChevronUp, EyeOff, Inbox, Loader2, Mail, MailCheck, Sparkles, WifiOff,
} from "lucide-react";
import { api, isBrowseEmailItem, type PipelineBrowseEmailItem, type PipelineBrowseItem, type PipelineBrowseQueueItem, type PipelineRulesProposeRes } from "../api";
import { browseKindLabel, sourceKindMeta, type SourceConfig } from "./config";

import { tl } from "../i18n";
const failMsg = (err: unknown): string => (err instanceof Error ? err.message : String(err));

type SourceBrowsePanelProps = {
    sources: SourceConfig[];
    browseTab: string | null;
    selectTick: number;
    onSelectTab: (srcId: string) => void;
    busy: string | null;
    setBusy: (b: string | null) => void;
    onNotice: (msg: string | null) => void;
    onRefresh: () => void;
    onOpenLead: (id: string) => void;
};

// SourceBrowsePanel: M4 S0 per-source browse (源浏览 tab). Owns the browse
// fetch health state, the mailbox rows, the ingest / ignore mutations and the
// rules proposal — the parent (PipelinePage) keeps only the active source tab
// and a selection tick (Task 8 extraction).
export default function SourceBrowsePanel({ sources, browseTab, selectTick, onSelectTab, busy, setBusy, onNotice, onRefresh, onOpenLead }: SourceBrowsePanelProps) {
    const [browseState, setBrowseState] = useState<"idle" | "loading" | "ok" | "offline" | "error">("idle");
    const [browseItems, setBrowseItems] = useState<PipelineBrowseItem[] | null>(null);
    const [browseKind, setBrowseKind] = useState<string>("");
    const [browseNote, setBrowseNote] = useState<string>("");
    const [expandedUid, setExpandedUid] = useState<number | null>(null);
    const [ingestErrs, setIngestErrs] = useState<Record<number, string>>({});
    const [fbIgnored, setFbIgnored] = useState<Record<number, string>>({});
    const [proposal, setProposal] = useState<PipelineRulesProposeRes | null>(null);
    // M4b: apply-rules failure surfaced in the proposal card — its own state
    // (not an ingestErrs sentinel key) so the card owns its error leg.
    const [applyErr, setApplyErr] = useState("");
    // Bumped after ingest / ignore success to refetch the rows (the parent's
    // selection refetch rides selectTick).
    const [localTick, setLocalTick] = useState(0);

    useEffect(() => {
        if (!browseTab) return;
        let alive = true;
        setBrowseState("loading");
        api.pipelineSourceBrowse(browseTab)
            .then((res) => {
                if (!alive) return;
                if (res.items == null) {
                    setBrowseState("offline");
                    setBrowseItems(null);
                    return;
                }
                setBrowseState("ok");
                setBrowseItems(res.items);
                setBrowseKind(res.kind ?? "");
                setBrowseNote(res.note ?? "");
            })
            .catch(() => {
                if (!alive) return;
                setBrowseState("error");
                setBrowseItems(null);
            });
        return () => { alive = false; };
    }, [browseTab, selectTick, localTick]);
    // M4b rules proposal: re-induct after every browse refresh of an email
    // source (labels accumulate via feedback, so the proposal can change).
    // Gated on the active source's kind being email — manual/platform/upload
    // tabs must not trigger source.rules.propose (wasted daemon RPC). The
    // declared kind (kind_raw, falling back to the mapped prototype kind for
    // demo sources without kind_raw) is used over browseKind (only known
    // after the first browse load) so the propose call fires concurrently
    // with the browse fetch instead of serializing behind it.
    // Read leg — offline/404-transport degrade to "no proposal shown".
    const activeSourceKind = sources.find((s) => s.id === browseTab);
    useEffect(() => {
        if (!browseTab || (activeSourceKind?.kind_raw ?? activeSourceKind?.kind) !== "email") return;
        let alive = true;
        api.pipelineSourceRulesPropose(browseTab)
            .then((res) => { if (alive) setProposal(res.source === "offline" || res.rules == null ? null : res); })
            .catch(() => { if (alive) setProposal(null); });
        return () => { alive = false; };
    }, [browseTab, selectTick, localTick, activeSourceKind]);
    // Per-selection view reset — selectBrowseTab cleared these in the parent
    // before the extraction; ingest/ignore refreshes must not (they keep the
    // expanded row and their own inline errors).
    useEffect(() => {
        setExpandedUid(null);
        setIngestErrs({});
        setFbIgnored({});
        setApplyErr("");
    }, [browseTab, selectTick]);

    // M4: ingest one mailbox message into a lead (source.ingest — a mutation,
    // never degraded). Success flips the row to 已入队 on the refetch and the
    // lead shows up in 需求队列; failures render inline near the row.
    const ingestEmail = (item: PipelineBrowseEmailItem) => {
        if (!browseTab) return;
        setBusy(`ing:${item.uid}`);
        setIngestErrs((cur) => ({ ...cur, [item.uid]: "" }));
        onNotice(tl("录取处理中 · uid {0}…", item.uid));
        api.pipelineSourceIngest(browseTab, item.uid)
            .then((res) => {
                onNotice(tl("{0} 已入队 — 邮件已录取为需求线索", res.lead_id));
                setLocalTick((n) => n + 1);
                onRefresh();
            })
            .catch((err: unknown) => {
                onNotice(null);
                setIngestErrs((cur) => ({ ...cur, [item.uid]: failMsg(err) }));
            })
            .finally(() => setBusy(null));
    };

    // M4b: ignore one mailbox message (source.feedback reject — a mutation,
    // never degraded). external_ref = message_id; the snapshot feeds the rule
    // induction on the daemon side. The row flips to 已忽略 locally (the
    // daemon keeps only the label, not a browse marker) and the proposal
    // refreshes with the rows.
    const ignoreEmail = (item: PipelineBrowseEmailItem) => {
        if (!browseTab) return;
        setBusy(`fb:${item.uid}`);
        setIngestErrs((cur) => ({ ...cur, [item.uid]: "" }));
        onNotice(tl("忽略处理中 · uid {0}…", item.uid));
        api.pipelineSourceFeedback(browseTab, {
            external_ref: item.message_id, decision: "reject", ingest: false,
            snapshot: { subject: item.subject, from_addr: item.from_addr, excerpt: item.excerpt },
        })
            .then(() => {
                onNotice(tl("uid {0} 已忽略 — 标记已记录，规则归纳随后更新", item.uid));
                setFbIgnored((cur) => ({ ...cur, [item.uid]: item.message_id }));
                setLocalTick((n) => n + 1);
            })
            .catch((err: unknown) => {
                onNotice(null);
                setIngestErrs((cur) => ({ ...cur, [item.uid]: failMsg(err) }));
            })
            .finally(() => setBusy(null));
    };

    // M4b: apply the proposed rules to the source config (source.rules.apply
    // — a mutation). On success reload the pipeline config (the rules live in
    // the source yaml) and drop the proposal card.
    const applyRules = () => {
        if (!browseTab || !proposal?.rules?.length) return;
        setBusy("apply-rules");
        setApplyErr("");
        onNotice(tl("应用规则处理中…"));
        api.pipelineSourceRulesApply(browseTab, proposal.rules.map(({ field, matches }) => ({ field, matches })))
            .then((res) => {
                onNotice(tl("已应用 {0} 条规则到源配置 — 后续录取按新规则自动预筛", res.applied));
                setProposal(null);
                onRefresh();
            })
            .catch((err: unknown) => {
                onNotice(null);
                setApplyErr(failMsg(err));
            })
            .finally(() => setBusy(null));
    };

    return (
        <div className="space-y-2">
            {(() => {
                if (sources.length === 0) {
                    return (
                        <div className="rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-xs text-zinc-400 dark:border-zinc-700">
                            {tl("无需求源 — 在准备工作 P1 配置需求源后，这里按源浏览待筛选需求。")}
                        </div>
                    );
                }
                return (
                    <>
                        <div className="flex flex-wrap gap-1.5">
                            {sources.map((src) => (
                                <button key={src.id} type="button" onClick={() => onSelectTab(src.id)}
                                    className={`inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium transition ${browseTab === src.id ? "bg-indigo-600 text-white" : "bg-white text-zinc-600 hover:bg-zinc-100 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"}`}>
                                    {src.name}
                                    <span className={browseTab === src.id ? "text-indigo-200" : "text-zinc-400"}>
                                        {browseKindLabel[src.kind_raw ?? ""] ?? sourceKindMeta[src.kind]?.label}
                                    </span>
                                </button>
                            ))}
                        </div>
                        {browseState === "loading" && (
                            <div className="flex items-center gap-2 rounded-xl border border-zinc-200/80 px-3 py-2 text-xs text-zinc-500 dark:border-zinc-800">
                                <Loader2 size={13} className="animate-spin" />{tl("加载源数据…")}
                            </div>
                        )}
                        {browseState === "offline" && (
                            <div className="flex items-start gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                                <WifiOff size={13} className="mt-0.5 shrink-0" />
                                <span>{tl("源浏览离线 — domain-factory 集成未启用或守护进程不可达（offline envelope），无真实源数据。")}</span>
                            </div>
                        )}
                        {browseState === "error" && (
                            <div className="flex items-start gap-2 rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                                <AlertTriangle size={13} className="mt-0.5 shrink-0" />
                                <span>{tl("源浏览失败 — domain-factory 守护进程返回错误（fail-visible，请检查守护进程与 console 日志后重试）。")}</span>
                            </div>
                        )}
                        {browseState === "ok" && browseKind === "email" && proposal?.rules && proposal.rules.length > 0 && (
                            <div className="rounded-xl border border-indigo-200/60 bg-indigo-50 px-3 py-2.5 text-xs dark:border-indigo-900 dark:bg-indigo-950/40">
                                <div className="flex items-center gap-1.5 font-medium text-indigo-600 dark:text-indigo-300">
                                    <Sparkles size={13} />
                                    <span>{tl("规则建议 — 基于已标记样本自动归纳（接受")} {proposal.based_on?.accept ?? 0} {tl("/ 忽略")} {proposal.based_on?.reject ?? 0}）</span>
                                </div>
                                <ul className="mt-1.5 space-y-1">
                                    {proposal.rules.map((r) => (
                                        <li key={`${r.field}:${r.matches}`} className="flex items-center gap-2 text-indigo-700 dark:text-indigo-200">
                                            <span className="rounded bg-white px-1.5 py-0.5 font-mono text-[11px] dark:bg-zinc-900">
                                                {r.field === "subject" ? tl("主题含") : r.field === "from" ? tl("发件人含") : tl("正文含")}
                                            </span>
                                            <span className="truncate font-medium">{r.matches}</span>
                                            <span className="shrink-0 text-indigo-400">{tl("接受")} {r.matched_accept} {tl("· 忽略")} {r.matched_reject}</span>
                                        </li>
                                    ))}
                                </ul>
                                {applyErr && <div className="mt-1.5 font-medium text-red-600 dark:text-red-400">{tl("应用失败：")}{applyErr}</div>}
                                <button type="button" onClick={applyRules} disabled={busy !== null}
                                    className="mt-2 rounded-lg bg-indigo-600 px-2.5 py-1 font-medium text-white transition hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                    {tl("应用规则到源配置")}
                                </button>
                            </div>
                        )}
                        {browseState === "ok" && browseItems && browseItems.length === 0 && (
                            <div className="rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-xs text-zinc-400 dark:border-zinc-700">
                                {tl("该源暂无待浏览数据")}{browseNote ? `（${browseNote}）` : ""}。
                            </div>
                        )}
                        {browseState === "ok" && browseItems && browseItems.length > 0 && browseKind === "email" && (
                            <ul className="space-y-2">
                                {browseItems.filter(isBrowseEmailItem).map((it) => (
                                    <li key={it.uid} className="rounded-xl border border-zinc-200/80 bg-white px-3 py-2.5 dark:border-zinc-800 dark:bg-zinc-900">
                                        <div className="flex items-center gap-2">
                                            <Mail size={15} className="shrink-0 text-zinc-400" />
                                            {it.ingested && it.lead_id ? (
                                                <button type="button" onClick={() => onOpenLead(it.lead_id!)} title={tl("打开需求详情")}
                                                    className="min-w-0 flex-1 truncate text-left text-sm font-medium text-zinc-900 hover:text-indigo-600 dark:text-zinc-100 dark:hover:text-indigo-300">
                                                    {it.subject}
                                                </button>
                                            ) : (
                                                <span className="min-w-0 flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{it.subject}</span>
                                            )}
                                            {it.ingested ? (
                                                <button type="button" onClick={() => it.lead_id && onOpenLead(it.lead_id)} title={it.lead_id ? tl("打开需求详情") : undefined} disabled={!it.lead_id}
                                                    className={`inline-flex shrink-0 items-center gap-1 rounded-lg px-1.5 py-0.5 text-xs ${it.lead_id ? "bg-emerald-100 text-emerald-700 hover:bg-emerald-200 dark:bg-emerald-900/40 dark:text-emerald-300" : "bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"}`}>
                                                    <MailCheck size={11} />{tl("已入队")}
                                                </button>
                                            ) : fbIgnored[it.uid] ? (
                                                <span className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-400 dark:bg-zinc-800 dark:text-zinc-500">
                                                    <EyeOff size={11} />{tl("已忽略")}
                                                </span>
                                            ) : (
                                                <>
                                                    <button type="button" onClick={() => ingestEmail(it)} disabled={busy !== null}
                                                        className="shrink-0 rounded-lg bg-indigo-600 px-2 py-0.5 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                                        {tl("录取")}
                                                    </button>
                                                    <button type="button" onClick={() => ignoreEmail(it)} disabled={busy !== null} title={tl("忽略并标记为不要（用于规则归纳）")}
                                                        className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-zinc-200/80 px-1.5 py-0.5 text-xs text-zinc-500 transition hover:bg-zinc-100 disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-800 dark:text-zinc-400 dark:hover:bg-zinc-800">
                                                        <EyeOff size={11} />{tl("忽略")}
                                                    </button>
                                                </>
                                            )}
                                            <button type="button" onClick={() => setExpandedUid(expandedUid === it.uid ? null : it.uid)}
                                                title={expandedUid === it.uid ? tl("收起摘录") : tl("展开摘录")}
                                                className="shrink-0 text-zinc-300 hover:text-zinc-500 dark:text-zinc-600">
                                                {expandedUid === it.uid ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
                                            </button>
                                        </div>
                                        <div className="mt-1 flex items-center gap-2 pl-6 text-xs text-zinc-500">
                                            <span className="truncate">{it.from_addr}</span>
                                            <span className="shrink-0">· {it.date}</span>
                                        </div>
                                        {ingestErrs[it.uid] && (
                                            <div className="mt-1 flex items-start gap-1.5 pl-6 text-xs font-medium text-red-600 dark:text-red-400">
                                                <AlertTriangle size={12} className="mt-0.5 shrink-0" />
                                                <span>{tl("录取失败：")}{ingestErrs[it.uid]}</span>
                                            </div>
                                        )}
                                        {expandedUid === it.uid && (
                                            <pre className="ml-6 mt-1.5 max-h-32 overflow-y-auto whitespace-pre-wrap rounded-lg border border-zinc-200/80 px-2 py-1.5 font-sans text-xs leading-relaxed text-zinc-600 dark:border-zinc-800 dark:text-zinc-300">{it.excerpt || tl("（无摘录）")}</pre>
                                        )}
                                    </li>
                                ))}
                            </ul>
                        )}
                        {browseState === "ok" && browseItems && browseItems.length > 0 && browseKind !== "email" && (
                            <>
                                {browseNote && <div className="text-xs text-zinc-400">{browseNote}</div>}
                                <ul className="space-y-2">
                                    {browseItems.filter((it): it is PipelineBrowseQueueItem => !isBrowseEmailItem(it)).map((it) => (
                                        <li key={it.lead_id}>
                                            <button type="button" onClick={() => onOpenLead(it.lead_id)}
                                                className="w-full rounded-xl border border-zinc-200/80 bg-white px-3 py-2.5 text-left transition hover:border-zinc-300 dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-zinc-700">
                                                <div className="flex items-center gap-2">
                                                    <Inbox size={15} className="text-zinc-400" />
                                                    <span className="font-mono text-xs text-zinc-400">{it.lead_id}</span>
                                                    <span className="flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{it.title}</span>
                                                    <span className="rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400">{it.status}</span>
                                                </div>
                                                <div className="mt-1 pl-6 text-xs text-zinc-500">{it.received_at}</div>
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                            </>
                        )}
                    </>
                );
            })()}
        </div>
    );
}
