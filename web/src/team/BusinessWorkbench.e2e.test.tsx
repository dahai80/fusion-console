import { test, mock, beforeEach } from "bun:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { setLangPref } from "../i18n";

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

const calls: Record<string, unknown[]> = {
    bid: [], awardCheck: [], builderRun: [], builderRework: [], acceptorRun: [],
    deliveryBuild: [], deliveryConfirm: [], close: [],
};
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
    teamBusiness: () => Promise.resolve({ ...emptyResponse }),
    teamBusinessAdvance: () => Promise.resolve({ results: [], errors: [] }),
    teamBusinessReject: () => Promise.resolve({ results: [] }),
    teamBusinessRework: () => Promise.resolve({ archived_version: "v001" }),
    teamBusinessHistory: () => Promise.resolve({ versions: [] }),
    teamBusinessRetro: () => Promise.resolve({ rows: [], categories: [] }),
    businessGatesPending: () => Promise.resolve({ approvals: [], count: 0 }),
    teamBusinessBid: (body: unknown) => { calls.bid.push(body); return Promise.resolve({ canonical_id: "x", stage: "bid_submitted", bid_id: 9001, status: "active" }); },
    teamBusinessAwardCheck: (canonical_id: string) => { calls.awardCheck.push(canonical_id); return Promise.resolve({ canonical_id, stage: "awarded", bid_status: "awarded" }); },
    teamBusinessBuilderRun: (canonical_id: string) => { calls.builderRun.push(canonical_id); return Promise.resolve({ canonical_id, stage: "builder_done", status: "builder_done", version: "v001" }); },
    teamBusinessBuilderRework: (body: unknown) => { calls.builderRework.push(body); return Promise.resolve({ canonical_id: "x", stage: "building" }); },
    teamBusinessAcceptorRun: (body: { canonical_id: string; light: boolean }) => { calls.acceptorRun.push(body); return Promise.resolve({ canonical_id: body.canonical_id, stage: "accepted", status: "accepted" }); },
    teamBusinessDeliveryBuild: (canonical_id: string) => { calls.deliveryBuild.push(canonical_id); return Promise.resolve({ canonical_id, stage: "accepted", version: "v001" }); },
    teamBusinessDeliveryConfirm: (body: unknown) => { calls.deliveryConfirm.push(body); return Promise.resolve({ canonical_id: "x", stage: "delivery_verification", message_id: 42, notification_only: true }); },
    teamBusinessClose: (body: unknown) => { calls.close.push(body); return Promise.resolve({ canonical_id: "x", stage: "closed" }); },
};
mock.module("../api", () => ({ api }));

const React = await import("react");
const { act } = React;
const { createRoot } = await import("react-dom/client");
const { default: BusinessWorkbench } = await import("./BusinessWorkbench.tsx");

const baseRoles = ["lead", "scout", "analyst", "bidder", "builder", "acceptor"].map((id) => ({
    id, status: "recorded", evidence: "e", recorded_at: "2026-12-23T12:00:00Z", artifact: null,
}));

const emptyResponse = {
    source: "api", team: "freelancer-business", fetched_at: "2026-12-23T12:00:00Z",
    updated_at: null, total: 0, returned: 0, truncated: false, leads: [], roles: baseRoles, cards: [], warnings: [],
};

beforeEach(() => {
    setLangPref("en");
    for (const key of Object.keys(calls)) calls[key] = [];
});

function lead(stage: string, extra: Record<string, unknown> = {}) {
    return {
        canonical_id: `freelancer:${Math.floor(Math.random() * 1e6)}`,
        platform: "Freelancer",
        project_id: 1,
        title: "Demo lead",
        description: "",
        url: null,
        currency: "USD",
        budget: null,
        jobs: [],
        status: "open",
        bid_stats: null,
        collected_at: null,
        updated_at: null,
        stage,
        project_dir: "freelancer_1_demo-lead",
        sources: [{ kind: "api", raw_file: null, raw_sha256: null, observed_at: null }],
        ...extra,
    };
}

function quoteDrafted() {
    return lead("quote_drafted", {
        quote: {
            status: "drafted", submission: "pending", amount: 250, currency: "USD",
            duration_days: 7, approved_by: "operator", drafted_at: "2026-12-23T12:00:00Z",
        },
        analysis: {
            fit_tier: "A", fit_score: 90, recommendation: "go", summary: "s",
            analyzed_at: "2026-12-23T12:00:00Z",
            quote_suggestion: { amount: 250, currency: "USD", duration_days: 7, estimated_cost: 100, pitch: "p", rationale: "r" },
        },
    });
}

