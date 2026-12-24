import { useState } from "react";
import { Calculator, FileCheck2, HandCoins, KeyRound, Loader2, RefreshCw, ShieldCheck, Workflow } from "lucide-react";
import { api, type BusinessRPCRes } from "../api";
import { Badge, Button, Card } from "../components/ui";
import { tl } from "../i18n";
import { createOperationFlow, laborHourlyRanking, splitReportTotals, type LedgerEntry } from "./operations";
import { assertApprovalValid, freezeGate, type GateApproval } from "./gates";
import { evBid, evBounty, type EVResult } from "./ev";

// V2.2.1 commercial workbench panel: human gates and operation recovery over
// the authenticated /api/business/* proxy. The daemon owns commercial truth;
// this panel only prevents invalid human actions and renders daemon answers
// verbatim (typed conflict / manual_verify / review states, evidence refs).

type Section = "policy" | "ev" | "gates" | "operations" | "ledger" | "report";

const SECTIONS: [Section, string, typeof KeyRound][] = [
    ["policy", "策略", KeyRound],
    ["ev", "EV 决策支持", Calculator],
    ["gates", "人工闸门", FileCheck2],
    ["operations", "操作与恢复", Workflow],
    ["ledger", "台账", HandCoins],
    ["report", "报表", ShieldCheck],
];

function Field(props: { label: string; value: string; onChange: (v: string) => void; disabled?: boolean; placeholder?: string }) {
    return (
        <label className="flex flex-col gap-1 text-xs text-zinc-500 dark:text-zinc-400">
            {props.label}
            <input
                className="rounded-lg border border-zinc-200/80 bg-white px-3 py-1.5 text-sm text-zinc-800 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200"
                value={props.value}
                disabled={props.disabled}
                placeholder={props.placeholder}
                onChange={(e) => props.onChange(e.target.value)}
            />
        </label>
    );
}

function ResultView({ res }: { res: BusinessRPCRes | null }) {
    if (!res) return null;
    const entries = Object.entries(res);
    return (
        <div className="mt-2 space-y-1 rounded-xl border border-zinc-200/80 bg-zinc-50 p-3 text-xs dark:border-zinc-800 dark:bg-zinc-900">
            {entries.length === 0 && <span className="text-zinc-400">{tl("(空结果)")}</span>}
            {entries.map(([k, v]) => (
                <div key={k} className="flex gap-2">
                    <span className="w-44 shrink-0 font-mono text-zinc-500 dark:text-zinc-400">{k}</span>
                    <span className="break-all font-mono text-zinc-800 dark:text-zinc-200">{JSON.stringify(v)}</span>
                </div>
            ))}
        </div>
    );
}

function useCall() {
    const [busy, setBusy] = useState(false);
    const [err, setErr] = useState("");
    const [res, setRes] = useState<BusinessRPCRes | null>(null);
    const run = async (fn: () => Promise<BusinessRPCRes>) => {
        setBusy(true);
        setErr("");
        try {
            setRes(await fn());
        } catch (e) {
            setRes(null);
            setErr((e as Error).message);
        } finally {
            setBusy(false);
        }
    };
    return { busy, err, res, run };
}

function PolicySection({ tenant }: { tenant: string }) {
    const [policyKey, setPolicyKey] = useState("");
    const call = useCall();
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-end gap-3">
                <Field label={tl("策略键")} value={policyKey} onChange={setPolicyKey} placeholder="policy_key" />
                <Button disabled={call.busy || !policyKey} onClick={() => call.run(() => api.businessPolicy(policyKey, tenant))}>
                    {call.busy ? <Loader2 size={14} className="animate-spin" /> : <RefreshCw size={14} />} {tl("查询授权")}
                </Button>
            </div>
            {call.err && <p className="text-xs text-red-600 dark:text-red-400">{call.err}</p>}
            <ResultView res={call.res} />
        </div>
    );
}

