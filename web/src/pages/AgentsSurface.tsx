import { useEffect, useState } from "react";
import { Bot, Gauge, Users } from "lucide-react";
import { api } from "../api";
import AgentsPage from "../agents/AgentsPage";
import TeamPage from "../TeamPage";
import { tl } from "../i18n";

// One compact figure: today's spend. GET /api/costs returns per-day rows with
// no server-side today aggregate, so bucket client-side. The server buckets
// `day` in the viewer's time zone (tz param), so compare the local day string.
function TodayCost() {
  const [usd, setUsd] = useState<number | null>(null);
  useEffect(() => {
    let stopped = false;
    const load = () => api.costs().then((r) => {
      if (stopped) return;
      // Shared harness offline (v1.6): show "—", never a fake $0.00.
      if (r.source === "offline") { setUsd(null); return; }
      // /api/costs buckets days in the viewer's time zone (tz param), so
      // compare against the local calendar day, not UTC.
      const today = new Date().toLocaleDateString("sv");
      const rows = (r.report ?? []) as { day?: string; cost_usd?: number }[];
      setUsd(rows.filter((c) => c.day === today).reduce((s, c) => s + (c.cost_usd ?? 0), 0));
    }).catch(() => { if (!stopped) setUsd(null); });
    load();
    const t = setInterval(load, 60000);
    return () => { stopped = true; clearInterval(t); };
  }, []);
  return (
    <span className="inline-flex items-center gap-1.5">
      <Gauge size={13} className="text-indigo-500" /> {tl("today cost")}{" "}
      <span className="font-semibold text-zinc-700 dark:text-zinc-200">{usd === null ? "—" : `$${usd.toFixed(2)}`}</span>
    </span>
  );
}

// Agents surface: worker/brain config plus the studio teams view (folded
// Team page) as inner tabs. A ?team=<name> deep link lands on the teams tab
// with that team selected (TeamPage reads the param itself on mount).
export default function AgentsSurface() {
  const [tab, setTab] = useState<"workers" | "teams">(() =>
    new URLSearchParams(window.location.search).has("team") ? "teams" : "workers");
  return (
    <div className="flex h-full flex-col">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-200/80 px-4 pt-2 dark:border-zinc-800">
        <div className="flex">
          {([["workers", "Workers", Bot], ["teams", "Teams", Users]] as const).map(([id, label, Icon]) => (
            <button
              key={id}
              aria-pressed={tab === id}
              onClick={() => setTab(id)}
              className={`inline-flex items-center gap-2 rounded-t-xl px-4 py-2 text-sm font-medium transition-colors ${
                tab === id
                  ? "border border-b-0 border-zinc-200/80 bg-white text-indigo-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-indigo-400"
                  : "text-zinc-500 hover:text-zinc-700 dark:text-zinc-400 dark:hover:text-zinc-200"
              }`}
            >
              <Icon size={15} /> {label}
            </button>
          ))}
        </div>
        <TodayCost />
      </div>
      <div className="min-h-0 flex-1">
        {tab === "workers" ? <AgentsPage /> : <div className="h-full overflow-y-auto"><TeamPage /></div>}
      </div>
    </div>
  );
}