function response(leads: ReturnType<typeof lead>[]) {
    return {
        source: "api", team: "freelancer-business", fetched_at: "2026-12-23T12:01:00Z",
        updated_at: "2026-12-23T12:00:00Z",
        total: leads.length, returned: leads.length, truncated: false,
        leads, roles: baseRoles, cards: [], warnings: [],
    };
}

async function render(leads: ReturnType<typeof lead>[]) {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(BusinessWorkbench, { team: "freelancer-business" })); });
    for (let i = 0; i < 5; i++) {
        await act(async () => { await Promise.resolve(); });
    }
    return { host, root };
}

async function renderWith(leads: ReturnType<typeof lead>[]) {
    api.teamBusiness = () => Promise.resolve(response(leads));
    return render(leads);
}

function setInputValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
    return act(async () => {
        const proto = el instanceof dom.window.HTMLTextAreaElement
            ? dom.window.HTMLTextAreaElement.prototype
            : dom.window.HTMLInputElement.prototype;
        Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
        el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    });
}

function click(el: Element) {
    return act(async () => { el.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
}

function selectFirstLead(host: HTMLElement) {
    const row = host.querySelector("[data-business-queue] button")!;
    return click(row);
}

test("quote_drafted lead shows a bid submission form gated by an explicit confirm checkbox", async () => {
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]');
    assert.ok(actions, "stage action group must be visible");
    const bidButton = actions!.querySelector('[data-testid="bid-submit"]') as HTMLButtonElement;
    assert.ok(bidButton, "Submit bid button must be visible");
    assert.equal(bidButton.disabled, true, "bid submit disabled until confirm checked");
    const confirmBox = actions!.querySelector('[data-testid="bid-confirm"]') as HTMLInputElement;
    assert.ok(confirmBox, "explicit bid confirmation checkbox must be present");
    await click(confirmBox);
    const bidButton2 = host.querySelector('[data-testid="bid-submit"]') as HTMLButtonElement;
    assert.equal(bidButton2.disabled, false, "bid submit enabled after confirm");
    await act(async () => { root.unmount(); });
});

test("submitting a bid calls teamBusinessBid with the quoted payload and approver", async () => {
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]')!;
    await setInputValue(actions.querySelector('[data-testid="bid-approver"]') as HTMLInputElement, "operator");
    await setInputValue(actions.querySelector('[data-testid="bid-cost"]') as HTMLInputElement, "50");
    await click(actions.querySelector('[data-testid="bid-confirm"]')!);
    await click(host.querySelector('[data-testid="bid-submit"]')!);
    assert.equal(calls.bid.length, 1, "teamBusinessBid called exactly once");
    const body = calls.bid[0] as Record<string, unknown>;
    assert.equal(typeof body.canonical_id, "string", "canonical_id present in payload");
    assert.ok((body.canonical_id as string).length > 0, "canonical_id non-empty");
    assert.equal(body.approved, true, "approved flag true");
    assert.equal(body.approved_by, "operator");
    assert.equal(body.amount, 250);
    assert.equal(body.duration_days, 7);
    assert.equal(body.estimated_cost, 50);
    assert.equal(typeof body.pitch, "string");
    await act(async () => { root.unmount(); });
});

test("bidder panel prefills estimated cost from the analyst suggestion and computes profit", async () => {
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]')!;
    const costInput = actions.querySelector('[data-testid="bid-cost"]') as HTMLInputElement;
    assert.equal(costInput.value, "100", "cost prefilled from analyst estimated_cost");
    await setInputValue(actions.querySelector('[data-testid="bid-approver"]') as HTMLInputElement, "operator");
    await click(actions.querySelector('[data-testid="bid-confirm"]')!);
    const profit = host.querySelector('[data-testid="bid-profit"]')!;
    assert.ok(profit.textContent!.includes("125"), `net profit should show 125 (250*0.9-100), got ${profit.textContent}`);
    const margin = host.querySelector('[data-testid="bid-margin"]')!;
    assert.ok(margin.textContent!.includes("50"), `net margin should show 50%, got ${margin.textContent}`);
    await click(host.querySelector('[data-testid="bid-submit"]')!);
    assert.equal(calls.bid.length, 1, "teamBusinessBid called once");
    assert.equal((calls.bid[0] as Record<string, unknown>).estimated_cost, 100);
    await act(async () => { root.unmount(); });
});

