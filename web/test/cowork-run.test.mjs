import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { chromium } from "playwright-core";
import { createServer } from "vite";

let vite;
let browser;
before(async () => {
  vite = await createServer({ root: new URL("..", import.meta.url).pathname, server: { host: "127.0.0.1", port: 0, hmr: false } });
  await vite.listen();
  browser = await chromium.launch();
});
after(async () => {
  await browser?.close();
  await vite?.close();
});

test("work page controls a live cowork run after reconnect", async (t) => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
  const page = await context.newPage();
  t.after(() => context.close());
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const requests = [];
  let events = 0;
  const run = {
    job_id: "job-1", run_state: "WAITING_HUMAN_APPROVAL", event_seq: 2,
    pending_approvals: [{ approval_id: "approval-1", job_id: "job-1", version: 2, tool_name: "Bash" }],
  };
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    requests.push({ path, method: route.request().method(), body: route.request().postDataJSON?.() });
    if (path === "/api/me") return route.fulfill({ json: { user: "admin" } });
    if (path === "/api/settings/providers") return route.fulfill({ json: { providers: [{ id: "gateway", type: "gateway", enabled: true }] } });
    if (path === "/api/dispatches") return route.fulfill({ json: { dispatches: [], unread_by_conv: {} } });
    if (path === "/api/conversations") return route.fulfill({ json: { conversations: [{ ID: 1, Title: "Cowork", Kind: "chat", User: "admin", AgentName: "", Workdir: "", CreatedAt: "" }] } });
    if (path === "/api/conversations/1/messages") return route.fulfill({ json: { messages: [{ ID: 1, ConvID: 1, Role: "assistant", Content: "Waiting", Meta: "{}", CreatedAt: "", job_id: "job-1", artifact_ids: [], Run: run }] } });
    if (path === "/api/conversations/1/turn") return route.fulfill({ json: { turn: null } });
    if (path === "/api/cowork/run/job-1") return route.fulfill({ json: { run } });
    if (path === "/api/cowork/run/job-1/cancel") return route.fulfill({ json: { run: { ...run, run_state: "CANCELLED" } } });
    if (path === "/api/cowork/run/job-1/events") {
      if (events++ === 0) {
        return route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: `id: 2\nevent: job_state\ndata: ${JSON.stringify(run)}\n\n` });
      }
      return new Promise((resolve) => route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: "" }).then(resolve));
    }
    if (path === "/api/cowork/approvals/pending") return route.fulfill({ json: { approvals: run.pending_approvals } });
    if (path === "/api/cowork/approvals/approval-1") return route.fulfill({ status: 409, json: { error: "approval changed; refresh required", code: "version_conflict" } });
    return route.fulfill({ json: {} });
  });
  const { address, port } = vite.httpServer.address();
  await page.goto(`http://${address}:${port}/`);
  await page.getByText("Cowork", { exact: true }).click();
  await page.getByRole("button", { name: "Approve", exact: true }).waitFor();
  await page.getByRole("button", { name: "Cancel task", exact: true }).click();
  await page.getByRole("button", { name: "Approve", exact: true }).click();
  assert.ok(requests.some((r) => r.path === "/api/cowork/run/job-1/cancel" && r.method === "POST"));
  assert.ok(requests.some((r) => r.path === "/api/cowork/approvals/approval-1" && r.body?.expected_version === 2));
  await page.getByText("approval changed; refresh required", { exact: true }).waitFor();
  assert.ok(requests.some((r) => r.path === "/api/cowork/approvals/pending"));
  assert.deepEqual(errors, []);
});

