import test from "node:test";
import assert from "node:assert/strict";
import { parseSSEFrame, streamCoworkRun } from "./api.ts";

test("cowork GET stream exposes a durable reconnect state between EOF and retry", async (t) => {
  const originalFetch = globalThis.fetch;
  const originalWindow = globalThis.window;
  t.after(() => {
    globalThis.fetch = originalFetch;
    Object.defineProperty(globalThis, "window", { value: originalWindow, configurable: true });
  });
  Object.defineProperty(globalThis, "window", { value: { dispatchEvent() {} }, configurable: true });
  let releaseRetry;
  const retry = new Promise((resolve) => { releaseRetry = resolve; });
  let calls = 0;
  globalThis.fetch = async () => {
    calls++;
    if (calls === 1) {
      return new Response("id: 1\nevent: job_state\ndata: {\"job_id\":\"job-1\",\"run_state\":\"RUNNING\",\"event_seq\":1}\n\n", {
        headers: { "Content-Type": "text/event-stream" },
      });
    }
    return new Response("id: 2\nevent: job_state\ndata: {\"job_id\":\"job-1\",\"run_state\":\"SUCCEEDED\",\"event_seq\":2}\n\n", {
      headers: { "Content-Type": "text/event-stream" },
    });
  };
  let reconnecting;
  const stateChanged = new Promise((resolve) => { reconnecting = resolve; });
  const stream = streamCoworkRun("job-1", () => {}, {
    onState: (state) => { if (state === "reconnecting") reconnecting(); },
    retryDelay: () => retry,
  });
  await stateChanged;
  releaseRetry();
  await stream;
  assert.equal(calls, 2);
});

test("cowork GET stream exposes connection state while the first request hangs", async (t) => {
  const originalFetch = globalThis.fetch;
  const originalWindow = globalThis.window;
  t.after(() => {
    globalThis.fetch = originalFetch;
    Object.defineProperty(globalThis, "window", { value: originalWindow, configurable: true });
  });
  Object.defineProperty(globalThis, "window", { value: { dispatchEvent() {} }, configurable: true });
  let pendingFetch;
  const pending = new Promise((resolve) => { pendingFetch = resolve; });
  globalThis.fetch = (_path, init) => {
    init?.signal?.addEventListener("abort", () => pendingFetch(new Response("", { headers: { "Content-Type": "text/event-stream" } })), { once: true });
    return pending;
  };
  const states = [];
  const ctl = new AbortController();
  const stream = streamCoworkRun("job-1", () => {}, {
    onState: (state) => states.push(state),
    signal: ctl.signal,
  });
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.deepEqual(states, ["connecting"]);
  ctl.abort();
  await stream;
  pendingFetch(new Response("", { headers: { "Content-Type": "text/event-stream" } }));
});

test("SSE parser preserves named events, IDs, multiline data, comments and CRLF", () => {
  const frame = parseSSEFrame(": heartbeat\r\nid: 12\r\nevent: text_delta\r\ndata: {\"text\":\"hello\", \r\ndata: \"agent_id\":\"lead\"}\r\n\r\nnext");
  assert.deepEqual(frame, {
    consumed: ": heartbeat\r\nid: 12\r\nevent: text_delta\r\ndata: {\"text\":\"hello\", \r\ndata: \"agent_id\":\"lead\"}\r\n\r\n".length,
    event: { id: "12", event: "text_delta", data: "{\"text\":\"hello\", \n\"agent_id\":\"lead\"}" },
  });
  assert.equal(parseSSEFrame("id: 1\nevent: text_delta\n"), null);
});

test("cowork GET stream suppresses every replayed event ID after reconnect", async (t) => {
  const originalFetch = globalThis.fetch;
  const originalWindow = globalThis.window;
  t.after(() => {
    globalThis.fetch = originalFetch;
    Object.defineProperty(globalThis, "window", { value: originalWindow, configurable: true });
  });
  Object.defineProperty(globalThis, "window", { value: { dispatchEvent() {} }, configurable: true });
  let calls = 0;
  globalThis.fetch = async () => {
    calls++;
    if (calls === 1) {
      return new Response("id: 1\ndata: {\"text\":\"first\"}\n\nid: 2\ndata: {\"text\":\"second\"}\n\n", {
        headers: { "Content-Type": "text/event-stream" },
      });
    }
    return new Response("id: 1\ndata: {\"text\":\"first\"}\n\nid: 3\ndata: {\"job_id\":\"job-1\",\"run_state\":\"SUCCEEDED\",\"event_seq\":3}\n\n", {
      headers: { "Content-Type": "text/event-stream" },
    });
  };
  const events = [];
  await streamCoworkRun("job-1", (event) => events.push(event.data), { retryDelay: () => 0 });
  assert.deepEqual(events.map((event) => event.text || event.run_state), ["first", "second", "SUCCEEDED"]);
});

test("cowork GET stream reconnects with Last-Event-ID and exposes connection state", async (t) => {
  const originalFetch = globalThis.fetch;
  const originalWindow = globalThis.window;
  t.after(() => {
    globalThis.fetch = originalFetch;
    Object.defineProperty(globalThis, "window", { value: originalWindow, configurable: true });
  });
  Object.defineProperty(globalThis, "window", { value: { dispatchEvent() {} }, configurable: true });
  const requests = [];
  let calls = 0;
  globalThis.fetch = async (path, init) => {
    requests.push({ path, init });
    calls++;
    if (calls === 1) {
      return new Response("id: 1\nevent: text_delta\ndata: {\"text\":\"first\"}\n\n", {
        headers: { "Content-Type": "text/event-stream" },
      });
    }
    return new Response("id: 2\nevent: job_state\ndata: {\"job_id\":\"job-1\",\"run_state\":\"SUCCEEDED\",\"event_seq\":2}\n\n", {
      headers: { "Content-Type": "text/event-stream" },
    });
  };
  const events = [];
  const states = [];
  await streamCoworkRun("job-1", (event) => events.push(event), {
    onState: (state) => states.push(state),
    retryDelay: () => 0,
    maxReconnects: 2,
  });
  assert.deepEqual(events.map((event) => event.data.text || event.data.run_state), ["first", "SUCCEEDED"]);
  assert.equal(requests.length, 2);
  assert.equal(requests[1].init.headers["Last-Event-ID"], "1");
  assert.ok(states.includes("reconnecting"));
  assert.equal(states.at(-1), "connected");
});
