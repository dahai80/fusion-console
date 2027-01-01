import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api";
import { Button } from "../components/ui";
import { tl } from "../i18n";
import { createTeamReadGuard } from "./operations";
import { SALES_CAPABILITIES, type SalesCapability, type SalesLearning } from "../sales/sales";

// Sales Learning panel: per-capability calibration summary, sample health
// and rollback target selection. Rollback only arms when a named profile
// version exists (calibrated state); a baseline refuses by construction.

const capabilities = SALES_CAPABILITIES;

export default function SalesLearningPanel({ enabled }: { enabled: boolean }) {
    const [capability, setCapability] = useState<SalesCapability>("discovery");
    const [view, setView] = useState<SalesLearning | null>(null);
    const [error, setError] = useState("");
    const [busy, setBusy] = useState(false);
    const guard = useRef(createTeamReadGuard());

    useEffect(() => {
        if (!enabled) return;
        const token = guard.current.begin();
        api.getSalesLearning(capability).then((res) => {
            if (!guard.current.current(token)) return;
            setView(res);
        }).catch((cause) => {
            if (!guard.current.current(token)) return;
            setView(null);
            setError(cause instanceof Error ? cause.message : String(cause));
        });
    }, [capability, enabled]);

    const rollback = useCallback(async () => {
        if (!view?.profile_id) return;
        setBusy(true);
        setError("");
        try {
            await api.rollbackSalesLearning({ capability, profile_id: view.profile_id });
            const res = await api.getSalesLearning(capability);
            setView(res);
        } catch (cause) {
            setError(cause instanceof Error ? cause.message : String(cause));
        } finally {
            setBusy(false);
        }
    }, [capability, view]);

    if (!enabled) {
        return <div className="rounded-xl border border-zinc-200/80 bg-zinc-500/5 p-3 text-xs text-zinc-500 dark:border-zinc-800" data-testid="sales-learning-offline">
            {tl("Sales Copilot 学习面板需要 domain-factory 集成")}
        </div>;
    }

    return <div className="rounded-xl border border-zinc-200/80 p-3 text-xs dark:border-zinc-800" data-testid="sales-learning-panel">
        <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs font-semibold">{tl("报价学习")}</p>
            <select value={capability} onChange={(e) => setCapability(e.target.value as SalesCapability)} data-testid="sales-learning-capability"
                className="rounded-md border border-zinc-300 bg-white px-2 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-900">
                {capabilities.map((c) => <option key={c} value={c}>{c}</option>)}
            </select>
        </div>
        {error && <p className="mt-2 rounded-md bg-red-500/10 px-2 py-1 text-[11px] text-red-600 dark:text-red-400" data-testid="sales-learning-error">{error}</p>}
        {view && <div className="mt-2 space-y-2">
            <div className="grid grid-cols-3 gap-2">
                <div><p className="text-zinc-400">{tl("状态")}</p><p data-testid="sales-learning-state">{view.state}</p></div>
                <div><p className="text-zinc-400">{tl("样本数")}</p><p data-testid="sales-learning-sample">{view.sample_size}</p></div>
                <div><p className="text-zinc-400">{tl("已排除")}</p><p data-testid="sales-learning-excluded">{view.excluded}</p></div>
            </div>
            {view.calibration && <div className="rounded-lg bg-indigo-500/5 p-2" data-testid="sales-learning-calibration">
                <p>{tl("金额系数")} {view.calibration.amount_ratio} · {tl("天数系数")} {view.calibration.duration_ratio} · {tl("利润下限")} {view.calibration.margin_floor_pct}%</p>
                <p className="mt-1 text-[11px] text-zinc-500">{view.calibration.explanation}</p>
            </div>}
            {(view.data_quality || []).length > 0 && <ul className="list-disc pl-4 text-[11px] text-zinc-500">
                {view.data_quality!.map((d, i) => <li key={i}>{d}</li>)}
            </ul>}
            <div className="flex flex-wrap items-center gap-2">
                <span className="text-zinc-400">{tl("回滚目标")}</span>
                <span data-testid="sales-rollback-target">{view.profile_id ? `#${view.profile_id}` : tl("无可回滚版本")}</span>
                <Button variant="outline" disabled={busy || !view.profile_id} onClick={() => void rollback()} data-testid="sales-rollback-btn">{tl("回滚")}</Button>
            </div>
        </div>}
    </div>;
}