test("switching conversations aborts the old cowork stream without a false error", async (t) => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
  const page = await context.newPage();
  t.after(() => context.close());
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const run = { job_id: "job-1", run_state: "RUNNING", event_seq: 1, pending_approvals: [] };
  let streamAborted;
  const aborted = new Promise((resolve) => { streamAborted = resolve; });
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/me") return route.fulfill({ json: { user: "admin" } });
    if (path === "/api/settings/providers") return route.fulfill({ json: { providers: [{ id: "gateway", type: "gateway", enabled: true }] } });
    if (path === "/api/dispatches") return route.fulfill({ json: { dispatches: [], unread_by_conv: {} } });
    if (path === "/api/conversations") return route.fulfill({ json: { conversations: [
      { ID: 1, Title: "Cowork", Kind: "chat", User: "admin", AgentName: "", Workdir: "", CreatedAt: "" },
      { ID: 2, Title: "Other", Kind: "chat", User: "admin", AgentName: "", Workdir: "", CreatedAt: "" },
    ] } });
    if (path === "/api/conversations/1/messages") return route.fulfill({ json: { messages: [{ ID: 1, ConvID: 1, Role: "assistant", Content: "Working", Meta: "{}", CreatedAt: "", job_id: "job-1", artifact_ids: [], Run: run }] } });
    if (path === "/api/conversations/2/messages") return route.fulfill({ json: { messages: [] } });
    if (path === "/api/conversations/1/turn" || path === "/api/conversations/2/turn") return route.fulfill({ json: { turn: null } });
    if (path === "/api/cowork/run/job-1/events") {
      await aborted;
      return route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: "" });
    }
    return route.fulfill({ json: {} });
  });
  await page.addInitScript(() => {
    window.coworkAbort = new Promise((resolve) => {
      const nativeFetch = window.fetch;
      window.fetch = (path, init) => {
        if (String(path).includes("/api/cowork/run/job-1/events")) {
          init?.signal?.addEventListener("abort", resolve, { once: true });
        }
        return nativeFetch(path, init);
      };
    });
  });
  const { address, port } = vite.httpServer.address();
  await page.goto(`http://${address}:${port}/`);
  await page.getByText("Cowork", { exact: true }).click();
  await page.getByText("job-1 · RUNNING", { exact: false }).waitFor();
  await page.getByText("Other", { exact: true }).click();
  const didAbort = await page.evaluate(() => Promise.race([
    window.coworkAbort.then(() => true),
    new Promise((resolve) => setTimeout(() => resolve(false), 3000)),
  ]));
  streamAborted();
  assert.equal(didAbort, true, "old cowork GET must be aborted when its conversation closes");
  await page.getByText("Cowork", { exact: true }).click();
  await page.getByText("job-1 · RUNNING", { exact: false }).waitFor();
  await page.getByText("This operation was aborted", { exact: false }).waitFor({ state: "hidden", timeout: 1000 });
  assert.deepEqual(errors, []);
});

test("work page visibly reconnects and resumes the last cowork event", async (t) => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
  const page = await context.newPage();
  t.after(() => context.close());
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const requests = [];
  let eventAttempts = 0;
  let releaseTerminal;
  const terminal = new Promise((resolve) => { releaseTerminal = resolve; });
  const run = { job_id: "job-1", run_state: "RUNNING", event_seq: 4, pending_approvals: [] };
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    requests.push({ path, lastEventID: route.request().headers()["last-event-id"] });
    if (path === "/api/me") return route.fulfill({ json: { user: "admin" } });
    if (path === "/api/settings/providers") return route.fulfill({ json: { providers: [{ id: "gateway", type: "gateway", enabled: true }] } });
    if (path === "/api/dispatches") return route.fulfill({ json: { dispatches: [], unread_by_conv: {} } });
    if (path === "/api/conversations") return route.fulfill({ json: { conversations: [{ ID: 1, Title: "Cowork", Kind: "chat", User: "admin", AgentName: "", Workdir: "", CreatedAt: "" }] } });
    if (path === "/api/conversations/1/messages") return route.fulfill({ json: { messages: [{ ID: 1, ConvID: 1, Role: "assistant", Content: "Working", Meta: "{}", CreatedAt: "", job_id: "job-1", artifact_ids: [], Run: run }] } });
    if (path === "/api/conversations/1/turn") return route.fulfill({ json: { turn: null } });
    if (path === "/api/cowork/run/job-1/events") {
      eventAttempts++;
      if (eventAttempts === 1) {
        return route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: `id: 4\nevent: job_state\ndata: ${JSON.stringify(run)}\n\n` });
      }
      await terminal;
      const done = { ...run, run_state: "SUCCEEDED", event_seq: 5 };
      return route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: `id: 5\nevent: job_state\ndata: ${JSON.stringify(done)}\n\n` });
    }
    return route.fulfill({ json: {} });
  });
  const { address, port } = vite.httpServer.address();
  await page.goto(`http://${address}:${port}/`);
  await page.getByText("Cowork", { exact: true }).click();
  await page.getByText("job-1 · RUNNING", { exact: false }).waitFor();
  await page.getByText("Connection lost, reconnecting", { exact: false }).waitFor();
  assert.equal(eventAttempts, 2, JSON.stringify(requests));
  assert.equal(requests.filter((r) => r.path === "/api/cowork/run/job-1/events")[1]?.lastEventID, "4");
  releaseTerminal();
  // Terminal state hides the live run bar (nothing left to cancel); the
  // stream must stop without opening a third events request.
  await page.getByText("Cowork run", { exact: false }).waitFor({ state: "hidden" });
  assert.equal(eventAttempts, 2);
  assert.deepEqual(errors, []);
});

