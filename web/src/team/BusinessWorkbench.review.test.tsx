import { test, mock, beforeEach } from "bun:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", { url: "http://localhost/" });
for (const [key, value] of Object.entries({
    window: dom.window,
    document: dom.window.document,
    navigator: dom.window.navigator,
    localStorage: dom.window.localStorage,
    HTMLElement: dom.window.HTMLElement,
    Node: dom.window.Node,
    IS_REACT_ACT_ENVIRONMENT: true,
})) {
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
}
dom.window.matchMedia = () => ({ matches: false, addEventListener: () => undefined, removeEventListener: () => undefined }) as MediaQueryList;

type Deferred = { resolve: (v: unknown) => void; reject: (e: Error) => void };
const queue: Record<string, Deferred[]> = { business: [], history: [] };
const calls: { reject: unknown[]; rework: unknown[]; history: string[] } = { reject: [], rework: [], history: [] };
const api = {
    getSalesThread: () => Promise.resolve({ messages: [] }),
    getSalesLearning: () => Promise.resolve({ capability: "", state: "cold", sample_count: 0 }),
    appendSalesMessage: () => Promise.resolve({ ok: true }),
    draftSalesReply: () => Promise.resolve({ draft_id: 1, body: "", version: 1, source: "playbook", requires_requote: false, stale: false }),
    updateSalesReply: () => Promise.resolve({ ok: true }),
    markSalesReplySent: () => Promise.resolve({ ok: true }),
    refineSalesPitch: () => Promise.resolve({ revision_id: 1 }),
    reviseSalesQuote: () => Promise.resolve({ revision_id: 1 }),
    recordSalesOutcome: () => Promise.resolve({ ok: true }),
    rollbackSalesLearning: () => Promise.resolve({ ok: true }),
    teamBusiness: () => new Promise((resolve, reject) => { queue.business.push({ resolve, reject }); }),
    teamBusinessRetro: () => Promise.resolve({ rows: [], categories: [] }),
    businessGatesPending: () => Promise.resolve({ approvals: [], count: 0 }),
    teamBusinessReject: (body: unknown) => { calls.reject.push(body); return Promise.resolve({ results: [] }); },
    teamBusinessRework: (body: unknown) => { calls.rework.push(body); return Promise.resolve({ archived_version: "v001" }); },
    teamBusinessHistory: (team: string, leadID: string) => {
        calls.history.push(`${team}:${leadID}`);
        return new Promise((resolve, reject) => { queue.history.push({ resolve, reject }); });
    },
};
mock.module("../api", () => ({ api }));

const React = await import("react");
const { act } = React;
const { createRoot } = await import("react-dom/client");
const { default: BusinessWorkbench } = await import("./BusinessWorkbench.tsx");

const baseRoles = ["lead", "scout", "analyst", "bidder", "builder", "acceptor"].map((id, i) => ({
    id,
    status: i < 2 ? "recorded" : "not_started",
    evidence: "e",
    recorded_at: "2026-12-22T12:00:00Z",
    artifact: null,
}));

beforeEach(() => {
    queue.business = [];
    queue.history = [];
    calls.reject = [];
    calls.rework = [];
    calls.history = [];
});

function lead(stage: string, extra: Record<string, unknown> = {}) {
    return {
        canonical_id: `freelancer:${Math.floor(Math.random() * 1e6)}`,
        project_id: 1,
        title: "Demo lead",
        description: "",
        url: null,
        currency: null,
        budget: null,
        jobs: [],
        status: "open",
        bid_stats: null,
        collected_at: null,
        updated_at: null,
        stage,
        sources: [{ kind: "api", raw_file: null, raw_sha256: null, observed_at: null }],
        ...extra,
    };
}

function response(leads: ReturnType<typeof lead>[]) {
    return {
        source: "api",
        team: "freelancer-business",
        fetched_at: "2026-12-22T12:01:00Z",
        updated_at: "2026-12-22T12:00:00Z",
        total: leads.length,
        returned: leads.length,
        truncated: false,
        leads,
        roles: baseRoles,
        warnings: [],
        cards: [],
    };
}

async function render(leads: ReturnType<typeof lead>[]) {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "freelancer-business" })); });
    await act(async () => { await Promise.resolve(); });
    const pending = queue.business.shift();
    if (!pending) throw new Error("no pending business request");
    await act(async () => { pending.resolve(response(leads)); });
    return { host, root };
}

