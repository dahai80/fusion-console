// V2.2.1 commercial operation flow: pure client-side state machine for the
// human workbench. The domain-factory daemon owns commercial truth — this module
// only prevents invalid human actions (double submits, channel switches after
// preflight, resends during manual_verify, reopening accepted deliveries).

export type OperationPhase =
    | "idle"
    | "reserving"
    | "reserved"
    | "manual_verify"
    | "verify_pending"
    | "reattempt_ready"
    | "closed";

export interface FlowRecordOutcome {
    status: "sent" | "unknown" | "confirmed_not_sent";
    evidence_ref?: string;
}

export interface OperationFlow {
    channel: string | null;
    phase: OperationPhase;
    reserveRequests: number;
    requiresNewG2: boolean;
    tryReserve(params: { channel: string }): { sent: boolean };
    lockChannel(channel: string): void;
    beginManual(info: { reason: string }): void;
    recordOutcome(outcome: FlowRecordOutcome): void;
    canResend(): boolean;
    resend(): void;
    switchChannel(channel: string): void;
    acknowledgeNewG2(info: { approvalRef: string }): void;
}

export function createOperationFlow(): OperationFlow {
    let channel: string | null = null;
    let channelLocked = false;
    let phase: OperationPhase = "idle";
    let reserveRequests = 0;
    let inFlight = false;
    let requiresNewG2 = false;
    let lastEvidence: string | null = null;
    let g2Acknowledged = false;

    return {
        get channel() {
            return channel;
        },
        get phase() {
            return phase;
        },
        get reserveRequests() {
            return reserveRequests;
        },
        get requiresNewG2() {
            return requiresNewG2;
        },
        tryReserve(params) {
            // One reserve per press: while a reserve is in flight, further
            // presses are absorbed (double-click guard), never re-sent.
            if (inFlight || phase !== "idle") return { sent: false };
            inFlight = true;
            reserveRequests += 1;
            phase = "reserving";
            channel = params.channel;
            return { sent: true };
        },
        lockChannel(next) {
            if (channelLocked && channel !== next) {
                throw new Error(`operation channel locked to ${channel}; cannot change to ${next} after preflight`);
            }
            channel = next;
            channelLocked = true;
            if (phase === "reserving") phase = "reserved";
        },
        beginManual(info) {
            if (!info.reason) throw new Error("manual handoff requires a reason");
            phase = "manual_verify";
        },
        recordOutcome(outcome) {
            if (outcome.status === "sent") {
                phase = "closed";
                return;
            }
            if (outcome.status === "unknown") {
                // Timeout or unknown result stays pending verification: no
                // auto resend, human reconciles first (operation-recovery.md).
                phase = "verify_pending";
                return;
            }
            // confirmed_not_sent: evidence is mandatory before a reattempt is
            // even considered, and the reattempt needs a fresh G2 approval.
            if (!outcome.evidence_ref) {
                throw new Error("confirmed_not_sent requires an evidence reference; unverified absence is not evidence");
            }
            lastEvidence = outcome.evidence_ref;
            requiresNewG2 = true;
            phase = "reattempt_ready";
        },
        canResend() {
            // Resend is only ever allowed after a fresh G2 acknowledgement on
            // top of confirmed-not-sent evidence. Never from manual_verify or
            // verify_pending.
            return phase === "reattempt_ready" && requiresNewG2 && lastEvidence !== null && g2Acknowledged;
        },
        resend() {
            if (phase === "manual_verify") {
                throw new Error("manual_verify offers no resend: the result is unresolved and may already be submitted");
            }
            if (!this.canResend()) {
                throw new Error("resend requires confirmed-not-sent evidence and a new G2 approval");
            }
            inFlight = false;
            phase = "reserving";
            reserveRequests += 1;
        },
        switchChannel(next) {
            if (phase === "manual_verify" || phase === "verify_pending") {
                throw new Error(`channel switch refused in ${phase}: reconcile the unresolved result first`);
            }
            this.lockChannel(next);
        },
        acknowledgeNewG2(info) {
            if (!info.approvalRef) throw new Error("new G2 approval reference required before reattempt");
            g2Acknowledged = true;
        },
    };
}

