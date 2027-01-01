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
    HTMLInputElement: dom.window.HTMLInputElement,
    HTMLTextAreaElement: dom.window.HTMLTextAreaElement,
    HTMLSelectElement: dom.window.HTMLSelectElement,
    Node: dom.window.Node,
    IS_REACT_ACT_ENVIRONMENT: true,
})) {
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
}
dom.window.matchMedia = () => ({ matches: false, addEventListener: () => undefined, removeEventListener: () => undefined }) as MediaQueryList;

type Deferred = { resolve: (v: unknown) => void; reject: (e: Error) => void };
const queue: Record<string, Deferred[]> = { thread: [], learning: [] };
const calls: Record<string, unknown[]> = {
    draft: [], update: [], markSent: [], refine: [], revise: [], outcome: [], rollback: [], append: [],
};
const api = {
    getSalesThread: (_canonicalId: string) => new Promise((resolve, reject) => { queue.thread.push({ resolve, reject }); }),
    getSalesLearning: (_capability: string) => new Promise((resolve, reject) => { queue.learning.push({ resolve, reject }); }),
    appendSalesMessage: (body: unknown) => { calls.append.push(body); return Promise.resolve({ id: "9", thread_id: 1, direction: "inbound", created_at: "t", duplicate: false }); },
    draftSalesReply: (body: unknown) => { calls.draft.push(body); return Promise.resolve({ draft_id: "1", capability: "negotiation", playbook_id: "negotiation-default", body: "GENERATED REPLY BODY", generated_body: "GENERATED REPLY BODY", version: 1, source: "generated", requires_requote: false, requote_reason: "", stale: false, sent_at: "" }); },
    updateSalesReply: (body: unknown) => { calls.update.push(body); return Promise.resolve({ draft_id: "1", capability: "negotiation", playbook_id: "negotiation-default", body: "EDITED REPLY BODY", generated_body: "GENERATED REPLY BODY", version: 2, source: "edited", requires_requote: false, requote_reason: "", stale: false, sent_at: "" }); },
    markSalesReplySent: (body: unknown) => { calls.markSent.push(body); return Promise.resolve({ operator_attestation: true, message_id: "5", sent_at: "t" }); },
    refineSalesPitch: (body: unknown) => { calls.refine.push(body); return Promise.resolve({ revision_id: 2, revision: 2, kind: "refine", amount: 100, currency: "USD", duration_days: 7, negotiation_only: false, approved_by: "", created_at: "t" }); },
    reviseSalesQuote: (body: unknown) => { calls.revise.push(body); return Promise.resolve({ revision_id: 3, revision: 3, kind: "commercial", amount: 120, currency: "USD", duration_days: 8, negotiation_only: false, approved_by: "op", created_at: "t" }); },
    recordSalesOutcome: (body: unknown) => { calls.outcome.push(body); return Promise.resolve({ outcome_id: "1", canonical_id: "freelancer:1", outcome: "completed" }); },
    rollbackSalesLearning: (body: unknown) => { calls.rollback.push(body); return Promise.resolve({ rolled_back: true }); },
};
mock.module("../api", () => ({ api }));

const React = await import("react");
const { act } = React;
const { createRoot } = await import("react-dom/client");
const { default: SalesCopilotPanel } = await import("./SalesCopilotPanel.tsx");
const { default: SalesLearningPanel } = await import("./SalesLearningPanel.tsx");
const { salesPrefillPitch } = await import("../sales/sales.ts");

beforeEach(() => {
    queue.thread = [];
    queue.learning = [];
    for (const k of Object.keys(calls)) calls[k] = [];
});

function panelLead(extra: Record<string, unknown> = {}) {
    return {
        canonical_id: "freelancer:100",
        quote: { amount: 100, currency: "USD", duration_days: 7, pitch: "REVISION PITCH", revision_id: 4 },
        analysis: { quote_suggestion: { pitch: "LEGACY SUGGESTION PITCH", amount: 90 } },
        ...extra,
    };
}

