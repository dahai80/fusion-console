import { useEffect, useState } from "react";
import { ChevronDown, ChevronUp, CircleCheck, TriangleAlert } from "lucide-react";
import { api, ApiError, type DispatchBill, type DispatchBillAttempt, type DispatchBillGateway } from "../api";

// Task-efficiency bill, verdict-first layout (issue #163): the headline is
// what the viewer should feel — rework waste, or a clean one-shot delivery.
// Numbers come from dispatch_runs only — cost_log is never summed in, so a
// run's own accounting is not double counted. Missing final usage renders
// as 未知, never 0; totals then show the lower bound with a ≥ prefix.

// usageUnknown: a queued/running attempt has no final usage yet, and a
// failed attempt with zero recorded tokens cannot be distinguished from a
// stream cut mid-flight — both render as 未知, not confirmed zero.
function usageUnknown(a: DispatchBillAttempt): boolean {
  return a.status === "queued" || a.status === "running" ||
    (a.status === "error" && (a.tokens_in || 0) + (a.tokens_out || 0) === 0);
}

function attemptTokens(a: DispatchBillAttempt): number {
  return (a.tokens_in || 0) + (a.tokens_out || 0);
}

function fmtNum(n: number): string {
  return n.toLocaleString("en-US");
}

function fmtCost(n: number): string {
  return `$${n.toFixed(2)}`;
}

function fmtDuration(ms: number): string {
  const total = Math.max(0, Math.round(ms / 1000));
  if (total < 60) return `${total} 秒`;
  if (total < 3600) return `${Math.floor(total / 60)} 分 ${total % 60} 秒`;
  return `${Math.floor(total / 3600)} 小时 ${Math.floor((total % 3600) / 60)} 分`;
}

const STATUS_LABEL: Record<string, string> = {
  queued: "排队中", running: "运行中", done: "已完成", blocked: "受阻", error: "失败",
};

// Verdict thresholds: rework below 20% is normal churn (no banner),
// 20-50% worth noticing, above 50% the task mostly went to waste.
const REWORK_NOTICE = 0.2;
const REWORK_ALARM = 0.5;

type Verdict =
  | { kind: "clean" }
  | { kind: "none" }
  | { kind: "rework"; ratio: number; failed: number; wasted: number; unknownWaste: boolean }
  | { kind: "failed"; attempts: number[]; wasted: number; unknownWaste: boolean };

// verdict: last done attempt is the deliverable; everything else spent on
// this work item counts as rework. A failed attempt whose usage is unknown
// still means rework happened — report it, flag the waste as uncounted,
// and never call the item "一次到位". In-progress items get no verdict yet.
function verdictOf(attempts: DispatchBillAttempt[], total: number): Verdict {
  if (!attempts.some((a) => a.status === "done")) return { kind: "none" };
  const lastDone = attempts.filter((a) => a.status === "done").at(-1)!;
  const wasted = total - attemptTokens(lastDone);
  const ratio = total > 0 ? wasted / total : 0;
  const failedRuns = attempts.filter((a) => a.status === "error" || a.status === "blocked");
  const unknownWaste = failedRuns.some((a) => usageUnknown(a));
  if (failedRuns.length === 0) return { kind: "clean" };
  if (ratio >= REWORK_NOTICE) {
    return { kind: "rework", ratio, failed: failedRuns.length, wasted, unknownWaste };
  }
  return {
    kind: "failed",
    attempts: failedRuns.map((a) => a.attempt),
    wasted,
    unknownWaste,
  };
}

// gatewayLine: one sentence for the gateway read leg. An enabled store that
// returns no rows means the requests predate correlation headers (historical
// runs) — say so instead of showing a bare 0.
function gatewayLine(g: DispatchBillGateway | undefined): string {
  if (!g) return "网关关联用量不可用。";
  if (g.source !== "gateway") return `网关关联用量不可用${g.note ? `：${g.note}` : ""}。`;
  const requests = (g.brain.requests || 0) + (g.worker.requests || 0);
  if (requests === 0) return "网关 0 请求（历史 run 无关联记录）。";
  const tokens = (g.brain.input_tokens || 0) + (g.brain.output_tokens || 0) +
    (g.worker.input_tokens || 0) + (g.worker.output_tokens || 0);
  return `网关 ${fmtNum(requests)} 请求 · ${fmtNum(tokens)} tokens。`;
}

