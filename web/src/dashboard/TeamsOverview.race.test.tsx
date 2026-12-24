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
    IS_REACT_ACT_ENVIRONMENT: true,
})) {
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
}

dom.window.matchMedia = () => ({ matches: false, addEventListener: () => undefined, removeEventListener: () => undefined }) as MediaQueryList;

const requests = new Map<string, { resolve: (value: any) => void; reject: (error: Error) => void }[]>();
const api = {
    teamTeams: async () => ({ teams: [{ name: "alpha" }, { name: "beta" }] }),
    teamOperations: (team: string) => new Promise((resolve, reject) => {
        const pending = requests.get(team) || [];
        pending.push({ resolve, reject });
        requests.set(team, pending);
    }),
};
mock.module("../api", () => ({ api }));

Object.defineProperty(dom.window.document, "visibilityState", { configurable: true, get: () => "visible" });

const React = await import("react");
const { act } = React;
const { createRoot } = await import("react-dom/client");
const { default: TeamsOverview } = await import("./TeamsOverview.tsx");

test("late Team failure cannot clear the newly selected Team", async () => {
    const root = createRoot(document.getElementById("root")!);
    await act(async () => { root.render(React.createElement(TeamsOverview, { onOpenTeam: () => undefined })); });
    await act(async () => { await Promise.resolve(); });
    assert.match(document.body.textContent!, /loading|加载中/);
    const select = document.querySelector("select")!;
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLSelectElement.prototype, "value")!.set!;
    await act(async () => {
        setter.call(select, "beta");
        select.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
    });
    assert.ok(requests.has("alpha"), [...requests.keys()].join(","));
    assert.ok(requests.has("beta"), [...requests.keys()].join(","));
    await act(async () => {
        requests.get("beta")![0].resolve({ source: "api", team: "beta", display_names: {}, spend: null, attempts: [], activity: [], warnings: [] });
    });
    assert.match(document.body.textContent!, /beta/);
    await act(async () => { requests.get("alpha")![0].reject(new Error("late alpha failure")); });
    assert.doesNotMatch(document.body.textContent!, /late alpha failure/);
    await act(async () => { root.unmount(); });
});

test("overlapping read failure cannot clear a newer success", async () => {
    requests.clear();
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => { root.render(React.createElement(TeamsOverview, { onOpenTeam: () => undefined })); });
    await act(async () => { await Promise.resolve(); });
    assert.equal(requests.get("alpha")!.length, 1);
    const refresh = [...host.querySelectorAll("button")].find((button) => button.getAttribute("aria-label") === "Refresh" || ["Refresh", "刷新"].includes(button.textContent || ""))!;
    await act(async () => { refresh.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    assert.equal(requests.get("alpha")!.length, 2);
    await act(async () => {
        requests.get("alpha")![1].resolve({ source: "api", team: "alpha", display_names: {}, spend: null, attempts: [], activity: [], warnings: [] });
    });
    await act(async () => { requests.get("alpha")![0].reject(new Error("older alpha failure")); });
    assert.doesNotMatch(host.textContent!, /older alpha failure/);
    await act(async () => { root.unmount(); });
    host.remove();
});