// GateForm: approve freezes the exact payload; submit re-validates it. Any
// edit between approve and submit invalidates the approval (fail visible).
function GateForm(props: {
    title: string;
    fields: [string, string][];
    onSubmit: (payload: Record<string, unknown>) => void;
    disabled?: boolean;
}) {
    const [values, setValues] = useState<Record<string, string>>({});
    const [approval, setApproval] = useState<GateApproval | null>(null);
    const [err, setErr] = useState("");
    const payload: Record<string, unknown> = {};
    for (const [key, _] of props.fields) {
        if (values[key]) payload[key] = values[key];
    }
    return (
        <div className="space-y-3 rounded-xl border border-zinc-200/80 p-3 dark:border-zinc-800">
            <p className="text-sm font-medium text-zinc-700 dark:text-zinc-300">{props.title}</p>
            <div className="grid grid-cols-2 gap-3 lg:grid-cols-3">
                {props.fields.map(([key, label]) => (
                    <Field
                        key={key}
                        label={label}
                        value={values[key] ?? ""}
                        onChange={(v) => {
                            setValues((prev) => ({ ...prev, [key]: v }));
                            setApproval(null);
                        }}
                    />
                ))}
            </div>
            <div className="flex items-center gap-2">
                <Button
                    variant="outline"
                    disabled={props.disabled || Object.keys(payload).length === 0}
                    onClick={() => {
                        setErr("");
                        setApproval(freezeGate(props.title, payload));
                    }}
                >
                    {tl("批准（冻结载荷）")}
                </Button>
                {approval && <Badge tone="neutral">{tl("已批准")}</Badge>}
                <Button
                    disabled={props.disabled || !approval}
                    onClick={() => {
                        setErr("");
                        try {
                            assertApprovalValid(approval!, payload);
                            props.onSubmit(payload);
                        } catch (e) {
                            setErr((e as Error).message);
                        }
                    }}
                >
                    {tl("提交")}
                </Button>
            </div>
            {err && <p className="text-xs text-red-600 dark:text-red-400">{err}</p>}
        </div>
    );
}

// D-17 decision support: renders the design §4 EV formula on operator-entered
// estimates. Purely advisory — the human still approves through G1/G2.
function EVSection() {
    const [kind, setKind] = useState<"bid" | "bounty">("bid");
    const [rewardUsd, setRewardUsd] = useState("");
    const [costUsd, setCostUsd] = useState("");
    const [bidCostUsd, setBidCostUsd] = useState("");
    const [pWin, setPWin] = useState("");
    const [pPaidGivenWin, setPPaidGivenWin] = useState("");
    const [pReward, setPReward] = useState("");
    const [sampleSize, setSampleSize] = useState("");
    const [err, setErr] = useState("");
    const num = (v: string) => (v.trim() === "" ? undefined : Number(v));
    let result: EVResult | null = null;
    if (rewardUsd !== "" && costUsd !== "" && bidCostUsd !== "") {
        try {
            const base = { rewardUsd: Number(rewardUsd), costUsd: Number(costUsd), bidCostUsd: Number(bidCostUsd), sampleSize: num(sampleSize) };
            result = kind === "bid"
                ? evBid({ ...base, pWin: Number(pWin || 0), pPaidGivenWin: Number(pPaidGivenWin || 0) })
                : evBounty({ ...base, pReward: Number(pReward || 0) });
            setErr("");
        } catch (e) {
            result = null;
            const msg = (e as Error).message;
            if (msg !== err) setErr(msg);
        }
    }
    const fmt = (v: number) => v.toFixed(2);
    return (
        <div className="space-y-3">
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
                {tl("仅供决策支持，不自动决定投标；估算值须来自可核实的历史样本。")}
            </p>
            <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <Field label={tl("类型")} value={kind === "bid" ? "bid" : "bounty"} onChange={(v) => setKind(v === "bounty" ? "bounty" : "bid")} />
                <Field label={tl("R 净回款 USD")} value={rewardUsd} onChange={setRewardUsd} />
                <Field label={tl("C 成本 USD")} value={costUsd} onChange={setCostUsd} />
                <Field label={tl("B 投标成本 USD")} value={bidCostUsd} onChange={setBidCostUsd} />
                {kind === "bid" ? (
                    <>
                        <Field label="P(win)" value={pWin} onChange={setPWin} />
                        <Field label="P(paid|win)" value={pPaidGivenWin} onChange={setPPaidGivenWin} />
                    </>
                ) : (
                    <Field label="P(reward)" value={pReward} onChange={setPReward} />
                )}
                <Field label={tl("样本量")} value={sampleSize} onChange={setSampleSize} />
            </div>
            {err && <p className="text-xs text-red-600 dark:text-red-400">{err}</p>}
            {result && (
                <div className="space-y-1 rounded-xl border border-zinc-200/80 p-3 text-sm dark:border-zinc-800">
                    <p className="text-xs text-zinc-500">{result.formula}</p>
                    <p className="font-medium text-zinc-800 dark:text-zinc-200">
                        {tl("期望值")}: <span className={result.ev >= 0 ? "text-emerald-600 dark:text-emerald-400" : "text-red-600 dark:text-red-400"}>{fmt(result.ev)}</span>
                    </p>
                    {!result.sampleSufficient && (
                        <p className="text-xs text-amber-600 dark:text-amber-400">
                            {tl("样本不足——展示情景区间与样本量")} ({result.sampleSize ?? 0})
                            {" · "}{tl("情景区间")}: [{fmt(result.scenarios!.low)}, {fmt(result.scenarios!.high)}]
                        </p>
                    )}
                </div>
            )}
        </div>
    );
}

