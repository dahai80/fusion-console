import { useEffect, useMemo, useState } from "react";
import {
    AlertTriangle, CheckCircle2, ChevronDown, ChevronUp, CircleDashed, Clock, Eye, EyeOff, FileBarChart, FileText, FlaskConical,
    FolderSync, GitBranch, Hourglass, Inbox, Loader2, ListChecks, Mail, MailCheck, MessageSquare, PackageCheck,
    PauseCircle, Play, Plus, Rocket, Send, Sparkles, Trash2, Upload, UserRound, WifiOff, XCircle,
} from "lucide-react";
import { Card, ConfirmDialog, type ConfirmRequest } from "../components/ui";
import {
    ApiError, api, isBrowseEmailItem, type PipelineBrowseEmailItem, type PipelineBrowseItem,
    type PipelineBrowseQueueItem, type PipelineRetro, type PipelineOutboundConfig,
    type PipelineRulesProposeRes,
} from "../api";
import {
    browseKindLabel, leadSourceMeta, leadStateMeta, loadPipelineConfig, sourceKindMeta, type DocState,
    type LeadSource, type PipelineConfig, type PipelineReport, type PipelineSource, type PipelineTask,
    type PipelineTaskState, type SetupItem, type SourceConfig, type SourceKind,
} from "./config";

const stateMeta: Record<PipelineTaskState, { label: string; icon: typeof Clock; cls: string }> = {
    running: { label: "运行中", icon: Loader2, cls: "text-indigo-500" },
    gated: { label: "闸门等待", icon: Hourglass, cls: "text-amber-500" },
    approval: { label: "审批", icon: PauseCircle, cls: "text-amber-500" },
    done: { label: "完成", icon: CheckCircle2, cls: "text-emerald-500" },
    rejected: { label: "已筛掉", icon: XCircle, cls: "text-zinc-400" },
};

const docMeta: Record<DocState, { icon: typeof Clock; cls: string; label: string }> = {
    pending: { icon: CircleDashed, cls: "text-zinc-400", label: "未产出" },
    review: { icon: Eye, cls: "text-indigo-500", label: "审中" },
    pass: { icon: CheckCircle2, cls: "text-emerald-500", label: "pass" },
    reject: { icon: XCircle, cls: "text-red-500", label: "打回" },
};

// Display-only stage labels: bizplane M0 sends name = stage ID; the demo
// config carries real names, so a non-ID name always wins over the map.
const stageNameLabels: Record<string, string> = {
    S0: "需求筛选",
    S1: "评估报价",
    S2: "立项PRD",
    S3: "开发",
    S4: "验收",
    S5: "交付归档",
};

const stageLabelOf = (id: string, name?: string): string =>
    name && name !== id ? name : stageNameLabels[id] ?? id;

// P3 team binding: the agent-studio team the pipeline registers its members
// into. The bizplane P3 probe matches teams.list against the five team.yaml
// workers — the registered team name is not exposed in the state payload, so
// it is surfaced here as a visible label (M4 task 8).
const PIPELINE_TEAM = "bizplane-pipeline";

type TeamBindingProps = {
    onChanged: () => void;
};

// OutboundConfigPanel: P4 outbound editor. Reads the daemon's outbound.yaml
// editor payload (GET /api/pipeline/outbound/config) into a form — SMTP
// host/port/from/username, keychain credential ref, transmit toggle + ref —
// and saves through POST (daemon validates port range / bare keychain refs /
// host+username when transmit is enabled, then rewrites the yaml atomically).
// The report block is fixed (operator address, not editable). The offline
// envelope renders as a degraded note, never as an empty editable form.
function OutboundConfigPanel({ onChanged }: { onChanged: () => void }) {
    const [cfg, setCfg] = useState<PipelineOutboundConfig | null>(null);
    const [offline, setOffline] = useState(false);
    const [busy, setBusy] = useState(false);
    const [msg, setMsg] = useState("");
    const [err, setErr] = useState("");
    // SMTP port kept as the raw input string until save — coercing on every
    // keystroke turns a cleared field into 0 (the input jumps to "0" and can
    // never be emptied). Saving "" coerces to 0 and the daemon 502s (fail
    // visible), which is acceptable.
    const [portDraft, setPortDraft] = useState<string | null>(null);

    useEffect(() => {
        let alive = true;
        setErr("");
        api.pipelineOutboundConfigGet()
            .then((res) => {
                if (!alive) return;
                if (res.source === "offline") {
                    setOffline(true);
                    setCfg(null);
                    return;
                }
                setOffline(false);
                setCfg(res);
            })
            .catch((e: unknown) => {
                if (!alive) return;
                setErr(e instanceof Error ? e.message : String(e));
                setCfg(null);
            });
        return () => { alive = false; };
    }, []);

    if (offline) {
        return (
            <div className="flex items-start gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                <WifiOff size={13} className="mt-0.5 shrink-0" />
                <span>外发配置离线 — bizplane 集成未启用或守护进程不可达（offline envelope），不可编辑。</span>
            </div>
        );
    }
    if (err) {
        return <div className="rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">外发配置读取失败：{err}</div>;
    }
    if (!cfg) {
        return <div className="flex items-center gap-2 px-3 py-2 text-xs text-zinc-500"><Loader2 size={13} className="animate-spin" />加载外发配置…</div>;
    }
    const field = (label: string, key: "smtp_host" | "from" | "username" | "credential", placeholder: string, type = "text") => (
        <label className="block">
            <span className="mb-0.5 block text-xs font-medium text-zinc-500">{label}</span>
            <input type={type} value={cfg[key] ?? ""} placeholder={placeholder}
                onChange={(e) => setCfg({ ...cfg, [key]: e.target.value })}
                className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm text-zinc-900 outline-none transition focus:border-indigo-400 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100" />
        </label>
    );
    const save = () => {
        const port = portDraft !== null ? Number(portDraft) : cfg.smtp_port;
        setBusy(true);
        setMsg("");
        setErr("");
        api.pipelineOutboundConfigUpdate({ ...cfg, smtp_port: port })
            .then((res) => {
                setCfg(res);
                setPortDraft(null);
                setMsg("已保存 — P4 探针将在下次刷新时按新配置重跑");
                onChanged();
            })
            .catch((e: unknown) => setErr(e instanceof Error ? e.message : String(e)))
            .finally(() => setBusy(false));
    };
    return (
        <div className="space-y-2.5 rounded-xl border border-zinc-200/80 p-3 dark:border-zinc-800">
            <div className="grid grid-cols-2 gap-2.5">
                {field("SMTP 主机", "smtp_host", "smtp.example.com")}
                <label className="block">
                    <span className="mb-0.5 block text-xs font-medium text-zinc-500">SMTP 端口</span>
                    <input type="number" min={1} max={65535} value={portDraft ?? cfg.smtp_port ?? ""}
                        onChange={(e) => setPortDraft(e.target.value)}
                        className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm text-zinc-900 outline-none transition focus:border-indigo-400 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100" />
                </label>
            </div>
            <div className="grid grid-cols-2 gap-2.5">
                {field("发件地址", "from", "pipeline@example.com")}
                {field("登录名", "username", "留空则用发件地址登录")}
            </div>
            {field("凭证（keychain 引用名）", "credential", "outbound-smtp")}
            <div className="rounded-xl bg-zinc-50 px-2.5 py-2 dark:bg-zinc-800/60">
                <label className="flex items-center gap-2 text-sm text-zinc-700 dark:text-zinc-200">
                    <input type="checkbox" checked={cfg.transmit?.enabled ?? false}
                        onChange={(e) => setCfg({ ...cfg, transmit: { enabled: e.target.checked, credential: cfg.transmit?.credential ?? "" } })}
                        className="h-3.5 w-3.5 rounded border-zinc-300 accent-indigo-600" />
                    开启真实发送（transmit）— 关闭时仅产出 .eml 草稿
                </label>
                {cfg.transmit?.enabled && (
                    <div className="mt-2">
                        <label className="block">
                            <span className="mb-0.5 block text-xs font-medium text-zinc-500">发送凭证（keychain 引用名）</span>
                            <input type="text" value={cfg.transmit.credential}
                                onChange={(e) => setCfg({ ...cfg, transmit: { enabled: true, credential: e.target.value } })}
                                className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm text-zinc-900 outline-none transition focus:border-indigo-400 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100" />
                        </label>
                    </div>
                )}
            </div>
            {cfg.report && (
                <div className="text-xs text-zinc-400">周报收件：{cfg.report.to}（固定操作员地址，此处不可编辑）</div>
            )}
            {msg && <div className="text-xs font-medium text-emerald-600 dark:text-emerald-400">{msg}</div>}
            {err && <div className="text-xs font-medium text-red-600 dark:text-red-400">保存失败：{err}</div>}
            <button type="button" onClick={save} disabled={busy}
                className="w-full rounded-xl bg-indigo-600 px-3 py-2 text-xs font-medium text-white transition hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                {busy ? "保存中…" : "保存外发配置"}
            </button>
        </div>
    );
}

