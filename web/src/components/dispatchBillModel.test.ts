import test from "node:test";
import assert from "node:assert/strict";
import { gatewayLine, verdictOf } from "./dispatchBillModel.ts";
import type { DispatchBillAttempt } from "../api.ts";

const att = (attempt: number, status: DispatchBillAttempt["status"], tokens_in: number, tokens_out = 0): DispatchBillAttempt => ({
  id: attempt,
  attempt,
  status,
  started_at: "2026-12-09T01:00:00Z",
  finished_at: "2026-12-09T01:01:00Z",
  elapsed_s: 60,
  cost_usd: 0,
  tokens_in,
  tokens_out,
});

test("single done attempt is clean", () => {
  assert.deepEqual(verdictOf([att(1, "done", 1000)], 1000), { kind: "clean" });
});

test("two done attempts count as rework, never clean", () => {
  const v = verdictOf([att(1, "done", 3000), att(2, "done", 2000)], 5000);
  assert.equal(v.kind, "rework");
  if (v.kind === "rework") {
    assert.equal(v.priorCount, 1);
    assert.equal(v.failed, 0);
    assert.equal(v.wasted, 3000);
  }
});

test("settled failed/blocked work item reports wasted tokens", () => {
  const v = verdictOf([att(1, "blocked", 36777, 2103)], 38880);
  assert.deepEqual(v, {
    kind: "unsettled_fail",
    failed: 1,
    wasted: 38880,
    unknownWaste: false,
  });
});

test("in-progress work item still has no verdict", () => {
  assert.deepEqual(verdictOf([att(1, "error", 0), att(2, "running", 0)], 0), { kind: "none" });
});

test("gatewayLine breaks down brain and worker spend", () => {
  const line = gatewayLine({
    source: "gateway",
    brain: { requests: 2, input_tokens: 1000, output_tokens: 200, cached_tokens: 0 },
    worker: { requests: 5, input_tokens: 8000, output_tokens: 1000, cached_tokens: 0 },
    attempts: {},
  });
  assert.equal(line, "网关 7 请求 · 10,200 tokens（大脑 1,200 · 执行器 9,000）。");
});
