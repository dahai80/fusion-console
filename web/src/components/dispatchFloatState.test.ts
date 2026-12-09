import test from "node:test";
import assert from "node:assert/strict";
import { classifyEventTransition, deriveFloatView, placeFloatPos, snapFloatPos } from "./dispatchFloatState.ts";
import type { DispatchRun } from "../api.ts";

function run(id: number, status: DispatchRun["status"], worker = "codex", task = "fix bug"): DispatchRun {
  return {
    id,
    worker,
    agent: worker,
    task,
    conversation_id: 1,
    user: "admin",
    status,
    started_at: "",
    finished_at: "",
    elapsed_s: 0,
    cost_usd: 0,
    tokens_in: 0,
    tokens_out: 0,
    detail: "",
    result: "",
    read: false,
  };
}

test("deriveFloatView handles loading, empty, and all-done states", () => {
  const loading = deriveFloatView(null, false);
  assert.equal(loading.tone, "wait");
  assert.equal(loading.ring, "wait");
  assert.equal(loading.icon, "clock");

  const empty = deriveFloatView([], false);
  assert.equal(empty.tone, "ok");
  assert.equal(empty.ring, "none");
  assert.equal(empty.icon, "check");
  assert.equal(empty.note, "暂无任务");

  const done = deriveFloatView([run(1, "done"), run(2, "done")], false);
  assert.equal(done.tone, "ok");
  assert.equal(done.activeBadge, 0);
  assert.equal(done.issueBadge, 0);
  assert.equal(done.progress, 0);
});

test("deriveFloatView distinguishes running vs queued-only busy states and computes batch progress", () => {
  const queuedOnly = deriveFloatView([run(1, "queued")], false);
  assert.equal(queuedOnly.tone, "busy");
  assert.equal(queuedOnly.ring, "queued");
  assert.equal(queuedOnly.icon, "clock");
  assert.equal(queuedOnly.activeBadge, 1);

  const runningWithDone = deriveFloatView([run(1, "done"), run(2, "done"), run(3, "running"), run(4, "queued")], false);
  assert.equal(runningWithDone.tone, "busy");
  assert.equal(runningWithDone.ring, "running");
  assert.equal(runningWithDone.icon, "activity");
  assert.equal(runningWithDone.activeBadge, 2);
  assert.equal(runningWithDone.issueBadge, 0);
  assert.equal(runningWithDone.progress, 0.5);
});

test("deriveFloatView enters mixed state when issues coexist with running or queued tasks", () => {
  const mixedRunning = deriveFloatView(
    [run(1, "error", "claude", "build failed"), run(2, "running", "codex", "write tests"), run(3, "done")],
    false,
  );
  assert.equal(mixedRunning.tone, "mixed");
  assert.equal(mixedRunning.ring, "running");
  assert.equal(mixedRunning.icon, "alert");
  assert.equal(mixedRunning.activeBadge, 1);
  assert.equal(mixedRunning.issueBadge, 1);
  assert.ok(mixedRunning.progress > 0.3 && mixedRunning.progress < 0.35);
  assert.equal(mixedRunning.highlights.length, 2);
  assert.equal(mixedRunning.highlights[0].status, "error");
  assert.equal(mixedRunning.highlights[1].status, "running");

  const mixedQueued = deriveFloatView([run(1, "blocked"), run(2, "queued")], false);
  assert.equal(mixedQueued.tone, "mixed");
  assert.equal(mixedQueued.ring, "queued");
  assert.equal(mixedQueued.activeBadge, 1);
  assert.equal(mixedQueued.issueBadge, 1);
});

test("deriveFloatView handles pure alert and stale overrides", () => {
  const pureAlert = deriveFloatView([run(1, "error"), run(2, "done")], false);
  assert.equal(pureAlert.tone, "alert");
  assert.equal(pureAlert.ring, "pulse");
  assert.equal(pureAlert.icon, "alert");
  assert.equal(pureAlert.activeBadge, 0);
  assert.equal(pureAlert.issueBadge, 1);

  const staleWhileRunning = deriveFloatView([run(1, "running"), run(2, "error")], true);
  assert.equal(staleWhileRunning.tone, "alert");
  assert.equal(staleWhileRunning.icon, "offline");
  assert.equal(staleWhileRunning.issueBadge, 1);
});

test("classifyEventTransition emits done bloom and alert pulse on meaningful transitions only", () => {
  const busy = deriveFloatView([run(1, "running")], false);
  const mixed = deriveFloatView([run(1, "running"), run(2, "error")], false);
  const mixed2 = deriveFloatView([run(1, "running"), run(2, "error"), run(3, "blocked")], false);
  const ok = deriveFloatView([run(1, "done")], false);
  const okEmpty = deriveFloatView([], false);

  assert.equal(classifyEventTransition(null, busy), null);
  assert.equal(classifyEventTransition(busy, ok), "done");
  assert.equal(classifyEventTransition(busy, okEmpty), null);
  assert.equal(classifyEventTransition(busy, mixed), "alert");
  assert.equal(classifyEventTransition(mixed, mixed2), "alert");
  assert.equal(classifyEventTransition(ok, ok), null);
});

test("snapFloatPos respects velocity flick and clamps bounds", () => {
  const box = { w: 400, h: 800, s: 46 };
  // Slow release on right half stays right
  assert.equal(snapFloatPos({ x: 260, y: 100 }, { vx: 0, vy: 0 }, box, 12).side, "right");
  // Brisk leftward flick from right half flips to left
  assert.equal(snapFloatPos({ x: 240, y: 100 }, { vx: -1.2, vy: 0 }, box, 12).side, "left");
  // Vertical momentum clamps within [0, 1]
  const bottom = snapFloatPos({ x: 10, y: 740 }, { vx: 0, vy: 2.5 }, box, 12);
  assert.equal(bottom.side, "left");
  assert.equal(bottom.y, 1);
});

test("placeFloatPos sits inside margins when closed and tucks ~40% past the docked edge when open", () => {
  const box = { w: 400, h: 800, s: 46 };
  const rightClosed = placeFloatPos({ side: "right", y: 0 }, box, 16, false);
  assert.deepEqual(rightClosed, { x: 338, y: 16 });

  const rightTucked = placeFloatPos({ side: "right", y: 0 }, box, 16, true);
  assert.equal(rightTucked.x, 400 - 46 + 18);
  assert.equal(rightTucked.y, 16);

  const leftClosed = placeFloatPos({ side: "left", y: 0.5 }, box, 13, false);
  assert.equal(leftClosed.x, 13);

  const leftTucked = placeFloatPos({ side: "left", y: 0.5 }, box, 13, true);
  assert.equal(leftTucked.x, -18);
  assert.equal(leftTucked.y, leftClosed.y);
});
