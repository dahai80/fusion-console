import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api";
import { Button, Input } from "../components/ui";
import { copyText } from "../agents/parts";
import { tl } from "../i18n";
import { createTeamReadGuard } from "./operations";
import { SALES_CAPABILITIES, type SalesCapability, type SalesReplyDraft, type SalesThread } from "../sales/sales";

// Sales Copilot operator panel: thread, reply drafts, quote revisions. The
// panel makes NO Freelancer writes — Mark Sent is an operator attestation,
// never an upstream receipt. Every mutation shows the server error verbatim
// (fail visible); no optimistic success.

const capabilities = SALES_CAPABILITIES;

type CopilotLead = {
    canonical_id: string;
    quote?: { pitch?: string | null; revision_id?: number | null; currency?: string | null } | null;
    analysis?: { quote_suggestion?: { pitch?: string | null } | null } | null;
};

function draftSendable(d: SalesReplyDraft, lead: CopilotLead): boolean {
    if (d.requires_requote || d.stale || d.sent_at) return false;
    // Mirror the daemon's send guard: a draft generated against an older
    // quote revision is unsendable until re-drafted on the current one.
    if (d.quote_revision_id != null && lead.quote?.revision_id != null && d.quote_revision_id !== lead.quote.revision_id) return false;
    return true;
}

function leadCurrency(lead: CopilotLead): string {
    return lead.quote?.currency || "USD";
}

