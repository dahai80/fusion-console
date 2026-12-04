import type { DispatchRun, RunStep } from "../api";
import type { BrainActivity, BrainStep } from "./brainActivity";

// Display order and names of the trace kinds the server folds tool calls into.
export const RUN_KINDS = ["look", "run", "edit", "web", "agent", "tool"] as const;
export const kindLabel: Record<string, string> = {
  look: "Read", run: "Run", edit: "Edit", web: "Web", agent: "Agent", tool: "Tool",
};

function stamp(value: string) {
  if (!value || value.startsWith("0001-")) return 0;
  const t = Date.parse(value);
  return Number.isFinite(t) ? t : 0;
}

// runActivity turns a dispatch run into the activity the chat's progress
// line draws, so a dispatch card reads exactly like a reply bubble: live
// step while running, folded "Done · N steps" afterwards, failed calls red.
export function runActivity(run: DispatchRun, liveDetail?: string): BrainActivity {
  const live = run.status === "running";
  const startedAt = stamp(run.started_at) || Date.now() - run.elapsed_s * 1000;
  const endedAt = live || run.status === "queued" ? 0 : stamp(run.finished_at) || startedAt + run.elapsed_s * 1000;
  const trace: RunStep[] = run.steps ?? [];
  let steps: BrainStep[] = trace.map((s, i) => ({
    label: kindLabel[s.k] ?? "Tool",
    detail: s.s ?? "",
    state: s.fail ? "fail" : live && i === trace.length - 1 ? "run" : "done",
    at: s.at || startedAt,
  }));
  // No trace (foreground run, or the server restarted): fall back to the
  // single live activity line so a running card is never blank.
  if (!steps.length && live) steps = [{ label: "Working", detail: liveDetail || run.detail || "", state: "run", at: startedAt }];
  if (run.status === "queued") steps = [{ label: "Queued", detail: "Waiting for a worker slot", state: "wait", at: startedAt }];
  if (run.status === "blocked") steps = [...steps, { label: "Blocked", detail: run.detail || "", state: "wait", at: endedAt || Date.now() }];
  return {
    conversation: run.conversation_id, request: run.task, phase: steps.at(-1)?.label ?? "",
    detail: liveDetail || run.detail || "", pendingDispatch: "", lastHandoff: "", dispatches: [],
    failed: run.status === "error", finished: !live && run.status !== "queued" && run.status !== "blocked",
    steps, startedAt, endedAt,
  };
}

// runMix is the segmented status bar under a card: one segment per kind of
// call, sized by count, plus a red segment for failed calls.
export function runMix(run: DispatchRun): { kind: string; n: number }[] {
  const calls = run.calls ?? {};
  const out: { kind: string; n: number }[] = RUN_KINDS.filter(k => (calls[k] ?? 0) > 0).map(k => ({ kind: k, n: calls[k] }));
  if ((calls.fail ?? 0) > 0) out.push({ kind: "fail", n: calls.fail });
  return out;
}

// totalCalls counts every call the run made (steps are capped server-side).
export function totalCalls(run: DispatchRun) {
  const calls = run.calls ?? {};
  return RUN_KINDS.reduce((n, k) => n + (calls[k] ?? 0), 0) || (run.steps?.length ?? 0);
}

export function mixTitle(mix: { kind: string; n: number }[]) {
  return mix.map(m => m.kind === "fail" ? `${m.n} failed` : `${kindLabel[m.kind] ?? m.kind} ${m.n}`).join(" · ");
}
