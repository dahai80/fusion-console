import { useEffect, useRef, useState, type ReactNode } from "react";
import { Bot, Brain, CheckCircle, CirclePause, Clock, Download, ExternalLink, Loader2, Maximize2, Receipt, X, XCircle } from "lucide-react";
import type { DispatchRun, HarnessReport } from "../api";
import { api } from "../api";
import { artifactUrl, extractArtifactPaths } from "./artifactLinks";
import DispatchBill from "./DispatchBill";
import type { BrainActivity } from "./brainActivity";
import TurnProgress from "./TurnProgress";
import { mixTitle, runActivity, runMix, totalCalls } from "./dispatchTrace";
import { tl } from "../i18n";
import "./dispatch-card.css";

const states = {
  queued: { label: "Queued", Icon: Clock },
  running: { label: "Running", Icon: Loader2 },
  blocked: { label: "Blocked", Icon: CirclePause },
  done: { label: "Done", Icon: CheckCircle },
  error: { label: "Error", Icon: XCircle },
};

function Status({ run }: { run: DispatchRun }) {
  const { Icon, label } = states[run.status];
  return <span className="dispatch-status"><Icon size={13} aria-hidden="true" />{label}</span>;
}

function duration(seconds: number) {
  if (seconds < 60) return seconds + "s";
  if (seconds < 3600) return Math.floor(seconds / 60) + "m " + seconds % 60 + "s";
  return Math.floor(seconds / 3600) + "h " + Math.floor(seconds % 3600 / 60) + "m";
}

function time(value: string) {
  if (!value || value.startsWith("0001-")) return null;
  const date = new Date(value);
  return Number.isFinite(date.getTime()) ? date.toLocaleString() : null;
}

function DispatchStages({ run }: { run: DispatchRun }) {
  const current = run.status === "queued" ? 0 : run.status === "running" ? 1 : 2;
  const steps = ["Queued", "Running", current === 2 ? states[run.status].label : "Result"];
  return <ol className="dispatch-stages" aria-label={`Run #${run.id} stages`}>
    {steps.map((label, i) => {
      const reached = i <= current && (i !== 1 || current === 1 || !!time(run.started_at));
      const stage = i === 0 ? "queued" : i === 1 ? "running" : run.status;
      return <li key={i} data-stage={stage} data-reached={reached} aria-current={i === current ? "step" : undefined}>
        <span aria-hidden="true" />{label}
      </li>;
    })}
  </ol>;
}

// RunProgress is the chat's progress line on a dispatch card: current tool
// step and elapsed time while the worker runs, the folded step count after,
// and a thin bar under it showing the run's call mix (failed calls in red).
export function RunProgress({ run, liveDetail, maxSteps = 3, defaultOpen }: {
  run: DispatchRun; liveDetail?: string; maxSteps?: number; defaultOpen?: boolean;
}) {
  const mix = runMix(run);
  const title = mixTitle(mix);
  const labels = { run: "Running", wait: run.status === "queued" ? "Queued" : "Blocked", fail: "Error", done: "Done" };
  const activity = runActivity(run, liveDetail);
  const total = totalCalls(run);
  // The head names what the worker is on right now (the step list carries
  // the kinds); a finished run without a trace shows no step count at all.
  const current = activity.steps.at(-1);
  const summary = run.status === "running" ? [current?.label, current?.detail].filter(Boolean).join(" · ")
    : run.status === "queued" || run.status === "blocked" ? current?.detail ?? ""
    : total ? `${total} step${total === 1 ? "" : "s"}` : "";
  return <div className="dispatch-progress">
    <TurnProgress activity={activity} labels={labels} maxSteps={maxSteps} total={total} summary={summary}
      defaultOpen={defaultOpen ?? (run.status === "running" ? undefined : false)} />
    {mix.length > 0 && <div className="dispatch-mix" role="img" aria-label={title} title={title} data-live={run.status === "running"}>
      {mix.map(m => <i key={m.kind} data-kind={m.kind} style={{ flexGrow: m.n }} />)}
    </div>}
  </div>;
}

