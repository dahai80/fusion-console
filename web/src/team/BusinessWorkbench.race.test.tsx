import { test } from "bun:test";
import { mock } from "bun:test";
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

const requests = new Map<string, { resolve: (value: any) => void; reject: (error: Error) => void }[]>();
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
    teamBusiness: (team: string) => new Promise((resolve, reject) => {
        const pending = requests.get(team) || [];
        pending.push({ resolve, reject });
        requests.set(team, pending);
    }),
    teamBusinessRetro: () => Promise.resolve({ rows: [], categories: [] }),
    businessGatesPending: () => Promise.resolve({ approvals: [], count: 0 }),
};
mock.module("../api", () => ({ api }));

const React = await import("react");
const { act } = React;
const { createRoot } = await import("react-dom/client");
const { default: BusinessWorkbench } = await import("./BusinessWorkbench.tsx");

const roles = ["lead", "scout", "analyst", "bidder", "builder", "acceptor"].map((id, index) => ({
    id,
    status: index < 2 ? "recorded" : "not_started",
    evidence: index < 2 ? "Recorded evidence" : "No evidence recorded",
    recorded_at: index < 2 ? "2026-12-22T12:00:00Z" : null,
    human_gate: id === "bidder" ? "quote_approval_required" : undefined,
    artifact: null,
}));
const response = {
    source: "api",
    team: "freelancer-business",
    fetched_at: "2026-12-22T12:01:00Z",
    updated_at: "2026-12-22T12:00:00Z",
    total: 2,
    returned: 2,
    truncated: false,
    leads: [
        {
            canonical_id: "freelancer:101",
            project_id: 101,
            title: "First business requirement",
            description: "Requirement details",
            url: "https://www.freelancer.com/projects/101",
            currency: "USD",
            budget: { minimum: 100, maximum: 200 },
            jobs: ["TypeScript"],
            status: "open",
            bid_stats: { bid_count: 2, bid_avg: 150 },
            collected_at: "2026-12-22T12:00:00Z",
            updated_at: "2026-12-22T12:01:00Z",
            stage: "scouted",
            sources: [{ kind: "api", raw_file: "api-page.json", raw_sha256: "a".repeat(64), observed_at: "2026-12-22T12:00:00Z" }],
        },
        {
            canonical_id: "freelancer_email:lead-2",
            project_id: null,
            title: "Email-only requirement",
            description: "Separate mailbox evidence",
            url: null,
            currency: null,
            budget: null,
            jobs: [],
            status: null,
            bid_stats: null,
            collected_at: null,
            updated_at: null,
            stage: "scouted",
            sources: [{ kind: "email", raw_file: null, raw_sha256: null, observed_at: null }],
        },
    ],
    roles,
    warnings: [],
};

