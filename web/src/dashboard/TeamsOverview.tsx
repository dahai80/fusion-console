import { useEffect, useState } from "react";
import { ExternalLink, RefreshCw, Users } from "lucide-react";
import { api, type TeamOperations } from "../api";
import { Badge, Button, Card } from "../components/ui";
import { tl } from "../i18n";
import OperationsPanel from "../team/OperationsPanel";
import { createTeamReadGuard, isOperationsForTeam } from "../team/operations";

export default function TeamsOverview({ onOpenTeam }: { onOpenTeam: (team: string) => void }) {
    const [teams, setTeams] = useState<string[]>([]);
    const [selected, setSelected] = useState("");
    const [guard] = useState(createTeamReadGuard);
    const [data, setData] = useState<TeamOperations | null>(null);
    const [error, setError] = useState("");
    const loadTeams = () => {
        setError("");
        api.teamTeams().then((result) => {
            const names = (result.teams || []).map((team) => team.name).filter(Boolean);
            setTeams(names);
            setSelected((current) => current && names.includes(current) ? current : names[0] || "");
        }).catch((e) => setError((e as Error).message));
    };
    const loadOperations = () => {
        if (!selected || document.visibilityState !== "visible") return;
        const token = guard.begin();
        setError("");
        api.teamOperations(selected).then((result) => {
            if (guard.current(token) && isOperationsForTeam(result, selected)) setData(result);
        }).catch((e) => {
            if (!guard.current(token)) return;
            setData(null);
            setError((e as Error).message);
        });
    };
    useEffect(loadTeams, []);
    useEffect(() => {
        guard.invalidate();
        setData(null);
        loadOperations();
        const timer = setInterval(loadOperations, 15000);
        document.addEventListener("visibilitychange", loadOperations);
        return () => {
            guard.invalidate();
            clearInterval(timer);
            document.removeEventListener("visibilitychange", loadOperations);
        };
    }, [selected]);
    return <div className="mx-auto max-w-7xl space-y-4 p-4 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-3"><div><h2 className="flex items-center gap-2 text-lg font-semibold"><Users size={18} />{tl("Team operations")}</h2><p className="mt-1 text-xs text-zinc-500">{tl("Task state, cumulative member spend, latest attempts, and recorded runtime events.")}</p></div><div className="flex gap-2"><Button variant="ghost" onClick={loadOperations}><RefreshCw size={14} />{tl("Refresh")}</Button>{selected && <Button variant="ghost" onClick={() => onOpenTeam(selected)}>{tl("Open Team")}<ExternalLink size={14} /></Button>}</div></div>
        <select aria-label={tl("Select Team")} value={selected} onChange={(event) => setSelected(event.target.value)} className="rounded-xl border border-zinc-200/80 bg-white px-3 py-2 text-sm dark:border-zinc-700 dark:bg-zinc-900">{!teams.length && <option value="">{tl("No Teams available")}</option>}{teams.map((team) => <option key={team} value={team}>{team}</option>)}</select>
        {error && <Card className="p-4 text-sm text-red-500">{error}</Card>}
        {!selected && !error && <Card className="p-6 text-center text-sm text-zinc-500">{tl("No Teams available")}</Card>}
        {selected && !data && !error && <Card className="p-6 text-center"><Badge tone="neutral">{tl("loading…")}</Badge></Card>}
        {data && isOperationsForTeam(data, selected) && <OperationsPanel data={data} compact onOpenRun={() => onOpenTeam(selected)} />}
    </div>;
}