export function BrainCard({ activity, runningCount }: { activity: BrainActivity | null; runningCount?: number }) {
  const live = !!activity && !activity.finished;
  // Background dispatches count as brain activity too: with no streaming
  // turn in this conversation, show how many dispatched tasks are running.
  const phase = live ? activity!.phase
    : runningCount && runningCount > 0 ? `${runningCount} task${runningCount === 1 ? "" : "s"} running`
    : "No live turn";
  return <section className="dispatch-brain" data-live={live || (runningCount ?? 0) > 0} aria-label={tl("Brain activity in this chat")}>
    <div className="brain-line"><Brain size={15} aria-hidden="true" /><strong>{tl("Brain")}</strong>
      <span className="brain-scope">{tl("This chat")}</span>
      <span className="brain-phase" role="status">{phase}</span>
    </div>
    {activity && <>
      {(!activity.finished || activity.failed) &&
        <p className="brain-context" key={activity.phase} title={activity.detail || activity.request}>
          {activity.detail || activity.request}
        </p>}
      {/* Fan-out ledger: one row per dispatched brief, in dispatch order —
          the visible trace of the brain handing each issue to its worker. */}
      {activity.dispatches.length > 0 && <ul className="brain-dispatches">
        {activity.dispatches.map((d, i) => <li key={i} data-status={d.status} title={d.task}>
          {d.status === "dispatching" && <Loader2 size={12} className="dispatch-spin" aria-hidden="true" />}
          {d.status === "queued" && <Clock size={12} aria-hidden="true" />}
          {d.status === "done" && <CheckCircle size={12} aria-hidden="true" />}
          {d.status === "failed" && <XCircle size={12} aria-hidden="true" />}
          <span>{d.task}</span>
        </li>)}
      </ul>}
      {activity.lastHandoff && <p className="brain-handoff" title={activity.lastHandoff}>
        <span>{tl("Last handoff")}</span> {activity.lastHandoff}
      </p>}
    </>}
  </section>;
}

export function DispatchCard({ run, liveDetail, actions, onExpand }: {
  run: DispatchRun; liveDetail?: string; actions: ReactNode; onExpand: () => void;
}) {
  // Running and blocked details live in the progress line; only the error
  // text stays as its own line.
  const note = run.status === "error" ? run.error || run.detail : "";
  return <div className="dispatch-card" data-status={run.status}>
    <div className="dispatch-top">
      <span className="dispatch-id">#{run.id}</span>
      <span className="dispatch-byline">
        {run.status === "running" && <Loader2 size={13} className="dispatch-spin" aria-hidden="true" />}
        <Bot size={13} /><span>{run.worker}</span>
        {run.status !== "queued" && <><i>·</i>{duration(run.elapsed_s)}</>}
        {(run.attempt ?? 0) > 1 && <span className="ml-1 rounded bg-amber-500/15 px-1 text-[10px] font-medium text-amber-700 dark:text-amber-300" title={tl("此任务存在返工重试")}>{tl("第")} {run.attempt} {tl("次")}</span>}
      </span>
      <div className="dispatch-actions">{actions}</div>
    </div>
    <button type="button" className="dispatch-expand" onClick={onExpand}
      aria-haspopup="dialog" aria-label={`Expand run #${run.id}: ${run.task}`} title={tl("Maximize — full details")}>
      <span className="dispatch-title">{run.task}</span><Maximize2 size={12} aria-hidden="true" />
    </button>
    <RunProgress run={run} liveDetail={liveDetail} />
    {note && <p className="dispatch-note" title={note}>{note}</p>}
  </div>;
}

