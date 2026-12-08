import { useEffect, useState } from "react";
import { ChevronDown, ChevronUp, Flag, Receipt, Timer, X } from "lucide-react";
import { api, ApiError, type DispatchBill, type DispatchBillAttempt, type DispatchBillGateway, type DispatchBillGatewayUsage } from "../api";
import { Button, Card } from "./ui";

// Task-efficiency bill drawer (issue #163): one work item's attempts, laid
// out after the approved prototype「任务账单」page (task-efficiency-review
// index.html). Numbers come from dispatch_runs only — cost_log is never
// summed in, so a run's own accounting is not double counted.
// Missing final usage renders as 未知, never 0; the item total then shows
// the lower bound with a ≥ prefix.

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

// gatewayTotal: RFC-012 1b (#176) parent total = sum of the gateway's
// unique requests (brain + worker), the authoritative cross-entry number.
function gatewayTotal(g: DispatchBillGateway): number {
  return (g.brain.input_tokens || 0) + (g.brain.output_tokens || 0) +
    (g.worker.input_tokens || 0) + (g.worker.output_tokens || 0);
}

function gatewayUsageLabel(u: DispatchBillGatewayUsage): string {
  if (!u.requests) return "0 请求";
  return `${fmtNum(u.requests)} 请求 · ${fmtNum((u.input_tokens || 0) + (u.output_tokens || 0))} tokens`;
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

export default function DispatchBill({ workItemId, onClose }: {
  workItemId: string;
  onClose: () => void;
}) {
  const [bill, setBill] = useState<DispatchBill | null>(null);
  const [err, setErr] = useState("");
  const [range, setRange] = useState("all");
  const [openDetail, setOpenDetail] = useState<number | null>(null);
  const [selected, setSelected] = useState<number | null>(null);

  useEffect(() => {
    setBill(null);
    setErr("");
    setRange("all");
    setOpenDetail(null);
    setSelected(null);
    api.dispatchBill(workItemId)
      .then((b) => {
        setBill(b);
        if (b.attempts.length > 0) setSelected(b.attempts[b.attempts.length - 1].attempt);
      })
      .catch((e: ApiError) => setErr(e.message));
  }, [workItemId]);

  const attempts = bill?.attempts ?? [];
  const inRange = attempts.filter((a) => range === "all" || String(a.attempt) === range);
  const anyUnknown = attempts.some(usageUnknown);
  const unknownCount = attempts.filter(usageUnknown).length;
  const totalTokens = attempts.reduce((sum, a) => sum + attemptTokens(a), 0);
  const rangeTokens = inRange.reduce((sum, a) => sum + attemptTokens(a), 0);
  const rangeUnknown = inRange.some(usageUnknown);

  const outcome = attempts.some((a) => a.status === "done") ? "已完成"
    : attempts.some((a) => a.status === "queued" || a.status === "running") ? "进行中"
    : attempts.length ? "失败" : "—";
  const firstStarted = attempts.map((a) => Date.parse(a.started_at)).filter(Number.isFinite).sort((x, y) => x - y)[0];
  const lastFinished = attempts.map((a) => Date.parse(a.finished_at)).filter(Number.isFinite).sort((x, y) => x - y).at(-1);
  const wallClock = firstStarted !== undefined
    ? fmtDuration((lastFinished ?? Date.now()) - firstStarted)
    : "—";
  const doneResult = attempts.filter((a) => a.status === "done" && a.result).at(-1)?.result ?? "";
  const sel = bill?.attempts.find((a) => a.attempt === selected) ?? null;

  return (
    <div className="fixed inset-0 z-40 flex justify-end bg-zinc-950/40" onClick={onClose}>
      <Card
        className="flex h-full w-full max-w-xl flex-col rounded-none border-y-0 border-r-0 p-0"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2 border-b border-zinc-200/60 p-4 dark:border-zinc-800">
          <h3 className="flex-1 truncate text-sm font-medium">任务账单 · {workItemId}</h3>
          <Button variant="ghost" onClick={onClose} aria-label="close">
            <X size={14} />
          </Button>
        </div>
        <div className="flex-1 space-y-5 overflow-auto p-4">
          {err && <p className="text-sm text-zinc-500 dark:text-zinc-400">{err}</p>}
          {bill && (
            <>
              <Card className="overflow-hidden">
                <div className="border-b border-zinc-200 p-5 dark:border-zinc-800">
                  <div className="flex items-center gap-2 text-xs text-indigo-700 dark:text-indigo-300">
                    <Receipt size={16} />
                    Console 派发 / {bill.work_item_id}
                  </div>
                  <h2 className="mt-2 text-xl font-semibold break-words">{bill.task}</h2>
                  <p className="mt-2 text-sm text-zinc-500 dark:text-zinc-400">
                    Console · dispatch / run_agent 重试同件绑定 · {bill.worker}
                  </p>
                </div>
                <div className="grid gap-5 p-5 sm:grid-cols-3">
                  <div>
                    <p className="text-xs text-zinc-500 dark:text-zinc-400">整件消耗 · 含返工</p>
                    <p className="mt-1 font-mono text-2xl font-semibold tabular-nums">
                      {anyUnknown ? "≥ " : ""}{fmtNum(totalTokens)}
                    </p>
                    <span className="text-xs">
                      tokens{anyUnknown ? ` · 另有 ${unknownCount} 笔未知` : " · 用量齐全"}
                    </span>
                  </div>
                  <div>
                    <p className="flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                      <Flag size={14} />业务结果
                    </p>
                    <p className="mt-2 font-semibold">{outcome}</p>
                    <p className="text-xs">{attempts.length} 次尝试</p>
                  </div>
                  <div>
                    <p className="flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                      <Timer size={14} />受理至验收
                    </p>
                    <p className="mt-2 font-semibold">{wallClock}</p>
                    <p className="text-xs">挂钟时间 · 非各步之和</p>
                  </div>
                </div>
                {/* Plan §4 minimal visible output: the 本次 / 整件 / 阶段 rows. */}
                <dl className="grid gap-2 border-t border-zinc-200 px-5 py-4 text-sm dark:border-zinc-800">
                  {([
                    ["本次尝试", sel, sel ? (usageUnknown(sel) ? "未知" : fmtNum(attemptTokens(sel))) : "—"],
                    ["整件 · 含返工", null, `${anyUnknown ? "≥ " : ""}${fmtNum(totalTokens)}`],
                    ["阶段 · 同对话派发", null, `${fmtNum(bill.stage.tokens)} tokens / ${bill.stage.runs} 次派发`],
                  ] as const).map(([label, , value]) => (
                    <div key={label} className="flex items-center justify-between gap-3">
                      <dt className="text-xs text-zinc-500 dark:text-zinc-400">{label}</dt>
                      <dd className="font-mono tabular-nums">{value}</dd>
                    </div>
                  ))}
                  {/* RFC-012 1b (#176): authoritative cross-entry total from
                      the gateway's unique requests; resolved counts once. */}
                  <div className="flex items-center justify-between gap-3">
                    <dt className="text-xs text-zinc-500 dark:text-zinc-400">
                      网关唯一请求 · 父任务总量
                    </dt>
                    <dd className="font-mono tabular-nums">
                      {bill.gateway?.source === "gateway" ? fmtNum(gatewayTotal(bill.gateway)) : "—"}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-3">
                    <dt className="text-xs text-zinc-500 dark:text-zinc-400">父任务 resolved</dt>
                    <dd className="font-mono tabular-nums">{bill.resolved ? "1 次" : "0 次"}</dd>
                  </div>
                </dl>
              </Card>
              <Card className="space-y-4 p-5">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <h3 className="font-semibold">每一步花在哪里</h3>
                  <label className="flex items-center gap-2 text-sm">
                    查看范围
                    <select
                      aria-label="查看范围"
                      value={range}
                      onChange={(e) => { setRange(e.target.value); setOpenDetail(null); }}
                      className="rounded-xl border border-zinc-200/80 bg-white px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-indigo-500/50 dark:border-zinc-700/80 dark:bg-zinc-900"
                    >
                      <option value="all">全部尝试</option>
                      {attempts.map((a) => (
                        <option key={a.attempt} value={String(a.attempt)}>第 {a.attempt} 次尝试</option>
                      ))}
                    </select>
                  </label>
                </div>
                {inRange.map((a) => (
                  <div key={a.id} className="rounded-xl border border-zinc-200 p-3 dark:border-zinc-700">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div className="min-w-0">
                        <p className="text-xs text-zinc-500 dark:text-zinc-400">
                          尝试 {a.attempt} · {STATUS_LABEL[a.status] ?? a.status}
                        </p>
                        <strong className="block truncate">{bill.worker}</strong>
                      </div>
                      <div className="flex items-center gap-3">
                        <span className="font-mono tabular-nums">
                          {usageUnknown(a) ? "未知" : fmtNum(attemptTokens(a))}
                        </span>
                        <Button
                          variant="outline"
                          aria-expanded={openDetail === a.id}
                          onClick={() => setOpenDetail(openDetail === a.id ? null : a.id)}
                        >
                          {openDetail === a.id ? <>收起 <ChevronUp size={13} /></> : <>调用明细 <ChevronDown size={13} /></>}
                        </Button>
                      </div>
                    </div>
                    {openDetail === a.id && (
                      <p className="mt-3 border-t border-zinc-200 pt-3 text-sm dark:border-zinc-700">
                        {usageUnknown(a)
                          ? "缺少最终 usage；不估成零。"
                          : `输入 ${fmtNum(a.tokens_in || 0)} + 输出 ${fmtNum(a.tokens_out || 0)} tokens。 调用号：${bill.work_item_id}-C${a.attempt}。`}
                        {a.error ? ` 失败原因：${a.error}` : ""}
                      </p>
                    )}
                  </div>
                ))}
                <p className="text-right text-sm">
                  当前范围小计：{rangeUnknown ? "≥ " : ""}{fmtNum(rangeTokens)} tokens
                </p>
              </Card>
              <Card className="space-y-2 p-5">
                <h3 className="font-semibold">网关用量 · 按角色</h3>
                {bill.gateway?.source === "gateway" ? (
                  <>
                    <div className="flex items-center justify-between gap-3 text-sm">
                      <span className="text-zinc-500 dark:text-zinc-400">brain（主脑规划请求）</span>
                      <span className="font-mono tabular-nums">{gatewayUsageLabel(bill.gateway.brain)}</span>
                    </div>
                    <div className="flex items-center justify-between gap-3 text-sm">
                      <span className="text-zinc-500 dark:text-zinc-400">worker（{bill.worker}）</span>
                      <span className="font-mono tabular-nums">{gatewayUsageLabel(bill.gateway.worker)}</span>
                    </div>
                    {Object.entries(bill.gateway.attempts ?? {})
                      .sort(([a], [b]) => Number(a) - Number(b))
                      .map(([n, u]) => (
                        <div key={n} className="flex items-center justify-between gap-3 text-xs">
                          <span className="text-zinc-500 dark:text-zinc-400">尝试 {n}</span>
                          <span className="font-mono tabular-nums">{gatewayUsageLabel(u)}</span>
                        </div>
                      ))}
                    <p className="text-xs text-zinc-500 dark:text-zinc-400">
                      来自网关按 request 去重的关联记录；重放同一批记录总量不变。
                    </p>
                  </>
                ) : (
                  <p className="text-sm text-zinc-500 dark:text-zinc-400">
                    网关关联用量不可用{bill.gateway?.note ? `：${bill.gateway.note}` : ""}。
                    无法关联的用量保持未归因，不做估值补齐。
                  </p>
                )}
              </Card>
              <Card className="space-y-2 p-5">
                <h3 className="font-semibold">验收凭据与计量说明</h3>
                <p className="text-sm">{doneResult ? `最近完成结果：${doneResult}` : "验收未记录。"}</p>
                <p className="text-sm text-zinc-600 dark:text-zinc-300">
                  重派不创建第二件交付：同一请求的每次尝试都记入同一 {bill.work_item_id}。
                  账单只聚合 dispatch_runs 行自身账，不与 cost_log 相加，同一笔消耗不双计。
                </p>
                <p className="text-xs text-zinc-500 dark:text-zinc-400">
                  责任方：{bill.user || "未知"} · 金额未提供时不展示为零
                </p>
              </Card>
            </>
          )}
        </div>
      </Card>
    </div>
  );
}