function GatesSection({ tenant }: { tenant: string }) {
    const [intentRes, setIntentRes] = useState<BusinessRPCRes | null>(null);
    const [err, setErr] = useState("");
    const [busy, setBusy] = useState(false);
    const submit = async (body: Record<string, unknown>) => {
        setBusy(true);
        setErr("");
        try {
            setIntentRes(await api.businessIntentTransition(body));
        } catch (e) {
            setIntentRes(null);
            setErr((e as Error).message);
        } finally {
            setBusy(false);
        }
    };
    const createIntent = async (body: Record<string, unknown>) => {
        setBusy(true);
        setErr("");
        try {
            setIntentRes(await api.businessIntent(body));
        } catch (e) {
            setIntentRes(null);
            setErr((e as Error).message);
        } finally {
            setBusy(false);
        }
    };
    return (
        <div className="space-y-4">
            <GateForm
                title="G1"
                fields={[
                    ["kind", tl("类型（bid/delivery/external）")],
                    ["platform", tl("平台")],
                    ["project_id", tl("项目 ID")],
                ]}
                disabled={busy}
                onSubmit={(p) => createIntent({ ...p, tenant_id: tenant })}
            />
            <GateForm
                title="G2/G3"
                fields={[
                    ["intent_id", tl("意向 ID")],
                    ["transition", tl("状态迁移")],
                    ["expected_version", tl("预期版本")],
                    ["evidence_ref", tl("证据引用")],
                ]}
                disabled={busy}
                onSubmit={(p) => submit({ ...p, tenant_id: tenant })}
            />
            {err && <p className="text-xs text-red-600 dark:text-red-400">{err}</p>}
            <ResultView res={intentRes} />
        </div>
    );
}