async function renderPanel(lead = panelLead(), enabled = true, onPitchRefined?: () => void) {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => {
        root.render(React.createElement(SalesCopilotPanel, { lead, enabled, onPitchRefined }));
    });
    await act(async () => { await Promise.resolve(); });
    return { host, root };
}

function click(node: Element) {
    return act(async () => { node.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
}

async function resolveThread(value: unknown) {
    const pending = queue.thread.shift();
    if (!pending) throw new Error("no pending thread request");
    await act(async () => { pending.resolve(value); await Promise.resolve(); });
}

function setInputValue(input: Element, value: string) {
    const proto = input instanceof dom.window.HTMLTextAreaElement
        ? dom.window.HTMLTextAreaElement.prototype
        : dom.window.HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value")!.set!;
    setter.call(input, value);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

const draft = () => ({
    draft_id: "1", capability: "negotiation", playbook_id: "negotiation-default",
    body: "GENERATED REPLY BODY", generated_body: "GENERATED REPLY BODY", version: 1,
    source: "generated", requires_requote: false, requote_reason: "", stale: false, sent_at: "",
});

test("offline note shows when integration disabled", async () => {
    const { host, root } = await renderPanel(panelLead(), false);
    assert.ok(host.querySelector('[data-testid="sales-offline"]'), "offline note must render");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("thread lists messages with directions", async () => {
    const { host, root } = await renderPanel();
    const pending = queue.thread.shift()!;
    await act(async () => {
        pending.resolve({
            canonical_id: "freelancer:100",
            messages: [
                { id: "1", thread_id: 1, direction: "inbound", body: "CLIENT MESSAGE", upstream_message_id: "", created_at: "t1" },
                { id: "2", thread_id: 1, direction: "outbound", body: "MY MESSAGE", upstream_message_id: "", created_at: "t2" },
            ],
            drafts: [],
        });
    });
    const thread = host.querySelector('[data-testid="sales-thread"]');
    assert.ok(thread, "thread view must render");
    assert.ok(thread!.querySelector('[data-testid="sales-message-inbound"]'), "inbound message visible");
    assert.ok(thread!.textContent!.includes("CLIENT MESSAGE"));
    assert.ok(thread!.querySelector('[data-testid="sales-message-outbound"]'), "outbound message visible");
    assert.ok(thread!.textContent!.includes("MY MESSAGE"));
    await act(async () => { root.unmount(); });
    host.remove();
});

test("draft reply shows generated body, playbook and version", async () => {
    const { host, root } = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [] });
    const cap = host.querySelector('[data-testid="sales-capability"]') as HTMLSelectElement;
    await act(async () => {
        cap.value = "negotiation";
        cap.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
    });
    await click(host.querySelector('[data-testid="sales-draft-btn"]')!);
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [draft()] });
    assert.equal(calls.draft.length, 1);
    assert.deepEqual((calls.draft[0] as { canonical_id: string; capability: string }).canonical_id, "freelancer:100");
    assert.equal((calls.draft[0] as { capability: string }).capability, "negotiation");
    await act(async () => { await Promise.resolve(); });
    assert.ok(host.textContent!.includes("GENERATED REPLY BODY"), "generated body rendered");
    assert.ok(host.textContent!.includes("negotiation-default"), "playbook rendered");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("edit bumps source to edited with a version counter", async () => {
    const { host, root } = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [draft()] });
    const box = host.querySelector('[data-testid="sales-edit-box"]') as HTMLTextAreaElement;
    assert.ok(box, "persistent edit box must render for an unsent draft");
    await act(async () => { setInputValue(box, "EDITED REPLY BODY"); });
    await click(host.querySelector('[data-testid="sales-edit-save"]')!);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.update.length, 1);
    const body = calls.update[0] as { draft_id: string; body: string; expected_version: number };
    assert.equal(body.draft_id, "1");
    assert.equal(body.body, "EDITED REPLY BODY");
    assert.equal(body.expected_version, 1);
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), body: "EDITED REPLY BODY", generated_body: "GENERATED REPLY BODY", version: 2, source: "edited" }] });
    assert.ok(host.querySelector('[data-testid="sales-draft-source-edited"]'), "edited badge rendered");
    assert.ok(host.querySelector('[data-testid="sales-draft-version"]')!.textContent!.includes("2"), "version 2 shown");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("mark sent gated on requote and staleness, sends expected_version", async () => {
    const { host, root } = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), requires_requote: true, requote_reason: "budget mismatch" }] });
    const gated = host.querySelector('[data-testid="sales-mark-sent"]') as HTMLButtonElement;
    assert.ok(gated, "mark sent visible");
    assert.equal(gated.disabled, true, "mark sent disabled while requote required");
    assert.ok(host.querySelector('[data-testid="sales-requote-banner"]'), "requote banner shows");
    await act(async () => { root.unmount(); });
    host.remove();

    const stale = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), stale: true }] });
    assert.equal((stale.host.querySelector('[data-testid="sales-mark-sent"]') as HTMLButtonElement).disabled, true, "mark sent disabled while stale");
    await act(async () => { stale.root.unmount(); });
    stale.host.remove();

    const clean = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [draft()] });
    const btn = clean.host.querySelector('[data-testid="sales-mark-sent"]') as HTMLButtonElement;
    assert.equal(btn.disabled, false, "clean draft is sendable");
    await click(btn);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.markSent.length, 1);
    assert.equal((calls.markSent[0] as { draft_id: string; expected_version: number }).expected_version, 1);
    await act(async () => { clean.root.unmount(); });
    clean.host.remove();
});