test("lead queue sorts by fit score and budget amount", async () => {
    const lowFit = lead("analyzed", { canonical_id: "freelancer:11", budget: { minimum: 100, maximum: 200 }, analysis: { fit_score: 2, fit_tier: "weak", recommendation: "skip", summary: "s", analyzed_at: "2026-12-23T12:00:00Z" } });
    const highFitLowBudget = lead("analyzed", { canonical_id: "freelancer:12", budget: { minimum: 50, maximum: 80 }, analysis: { fit_score: 8, fit_tier: "strong", recommendation: "go", summary: "s", analyzed_at: "2026-12-23T12:00:00Z" } });
    const midAll = lead("analyzed", { canonical_id: "freelancer:13", budget: { minimum: 300, maximum: 500 }, analysis: { fit_score: 5, fit_tier: "medium", recommendation: "go", summary: "s", analyzed_at: "2026-12-23T12:00:00Z" } });
    const { host, root } = await renderWith([lowFit, highFitLowBudget, midAll]);
    await selectFirstLead(host);
    const order = () => Array.from(host.querySelectorAll("[data-business-queue] [data-lead-id]")).map((el) => el.getAttribute("data-lead-id"));
    // default: evidence order unchanged
    assert.deepEqual(order(), ["freelancer:11", "freelancer:12", "freelancer:13"]);
    // sort by fit score desc
    const fitBtn = host.querySelector('[data-testid="lead-sort-fit"]');
    assert.ok(fitBtn, "fit sort control must render");
    await click(fitBtn!);
    assert.deepEqual(order(), ["freelancer:12", "freelancer:13", "freelancer:11"]);
    // sort by budget midpoint desc
    await click(host.querySelector('[data-testid="lead-sort-budget"]')!);
    assert.deepEqual(order(), ["freelancer:13", "freelancer:11", "freelancer:12"]);
    // back to evidence order
    await click(host.querySelector('[data-testid="lead-sort-stage"]')!);
    assert.deepEqual(order(), ["freelancer:11", "freelancer:12", "freelancer:13"]);
    await act(async () => { root.unmount(); });
});

test("workbench shows retro quote-vs-actual category table", async () => {
    api.teamBusinessRetro = () => Promise.resolve({
        rows: [{ canonical_id: "freelancer:2001", title: "Proofread books", category: "Writing & Content", currency: "USD", quote_amount: 25000, estimated_cost: 4200, actual_cost_usd: 1.25, duration_seconds: 3600 }],
        categories: [{ category: "Writing & Content", count: 1, quote_currency: "USD", total_quote: 25000, avg_estimated_cost: 4200, avg_actual_cost_usd: 1.25 }],
    });
    const { host, root } = await renderWith([]);
    await act(async () => { await Promise.resolve(); });
    const panel = host.querySelector('[data-testid="retro-panel"]');
    assert.ok(panel, "retro panel must render");
    assert.ok(panel.textContent!.includes("Writing & Content"), `category visible, got ${panel.textContent}`);
    assert.ok(panel.textContent!.includes("25000"), `total quote visible, got ${panel.textContent}`);
    assert.ok(panel.textContent!.includes("1.25"), `avg actual cost visible, got ${panel.textContent}`);
    await act(async () => { root.unmount(); });
});

test("bidder panel computes net profit after a configurable platform fee", async () => {
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]')!;
    const feeInput = actions.querySelector('[data-testid="bid-fee"]') as HTMLInputElement;
    assert.ok(feeInput, "platform fee input must be present");
    assert.equal(feeInput.value, "10", "platform fee defaults to 10%");
    await setInputValue(actions.querySelector('[data-testid="bid-approver"]') as HTMLInputElement, "operator");
    await click(actions.querySelector('[data-testid="bid-confirm"]')!);
    const profit = host.querySelector('[data-testid="bid-profit"]')!;
    assert.ok(profit.textContent!.includes("125"), `net profit should be 125 (250*0.9-100), got ${profit.textContent}`);
    const margin = host.querySelector('[data-testid="bid-margin"]')!;
    assert.ok(margin.textContent!.includes("50"), `net margin should be 50%, got ${margin.textContent}`);
    await setInputValue(feeInput, "20");
    const profit2 = host.querySelector('[data-testid="bid-profit"]')!;
    assert.ok(profit2.textContent!.includes("100"), `net profit should be 100 (250*0.8-100), got ${profit2.textContent}`);
    await act(async () => { root.unmount(); });
});

