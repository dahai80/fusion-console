import { useEffect, useState } from "react";
import { AlertTriangle, Check, CircleCheck, Copy, MessageSquare, Play, Square, TriangleAlert, Wrench, X } from "lucide-react";
import { api, ApiError } from "../api";
import { tokensOf, verdictOf, REWORK_ALARM, type RunVerdict } from "./runEfficiency";
import { Button, Card } from "./ui";

import { tl } from "../i18n";
// RunDrawer replays one task's runs over the daemon's read-only run RPCs
// (issue #45 F2): attempt list, timestamped event timeline, usage footer,
// copy-jsonl. Degraded path: an RPC that fails with spec_unavailable /
// task_not_found renders an empty state — never a crash, and the entry
// point hides at the call site once the daemon reports the feature absent.
type RunRow = { attempt: number; member?: string; status?: string; events?: number; usage?: Record<string, unknown> };
type RunEvent = { seq: number; ts: number; type: string; payload: Record<string, any> };

const TYPE_ICON: Record<string, typeof Play> = {
  run_started: Play,
  prompt: MessageSquare,
  tool_call: Wrench,
  tool_result: Check,
  tool_error: AlertTriangle,
  final: MessageSquare,
  run_finished: Square,
};

function eventText(ev: RunEvent): string {
  const p = ev.payload || {};
  const t = p.detail || p.content || p.summary || p.text || p.tool || p.status || "";
  if (typeof t === "string" && t) return t;
  return JSON.stringify(p);
}

function fmtTokens(n: unknown): string {
  const v = Number(n);
  if (!Number.isFinite(v)) return "—";
  return v >= 1000 ? `${(v / 1000).toLocaleString("en-US", { maximumFractionDigits: 1 })}k` : String(v);
}

function usageLine(u: Record<string, unknown> | null | undefined): string {
  if (!u) return "";
  const parts: string[] = [];
  const keys = Object.keys(u);
  const pick = (...names: string[]): unknown => {
    for (const n of names) {
      if (keys.some((k) => k.toLowerCase() === n)) return u[keys.find((k) => k.toLowerCase() === n)!];
    }
    return undefined;
  };
  const inTok = pick("in", "input", "tokens_in", "input_tokens");
  const outTok = pick("out", "output", "tokens_out", "output_tokens");
  const cache = pick("cache_hit", "cache-hit", "cache_read");
  const cost = pick("cost", "cost_usd");
  if (inTok !== undefined) parts.push(`in ${fmtTokens(inTok)}`);
  if (outTok !== undefined) parts.push(`out ${fmtTokens(outTok)}`);
  if (cache !== undefined && inTok !== undefined) {
    const pct = (Number(cache) / Math.max(Number(inTok), 1)) * 100;
    if (Number.isFinite(pct)) parts.push(`cache-hit ${pct.toFixed(0)}%`);
  }
  if (cost !== undefined && Number(cost) > 0) parts.push(`≈ $${Number(cost).toFixed(2)}`);
  return parts.join(" · ");
}