function DispatchGuardReport({ convId }: { convId: number }) {
  const [report, setReport] = useState<HarnessReport | null>(null);
  useEffect(() => {
    let cancelled = false;
    api.harnessReport(convId)
      .then(rep => { if (!cancelled) setReport(rep); })
      .catch(() => { /* guard off or sidecar down — section stays hidden */ });
    return () => { cancelled = true; };
  }, [convId]);
  if (!report) return null;
  const meter = report.snapshot.llm_meter ?? {};
  const num = (key: string) => typeof meter[key] === "number" ? meter[key] as number : null;
  const stats = [
    ["LLM calls", num("calls")], ["Prompt tokens", num("prompt_tokens")],
    ["Cache hit", num("cache_hit_rate") === null ? null : Math.round((meter.cache_hit_rate as number) * 100) + "%"],
    ["Failures", num("failures")], ["Loops", num("loops_detected")],
    ["Budget", report.snapshot.budget.limit > 0
      ? `${report.snapshot.budget.spent.toLocaleString()} / ${report.snapshot.budget.limit.toLocaleString()}${report.snapshot.budget.exceeded ? " (exceeded)" : ""}`
      : null],
  ].filter(([, v]) => v !== null && v !== undefined) as [string, string | number][];
  const runs = Object.entries(report.attribution.runs ?? {});
  if (!stats.length && !runs.length) return null;
  return <section className="dispatch-report">
    <h3>{tl("Guard report")}</h3>
    {stats.length > 0 && <dl className="dispatch-report-stats">
      {stats.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
    </dl>}
    {runs.map(([runId, run]) => <div key={runId} className="dispatch-report-run">
      <div className="dispatch-report-run-head">
        <strong>{runId}</strong>
        {run.responsible_agent && <span className="dispatch-report-agent">{run.responsible_agent}</span>}
        {(run.verdicts ?? []).map((v, i) => v.mode && <span key={i} className="dispatch-report-mode">{v.mode}</span>)}
      </div>
      {run.decisive_moment != null && Object.keys(run.decisive_moment).length > 0 &&
        <p className="dispatch-report-decisive">{tl("Decisive:")} {JSON.stringify(run.decisive_moment)}</p>}
      {(run.handoff_candidates?.length ?? 0) > 0 &&
        <p className="dispatch-report-handoff">{tl("Handoff candidates:")} {run.handoff_candidates!.length}</p>}
    </div>)}
  </section>;
}

export function DispatchDetails({ run, liveDetail, initialShowBill = false, onClose, onConversation }: {
  run: DispatchRun; liveDetail?: string; initialShowBill?: boolean; onClose: () => void; onConversation?: () => void;
}) {
  const [showBill, setShowBill] = useState(initialShowBill);
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => node.close();
  }, []);
  const active = run.status === "queued" || run.status === "running";
  const started = time(run.started_at);
  const ended = time(run.finished_at);
  const reportedTokens = (run.tokens_in || 0) + (run.tokens_out || 0);
  const fields = [
    ["Task", run.task], ["Detail", liveDetail || run.detail], ["Error", run.error], ["Result", run.result],
  ];
  return <dialog ref={dialog} className="dispatch-dialog" data-status={run.status}
    aria-labelledby="dispatch-detail-title" onCancel={onClose}
    onClick={e => { if (e.target === e.currentTarget) onClose(); }}>
    <div className="dispatch-sheet">
      <header className="dispatch-dialog-head">
        <div><Status run={run} /><h2 id="dispatch-detail-title">{tl("Run #")}{run.id} · {run.worker}</h2></div>
        <button type="button" autoFocus onClick={onClose} className="dispatch-tool" aria-label={tl("Close details")}><X size={18} /></button>
      </header>
      <div className="dispatch-content">
        <DispatchStages run={run} />
        <RunProgress run={run} liveDetail={liveDetail} maxSteps={40} defaultOpen />
        <dl className="dispatch-facts">
          {started && <div><dt>{tl("Started")}</dt><dd>{started}</dd></div>}
          {ended && <div><dt>{tl("Finished")}</dt><dd>{ended}</dd></div>}
          {run.status !== "queued" && <div><dt>{tl("Elapsed")}</dt><dd>{duration(run.elapsed_s)}</dd></div>}
          {reportedTokens > 0 && <div><dt>{tl("Reported tokens")}</dt><dd>{reportedTokens.toLocaleString()}</dd></div>}
          {(!active || run.cost_usd > 0) && (
            <div>
              <dt>{tl("Reported cost")}</dt>
              <dd>{run.agent === "agy" && run.cost_usd === 0 ? tl("不计费") : `$${run.cost_usd.toFixed(4)}`}</dd>
            </div>
          )}
        </dl>
        {fields.map(([label,content]) => content && <section key={label}>
          <h3>{label}</h3><p className={label === "Error" ? "dispatch-error-text" : ""}>{content}</p>
        </section>)}
        {run.result && (() => {
          const files = extractArtifactPaths(run.result);
          if (files.length === 0) return null;
          return (
            <section>
              <h3>{tl("附件")}</h3>
              <div className="flex flex-wrap gap-1.5">
                {files.map((f) => (
                  <a key={f.path} href={artifactUrl(f.path, true)} download={f.name} title={tl("下载 {0}", f.path)}
                    className="inline-flex max-w-full items-center gap-1.5 rounded-lg border border-zinc-200/80 bg-zinc-50 px-2.5 py-1 text-xs font-medium text-zinc-700 hover:border-indigo-300 hover:bg-indigo-50/70 hover:text-indigo-700 dark:border-zinc-700 dark:bg-zinc-800/70 dark:text-zinc-200">
                    <Download size={12} className="shrink-0 text-indigo-500" />
                    <span className="truncate">{f.name}</span>
                  </a>
                ))}
              </div>
            </section>
          );
        })()}
        {showBill && run.work_item_id && <DispatchBill workItemId={run.work_item_id} />}
        <DispatchGuardReport convId={run.conversation_id} />
      </div>
      <footer className="flex items-center gap-3">
        {/* Task-efficiency bill (issue #163): expands the work item's attempt
            bill inline in this dialog — available once the run is bound to a
            work item. RFC-012 1b review: no second stacked window. */}
        {run.work_item_id &&
          <button type="button" onClick={() => setShowBill(v => !v)}>
            <Receipt size={13} />{showBill ? tl("收起账单") : tl("任务账单")}
          </button>}
        {onConversation && <button type="button" onClick={onConversation}><ExternalLink size={13} />{tl("Open conversation")}</button>}
      </footer>
    </div>
  </dialog>;
}
