import assert from "node:assert/strict";
import { test } from "node:test";
import { budgetPercent, formatMemberName, formatActivityTime, isOperationsForTeam, taskCounts, memberWorkload, createTeamReadGuard } from "./operations.ts";

test("percentage with no budget stays finite", () => {
  assert.equal(budgetPercent(0, 0), null);
  assert.equal(budgetPercent(10, 0), null);
  assert.equal(budgetPercent(5, 10), 50);
});

test("task counts include terminal and queued states", () => {
  assert.deepEqual(taskCounts([]), { queued: 0, running: 0, done: 0, failed: 0, cancelled: 0 });
  assert.equal(taskCounts([{ status: "running" }, { status: "pending" }]).running, 1);
});

test("unknown activity time is not the Unix epoch", () => {
  assert.equal(formatActivityTime(null), "Unknown time");
  assert.match(formatActivityTime("2026-12-22T01:00:00Z"), /2026/);
});

test("Team switching rejects stale responses from the previous selection", () => {
  assert.equal(isOperationsForTeam({ team: "alpha" }, "beta"), false);
  assert.equal(isOperationsForTeam({ team: "beta" }, "beta"), true);
});

test("latest Team read owns both successes and failures until invalidated", () => {
  const guard = createTeamReadGuard();
  const first = guard.begin();
  assert.equal(guard.current(first), true);
  guard.invalidate();
  assert.equal(guard.current(first), false);
  const second = guard.begin();
  assert.equal(guard.current(first), false);
  assert.equal(guard.current(second), true);
});