function OperationsSection({ tenant }: { tenant: string }) {
    const [operationId, setOperationId] = useState("");
    const [channel, setChannel] = useState("api");
    const [evidenceRef, setEvidenceRef] = useState("");
    const [outcome, setOutcome] = useState("unknown");
    const [err, setErr] = useState("");
    const [res, setRes] = useState<BusinessRPCRes | null>(null);
    const [busy, setBusy] = useState(false);
    const [flow, setFlow] = useState(() => createOperationFlow());
    const [, force] = useState(0);
    const rerender = () => force((n) => n + 1);
    const run = async (fn: () => Promise<BusinessRPCRes>) => {
        setBusy(true);
        setErr("");
        try {
            setRes(await fn());
        } catch (e) {
            setErr((e as Error).message);
        } finally {
            setBusy(false);
        }
    };
    const phaseLabels: Record<string, string> = {
        idle: tl("未开始"),
        reserving: tl("预留中"),
        reserved: tl("已预留"),
        manual_verify: tl("人工核验"),
        verify_pending: tl("待核验"),
        reattempt_ready: tl("可重试（需新 G2）"),
        closed: tl("已结束"),
    };
    return (
        <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 lg:grid-cols-3">
                <Field label={tl("操作 ID")} value={operationId} onChange={setOperationId} />
                <Field label={tl("通道（预检后不可改）")} value={channel} onChange={setChannel} disabled={flow.phase !== "idle" && flow.phase !== "reserving"} />
                <Field label={tl("证据引用")} value={evidenceRef} onChange={setEvidenceRef} />
            </div>
            <div className="flex flex-wrap items-center gap-2">
                <Badge tone="neutral">{phaseLabels[flow.phase] ?? flow.phase}</Badge>
                <Button
                    disabled={busy || !operationId}
                    onClick={() => {
                        if (flow.tryReserve({ channel }).sent) {
                            rerender();
                            run(() => api.businessOperationReserve({ tenant_id: tenant, operation_id: operationId, channel }));
                        }
                    }}
                >
                    {tl("预留")}
                </Button>
                <Button
                    variant="outline"
                    disabled={busy || !operationId}
                    onClick={() => {
                        flow.lockChannel(channel);
                        rerender();
                        run(() => api.businessOperationPreflight(tenant, operationId));
                    }}
                >
                    {tl("预检")}
                </Button>
                <Button
                    variant="outline"
                    disabled={busy || !operationId}
                    onClick={() => run(() => api.businessOperationDispatch({ tenant_id: tenant, operation_id: operationId, evidence_ref: evidenceRef }))}
                >
                    {tl("派发")}
                </Button>
                <Button
                    variant="outline"
                    disabled={busy || !operationId}
                    onClick={() => {
                        flow.beginManual({ reason: "operator handoff" });
                        rerender();
                        run(() => api.businessOperationManual({ tenant_id: tenant, operation_id: operationId }));
                    }}
                >
                    {tl("人工交接")}
                </Button>
                <Button
                    variant="outline"
                    disabled={busy || !operationId}
                    onClick={() => run(() => api.businessOperationReconcile({ tenant_id: tenant, operation_id: operationId, evidence_ref: evidenceRef }))}
                >
                    {tl("对账")}
                </Button>
            </div>
            <div className="flex flex-wrap items-end gap-3 rounded-xl border border-zinc-200/80 p-3 dark:border-zinc-800">
                <label className="flex flex-col gap-1 text-xs text-zinc-500 dark:text-zinc-400">
                    {tl("结果登记")}
                    <select
                        className="rounded-lg border border-zinc-200/80 bg-white px-3 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200"
                        value={outcome}
                        onChange={(e) => setOutcome(e.target.value)}
                    >
                        <option value="sent">{tl("已发送")}</option>
                        <option value="unknown">{tl("结果不明")}</option>
                        <option value="confirmed_not_sent">{tl("确认未发送")}</option>
                    </select>
                </label>
                <Button
                    variant="outline"
                    disabled={busy}
                    onClick={() => {
                        setErr("");
                        try {
                            flow.recordOutcome({
                                status: outcome as "sent" | "unknown" | "confirmed_not_sent",
                                evidence_ref: evidenceRef || undefined,
                            });
                            if (outcome === "sent") run(() => api.businessOperationGet(tenant, operationId));
                        } catch (e) {
                            setErr((e as Error).message);
                        }
                        rerender();
                    }}
                >
                    {tl("登记结果")}
                </Button>
                {flow.phase === "reattempt_ready" && flow.requiresNewG2 && (
                    <Button
                        variant="outline"
                        disabled={busy || !evidenceRef}
                        onClick={() => {
                            flow.acknowledgeNewG2({ approvalRef: evidenceRef });
                            rerender();
                        }}
                    >
                        {tl("确认新 G2 后才可重发")}
                    </Button>
                )}
                <span className="text-xs text-zinc-400">
                    {flow.canResend() ? tl("允许重发") : tl("重发不可用")}
                </span>
            </div>
            {err && <p className="text-xs text-red-600 dark:text-red-400">{err}</p>}
            <ResultView res={res} />
        </div>
    );
}

function LedgerSection({ tenant }: { tenant: string }) {
    const [amount, setAmount] = useState("0");
    const [ref, setRef] = useState("");
    const call = useCall();
    const body = () => ({ tenant_id: tenant, amount: Number(amount) || 0, ref: ref || undefined });
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-end gap-3">
                <Field label={tl("金额")} value={amount} onChange={setAmount} />
                <Field label={tl("引用")} value={ref} onChange={setRef} />
                <Button disabled={call.busy} onClick={() => call.run(() => api.businessLedgerAvailable(tenant))}>{tl("可用额度")}</Button>
                <Button variant="outline" disabled={call.busy} onClick={() => call.run(() => api.businessLedgerReserve(body()))}>{tl("预留")}</Button>
                <Button variant="outline" disabled={call.busy} onClick={() => call.run(() => api.businessLedgerSettle(body()))}>{tl("结算")}</Button>
                <Button variant="outline" disabled={call.busy} onClick={() => call.run(() => api.businessLedgerRelease(body()))}>{tl("释放")}</Button>
                <Button variant="outline" disabled={call.busy} onClick={() => call.run(() => api.businessLedgerPaymentFact(body()))}>{tl("到账记录")}</Button>
            </div>
            {call.err && <p className="text-xs text-red-600 dark:text-red-400">{call.err}</p>}
            <ResultView res={call.res} />
        </div>
    );
}