// TeamBindingPanel: P3 add-member UI. Lists the agent-studio daemon's
// registered agents (GET /api/team/agents) and registers the picked agent
// into the pipeline team via the existing console passthrough
// POST /api/team/op op=register_member (team.roster_register). Membership
// comes from the daemon snapshot (GET /api/team/view?team=...) so agents
// already on the roster drop out of the pick-list; when that snapshot is
// unavailable the full list is shown and a duplicate registration fails
// visibly with the daemon error verbatim. Success refreshes the panel and
// re-runs the P3 probe through onChanged (server-computed).
function TeamBindingPanel({ onChanged }: TeamBindingProps) {
    const [agents, setAgents] = useState<Record<string, any>[] | null>(null);
    const [agentsErr, setAgentsErr] = useState("");
    const [members, setMembers] = useState<string[] | null>(null);
    const [busyId, setBusyId] = useState("");
    const [msg, setMsg] = useState("");
    const [err, setErr] = useState("");

    const load = (isAlive: () => boolean = () => true) => {
        api.teamAgents()
            .then((res) => {
                if (!isAlive()) return;
                setAgents(Array.isArray(res.agents) ? res.agents : []);
            })
            .catch((e: unknown) => {
                if (!isAlive()) return;
                setAgentsErr(e instanceof Error ? e.message : String(e));
                setAgents(null);
            });
        api.teamView(PIPELINE_TEAM)
            .then((snap) => {
                if (!isAlive()) return;
                if (!snap.connected) {
                    setMembers(null);
                    return;
                }
                setMembers((snap.roster ?? [])
                    .map((m) => String(m.name || m.member_id || ""))
                    .filter((n) => n !== ""));
            })
            .catch(() => {
                if (!isAlive()) return;
                setMembers(null);
            });
    };

    useEffect(() => {
        let alive = true;
        load(() => alive);
        return () => { alive = false; };
    }, []);

    const agentIdOf = (a: Record<string, any>) => String(a.agent_id || a.id || a.name || "");
    const candidates = (agents ?? []).filter((a) => {
        if (members == null) return true;
        return !members.includes(agentIdOf(a)) && !members.includes(String(a.name || ""));
    });

    const add = (a: Record<string, any>) => {
        const id = agentIdOf(a);
        if (!id || busyId) return;
        const label = String(a.name || id);
        setBusyId(id);
        setMsg("");
        setErr("");
        api.teamOp({
            op: "register_member",
            agent_id: id,
            name: label,
            team: PIPELINE_TEAM,
            status: "idle",
            capabilities: Array.isArray(a.capabilities) ? a.capabilities.map(String) : [],
        })
            .then(() => {
                setMsg(`已添加成员 ${label} → 团队 ${PIPELINE_TEAM}`);
                load();
                onChanged();
            })
            .catch((e: unknown) => setErr(e instanceof Error ? e.message : String(e)))
            .finally(() => setBusyId(""));
    };

    return (
        <div className="rounded-xl border border-zinc-200/80 px-3 py-2 dark:border-zinc-800">
            <div className="flex items-center gap-2">
                <UserRound size={14} className="text-zinc-400" />
                <span className="flex-1 text-xs font-medium text-zinc-700 dark:text-zinc-200">添加成员</span>
                <span className="rounded-lg bg-zinc-100 px-1.5 py-0.5 font-mono text-xs text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400">{PIPELINE_TEAM}</span>
            </div>
            <div className="mt-1 text-xs leading-relaxed text-zinc-500">
                从 agent-studio 已注册 worker 中选择并加入绑定团队；加入后探针重新比对五角色。
            </div>
            {agents === null ? (
                <div className="mt-2 flex items-center gap-2 text-xs text-zinc-400">
                    {agentsErr
                        ? <><AlertTriangle size={12} className="text-amber-500" />成员列表读取失败：{agentsErr}</>
                        : <><Loader2 size={12} className="animate-spin" />成员列表读取中…</>}
                </div>
            ) : candidates.length === 0 ? (
                <div className="mt-2 flex items-center gap-2 text-xs text-zinc-400">
                    <CheckCircle2 size={12} className="text-emerald-500" />
                    绑定团队成员已覆盖全部注册 worker
                </div>
            ) : (
                <div className="mt-2 space-y-1">
                    {candidates.map((a) => {
                        const id = agentIdOf(a);
                        const name = String(a.name || id);
                        const adding = busyId === id;
                        return (
                            <div key={id} className="flex items-center gap-2 rounded-lg px-2 py-1 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-800/60">
                                <span className="flex-1 truncate text-zinc-700 dark:text-zinc-200">{name}</span>
                                <span className="truncate font-mono text-zinc-400">{id}</span>
                                <button type="button" onClick={() => add(a)} disabled={busyId !== ""}
                                    className={`shrink-0 rounded-lg px-2 py-0.5 text-xs font-medium ${adding
                                        ? "bg-indigo-600/70 text-white"
                                        : busyId
                                            ? "cursor-not-allowed bg-zinc-100 text-zinc-400 dark:bg-zinc-800"
                                            : "bg-indigo-600 text-white hover:bg-indigo-500"}`}>
                                    {adding ? "添加中…" : "添加"}
                                </button>
                            </div>
                        );
                    })}
                </div>
            )}
            {msg && (
                <div className="mt-2 flex items-center gap-2 text-xs text-emerald-700 dark:text-emerald-300">
                    <CheckCircle2 size={12} className="shrink-0" />{msg}
                </div>
            )}
            {err && (
                <div className="mt-2 flex items-start gap-2 rounded-lg border border-red-300 bg-red-50 px-2 py-1 text-xs text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                    <AlertTriangle size={12} className="mt-0.5 shrink-0" />
                    <span className="break-all">添加失败：{err}</span>
                </div>
            )}
        </div>
    );
}

