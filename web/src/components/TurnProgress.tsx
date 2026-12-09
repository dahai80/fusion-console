import { useEffect, useState } from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import type { BrainActivity, BrainStep } from "./brainActivity";
import { tl } from "../i18n";
import "./chat-progress.css";

// fmtSecs renders an elapsed span compactly: 9s, 1m 05s, 1h 02m.
export function fmtSecs(total: number) {
  const s = Math.max(0, Math.floor(total));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(s / 3600)}h ${String(Math.floor((s % 3600) / 60)).padStart(2, "0")}m`;
}

// Elapsed ticks on its own once a second, so a running timer never
// re-renders the conversation around it.
export function Elapsed({ since, until }: { since: number; until?: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (until) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [until]);
  return <span className="tabular-nums">{fmtSecs(((until || now) - since) / 1000)}</span>;
}

export type TurnState = "run" | "wait" | "fail" | "done";

export function turnState(a: BrainActivity): TurnState {
  if (a.failed) return "fail";
  if (a.finished) return "done";
  return a.steps.at(-1)?.state === "wait" ? "wait" : "run";
}

const stateLabel: Record<TurnState, string> = { run: "Working", wait: "Waiting for you", fail: "Failed", done: "Done" };

// Long turns keep the newest steps in view; earlier ones fold into a count.
const MAX_STEPS = 5;

// TurnProgress is the status line on top of the reply bubble: live it shows
// the step the brain is on and a short step timeline; once the turn ends it
// folds into one summary line that expands back into the timeline. Dispatch
// cards reuse it with their own state names, a shorter timeline and the
// run's full call count (the server keeps only the newest steps).
export default function TurnProgress({ activity, labels, maxSteps = MAX_STEPS, total, defaultOpen, summary: summaryText }: {
  activity: BrainActivity; labels?: Partial<Record<TurnState, string>>; maxSteps?: number; total?: number; defaultOpen?: boolean; summary?: string;
}) {
  const state = turnState(activity);
  const live = state === "run" || state === "wait";
  const [open, setOpen] = useState<boolean | null>(null);
  const steps = activity.steps;
  // Nothing to unfold (e.g. a run without a trace): the line stays a plain status.
  const expanded = steps.length > 0 && (open ?? defaultOpen ?? live);
  const current = steps.at(-1);
  const count = Math.max(total ?? 0, steps.length);
  const shown = expanded ? steps.slice(-maxSteps) : [];
  const hidden = count - shown.length;
  const summary = summaryText ?? (live
    ? current?.label ?? ""
    : `${count} step${count === 1 ? "" : "s"}`);
  return (
    <div className="turn-progress" data-state={state}>
      <button type="button" className="turn-progress-head" onClick={() => setOpen(!expanded)} aria-expanded={expanded}
        title={expanded ? tl("Hide steps") : tl("Show steps")}>
        <span className="turn-dot" aria-hidden="true" />
        <strong>{labels?.[state] ?? stateLabel[state]}</strong>
        <span className="turn-progress-summary">{summary}</span>
        <span className="turn-progress-time"><Elapsed since={activity.startedAt} until={activity.endedAt || undefined} /></span>
        {steps.length > 0 && (expanded ? <ChevronUp size={13} aria-hidden="true" /> : <ChevronDown size={13} aria-hidden="true" />)}
      </button>
      {expanded && (
        <ol className="turn-steps">
          {hidden > 0 && <li className="turn-steps-more">+{hidden} earlier</li>}
          {shown.map((s: BrainStep, i) => {
            const next = shown[i + 1];
            const end = next ? next.at : activity.endedAt || 0;
            return (
              <li key={`${s.at}-${i}`} data-state={s.state}>
                <span className="turn-step-dot" aria-hidden="true" />
                <span className="turn-step-label">{s.label}</span>
                {s.detail && <span className="turn-step-detail" title={s.detail}>{s.detail}</span>}
                <span className="turn-step-time">
                  {s.state === "run" || s.state === "wait" ? <Elapsed since={s.at} until={activity.endedAt || undefined} /> : end ? fmtSecs((end - s.at) / 1000) : ""}
                </span>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}
