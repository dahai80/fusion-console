import { AlertTriangle, FileBarChart, MailCheck, WifiOff } from "lucide-react";
import type { PipelineReport } from "./config";

import { tl } from "../i18n";
type ReportsPanelProps = {
    reports: PipelineReport[];
    reportsState: "ok" | "offline" | "error";
    selectedReportId: string | null;
    openReport: (id: string) => void;
};

// ReportsPanel: the 周报 ledger tab. Degraded legs (offline envelope / daemon
// RPC error) each render their own note — never an indistinguishable
// "no reports" empty state (Task 8 extraction).
export default function ReportsPanel({ reports, reportsState, selectedReportId, openReport }: ReportsPanelProps) {
    return (
        <ul className="space-y-2">
            {reportsState !== "ok" && reports.length === 0 && (
                <li className={`flex items-start gap-2 rounded-xl border px-3 py-3 text-xs ${reportsState === "offline"
                    ? "border-amber-300 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300"
                    : "border-red-300 bg-red-50 font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300"}`}>
                    {reportsState === "offline"
                        ? <><WifiOff size={13} className="mt-0.5 shrink-0" /><span>{tl("周报离线 — domain-factory 集成未启用（离线 demo 配置），无真实周报数据。")}</span></>
                        : <><AlertTriangle size={13} className="mt-0.5 shrink-0" /><span>{tl("周报读取失败 — domain-factory 守护进程返回错误（fail-visible，请检查守护进程与 console 日志后重试）。")}</span></>}
                </li>
            )}
            {reportsState === "ok" && reports.length === 0 && (
                <li className="rounded-xl border border-dashed border-zinc-300 px-3 py-3 text-xs text-zinc-400 dark:border-zinc-700">
                    {tl("暂无周报 — domain-factory 按 outbound.yaml 的 report.interval（默认每周）自动构建；构建被红线拒绝或 sidecar 不可用时会显著记日志。")}
                </li>
            )}
            {reports.map((rp) => (
                <li key={rp.id}>
                    <button type="button" onClick={() => openReport(rp.id)}
                        className={`w-full rounded-xl border px-3 py-2.5 text-left transition ${rp.id === selectedReportId
                            ? "border-indigo-300 bg-indigo-50/60 dark:border-indigo-800 dark:bg-indigo-950/30"
                            : "border-zinc-200/80 bg-white hover:border-zinc-300 dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-zinc-700"}`}>
                        <div className="flex items-center gap-2">
                            <FileBarChart size={15} className="text-zinc-400" />
                            <span className="flex-1 truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{rp.id}</span>
                            {rp.sent_at
                                ? <span className="inline-flex items-center gap-1 rounded-lg bg-emerald-100 px-1.5 py-0.5 text-xs text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"><MailCheck size={11} />{tl("已发送")}</span>
                                : <span className="rounded-lg bg-amber-100 px-1.5 py-0.5 text-xs text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">{tl("仅产物")}</span>}
                        </div>
                        <div className="mt-1 pl-6 text-xs text-zinc-500">
                            {tl("生成于")} {rp.generated_at}{rp.sent_at ? tl(" · 发送于 {0}", rp.sent_at) : tl(" · 自发送未完成（sent_at NULL，fail-visible）")}
                        </div>
                    </button>
                </li>
            ))}
        </ul>
    );
}
