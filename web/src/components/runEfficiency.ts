// Task-efficiency verdict for team runs (issue #163 thresholds, same rules
// as the dispatch bill): the last completed attempt is the deliverable,
// everything else counts as rework. A failed attempt with unknown usage
// still means rework happened — report it, never call the task clean.

export type RunUsageRow = {
  attempt: number;
  member?: string;
  status?: string;
  usage?: Record<string, unknown>;
};

// Rework below 20% is normal churn (no banner), 20-50% worth noticing,
// above 50% the task mostly went to waste.
export const REWORK_NOTICE = 0.2;
export const REWORK_ALARM = 0.5;

export type RunVerdict =
  | { kind: "clean" }
  | { kind: "rework"; ratio: number; failed: number; wasted: number; unknownWaste: boolean }
  | { kind: "failed"; attempts: number[]; wasted: number; unknownWaste: boolean }
  | { kind: "none" };

// tokensOf: run_finished usage carries the ledger breakdown (prompt_tokens
// / completion_tokens / total_tokens) or the bare total_tokens fallback.
export function tokensOf(u: Record<string, unknown> | null | undefined): number | null {
  if (!u) return null;
  const keys = Object.keys(u);
  const pick = (...names: string[]): unknown => {
    for (const n of names) {
      if (keys.some((k) => k.toLowerCase() === n)) return u[keys.find((k) => k.toLowerCase() === n)!];
    }
    return undefined;
  };
  const total = pick("total_tokens", "tokens_spent");
  if (total !== undefined && Number.isFinite(Number(total))) return Number(total);
  const inTok = pick("in", "input", "tokens_in", "input_tokens", "prompt_tokens");
  const outTok = pick("out", "output", "tokens_out", "output_tokens", "completion_tokens");
  if (inTok !== undefined || outTok !== undefined) return (Number(inTok) || 0) + (Number(outTok) || 0);
  return null;
}

export function verdictOf(runs: RunUsageRow[]): RunVerdict {
  const done = runs.filter((r) => r.status === "completed");
  if (!done.length) return { kind: "none" };
  const deliverable = done[done.length - 1];
  const nonDeliverable = runs.filter((r) => r !== deliverable);
  if (nonDeliverable.length === 0) return { kind: "clean" };
  const delivered = tokensOf(deliverable.usage) ?? 0;
  const total = runs.reduce((sum, r) => sum + (tokensOf(r.usage) ?? 0), 0);
  const wasted = total - delivered;
  const ratio = total > 0 ? wasted / total : 0;
  const failedRuns = nonDeliverable.filter((r) => r.status && r.status !== "completed");
  const unknownWaste = nonDeliverable.some((r) => tokensOf(r.usage) === null);
  if (ratio >= REWORK_NOTICE) {
    return { kind: "rework", ratio, failed: nonDeliverable.length, wasted, unknownWaste };
  }
  return {
    kind: "failed",
    attempts: (failedRuns.length ? failedRuns : nonDeliverable).map((r) => r.attempt),
    wasted,
    unknownWaste,
  };
}