test("bid submit without estimated cost shows an inline error next to the form", async () => {
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]')!;
    await setInputValue(actions.querySelector('[data-testid="bid-approver"]') as HTMLInputElement, "operator");
    await setInputValue(actions.querySelector('[data-testid="bid-cost"]') as HTMLInputElement, "");
    await click(actions.querySelector('[data-testid="bid-confirm"]')!);
    await click(host.querySelector('[data-testid="bid-submit"]')!);
    const inline = host.querySelector('[data-testid="bid-error"]')!;
    assert.ok(inline.textContent!.length > 0, "inline bid error must be rendered");
    assert.equal(calls.bid.length, 0, "no bid call without cost");
    await act(async () => { root.unmount(); });
});

test("bid submit shows the server error inline when the API fails", async () => {
    api.teamBusinessBid = (body: unknown) => { calls.bid.push(body); return Promise.reject(new Error("freelancer api /api/users/0.1/self/: 401 NOT_AUTHENTICATED")); };
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]')!;
    await setInputValue(actions.querySelector('[data-testid="bid-cost"]') as HTMLInputElement, "50");
    await click(actions.querySelector('[data-testid="bid-confirm"]')!);
    await click(host.querySelector('[data-testid="bid-submit"]')!);
    const inline = host.querySelector('[data-testid="bid-error"]')!;
    assert.ok(inline.textContent!.includes("401"), `inline error should carry server message, got ${inline.textContent}`);
    await act(async () => { root.unmount(); });
});

test("bid submit shows a spinner while pending and inline success after resolve", async () => {
    let release!: (v: unknown) => void;
    api.teamBusinessBid = (body: unknown) => { calls.bid.push(body); return new Promise((resolve) => { release = resolve; }); };
    const { host, root } = await renderWith([quoteDrafted()]);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]')!;
    await setInputValue(actions.querySelector('[data-testid="bid-cost"]') as HTMLInputElement, "50");
    await setInputValue(actions.querySelector('[data-testid="bid-approver"]') as HTMLInputElement, "operator");
    await click(actions.querySelector('[data-testid="bid-confirm"]')!);
    await click(host.querySelector('[data-testid="bid-submit"]')!);
    const pending = host.querySelector('[data-testid="bid-submit"]') as HTMLButtonElement;
    assert.equal(pending.disabled, true, "submit disabled while pending");
    assert.ok(pending.querySelector(".animate-spin"), "spinner visible while pending");
    release({ canonical_id: "x", stage: "bid_submitted", bid_id: 9001, status: "active" });
    await act(async () => { await Promise.resolve(); });
    const result = host.querySelector('[data-testid="bid-result"]')!;
    assert.ok(result.textContent!.includes("9001"), `inline success must carry bid id, got ${result.textContent}`);
    await act(async () => { root.unmount(); });
});

test("bid_submitted lead shows Check award which calls the award-check route", async () => {
    const { host, root } = await renderWith([lead("bid_submitted")]);
    await selectFirstLead(host);
    const check = host.querySelector('[data-testid="award-check"]') as HTMLButtonElement;
    assert.ok(check, "Check award button must be visible");
    await click(check);
    assert.equal(calls.awardCheck.length, 1);
    await act(async () => { root.unmount(); });
});