test("run bar labels the run state and shows run artifacts", async (t) => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
  const page = await context.newPage();
  t.after(() => context.close());
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const run = {
    job_id: "job-1", run_state: "WAITING_HUMAN_APPROVAL", event_seq: 1, pending_approvals: [],
    artifacts: [{ artifact_id: "a-1", name: "report.md", media_type: "text/markdown", size: 12 }],
  };
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/me") return route.fulfill({ json: { user: "admin" } });
    if (path === "/api/settings/providers") return route.fulfill({ json: { providers: [{ id: "gateway", type: "gateway", enabled: true }] } });
    if (path === "/api/dispatches") return route.fulfill({ json: { dispatches: [], unread_by_conv: {} } });
    if (path === "/api/conversations") return route.fulfill({ json: { conversations: [{ ID: 1, Title: "Cowork", Kind: "chat", User: "admin", AgentName: "", Workdir: "", CreatedAt: "" }] } });
    if (path === "/api/conversations/1/messages") return route.fulfill({ json: { messages: [{ ID: 1, ConvID: 1, Role: "assistant", Content: "Working", Meta: "{}", CreatedAt: "", job_id: "job-1", artifact_ids: [], Run: run }] } });
    if (path === "/api/conversations/1/turn") return route.fulfill({ json: { turn: null } });
    if (path === "/api/cowork/run/job-1/events") {
      return route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: `id: 1\nevent: job_state\ndata: ${JSON.stringify(run)}\n\n` });
    }
    return route.fulfill({ json: {} });
  });
  const { address, port } = vite.httpServer.address();
  await page.goto(`http://${address}:${port}/`);
  await page.getByText("Cowork", { exact: true }).click();
  await page.getByText("Waiting for approval", { exact: false }).waitFor();
  await page.getByText("report.md", { exact: false }).waitFor();
  assert.deepEqual(errors, []);
});

test("cowork stream failure fails visible instead of spinning forever", async (t) => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: "en-US" });
  const page = await context.newPage();
  t.after(() => context.close());
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const run = { job_id: "job-1", run_state: "RUNNING", event_seq: 1, pending_approvals: [] };
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/me") return route.fulfill({ json: { user: "admin" } });
    if (path === "/api/settings/providers") return route.fulfill({ json: { providers: [{ id: "gateway", type: "gateway", enabled: true }] } });
    if (path === "/api/dispatches") return route.fulfill({ json: { dispatches: [], unread_by_conv: {} } });
    if (path === "/api/conversations") return route.fulfill({ json: { conversations: [{ ID: 1, Title: "Cowork", Kind: "chat", User: "admin", AgentName: "", Workdir: "", CreatedAt: "" }] } });
    if (path === "/api/conversations/1/messages") return route.fulfill({ json: { messages: [{ ID: 1, ConvID: 1, Role: "assistant", Content: "Working", Meta: "{}", CreatedAt: "", job_id: "job-1", artifact_ids: [], Run: run }] } });
    if (path === "/api/conversations/1/turn") return route.fulfill({ json: { turn: null } });
    if (path === "/api/cowork/run/job-1/events") return route.fulfill({ status: 502, json: { error: "cowork daemon unreachable" } });
    return route.fulfill({ json: {} });
  });
  const { address, port } = vite.httpServer.address();
  await page.goto(`http://${address}:${port}/`);
  await page.getByText("Cowork", { exact: true }).click();
  await page.getByText("cowork daemon unreachable", { exact: false }).waitFor();
  assert.deepEqual(errors, []);
});