test("requote clears after revise with an approver prompt and refine resets approval", async () => {
    let refined = 0;
    const { host, root } = await renderPanel(panelLead(), true, () => { refined++; });
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), requires_requote: true, requote_reason: "budget mismatch" }] });
    await click(host.querySelector('[data-testid="sales-requote-open"]')!);
    const amount = host.querySelector('[data-testid="sales-revise-amount"]') as HTMLInputElement;
    const approver = host.querySelector('[data-testid="sales-revise-approver"]') as HTMLInputElement;
    await act(async () => {
        setInputValue(amount, "120");
        setInputValue(approver, "op");
    });
    await click(host.querySelector('[data-testid="sales-revise-submit"]')!);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.revise.length, 1);
    const revise = calls.revise[0] as { canonical_id: string; amount: number; approved_by: string; base_revision_id: number };
    assert.equal(revise.amount, 120);
    assert.equal(revise.approved_by, "op");
    assert.equal(revise.canonical_id, "freelancer:100");
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.update.length, 1, "requote flag cleared through reply update");
    const upd = calls.update[0] as { requires_requote: boolean; requote_resolution: string };
    assert.equal(upd.requires_requote, false);
    assert.ok(upd.requote_resolution.length > 0);
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [draft()] });
    await click(host.querySelector('[data-testid="sales-refine-btn"]')!);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.refine.length, 1);
    assert.equal((calls.refine[0] as { base_revision_id: number }).base_revision_id, 4, "refine pins the current revision");
    assert.equal(refined, 1, "refine must signal the workbench to reset bid approval");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("prefill prefers the sales revision pitch over the legacy suggestion", () => {
    assert.equal(salesPrefillPitch(panelLead() as never), "REVISION PITCH");
    assert.equal(salesPrefillPitch(panelLead({ quote: null }) as never), "LEGACY SUGGESTION PITCH");
    assert.equal(salesPrefillPitch(panelLead({ quote: null, analysis: null }) as never), "");
});

