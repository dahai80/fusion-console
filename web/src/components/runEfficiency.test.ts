import test from "node:test";
import assert from "node:assert/strict";
import { tokensOf, verdictOf } from "./runEfficiency.ts";

const row = (attempt: number, status: string, usage?: Record<string, unknown>) => ({
  attempt,
  status,
  usage,
});

test("tokensOf reads the ledger breakdown and bare fallbacks", () => {
  assert.equal(tokensOf({ prompt_tokens: 100, completion_tokens: 40, total_tokens: 140 }), 140);
  assert.equal(tokensOf({ total_tokens: 500 }), 500);
  assert.equal(tokensOf({ tokens_spent: 900 }), 900);
  assert.equal(tokensOf({ input_tokens: 10, output_tokens: 5 }), 15);
  assert.equal(tokensOf({}), null);
  assert.equal(tokensOf(null), null);
});

test("single completed attempt is clean", () => {
  assert.deepEqual(verdictOf([row(1, "completed", { total_tokens: 400 })]), { kind: "clean" });
});

test("no completed attempt gives no verdict", () => {
  assert.deepEqual(verdictOf([row(1, "failed")]), { kind: "none" });
});

test("heavy rework crosses the alarm ratio", () => {
  const v = verdictOf([
    row(1, "failed", { total_tokens: 132_000 }),
    row(2, "completed", { total_tokens: 16_298 }),
  ]);
  assert.equal(v.kind, "rework");
  if (v.kind === "rework") {
    assert.ok(v.ratio > 0.5);
    assert.equal(v.failed, 1);
    assert.equal(v.wasted, 132_000);
    assert.equal(v.unknownWaste, false);
  }
});

test("failed attempt with unknown usage is never called clean", () => {
  const v = verdictOf([
    row(1, "failed"),
    row(2, "completed", { total_tokens: 66_170 }),
  ]);
  assert.equal(v.kind, "failed");
  if (v.kind === "failed") {
    assert.deepEqual(v.attempts, [1]);
    assert.equal(v.unknownWaste, true);
    assert.equal(v.wasted, 0);
  }
});

test("small measured rework stays under the notice threshold", () => {
  const v = verdictOf([
    row(1, "failed", { total_tokens: 100 }),
    row(2, "completed", { total_tokens: 9_900 }),
  ]);
  assert.equal(v.kind, "failed");
  if (v.kind === "failed") {
    assert.equal(v.unknownWaste, false);
    assert.equal(v.wasted, 100);
  }
});

test("capped status counts as failed, not deliverable", () => {
  const v = verdictOf([
    row(1, "capped", { total_tokens: 50_000 }),
    row(2, "completed", { total_tokens: 5_000 }),
  ]);
  assert.equal(v.kind, "rework");
  if (v.kind === "rework") assert.equal(v.failed, 1);
});

test("repeated completed attempts count as rework, never clean", () => {
  const v = verdictOf([
    row(1, "completed", { total_tokens: 40_000 }),
    row(2, "completed", { total_tokens: 20_000 }),
  ]);
  assert.equal(v.kind, "rework");
  if (v.kind === "rework") {
    assert.equal(v.failed, 1);
    assert.equal(v.wasted, 40_000);
    assert.equal(v.unknownWaste, false);
  }
});
