import { useState } from "react";
import { CheckCircle, Copy, Loader2, Receipt, RotateCcw, X } from "lucide-react";
import { api, type Conversation, type DispatchRun, type WorkerStatus } from "../api";
import type { BrainActivity } from "./brainActivity";
import { BrainCard, DispatchCard, DispatchDetails } from "./DispatchCard";
import { DispatchRail } from "./DispatchStatus";
import { Button } from "./ui";

import { tl } from "../i18n";
// DispatchPanel is the right rail of the chat page: every background run
// (run_agent background=true) grouped into running / queued / finished.
// Cards open live run details, with a link back to the originating conversation.
export default function DispatchPanel({ activity, runs, loaded, stale, convs, busyWorkers, onForget, onOpen, desktop, open, onClose }: {
  activity: BrainActivity | null; runs: DispatchRun[]; loaded: boolean; stale: boolean;
  convs: Conversation[]; busyWorkers: WorkerStatus[]; onForget: (id?: number) => void;
  onOpen: (c: Conversation) => void; desktop: boolean; open: boolean; onClose: () => void;
}) {
  const running = runs.filter((r) => r.status === "running");
  const queued = runs.filter((r) => r.status === "queued");
  // Worker status has no run ID. Only attach a live tool report to a unique
  // match; otherwise keep the original independent worker strip.
  const liveByRun = new Map<number, WorkerStatus>();
  const independentWorkers = busyWorkers.filter(worker => {
    const matches = running.filter(run => run.worker === worker.name && run.task === worker.task);
    if (matches.length !== 1) return true;
    liveByRun.set(matches[0].id, worker);
    return false;
  });
  const finished = runs.filter((r) => r.status === "done" || r.status === "blocked" || r.status === "error").slice(0, 8);
  // copyRun puts the full card content on the clipboard for bug reports —
  // one click, no manual text selection across truncated lines.
  const copyRun = async (r: DispatchRun | WorkerStatus, kind: "run" | "worker") => {
    const lines = kind === "run"
      ? [`run #${(r as DispatchRun).id} (${(r as DispatchRun).status})`, `worker: ${(r as DispatchRun).worker} (${(r as DispatchRun).agent})`,
         `task: ${(r as DispatchRun).task}`, `elapsed: ${(r as DispatchRun).elapsed_s}s · cost: $${(r as DispatchRun).cost_usd.toFixed(4)}`,
         (r as DispatchRun).detail ? `detail: ${(r as DispatchRun).detail}` : "",
         (r as DispatchRun).error ? `error: ${(r as DispatchRun).error}` : "",
         (r as DispatchRun).result ? `result: ${(r as DispatchRun).result}` : ""]
      : [`worker: ${(r as WorkerStatus).name}`, `task: ${(r as WorkerStatus).task || ""}`,
         `detail: ${(r as WorkerStatus).detail || ""}`, `elapsed: ${(r as WorkerStatus).elapsed_s ?? "?"}s`];
    try {
      await navigator.clipboard.writeText(lines.filter(Boolean).join("\n"));
      setCopied(kind === "run" ? `run:${(r as DispatchRun).id}` : `worker:${(r as WorkerStatus).name}`);
      setTimeout(() => setCopied(""), 1200);
    } catch (e) {
      console.error("copy failed", e);
    }
  };
  const [copied, setCopied] = useState("");
  const copyBtn = (key: string, onClick: () => void) => (
    <button onClick={(e) => { e.stopPropagation(); onClick(); }}
      className="shrink-0 rounded-md p-0.5 text-zinc-400 hover:bg-zinc-200/60 hover:text-zinc-600 dark:hover:bg-zinc-700 dark:hover:text-zinc-300"
      title={tl("Copy card details")}>
      {copied === key ? <CheckCircle size={12} className="text-emerald-500" /> : <Copy size={12} />}
    </button>
  );
  const clearFinished = async () => {
    try {
      await api.clearDispatches();
      onForget();
    } catch { /* keep current view */ }
  };
  const dismissRun = async (id: number) => {
    try {
      await api.dismissDispatch(id);
      onForget(id);
    } catch { /* keep current view */ }
  };
  // Expanded card view: a fixed overlay showing the full task / detail /
  // error / result of one run — cards in the rail stay a fixed small size.
  const [expanded, setExpanded] = useState<{ id: number; bill: boolean } | null>(null);
  const expandedRun = expanded ? runs.find((r) => r.id === expanded.id) : undefined;
  const conversation = expandedRun && convs.find((c) => c.ID === expandedRun.conversation_id);
  const row = (r: DispatchRun) => (
    <DispatchCard key={r.id} run={r} liveDetail={liveByRun.get(r.id)?.detail} onExpand={() => setExpanded({ id: r.id, bill: false })} actions={<>
        {r.work_item_id && (
          <button onClick={(e) => { e.stopPropagation(); setExpanded({ id: r.id, bill: true }); }}
            className="shrink-0 rounded-md p-0.5 text-zinc-400 hover:bg-zinc-200/60 hover:text-indigo-500 dark:hover:bg-zinc-700"
            title={tl("任务账单")}>
            <Receipt size={12} />
          </button>
        )}
        {copyBtn(`run:${r.id}`, () => copyRun(r, "run"))}
        {(r.status === "error" || r.status === "blocked") && (
          <button onClick={(e) => {
            e.stopPropagation();
            api.agentRun({ conversation_id: r.conversation_id, agent: r.worker || r.agent, task: r.task, workdir: "", background: true, requires_repo: r.requires_repo, repo: r.repo })
              .catch(() => {});
          }}
            className="shrink-0 rounded-md p-0.5 text-zinc-400 hover:bg-zinc-200/60 hover:text-indigo-500 dark:hover:bg-zinc-700"
            title={tl("Re-dispatch the same task (one-click re-deliver)")}>
            <RotateCcw size={12} />
          </button>
        )}
        {(r.status === "done" || r.status === "blocked" || r.status === "error") && (
          <button onClick={(e) => { e.stopPropagation(); dismissRun(r.id); }}
            className="shrink-0 rounded-md p-0.5 text-zinc-400 hover:bg-zinc-200/60 hover:text-red-500 dark:hover:bg-zinc-700"
            title={tl("Dismiss this card")}>
            <X size={12} />
          </button>
        )}
    </>} />
  );
  return (
    <>
      <DispatchRail desktop={desktop} open={open} onClose={onClose} headerActions={finished.length > 0 && (
        <Button variant="ghost" className="px-2 py-1 text-xs" onClick={clearFinished} title={tl("Remove all finished cards")}>{tl("Clear")}</Button>
      )}>
        <BrainCard activity={activity} runningCount={running.length} />
        {(!loaded || stale) && <p className="px-1 py-2 text-xs text-zinc-500" role="status">
          {stale ? tl("任务状态暂时无法刷新") : tl("正在读取任务状态…")}
        </p>}
        <div className="flex-1 space-y-2 overflow-y-auto">
          {/* Agent status strip: every worker with a live agent process, even
              one recovered after a console restart (registry lost, process not). */}
          {independentWorkers.length > 0 && (
            <div className="space-y-1.5">
              {independentWorkers.map((w) => (
                <div key={w.name} className="select-text rounded-xl border border-indigo-500/30 bg-indigo-500/5 px-2.5 py-2">
                  <div className="flex items-center gap-2">
                    <Loader2 size={12} className="shrink-0 animate-spin text-indigo-500" />
                    <span className="truncate text-xs font-medium">{w.name}</span>
                    <span className="ml-auto shrink-0 text-[11px] text-indigo-600 dark:text-indigo-400">
                      {typeof w.elapsed_s === "number" ? `${w.elapsed_s}s` : tl("working")}
                    </span>
                    {copyBtn(`worker:${w.name}`, () => copyRun(w, "worker"))}
                  </div>
                  {w.task && <p className="mt-0.5 break-words text-[11px] text-zinc-500 dark:text-zinc-400" title={w.task}>{w.task}</p>}
                  {w.detail && <p className="break-words text-[11px] text-zinc-400" title={w.detail}>{w.detail}</p>}
                </div>
              ))}
            </div>
          )}
          {running.map(row)}
          {queued.map(row)}
          {finished.map(row)}
          {loaded && runs.length === 0 && busyWorkers.length === 0 && (
            <p className="px-1 pt-4 text-center text-xs text-zinc-400">
              {tl("No background runs yet. The brain dispatches with background=true for long tasks.")}
            </p>
          )}
        </div>
        <p className="border-t border-zinc-200/80 px-1 pt-2 text-[11px] leading-4 text-zinc-400 dark:border-zinc-800">
          {tl("Finished runs post their outcome into the conversation automatically.")}
        </p>
      </DispatchRail>
      {expandedRun && (
        <DispatchDetails key={`${expandedRun.id}:${expanded?.bill ? 1 : 0}`} run={expandedRun} liveDetail={liveByRun.get(expandedRun.id)?.detail}
          initialShowBill={!!expanded?.bill}
          onClose={() => setExpanded(null)}
          onConversation={conversation ? () => { setExpanded(null); onOpen(conversation); } : undefined}
        />
      )}
    </>
  );
}