function ReportSection({ tenant }: { tenant: string }) {
    const [reportId, setReportId] = useState("");
    const call = useCall();
    const res = call.res as { entries?: LedgerEntry[]; revenue?: number; direct_cost?: number; labor_contribution?: number; minutes_exact?: number; minutes_lower_bound?: number } | null;
    const totals = res && typeof res.revenue === "number" ? splitReportTotals({
        revenue: res.revenue,
        direct_cost: typeof res.direct_cost === "number" ? res.direct_cost : 0,
        labor_contribution: typeof res.labor_contribution === "number" ? res.labor_contribution : 0,
        minutes_exact: typeof res.minutes_exact === "number" ? res.minutes_exact : 0,
        minutes_lower_bound: typeof res.minutes_lower_bound === "number" ? res.minutes_lower_bound : 0,
    }) : null;
    const labor = Array.isArray(res?.entries) ? laborHourlyRanking(res.entries as never) : [];
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-end gap-3">
                <Field label={tl("报表 ID")} value={reportId} onChange={setReportId} />
                <Button disabled={call.busy || !reportId} onClick={() => call.run(() => api.businessReport(tenant, reportId))}>
                    {call.busy ? <Loader2 size={14} className="animate-spin" /> : <RefreshCw size={14} />} {tl("加载报表")}
                </Button>
            </div>
            {call.err && <p className="text-xs text-red-600 dark:text-red-400">{call.err}</p>}
            {totals && (
                <div className="grid grid-cols-3 gap-3 text-sm">
                    <Card className="p-3">
                        <p className="text-xs text-zinc-500">{tl("现金利润")}</p>
                        <p className="font-medium text-zinc-800 dark:text-zinc-200">{totals.cash_profit}</p>
                    </Card>
                    <Card className="p-3">
                        <p className="text-xs text-zinc-500">{tl("经济贡献（含人力）")}</p>
                        <p className="font-medium text-zinc-800 dark:text-zinc-200">{totals.economic_contribution}</p>
                    </Card>
                    <Card className="p-3">
                        <p className="text-xs text-zinc-500">{tl("工时完整度")}</p>
                        <p className="font-medium text-zinc-800 dark:text-zinc-200">
                            {totals.time_completeness === "complete" ? tl("完整（精确工时）") : totals.time_completeness === "partial" ? tl("部分（下界估计）") : tl("缺失")}
                        </p>
                    </Card>
                </div>
            )}
            {labor.length > 0 && (
                <p className="text-xs text-zinc-500 dark:text-zinc-400">
                    {tl("仅精确工时折算时薪；估计值与下界不产生精确时薪排名。")}
                </p>
            )}
            <ResultView res={call.res} />
        </div>
    );
}

export default function CommercialPanel() {
    const [tenant, setTenant] = useState("default");
    const [section, setSection] = useState<Section>("policy");
    return (
        <Card className="space-y-4 p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex flex-wrap items-center gap-1">
                    {SECTIONS.map(([id, label, Icon]) => (
                        <button
                            key={id}
                            aria-pressed={section === id}
                            onClick={() => setSection(id)}
                            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                                section === id
                                    ? "bg-indigo-600 text-white dark:bg-indigo-500"
                                    : "text-zinc-500 hover:bg-zinc-100 dark:text-zinc-400 dark:hover:bg-zinc-800"
                            }`}
                        >
                            <Icon size={13} /> {tl(label)}
                        </button>
                    ))}
                </div>
                <div className="w-40">
                    <Field label={tl("租户 ID")} value={tenant} onChange={setTenant} />
                </div>
            </div>
            {section === "policy" && <PolicySection tenant={tenant} />}
            {section === "ev" && <EVSection />}
            {section === "gates" && <GatesSection tenant={tenant} />}
            {section === "operations" && <OperationsSection tenant={tenant} />}
            {section === "ledger" && <LedgerSection tenant={tenant} />}
            {section === "report" && <ReportSection tenant={tenant} />}
        </Card>
    );
}
