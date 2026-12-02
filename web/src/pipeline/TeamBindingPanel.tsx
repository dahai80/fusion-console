import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, Loader2, UserRound } from "lucide-react";
import { api } from "../api";

// P3 team binding: the agent-studio team the pipeline registers its members
// into. The factory-ai P3 probe matches teams.list against the five team.yaml
// workers — the registered team name is not exposed in the state payload, so
// it is surfaced here as a visible label (M4 task 8).
const PIPELINE_TEAM = "bizplane-pipeline";

type TeamBindingProps = {
    onChanged: () => void;
};

// TeamBindingPanel: P3 add-member UI. Lists the agent-studio daemon's
// registered agents (GET /api/team/agents) and registers the picked agent
// into the pipeline team via the existing console passthrough
// POST /api/team/op op=register_member (team.roster_register). Membership
// comes from the daemon snapshot (GET /api/team/view?team=...) so agents
// already on the roster drop out of the pick-list; when that snapshot is
// unavailable the full list is shown and a duplicate registration fails
// visibly with the daemon error verbatim. Success refreshes the panel and
// re-runs the P3 probe through onChanged (server-computed).
export default function TeamBindingPanel({ onChanged }: TeamBindingProps) {
    const [agents, setAgents] = useState<Record<string, any>[] | null>(null);
    const [agentsErr, setAgentsErr] = useState("");
    const [members, setMembers] = useState<string[] | null>(null);
    const [busyId, setBusyId] = useState("");
    const [msg, setMsg] = useState("");
    const [err, setErr] = useState("");

    const load = (isAlive: () => boolean = () => true) => {
        api.teamAgents()
            .then((res) => {
                if (!isAlive()) return;
                setAgents(Array.isArray(res.agents) ? res.agents : []);
            })
            .catch((e: unknown) => {
                if (!isAlive()) return;
                setAgentsErr(e instanceof Error ? e.message : String(e));
                setAgents(null);
            });
        api.teamView(PIPELINE_TEAM)
            .then((snap) => {
                if (!isAlive()) return;
                if (!snap.connected) {
                    setMembers(null);
                    return;
                }
                setMembers((snap.roster ?? [])
                    .map((m) => String(m.name || m.member_id || ""))
                    .filter((n) => n !== ""));
            })
            .catch(() => {
                if (!isAlive()) return;
                setMembers(null);
            });
    };

    useEffect(() => {
        let alive = true;
        load(() => alive);
        return () => { alive = false; };
    }, []);

    const agentIdOf = (a: Record<string, any>) => String(a.agent_id || a.id || a.name || "");
    const candidates = (agents ?? []).filter((a) => {
        if (members == null) return true;
        return !members.includes(agentIdOf(a)) && !members.includes(String(a.name || ""));
    });

    const add = (a: Record<string, any>) => {
        const id = agentIdOf(a);
        if (!id || busyId) return;
        const label = String(a.name || id);
        setBusyId(id);
        setMsg("");
        setErr("");
        api.teamOp({
            op: "register_member",
            agent_id: id,
            name: label,
            team: PIPELINE_TEAM,
            status: "idle",
            capabilities: Array.isArray(a.capabilities) ? a.capabilities.map(String) : [],
        })
            .then(() => {
                setMsg(`已添加成员 ${label} → 团队 ${PIPELINE_TEAM}`);
                load();
                onChanged();
            })
            .catch((e: unknown) => setErr(e instanceof Error ? e.message : String(e)))
            .finally(() => setBusyId(""));
    };

    return (
        <div className="rounded-xl border border-zinc-200/80 px-3 py-2 dark:border-zinc-800">
            <div className="flex items-center gap-2">
                <UserRound size={14} className="text-zinc-400" />
                <span className="flex-1 text-xs font-medium text-zinc-700 dark:text-zinc-200">添加成员</span>
                <span className="rounded-lg bg-zinc-100 px-1.5 py-0.5 font-mono text-xs text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400">{PIPELINE_TEAM}</span>
            </div>
            <div className="mt-1 text-xs leading-relaxed text-zinc-500">
                从 agent-studio 已注册 worker 中选择并加入绑定团队；加入后探针重新比对五角色。
            </div>
            {agents === null ? (
                <div className="mt-2 flex items-center gap-2 text-xs text-zinc-400">
                    {agentsErr
                        ? <><AlertTriangle size={12} className="text-amber-500" />成员列表读取失败：{agentsErr}</>
                        : <><Loader2 size={12} className="animate-spin" />成员列表读取中…</>}
                </div>
            ) : candidates.length === 0 ? (
                <div className="mt-2 flex items-center gap-2 text-xs text-zinc-400">
                    <CheckCircle2 size={12} className="text-emerald-500" />
                    绑定团队成员已覆盖全部注册 worker
                </div>
            ) : (
                <div className="mt-2 space-y-1">
                    {candidates.map((a) => {
                        const id = agentIdOf(a);
                        const name = String(a.name || id);
                        const adding = busyId === id;
                        return (
                            <div key={id} className="flex items-center gap-2 rounded-lg px-2 py-1 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-800/60">
                                <span className="flex-1 truncate text-zinc-700 dark:text-zinc-200">{name}</span>
                                <span className="truncate font-mono text-zinc-400">{id}</span>
                                <button type="button" onClick={() => add(a)} disabled={busyId !== ""}
                                    className={`shrink-0 rounded-lg px-2 py-0.5 text-xs font-medium ${adding
                                        ? "bg-indigo-600/70 text-white"
                                        : busyId
                                            ? "cursor-not-allowed bg-zinc-100 text-zinc-400 dark:bg-zinc-800"
                                            : "bg-indigo-600 text-white hover:bg-indigo-500"}`}>
                                    {adding ? "添加中…" : "添加"}
                                </button>
                            </div>
                        );
                    })}
                </div>
            )}
            {msg && (
                <div className="mt-2 flex items-center gap-2 text-xs text-emerald-700 dark:text-emerald-300">
                    <CheckCircle2 size={12} className="shrink-0" />{msg}
                </div>
            )}
            {err && (
                <div className="mt-2 flex items-start gap-2 rounded-lg border border-red-300 bg-red-50 px-2 py-1 text-xs text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">
                    <AlertTriangle size={12} className="mt-0.5 shrink-0" />
                    <span className="break-all">添加失败：{err}</span>
                </div>
            )}
        </div>
    );
}