// Delivery-side transition guard: accepted deliveries never reopen. The only
// forward step from client_accepted is payment_confirmed; disputes and
// reversals are recorded around the settled history, never through it.
const DELIVERY_TRANSITIONS: Record<string, string[]> = {
    drafted: ["g2_frozen", "rejected"],
    g2_frozen: ["delivered", "delivery_verification", "change_review", "rejected"],
    delivered: ["delivery_verification", "client_accepted", "change_review"],
    delivery_verification: ["client_accepted", "change_review", "confirmed_not_sent"],
    confirmed_not_sent: ["delivered", "change_review"],
    change_review: ["g2_frozen", "rejected"],
    client_accepted: ["payment_confirmed"],
    payment_confirmed: [],
};

export function assertDeliveryTransition(from: string, to: string): void {
    const allowed = DELIVERY_TRANSITIONS[from];
    if (!allowed || !allowed.includes(to)) {
        throw new Error(`delivery transition ${from} -> ${to} is not allowed: accepted deliveries cannot reopen`);
    }
}

// Post-paid reversal (到账后冲正): append a negative ledger entry next to the
// original settlement; history is never rewritten and no refund is issued
// from the console.
export interface LedgerEntry {
    id: string;
    amount: number;
    kind: string;
    reason?: string;
}

export function recordReversal(
    ledger: { entries: LedgerEntry[]; state: string },
    reversal: { id: string; amount: number; reason: string },
): { entries: LedgerEntry[]; state: string; refundIssued: boolean } {
    if (reversal.amount <= 0) throw new Error("reversal amount must be positive; it is stored negated");
    return {
        entries: [...ledger.entries, { id: reversal.id, amount: -reversal.amount, kind: "reversal", reason: reversal.reason }],
        state: ledger.state,
        refundIssued: false,
    };
}

export type LaborQuality = "exact" | "estimated" | "lower_bound" | "missing";

export interface LaborRow {
    id: string;
    minutes: number | null;
    quality: LaborQuality;
    contribution: number;
}

export interface RankedLabor extends LaborRow {
    hourly: number | null;
}

// Hourly ranking only from exact minutes. Estimated and lower-bound rows stay
// in the table (contribution visible) but never produce an exact hourly
// figure — a lower bound divided out would read as a precise rate.
export function laborHourlyRanking(rows: LaborRow[]): RankedLabor[] {
    return rows.map((r) => ({
        ...r,
        hourly: r.quality === "exact" && r.minutes !== null && r.minutes > 0 ? r.contribution / (r.minutes / 60) : null,
    }));
}

export interface ReportTotals {
    revenue: number;
    direct_cost: number;
    labor_contribution: number;
    minutes_exact: number;
    minutes_lower_bound: number;
}

export interface SplitReport {
    cash_profit: number;
    economic_contribution: number;
    time_completeness: "complete" | "partial" | "missing";
}

// Cash profit and economic contribution are different claims: cash profit is
// money in minus money out; economic contribution adds imputed labor. Time
// completeness is honest about which minutes basis backed the numbers.
export function splitReportTotals(t: ReportTotals): SplitReport {
    const cash_profit = t.revenue - t.direct_cost;
    const economic_contribution = cash_profit + t.labor_contribution;
    let time_completeness: SplitReport["time_completeness"];
    if (t.minutes_exact > 0 && t.minutes_exact >= t.minutes_lower_bound) {
        time_completeness = "complete";
    } else if (t.minutes_exact > 0 || t.minutes_lower_bound > 0) {
        time_completeness = "partial";
    } else {
        time_completeness = "missing";
    }
    return { cash_profit, economic_contribution, time_completeness };
}
