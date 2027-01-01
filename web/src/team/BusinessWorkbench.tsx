import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { BriefcaseBusiness, ChevronDown, ChevronRight, ExternalLink, FileText, Loader2, LockKeyhole, RefreshCw, RotateCcw, Settings, XCircle } from "lucide-react";
import { api } from "../api";
import { Badge, Button, Card, Input } from "../components/ui";
import { tl } from "../i18n";
import { BUSINESS_ROLES, BUSINESS_TEAM, businessErrorText, businessRoleState, type BusinessLead, type TeamBusiness } from "./business";
import { createTeamReadGuard } from "./operations";
import { salesPrefillPitch } from "../sales/sales";
import SalesCopilotPanel from "./SalesCopilotPanel";
import SalesLearningPanel from "./SalesLearningPanel";

const roleLabels: Record<string, string> = {
    lead: "Lead",
    scout: "Scout",
    bidder: "Bidder",
    bid: "Bid submitted",
    rejected: "Rejected",
    builder: "Builder",
    acceptor: "Acceptor",
};
const businessGuard = createTeamReadGuard();

type StageFilter = "all" | "scout" | "analyzed" | "quote_drafted" | "rejected" | "bid" | "builder" | "acceptor" | "delivery" | "closed";

const BUILDER_STAGES = ["awarded", "building", "builder_done"];
const ACCEPTOR_STAGES = ["builder_done"];
const DELIVERY_STAGES = ["accepted", "delivery_verification", "delivered"];

function stageStats(leads: BusinessLead[]) {
    return {
        all: leads.filter((l) => l.stage !== "rejected").length,
        scout: leads.filter((l) => l.stage === "scouted" || l.stage === "").length,
        analyzed: leads.filter((l) => l.stage === "analyzed").length,
        quote_drafted: leads.filter((l) => l.stage === "quote_drafted").length,
        rejected: leads.filter((l) => l.stage === "rejected").length,
        bid: leads.filter((l) => l.stage === "bid_submitted").length,
        builder: leads.filter((l) => BUILDER_STAGES.includes(l.stage)).length,
        acceptor: leads.filter((l) => ACCEPTOR_STAGES.includes(l.stage)).length,
        delivery: leads.filter((l) => DELIVERY_STAGES.includes(l.stage)).length,
        closed: leads.filter((l) => l.stage === "closed").length,
    };
}

const postBidStageLabels: Record<string, string> = {
    bid_submitted: "Bid submitted",
    awarded: "Awarded",
    building: "Building",
    builder_done: "Builder done",
    accepted: "Accepted",
    delivery_verification: "Delivery verification",
    delivered: "Delivered",
    closed: "Closed",
};

function stageBadgeLabel(lead: BusinessLead): string | null {
    return postBidStageLabels[lead.stage] || null;
}

function completedCount(leads: BusinessLead[], id: string): number {
    switch (id) {
        case "lead": return leads.length;
        case "scout": return leads.length;
        case "bidder": return leads.filter((l) => !!l.quote).length;
        case "bid": return leads.filter((l) => ["awarded", "building", "builder_done", "accepted", "delivery_verification", "delivered", "closed"].includes(l.stage)).length;
        case "rejected": return leads.filter((l) => l.stage === "rejected").length;
        case "builder": return leads.filter((l) => ["awarded", "building", "builder_done", "accepted", "delivery_verification", "delivered", "closed"].includes(l.stage)).length;
        case "acceptor": return leads.filter((l) => ["accepted", "delivery_verification", "delivered", "closed"].includes(l.stage)).length;
        default: return 0;
    }
}

const stageFilterForRole: Record<string, StageFilter> = {
    lead: "all",
    scout: "scout",
    bidder: "quote_drafted",
    rejected: "rejected",
    builder: "builder",
    acceptor: "acceptor",
    bid: "bid",
    delivery: "delivery",
    closed: "closed",
};

