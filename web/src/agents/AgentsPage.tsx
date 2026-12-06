import { useState } from "react";
import { Bot, Brain, Database, Puzzle, Terminal, Wrench } from "lucide-react";
import { SkillsPanel } from "../SkillsPanel";
import WorkersSection from "./WorkersSection";
import BrainSection from "./BrainSection";
import ToolsSection from "./ToolsSection";
import MemorySection from "./MemorySection";
import { SegmentedTabs } from "../components/ui";

// Agents page: two top-level tabs — Coding agents (workers, brain, skills,
// and the command-line tools workers run on) and Memory (Tools) (the
// fusion-memory hub installer). The open tabs survive a reload of the same
// browser tab.
type TopTab = "coding" | "memory";
type Tab = "workers" | "brain" | "skills" | "tools";
const TOPS: { id: TopTab; label: string; icon: typeof Bot }[] = [
  { id: "coding", label: "Coding agents", icon: Terminal },
  { id: "memory", label: "Memory (Tools)", icon: Database },
];
const TABS: { id: Tab; label: string; icon: typeof Bot }[] = [
  { id: "workers", label: "Worker", icon: Bot },
  { id: "brain", label: "大脑", icon: Brain },
  { id: "skills", label: "Skills", icon: Puzzle },
  { id: "tools", label: "工具", icon: Wrench },
];
const TAB_KEY = "fc-agents-tab";
const TOP_KEY = "fc-agents-top";

function initialTab(): Tab {
  try {
    const t = sessionStorage.getItem(TAB_KEY);
    if (TABS.some((x) => x.id === t)) return t as Tab;
  } catch { /* storage blocked */ }
  return "workers";
}

function initialTop(): TopTab {
  try {
    const t = sessionStorage.getItem(TOP_KEY);
    if (TOPS.some((x) => x.id === t)) return t as TopTab;
  } catch { /* storage blocked */ }
  return "coding";
}

export default function AgentsPage() {
  const [top, setTopState] = useState<TopTab>(initialTop);
  const [tab, setTabState] = useState<Tab>(initialTab);
  const setTop = (t: TopTab) => {
    setTopState(t);
    try { sessionStorage.setItem(TOP_KEY, t); } catch { /* storage blocked */ }
  };
  const setTab = (t: Tab) => {
    setTabState(t);
    try { sessionStorage.setItem(TAB_KEY, t); } catch { /* storage blocked */ }
  };
  const goTools = () => { setTop("coding"); setTab("tools"); };
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-4xl px-4 pb-10 pt-4 sm:px-6 sm:pt-6">
        <SegmentedTabs label="Agents sections" tabs={TOPS} value={top} onChange={setTop} strong className="mb-3" />
        {top === "memory" && <MemorySection />}
        {top === "coding" && (
          <>
            <SegmentedTabs label="Coding agents" tabs={TABS} value={tab} onChange={setTab} className="mb-4" />
            {tab === "workers" && <WorkersSection onGoTools={goTools} />}
            {tab === "brain" && <BrainSection onGoTools={goTools} />}
            {tab === "skills" && <SkillsPanel />}
            {tab === "tools" && <ToolsSection />}
          </>
        )}
      </div>
    </div>
  );
}
