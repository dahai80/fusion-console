import { useEffect, useState } from "react";
import { ChevronDown, ChevronUp, CircleCheck, TriangleAlert } from "lucide-react";
import { api, ApiError, type DispatchBill } from "../api";
import { attemptTokens, fmtNum, gatewayLine, REWORK_ALARM, usageUnknown, verdictOf } from "./dispatchBillModel";

import { tl } from "../i18n";
// Task-efficiency bill, verdict-first layout (issue #163): the headline is
// what the viewer should feel — rework waste, or a clean one-shot delivery.
// Numbers come from dispatch_runs only — cost_log is never summed in, so a
// run's own accounting is not double counted. Missing final usage renders
// as 未知, never 0; totals then show the lower bound with a ≥ prefix.

function fmtCost(n: number): string {
  return `$${n.toFixed(2)}`;
}

function fmtDuration(ms: number): string {
  const total = Math.max(0, Math.round(ms / 1000));
  if (total < 60) return tl("{0} 秒", total);
  if (total < 3600) return tl("{0} 分 {1} 秒", Math.floor(total / 60), total % 60);
  return tl("{0} 小时 {1} 分", Math.floor(total / 3600), Math.floor((total % 3600) / 60));
}

const STATUS_LABEL: Record<string, string> = {
  get queued() { return tl("排队中"); }, get running() { return tl("运行中"); }, get done() { return tl("已完成"); }, get blocked() { return tl("受阻"); }, get error() { return tl("失败"); },
};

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
  const outcome = attempts.some((a) => a.status === "done") ? tl("已完成")
    : attempts.some((a) => a.status === "queued" || a.status === "running") ? tl("进行中")
    : attempts.length ? tl("失败") : "—";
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
        <h3 className="flex-1 truncate text-sm font-medium">{tl("任务账单 ·")} {workItemId}</h3>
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
              {tl("一次到位 · 零返工")}
            </p>
          )}
          {verdict.kind === "failed" && (
            <p className="flex items-start gap-1.5 text-sm text-amber-600 dark:text-amber-400">
              <TriangleAlert size={14} className="mt-0.5 shrink-0" />
              <span>
                {tl("第")} {verdict.attempts.join("、")} {tl("次尝试失败，")}
                {verdict.unknownWaste
                  ? verdict.wasted > 0 ? tl("浪费 ≥ {0} tokens（未知用量未计入）", fmtNum(verdict.wasted)) : tl("浪费无法计入（用量未知）")
                  : tl("浪费 {0} tokens", fmtNum(verdict.wasted))}
              </span>
            </p>
          )}
          {verdict.kind === "rework" && (
            <p className={"flex items-start gap-1.5 text-sm " +
              (verdict.ratio > REWORK_ALARM ? "text-red-600 dark:text-red-400" : "text-amber-600 dark:text-amber-400")}>
              <TriangleAlert size={14} className="mt-0.5 shrink-0" />
              <span>
                {tl("返工")} {Math.round(verdict.ratio * 100)}%：{verdict.failed > 0 ? tl("{0} 次失败", verdict.failed) : tl("{0} 次重做", verdict.priorCount)}{tl("浪费")}
                {verdict.unknownWaste ? " ≥" : " "}{fmtNum(verdict.wasted)} {tl("tokens，成功件")} {fmtNum(attemptTokens(lastDone!))}
              </span>
            </p>
          )}
          {verdict.kind === "unsettled_fail" && (
            <p className="flex items-start gap-1.5 text-sm text-red-600 dark:text-red-400">
              <TriangleAlert size={14} className="mt-0.5 shrink-0" />
              <span>
                {tl("尚未交付：")}{verdict.failed} {tl("次尝试失败/受阻，")}
                {verdict.unknownWaste
                  ? verdict.wasted > 0 ? tl("已消耗 ≥ {0} tokens（未知用量未计入）", fmtNum(verdict.wasted)) : tl("消耗无法计入（用量未知）")
                  : tl("已消耗 {0} tokens", fmtNum(verdict.wasted))}
              </span>
            </p>
          )}
          {unknownCount > 0 && (
            <p className="text-xs text-zinc-500 dark:text-zinc-400">{tl("另有")} {unknownCount} {tl("笔未知用量（缺失最终 usage，不计零）")}</p>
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
                    <span className="w-14 shrink-0 text-zinc-500 dark:text-zinc-400">{tl("第")} {a.attempt} {tl("次")}</span>
                    <span className={"w-14 shrink-0 " +
                      (isDeliverable ? "text-emerald-700 dark:text-emerald-400" : failed ? "text-red-600 dark:text-red-400" : "")}>
                      {STATUS_LABEL[a.status] ?? a.status}
                    </span>
                    {isDeliverable && <span className="shrink-0 text-[11px] text-emerald-700 dark:text-emerald-400">{tl("交付件")}</span>}
                    <span className={"ml-auto font-mono tabular-nums " + (failed && !isDeliverable ? "text-zinc-400 dark:text-zinc-500" : "")}>
                      {usageUnknown(a) ? tl("未知") : fmtNum(attemptTokens(a))}
                    </span>
                    {openDetail === a.id ? <ChevronUp size={13} className="shrink-0 text-zinc-400" /> : <ChevronDown size={13} className="shrink-0 text-zinc-400" />}
                  </button>
                  {openDetail === a.id && (() => {
                    const gwAtt = bill.gateway?.source === "gateway" ? bill.gateway.attempts?.[String(a.attempt)] : undefined;
                    const gwAttTok = gwAtt ? (gwAtt.input_tokens || 0) + (gwAtt.output_tokens || 0) : 0;
                    return (
                      <p className="pb-3 text-xs text-zinc-500 dark:text-zinc-400">
                        {bill.worker ? tl("执行器 {0} · ", bill.worker) : ""}
                        {usageUnknown(a)
                          ? tl("缺少最终 usage；不估成零。")
                          : tl("输入 {0} + 输出 {1} tokens。调用号：{2}-C{3}。", fmtNum(a.tokens_in || 0), fmtNum(a.tokens_out || 0), bill.work_item_id, a.attempt)}
                        {gwAtt && gwAtt.requests > 0 ? tl(" 网关 {0} 请求（{1} tokens）。", fmtNum(gwAtt.requests), fmtNum(gwAttTok)) : ""}
                        {a.error ? tl(" 失败原因：{0}", a.error) : ""}
                      </p>
                    );
                  })()}
                </li>
              );
            })}
          </ul>
          {bill.stage && bill.stage.runs > attempts.length && (
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              {tl("本对话共")} {fmtNum(bill.stage.runs)} {tl("次派发 · 合计")} {fmtNum(bill.stage.tokens)} tokens{bill.stage.cost_usd > 0 ? ` · ${fmtCost(bill.stage.cost_usd)}` : ""}。
            </p>
          )}
          <p className="text-xs text-zinc-500 dark:text-zinc-400">{gatewayLine(bill.gateway)}</p>
          <p className="text-xs text-zinc-400 dark:text-zinc-500">
            {tl("重派同件不双计，只记 dispatch_runs 自身账。")}
          </p>
        </>
      )}
    </div>
  );
}