export default function RunDrawer({
  team,
  taskId,
  onClose,
  onUnavailable,
}: {
  team: string | undefined;
  taskId: string;
  onClose: () => void;
  onUnavailable?: () => void;
}) {
  const [runs, setRuns] = useState<RunRow[] | null>(null);
  const [attempt, setAttempt] = useState<number | null>(null);
  const [events, setEvents] = useState<RunEvent[] | null>(null);
  const [usage, setUsage] = useState<Record<string, unknown> | null>(null);
  const [err, setErr] = useState("");
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    setRuns(null);
    setAttempt(null);
    setEvents(null);
    setUsage(null);
    setErr("");
    api
      .teamRuns(team, taskId)
      .then((r) => {
        const list = (r.runs as RunRow[]) ?? [];
        setRuns(list);
        const last = list.length ? list[list.length - 1].attempt : null;
        if (last != null) setAttempt(last);
        else setErr("no recorded runs for this task yet");
      })
      .catch((e: ApiError) => {
        // Feature not landed / task gone: entry point hides at the call site.
        if (e.reason_code === "spec_unavailable" || e.reason_code === "task_not_found") onUnavailable?.();
        setErr(e.message);
      });
  }, [team, taskId]);

  useEffect(() => {
    if (attempt == null) return;
    api
      .teamRunMessages(team, taskId, attempt)
      .then((r) => setEvents((r.messages as RunEvent[]) ?? []))
      .catch((e: ApiError) => setErr(e.message));
    api
      .teamRunUsage(team, taskId)
      .then((r) => {
        const rows = (r.usage as { attempt: number; usage: Record<string, unknown> }[]) ?? [];
        const row = rows.find((x) => x.attempt === attempt);
        setUsage(row?.usage ?? null);
      })
      .catch(() => setUsage(null));
  }, [team, taskId, attempt]);

  const verdict: RunVerdict | null = runs ? verdictOf(runs) : null;
  const deliverable = runs ? (runs.filter((r) => r.status === "completed").at(-1) ?? null) : null;

  const copyJsonl = () => {
    if (!events) return;
    navigator.clipboard
      .writeText(events.map((e) => JSON.stringify(e)).join("\n"))
      .then(() => setCopied(true))
      .catch(() => setCopied(false));
  };

  return (
    <div className="fixed inset-0 z-40 flex justify-end bg-zinc-950/40" onClick={onClose}>
      <Card
        className="flex h-full w-full max-w-xl flex-col rounded-none border-y-0 border-r-0 p-0"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2 border-b border-zinc-200/60 p-4 dark:border-zinc-800">
          <h3 className="flex-1 truncate text-sm font-medium">{tl("Run:")} {taskId}</h3>
          <Button variant="ghost" onClick={onClose} aria-label="close">
            <X size={14} />
          </Button>
        </div>
        <div className="flex-1 overflow-auto p-4">
          {err && <p className="text-sm text-zinc-500 dark:text-zinc-400">{err}</p>}
          {runs && runs.length > 0 && (
            <div className="mb-4 space-y-1.5">
              {verdict?.kind === "clean" && (
                <p className="flex items-center gap-1.5 text-sm text-emerald-700 dark:text-emerald-400">
                  <CircleCheck size={14} className="shrink-0" />
                  {tl("一次到位 · 零返工")}
                </p>
              )}
              {verdict?.kind === "rework" && (
                <p className={"flex items-start gap-1.5 text-sm " +
                  (verdict.ratio > REWORK_ALARM ? "text-red-600 dark:text-red-400" : "text-amber-600 dark:text-amber-400")}>
                  <TriangleAlert size={14} className="mt-0.5 shrink-0" />
                  <span>
                    {tl("返工")} {Math.round(verdict.ratio * 100)}%：{verdict.failed} {tl("次失败浪费")}
                    {verdict.unknownWaste ? " ≥" : " "}{fmtTokens(verdict.wasted)} {tl("tokens，交付件")} {fmtTokens(deliverable ? tokensOf(deliverable.usage) : 0)}
                  </span>
                </p>
              )}
              {verdict?.kind === "failed" && (
                <p className="flex items-start gap-1.5 text-sm text-amber-600 dark:text-amber-400">
                  <TriangleAlert size={14} className="mt-0.5 shrink-0" />
                  <span>
                    {tl("第")} {verdict.attempts.join("、")} {tl("次尝试失败，")}
                    {verdict.unknownWaste
                      ? verdict.wasted > 0 ? tl("浪费 ≥ {0} tokens（未知用量未计入）", fmtTokens(verdict.wasted)) : tl("浪费无法计入（用量未知）")
                      : tl("浪费 {0} tokens", fmtTokens(verdict.wasted))}
                  </span>
                </p>
              )}
              {runs.map((r) => {
                const isDeliverable = r === deliverable;
                const failed = !!r.status && r.status !== "completed";
                const tok = tokensOf(r.usage);
                return (
                  <button key={r.attempt} type="button" aria-pressed={attempt === r.attempt}
                    onClick={() => setAttempt(r.attempt)}
                    className={"flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left text-sm " +
                      (attempt === r.attempt ? "bg-indigo-500/10" : "hover:bg-zinc-100 dark:hover:bg-zinc-800/60")}>
                    <span className="w-16 shrink-0 text-zinc-500 dark:text-zinc-400">{tl("尝试")} {r.attempt}</span>
                    {r.member && <span className="min-w-0 flex-1 truncate text-xs text-zinc-400">{r.member}</span>}
                    <span className={"shrink-0 text-xs " +
                      (isDeliverable ? "text-emerald-700 dark:text-emerald-400" : failed ? "text-red-600 dark:text-red-400" : "text-zinc-500 dark:text-zinc-400")}>
                      {isDeliverable ? tl("交付件 · ") : ""}{r.status || "?"}
                    </span>
                    <span className={"ml-auto shrink-0 font-mono text-xs tabular-nums " + (failed && !isDeliverable ? "text-zinc-400 dark:text-zinc-500" : "")}>
                      {tok === null ? tl("未知") : fmtTokens(tok)}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
          {events && events.length === 0 && <p className="text-sm text-zinc-400">{tl("empty run log")}</p>}
          <div className="space-y-1.5">
            {(events ?? []).map((ev) => {
              const Icon = TYPE_ICON[ev.type] ?? Play;
              const isErr = ev.type === "tool_error" || (ev.type === "run_finished" && ev.payload?.status === "error");
              return (
                <div key={ev.seq} className="flex items-start gap-2 text-sm">
                  <span className="w-16 shrink-0 pt-0.5 font-mono text-[11px] text-zinc-400">
                    {ev.ts ? new Date(ev.ts * 1000).toLocaleTimeString() : ""}
                  </span>
                  <Icon size={14} className={`mt-1 shrink-0 ${isErr ? "text-red-500" : "text-indigo-500"}`} />
                  <span className="min-w-0 flex-1 break-words">
                    <span className="mr-1.5 font-mono text-[11px] text-zinc-400">{ev.type}</span>
                    {eventText(ev)}
                  </span>
                </div>
              );
            })}
          </div>
        </div>
        <div className="flex items-center gap-2 border-t border-zinc-200/60 p-3 text-xs text-zinc-500 dark:border-zinc-800 dark:text-zinc-400">
          <span className="flex-1 truncate tabular-nums">{usageLine(usage) || (events ? tl("no usage recorded") : "")}</span>
          <Button variant="ghost" onClick={copyJsonl} disabled={!events?.length}>
            <Copy size={12} /> {copied ? tl("copied") : tl("copy jsonl")}
          </Button>
        </div>
      </Card>
    </div>
  );
}