test("builder_done lead shows Run Acceptor (light toggle) and builder rework", async () => {
    const { host, root } = await renderWith([lead("builder_done")]);
    await selectFirstLead(host);
    const acceptBtn = host.querySelector('[data-testid="acceptor-run"]') as HTMLButtonElement;
    assert.ok(acceptBtn, "Run Acceptor button must be visible");
    const lightBox = host.querySelector('[data-testid="acceptor-light"]') as HTMLInputElement;
    assert.ok(lightBox, "light mode toggle must be visible");
    assert.equal(lightBox.checked, false, "light mode defaults off");
    await click(lightBox);
    await click(host.querySelector('[data-testid="acceptor-run"]')!);
    assert.equal(calls.acceptorRun.length, 1, "acceptor run called once");
    const lightArg = (calls.acceptorRun[0] as Record<string, unknown>).light;
    assert.equal(lightArg, true, "light flag passed");
    const rework = host.querySelector('[data-testid="builder-rework"]') as HTMLButtonElement;
    assert.ok(rework, "builder rework affordance must be visible");
    await setInputValue(host.querySelector('[data-testid="builder-rework-reason"]') as HTMLInputElement, "summary incomplete");
    await click(host.querySelector('[data-testid="builder-rework"]')!);
    assert.equal(calls.builderRework.length, 1);
    assert.equal((calls.builderRework[0] as Record<string, unknown>).reason, "summary incomplete");
    await act(async () => { root.unmount(); });
});

test("accepted lead requires delivery message plus explicit confirm before confirm is enabled", async () => {
    const { host, root } = await renderWith([lead("accepted")]);
    await selectFirstLead(host);
    const build = host.querySelector('[data-testid="delivery-build"]') as HTMLButtonElement;
    assert.ok(build, "Build package button must be visible");
    const confirmBtn = host.querySelector('[data-testid="delivery-confirm"]') as HTMLButtonElement;
    assert.ok(confirmBtn, "Confirm delivery button must be visible");
    assert.equal(confirmBtn.disabled, true, "delivery confirm disabled until message + confirm");
    await setInputValue(host.querySelector('[data-testid="delivery-message"]') as HTMLTextAreaElement, "Package attached, please review.");
    await click(host.querySelector('[data-testid="delivery-confirm-box"]')!);
    const confirmBtn2 = host.querySelector('[data-testid="delivery-confirm"]') as HTMLButtonElement;
    assert.equal(confirmBtn2.disabled, false, "delivery confirm enabled after message + confirm");
    await click(confirmBtn2);
    assert.equal(calls.deliveryConfirm.length, 1);
    const body = calls.deliveryConfirm[0] as Record<string, unknown>;
    assert.equal(body.confirmed, true);
    assert.equal(body.message, "Package attached, please review.");
    await act(async () => { root.unmount(); });
});

test("message confirmation renders notification-only truth and keeps explicit per-project authorization", async () => {
    const { host, root } = await renderWith([lead("accepted")]);
    await selectFirstLead(host);
    const message = host.querySelector('[data-testid="delivery-message"]') as HTMLTextAreaElement;
    const confirmBox = host.querySelector('[data-testid="delivery-confirm-box"]') as HTMLInputElement;
    assert.ok(message, "per-project message text area must remain visible");
    assert.ok(confirmBox, "explicit delivery authorization checkbox must remain visible");
    assert.equal(confirmBox.checked, false, "authorization must never default to checked");
    await setInputValue(message, "Please review the attached package.");
    await click(confirmBox);
    await click(host.querySelector('[data-testid="delivery-confirm"]')!);
    const notice = host.querySelector('[data-testid="delivery-notification-result"]');
    assert.ok(notice, "notification result must be visible");
    assert.ok(notice.textContent!.includes("Notification sent; formal delivery requires verification"), `wrong delivery result: ${notice.textContent}`);
    assert.ok(!host.textContent!.includes("Delivery message sent to employer (#42)"), "message id and delivered-style notice must not be shown");
    assert.equal(host.querySelector('[data-testid="delivery-retry"]'), null, "no automatic message retry action");
    assert.equal(host.querySelector('[data-testid="delivery-upload"]'), null, "no invented upload action");
    await act(async () => { root.unmount(); });
});

test("legacy delivered-without-proof lead shows verification badge and cannot employer-accept close", async () => {
    const { host, root } = await renderWith([lead("delivered", { delivery_facts: { message_status: "sent", message_id: 7, package_sha256: "abc", formal_submission_status: "unverified", verification_status: "historical_review_required" } })]);
    await selectFirstLead(host);
    const badge = host.querySelector('[data-testid="delivery-verification-badge"]');
    assert.ok(badge, "legacy delivery verification badge must be visible");
    assert.ok(badge.textContent!.includes("Historical delivery verification required"), `wrong verification badge: ${badge.textContent}`);
    const outcome = host.querySelector('[data-testid="close-outcome"]') as HTMLSelectElement;
    assert.ok(outcome, "close form must remain for local disposition");
    assert.equal(outcome.value, "manual", "unverified legacy delivery cannot default to employer acceptance");
    const acceptedOption = outcome.querySelector('option[value="employer_accepted"]') as HTMLOptionElement;
    assert.equal(acceptedOption.disabled, true, "employer acceptance must be disabled without formal evidence");
    await setInputValue(host.querySelector('[data-testid="close-reason"]') as HTMLInputElement, "local operator disposition only");
    await click(host.querySelector('[data-testid="close-submit"]')!);
    assert.equal(calls.close.length, 1, "manual close remains available");
    assert.equal((calls.close[0] as Record<string, unknown>).outcome, "manual");
    assert.equal(host.textContent!.includes("message_id"), false, "raw message_id must not be shown");
    await act(async () => { root.unmount(); });
});