export default function DispatchBill({ workItemId }: {
  workItemId: string;
}) {
  const [bill, setBill] = useState<DispatchBill | null>(null);
  const [err, setErr] = useState("");
  const [openDetail, setOpenDetail] = useState<number | null>(null);

  useEffect(() => {
    setBill(null);
    setErr("");
    setOpenDetail(null);
    api.dispatchBill(workItemId)
      .then(setBill)
      .catch((e: ApiError) => setErr(e.message));
  }, [workItemId]);

  const attempts = bill?.attempts ?? [];
  const anyUnknown = attempts.some(usageUnknown);
  const unknownCount = attempts.filter(usageUnknown).length;
  const totalTokens = attempts.reduce((sum, a) => sum + attemptTokens(a), 0);
  const totalCost = attempts.reduce((sum, a) => sum + (a.cost_usd || 0), 0);
  const outcome = attempts.some((a) => a.status === "done") ? "已完成"
    : attempts.some((a) => a.status === "queued" || a.status === "running") ? "进行中"
    : attempts.length ? "失败" : "—";
  const firstStarted = attempts.map((a) => Date.parse(a.started_at)).filter(Number.isFinite).sort((x, y) => x - y)[0];
  const lastFinished = attempts.map((a) => Date.parse(a.finished_at)).filter(Number.isFinite).sort((x, y) => x - y).at(-1);
  const wallClock = firstStarted !== undefined
    ? fmtDuration((lastFinished ?? Date.now()) - firstStarted)
    : "—";
  const lastDone = attempts.filter((a) => a.status === "done").at(-1);
  const verdict = verdictOf(attempts, totalTokens);

  return (
    <div className="space-y-3">
      <div className="flex items-center gap-2 border-b border-zinc-200/60 pb-3 dark:border-zinc-800">
        <h3 className="flex-1 truncate text-sm font-medium">任务账单 · {workItemId}</h3>
      </div>
      {err && <p className="text-sm text-zinc-500 dark:text-zinc-400">{err}</p>}
      {bill && (
        <>
          <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
            <span className="font-mono text-2xl font-semibold tabular-nums">
              {anyUnknown ? "≥ " : ""}{fmtNum(totalTokens)}
              <span className="ml-1 text-xs font-normal text-zinc-500 dark:text-zinc-400">tokens</span>
            </span>
            {totalCost > 0 && <span className="font-mono text-sm tabular-nums text-zinc-500 dark:text-zinc-400">{fmtCost(totalCost)}</span>}
            <span className="text-sm font-medium">{outcome}</span>
            <span className="text-sm text-zinc-500 dark:text-zinc-400">{wallClock}</span>
          </div>
          {verdict.kind === "clean" && (
            <p className="flex items-center gap-1.5 text-sm text-emerald-700 dark:text-emerald-400">
              <CircleCheck size={14} className="shrink-0" />
              一次到位 · 零返工
            </p>
          )}
          {verdict.kind === "failed" && (
            <p className="flex items-start gap-1.5 text-sm text-amber-600 dark:text-amber-400">
              <TriangleAlert size={14} className="mt-0.5 shrink-0" />
              <span>
                第 {verdict.attempts.join("、")} 次尝试失败，
                {verdict.unknownWaste
                  ? verdict.wasted > 0 ? `浪费 ≥ ${fmtNum(verdict.wasted)} tokens（未知用量未计入）` : "浪费无法计入（用量未知）"
                  : `浪费 ${fmtNum(verdict.wasted)} tokens`}
              </span>
            </p>
          )}
          {verdict.kind === "rework" && (
            <p className={"flex items-start gap-1.5 text-sm " +
              (verdict.ratio > REWORK_ALARM ? "text-red-600 dark:text-red-400" : "text-amber-600 dark:text-amber-400")}>
              <TriangleAlert size={14} className="mt-0.5 shrink-0" />
              <span>
                返工 {Math.round(verdict.ratio * 100)}%：{verdict.failed} 次失败浪费
                {verdict.unknownWaste ? " ≥" : " "}{fmtNum(verdict.wasted)} tokens，成功件 {fmtNum(attemptTokens(lastDone!))}
              </span>
            </p>
          )}
          {unknownCount > 0 && (
            <p className="text-xs text-zinc-500 dark:text-zinc-400">另有 {unknownCount} 笔未知用量（缺失最终 usage，不计零）</p>
          )}
          <ul className="divide-y divide-zinc-200/60 dark:divide-zinc-800">
            {attempts.map((a) => {
              const isDeliverable = a === lastDone;
              const failed = a.status === "error" || a.status === "blocked";
              return (
                <li key={a.id}>
                  <button type="button" aria-expanded={openDetail === a.id}
                    onClick={() => setOpenDetail(openDetail === a.id ? null : a.id)}
                    className="flex w-full items-center gap-3 py-2 text-left text-sm">
                    <span className="w-14 shrink-0 text-zinc-500 dark:text-zinc-400">第 {a.attempt} 次</span>
                    <span className={"w-14 shrink-0 " +
                      (isDeliverable ? "text-emerald-700 dark:text-emerald-400" : failed ? "text-red-600 dark:text-red-400" : "")}>
                      {STATUS_LABEL[a.status] ?? a.status}
                    </span>
                    {isDeliverable && <span className="shrink-0 text-[11px] text-emerald-700 dark:text-emerald-400">交付件</span>}
                    <span className={"ml-auto font-mono tabular-nums " + (failed && !isDeliverable ? "text-zinc-400 dark:text-zinc-500" : "")}>
                      {usageUnknown(a) ? "未知" : fmtNum(attemptTokens(a))}
                    </span>
                    {openDetail === a.id ? <ChevronUp size={13} className="shrink-0 text-zinc-400" /> : <ChevronDown size={13} className="shrink-0 text-zinc-400" />}
                  </button>
                  {openDetail === a.id && (
                    <p className="pb-3 text-xs text-zinc-500 dark:text-zinc-400">
                      {usageUnknown(a)
                        ? "缺少最终 usage；不估成零。"
                        : `输入 ${fmtNum(a.tokens_in || 0)} + 输出 ${fmtNum(a.tokens_out || 0)} tokens。调用号：${bill.work_item_id}-C${a.attempt}。`}
                      {a.error ? ` 失败原因：${a.error}` : ""}
                    </p>
                  )}
                </li>
              );
            })}
          </ul>
          <p className="text-xs text-zinc-500 dark:text-zinc-400">{gatewayLine(bill.gateway)}</p>
          <p className="text-xs text-zinc-400 dark:text-zinc-500">
            重派同件不双计，只记 dispatch_runs 自身账。
          </p>
        </>
      )}
    </div>
  );
}
