import { useState } from "react";
import { Activity, Eye, Pencil, Users, X } from "lucide-react";
import { Badge, Button, Card, Input } from "../components/ui";
import { api, type ApiError } from "../api";
import { tl } from "../i18n";
import { budgetPercent, formatActivityTime, formatMemberName, memberWorkload, taskCounts, type TeamOperations } from "./operations";

const columns = [
  { id: "queued", label: "Queued" },
  { id: "running", label: "Running" },
  { id: "done", label: "Done" },
  { id: "failed", label: "Failed" },
  { id: "cancelled", label: "Cancelled" },
];

function columnFor(status: string): string {
  const value = status.toLowerCase();
  if (["done", "completed", "success", "finished"].includes(value)) return "done";
  if (["failed", "error"].includes(value)) return "failed";
  if (["cancelled", "canceled"].includes(value)) return "cancelled";
  if (["running", "in_progress"].includes(value)) return "running";
  return "queued";
}

export default function OperationsPanel({
  data,
  compact = false,
  onOpenRun,
  onChanged,
}: {
  data: TeamOperations;
  compact?: boolean;
  onOpenRun: (taskID: string) => void;
  onChanged?: () => void;
}) {
  const [editing, setEditing] = useState<string | null>(null);
  const [alias, setAlias] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const counts = taskCounts(data.attempts || []);
  const saveAlias = async () => {
    if (!editing) return;
    setBusy(true);
    setError("");
    try {
      await api.setTeamDisplayName(data.team, editing, alias);
      setEditing(null);
      onChanged?.();
    } catch (e) {
      setError((e as ApiError).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={data.source === "api" ? "ok" : "warn"}>{data.source === "api" ? tl("Live") : tl("Offline")}</Badge>
        {data.fetched_at && <span className="text-xs text-zinc-400">{tl("Updated")}: {formatActivityTime(data.fetched_at)}</span>}
        <span className="text-xs text-zinc-400">{tl("Read-only execution view; aliases change display only")}</span>
      </div>
      {(data.warnings || []).map((warning, index) => <p key={index} className="text-xs text-amber-600 dark:text-amber-400">{warning}</p>)}
      <div className={`grid gap-3 ${compact ? "grid-cols-2 lg:grid-cols-5" : "grid-cols-2 sm:grid-cols-3 lg:grid-cols-5"}`}>
        {columns.map((column) => <Card key={column.id} className="p-3"><p className="text-xs text-zinc-500">{tl(column.label)}</p><p className="mt-1 text-2xl font-semibold tabular-nums">{counts[column.id as keyof typeof counts]}</p></Card>)}
      </div>
      <div className={`grid gap-4 ${compact ? "" : "xl:grid-cols-[1fr_1.4fr]"}`}>
        <Card className="p-4">
          <h3 className="mb-3 flex items-center gap-2 text-sm font-medium"><Users size={15} />{tl("Members")}</h3>
          <div className="space-y-3">
            {(data.snapshot?.roster || []).map((member, index) => {
              const id = String(member.name || member.member_id || index);
              const name = formatMemberName(id, data.display_names || {});
              const workload = memberWorkload(id, data.attempts || []);
              const budget = Number(member.budget_tokens || 0);
              const spend = data.spend?.[id];
              const percent = spend === undefined ? null : budgetPercent(spend, budget);
              return <div key={id} className="rounded-xl border border-zinc-200/80 p-3 dark:border-zinc-800">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0"><p className="truncate text-sm font-medium">{name}</p><p className="truncate font-mono text-xs text-zinc-400">{id}{member.role ? ` · ${member.role}` : ""}</p></div>
                  {!compact && <Button variant="ghost" className="shrink-0 px-2 py-1" aria-label={`${tl("Edit display name")}: ${id}`} onClick={() => { setEditing(id); setAlias(data.display_names?.[id] || ""); setError(""); }}><Pencil size={14} /></Button>}
                </div>
                <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-xs text-zinc-500">
                  <span>{member.presence || member.status || "unknown"}</span><span>{workload.running} {tl("running")} · {workload.queued} {tl("queued")}</span>
                  <span>{tl("Cumulative tokens")}: {spend === undefined ? "—" : spend.toLocaleString()}</span>
                </div>
                {percent !== null && <div className="mt-2"><div className="flex justify-between text-xs text-zinc-500"><span>{tl("Budget usage")}</span><span>{percent}%</span></div><div className="mt-1 h-1.5 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-700"><div className="h-full rounded-full bg-indigo-500" style={{ width: `${percent}%` }} /></div></div>}
              </div>;
            })}
            {!(data.snapshot?.roster || []).length && <p className="text-sm text-zinc-400">{tl("No roster reported by the daemon.")}</p>}
          </div>
        </Card>
        <Card className="p-4">
          <h3 className="mb-3 flex items-center gap-2 text-sm font-medium"><Activity size={15} />{tl("Recorded activity")}</h3>
          <div className="max-h-80 space-y-2 overflow-auto">
            {(data.activity || []).slice(0, compact ? 8 : 30).map((event, index) => <div key={`${event.task_id}-${event.attempt}-${index}`} className="border-b border-zinc-100 pb-2 text-xs last:border-0 dark:border-zinc-800"><div className="flex justify-between gap-2"><span className="font-medium">{event.type}</span><span className="shrink-0 text-zinc-400">{tl(formatActivityTime(event.timestamp))}</span></div><p className="mt-1 break-words text-zinc-500">{event.summary}</p><p className="mt-1 text-zinc-400">{formatMemberName(event.member_name, data.display_names || {})} · {event.task_id} · attempt {event.attempt}</p></div>)}
            {!(data.activity || []).length && <p className="text-sm text-zinc-400">{tl("No recorded activity yet.")}</p>}
          </div>
        </Card>
      </div>
      <div className={`grid gap-3 ${compact ? "sm:grid-cols-2 lg:grid-cols-3" : "md:grid-cols-2 xl:grid-cols-3"}`}>
        {(data.attempts || []).map((task) => <Card key={task.task_id} className="p-3"><div className="flex items-start justify-between gap-2"><div className="min-w-0"><p className="break-words text-sm font-medium">{task.title || task.task_id}</p><p className="mt-1 font-mono text-xs text-zinc-400">{task.task_id}</p></div><Badge tone={columnFor(task.status) === "failed" ? "err" : "neutral"}>{task.status || "pending"}</Badge></div><div className="mt-2 text-xs text-zinc-500"><p>{formatMemberName(task.assignee, data.display_names || {})}</p><p>{tl("Attempt")}: {task.latest_attempt || "—"} · {task.run_status || tl("No run")}</p><p>{tl("Latest attempt usage")}: {task.usage_available ? `${task.tokens_in ?? "—"} in / ${task.tokens_out ?? "—"} out` : "—"}</p>{task.error && <p className="mt-1 text-amber-600">{task.error}</p>}</div><Button variant="ghost" className="mt-2 px-2 py-1 text-xs" onClick={() => onOpenRun(task.task_id)}><Eye size={13} />{tl("View run")}</Button></Card>)}
      </div>
      {editing && <div className="fixed inset-0 z-50 flex items-center justify-center bg-zinc-950/40 p-4" role="dialog" aria-modal="true" aria-label={tl("Edit display name")}><Card className="w-full max-w-md p-5"><div className="flex items-center justify-between"><h2 className="font-medium">{tl("Edit display name")}</h2><Button variant="ghost" className="px-2 py-1" onClick={() => setEditing(null)}><X size={16} /></Button></div><p className="mt-1 text-xs text-zinc-500">{tl("Internal member ID stays unchanged")}: <span className="font-mono">{editing}</span></p><Input className="mt-4" value={alias} maxLength={64} onChange={(event) => setAlias(event.target.value)} placeholder={tl("Display name")} /><p className="mt-2 text-xs text-zinc-400">{tl("Up to 64 characters. Leave blank to remove the alias.")}</p>{error && <p className="mt-2 text-sm text-red-500">{error}</p>}<div className="mt-4 flex justify-end gap-2"><Button variant="ghost" onClick={() => setEditing(null)}>{tl("Cancel")}</Button><Button disabled={busy} onClick={saveAlias}>{tl("Save")}</Button></div></Card></div>}
    </div>
  );
}