function setInputValue(input: HTMLInputElement, value: string) {
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!;
    setter.call(input, value);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

async function selectFirstLead(host: HTMLElement) {
    const queueNode = host.querySelector('[data-business-queue]')!;
    const row = queueNode.querySelector("button")!;
    await act(async () => { row.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
}

test("Review actions are visible at the top of the detail panel", async () => {
    const l = lead("analyzed", { canonical_id: "freelancer:100", project_id: 100 });
    const { host, root } = await render([l]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="review-actions"]');
    assert.ok(actions, "Review action group must be visible");
    assert.ok(actions!.querySelector('[data-testid="review-approve"]'), "Approve must be visible");
    assert.ok(actions!.querySelector('[data-testid="review-reject"]'), "Reject must be visible");
    assert.ok(actions!.querySelector('[data-testid="review-rework"]'), "Rework must be visible but disabled");
    const detail = actions!.parentElement!;
    const children = Array.from(detail.children);
    assert.ok(children.indexOf(actions!) < children.findIndex((node) => node.textContent?.includes("Jobs") || node.textContent?.includes("技能")), "Actions must be above requirement details");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("Review buttons stay visible on scouted leads with disabled guidance", async () => {
    const l = lead("scouted", { canonical_id: "freelancer:99", project_id: 99, analysis: null });
    const { host, root } = await render([l]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="review-actions"]');
    assert.ok(actions, "Review action group must not disappear for scouted leads");
    for (const name of ["approve", "reject", "rework"]) {
        const button = actions!.querySelector(`[data-testid="review-${name}"]`) as HTMLButtonElement;
        assert.ok(button, `${name} must remain visible`);
        assert.equal(button.disabled, true, `${name} must be disabled before analysis`);
    }
    assert.ok(host.querySelector('[data-testid="review-guidance"]'), "Stage guidance must explain the next step");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("Reject button appears on analyzed lead and calls reject API", async () => {
    const l = lead("analyzed", { canonical_id: "freelancer:101", project_id: 101 });
    const { host, root } = await render([l]);
    await selectFirstLead(host);
    const rejectBtn = host.querySelector('[data-testid="review-reject"]');
    assert.ok(rejectBtn, "Reject button must appear on analyzed lead");
    assert.equal((host.querySelector('[data-testid="review-rework"]') as HTMLButtonElement).disabled, true, "Rework must be disabled on analyzed");
    await act(async () => { (rejectBtn as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    const reason = host.querySelector('[data-testid="review-reason"]') as HTMLInputElement;
    const by = host.querySelector('[data-testid="review-by"]') as HTMLInputElement;
    assert.ok(reason && by, "inline confirm form fields appear");
    await act(async () => {
        setInputValue(reason, "low fit");
        setInputValue(by, "operator");
    });
    const confirm = host.querySelector('[data-testid="review-confirm"]')!;
    await act(async () => {
        confirm.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
        await Promise.resolve();
    });
    assert.equal(calls.reject.length, 1);
    const body = calls.reject[0] as { lead_ids: string[]; reason: string; rejected_by: string };
    assert.deepEqual(body.lead_ids, ["freelancer:101"]);
    assert.equal(body.reason, "low fit");
    assert.equal(body.rejected_by, "operator");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("Rework button appears only on quote_drafted and calls rework API", async () => {
    const l = lead("quote_drafted", { canonical_id: "freelancer:202", project_id: 202 });
    const { host, root } = await render([l]);
    await selectFirstLead(host);
    assert.ok(host.querySelector('[data-testid="review-reject"]'), "Reject visible on quote_drafted");
    const reworkBtn = host.querySelector('[data-testid="review-rework"]');
    assert.ok(reworkBtn, "Rework must appear on quote_drafted");
    await act(async () => { (reworkBtn as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    const reason = host.querySelector('[data-testid="review-reason"]') as HTMLInputElement;
    const by = host.querySelector('[data-testid="review-by"]') as HTMLInputElement;
    await act(async () => {
        setInputValue(reason, "redo analysis");
        setInputValue(by, "operator");
    });
    const confirm = host.querySelector('[data-testid="review-confirm"]')!;
    await act(async () => {
        confirm.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
        await Promise.resolve();
    });
    assert.equal(calls.rework.length, 1);
    const body = calls.rework[0] as { lead_id: string; reason: string; reworked_by: string };
    assert.equal(body.lead_id, "freelancer:202");
    assert.equal(body.reason, "redo analysis");
    assert.equal(body.reworked_by, "operator");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("Rejected lead shows rejection info, no action buttons", async () => {
    const l = lead("rejected", {
        canonical_id: "freelancer:303",
        project_id: 303,
        rejected: {
            canonical_id: "freelancer:303",
            rejected_at: "2026-12-22T13:00:00Z",
            rejected_by: "operator",
            reason: "low fit",
            last_stage: "analyzed",
            last_version: "",
        },
    });
    const { host, root } = await render([l]);
    const queueNode = host.querySelector('[data-business-queue]')!;
    const rejectedRow = [...queueNode.querySelectorAll("button")].find((b) => /freelancer:303/.test(b.textContent || ""));
    if (!rejectedRow) {
        const filter = host.querySelector('[data-role-id="rejected"]');
        assert.ok(filter, "Rejected role card must exist");
        await act(async () => { (filter as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    }
    const rows = [...(host.querySelector('[data-business-queue]')?.querySelectorAll("button") ?? [])];
    const target = rows.find((b) => /freelancer:303/.test(b.textContent || ""));
    assert.ok(target, "Rejected lead must appear in queue after selecting rejected filter");
    await act(async () => { (target as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    assert.match(host.textContent!, /Rejected|已拒绝/);
    assert.match(host.textContent!, /low fit/);
    for (const name of ["approve", "reject", "rework"]) {
        assert.equal((host.querySelector(`[data-testid="review-${name}"]`) as HTMLButtonElement).disabled, true, `${name} disabled on rejected lead`);
    }
    await act(async () => { root.unmount(); });
    host.remove();
});

test("History toggle fetches and lists versions", async () => {
    const l = lead("quote_drafted", { canonical_id: "freelancer:404", project_id: 404 });
    const { host, root } = await render([l]);
    await selectFirstLead(host);
    const toggle = host.querySelector('[data-testid="history-toggle"]');
    assert.ok(toggle, "History toggle exists");
    await act(async () => {
        (toggle as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
        await Promise.resolve();
    });
    assert.equal(calls.history.length, 1);
    assert.equal(calls.history[0], "freelancer-business:freelancer:404");
    await act(async () => {
        queue.history[0]!.resolve({
            team: "freelancer-business",
            canonical_id: "freelancer:404",
            current_version: "v001",
            versions: [
                { version: "v001", has_analysis: true, has_quote: true, rework: { reason: "redo", reworked_by: "op", reworked_at: "2026-12-22T13:00:00Z", from_stage: "quote_drafted" }, reject: null },
            ],
        });
        queue.history = [];
    });
    assert.match(host.textContent!, /v001/);
    assert.match(host.textContent!, /redo/);
    await act(async () => { root.unmount(); });
    host.remove();
});

test("Reject with skipped status surfaces error, not success", async () => {
    const l = lead("analyzed", { canonical_id: "freelancer:505", project_id: 505 });
    (api.teamBusinessReject as unknown as (body: unknown) => Promise<unknown>) = (body: unknown) => {
        calls.reject.push(body);
        return Promise.resolve({
            results: [{ canonical_id: "freelancer:505", status: "skipped", detail: "lead in stage scouted" }],
        });
    };
    const { host, root } = await render([l]);
    await selectFirstLead(host);
    const rejectBtn = host.querySelector('[data-testid="review-reject"]');
    assert.ok(rejectBtn, "Reject button present");
    await act(async () => { (rejectBtn as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    const reason = host.querySelector('[data-testid="review-reason"]') as HTMLInputElement;
    const by = host.querySelector('[data-testid="review-by"]') as HTMLInputElement;
    await act(async () => {
        setInputValue(reason, "nope");
        setInputValue(by, "operator");
    });
    const confirm = host.querySelector('[data-testid="review-confirm"]')!;
    await act(async () => {
        confirm.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
        await Promise.resolve();
    });
    assert.match(host.textContent!, /not applied|未生效/);
    assert.match(host.textContent!, /skipped|scouted/);
    await act(async () => { root.unmount(); });
    host.remove();
});

test("History panel gates on matching selectedCid, ignores stale response", async () => {
    const a = lead("quote_drafted", { canonical_id: "freelancer:601", project_id: 601 });
    const b = lead("quote_drafted", { canonical_id: "freelancer:602", project_id: 602 });
    const { host, root } = await render([a, b]);
    await selectFirstLead(host);
    const flush = async () => { await act(async () => { await new Promise((r) => setTimeout(r, 0)); }); };

    const toggle = host.querySelector('[data-testid="history-toggle"]')! as HTMLButtonElement;
    await act(async () => { toggle.click(); });
    await flush();
    assert.equal(calls.history.length, 1);
    assert.equal(calls.history[0], "freelancer-business:freelancer:601");

    const rows = [...(host.querySelector('[data-business-queue]')?.querySelectorAll("button") ?? [])];
    const rowB = rows.find((r) => /freelancer:602/.test(r.textContent || "")) as HTMLButtonElement;
    assert.ok(rowB, "Second lead row exists");
    await act(async () => { rowB.click(); });
    await flush();

    await act(async () => {
        queue.history[0]!.resolve({
            team: "freelancer-business",
            canonical_id: "freelancer:601",
            current_version: "v009",
            versions: [{ version: "v009", has_analysis: true, has_quote: false, rework: null, reject: null }],
        });
        queue.history = [];
    });
    await flush();
    assert.ok(!/v009/.test(host.textContent || ""), "stale v009 history must NOT appear for new selection");

    const beforeCount = calls.history.length;
    const toggle2 = host.querySelector('[data-testid="history-toggle"]')! as HTMLButtonElement;
    await act(async () => { toggle2.click(); });
    await flush();
    assert.ok(calls.history.length > beforeCount, `second history fetch was issued; calls=${JSON.stringify(calls.history)}`);
    assert.equal(calls.history[calls.history.length - 1], "freelancer-business:freelancer:602");

    await act(async () => {
        queue.history[0]!.resolve({
            team: "freelancer-business",
            canonical_id: "freelancer:602",
            current_version: "v002",
            versions: [{ version: "v002", has_analysis: true, has_quote: true, rework: null, reject: null }],
        });
        queue.history = [];
    });
    await flush();
    assert.match(host.textContent!, /v002/);
    await act(async () => { root.unmount(); });
    host.remove();
});
