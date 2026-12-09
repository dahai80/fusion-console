import { useState } from "react";
import { Bot, Brain, Database, Puzzle, Wrench } from "lucide-react";
import { SkillsPanel } from "../SkillsPanel";
import WorkersSection from "./WorkersSection";
import BrainSection from "./BrainSection";
import ToolsSection from "./ToolsSection";
import MemorySection from "./MemorySection";
import { SegmentedTabs } from "../components/ui";

import { tl } from "../i18n";
// Agents page: one tab strip — workers, brain, skills, the command-line
// tools workers run on, and Memory (the fusion-memory hub installer). It
// used to be two stacked strips (Coding agents / Memory above the four
// coding tabs), which made three levels of tabs under Agents > Workers.
// The open tab survives a reload of the same browser tab.
type Tab = "workers" | "brain" | "skills" | "tools" | "memory";
const TABS: { id: Tab; label: string; icon: typeof Bot }[] = [
  { id: "workers", label: "Worker", icon: Bot },
  { id: "brain", get label() { return tl("大脑"); }, icon: Brain },
  { id: "skills", label: "Skills", icon: Puzzle },
  { id: "tools", get label() { return tl("工具"); }, icon: Wrench },
  { id: "memory", label: "Memory", icon: Database },
];
const TAB_KEY = "fc-agents-tab";
// Legacy key of the removed top strip; "memory" there maps onto the tab.
const LEGACY_TOP_KEY = "fc-agents-top";

function initialTab(): Tab {
  try {
    if (sessionStorage.getItem(LEGACY_TOP_KEY) === "memory") return "memory";
    const t = sessionStorage.getItem(TAB_KEY);
    if (TABS.some((x) => x.id === t)) return t as Tab;
  } catch { /* storage blocked */ }
  return "workers";
}

export default function AgentsPage() {
  const [tab, setTabState] = useState<Tab>(initialTab);
  const setTab = (t: Tab) => {
    setTabState(t);
    try {
      sessionStorage.setItem(TAB_KEY, t);
      sessionStorage.removeItem(LEGACY_TOP_KEY);
    } catch { /* storage blocked */ }
  };
  const goTools = () => setTab("tools");
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-4xl px-4 pb-10 pt-4 sm:px-6 sm:pt-6">
        <SegmentedTabs label={tl("Agents sections")} tabs={TABS} value={tab} onChange={setTab} className="mb-4" />
        {tab === "workers" && <WorkersSection onGoTools={goTools} />}
        {tab === "brain" && <BrainSection onGoTools={goTools} />}
        {tab === "skills" && <SkillsPanel />}
        {tab === "tools" && <ToolsSection />}
        {tab === "memory" && <MemorySection />}
      </div>
    </div>
  );
}