test("delivery_verification lead has no employer acceptance or resend controls", async () => {
    const { host, root } = await renderWith([lead("delivery_verification", { delivery_facts: { message_status: "unknown", message_id: 0, package_sha256: "abc", formal_submission_status: "unverified", verification_status: "verification_required" } })]);
    await selectFirstLead(host);
    assert.ok(host.querySelector('[data-testid="delivery-verification-badge"]'), "verification status badge must render");
    const outcome = host.querySelector('[data-testid="close-outcome"]') as HTMLSelectElement;
    assert.equal(outcome.value, "manual");
    assert.equal((outcome.querySelector('option[value="employer_accepted"]') as HTMLOptionElement).disabled, true);
    assert.equal(host.querySelector('[data-testid="delivery-confirm"]'), null, "no message resend from verification stage");
    await act(async () => { root.unmount(); });
});

test("legacy delivered-without-proof close keeps local disposition visible in success copy", async () => {
    const { host, root } = await renderWith([lead("delivered", { delivery_facts: { message_status: "sent", message_id: 7, package_sha256: "abc", formal_submission_status: "unverified", verification_status: "historical_review_required", verification_owner: "operator", verification_due_at: "2026-12-25T00:00:00Z" } })]);
    await selectFirstLead(host);
    await setInputValue(host.querySelector('[data-testid="close-reason"]') as HTMLInputElement, "local operator disposition only");
    await click(host.querySelector('[data-testid="close-submit"]')!);
    assert.equal(calls.close.length, 1);
    assert.ok(host.textContent!.includes("Closed as local disposition only"), `manual close result must not imply employer acceptance: ${host.textContent}`);
    await act(async () => { root.unmount(); });
});

test("rejected lead shows no stage actions", async () => {
    const { host, root } = await renderWith([lead("rejected", { rejected: { canonical_id: "x", rejected_at: "t", rejected_by: "op", reason: "no fit", last_stage: "analyzed", last_version: "v001" } })]);
    const rejectedCard = [...host.querySelectorAll("[data-role-id]")].find((c) => c.getAttribute("data-role-id") === "rejected")!;
    await click(rejectedCard);
    await selectFirstLead(host);
    const actions = host.querySelector('[data-testid="stage-actions"]');
    assert.equal(actions, null, "no stage action group for rejected leads");
    await act(async () => { root.unmount(); });
});

test("builder and acceptor role cards count real post-bid stages", async () => {
    const leads = [
        lead("awarded"),
        lead("building"),
        lead("builder_done"),
        lead("accepted"),
        lead("delivered"),
        lead("closed"),
        lead("quote_drafted", { quote: { status: "drafted", submission: "pending", amount: 1, currency: "USD", duration_days: 3, approved_by: "op", drafted_at: "t" } }),
    ];
    const { host, root } = await renderWith(leads);
    // Locale-independent: the role flow grid is the parent of every data-role-id card.
    const firstCard = host.querySelector("[data-role-id]")!;
    const flow = firstCard.parentElement!;
    const builderCard = [...flow.querySelectorAll("[data-role-id]")].find((c) => c.getAttribute("data-role-id") === "builder")!;
    const acceptorCard = [...flow.querySelectorAll("[data-role-id]")].find((c) => c.getAttribute("data-role-id") === "acceptor")!;
    assert.match(builderCard.textContent!, /3/, "builder card counts awarded+building+builder_done");
    assert.match(acceptorCard.textContent!, /1/, "acceptor card counts builder_done");
    assert.doesNotMatch(host.textContent!, /Not implemented this round|本轮未实现/);
    // builder filter tab shows the real builder-stage leads
    await click(builderCard);
    const queue = host.querySelector('[data-business-queue="filtered"]')!;
    assert.match(queue.textContent!, /freelancer:/, "builder filter lists leads");
    await act(async () => { root.unmount(); });
});

