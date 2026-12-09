import type { DispatchBillAttempt, DispatchBillGateway } from "../api";

import { tl } from "../i18n";
// Pure verdict & formatting helpers for DispatchBill so rework detection and
// gateway brain/worker attribution are unit-tested independently of React.

export const REWORK_NOTICE = 0.2;
export const REWORK_ALARM = 0.5;

export function usageUnknown(a: DispatchBillAttempt): boolean {
  return a.status === "queued" || a.status === "running" ||
    (a.status === "error" && (a.tokens_in || 0) + (a.tokens_out || 0) === 0);
}

export function attemptTokens(a: DispatchBillAttempt): number {
  return (a.tokens_in || 0) + (a.tokens_out || 0);
}

export function fmtNum(n: number): string {
  return n.toLocaleString("en-US");
}

export type DispatchVerdict =
  | { kind: "clean" }
  | { kind: "none" }
  | { kind: "rework"; ratio: number; priorCount: number; failed: number; wasted: number; unknownWaste: boolean }
  | { kind: "failed"; attempts: number[]; wasted: number; unknownWaste: boolean }
  | { kind: "unsettled_fail"; failed: number; wasted: number; unknownWaste: boolean };

// verdictOf: last done attempt is the deliverable; every other attempt counts
// as rework (including re-running a previously done attempt, never falsely
// calling multi-attempt work "一次到位"). Settled all-failed/blocked items
// report their total wasted spend instead of hiding the verdict.
export function verdictOf(attempts: DispatchBillAttempt[], total: number): DispatchVerdict {
  const done = attempts.filter((a) => a.status === "done");
  if (done.length === 0) {
    const active = attempts.some((a) => a.status === "queued" || a.status === "running");
    const failedRuns = attempts.filter((a) => a.status === "error" || a.status === "blocked");
    if (active || failedRuns.length === 0) return { kind: "none" };
    return {
      kind: "unsettled_fail",
      failed: failedRuns.length,
      wasted: total,
      unknownWaste: failedRuns.some((a) => usageUnknown(a)),
    };
  }
  const lastDone = done.at(-1)!;
  const nonDeliverable = attempts.filter((a) => a !== lastDone);
  if (nonDeliverable.length === 0) return { kind: "clean" };
  const wasted = total - attemptTokens(lastDone);
  const ratio = total > 0 ? wasted / total : 0;
  const failedRuns = nonDeliverable.filter((a) => a.status === "error" || a.status === "blocked");
  const unknownWaste = nonDeliverable.some((a) => usageUnknown(a));
  if (ratio >= REWORK_NOTICE) {
    return {
      kind: "rework",
      ratio,
      priorCount: nonDeliverable.length,
      failed: failedRuns.length,
      wasted,
      unknownWaste,
    };
  }
  return {
    kind: "failed",
    attempts: (failedRuns.length > 0 ? failedRuns : nonDeliverable).map((a) => a.attempt),
    wasted,
    unknownWaste,
  };
}

// gatewayLine summarizes gateway correlation rows with brain vs worker split
// so the user can see where tokens went, not just a single undifferentiated sum.
export function gatewayLine(g: DispatchBillGateway | undefined): string {
  if (!g) return tl("网关关联用量不可用。");
  if (g.source !== "gateway") return tl("网关关联用量不可用{0}。", g.note ? `：${g.note}` : "");
  const requests = (g.brain.requests || 0) + (g.worker.requests || 0);
  if (requests === 0) return tl("网关 0 请求（历史 run 或未走网关的本地工具无关联记录）。");
  const brainTok = (g.brain.input_tokens || 0) + (g.brain.output_tokens || 0);
  const workerTok = (g.worker.input_tokens || 0) + (g.worker.output_tokens || 0);
  const tokens = brainTok + workerTok;
  return tl("网关 {0} 请求 · {1} tokens（大脑 {2} · 执行器 {3}）。", fmtNum(requests), fmtNum(tokens), fmtNum(brainTok), fmtNum(workerTok));
}