function RoleFlow({ data, activeRole, onSelect }: {
    data: TeamBusiness | null;
    activeRole: string;
    onSelect: (roleId: string) => void;
}) {
    const leads = data?.leads || [];
    // First load in flight: show a placeholder instead of zeros, so a slow
    // read never reads as an empty pipeline.
    const loading = data === null;
    // Global stage counts come from the server (computed over the whole lead
    // set); fall back to page-scoped stats only for older responses.
    const stats = data?.stage_counts && Object.keys(data.stage_counts).length > 0
        ? data.stage_counts as ReturnType<typeof stageStats>
        : stageStats(leads);
    return <div aria-label={tl("Freelancer role flow")} className="grid gap-2 sm:grid-cols-2 xl:grid-cols-7">
        {[...BUSINESS_ROLES, "rejected" as const].map((id, index) => {
            const role = data?.roles.find((item) => item.id === id);
            const filter = stageFilterForRole[id];
            const pending = stats[filter];
            const done = completedCount(leads, id);
            const isActive = activeRole === id;
            const recorded = role?.status === "recorded";
            return <Card
                key={id}
                data-role-id={id}
                role="button"
                tabIndex={0}
                aria-pressed={isActive}
                onClick={() => onSelect(id)}
                onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onSelect(id); } }}
                className={`relative min-w-0 cursor-pointer p-3 transition-colors ${isActive
                    ? "border-indigo-600! bg-indigo-600! text-white! hover:bg-indigo-600! dark:border-indigo-500! dark:bg-indigo-500! dark:hover:bg-indigo-500!"
                    : "hover:border-zinc-300 dark:hover:border-zinc-700"}`}
            >
                <div className="flex items-center gap-2">
                    <span className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-lg text-xs ${isActive ? "bg-white/20 text-white" : recorded ? "bg-indigo-500/10 text-indigo-600 dark:text-indigo-400" : "bg-zinc-100 text-zinc-500 dark:bg-zinc-800"}`}>{id === "bid" ? "4.5" : index + 1}</span>
                    <p className="truncate text-sm font-medium">{tl(roleLabels[id])}</p>
                    {role?.human_gate && <LockKeyhole size={14} className={`ml-auto shrink-0 ${isActive ? "text-amber-200" : "text-amber-600 dark:text-amber-400"}`} aria-label={tl("Human gate")} />}
                </div>
                <div className="mt-3 flex items-end justify-between gap-2">
                    <div>
                        <p className="text-2xl font-semibold tabular-nums">{loading ? "—" : pending}</p>
                        <p className={`text-[11px] uppercase tracking-wide ${isActive ? "text-indigo-100" : "text-zinc-400"}`}>{tl("in stage")}</p>
                    </div>
                    <div className="text-right">
                        <p className={`text-sm font-medium tabular-nums ${isActive ? "text-indigo-100" : "text-zinc-600 dark:text-zinc-300"}`}>{loading ? "—" : done}</p>
                        <p className={`text-[11px] uppercase tracking-wide ${isActive ? "text-indigo-100" : "text-zinc-400"}`}>{tl("completed")}</p>
                    </div>
                </div>
                {(id === "builder" || id === "acceptor") && !loading && stats[stageFilterForRole[id]] === 0 && <p className={`mt-2 text-[11px] leading-4 ${isActive ? "text-indigo-100" : "text-zinc-400"}`}>{tl("No leads in execution yet")}</p>}
                {id === "bidder" && role?.human_gate && <p className={`mt-2 text-[11px] leading-4 ${isActive ? "text-amber-200" : "text-amber-600 dark:text-amber-400"}`}>{tl("Human approval required")}</p>}
            </Card>;
        })}
    </div>;
}

function Budget({ lead }: { lead: BusinessLead }) {
    if (!lead.budget) return <span>—</span>;
    const minimum = lead.budget.minimum;
    const maximum = lead.budget.maximum;
    return <span>{minimum ?? "—"}–{maximum ?? "—"} {lead.currency || ""}</span>;
}

export default function BusinessWorkbench({ team }: { team: string }) {
    const [data, setData] = useState<TeamBusiness | null>(null);
    const [retro, setRetro] = useState<{ rows: { canonical_id: string; title: string; category: string; currency: string; quote_amount: number; estimated_cost: number; actual_cost_usd?: number; duration_seconds?: number }[]; categories: { category: string; count: number; quote_currency: string; total_quote: number; avg_estimated_cost: number; avg_actual_cost_usd?: number }[] } | null>(null);
    const [error, setError] = useState("");
    const [selectedID, setSelectedID] = useState("");
    const [checked, setChecked] = useState<Set<string>>(new Set());
    const [busy, setBusy] = useState(false);
    const [notice, setNotice] = useState("");
    const [deliveryNotice, setDeliveryNotice] = useState("");
    const [bidForm, setBidForm] = useState({ amount: "", durationDays: "7", pitch: "", approver: "dahai", cost: "", milestone: "50", feePercent: "10" });
    const [page, setPage] = useState(0);
    const [pageSize, setPageSizeState] = useState(() => {
        const stored = Number(window.localStorage.getItem("fusion-console.businessPageSize"));
        return [10, 20, 50, 100].includes(stored) ? stored : 10;
    });
    const setPageSize = useCallback((size: number) => {
        window.localStorage.setItem("fusion-console.businessPageSize", String(size));
        setPageSizeState(size);
        setPage(0);
    }, []);
    const [activeRole, setActiveRoleState] = useState<string>("lead");
    const setActiveRole = useCallback((role: string) => {
        setActiveRoleState((current) => {
            if (current !== role) setPage(0);
            return role;
        });
    }, []);
    const [reviewAction, setReviewAction] = useState<"reject" | "rework" | null>(null);
    const [reviewReason, setReviewReason] = useState("");
    const [reviewBy, setReviewBy] = useState("");
    const [bidConfirm, setBidConfirm] = useState(false);
    const [bidBidder, setBidBidder] = useState("dahai");
    const [acceptorLight, setAcceptorLight] = useState(false);
    const [builderReworkReason, setBuilderReworkReason] = useState("");
    const [deliveryMessage, setDeliveryMessage] = useState("");
    const [deliveryConfirmed, setDeliveryConfirmed] = useState(false);
    const [closeOutcome, setCloseOutcome] = useState<"employer_accepted" | "manual">("employer_accepted");
    const [closeReason, setCloseReason] = useState("");
    const [historyOpen, setHistoryOpen] = useState(false);
    const [historyData, setHistoryData] = useState<(import("./business").BusinessHistoryResponse & { _lead?: string }) | null>(null);
    const [historyLoading, setHistoryLoading] = useState(false);
    const [historyError, setHistoryError] = useState("");
    const [gates, setGates] = useState<import("./business").BusinessGate[]>([]);
    const [gateBusy, setGateBusy] = useState("");
    const [dispatchResult, setDispatchResult] = useState("");
    const stageFilter = (stageFilterForRole[activeRole] || "all") as StageFilter;
    const loadGates = useCallback(async () => {
        // G1 approval records live in the domain-factory approval store (2026-12-28):
        // the card reads the domain-factory proxy and decides via approval.decide
        // (CAS rowid); the cowork gate pause consumes that decision.
        try {
            const res = await api.businessGatesPending();
            setGates(res.approvals || []);
        } catch (cause) {
            console.warn("domain-factory approvals load failed", cause);
            setGates([]);
        }
    }, []);
    const load = useCallback(async () => {
        const token = businessGuard.begin();
        setError("");
        try {
            const next = await api.teamBusiness(team, { offset: page * pageSize, limit: pageSize, stage: stageFilter });
            if (!businessGuard.current(token)) return;
            setData(next);
            void loadGates();
            api.teamBusinessRetro().then(setRetro).catch((cause) => { console.warn("retro load failed", cause); setRetro(null); });
            setSelectedID((current) => next.leads.some((lead) => lead.canonical_id === current) ? current : next.leads[0]?.canonical_id || "");
            setChecked((prev) => {
                const ids = new Set(next.leads.map((lead) => lead.canonical_id));
                const next_checked = new Set<string>();
                prev.forEach((id) => { if (ids.has(id)) next_checked.add(id); });
                return next_checked;
            });
        } catch (cause) {
            if (!businessGuard.current(token)) return;
            setData(null);
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        }
    }, [team, page, pageSize, stageFilter, loadGates]);
    const decideGate = useCallback(async (approvalID: string, approve: boolean) => {
        setGateBusy(approvalID);
        try {
            await api.decideBusinessGate(Number(approvalID), approve ? "approve" : "reject");
            setNotice(approve ? tl("G1 gate approved") : tl("G1 gate denied"));
            await Promise.all([load(), loadGates()]);
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setGateBusy("");
        }
    }, [load, loadGates]);
    const [filtersOpen, setFiltersOpen] = useState(false);
    const [minBudget, setMinBudget] = useState("");
    const [filtersSaving, setFiltersSaving] = useState(false);
    const openFilters = useCallback(async () => {
        setFiltersOpen(true);
        setMinBudget("");
        try {
            const filters = await api.teamBusinessFiltersGet(team);
            setMinBudget(filters.min_budget_max != null ? String(filters.min_budget_max) : "");
        } catch (cause) {
            console.warn("filters load failed", cause);
        }
    }, [team]);
    const saveFilters = useCallback(async () => {
        const trimmed = minBudget.trim();
        const parsed = trimmed === "" ? null : Number(trimmed);
        if (parsed != null && (!Number.isFinite(parsed) || parsed <= 0)) {
            setError(tl("Minimum budget must be a positive USD amount"));
            return;
        }
        setFiltersSaving(true);
        try {
            await api.teamBusinessFiltersSet(team, parsed);
            setFiltersOpen(false);
            setError("");
            setNotice(parsed != null
                ? `${tl("Lead filter saved")}: ${tl("budget ceiling")} >= ${parsed} USD`
                : tl("Lead filter cleared"));
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setFiltersSaving(false);
        }
    }, [team, minBudget, load]);

    useEffect(() => {
        // Reset page on team change only; resetting inside an effect that
        // also depends on load() would undo the page increment on every
        // page change (load depends on page).
        setPage(0);
    }, [team]);

    // Stale-while-revalidate: a team switch clears everything, but a stage
    // or page refetch keeps the previous rows on screen until the new read
    // lands — clearing here flashed an empty queue on every card click.
    const resetTeamRef = useRef("");
    useEffect(() => {
        if (resetTeamRef.current !== team) {
            resetTeamRef.current = team;
            setData(null);
            setError("");
            setSelectedID("");
            setChecked(new Set());
            setNotice("");
        }
        if (team !== BUSINESS_TEAM) return () => businessGuard.invalidate();
        void load();
        return () => businessGuard.invalidate();
    }, [team, load]);

    const toggleChecked = useCallback((id: string) => {
        setChecked((prev) => {
            const next = new Set(prev);
            if (next.has(id)) next.delete(id); else next.add(id);
            return next;
        });
    }, []);

    const runAnalyst = useCallback(async () => {
        if (busy || checked.size === 0) return;
        setBusy(true);
        setNotice("");
        setError("");
        try {
            const resp = await api.teamBusinessAdvance({ team: BUSINESS_TEAM, stage: "analyst", lead_ids: Array.from(checked) });
            const okCount = resp.results.length;
            const missCount = resp.errors.length;
            setNotice(tl("Analysis complete") + `: ${okCount} ${tl("analyzed")}${missCount ? `, ${missCount} ${tl("missing")}` : ""}`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, checked, load]);

    const runBidder = useCallback(async () => {
        if (busy) return;
        const targetCid = selectedID || (checked.size === 1 ? Array.from(checked)[0] : "");
        if (!targetCid) { setError(tl("Select a lead in the detail pane before approving a quote")); return; }
        const amount = Number(bidForm.amount);
        const durationDays = Number(bidForm.durationDays);
        if (!Number.isFinite(amount) || amount <= 0) { setError(tl("Quote amount must be positive")); return; }
        if (!Number.isInteger(durationDays) || durationDays <= 0) { setError(tl("Duration must be a positive integer")); return; }
        if (!bidForm.pitch.trim()) { setError(tl("Pitch is required")); return; }
        if (!bidForm.approver.trim()) { setError(tl("Approver name is required")); return; }
        setBusy(true);
        setNotice("");
        setError("");
        try {
            const resp = await api.teamBusinessAdvance({
                team: BUSINESS_TEAM, stage: "bidder", lead_ids: [targetCid],
                approved: true, approved_by: bidForm.approver.trim(),
                amount, duration_days: durationDays, pitch: bidForm.pitch.trim(),
            });
            const okCount = resp.results.length;
            const failCount = resp.errors.length;
            setNotice(tl("Quote drafts written (local only, not submitted)") + `: ${okCount}${failCount ? `, ${failCount} ${tl("failed")}` : ""}`);
            setBidForm((prev) => ({ ...prev, approver: prev.approver }));
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selectedID, checked, bidForm, load]);

    const analyzedChecked = useMemo(() => {
        if (!data) return 0;
        return data.leads.filter((lead) => checked.has(lead.canonical_id) && lead.analysis).length;
    }, [data, checked]);

    const [sortMode, setSortMode] = useState<"stage" | "fit" | "budget">("stage");
    const visibleLeads = useMemo(() => {
        if (!data) return [];
        // The server filters the whole lead set (stage param) and pages over
        // the filtered result; a client-side filter here would only re-filter
        // the returned page and hide staged leads on later pages.
        const leads = data.leads;
        if (sortMode === "fit") {
            return [...leads].sort((a, b) => (b.analysis?.fit_score ?? -1) - (a.analysis?.fit_score ?? -1));
        }
        if (sortMode === "budget") {
            const mid = (lead: (typeof leads)[number]) => {
                const budget = lead.budget;
                if (!budget || budget.minimum == null || budget.maximum == null) return -1;
                return (Number(budget.minimum) + Number(budget.maximum)) / 2;
            };
            return [...leads].sort((a, b) => mid(b) - mid(a));
        }
        return leads;
    }, [data, activeRole, sortMode]);

    const selected = useMemo<BusinessLead | null>(() => {
        return visibleLeads.find((lead) => lead.canonical_id === selectedID) || visibleLeads[0] || null;
    }, [visibleLeads, selectedID]);

    const selectedCid = selected?.canonical_id || "";
    const formalDeliveryVerified = selected?.delivery_facts?.formal_submission_status === "verified" && selected.delivery_facts.verification_status === "verified";
    const deliveryVerificationNeeded = selected?.stage === "delivery_verification" || (selected?.stage === "delivered" && !formalDeliveryVerified);
    useEffect(() => {
        setHistoryData(null);
        setHistoryError("");
        setHistoryOpen(false);
        setReviewAction(null);
        setReviewReason("");
        setBidConfirm(false);
        setBuilderReworkReason("");
        setDeliveryMessage("");
        setDeliveryConfirmed(false);
        setDeliveryNotice("");
        setCloseReason("");
        setCloseOutcome("employer_accepted");
    }, [selectedCid, activeRole, team]);

    useEffect(() => {
        setCloseOutcome(formalDeliveryVerified ? "employer_accepted" : "manual");
    }, [selectedCid, formalDeliveryVerified]);

    const refreshQueue = useCallback(async () => {
        if (busy) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessBidQueueRefresh(BUSINESS_TEAM);
            setNotice(`${tl("Queue check finished")}: ${resp.checked} ${tl("checked")}, ${resp.quotes_drafted} ${tl("quotes drafted")}, ${resp.rejected.length} ${tl("closed leads removed")}${resp.errors?.length ? `, ${resp.errors.length} ${tl("errors")}` : ""}`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, load]);

    const runReview = useCallback(async (action: "reject" | "rework") => {
        const target = selected?.canonical_id;
        if (busy || !target || !reviewReason.trim() || !reviewBy.trim()) return;
        setBusy(true);
        setError("");
        setNotice("");
        let succeeded = false;
        try {
            if (action === "reject") {
                const resp = await api.teamBusinessReject({ team: BUSINESS_TEAM, lead_ids: [target], reason: reviewReason.trim(), rejected_by: reviewBy.trim() });
                const row = resp.results.find((r) => r.canonical_id === target);
                if (row?.status === "rejected" || row?.status === "already_rejected") {
                    setNotice(tl("Lead rejected (terminal)"));
                    succeeded = true;
                } else {
                    setError(`${tl("Review action not applied")}: ${row?.status || "unknown"}${row?.detail ? ` (${row.detail})` : ""}`);
                }
            } else {
                await api.teamBusinessRework({ team: BUSINESS_TEAM, lead_id: target, reason: reviewReason.trim(), reworked_by: reviewBy.trim() });
                setNotice(tl("Lead sent back for rework"));
                succeeded = true;
            }
            if (succeeded) {
                setReviewAction(null);
                setReviewReason("");
                setHistoryData(null);
                await load();
            }
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, reviewReason, reviewBy, load]);

    const fetchHistory = useCallback(async () => {
        const target = selected?.canonical_id;
        if (!target || historyLoading) return;
        setHistoryLoading(true);
        setHistoryError("");
        try {
            const data = await api.teamBusinessHistory(BUSINESS_TEAM, target);
            setHistoryData((prev) => {
                if (prev && prev._lead !== target && prev._lead === selectedCid) return prev;
                return { ...data, _lead: target };
            });
        } catch (cause) {
            setHistoryData(null);
            setHistoryError(cause instanceof Error ? cause.message : String(cause));
        } finally {
            setHistoryLoading(false);
        }
    }, [selected, historyLoading, selectedCid]);

    const suggestedAmount = selected?.analysis?.quote_suggestion?.amount;
    const suggestedDays = selected?.analysis?.quote_suggestion?.duration_days;
    const suggestedPitch = selected?.analysis?.quote_suggestion?.pitch;
    const suggestedCost = selected?.analysis?.quote_suggestion?.estimated_cost;

    const submitBid = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target || !bidConfirm) return;
        const amount = Number(bidForm.amount);
        const durationDays = Number(bidForm.durationDays);
        if (!Number.isFinite(amount) || amount <= 0) { setError(tl("Quote amount must be positive")); return; }
        if (!Number.isInteger(durationDays) || durationDays <= 0) { setError(tl("Duration must be a positive integer")); return; }
        if (!bidForm.pitch.trim()) { setError(tl("Pitch is required")); return; }
        if (!bidBidder.trim()) { setError(tl("Approver name is required")); return; }
        const cost = bidForm.cost.trim() === "" ? Number.NaN : Number(bidForm.cost);
        if (!Number.isFinite(cost) || cost < 0) { setError(tl("Estimated cost must be a non-negative number")); return; }
        const milestone = Number(bidForm.milestone);
        if (!Number.isInteger(milestone) || milestone < 0 || milestone > 100) { setError(tl("Milestone percentage must be an integer between 0 and 100")); return; }
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessBid({ canonical_id: target, approved: true, approved_by: bidBidder.trim(), amount, duration_days: durationDays, pitch: bidForm.pitch.trim(), estimated_cost: cost, milestone_percentage: milestone });
            setNotice(tl("Bid submitted to Freelancer") + ` (#${resp.bid_id}, ${resp.status})`);
            await load();
        } catch (cause) {
            const message = cause instanceof Error ? cause.message : String(cause);
            setError(businessErrorText(message));
            // The server auto-rejected the lead (project gone or closed
            // upstream); refresh so it leaves the bidder queue immediately.
            if (message.includes("moved to rejected")) await load();
        } finally {
            setBusy(false);
        }
    }, [busy, selected, bidConfirm, bidForm, bidBidder, load]);

    const checkAward = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessAwardCheck(target);
            setNotice(resp.stage === "awarded" ? tl("Project awarded") : tl("Award status checked") + `: ${resp.bid_status}`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, load]);

    const dispatchRing = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        setBusy(true);
        setError("");
        setNotice("");
        setDispatchResult("");
        try {
            const res = await api.teamBusinessLeadDispatch(target);
            setDispatchResult(tl("Ring run dispatched") + `: ${res.project_id} (${res.job_id})`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, load]);

    const runBuilder = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessBuilderRun(target);
            setNotice(tl("Builder run finished") + `: ${resp.status} (${resp.version})`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, load]);

    const runBuilderRework = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target || !builderReworkReason.trim()) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            await api.teamBusinessBuilderRework({ canonical_id: target, reason: builderReworkReason.trim() });
            setNotice(tl("Builder rework started"));
            setBuilderReworkReason("");
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, builderReworkReason, load]);

    const runAcceptor = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessAcceptorRun({ canonical_id: target, light: acceptorLight });
            const auditNote = resp.audit ? ` (${tl("Independent audit")}: ${resp.audit.verdict}${resp.audit.findings?.length ? ` — ${resp.audit.findings[0]}` : ""})` : "";
            setNotice(resp.stage === "accepted" ? tl("Acceptor passed") + auditNote : tl("Acceptor failed") + `: ${resp.status}${auditNote}`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, acceptorLight, load]);

    const runAudit = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessAuditRun({ canonical_id: target });
            if (resp.notice) setNotice(resp.notice);
            else setNotice(tl("Independent audit") + `: ${resp.audit.verdict}${resp.audit.findings?.length ? ` — ${resp.audit.findings[0]}` : ""}`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, load]);

    const buildPackage = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        setBusy(true);
        setError("");
        setNotice("");
        try {
            const resp = await api.teamBusinessDeliveryBuild(target);
            setNotice(tl("Delivery package built") + ` (${resp.version})`);
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, load]);

    const confirmDelivery = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target || !deliveryConfirmed || !deliveryMessage.trim()) return;
        setBusy(true);
        setError("");
        setNotice("");
        setDeliveryNotice("");
        try {
            const resp = await api.teamBusinessDeliveryConfirm({ canonical_id: target, confirmed: true, message: deliveryMessage.trim() });
            setDeliveryNotice(tl("Notification sent; formal delivery requires verification"));
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, deliveryConfirmed, deliveryMessage, load]);

    const closeLead = useCallback(async () => {
        const target = selected?.canonical_id;
        if (busy || !target) return;
        if (closeOutcome === "manual" && !closeReason.trim()) { setError(tl("Close reason is required for a manual close")); return; }
        setBusy(true);
        setError("");
        setNotice("");
        try {
            await api.teamBusinessClose({ canonical_id: target, outcome: closeOutcome, reason: closeReason.trim() || undefined });
            setNotice(closeOutcome === "manual" ? tl("Closed as local disposition only") : tl("Project closed"));
            await load();
        } catch (cause) {
            setError(businessErrorText(cause instanceof Error ? cause.message : String(cause)));
        } finally {
            setBusy(false);
        }
    }, [busy, selected, closeOutcome, closeReason, load]);
    useEffect(() => {
        if (!selectedCid) return;
        setBidForm((prev) => ({
            amount: suggestedAmount != null ? String(suggestedAmount) : "",
            durationDays: suggestedDays != null ? String(suggestedDays) : "7",
            // G1 prefill contract: the daemon's sales quote revision pitch wins
            // over the legacy analysis.quote_suggestion.pitch.
            pitch: salesPrefillPitch(selected) || suggestedPitch || "",
            approver: prev.approver,
            cost: suggestedCost != null && Number.isFinite(Number(suggestedCost)) ? String(suggestedCost) : "",
            milestone: prev.milestone || "50",
            feePercent: prev.feePercent || "10",
        }));
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [selectedCid, suggestedAmount, suggestedDays, suggestedPitch, suggestedCost]);

    if (team !== BUSINESS_TEAM) return null;
    const stateLabel = data?.source === "partial" ? "Partial evidence" : data?.source === "empty" ? "No evidence" : data?.source === "offline" ? "Offline" : "Read-only evidence";
    return <section className="space-y-4" aria-label={tl("Freelancer business workbench")}>
        <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
                <h3 className="flex items-center gap-2 text-base font-semibold"><BriefcaseBusiness size={18} />{tl("Freelancer business workbench")}</h3>
                <p className="mt-1 max-w-3xl text-xs leading-5 text-zinc-500">{tl("Local Scout evidence only. Intake does not prove analysis, quoting, bidding, building, acceptance, revenue, or delivery.")}</p>
            </div>
            <span className="flex items-center gap-2">
                <Button variant="ghost" onClick={() => void openFilters()} data-testid="lead-filters"><Settings size={14} />{tl("Lead filters")}</Button>
                <Button variant="ghost" onClick={() => void load()} data-testid="refresh-queue"><RefreshCw size={14} />{tl("Refresh")}</Button>
            </span>
        </div>
        {filtersOpen && <div className="fixed inset-0 z-50 flex items-center justify-center bg-zinc-950/40 p-4" onClick={() => setFiltersOpen(false)}>
            <div className="w-full max-w-sm rounded-2xl border border-zinc-200/80 bg-white p-4 shadow-xl shadow-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-900" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label={tl("Lead filters")}>
                <h3 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{tl("Lead filters")}</h3>
                <p className="mt-1.5 text-xs text-zinc-500 dark:text-zinc-400">{tl("Hide leads whose budget ceiling is below this USD amount. Leads without a USD budget are always shown. Filtering is view-only; nothing is rejected on Freelancer.")}</p>
                <label className="mt-3 block text-xs text-zinc-500 dark:text-zinc-400">{tl("Minimum budget ceiling (USD)")}</label>
                <Input
                    className="mt-1"
                    type="number"
                    min="0"
                    step="1"
                    placeholder={tl("e.g. 300; empty = no filter")}
                    value={minBudget}
                    autoFocus
                    onChange={(e) => setMinBudget(e.target.value)}
                    data-testid="min-budget-input"
                />
                <div className="mt-4 flex justify-end gap-2">
                    <Button variant="ghost" onClick={() => { setMinBudget(""); void saveFilters(); }} disabled={filtersSaving} data-testid="clear-filters">{tl("Clear")}</Button>
                    <Button variant="outline" onClick={() => setFiltersOpen(false)}>{tl("取消")}</Button>
                    <Button onClick={() => void saveFilters()} disabled={filtersSaving} data-testid="save-filters">{tl("保存")}</Button>
                </div>
            </div>
        </div>}
        <div className="flex flex-wrap items-center gap-2">
            <Badge tone={error || data?.source === "partial" ? "warn" : "neutral"}>{tl(stateLabel)}</Badge>
            <span className="text-xs text-zinc-400">{data ? `${data.returned}/${data.total} ${tl("business leads")}` : tl("Loading business evidence…")}</span>
            {data?.updated_at && <span className="text-xs text-zinc-400">{tl("Evidence updated")}: {new Date(data.updated_at).toLocaleString()}</span>}
        </div>
        {error && <Card className="p-4 text-sm text-red-600 dark:text-red-400">{error}</Card>}
        {notice && <Card className="p-4 text-sm text-emerald-700 dark:text-emerald-400">{notice}</Card>}
        {data?.ring_health?.state === "failing" && (
            <Card className="p-4 text-sm text-red-600 dark:text-red-400" data-testid="ring-health-banner">
                {tl("The business ring (factory_ring) has failed {0} consecutive runs. Inspect the cowork run history before trusting the counts below.", data.ring_health.consecutive_failures)}
                {data.ring_health.last_error && <span className="mt-1 block text-xs text-red-500 dark:text-red-300">{data.ring_health.last_error}</span>}
            </Card>
        )}
        {data?.source === "offline" && !error && <Card className="p-4 text-sm text-amber-600 dark:text-amber-400">{tl("Scout evidence is unavailable. No business results are being substituted.")}</Card>}
        {(data?.hidden_by_filter ?? 0) > 0 && <Card className="p-4 text-sm text-amber-600 dark:text-amber-400" data-testid="filter-hidden-note">{tl("{0} lead(s) are hidden by the operator budget filter; the counts above cover the filtered view only.", data?.hidden_by_filter)}</Card>}
        {(data?.warnings || []).map((warning, index) => <p key={index} className="text-xs text-amber-600 dark:text-amber-400">{warning}</p>)}
        <RoleFlow data={data} activeRole={activeRole} onSelect={setActiveRole} />
        <div className="grid gap-4 xl:grid-cols-[minmax(220px,1fr)_minmax(300px,1.6fr)]" data-business-layout="two-column">
            <Card data-business-column="queue" className="min-w-0 p-4">
                <div className="flex items-start justify-between gap-2">
                    <div>
                        <h4 className="text-sm font-medium">{tl("Business lead queue")}</h4>
                        <p className="mt-1 text-xs text-zinc-400">{tl(roleLabels[activeRole] || "Business leads")} · {data?.stage_total ?? visibleLeads.length}</p>
                    </div>
                    {activeRole !== "lead" && <Button variant="ghost" onClick={() => setActiveRole("lead")} data-testid="clear-filter">{tl("Clear filter")}</Button>}
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                    <Button variant="ghost" onClick={() => void runAnalyst()} disabled={busy || checked.size === 0} data-testid="advance-analyst">
                        {tl("Run Analyst")} ({checked.size})
                    </Button>
                    <Button variant="ghost" onClick={() => void refreshQueue()} disabled={busy} data-testid="refresh-queue">
                        {tl("Filter closed projects")}
                    </Button>
                    <span className="ml-auto flex items-center gap-1 text-xs text-zinc-400" data-testid="lead-sort">
                        <span>{tl("Sort")}</span>
                        <Button variant={sortMode === "stage" ? "outline" : "ghost"} className="h-7 px-2 text-xs" onClick={() => setSortMode("stage")} data-testid="lead-sort-stage">{tl("Default")}</Button>
                        <Button variant={sortMode === "fit" ? "outline" : "ghost"} className="h-7 px-2 text-xs" onClick={() => setSortMode("fit")} data-testid="lead-sort-fit">{tl("Fit score")}</Button>
                        <Button variant={sortMode === "budget" ? "outline" : "ghost"} className="h-7 px-2 text-xs" onClick={() => setSortMode("budget")} data-testid="lead-sort-budget">{tl("Budget")}</Button>
                    </span>
                </div>
                <div className="mt-3 space-y-2" data-business-queue="filtered">
                    {visibleLeads.map((lead) => {
                        const isSelected = selected?.canonical_id === lead.canonical_id;
                        const isChecked = checked.has(lead.canonical_id);
                        const fitTier = lead.analysis?.fit_tier;
                        const hasQuote = !!lead.quote;
                        const score = lead.analysis?.fit_score;
                        const fitBand = score == null ? "none" : score < 4 ? "low" : score <= 6 ? "mid" : "high";
                        // The gate follows the approval row, not the stage: ring
                        // dispatches park at G1 BEFORE the quote is drafted (stage
                        // still ""), so gating the buttons on quote_drafted hid
                        // every pending gate from the operator.
                        const leadGate = gates.find((gate) => gate.lead?.canonical_id === lead.canonical_id && !gate.decided_at);
                                                const bandClass = fitBand === "low" ? "bg-zinc-100 border-zinc-200 dark:bg-zinc-800/70 dark:border-zinc-700"
                            : fitBand === "mid" ? "bg-amber-50 border-amber-200 dark:bg-amber-950/40 dark:border-amber-900"
                            : fitBand === "high" ? "bg-emerald-50 border-emerald-200 dark:bg-emerald-950/40 dark:border-emerald-900"
                            : "border-zinc-200/70 dark:border-zinc-800";
                        return <div key={lead.canonical_id} data-lead-id={lead.canonical_id} data-fit-band={fitBand} data-selected={isSelected} className={`relative overflow-hidden rounded-xl border p-3 transition-colors ${bandClass} ${isSelected ? "border-indigo-400 ring-2 ring-indigo-200 dark:border-indigo-500 dark:ring-indigo-950" : ""}`}>
                            {isSelected && <span aria-hidden="true" data-lead-selection-indicator className="absolute inset-y-0 left-0 w-[3px] bg-indigo-600 dark:bg-indigo-400" />}
                            <div className="flex items-start gap-2">
                                <input
                                    type="checkbox"
                                    checked={isChecked}
                                    onChange={() => toggleChecked(lead.canonical_id)}
                                    aria-label={tl("Select lead")}
                                    data-lead-checkbox={lead.canonical_id}
                                    className="mt-1 h-4 w-4 accent-indigo-600"
                                />
                                <button type="button" aria-pressed={isSelected} onClick={() => setSelectedID(lead.canonical_id)} className="min-w-0 flex-1 rounded-md text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-500">
                                    <span className="block break-words text-sm font-medium">{lead.title || tl("Untitled requirement")}</span>
                                    <span className="mt-1 block break-all font-mono text-xs text-zinc-400">{lead.canonical_id}</span>
                                    <span className="mt-2 flex flex-wrap items-center gap-2 text-xs text-zinc-500">
                                        <Badge tone="neutral"><span data-lead-platform>{lead.platform || tl("Unknown platform")}</span></Badge>
                                        <Badge tone={hasQuote ? "ok" : fitTier ? "neutral" : "neutral"}>
                                            {stageBadgeLabel(lead) ? tl(stageBadgeLabel(lead)!) : hasQuote ? tl("Quote drafted") : fitTier ? tl("Analyzed") : tl("Scouted")}
                                        </Badge>
                                        {fitTier && <span className="text-xs">{fitTier} ({lead.analysis?.fit_score ?? "—"})</span>}
                                        <span className="ml-auto"><Budget lead={lead} /></span>
                                    </span>
                                </button>
                            </div>
                            {leadGate && <div className="mt-2 flex flex-wrap items-center gap-2 border-t border-zinc-200/70 pt-2 dark:border-zinc-800" data-testid={`lead-gate-${leadGate.id}`}>
                                <span className="text-xs text-amber-600 dark:text-amber-400">{tl("G1 approval: awaiting your decision")}</span>
                                <span className="flex-1" />
                                <Button variant="outline" className="h-7 px-2 text-xs" disabled={gateBusy === String(leadGate.id)} onClick={() => void decideGate(String(leadGate.id), false)} data-testid={`gate-deny-${leadGate.id}`}>{tl("拒绝")}</Button>
                                <Button className="h-7 px-2 text-xs" disabled={gateBusy === String(leadGate.id)} onClick={() => void decideGate(String(leadGate.id), true)} data-testid={`gate-approve-${leadGate.id}`}>{tl("批准")}</Button>
                            </div>}
                        </div>;
                    })}
                    {visibleLeads.length === 0 && <div className="rounded-xl border border-dashed border-zinc-200 p-4 text-center text-sm text-zinc-500 dark:border-zinc-800">{tl("No leads in this stage")}</div>}
                </div>
            </Card>
            <Card data-business-column="detail" className="min-w-0 p-4">
                <h4 className="text-sm font-medium">{tl("Requirement detail")}</h4>
                {selected ? <div className="mt-4 space-y-4">
                    <div>
                        <h5 className="break-words text-base font-medium">{selected.title || tl("Untitled requirement")}</h5>
                        <p className="mt-1 break-all font-mono text-xs text-zinc-400">{selected.canonical_id}</p>
                        <p className="mt-2 text-xs text-zinc-500">{tl("Official platform")}: <span className="font-medium text-zinc-700 dark:text-zinc-300" data-detail-platform>{selected.platform || tl("Unknown platform")}</span></p>
                        {selected.url && <a href={selected.url} target="_blank" rel="noreferrer" className="mt-2 inline-flex items-center gap-1 text-xs text-indigo-600 hover:underline dark:text-indigo-400">{`${tl("Open official project")} · ${selected.platform || tl("Unknown platform")}`}<ExternalLink size={12} /></a>}
                    </div>
                    <div className="rounded-xl border border-zinc-200/70 bg-white p-3 dark:border-zinc-800 dark:bg-zinc-950/40" data-testid="ring-dispatch">
                        <p className="text-xs font-medium text-zinc-700 dark:text-zinc-300">{tl("Business ring")}</p>
                        <p className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">{tl("Bind this lead to a domain-factory project and dispatch one per-project ring run (scout, quote, build, delivery) through cowork.")}</p>
                        <div className="mt-3"><Button onClick={() => void dispatchRing()} disabled={busy} data-testid="ring-dispatch-run">{busy && <Loader2 size={14} className="mr-1 animate-spin" aria-hidden />}{tl("Dispatch ring for this lead")}</Button></div>
                        {dispatchResult && <p className="mt-2 text-xs text-emerald-700 dark:text-emerald-400" data-testid="ring-dispatch-result">{dispatchResult}</p>}
                    </div>
                    <div className="rounded-xl border border-indigo-200/70 bg-indigo-500/5 p-3 dark:border-indigo-900/50 dark:bg-indigo-500/10" data-testid="review-actions">
                        <p className="text-xs font-medium text-indigo-700 dark:text-indigo-300">{tl("Review actions")}</p>
                        <p className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">{tl("Current stage")}: {postBidStageLabels[selected.stage] ? tl(postBidStageLabels[selected.stage]) : selected.stage === "quote_drafted" ? tl("Quote drafted") : selected.stage === "analyzed" ? tl("Analyzed") : selected.stage === "scouted" ? tl("Scouted") : selected.stage === "rejected" ? tl("Rejected (terminal)") : selected.stage}</p>
                        {!reviewAction && <div className="mt-3 flex flex-wrap gap-2">
                            <Button onClick={() => void runBidder()} disabled={busy || selected.stage !== "analyzed" || !selected.analysis} data-testid="review-approve">
                                {tl("Approve and draft quote")}
                            </Button>
                            <Button variant="outline" className="border-rose-200 text-rose-700 hover:bg-rose-50 dark:border-rose-900 dark:text-rose-400 dark:hover:bg-rose-950/30" onClick={() => { setReviewAction("reject"); setReviewBy(bidForm.approver); }} disabled={busy || (selected.stage !== "analyzed" && selected.stage !== "quote_drafted")} data-testid="review-reject">
                                <XCircle size={14} />{tl("Reject")}
                            </Button>
                            <Button variant="outline" className="border-amber-200 text-amber-700 hover:bg-amber-50 dark:border-amber-900 dark:text-amber-400 dark:hover:bg-amber-950/30" onClick={() => { setReviewAction("rework"); setReviewBy(bidForm.approver); }} disabled={busy || selected.stage !== "quote_drafted"} data-testid="review-rework">
                                <RotateCcw size={14} />{tl("Rework")}
                            </Button>
                        </div>}
                        <p className="mt-2 text-xs text-zinc-500 dark:text-zinc-400" data-testid="review-guidance">
                            {selected.stage === "scouted" ? tl("Run Analyst on this lead before drafting a quote.") : selected.stage === "analyzed" ? tl("Approve to create a local quote draft, or reject permanently.") : selected.stage === "quote_drafted" ? tl("Reject permanently, or rework to archive the current analysis and quote.") : selected.stage === "rejected" ? tl("Rejected leads are terminal and cannot be approved or reworked.") : tl("Review actions are available after analysis.")}
                        </p>
                        {reviewAction && <div className="mt-3 rounded-xl border border-rose-200/70 bg-white p-3 dark:border-rose-900/50 dark:bg-zinc-950/40">
                            <p className="text-xs font-medium text-rose-700 dark:text-rose-400">{reviewAction === "reject" ? tl("Confirm reject (terminal)") : tl("Confirm rework")}</p>
                            <div className="mt-2 grid gap-2 text-xs">
                                <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Reason")}</span>
                                    <input type="text" value={reviewReason} onChange={(e) => setReviewReason(e.target.value)} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="review-reason" />
                                </label>
                                <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Approver")}</span>
                                    <input type="text" value={reviewBy} onChange={(e) => setReviewBy(e.target.value)} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="review-by" />
                                </label>
                                <div className="flex gap-2">
                                    <Button variant="ghost" onClick={() => void runReview(reviewAction)} disabled={busy || !reviewReason.trim() || !reviewBy.trim()} data-testid="review-confirm">
                                        {reviewAction === "reject" ? tl("Confirm reject") : tl("Confirm rework")}
                                    </Button>
                                    <Button variant="ghost" onClick={() => setReviewAction(null)}>{tl("Cancel")}</Button>
                                </div>
                            </div>
                        </div>}
                    </div>
                    {deliveryNotice && <div className="rounded-xl border border-amber-200/70 bg-amber-500/5 p-3 text-xs text-amber-700 dark:border-amber-900/50 dark:text-amber-400" data-testid="delivery-notification-result">{deliveryNotice}</div>}
                    {deliveryVerificationNeeded && <div className="rounded-xl border border-amber-200/70 bg-amber-500/5 p-3 dark:border-amber-900/50" data-testid="delivery-verification-badge">
                        <p className="text-xs font-medium text-amber-700 dark:text-amber-400">{selected.delivery_facts?.verification_status === "historical_review_required" ? tl("Historical delivery verification required") : tl("Formal delivery verification required")}</p>
                        <p className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">{tl("A message notification is not proof of formal delivery, employer acceptance, or income. Manual close records only a local operator disposition.")}</p>
                    </div>}
                    {selected.stage === "quote_drafted" && <div className="rounded-xl border border-amber-200/70 bg-amber-500/5 p-3 dark:border-amber-900/50" data-testid="stage-actions">
                        <p className="flex items-center gap-2 text-xs font-medium text-amber-700 dark:text-amber-400"><LockKeyhole size={14} />{tl("Submit bid to Freelancer")}</p>
                        <p className="mt-1 text-xs leading-5 text-amber-700/80 dark:text-amber-400/80">{tl("Submitting places a real bid on Freelancer. This requires your explicit confirmation below.")}</p>
                        <div className="mt-3 grid gap-2 text-xs">
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Amount")}</span>
                                <input type="number" min="1" step="0.01" value={bidForm.amount} onChange={(e) => setBidForm({ ...bidForm, amount: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-amount" />
                            </label>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Days")}</span>
                                <input type="number" min="1" step="1" value={bidForm.durationDays} onChange={(e) => setBidForm({ ...bidForm, durationDays: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-days" />
                            </label>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Est. cost")}</span>
                                <input type="number" min="0" step="0.01" value={bidForm.cost} onChange={(e) => setBidForm({ ...bidForm, cost: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-cost" />
                            </label>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Milestone %")}</span>
                                <input type="number" min="0" max="100" step="1" value={bidForm.milestone} onChange={(e) => setBidForm({ ...bidForm, milestone: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-milestone" />
                            </label>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Platform fee %")}</span>
                                <input type="number" min="0" max="100" step="1" value={bidForm.feePercent} onChange={(e) => setBidForm({ ...bidForm, feePercent: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-fee" />
                            </label>
                            {(() => {
                                const amt = Number(bidForm.amount);
                                const cst = Number(bidForm.cost);
                                const fee = Number(bidForm.feePercent);
                                const feeValid = Number.isFinite(fee) && fee >= 0 && fee <= 100;
                                if (!Number.isFinite(amt) || amt <= 0 || bidForm.cost.trim() === "" || !Number.isFinite(cst) || cst < 0 || bidForm.feePercent.trim() === "" || !feeValid) {
                                    return <div className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Est. net profit")}</span><span data-testid="bid-profit" className="text-zinc-400">—</span></div>;
                                }
                                const profit = amt * (1 - fee / 100) - cst;
                                const margin = (profit / amt) * 100;
                                return <div className="grid grid-cols-[80px_1fr] items-center gap-2">
                                    <span className="text-zinc-400">{tl("Est. net profit")}</span>
                                    <span data-testid="bid-profit" className={profit >= 0 ? "font-medium text-emerald-700 dark:text-emerald-400" : "font-medium text-red-600 dark:text-red-400"}>
                                        {profit.toFixed(2)} <span className="text-zinc-400">({tl("Net margin")} <span data-testid="bid-margin">{margin.toFixed(1)}%</span>)</span>
                                    </span>
                                </div>;
                            })()}
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Approver")}</span>
                                <input type="text" value={bidBidder} onChange={(e) => setBidBidder(e.target.value)} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-approver" placeholder={tl("Your name")} />
                            </label>
                            <label className="grid gap-1"><span className="text-zinc-400">{tl("Pitch")}</span>
                                <textarea value={bidForm.pitch} onChange={(e) => setBidForm({ ...bidForm, pitch: e.target.value })} rows={3} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-pitch" />
                            </label>
                            <label className="flex items-center gap-2">
                                <input type="checkbox" checked={bidConfirm} onChange={(e) => setBidConfirm(e.target.checked)} className="h-4 w-4 accent-indigo-600" data-testid="bid-confirm" />
                                <span>{tl("I approve submitting this bid to Freelancer")}</span>
                            </label>
                            {error && <p data-testid="bid-error" className="text-xs text-red-600 dark:text-red-400">{error}</p>}
                            {notice && <p data-testid="bid-result" className="text-xs text-emerald-700 dark:text-emerald-400">{notice}</p>}
                            <div><Button onClick={() => void submitBid()} disabled={busy || !bidConfirm} data-testid="bid-submit">{busy && <Loader2 size={14} className="mr-1 animate-spin" aria-hidden />}{tl("Submit bid")}</Button></div>
                        </div>
                    </div>}
                    {selected.stage === "bid_submitted" && <div className="rounded-xl border border-indigo-200/70 bg-indigo-500/5 p-3 dark:border-indigo-900/50" data-testid="stage-actions">
                        <p className="text-xs font-medium text-indigo-700 dark:text-indigo-300">{tl("Bid submitted")}</p>
                        <p className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">{tl("Award status is refreshed manually only — press the button to check.")}</p>
                        <div className="mt-3"><Button onClick={() => void checkAward()} disabled={busy} data-testid="award-check">{tl("Check award")}</Button></div>
                    </div>}
                    {(selected.stage === "awarded" || selected.stage === "building") && <div className="rounded-xl border border-indigo-200/70 bg-indigo-500/5 p-3 dark:border-indigo-900/50" data-testid="stage-actions">
                        <p className="text-xs font-medium text-indigo-700 dark:text-indigo-300">{selected.stage === "building" ? tl("Builder is running") : tl("Awarded — ready to build")}</p>
                        <div className="mt-3"><Button onClick={() => void runBuilder()} disabled={busy || selected.stage === "building"} data-testid="builder-run">{tl("Run Builder")}</Button></div>
                    </div>}
                    {selected.stage === "builder_done" && <div className="rounded-xl border border-indigo-200/70 bg-indigo-500/5 p-3 dark:border-indigo-900/50" data-testid="stage-actions">
                        <p className="text-xs font-medium text-indigo-700 dark:text-indigo-300">{tl("Builder finished — run Acceptor")}</p>
                        <div className="mt-3 grid gap-2 text-xs">
                            <label className="flex items-center gap-2">
                                <input type="checkbox" checked={acceptorLight} onChange={(e) => setAcceptorLight(e.target.checked)} className="h-4 w-4 accent-indigo-600" data-testid="acceptor-light" />
                                <span>{tl("Light mode (skip run.log check for non-code work)")}</span>
                            </label>
                            <div><Button onClick={() => void runAcceptor()} disabled={busy} data-testid="acceptor-run">{tl("Run Acceptor")}</Button></div>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Reason")}</span>
                                <input type="text" value={builderReworkReason} onChange={(e) => setBuilderReworkReason(e.target.value)} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="builder-rework-reason" />
                            </label>
                            <div><Button variant="outline" className="border-amber-200 text-amber-700 hover:bg-amber-50 dark:border-amber-900 dark:text-amber-400 dark:hover:bg-amber-950/30" onClick={() => void runBuilderRework()} disabled={busy || !builderReworkReason.trim()} data-testid="builder-rework"><RotateCcw size={14} />{tl("Rework build")}</Button></div>
                        </div>
                    </div>}
                    {selected.stage === "accepted" && <div className="rounded-xl border border-emerald-200/70 bg-emerald-500/5 p-3 dark:border-emerald-900/50" data-testid="stage-actions">
                        <p className="text-xs font-medium text-emerald-700 dark:text-emerald-300">{tl("Acceptor passed — deliver")}</p>
                        <div className="mt-3 grid gap-2 text-xs">
                            <div><Button variant="outline" onClick={() => void runAudit()} disabled={busy} data-testid="audit-run">{tl("Re-run independent audit")}</Button></div>
                            <div><Button onClick={() => void buildPackage()} disabled={busy} data-testid="delivery-build">{tl("Build package")}</Button></div>
                            <label className="grid gap-1"><span className="text-zinc-400">{tl("Delivery message")}</span>
                                <textarea value={deliveryMessage} onChange={(e) => setDeliveryMessage(e.target.value)} rows={3} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="delivery-message" />
                            </label>
                            <label className="flex items-center gap-2">
                                <input type="checkbox" checked={deliveryConfirmed} onChange={(e) => setDeliveryConfirmed(e.target.checked)} className="h-4 w-4 accent-indigo-600" data-testid="delivery-confirm-box" />
                                <span>{tl("I confirm sending this delivery message to the employer")}</span>
                            </label>
                            <div><Button onClick={() => void confirmDelivery()} disabled={busy || !deliveryConfirmed || !deliveryMessage.trim()} data-testid="delivery-confirm">{tl("Confirm delivery")}</Button></div>
                        </div>
                    </div>}
                    {(selected.stage === "delivered" || selected.stage === "delivery_verification") && <div className="rounded-xl border border-zinc-200/70 bg-zinc-50 p-3 dark:border-zinc-800 dark:bg-zinc-950/40" data-testid="stage-actions">
                        <p className="text-xs font-medium">{tl("Close project")}</p>
                        <div className="mt-3 grid gap-2 text-xs">
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Outcome")}</span>
                                <select value={closeOutcome} onChange={(e) => setCloseOutcome(e.target.value === "manual" ? "manual" : "employer_accepted")} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="close-outcome">
                                    <option value="employer_accepted" disabled={!formalDeliveryVerified}>{tl("Employer accepted")}</option>
                                    <option value="manual">{tl("Manual close")}</option>
                                </select>
                            </label>
                            {closeOutcome === "manual" && <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Reason")}</span>
                                <input type="text" value={closeReason} onChange={(e) => setCloseReason(e.target.value)} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="close-reason" />
                            </label>}
                            <div><Button onClick={() => void closeLead()} disabled={busy} data-testid="close-submit">{tl("Close project")}</Button></div>
                        </div>
                    </div>}
                    {selected.stage === "closed" && <div className="rounded-xl bg-zinc-50 p-3 text-xs text-zinc-500 dark:bg-zinc-950/40" data-testid="stage-actions">
                        {tl("This project is closed (terminal).")}
                    </div>}
                    <div className="grid grid-cols-2 gap-3 text-xs">
                        <div><p className="text-zinc-400">{tl("Budget")}</p><p className="mt-1"><Budget lead={selected} /></p></div>
                        <div><p className="text-zinc-400">{tl("Source status")}</p><p className="mt-1">{selected.status || "—"}</p></div>
                        <div><p className="text-zinc-400">{tl("Bid count")}</p><p className="mt-1">{selected.bid_stats?.bid_count ?? "—"}</p></div>
                        <div><p className="text-zinc-400">{tl("Average bid")}</p><p className="mt-1">{selected.bid_stats?.bid_avg == null ? "—" : `${selected.bid_stats.bid_avg} ${selected.currency || ""}`}</p></div>
                    </div>
                    <div><p className="text-xs text-zinc-400">{tl("Jobs")}</p><div className="mt-2 flex flex-wrap gap-2">{(selected.jobs || []).map((job) => <Badge key={job}>{job}</Badge>)}{!selected.jobs?.length && <span className="text-xs">—</span>}</div></div>
                    <div><p className="text-xs text-zinc-400">{tl("Requirement description")}</p><p className="mt-2 whitespace-pre-wrap break-words text-sm leading-6 text-zinc-600 dark:text-zinc-300">{selected.description || "—"}</p></div>
                    <div className="rounded-xl bg-zinc-50 p-3 dark:bg-zinc-950/40">
                        <p className="flex items-center gap-2 text-xs font-medium"><FileText size={14} />{tl("Evidence and provenance")}</p>
                        <div className="mt-3 space-y-2">{selected.sources.map((source, index) => <div key={index} className="text-xs text-zinc-500">
                            <p>{tl("Source kind")}: {source.kind}</p>
                            <p>{tl("Raw file")}: {source.raw_file || "—"}</p>
                            <p className="break-all">{tl("SHA-256")}: {source.raw_sha256 || "—"}</p>
                            <p>{tl("Observed at")}: {source.observed_at ? new Date(source.observed_at).toLocaleString() : "—"}</p>
                        </div>)}</div>
                    </div>
                    {selected.rejected && <div className="rounded-xl bg-rose-500/5 p-3 dark:bg-rose-500/10">
                        <p className="text-xs font-medium text-rose-700 dark:text-rose-400">{tl("Rejected (terminal)")}</p>
                        <div className="mt-2 grid grid-cols-2 gap-2 text-xs">
                            <div><p className="text-zinc-400">{tl("Reason")}</p><p className="mt-1">{selected.rejected.reason}</p></div>
                            <div><p className="text-zinc-400">{tl("Rejected by")}</p><p className="mt-1">{selected.rejected.rejected_by}</p></div>
                        </div>
                    </div>}
                    {selected.analysis && <div className="rounded-xl bg-indigo-500/5 p-3 dark:bg-indigo-500/10">
                        <p className="text-xs font-medium text-indigo-700 dark:text-indigo-300">{tl("Analysis")}</p>
                        <div className="mt-2 grid grid-cols-2 gap-2 text-xs">
                            <div><p className="text-zinc-400">{tl("Fit tier")}</p><p className="mt-1">{selected.analysis.fit_tier || "—"}</p></div>
                            <div><p className="text-zinc-400">{tl("Fit score")}</p><p className="mt-1">{selected.analysis.fit_score ?? "—"}</p></div>
                            <div className="col-span-2"><p className="text-zinc-400">{tl("Recommendation")}</p><p className="mt-1">{selected.analysis.recommendation || "—"}</p></div>
                        </div>
                    </div>}
                    {selected && <SalesCopilotPanel lead={selected} enabled={data?.source === "api"} onPitchRefined={() => { setBidConfirm(false); setNotice(tl("Pitch 已重新生成，请重新确认报价审批")); }} />}
                    {selected && <SalesLearningPanel enabled={data?.source === "api"} />}
                    {selected.quote && <div className="rounded-xl bg-emerald-500/5 p-3 dark:bg-emerald-500/10">
                        <p className="text-xs font-medium text-emerald-700 dark:text-emerald-300">{tl("Quote draft (local only)")}</p>
                        <div className="mt-2 grid grid-cols-2 gap-2 text-xs">
                            <div><p className="text-zinc-400">{tl("Amount")}</p><p className="mt-1">{selected.quote.amount ?? "—"} {selected.quote.currency || ""}</p></div>
                            <div><p className="text-zinc-400">{tl("Duration")}</p><p className="mt-1">{selected.quote.duration_days ?? "—"} {tl("days")}</p></div>
                            <div><p className="text-zinc-400">{tl("Approved by")}</p><p className="mt-1">{selected.quote.approved_by || "—"}</p></div>
                            <div><p className="text-zinc-400">{tl("Submission")}</p><p className="mt-1">{selected.quote.submission || "—"}</p></div>
                        </div>
                    </div>}
                    {!selected.quote && <div className="rounded-xl border border-amber-200/70 bg-amber-500/5 p-3 dark:border-amber-900/50">
                        <p className="flex items-center gap-2 text-xs font-medium text-amber-700 dark:text-amber-400"><LockKeyhole size={14} />{tl("Quote approval required")}</p>
                        {selected.analysis?.quote_suggestion ? (
                            <p className="mt-1 text-xs leading-5 text-amber-700/80 dark:text-amber-400/80">{tl("LLM suggested a quote below. Review, edit if needed, then approve to save a local draft. No external submission occurs.")}</p>
                        ) : (
                            <p className="mt-1 text-xs leading-5 text-amber-700/80 dark:text-amber-400/80">{tl("Fill this form to draft a quote locally. No external submission occurs. Requires that the lead is selected in the queue and has an analysis artifact.")}</p>
                        )}
                        {selected.analysis?.quote_suggestion?.rationale && <p className="mt-2 rounded-md bg-amber-500/10 px-2 py-1 text-[11px] leading-4 text-amber-800 dark:text-amber-300"><span className="font-medium">{tl("LLM rationale")}:</span> {selected.analysis.quote_suggestion.rationale}</p>}
                        <div className="mt-3 grid gap-2 text-xs">
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Amount")}</span>
                                <input type="number" min="1" step="0.01" value={bidForm.amount} onChange={(e) => setBidForm({ ...bidForm, amount: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-amount" />
                            </label>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Days")}</span>
                                <input type="number" min="1" step="1" value={bidForm.durationDays} onChange={(e) => setBidForm({ ...bidForm, durationDays: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-days" />
                            </label>
                            <label className="grid grid-cols-[80px_1fr] items-center gap-2"><span className="text-zinc-400">{tl("Approver")}</span>
                                <input type="text" value={bidForm.approver} onChange={(e) => setBidForm({ ...bidForm, approver: e.target.value })} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-approver" placeholder={tl("Your name")} />
                            </label>
                            <label className="grid gap-1"><span className="text-zinc-400">{tl("Pitch")}</span>
                                <textarea value={bidForm.pitch} onChange={(e) => setBidForm({ ...bidForm, pitch: e.target.value })} rows={3} className="rounded-md border border-zinc-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900" data-testid="bid-pitch" />
                            </label>
                            {!selected?.analysis && <p className="text-xs text-amber-600 dark:text-amber-400">{tl("Run Analyst on this lead before drafting a quote.")}</p>}
                        </div>
                    </div>}
                    <div>
                        <button type="button" className="flex items-center gap-1 text-xs text-zinc-400 hover:text-zinc-600 dark:hover:text-zinc-300" onClick={() => { setHistoryOpen(!historyOpen); if (!historyOpen && (!historyData || historyData._lead !== selectedCid)) void fetchHistory(); }} data-testid="history-toggle">
                            {historyOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}{tl("History")}
                        </button>
                        {historyOpen && <div className="mt-2 space-y-2" data-testid="history-panel">
                            {historyError ? <p className="text-xs text-rose-600 dark:text-rose-400" data-testid="history-error">{historyError}</p> : null}
                            {!historyError && historyData?._lead !== selectedCid ? <p className="text-xs text-zinc-400">{tl("读取中")}</p> : null}
                            {!historyError && historyData?._lead === selectedCid && (historyData.versions?.length ? historyData.versions.slice().reverse().map((v) => <div key={v.version} className="rounded-lg border border-zinc-200/70 p-2 text-xs dark:border-zinc-800">
                                <p className="font-medium">{v.version}</p>
                                <div className="mt-1 flex gap-2">
                                    {v.has_analysis && <Badge tone="neutral">{tl("Analysis")}</Badge>}
                                    {v.has_quote && <Badge tone="ok">{tl("Quote")}</Badge>}
                                </div>
                                {v.rework && <p className="mt-1 text-amber-600 dark:text-amber-400">{tl("Reworked")}: {v.rework.reason} ({v.rework.reworked_by})</p>}
                                {v.reject && <p className="mt-1 text-rose-600 dark:text-rose-400">{tl("Rejected")}: {v.reject.reason} ({v.reject.rejected_by})</p>}
                            </div>) : <p className="text-xs text-zinc-400">{tl("No history yet")}</p>)}
                        </div>}
                    </div>
                </div> : <div className="mt-4 rounded-xl border border-dashed border-zinc-200 p-6 text-center text-sm text-zinc-500 dark:border-zinc-800">{tl("Select a business lead to inspect its evidence")}</div>}
            </Card>
        </div>
        {data && data.total > 0 && <div className="mt-2 flex items-center justify-between text-xs text-zinc-500 dark:text-zinc-400" data-testid="lead-pager">
            <span>{tl("Showing")} {data.offset + 1}–{data.offset + data.returned} {tl("of")} {data.stage_total ?? data.total} {tl("leads")}</span>
            <div className="flex items-center gap-2">
                <select
                    data-testid="page-size"
                    value={pageSize}
                    onChange={(e) => setPageSize(Number(e.target.value))}
                    className="rounded-lg border border-zinc-200 bg-white px-2 py-1 text-xs dark:border-zinc-800 dark:bg-zinc-900"
                    aria-label={tl("Per page")}
                >
                    {[10, 20, 50, 100].map((size) => <option key={size} value={size}>{size}</option>)}
                </select>
                <button type="button" className="rounded-lg border border-zinc-200 px-2 py-1 disabled:opacity-40 dark:border-zinc-800" disabled={page === 0} onClick={() => setPage((p) => Math.max(0, p - 1))}>{tl("Previous page")}</button>
                <span>{page + 1} / {Math.max(1, Math.ceil((data.stage_total ?? data.total) / data.limit))}</span>
                <button type="button" className="rounded-lg border border-zinc-200 px-2 py-1 disabled:opacity-40 dark:border-zinc-800" disabled={!data.truncated} onClick={() => setPage((p) => p + 1)}>{tl("Next page")}</button>
            </div>
        </div>}
        {retro && retro.categories.length > 0 && <Card className="p-4" data-testid="retro-panel">
            <h4 className="text-sm font-medium">{tl("Retro: quote vs actual")}</h4>
            <p className="mt-1 text-xs text-zinc-400">{tl("Category-level comparison of submitted quotes against measured builder spend. Actual cost is model spend in USD.")}</p>
            <table className="mt-3 w-full text-xs" data-testid="retro-table">
                <thead>
                    <tr className="text-left text-zinc-400">
                        <th className="py-1 pr-3 font-medium">{tl("Category")}</th>
                        <th className="py-1 pr-3 font-medium">{tl("Projects")}</th>
                        <th className="py-1 pr-3 font-medium">{tl("Total quote")}</th>
                        <th className="py-1 pr-3 font-medium">{tl("Avg est. cost")}</th>
                        <th className="py-1 font-medium">{tl("Avg actual (USD)")}</th>
                    </tr>
                </thead>
                <tbody>
                    {retro.categories.map((c) => <tr key={c.category} className="border-t border-zinc-100 dark:border-zinc-800">
                        <td className="py-1 pr-3">{c.category}</td>
                        <td className="py-1 pr-3 tabular-nums">{c.count}</td>
                        <td className="py-1 pr-3 tabular-nums">{c.total_quote} {c.quote_currency}</td>
                        <td className="py-1 pr-3 tabular-nums">{c.avg_estimated_cost.toFixed(2)}</td>
                        <td className="py-1 tabular-nums" data-testid="retro-avg-actual">{c.avg_actual_cost_usd != null ? c.avg_actual_cost_usd.toFixed(2) : "—"}</td>
                    </tr>)}
                </tbody>
            </table>
        </Card>}
    </section>;
}