type SourceManagerProps = {
    sources: SourceConfig[];
    onChange: (next: SourceConfig[], note: string) => void;
};

function SourceManagerPanel({ sources, onChange }: SourceManagerProps) {
    const [open, setOpen] = useState(false);
    const [kind, setKind] = useState<SourceKind>("email");
    const [account, setAccount] = useState("");
    const [secret, setSecret] = useState("");
    const [path, setPath] = useState("");
    const icons: Record<SourceKind, typeof Mail> = { chat: MessageSquare, upload: Upload, email: Mail, folder: FolderSync };
    const valid = kind === "email"
        ? account.trim() !== "" && secret.trim() !== ""
        : kind === "folder" ? path.trim() !== "" : true;

    const submit = () => {
        if (!valid) return;
        onChange(sources, `需求源为只读 — M2 开放运行时注册（需 adapter 探针），${sourceKindMeta[kind].label} 暂不可添加`);
        setAccount(""); setSecret(""); setPath(""); setOpen(false);
    };

    const remove = (src: SourceConfig) => {
        onChange(sources, `需求源为只读 — M2 开放运行时注销（需 adapter 探针），${src.name} 暂不可移除`);
    };

    return (
        <div>
            <div className="flex items-center justify-between">
                <div className="text-xs font-medium text-zinc-500">需求源（{sources.length}）</div>
                <button type="button" onClick={() => setOpen(!open)} className="inline-flex items-center gap-1 text-xs font-medium text-indigo-500 hover:text-indigo-400">
                    <Plus size={12} />{open ? "收起" : "添加需求源"}
                </button>
            </div>
            <div className="mt-1.5 space-y-1.5">
                {sources.length === 0 && <div className="text-xs text-zinc-400">无 — 至少配置一个源，P1 才能就绪</div>}
                {sources.map((src) => {
                    const Icon = icons[src.kind];
                    return (
                        <div key={src.id} className="flex items-start gap-2 rounded-xl border border-zinc-200/80 px-2.5 py-2 dark:border-zinc-800">
                            <Icon size={14} className="mt-0.5 text-zinc-400" />
                            <div className="min-w-0 flex-1">
                                <div className="flex items-center gap-2">
                                    <span className="truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{src.name}</span>
                                    <span className={`rounded-lg px-1.5 py-0.5 text-xs ${sourceKindMeta[src.kind].cls}`}>{sourceKindMeta[src.kind].label}</span>
                                </div>
                                <div className="mt-0.5 text-xs text-zinc-500">{src.detail}</div>
                            </div>
                            <button type="button" onClick={() => remove(src)} title="移除需求源" className="text-zinc-300 hover:text-red-500 dark:text-zinc-600">
                                <Trash2 size={13} />
                            </button>
                        </div>
                    );
                })}
            </div>
            {open && (
                <div className="mt-2 space-y-2 rounded-xl border border-indigo-200/60 bg-indigo-50/40 px-3 py-2.5 dark:border-indigo-900 dark:bg-indigo-950/30">
                    <div className="flex flex-wrap gap-1.5">
                        {(Object.keys(sourceKindMeta) as SourceKind[]).map((k) => (
                            <button key={k} type="button" onClick={() => setKind(k)}
                                className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${kind === k ? "bg-indigo-600 text-white" : "bg-white text-zinc-600 hover:bg-zinc-100 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"}`}>
                                {sourceKindMeta[k].label}
                            </button>
                        ))}
                    </div>
                    {kind === "email" && (
                        <>
                            <div className="grid grid-cols-2 gap-2">
                                <input value={account} onChange={(e) => setAccount(e.target.value)} placeholder="邮箱用户名（地址）"
                                    className="rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                                <input type="password" value={secret} onChange={(e) => setSecret(e.target.value)} placeholder="密码 / 授权码"
                                    className="rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                            </div>
                            <div className="text-xs text-zinc-500">凭证只写 keychain，不落配置文件；每个账号一个独立需求源，可重复添加多个。</div>
                        </>
                    )}
                    {kind === "folder" && (
                        <>
                            <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="文件夹路径，如 ~/leads/inbox/"
                                className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                            <div className="text-xs text-zinc-500">异步同步：目录里新文件定时扫描入队，content-hash 去重。</div>
                        </>
                    )}
                    {kind === "chat" && <div className="text-xs text-zinc-500">聊天对话框直接录入需求，无需额外凭证；开启即用。</div>}
                    {kind === "upload" && <div className="text-xs text-zinc-500">控制台上传需求文档 / 附件，content-hash 去重；开启即用。</div>}
                    <div className="flex gap-2">
                        <button type="button" onClick={submit} disabled={!valid}
                            className={`rounded-lg px-3 py-1.5 text-xs font-medium ${valid ? "bg-indigo-600 text-white hover:bg-indigo-500" : "cursor-not-allowed bg-zinc-100 text-zinc-400 dark:bg-zinc-800"}`}>
                            添加
                        </button>
                        <button type="button" onClick={() => setOpen(false)}
                            className="rounded-lg border border-zinc-200/80 px-3 py-1.5 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800">取消</button>
                    </div>
                </div>
            )}
        </div>
    );
}

export default function PipelinePage({ gateKeys = false }: { gateKeys?: boolean }) {
    const [config, setConfig] = useState<PipelineConfig | null>(null);
    const [source, setSource] = useState<PipelineSource>("offline");
    const [mode, setMode] = useState<"prepare" | "run">("prepare");
    const [setupId, setSetupId] = useState<string | null>(null);
    const [col2Tab, setCol2Tab] = useState<"queue" | "tasks" | "reports" | "browse">("queue");
    // M2 task 10: weekly report ledger + the opened report's markdown.
    const [reports, setReports] = useState<PipelineReport[]>([]);
    // Reports fetch health: "offline" = bizplane integration disabled
    // (offline envelope), "error" = daemon RPC failed (502). Both render a
    // distinct degraded note on the reports tab — a 502 must never look like
    // an empty ledger.
    const [reportsState, setReportsState] = useState<"ok" | "offline" | "error">("ok");
    const [selectedReportId, setSelectedReportId] = useState<string | null>(null);
    // M4 S0 browse: one tab per configured source (config.sources), rows from
    // source.browse. browseState mirrors the reports ledger pattern — the
    // offline envelope and a failed fetch each render their own degraded
    // note, never an indistinguishable "empty mailbox".
    const [browseTab, setBrowseTab] = useState<string | null>(null);
    const [browseState, setBrowseState] = useState<"idle" | "loading" | "ok" | "offline" | "error">("idle");
    const [browseItems, setBrowseItems] = useState<PipelineBrowseItem[] | null>(null);
    const [browseKind, setBrowseKind] = useState<string>("");
    const [browseNote, setBrowseNote] = useState<string>("");
    const [browseSeq, setBrowseSeq] = useState(0);
    const [expandedUid, setExpandedUid] = useState<number | null>(null);
    const [ingestErrs, setIngestErrs] = useState<Record<number, string>>({});
    const [fbIgnored, setFbIgnored] = useState<Record<number, string>>({});
    const [proposal, setProposal] = useState<PipelineRulesProposeRes | null>(null);
    // M4b: apply-rules failure surfaced in the proposal card — its own state
    // (not an ingestErrs sentinel key) so the card owns its error leg.
    const [applyErr, setApplyErr] = useState("");
    const [reportMarkdown, setReportMarkdown] = useState<string | null>(null);
    const [selectedLeadId, setSelectedLeadId] = useState<string | null>(null);
    const [leadForm, setLeadForm] = useState(false);
    const [leadTitle, setLeadTitle] = useState("");
    const [leadSource, setLeadSource] = useState<LeadSource>("manual");
    const [leadBody, setLeadBody] = useState("");
    // M3a task 6: project retro (quote-vs-actual) for the selected task's
    // project. retroState distinguishes loading / ok / none (404 no-retro) /
    // offline (offline envelope) / error (daemon RPC failed) — a degraded leg
    // must never look like a healthy "no retro".
    const [retro, setRetro] = useState<PipelineRetro | null>(null);
    const [retroState, setRetroState] = useState<"loading" | "ok" | "none" | "offline" | "error">("loading");
    const [selectedId, setSelectedId] = useState<string | null>(null);
    const [stageId, setStageId] = useState<string | null>(null);
    const [quoteInput, setQuoteInput] = useState("");
    const [notice, setNotice] = useState<string | null>(null);
    const [busy, setBusy] = useState<string | null>(null);
    const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);
    // Gate-list keys (Task 7): focus flag + roving selection index over the
    // task list. Buttons stay the source of truth — j/k only move the
    // highlight; Enter/a/r call the same openTask / act handlers.
    const [gateFocus, setGateFocus] = useState(false);
    const [gateIdx, setGateIdx] = useState(0);

    // Selection and focus reset whenever the list surface changes.
    useEffect(() => {
        setGateFocus(false);
        setGateIdx(0);
    }, [col2Tab]);

    useEffect(() => {
        void loadPipelineConfig().then(({ config: cfg, source: src }) => {
            setConfig(cfg);
            setSource(src);
            setSelectedId(cfg.tasks.find((t) => t.state === "approval")?.id ?? cfg.tasks[0]?.id ?? null);
        });
        refreshReports();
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
    };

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
    // M4 S0 browse: fetch the active source tab's rows on open/tab switch/
    // ingest refresh (browseSeq). items == null is the offline envelope —
    // tracked as its own state, never rendered as an empty mailbox.
    useEffect(() => {
        if (col2Tab !== "browse" || !browseTab) return;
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
    }, [col2Tab, browseTab, browseSeq]);
    // M4b rules proposal: re-induct after every browse refresh of an email
    // source (labels accumulate via feedback, so the proposal can change).
    // Gated on the active source's kind being email — manual/platform/upload
    // tabs must not trigger source.rules.propose (wasted daemon RPC). The
    // declared kind (kind_raw, falling back to the mapped prototype kind for
    // demo sources without kind_raw) is used over browseKind (only known
    // after the first browse load) so the propose call fires concurrently
    // with the browse fetch instead of serializing behind it.
    // Read leg — offline/404-transport degrade to "no proposal shown".
    const activeSourceKind = config?.sources?.find((s) => s.id === browseTab);
    useEffect(() => {
        if (col2Tab !== "browse" || !browseTab || (activeSourceKind?.kind_raw ?? activeSourceKind?.kind) !== "email") return;
        let alive = true;
        api.pipelineSourceRulesPropose(browseTab)
            .then((res) => { if (alive) setProposal(res.source === "offline" || res.rules == null ? null : res); })
            .catch(() => { if (alive) setProposal(null); });
        return () => { alive = false; };
    }, [col2Tab, browseTab, browseSeq, activeSourceKind]);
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

    const failMsg = (err: unknown): string => (err instanceof Error ? err.message : String(err));

    // M1: dispatch one agent run on the task's current stage (run.dispatch is
    // async — the notice reports the queued run, completion shows up on refresh).
    const dispatchRun = (task: PipelineTask) => {
        setConfirmReq({
            title: "确认派工",
            body: `${task.id} 在 ${task.stageId} 阶段启动一次 agent 运行？`,
            confirmLabel: "派工",
            onConfirm: () => dispatchRunConfirmed(task),
        });
    };

    const dispatchRunConfirmed = (task: PipelineTask) => {
        setBusy(`run:${task.id}`);
        setNotice(`${task.id} 派工中…`);
        api.pipelineRun(task.id, task.stageId)
            .then((res) => {
                setNotice(`${task.id} 已派工 · run ${res.run_id}（${res.status}）— 完成状态随刷新更新`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 派工失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    // M1: outbound draft (outbound.send — the daemon only writes an .eml
    // draft, nothing is sent) and customer acceptance (outbound.accept).
    const outboundDraft = (task: PipelineTask) => {
        setBusy(`out:${task.id}`);
        setNotice(`${task.id} 出库草稿生成中…`);
        api.pipelineOutbound(task.project_id ?? task.id, "delivery-package.md")
            .then((res) => {
                setNotice(`${task.id} 出库草稿已生成：${res.draft_path}（未发送 · sha256 ${res.package_hash.slice(0, 12)}…）`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 出库草稿失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    // M2: outbound.transmit — real send for the latest pending delivery.
    // sent=false + draft_mode=true is the normal sidecar-unavailable fallback
    // (nothing sent, no receipt): the notice must say so instead of failing.
    const transmitDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: "确认外发",
            body: `${task.id} 的交付包将经 sidecar 真实发送？`,
            confirmLabel: "外发",
            danger: true,
            onConfirm: () => transmitDeliveryConfirmed(task),
        });
    };

    const transmitDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`tx:${task.id}`);
        setNotice(`${task.id} 外发中…`);
        api.pipelineTransmit(task.project_id ?? task.id)
            .then((res) => {
                setNotice(res.sent
                    ? `${task.id} 已外发 · delivery ${res.delivery_id}${res.message_id ? ` · ${res.message_id}` : ""}`
                    : `${task.id} 外发通道不可用，保持草稿模式（未发送 · delivery ${res.delivery_id}）`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 外发失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    const acceptDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: "确认验收",
            body: `记录 ${task.id} 的客户收货确认？该操作不可撤销。`,
            confirmLabel: "验收",
            danger: true,
            onConfirm: () => acceptDeliveryConfirmed(task),
        });
    };

    // M3a: project.resume — clear the budget pause overlay on the project's
    // open stage run (overlay only; the next dispatch stays operator-triggered).
    const resumeTask = (task: PipelineTask) => {
        setBusy(`res:${task.id}`);
        setNotice(`${task.id} 恢复中…`);
        api.pipelineProjectResume(task.project_id ?? task.id)
            .then((res) => {
                setNotice(`${task.id} 已恢复 · ${res.stage} 回到 ${res.state} — 派工需手动触发`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 恢复失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    const acceptDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`acc:${task.id}`);
        setNotice(`${task.id} 验收确认中…`);
        api.pipelineAccept(task.project_id ?? task.id)
            .then((res) => {
                setNotice(`${task.id} 验收已记录 · ${res.delivery_id ?? "delivery"}${res.accepted_at ? ` · ${res.accepted_at}` : ""}`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 验收失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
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
                setNotice(`${res.id} 已入队（source=${leadSource}）— bizplane lead.create 幂等键 (source, external_ref)`);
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

    const toggleSetup = (item: SetupItem) => {
        setNotice(`${item.id} ${item.name} — 就绪状态与探针由 bizplane 服务端计算，已重新拉取最新状态`);
        refresh();
    };

    // M4 S0 browse: run-mode S0 click replaces the old stage-detail flow with
    // the per-source browse panel (middle column, tab pattern of 需求队列/
    // 项目任务/周报). S1-S5 keep the stage detail panel untouched.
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

    const selectBrowseTab = (srcId: string | null) => {
        setBrowseTab(srcId);
        setExpandedUid(null);
        setIngestErrs({});
        setFbIgnored({});
        setApplyErr("");
        if (srcId) setBrowseSeq((n) => n + 1);
    };

    // M4: ingest one mailbox message into a lead (source.ingest — a mutation,
    // never degraded). Success flips the row to 已入队 on the refetch and the
    // lead shows up in 需求队列; failures render inline near the row.
    const ingestEmail = (item: PipelineBrowseEmailItem) => {
        if (!browseTab) return;
        setBusy(`ing:${item.uid}`);
        setIngestErrs((cur) => ({ ...cur, [item.uid]: "" }));
        setNotice(`录取处理中 · uid ${item.uid}…`);
        api.pipelineSourceIngest(browseTab, item.uid)
            .then((res) => {
                setNotice(`${res.lead_id} 已入队 — 邮件已录取为需求线索`);
                setBrowseSeq((n) => n + 1);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(null);
                setIngestErrs((cur) => ({ ...cur, [item.uid]: failMsg(err) }));
            })
            .finally(() => setBusy(null));
    };

    // M4b: ignore one mailbox message (source.feedback reject — a mutation,
    // never degraded). external_ref = message_id; the snapshot feeds the rule
    // induction on the daemon side. The row flips to 已忽略 locally (the
    // daemon keeps only the label, not a browse marker) and the proposal
    // refreshes via browseSeq.
    const ignoreEmail = (item: PipelineBrowseEmailItem) => {
        if (!browseTab) return;
        setBusy(`fb:${item.uid}`);
        setIngestErrs((cur) => ({ ...cur, [item.uid]: "" }));
        setNotice(`忽略处理中 · uid ${item.uid}…`);
        api.pipelineSourceFeedback(browseTab, {
            external_ref: item.message_id, decision: "reject", ingest: false,
            snapshot: { subject: item.subject, from_addr: item.from_addr, excerpt: item.excerpt },
        })
            .then(() => {
                setNotice(`uid ${item.uid} 已忽略 — 标记已记录，规则归纳随后更新`);
                setFbIgnored((cur) => ({ ...cur, [item.uid]: item.message_id }));
                setBrowseSeq((n) => n + 1);
            })
            .catch((err: unknown) => {
                setNotice(null);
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
        setNotice("应用规则处理中…");
        api.pipelineSourceRulesApply(browseTab, proposal.rules.map(({ field, matches }) => ({ field, matches })))
            .then((res) => {
                setNotice(`已应用 ${res.applied} 条规则到源配置 — 后续录取按新规则自动预筛`);
                setProposal(null);
                return refresh();
            })
            .catch((err: unknown) => {
                setNotice(null);
                setApplyErr(failMsg(err));
            })
            .finally(() => setBusy(null));
    };

    // Gate-list keys: j/k move the selection, Enter opens the selected task,
    // a/r approve/reject — all through the same handlers the row and approval
    // buttons call (openTask / act). a/r only fire where the approve/reject
    // buttons exist (state approval).
    const gateIdxClamped = Math.min(gateIdx, Math.max(0, config.tasks.length - 1));
    const gateListKeyDown = (e: React.KeyboardEvent) => {
        const k = e.key.toLowerCase();
        if (k !== "j" && k !== "k" && e.key !== "Enter" && k !== "a" && k !== "r") return;
        const tasks = config.tasks;
        if (tasks.length === 0) return;
        const task = tasks[gateIdxClamped];
        if (k === "j" || k === "k") {
            e.preventDefault();
            setGateIdx(Math.min(tasks.length - 1, Math.max(0, gateIdxClamped + (k === "j" ? 1 : -1))));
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
        <div className="mx-auto flex h-full max-w-[1600px] flex-col gap-4 p-4">
            <div className="flex flex-wrap items-center gap-3">
                <h1 className="text-lg font-semibold text-zinc-900 dark:text-zinc-100">Pipeline · {config.name}</h1>
                <span className="rounded-full border border-zinc-200/80 bg-white px-2 py-0.5 text-xs text-zinc-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">
                    {source === "api" ? "API · bizplane 控制面" : "离线 · 内置 demo 配置"}
                </span>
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
                {mode === "prepare" && setupDone < config.setup.length && (
                    <span className="rounded-xl border border-amber-300 bg-amber-50 px-2.5 py-1 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                        准备未完成：需求源 / 脚手架 / 团队 / 外发通道就绪后，需求才会流入流水线
                    </span>
                )}
                {probeFails > 0 && (
                    <span className="rounded-xl border border-red-300 bg-red-50 px-2.5 py-1 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                        探针失败 {probeFails} 项 — intake fail-closed（fail-closed 闸门关闭）
                    </span>
                )}
                <span className="ml-auto text-xs text-zinc-500">闸门 open: <b className="text-amber-500">{openGates}</b></span>
            </div>
            {notice && (
                <div className="rounded-xl border border-indigo-200/60 bg-indigo-50 px-3 py-2 text-xs text-indigo-600 dark:border-indigo-900 dark:bg-indigo-950/40 dark:text-indigo-300">{notice}</div>
            )}
            <div className={`grid min-h-0 flex-1 grid-cols-1 gap-4 ${mode === "run" ? "lg:grid-cols-[240px_1fr_360px]" : "lg:grid-cols-[240px_1fr]"}`}>
                {/* column 1: setup flow (prepare) / stage machine (run) */}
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
                                <button type="button" onClick={() => (s.id === "S0" ? openBrowse() : setStageId(s.id))}
                                    className={`w-full rounded-xl px-2.5 py-2 text-left text-sm transition ${stageId === s.id || (s.id === "S0" && col2Tab === "browse")
                                        ? "bg-indigo-100 dark:bg-indigo-900/50"
                                        : selected?.stageId === s.id ? "bg-indigo-50 dark:bg-indigo-950/40" : "hover:bg-zinc-100 dark:hover:bg-zinc-800/60"}`}>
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
                                <>
                                    {gateKeys && gateFocus && config.tasks.length > 0 && (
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
                        {config.tasks.map((t, i) => {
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
                            )}
                            {col2Tab === "reports" && (
                                <ul className="space-y-2">
                                    {reportsState !== "ok" && reports.length === 0 && (
                                        <li className={`flex items-start gap-2 rounded-xl border px-3 py-3 text-xs ${reportsState === "offline"
                                            ? "border-amber-300 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300"
                                            : "border-red-300 bg-red-50 font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300"}`}>
                                            {reportsState === "offline"
                                                ? <><WifiOff size={13} className="mt-0.5 shrink-0" /><span>周报离线 — bizplane 集成未启用（离线 demo 配置），无真实周报数据。</span></>
                                                : <><AlertTriangle size={13} className="mt-0.5 shrink-0" /><span>周报读取失败 — bizplane 守护进程返回错误（fail-visible，请检查守护进程与 console 日志后重试）。</span></>}
                                        </li>
                                    )}
                                    {reportsState === "ok" && reports.length === 0 && (
                                        <li className="rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-xs text-zinc-400 dark:border-zinc-700">
                                            暂无周报 — bizplane 按 outbound.yaml 的 report.interval（默认每周）自动构建；构建被红线拒绝或 sidecar 不可用时会显著记日志。
                                        </li>
                                    )}
                                    {reports.map((rp) => (
                                        <li key={rp.id}>
                                            <button type="button" onClick={() => openReport(rp.id)}
                                                className={`w-full rounded-xl border px-3 py-2.5 text-left transition ${rp.id === selectedReportId
                                                    ? "border-indigo-300 bg-indigo-50/60 dark:border-indigo-800 dark:bg-indigo-950/30"
                                                    : "border-zinc-200/80 bg-white hover:border-zinc-300 dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-zinc-700"}`}>
                                                <div className="flex items-center gap-2">
                                                    <FileBarChart size={15} className="text-zinc-400" />
                                                    <span className="flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{rp.id}</span>
                                                    {rp.sent_at
                                                        ? <span className="inline-flex items-center gap-1 rounded-lg bg-emerald-100 px-1.5 py-0.5 text-xs text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"><MailCheck size={11} />已发送</span>
                                                        : <span className="rounded-lg bg-amber-100 px-1.5 py-0.5 text-xs text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">仅产物</span>}
                                                </div>
                                                <div className="mt-1 pl-6 text-xs text-zinc-500">
                                                    生成于 {rp.generated_at}{rp.sent_at ? ` · 发送于 ${rp.sent_at}` : " · 自发送未完成（sent_at NULL，fail-visible）"}
                                                </div>
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                            )}
                            {col2Tab === "browse" && (
                                <div className="space-y-2">
                                    {(() => {
                                        const sources = config.sources ?? [];
                                        if (sources.length === 0) {
                                            return (
                                                <div className="rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-xs text-zinc-400 dark:border-zinc-700">
                                                    无需求源 — 在准备工作 P1 配置需求源后，这里按源浏览待筛选需求。
                                                </div>
                                            );
                                        }
                                        return (
                                            <>
                                                <div className="flex flex-wrap gap-1.5">
                                                    {sources.map((src) => (
                                                        <button key={src.id} type="button" onClick={() => selectBrowseTab(src.id)}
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
                                                        <Loader2 size={13} className="animate-spin" />加载源数据…
                                                    </div>
                                                )}
                                                {browseState === "offline" && (
                                                    <div className="flex items-start gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                                                        <WifiOff size={13} className="mt-0.5 shrink-0" />
                                                        <span>源浏览离线 — bizplane 集成未启用或守护进程不可达（offline envelope），无真实源数据。</span>
                                                    </div>
                                                )}
                                                {browseState === "error" && (
                                                    <div className="flex items-start gap-2 rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                                                        <AlertTriangle size={13} className="mt-0.5 shrink-0" />
                                                        <span>源浏览失败 — bizplane 守护进程返回错误（fail-visible，请检查守护进程与 console 日志后重试）。</span>
                                                    </div>
                                                )}
                                                {browseState === "ok" && browseKind === "email" && proposal?.rules && proposal.rules.length > 0 && (
                                                    <div className="rounded-xl border border-indigo-200/60 bg-indigo-50 px-3 py-2.5 text-xs dark:border-indigo-900 dark:bg-indigo-950/40">
                                                        <div className="flex items-center gap-1.5 font-medium text-indigo-600 dark:text-indigo-300">
                                                            <Sparkles size={13} />
                                                            <span>规则建议 — 基于已标记样本自动归纳（接受 {proposal.based_on?.accept ?? 0} / 忽略 {proposal.based_on?.reject ?? 0}）</span>
                                                        </div>
                                                        <ul className="mt-1.5 space-y-1">
                                                            {proposal.rules.map((r) => (
                                                                <li key={`${r.field}:${r.matches}`} className="flex items-center gap-2 text-indigo-700 dark:text-indigo-200">
                                                                    <span className="rounded bg-white px-1.5 py-0.5 font-mono text-[11px] dark:bg-zinc-900">
                                                                        {r.field === "subject" ? "主题含" : r.field === "from" ? "发件人含" : "正文含"}
                                                                    </span>
                                                                    <span className="truncate font-medium">{r.matches}</span>
                                                                    <span className="shrink-0 text-indigo-400">接受 {r.matched_accept} · 忽略 {r.matched_reject}</span>
                                                                </li>
                                                            ))}
                                                        </ul>
                                                        {applyErr && <div className="mt-1.5 font-medium text-red-600 dark:text-red-400">应用失败：{applyErr}</div>}
                                                        <button type="button" onClick={applyRules} disabled={busy !== null}
                                                            className="mt-2 rounded-lg bg-indigo-600 px-2.5 py-1 font-medium text-white transition hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                                            应用规则到源配置
                                                        </button>
                                                    </div>
                                                )}
                                                {browseState === "ok" && browseItems && browseItems.length === 0 && (
                                                    <div className="rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-xs text-zinc-400 dark:border-zinc-700">
                                                        该源暂无待浏览数据{browseNote ? `（${browseNote}）` : ""}。
                                                    </div>
                                                )}
                                                {browseState === "ok" && browseItems && browseItems.length > 0 && browseKind === "email" && (
                                                    <ul className="space-y-2">
                                                        {browseItems.filter(isBrowseEmailItem).map((it) => (
                                                            <li key={it.uid} className="rounded-xl border border-zinc-200/80 bg-white px-3 py-2.5 dark:border-zinc-800 dark:bg-zinc-900">
                                                                <div className="flex items-center gap-2">
                                                                    <Mail size={15} className="shrink-0 text-zinc-400" />
                                                                    {it.ingested && it.lead_id ? (
                                                                        <button type="button" onClick={() => openLead(it.lead_id!)} title="打开需求详情"
                                                                            className="min-w-0 flex-1 truncate text-left text-sm font-medium text-zinc-900 hover:text-indigo-600 dark:text-zinc-100 dark:hover:text-indigo-300">
                                                                            {it.subject}
                                                                        </button>
                                                                    ) : (
                                                                        <span className="min-w-0 flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{it.subject}</span>
                                                                    )}
                                                                    {it.ingested ? (
                                                                        <button type="button" onClick={() => it.lead_id && openLead(it.lead_id)} title={it.lead_id ? "打开需求详情" : undefined} disabled={!it.lead_id}
                                                                            className={`inline-flex shrink-0 items-center gap-1 rounded-lg px-1.5 py-0.5 text-xs ${it.lead_id ? "bg-emerald-100 text-emerald-700 hover:bg-emerald-200 dark:bg-emerald-900/40 dark:text-emerald-300" : "bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"}`}>
                                                                            <MailCheck size={11} />已入队
                                                                        </button>
                                                                    ) : fbIgnored[it.uid] ? (
                                                                        <span className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-400 dark:bg-zinc-800 dark:text-zinc-500">
                                                                            <EyeOff size={11} />已忽略
                                                                        </span>
                                                                    ) : (
                                                                        <>
                                                                            <button type="button" onClick={() => ingestEmail(it)} disabled={busy !== null}
                                                                                className="shrink-0 rounded-lg bg-indigo-600 px-2 py-0.5 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                                                                                录取
                                                                            </button>
                                                                            <button type="button" onClick={() => ignoreEmail(it)} disabled={busy !== null} title="忽略并标记为不要（用于规则归纳）"
                                                                                className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-zinc-200/80 px-1.5 py-0.5 text-xs text-zinc-500 transition hover:bg-zinc-100 disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-800 dark:text-zinc-400 dark:hover:bg-zinc-800">
                                                                                <EyeOff size={11} />忽略
                                                                            </button>
                                                                        </>
                                                                    )}
                                                                    <button type="button" onClick={() => setExpandedUid(expandedUid === it.uid ? null : it.uid)}
                                                                        title={expandedUid === it.uid ? "收起摘录" : "展开摘录"}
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
                                                                        <span>录取失败：{ingestErrs[it.uid]}</span>
                                                                    </div>
                                                                )}
                                                                {expandedUid === it.uid && (
                                                                    <pre className="ml-6 mt-1.5 max-h-32 overflow-y-auto whitespace-pre-wrap rounded-lg border border-zinc-200/80 px-2 py-1.5 font-sans text-xs leading-relaxed text-zinc-600 dark:border-zinc-800 dark:text-zinc-300">{it.excerpt || "（无摘录）"}</pre>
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
                                                                    <button type="button" onClick={() => openLead(it.lead_id)}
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
                            )}
                        </>
                </Card>
                )}

                {/* column 3: requirement detail / prepare overview */}
                <Card className="min-h-0 overflow-y-auto p-3">
                    <div className="mb-2 flex items-center justify-between">
                        <span className="text-xs font-medium uppercase tracking-wide text-zinc-400">{leadForm ? "录入需求" : selectedLead ? `需求详情 · ${selectedLead.id}` : selectedSetup ? `准备详情 · ${selectedSetup.id}` : selectedStage ? `阶段详情 · ${selectedStage.id}` : selectedReportId ? `周报 · ${selectedReportId}` : mode === "prepare" ? "准备总览" : "需求详情"}</span>
                        {(leadForm || selectedLead) && (
                            <button type="button" onClick={() => { setLeadForm(false); setSelectedLeadId(null); }} className="text-xs text-indigo-500 hover:text-indigo-400">返回</button>
                        )}
                        {selectedSetup && (
                            <button type="button" onClick={() => setSetupId(null)} className="text-xs text-indigo-500 hover:text-indigo-400">返回准备总览</button>
                        )}
                        {selectedStage && (
                            <button type="button" onClick={() => setStageId(null)} className="text-xs text-indigo-500 hover:text-indigo-400">返回任务详情</button>
                        )}
                        {selectedReportId && (
                            <button type="button" onClick={() => setSelectedReportId(null)} className="text-xs text-indigo-500 hover:text-indigo-400">返回周报列表</button>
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
                                    sources={config.sources ?? []}
                                    onChange={(_next, note) => {
                                        setNotice(note);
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
                            <button type="button" onClick={() => toggleSetup(selectedSetup)}
                                className="w-full rounded-xl bg-indigo-600 px-3 py-2 text-xs font-medium text-white hover:bg-indigo-500">
                                {selectedSetup.status === "done" ? "撤销 · 标记为未就绪" : "标记为已就绪"}
                            </button>
                        </div>
                    ) : mode === "prepare" ? (
                        <>
                            <div className="mb-2 text-xs font-medium uppercase tracking-wide text-zinc-400">需求入口 · 探针门控</div>
                            <div className={`rounded-xl border px-3 py-3 ${intakeOpen ? "border-emerald-300 bg-emerald-50/60 dark:border-emerald-800 dark:bg-emerald-950/30" : "border-dashed border-zinc-300 dark:border-zinc-700"}`}>
                                <div className="flex items-center gap-2">
                                    <Inbox size={16} className={intakeOpen ? "text-emerald-500" : "text-zinc-400"} />
                                    <span className="flex-1 text-sm font-medium text-zinc-900 dark:text-zinc-100">{intakeOpen ? "统一需求队列已开通" : "需求入口未开通"}</span>
                                    <button type="button" onClick={() => { setLeadForm(true); setSetupId(null); setSelectedLeadId(null); }}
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
                                {config.tasks.filter((t) => t.stageId === selectedStage.id).length === 0 ? (
                                    <div className="text-xs text-zinc-400">无</div>
                                ) : (
                                    <div className="space-y-1">
                                        {config.tasks.filter((t) => t.stageId === selectedStage.id).map((t) => {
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
                                        <span>复盘离线 — bizplane 集成未启用或守护进程不可达（offline envelope），无真实复盘数据。</span>
                                    </div>
                                )}
                                {retroState === "error" && (
                                    <div className="flex items-start gap-2 rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                                        <AlertTriangle size={12} className="mt-0.5 shrink-0" />
                                        <span>复盘读取失败 — bizplane 守护进程返回错误（fail-visible，请检查守护进程与 console 日志后重试）。</span>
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
                                        className="rounded-lg bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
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
            </div>
            <ConfirmDialog request={confirmReq} onCancel={() => setConfirmReq(null)} />
        </div>
    );
}