export default function SalesCopilotPanel({ lead, enabled, onPitchRefined }: { lead: CopilotLead; enabled: boolean; onPitchRefined?: () => void }) {
    const [capability, setCapability] = useState<SalesCapability>("negotiation");
    const [thread, setThread] = useState<SalesThread | null>(null);
    const [threadError, setThreadError] = useState("");
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState("");
    const [notice, setNotice] = useState("");
    const [editBodies, setEditBodies] = useState<Record<string, string>>({});
    const [requoteOpen, setRequoteOpen] = useState(false);
    const [requoteForm, setRequoteForm] = useState({ amount: "", durationDays: "7", approver: "dahai" });
    const [outcomeForm, setOutcomeForm] = useState<{ outcome: "completed" | "lost" | "no_response"; amount: string; days: string } | null>(null);
    const guard = useRef(createTeamReadGuard());

    useEffect(() => {
        if (!enabled || !lead.canonical_id) return;
        const token = guard.current.begin();
        setThreadError("");
        setThread(null);
        api.getSalesThread(lead.canonical_id).then((res) => {
            if (!guard.current.current(token)) return;
            setThread(res);
        }).catch((cause) => {
            if (!guard.current.current(token)) return;
            setThread(null);
            setThreadError(cause instanceof Error ? cause.message : String(cause));
        });
    }, [lead.canonical_id, enabled]);

    const run = useCallback(async (op: () => Promise<void>) => {
        setBusy(true);
        setError("");
        setNotice("");
        try {
            await op();
        } catch (cause) {
            setError(cause instanceof Error ? cause.message : String(cause));
        } finally {
            setBusy(false);
        }
    }, []);

    const reload = useCallback(async () => {
        const token = guard.current.begin();
        try {
            const res = await api.getSalesThread(lead.canonical_id);
            if (!guard.current.current(token)) return;
            setThread(res);
        } catch (cause) {
            if (!guard.current.current(token)) return;
            setThreadError(cause instanceof Error ? cause.message : String(cause));
        }
    }, [lead.canonical_id]);

    if (!enabled) {
        return <div className="rounded-xl border border-zinc-200/80 bg-zinc-500/5 p-3 text-xs text-zinc-500 dark:border-zinc-800" data-testid="sales-offline">
            {tl("Sales Copilot 需要 domain-factory 集成（当前离线，面板不可用）")}
        </div>;
    }

    const drafts = thread?.drafts || [];
    const current = drafts.find((d) => !d.sent_at) || drafts[0];

    const draftReply = () => run(async () => {
        await api.draftSalesReply({ canonical_id: lead.canonical_id, capability });
        setNotice(tl("回复草稿已生成"));
        await reload();
    });

    const saveEdit = (d: SalesReplyDraft) => run(async () => {
        const body = (editBodies[d.draft_id] ?? d.body).trim();
        if (!body) { setError(tl("回复内容不能为空")); return; }
        await api.updateSalesReply({ canonical_id: lead.canonical_id, draft_id: d.draft_id, body, expected_version: d.version });
        setNotice(tl("草稿已保存（人工编辑）"));
        setEditBodies((prev) => ({ ...prev, [d.draft_id]: "" }));
        await reload();
    });

    const markSent = (d: SalesReplyDraft) => run(async () => {
        await api.markSalesReplySent({ canonical_id: lead.canonical_id, draft_id: d.draft_id, expected_version: d.version });
        setNotice(tl("已标记为已发送（操作员确认，非上游回执）"));
        await reload();
    });

    const refine = () => run(async () => {
        await api.refineSalesPitch({ canonical_id: lead.canonical_id, base_revision_id: lead.quote?.revision_id ?? 0 });
        setNotice(tl("报价 pitch 已用 LLM 重新生成（金额/周期保持不变）"));
        onPitchRefined?.();
    });

    const submitRequote = () => run(async () => {
        if (!current) return;
        const amount = Number(requoteForm.amount);
        const durationDays = Number(requoteForm.durationDays);
        if (!Number.isFinite(amount) || amount <= 0) { setError(tl("Quote amount must be positive")); return; }
        if (!Number.isInteger(durationDays) || durationDays <= 0) { setError(tl("Duration must be a positive integer")); return; }
        if (!requoteForm.approver.trim()) { setError(tl("Approver name is required")); return; }
        await api.reviseSalesQuote({
            canonical_id: lead.canonical_id, kind: "commercial", amount, currency: leadCurrency(lead),
            duration_days: durationDays, pitch: lead.quote?.pitch || "", approved_by: requoteForm.approver.trim(),
            base_revision_id: lead.quote?.revision_id ?? 0,
        });
        await api.updateSalesReply({
            canonical_id: lead.canonical_id, draft_id: current.draft_id,
            requires_requote: false, requote_resolution: "quote-revised:" + requoteForm.approver.trim(),
            expected_version: current.version,
        });
        setRequoteOpen(false);
        setNotice(tl("重新报价完成，requote 标记已清除"));
        await reload();
    });

    const submitOutcome = () => run(async () => {
        if (!outcomeForm) return;
        await api.recordSalesOutcome({
            canonical_id: lead.canonical_id, outcome: outcomeForm.outcome,
            occurred_at: new Date().toISOString(),
            actual_amount: outcomeForm.amount.trim() === "" ? undefined : Number(outcomeForm.amount),
            actual_currency: outcomeForm.amount.trim() === "" ? undefined : leadCurrency(lead),
            actual_duration_days: outcomeForm.days.trim() === "" ? undefined : Number(outcomeForm.days),
            source: "operator",
        });
        setOutcomeForm(null);
        setNotice(tl("结果已记录"));
    });

    return <div className="rounded-xl border border-zinc-200/80 p-3 text-xs dark:border-zinc-800" data-testid="sales-panel">
        <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs font-semibold">{tl("Sales Copilot")}</p>
            <div className="flex items-center gap-2">
                <select value={capability} onChange={(e) => setCapability(e.target.value as SalesCapability)} data-testid="sales-capability"
                    className="rounded-md border border-zinc-300 bg-white px-2 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-900">
                    {capabilities.map((c) => <option key={c} value={c}>{c}</option>)}
                </select>
                <Button variant="outline" disabled={busy} onClick={() => void draftReply()} data-testid="sales-draft-btn">{tl("生成回复草稿")}</Button>
                <Button variant="outline" disabled={busy} onClick={() => void refine()} data-testid="sales-refine-btn">{tl("Refine pitch")}</Button>
            </div>
        </div>
        {(error || threadError) && <p className="mt-2 rounded-md bg-red-500/10 px-2 py-1 text-[11px] text-red-600 dark:text-red-400" data-testid="sales-error">{threadError || error}</p>}
        {notice && <p className="mt-2 rounded-md bg-emerald-500/10 px-2 py-1 text-[11px] text-emerald-600 dark:text-emerald-400">{notice}</p>}

        {threadError === "" && <div className="mt-2 space-y-1" data-testid="sales-thread">
            {(thread?.messages || []).map((m) => (
                <div key={m.id} data-testid={`sales-message-${m.direction}`} className="rounded-md bg-zinc-500/5 px-2 py-1">
                    <span className="font-medium">{m.direction === "inbound" ? tl("客户") : m.direction === "outbound" ? tl("我方") : tl("备注")}</span>
                    <span className="ml-2 whitespace-pre-wrap">{m.body}</span>
                    <button className="ml-2 text-[10px] text-indigo-500 underline" onClick={() => void copyText(m.body)}>{tl("复制")}</button>
                </div>
            ))}
            {(thread?.messages || []).length === 0 && <p className="text-zinc-500">{tl("会话暂无消息")}</p>}
        </div>}

        {current && <div className="mt-3 space-y-2 rounded-lg border border-indigo-200/60 p-2 dark:border-indigo-900/50">
            <div className="flex flex-wrap items-center gap-2">
                <span className="rounded bg-indigo-500/10 px-1.5 py-0.5 text-[10px] text-indigo-600 dark:text-indigo-300" data-testid="sales-draft-playbook">{current.playbook_id}</span>
                <span className="text-[10px] text-zinc-500" data-testid="sales-draft-version">{tl("版本")} {current.version}</span>
                {current.source === "edited" && <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-[10px] text-amber-600 dark:text-amber-400" data-testid="sales-draft-source-edited">{tl("人工编辑")}</span>}
                {current.sent_at && <span className="rounded bg-emerald-500/10 px-1.5 py-0.5 text-[10px] text-emerald-600 dark:text-emerald-400">{tl("已发送")}</span>}
                {current.stale && <span className="rounded bg-zinc-500/10 px-1.5 py-0.5 text-[10px] text-zinc-500">{tl("已过期")}</span>}
            </div>
            <p className="whitespace-pre-wrap">{current.body}</p>
            {!current.sent_at && <>
                <textarea value={editBodies[current.draft_id] ?? current.body} data-testid="sales-edit-box"
                    onChange={(e) => setEditBodies((prev) => ({ ...prev, [current.draft_id]: e.target.value }))}
                    className="min-h-20 w-full rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" />
                <div className="flex flex-wrap gap-2">
                    <Button disabled={busy} onClick={() => void saveEdit(current)} data-testid="sales-edit-save">{tl("保存编辑")}</Button>
                    <Button disabled={busy || !draftSendable(current, lead)} onClick={() => void markSent(current)} data-testid="sales-mark-sent">{tl("标记已发送")}</Button>
                </div>
            </>}
        </div>}

        {current?.requires_requote && <div className="mt-2 rounded-lg border border-amber-200/70 bg-amber-500/5 p-2 dark:border-amber-900/50" data-testid="sales-requote-banner">
            <p className="text-[11px] text-amber-700 dark:text-amber-400">{tl("需要重新报价")}: {current.requote_reason}</p>
            {!requoteOpen && <Button variant="outline" className="mt-1" onClick={() => setRequoteOpen(true)} data-testid="sales-requote-open">{tl("重新报价")}</Button>}
            {requoteOpen && <div className="mt-2 grid gap-2">
                <label className="grid grid-cols-[90px_1fr] items-center gap-2"><span>{tl("金额")}</span>
                    <Input type="number" min="1" step="0.01" value={requoteForm.amount} data-testid="sales-revise-amount"
                        onChange={(e) => setRequoteForm((p) => ({ ...p, amount: e.target.value }))} /></label>
                <label className="grid grid-cols-[90px_1fr] items-center gap-2"><span>{tl("天数")}</span>
                    <Input type="number" min="1" step="1" value={requoteForm.durationDays} data-testid="sales-revise-days"
                        onChange={(e) => setRequoteForm((p) => ({ ...p, durationDays: e.target.value }))} /></label>
                <label className="grid grid-cols-[90px_1fr] items-center gap-2"><span>{tl("审批人")}</span>
                    <Input type="text" value={requoteForm.approver} data-testid="sales-revise-approver"
                        onChange={(e) => setRequoteForm((p) => ({ ...p, approver: e.target.value }))} /></label>
                <Button disabled={busy} onClick={() => void submitRequote()} data-testid="sales-revise-submit">{tl("提交重新报价")}</Button>
            </div>}
        </div>}

        <div className="mt-2 flex flex-wrap items-center gap-2">
            {!outcomeForm && <Button variant="ghost" onClick={() => setOutcomeForm({ outcome: "completed", amount: "", days: "" })} data-testid="sales-outcome-open">{tl("记录结果")}</Button>}
            {outcomeForm && <div className="flex flex-wrap items-center gap-2">
                <select value={outcomeForm.outcome} data-testid="sales-outcome-kind"
                    onChange={(e) => setOutcomeForm((p) => p && { ...p, outcome: e.target.value as typeof p.outcome })}
                    className="rounded-md border border-zinc-300 bg-white px-2 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-900">
                    <option value="completed">completed</option>
                    <option value="lost">lost</option>
                    <option value="no_response">no_response</option>
                </select>
                <Input type="number" step="0.01" placeholder={tl("实际金额")} value={outcomeForm.amount} data-testid="sales-outcome-amount"
                    onChange={(e) => setOutcomeForm((p) => p && { ...p, amount: e.target.value })} className="w-28" />
                <Input type="number" step="1" placeholder={tl("实际天数")} value={outcomeForm.days} data-testid="sales-outcome-days"
                    onChange={(e) => setOutcomeForm((p) => p && { ...p, days: e.target.value })} className="w-24" />
                <Button disabled={busy} onClick={() => void submitOutcome()} data-testid="sales-outcome-submit">{tl("保存")}</Button>
            </div>}
        </div>
    </div>;
}