test("mark sent gated when the draft binds an older quote revision", async () => {
    const { host, root } = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), quote_revision_id: 3 }] });
    const gated = host.querySelector('[data-testid="sales-mark-sent"]') as HTMLButtonElement;
    assert.equal(gated.disabled, true, "draft bound to revision 3 while the lead sits on revision 4 must not send");
    await act(async () => { root.unmount(); });
    host.remove();

    const bound = await renderPanel();
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), quote_revision_id: 4 }] });
    const ok = bound.host.querySelector('[data-testid="sales-mark-sent"]') as HTMLButtonElement;
    assert.equal(ok.disabled, false, "draft bound to the current revision stays sendable");
    await act(async () => { bound.root.unmount(); });
    bound.host.remove();
});

test("requote and outcome derive currency from the lead quote", async () => {
    const lead = panelLead({ quote: { amount: 100, currency: "EUR", duration_days: 7, pitch: "P", revision_id: 4 } });
    const { host, root } = await renderPanel(lead);
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [{ ...draft(), requires_requote: true, requote_reason: "budget mismatch" }] });
    await click(host.querySelector('[data-testid="sales-requote-open"]')!);
    await act(async () => { setInputValue(host.querySelector('[data-testid="sales-revise-amount"]') as HTMLInputElement, "120"); });
    await click(host.querySelector('[data-testid="sales-revise-submit"]')!);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.revise.length, 1);
    assert.equal((calls.revise[0] as { currency: string }).currency, "EUR");
    await resolveThread({ canonical_id: "freelancer:100", messages: [], drafts: [draft()] });
    await click(host.querySelector('[data-testid="sales-outcome-open"]')!);
    await act(async () => { setInputValue(host.querySelector('[data-testid="sales-outcome-amount"]') as HTMLInputElement, "130"); });
    await click(host.querySelector('[data-testid="sales-outcome-submit"]')!);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.outcome.length, 1);
    assert.equal((calls.outcome[0] as { actual_currency: string }).actual_currency, "EUR");
    await act(async () => { root.unmount(); });
    host.remove();
});

test("learning panel shows calibration and gates rollback on eligible outcomes", async () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(SalesLearningPanel, { enabled: true })); });
    await act(async () => { await Promise.resolve(); });
    const baselinePending = queue.learning.shift()!;
    await act(async () => {
        baselinePending.resolve({ capability: "discovery", state: "baseline", sample_size: 3, excluded: 2 });
    });
    assert.ok(host.querySelector('[data-testid="sales-learning-state"]')!.textContent!.includes("baseline"));
    const rollback = host.querySelector('[data-testid="sales-rollback-btn"]') as HTMLButtonElement;
    assert.ok(rollback, "rollback control visible");
    assert.equal(rollback.disabled, true, "baseline state has no profile to roll back to");
    assert.ok(host.textContent!.includes("3"), "sample size rendered");
    assert.ok(host.textContent!.includes("2"), "excluded count rendered");
    await act(async () => { root.unmount(); });
    host.remove();

    const host2 = document.createElement("div");
    document.body.append(host2);
    const root2 = createRoot(host2);
    await act(async () => { root2.render(React.createElement(SalesLearningPanel, { enabled: true })); });
    await act(async () => { await Promise.resolve(); });
    await act(async () => {
        queue.learning.shift()!.resolve({
            capability: "discovery", state: "calibrated", profile_id: "7", sample_size: 20, excluded: 1,
            calibration: { amount_ratio: 1.2, duration_ratio: 1.15, margin_floor_pct: 30, explanation: "median drift with margin floor" },
        });
    });
    assert.ok(host2.querySelector('[data-testid="sales-learning-calibration"]'), "calibration summary rendered");
    assert.ok(host2.textContent!.includes("median drift with margin floor"));
    const rb = host2.querySelector('[data-testid="sales-rollback-btn"]') as HTMLButtonElement;
    assert.equal(rb.disabled, false, "calibrated profile is a rollback target");
    await click(rb);
    await act(async () => { await Promise.resolve(); });
    assert.equal(calls.rollback.length, 1);
    const rbBody = calls.rollback[0] as { capability: string; profile_id: string };
    assert.equal(rbBody.capability, "discovery");
    assert.equal(rbBody.profile_id, "7");
    await act(async () => { root2.unmount(); });
    host2.remove();
});