test("clicked role card gets a visible selected background", async () => {
    const { host, root } = await renderWith([lead("quote_drafted", { quote: { status: "drafted", submission: "pending", amount: 1, currency: "USD", duration_days: 3, approved_by: "op", drafted_at: "t" } })]);
    const flow = host.querySelector("[data-role-id]")!.parentElement!;
    const bidderCard = [...flow.querySelectorAll("[data-role-id]")].find((c) => c.getAttribute("data-role-id") === "bidder")!;
    await click(bidderCard);
    assert.equal(bidderCard.getAttribute("aria-pressed"), "true");
    assert.ok(
        bidderCard.className.includes("bg-indigo-600"),
        `selected card must carry the solid dark background, got: ${bidderCard.className}`,
    );
    const scoutCard = [...flow.querySelectorAll("[data-role-id]")].find((c) => c.getAttribute("data-role-id") === "scout")!;
    assert.ok(
        !scoutCard.className.includes("bg-indigo-600"),
        "unselected card must not carry the selected background",
    );
    await act(async () => { root.unmount(); });
});

test("clicking a lead exposes persistent accessible selection across fit bands", async () => {
    const low = lead("scouted", {
        canonical_id: "freelancer:101",
        title: "First lead",
        analysis: { fit_tier: "weak", fit_score: 2, recommendation: "pass", summary: "s", analyzed_at: "t" },
    });
    const high = lead("scouted", {
        canonical_id: "freelancer:102",
        title: "Second lead",
        analysis: { fit_tier: "strong", fit_score: 8, recommendation: "go", summary: "s", analyzed_at: "t" },
    });
    const { host, root } = await renderWith([low, high]);
    const first = host.querySelector('[data-lead-id="freelancer:101"]')!;
    const second = host.querySelector('[data-lead-id="freelancer:102"]')!;
    const firstButton = first.querySelector("button")!;
    const secondButton = second.querySelector("button")!;
    assert.equal(firstButton.getAttribute("aria-pressed"), "true");
    assert.equal(secondButton.getAttribute("aria-pressed"), "false");
    await click(secondButton);
    assert.equal(firstButton.getAttribute("aria-pressed"), "false");
    assert.equal(secondButton.getAttribute("aria-pressed"), "true");
    for (const row of [first, second]) {
        const selected = row === second;
        assert.equal(row.getAttribute("data-selected"), String(selected));
        assert.equal(Boolean(row.querySelector("[data-lead-selection-indicator]")), selected);
        assert.equal(row.className.includes("ring-2"), selected);
        assert.equal(row.className.includes("border-indigo-400"), selected);
    }
    assert.ok(first.className.includes("bg-zinc-100"));
    assert.ok(second.className.includes("bg-emerald-50"));
    await act(async () => { root.unmount(); });
});

test("queue and detail display the official platform separately from acquisition evidence", async () => {
    const emailLead = lead("scouted", {
        canonical_id: "freelancer_email:one@example",
        title: "Email lead",
        platform: "Freelancer",
        sources: [{ kind: "email", raw_file: null, raw_sha256: null, observed_at: null }],
    });
    const futureLead = lead("scouted", {
        canonical_id: "example:42",
        title: "Future platform lead",
        platform: "Example",
    });
    const { host, root } = await renderWith([emailLead, futureLead]);
    const emailRow = host.querySelector('[data-lead-id="freelancer_email:one@example"]')!;
    const futureRow = host.querySelector('[data-lead-id="example:42"]')!;
    assert.equal(emailRow.querySelector("[data-lead-platform]")?.textContent, "Freelancer");
    assert.equal(futureRow.querySelector("[data-lead-platform]")?.textContent, "Example");
    assert.ok(!emailRow.textContent?.includes("Freelancer Email"));
    assert.equal(host.querySelector("[data-detail-platform]")?.textContent, "Freelancer");
    assert.match(host.textContent!, /Source kind: email/);
    await act(async () => { root.unmount(); });
});

