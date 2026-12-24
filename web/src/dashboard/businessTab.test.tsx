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
    location: dom.window.location,
    IS_REACT_ACT_ENVIRONMENT: true,
})) {
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
}

dom.window.matchMedia = () => ({ matches: false, addEventListener: () => undefined, removeEventListener: () => undefined }) as MediaQueryList;
Object.defineProperty(dom.window.document, "visibilityState", { configurable: true, get: () => "visible" });
Object.defineProperty(globalThis, "ResizeObserver", { configurable: true, writable: true, value: class { observe() {} unobserve() {} disconnect() {} } });

const api = {
    dashboardProjects: async () => ({ source: "offline", projects: [], warnings: [] }),
    teamTeams: async () => ({ teams: [{ name: "freelancer-business" }] }),
    teamOperations: async () => ({ source: "offline", team: "freelancer-business", tasks: [], members: [], warnings: [] }),
    teamBusiness: async () => ({
        source: "empty",
        team: "freelancer-business",
        fetched_at: "2026-12-22T00:00:00Z",
        updated_at: null,
        total: 0,
        returned: 0,
        truncated: false,
        leads: [],
        roles: ["lead", "scout", "analyst", "bidder", "builder", "acceptor"].map((id) => ({
            id,
            status: "not_started",
            evidence: "",
            artifact: null,
            timestamp: null,
            human_gate: id === "bidder" ? "quote_approval_required" : null,
        })),
        warnings: [],
    }),
    failureList: async () => ({ failures: [] }),
    usageQuery: async () => ({ source: "offline", rows: [] }),
};
mock.module("../api", () => ({ api }));

const React = await import("react");
const { act } = React;
const { createRoot } = await import("react-dom/client");
const { default: Dashboard } = await import("../Dashboard.tsx");

test("Dashboard renders a Business tab button", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
        root.render(React.createElement(Dashboard, { onOpenTeam: () => undefined, onOpenPipeline: () => undefined }));
        await Promise.resolve();
    });
    const buttons = [...document.querySelectorAll("button[aria-pressed]")];
    const labels = buttons.map((b) => b.textContent?.trim().toLowerCase());
    assert.ok(
        labels.some((l) => l?.includes("business") || l?.includes("业务")),
        `expected a business tab button, got: ${labels.join(", ")}`,
    );
    await act(async () => { root.unmount(); });
    container.remove();
});

test("clicking Business tab renders the workbench role pipeline", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
        root.render(React.createElement(Dashboard, { onOpenTeam: () => undefined, onOpenPipeline: () => undefined }));
        await Promise.resolve();
    });
    const buttons = [...document.querySelectorAll("button[aria-pressed]")];
    const businessBtn = buttons.find((b) =>
        b.textContent?.trim().toLowerCase().includes("business") ||
        b.textContent?.includes("业务"),
    )!;
    assert.ok(businessBtn, "business tab button must exist");
    await act(async () => {
        businessBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
        await Promise.resolve();
        await Promise.resolve();
    });
    const roles = document.querySelectorAll("[data-role-id]");
    assert.equal(roles.length, 7, `expected 7 role cards, got ${roles.length}`);
    await act(async () => { root.unmount(); });
    container.remove();
});
