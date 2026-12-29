import { BriefcaseBusiness, CircleDollarSign, RefreshCw } from "lucide-react";
import { Badge, Button, Card } from "../components/ui";
import { tl } from "../i18n";
import { financeMetric, moneyMetric, openProjectCards, projectProgress, projectsState, type DashboardProjects } from "./operations";

export default function ProjectsOverview({ data, error, onRefresh, onOpenProject }: {
    data: DashboardProjects | null;
    error: string;
    onRefresh: () => void;
    onOpenProject: () => void;
}) {
    const state = projectsState(data, error);
    const projects = openProjectCards(data?.projects || []);
    const finance = data?.finance;
    const money = (value?: number | null) => moneyMetric(value, finance?.currency);
    const metrics = [
        { label: "Open orders", value: finance?.quoted_project_count ? financeMetric(finance.order_count) : "—", detail: tl("Awaiting an approved-quote read from domain-factory") },
        { label: "Quoted order amount", value: money(finance?.order_amount), detail: `${finance?.quoted_project_count || 0}/${finance?.project_count || 0} ${tl("quoted")}` },
        { label: "Received revenue", value: money(finance?.revenue), detail: tl("No payment ledger is available") },
        { label: "Recorded model costs", value: money(finance?.model_cost), detail: `${finance?.cost_project_count || 0}/${finance?.project_count || 0} ${tl("with cost rows")}` },
        { label: "Other costs", value: money(finance?.other_costs), detail: tl("No other-cost ledger is available") },
        { label: "Profit / margin", value: finance?.profit == null && finance?.profit_margin == null ? "—" : `${money(finance.profit)} / ${financeMetric(finance.profit_margin)}%`, detail: tl("Not computable without revenue and other costs") },
    ];
    return <div className="mx-auto max-w-7xl space-y-5 p-4 sm:p-6">
        <div className="flex flex-wrap items-start justify-between gap-3"><div><h2 className="text-lg font-semibold">{tl("Open project progress")}</h2><p className="mt-1 text-xs text-zinc-500">{tl("Commercial state from domain-factory. Accepted or sent deliveries are not payments.")}</p></div><Button variant="ghost" onClick={onRefresh}><RefreshCw size={14} />{tl("Refresh")}</Button></div>
        {error && <Card className="p-4 text-sm text-red-500">{error}</Card>}
        {state === "offline" && !error && <Card className="p-6 text-sm text-zinc-500"><Badge tone="warn">{tl("Offline")}</Badge><p className="mt-2">{tl("domain-factory is unavailable. No project or financial data is being substituted.")}</p></Card>}
        {state === "empty" && <Card className="p-6 text-center text-sm text-zinc-500">{tl("No open projects.")}</Card>}
        {(data?.warnings || []).map((warning, index) => <p key={index} className="text-xs text-amber-600 dark:text-amber-400">{warning}</p>)}
        {finance && <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">{metrics.map((metric) => <Card key={metric.label} className="p-4"><p className="text-xs text-zinc-500">{tl(metric.label)}</p><p className="mt-2 text-xl font-semibold tabular-nums">{metric.value}</p><p className="mt-2 text-xs text-zinc-400">{metric.detail}</p></Card>)}</div>}
        {projects.length > 0 && <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">{projects.map((project) => {
            const percent = projectProgress(project.completed_stages, project.total_stages);
            return <Card key={project.project_id} className="p-4"><div className="flex items-start justify-between gap-3"><div className="min-w-0"><h3 className="break-words font-medium">{project.title || project.code}</h3><p className="mt-1 font-mono text-xs text-zinc-400">{project.code || project.project_id}</p></div><BriefcaseBusiness size={16} className="shrink-0 text-zinc-400" /></div><div className="mt-4 flex items-center justify-between text-xs"><span>{project.completed_stages}/{project.total_stages} {tl("stages")}</span><span>{percent}%</span></div><div className="mt-2 h-2 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-700" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent} aria-label={`${project.title || project.code} ${tl("progress")}`}><div className="h-full rounded-full bg-indigo-500" style={{ width: `${percent}%` }} /></div><div className="mt-4 space-y-1 text-xs text-zinc-500"><p>{project.stage_name || project.stage_id || tl("No current stage")} · {project.state || tl("unknown")}</p><p>{tl("Worker")}: {project.worker || "—"}</p><p>{tl("Quote")}: {project.quote_price ? money(Number(project.quote_price)) : "—"}</p><p>{tl("Model cost")}: {project.cost_recorded ? money(project.model_cost) : "—"}</p></div>{(project.warnings || []).map((warning, index) => <p key={index} className="mt-2 text-xs text-amber-600">{warning}</p>)}<Button variant="ghost" className="mt-3 px-0 text-xs" onClick={onOpenProject}><CircleDollarSign size={13} />{tl("Open Pipeline")}</Button></Card>;
        })}</div>}
    </div>;
}