test("lead card background follows the fit score band", async () => {
    const leads = [
        lead("scouted", { analysis: { fit_tier: "weak", fit_score: 2, recommendation: "pass", summary: "s", analyzed_at: "t" } }),
        lead("scouted", { analysis: { fit_tier: "medium", fit_score: 5, recommendation: "go", summary: "s", analyzed_at: "t" } }),
        lead("scouted", { analysis: { fit_tier: "strong", fit_score: 8, recommendation: "go", summary: "s", analyzed_at: "t" } }),
        lead("scouted"),
    ];
    const { host, root } = await renderWith(leads);
    const cards = [...host.querySelectorAll("[data-business-queue] [data-fit-band]")];
    assert.equal(cards.length, 4, `expected one band per lead card, got ${cards.length}`);
    const bands = cards.map((c) => c.getAttribute("data-fit-band"));
    assert.deepEqual(bands, ["low", "mid", "high", "none"]);
    assert.ok(cards[0].className.includes("bg-zinc-100"), `low band must be gray: ${cards[0].className}`);
    assert.ok(cards[1].className.includes("bg-amber-50"), `mid band must be amber: ${cards[1].className}`);
    assert.ok(cards[2].className.includes("bg-emerald-50"), `high band must be green: ${cards[2].className}`);
    await act(async () => { root.unmount(); });
});

test("lead queue page size defaults to 30, follows the selector, and persists", async () => {
    dom.window.localStorage.removeItem("fusion-console.businessPageSize");
    const seen: Array<Record<string, unknown>> = [];
    api.teamBusiness = (_team: string, opts: Record<string, unknown>) => { seen.push({ ...opts }); return Promise.resolve(response([lead("scouted")])); };
    const { host, root } = await render([]);
    assert.equal(seen[0]?.limit, 10, `first read must request 10 per page, got ${JSON.stringify(seen[0])}`);
    assert.equal(seen[0]?.offset, 0);
    const sel = host.querySelector("select[data-testid='page-size']") as HTMLSelectElement;
    assert.ok(sel, "page size selector missing");
    await act(async () => {
        Object.getOwnPropertyDescriptor(dom.window.HTMLSelectElement.prototype, "value")!.set!.call(sel, "50");
        sel.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
    });
    for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
    const last = seen[seen.length - 1];
    assert.equal(last?.limit, 50, `selector change must refetch with limit 50, got ${JSON.stringify(last)}`);
    assert.equal(last?.offset, 0, "changing page size must reset to the first page");
    assert.equal(dom.window.localStorage.getItem("fusion-console.businessPageSize"), "50");
    await act(async () => { root.unmount(); });
    const again = await render([]);
    assert.equal(seen[seen.length - 1]?.limit, 50, "page size must persist across mounts");
    await act(async () => { again.root.unmount(); });
    dom.window.localStorage.removeItem("fusion-console.businessPageSize");
});

test("pending gate renders approve and deny on a pre-quote gated lead row", async () => {
    const gated = lead("", { title: "Gated lead" });
    api.teamBusiness = () => Promise.resolve(response([gated]));
    api.businessGatesPending = () => Promise.resolve({
        approvals: [{
            id: 77, ref: "apr-test77", subject_type: "g1_quote", subject_hash: "h77",
            action: "quote-approve", status: "pending", requested_at: "2026-12-30T12:16:29Z",
            lead: { lead_id: "l1", canonical_id: gated.canonical_id, title: "Gated lead" },
        }],
        count: 1,
    });
    const { host, root } = await render([gated]);
    assert.ok(host.querySelector('[data-testid="gate-approve-77"]'), "approve button missing on pre-quote gated lead");
    assert.ok(host.querySelector('[data-testid="gate-deny-77"]'), "deny button missing on pre-quote gated lead");
    await act(async () => { root.unmount(); });
});

test("empty-stage gated lead is visible in the Scout card", async () => {
    const gated = lead("", { title: "Gated lead" });
    const { host, root } = await renderWith([gated]);
    const flow = [...host.querySelectorAll("[aria-label]")].find((node) => ["Freelancer role flow", "Freelancer 角色流程"].includes(node.getAttribute("aria-label") || ""))!;
    const scoutCard = [...flow.querySelectorAll("[data-role-id]")].find((c) => c.getAttribute("data-role-id") === "scout")!;
    assert.match(scoutCard.textContent!, /1\D*in stage|1\D*在阶段/, "scout card pending count must include the empty-stage lead");
    await act(async () => { root.unmount(); });
});
