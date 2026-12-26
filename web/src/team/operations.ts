export type TeamAttempt = {
  task_id: string;
  title: string;
  status: string;
  assignee: string;
  latest_attempt: number;
  run_status: string;
  event_count: number;
  usage_available: boolean;
  tokens_in?: number;
  tokens_out?: number;
  error?: string;
};

export type TeamActivity = {
  task_id: string;
  title: string;
  attempt: number;
  member_name: string;
  timestamp: string | null;
  type: string;
  summary: string;
};

export type TeamOperations = {
  source: string;
  fetched_at?: string;
  team: string;
  snapshot?: {
    team: string;
    status?: string;
    roster?: Record<string, any>[];
    tasks?: Record<string, any>[];
    alerts?: string[];
  };
  display_names: Record<string, string>;
  spend: Record<string, number> | null;
  attempts: TeamAttempt[];
  activity: TeamActivity[];
  warnings: string[];
};

export function createTeamReadGuard() {
  let generation = 0;
  return {
    begin: () => ++generation,
    invalidate: () => { generation++; },
    current: (token: number) => token === generation,
  };
}

export function isOperationsForTeam(data: Pick<TeamOperations, "team">, selected: string): boolean {
  return data.team === selected;
}

export function budgetPercent(spent: number, budget: number): number | null {
  if (budget <= 0) return null;
  return Math.min(100, Math.round((spent / budget) * 100));
}

export function formatMemberName(memberID: string, aliases: Record<string, string>): string {
  return aliases[memberID]?.trim() || memberID;
}

export function formatActivityTime(timestamp: string | null | undefined): string {
  if (!timestamp) return "Unknown time";
  const date = new Date(timestamp);
  return Number.isNaN(date.getTime()) ? "Unknown time" : date.toLocaleString();
}

export function taskCounts(tasks: { status?: string }[]) {
  const counts = { queued: 0, running: 0, done: 0, failed: 0, cancelled: 0 };
  for (const task of tasks) {
    const status = (task.status || "pending").toLowerCase();
    if (["done", "completed", "success", "finished"].includes(status)) counts.done++;
    else if (["failed", "error"].includes(status)) counts.failed++;
    else if (["cancelled", "canceled"].includes(status)) counts.cancelled++;
    else if (["running", "in_progress"].includes(status)) counts.running++;
    else counts.queued++;
  }
  return counts;
}

export function memberWorkload(memberID: string, tasks: { assignee?: string; member?: string; status?: string }[]) {
  const assigned = tasks.filter((task) => (task.assignee || task.member) === memberID);
  return {
    queued: assigned.filter((task) => !["running", "in_progress", "done", "completed", "success", "failed", "cancelled"].includes((task.status || "").toLowerCase())).length,
    running: assigned.filter((task) => ["running", "in_progress"].includes((task.status || "").toLowerCase())).length,
    capacity: 0,
  };
}
