import { test, expect } from "bun:test";
import assert from "node:assert/strict";
import {
    createOperationFlow,
    assertDeliveryTransition,
    recordReversal,
    laborHourlyRanking,
    splitReportTotals,
} from "../src/business/operations.ts";
import {
    freezeGate,
    assertApprovalValid,
} from "../src/business/gates.ts";

test("double-click reserve sends exactly one request", () => {
    const flow = createOperationFlow();
    const first = flow.tryReserve({ channel: "api" });
    const second = flow.tryReserve({ channel: "api" });
    expect(first.sent).toBe(true);
    expect(second.sent).toBe(false);
    expect(flow.reserveRequests).toBe(1);
});

test("channel cannot change after preflight", () => {
    const flow = createOperationFlow();
    flow.lockChannel("api");
    expect(() => flow.lockChannel("browser")).toThrow(/channel.*locked|locked.*channel/i);
    expect(flow.channel).toBe("api");
});

test("final payload mutation invalidates approval", () => {
    const approval = freezeGate("G2", { scope: "v1", price: 100 });
    assertApprovalValid(approval, { scope: "v1", price: 100 });
    expect(() => assertApprovalValid(approval, { scope: "v1-changed", price: 100 })).toThrow(/invalidated|changed/i);
});

test("manual_verify offers no resend and no channel switch", () => {
    const flow = createOperationFlow();
    flow.lockChannel("api");
    flow.beginManual({ reason: "possible off-platform submit" });
    expect(flow.canResend()).toBe(false);
    expect(() => flow.resend()).toThrow(/manual_verify/i);
    expect(() => flow.switchChannel("browser")).toThrow(/manual_verify/i);
});

test("timeout or unknown result stays pending verification, no auto resend", () => {
    const flow = createOperationFlow();
    flow.lockChannel("api");
    flow.recordOutcome({ status: "unknown" });
    expect(flow.phase).toBe("verify_pending");
    expect(flow.canResend()).toBe(false);
});

test("confirmed-not-sent without evidence is rejected", () => {
    const flow = createOperationFlow();
    flow.lockChannel("api");
    expect(() => flow.recordOutcome({ status: "confirmed_not_sent" })).toThrow(/evidence/i);
});

test("confirmed-not-sent requires evidence and a new G2 approval for reattempt", () => {
    const flow = createOperationFlow();
    flow.lockChannel("api");
    flow.recordOutcome({ status: "confirmed_not_sent", evidence_ref: "ev-1" });
    expect(flow.phase).toBe("reattempt_ready");
    expect(flow.canResend()).toBe(false);
    expect(flow.requiresNewG2).toBe(true);
    flow.acknowledgeNewG2({ approvalRef: "g2-2" });
    expect(flow.canResend()).toBe(true);
});

test("accepted delivery cannot reopen", () => {
    assertDeliveryTransition("client_accepted", "payment_confirmed");
    for (const to of ["drafted", "delivered", "delivery_verification", "client_accepted", "change_review", "rejected"]) {
        expect(() => assertDeliveryTransition("client_accepted", to)).toThrow(/cannot reopen|not allowed/i);
    }
});

test("post-paid reversal appends a negative entry without changing history", () => {
    const ledger = recordReversal(
        { entries: [{ id: "e1", amount: 500, kind: "settlement" }], state: "payment_confirmed" },
        { id: "e2", amount: 500, reason: "client dispute" },
    );
    expect(ledger.state).toBe("payment_confirmed");
    expect(ledger.entries).toHaveLength(2);
    expect(ledger.entries[1].amount).toBe(-500);
    expect(ledger.entries[0].amount).toBe(500);
    expect(ledger.refundIssued).toBe(false);
});

test("labor hourly ranking only for exact quality; missing and lower-bound never exact", () => {
    const rows = [
        { id: "a", minutes: 60, quality: "exact", contribution: 100 },
        { id: "b", minutes: 60, quality: "estimated", contribution: 120 },
        { id: "c", minutes: 60, quality: "lower_bound", contribution: 90 },
        { id: "d", minutes: null, quality: "missing", contribution: 80 },
    ];
    const ranked = laborHourlyRanking(rows);
    const byId = new Map(ranked.map((r) => [r.id, r]));
    expect(byId.get("a")!.hourly).toBeCloseTo(100);
    expect(byId.get("b")!.hourly).toBeNull();
    expect(byId.get("c")!.hourly).toBeNull();
    expect(byId.get("d")!.hourly).toBeNull();
});

test("report separates cash profit from economic contribution and marks time completeness", () => {
    const out = splitReportTotals({
        revenue: 1000,
        direct_cost: 200,
        labor_contribution: 300,
        minutes_exact: 120,
        minutes_lower_bound: 200,
    });
    expect(out.cash_profit).toBe(800);
    expect(out.economic_contribution).toBe(1100);
    expect(out.time_completeness).toBe("partial");
});

test("fully exact time is complete; no minutes at all is missing", () => {
    expect(
        splitReportTotals({ revenue: 10, direct_cost: 0, labor_contribution: 0, minutes_exact: 60, minutes_lower_bound: 60 })
            .time_completeness,
    ).toBe("complete");
    expect(
        splitReportTotals({ revenue: 10, direct_cost: 0, labor_contribution: 0, minutes_exact: 0, minutes_lower_bound: 0 })
            .time_completeness,
    ).toBe("missing");
});