test("business workbench keeps eight clickable statistic role cards and two-column layout", async () => {
    const host = document.getElementById("root")!;
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "freelancer-business" })); });
    await act(async () => { await Promise.resolve(); });
    await act(async () => { requests.get("freelancer-business")![0].resolve(response); });

    const flow = [...host.querySelectorAll("[aria-label]")].find((node) => ["Freelancer role flow", "Freelancer 角色流程"].includes(node.getAttribute("aria-label") || ""))!;
    const detail = host.querySelector('[data-business-column="detail"]')!;
    const detailText = detail.textContent!;
    const bidCountIndex = detailText.search(/Bid count|投标数/);
    const averageBidIndex = detailText.search(/Average bid|平均投标价/);
    assert.ok(bidCountIndex >= 0);
    assert.ok(averageBidIndex > bidCountIndex);
    assert.equal(detailText.slice(bidCountIndex, averageBidIndex).replace(/Bid count|投标数/g, ""), "2");
    const jobsIndex = detailText.search(/Jobs|技能/);
    assert.ok(jobsIndex > averageBidIndex);
    assert.equal(detailText.slice(averageBidIndex, jobsIndex).replace(/Average bid|平均投标价/g, ""), "150 USD");
    const cards = [...flow.querySelectorAll("[data-role-id]")];
    assert.deepEqual(cards.map((node) => node.getAttribute("data-role-id")), ["lead", "scout", "bidder", "bid", "builder", "acceptor", "rejected"]);
    assert.ok(cards.every((c) => c.getAttribute("role") === "button"), "every role card is clickable");
    assert.equal(host.querySelectorAll("[data-business-column]").length, 2, "two-column layout after redesign");
    assert.equal(host.querySelector('[data-business-layout="two-column"]') !== null, true);
    const leadCard = cards.find((c) => c.getAttribute("data-role-id") === "lead")!;
    assert.match(leadCard.textContent!, /2/, "Lead card shows total count 2");
    assert.match(host.textContent!, /in stage|在阶段/);
    assert.match(host.textContent!, /completed|已完成/);
    assert.match(host.textContent!, /Human approval required|需要人工审批/);
    assert.doesNotMatch(host.textContent!, /Revenue:|营收：|Profit:|利润：|Delivered:|已交付：/);
    assert.match(host.textContent!, /freelancer:101/);
    assert.match(host.textContent!, /api-page.json/);
    assert.match(host.textContent!, /a{64}/);

    const scoutCard = cards.find((c) => c.getAttribute("data-role-id") === "scout")!;
    // Stage-card clicks refetch server-side (stage param, 2026-12-30): each
    // click clears data and issues a new request the test must resolve.
    await act(async () => { scoutCard.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    await act(async () => { requests.get("freelancer-business")![1].resolve(response); });
    await act(async () => { await Promise.resolve(); });
    const queue = host.querySelector('[data-business-queue="filtered"]')!;
    assert.match(queue.textContent!, /freelancer:101/);
    assert.match(queue.textContent!, /freelancer_email:lead-2/);
    const clearBtn = host.querySelector('[data-testid="clear-filter"]');
    assert.ok(clearBtn, "clear-filter button appears when a non-lead card is active");

    const builderCard = cards.find((c) => c.getAttribute("data-role-id") === "builder")!;
    await act(async () => { builderCard.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    await act(async () => { requests.get("freelancer-business")![2].resolve({ ...response, leads: [], total: 0, returned: 0 }); });
    await act(async () => { await Promise.resolve(); });
    assert.match(host.textContent!, /No leads in this stage|当前阶段没有线索/);

    await act(async () => { (clearBtn as HTMLElement).dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    await act(async () => { requests.get("freelancer-business")![3].resolve(response); });
    await act(async () => { await Promise.resolve(); });
    assert.match(host.textContent!, /freelancer:101/);

    await act(async () => { root.unmount(); });
});

test("empty, partial and offline evidence remain explicit and never imply execution", async () => {
    requests.clear();
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "freelancer-business" })); });
    await act(async () => { await Promise.resolve(); });
    await act(async () => {
        requests.get("freelancer-business")![0].resolve({ ...response, source: "empty", total: 0, returned: 0, leads: [], updated_at: null, roles: response.roles.map((role) => ({ ...role, status: "not_started", evidence: "No business evidence recorded", recorded_at: null })) });
    });
    assert.match(host.textContent!, /No leads in this stage|当前阶段没有线索/);
    assert.equal(host.querySelectorAll("[data-business-column]").length, 2);
    assert.equal(host.querySelectorAll("[data-role-id]").length, 7);

    const refresh = host.querySelector('[data-testid="refresh-queue"]')!;
    await act(async () => { refresh.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    await act(async () => {
        requests.get("freelancer-business")![1].resolve({ ...response, source: "partial", total: 0, returned: 0, leads: [], roles: [], warnings: ["Line 2: invalid JSON"] });
    });
    assert.match(host.textContent!, /Line 2: invalid JSON/);
    assert.match(host.textContent!, /Partial evidence|证据不完整/);

    await act(async () => { refresh.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    await act(async () => { requests.get("freelancer-business")![2].reject(new Error("Scout evidence unavailable")); });
    assert.match(host.textContent!, /Scout evidence unavailable/);
    assert.equal(host.querySelectorAll("form").length, 0);
    assert.equal(host.querySelectorAll("input, textarea, select").length, 0);
    assert.equal(requests.size, 1);
    await act(async () => { root.unmount(); });
    host.remove();
});

test("late business failure cannot replace a newer successful read", async () => {
    await act(async () => { requests.clear(); });
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "freelancer-business" })); });
    await act(async () => { await Promise.resolve(); });
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "pair" })); });
    assert.equal(requests.has("pair"), false, "unsupported teams do not issue business reads");
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "freelancer-business" })); });
    await act(async () => { await Promise.resolve(); });
    assert.equal(requests.get("freelancer-business")!.length, 2);
    await act(async () => { requests.get("freelancer-business")![1].resolve(response); });
    await act(async () => { requests.get("freelancer-business")![0].reject(new Error("late business failure")); });
    assert.doesNotMatch(host.textContent!, /late business failure/);
    assert.match(host.textContent!, /First business requirement/);
    await act(async () => { root.unmount(); });
    host.remove();
});
