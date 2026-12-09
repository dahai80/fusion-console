import type { AgentInfo, Orchestrator, WorkerSettings, WorkerStatus } from "../api";

import { compactNumberEn, getLang, tl } from "../i18n";
// Pure helpers behind the Agents page: worker drafts, validation, the
// config/status merge and display strings. Kept free of React so they can be
// unit-tested with node --test.

export type Place = "github" | "worktree" | "standalone";

export type WorkerDraft = {
  agent: string;
  place: Place;
  repoUrl: string;
  branch: string;
  repoPath: string;
  name: string;
  workDir: string;
  provider: string;
  model: string;
  budget: number;
  memory: string;
};

export type WorkerRow = {
  key: string;
  cfg: WorkerSettings;
  st?: WorkerStatus;
};

const TOOL_LABELS: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  opencode: "OpenCode",
  "fusion-code": "Fusion Code",
  atlascode: "AtlasCode",
  agy: "agy",
};

export const toolLabel = (agent: string) => TOOL_LABELS[agent.toLowerCase()] ?? agent;
// Tools that run on the user's own subscription and never report a dollar
// cost: showing their cost_usd would read as a misleading "$0.00".
const SUBSCRIPTION_TOOLS = new Set(["agy"]);
export const isSubscriptionTool = (agent: string) => SUBSCRIPTION_TOOLS.has(agent.toLowerCase());
export const SUBSCRIPTION_COST_LABEL = "谷歌会员 · 不计费";
export const SUBSCRIPTION_COST_HINT = "agy 走你自己的谷歌会员，不回传美元成本";

export const workerKey = (w: Pick<WorkerSettings, "name" | "agent">) => (w.name || "").trim() || w.agent;

export function emptyOrchestrator(): Orchestrator {
  return { mode: "confirm", brain_agent: "claude", repos: [], workers: [], configured: false, worker_memory: "notes" };
}

// Tools a worker can run on: the configured CLI adapters, not the worker
// entries the agents endpoint also lists. Detected tools come first.
export function toolChoices(agents: AgentInfo[]): AgentInfo[] {
  return agents.filter((a) => !a.is_worker).sort((a, b) => Number(b.detected) - Number(a.detected));
}

export function nextName(agent: string, workers: Pick<WorkerSettings, "name" | "agent">[]): string {
  const taken = new Set(workers.map(workerKey));
  let n = workers.filter((w) => w.agent === agent).length + 1;
  while (taken.has(`${agent}-${n}`)) n++;
  return `${agent}-${n}`;
}

export function emptyDraft(agents: AgentInfo[]): WorkerDraft {
  const first = toolChoices(agents)[0];
  return {
    agent: first?.detected ? first.name : "",
    place: "standalone",
    repoUrl: "",
    branch: "",
    repoPath: "",
    name: "",
    workDir: "",
    provider: "",
    model: "",
    budget: 5,
    memory: "notes",
  };
}

export function draftFrom(w: WorkerSettings): WorkerDraft {
  const place: Place = w.isolation === "github" || w.isolation === "standalone" ? w.isolation : "worktree";
  return {
    agent: w.agent,
    place,
    repoUrl: place === "github" ? w.repo ?? "" : "",
    branch: place === "github" ? w.repo_branch ?? "" : "",
    repoPath: place === "worktree" ? w.repo ?? "" : "",
    name: w.name ?? "",
    workDir: w.work_dir ?? "",
    provider: w.provider_id ?? "",
    model: w.model ?? "",
    budget: w.max_budget_usd ?? 5,
    memory: w.memory || "notes",
  };
}

const isRepoUrl = (s: string) => /^(https?:\/\/|git@|ssh:\/\/)/.test(s);

// validate returns a user-facing message, or "" when the draft can be saved.
// `self` is the key of the worker being edited (its own name is not a clash).
export function validate(d: WorkerDraft, workers: Pick<WorkerSettings, "name" | "agent">[], self?: string): string {
  if (!d.agent) return tl("先选一个工具");
  if (d.place === "github") {
    if (!d.repoUrl.trim()) return tl("填一下 GitHub 仓库地址");
    if (!isRepoUrl(d.repoUrl.trim())) return tl("仓库地址要以 https:// 或 git@ 开头");
  }
  if (d.place === "worktree" && !d.repoPath.trim().startsWith("/")) return tl("本机仓库要填完整路径，以 / 开头");
  const name = d.name.trim();
  if (name && !/^[\w.-]+$/.test(name)) return tl("名字只能用字母、数字、- _ .，方便在对话里 @ 它");
  const finalName = name || nextName(d.agent, workers);
  if (workers.some((w) => workerKey(w) === finalName && workerKey(w) !== self)) return tl("已经有叫 {0} 的 Worker 了", finalName);
  if (!(d.budget > 0)) return tl("每次花费上限要大于 0");
  return "";
}

// toSettings turns a draft into the stored shape. Fields the form does not
// edit (permission mode, enabled) carry over from `base`.
export function toSettings(d: WorkerDraft, workers: Pick<WorkerSettings, "name" | "agent">[], base?: WorkerSettings): WorkerSettings {
  return {
    ...base,
    name: d.name.trim() || base?.name || nextName(d.agent, workers),
    agent: d.agent,
    enabled: base?.enabled ?? true,
    isolation: d.place,
    // Workers run headless: nobody is there to answer a permission prompt
    // (agy print mode auto-denies shell commands under any narrower mode),
    // so a newly connected worker gets bypassPermissions. An edited worker
    // keeps whatever mode it already has.
    permission_mode: base?.permission_mode || "bypassPermissions",
    max_budget_usd: d.budget,
    provider_id: d.provider,
    model: d.model.trim(),
    work_dir: d.workDir.trim(),
    repo: d.place === "github" ? d.repoUrl.trim() : d.place === "worktree" ? d.repoPath.trim() : "",
    repo_branch: d.place === "github" ? d.branch.trim() : "",
    memory: d.memory,
  };
}

// knownRepos collects repos to prefill and suggest in the worker form:
// registered local repos first, then those other workers already use.
// Remote URLs (github isolation) and local paths are kept apart.
export function knownRepos(workers: Pick<WorkerSettings, "isolation" | "repo">[], registered: string[] = []): { local: string[]; remote: string[] } {
  const local = new Set<string>();
  const remote = new Set<string>();
  for (const r of registered) if (r.trim().startsWith("/")) local.add(r.trim());
  for (const w of workers) {
    const repo = (w.repo ?? "").trim();
    if (!repo) continue;
    if (w.isolation === "github") { if (isRepoUrl(repo)) remote.add(repo); }
    else if (w.isolation !== "standalone" && repo.startsWith("/")) local.add(repo);
  }
  return { local: [...local], remote: [...remote] };
}
// repoLabel shortens a repo reference for display: owner/name for remote
// URLs, the folder name for local paths.
export function repoLabel(repo: string): string {
  const s = repo.trim().replace(/\/+$/, "").replace(/\.git$/, "");
  if (!s) return "";
  const remote = s.match(/[:/]([^/:]+\/[^/:]+)$/);
  if (isRepoUrl(s) && remote) return remote[1];
  return s.split("/").pop() || s;
}

export function placeText(w: Pick<WorkerSettings, "isolation" | "repo">): string {
  const repo = repoLabel(w.repo ?? "");
  if (w.isolation === "github") return repo ? `GitHub · ${repo}` : tl("GitHub 仓库");
  if (w.isolation === "standalone") return tl("独立文件夹");
  return repo ? tl("本机仓库 · {0}", repo) : tl("本机仓库");
}

// mergeRows pairs each configured worker with its live status (matched by
// name) and orders the list: working now (longest first), then idle, then
// disabled.
export function mergeRows(workers: WorkerSettings[], status: WorkerStatus[]): WorkerRow[] {
  const byName = new Map(status.map((s) => [s.name, s]));
  const rank = (r: WorkerRow) => (r.st?.busy ? 0 : r.cfg.enabled ? 1 : 2);
  return workers
    .map((cfg) => ({ key: workerKey(cfg), cfg, st: byName.get(workerKey(cfg)) }))
    .sort((a, b) => rank(a) - rank(b) || (b.st?.elapsed_s ?? 0) - (a.st?.elapsed_s ?? 0));
}

export function elapsedText(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return tl("{0} 秒", s);
  const m = Math.floor(s / 60);
  if (m < 60) return tl("{0} 分 {1} 秒", m, s % 60);
  return tl("{0} 小时 {1} 分", Math.floor(m / 60), m % 60);
}

// lastRun is stored as "YYYY-MM-DD HH:MM:SS" in UTC.
export function agoText(lastRun: string, now = Date.now()): string {
  if (!lastRun) return "";
  const t = Date.parse(lastRun.replace(" ", "T") + (/[zZ]|[+-]\d\d:?\d\d$/.test(lastRun) ? "" : "Z"));
  if (Number.isNaN(t)) return lastRun;
  const m = Math.floor(Math.max(0, now - t) / 60000);
  if (m < 1) return tl("刚刚");
  if (m < 60) return tl("{0} 分钟前", m);
  const h = Math.floor(m / 60);
  if (h < 24) return tl("{0} 小时前", h);
  const d = Math.floor(h / 24);
  return d < 30 ? tl("{0} 天前", d) : lastRun.slice(0, 10);
}

export function tokensText(n: number): string {
  if (getLang() === "en") return n >= 1e4 ? compactNumberEn(n) : String(n);
  if (n >= 1e8) return tl("{0} 亿", (n / 1e8).toFixed(1));
  if (n >= 1e4) return tl("{0} 万", (n / 1e4).toFixed(n >= 1e6 ? 0 : 1));
  return String(n);
}

export function summaryText(d: WorkerDraft, workers: Pick<WorkerSettings, "name" | "agent">[]): string {
  if (!d.agent) return "";
  const name = d.name.trim() || nextName(d.agent, workers);
  const github = repoLabel(d.repoUrl), local = repoLabel(d.repoPath);
  const where =
    d.place === "github" ? (github ? tl("在 GitHub 仓库 {0} 里", github) : tl("在一个 GitHub 仓库里"))
    : d.place === "worktree" ? (local ? tl("在本机仓库 {0} 里", local) : tl("在一个本机仓库里"))
    : tl("在自己的文件夹里");
  return tl("{0} 用 {1}，{2}干活，每次最多花 ${3}。", name, toolLabel(d.agent), where, d.budget);
}

// Quick changes on an opened worker card: a few spending caps to pick from,
// always including the worker's current cap so the select can show it.
const BUDGET_STEPS = [1, 2, 5, 10, 20];
export function budgetChoices(current: number): number[] {
  const list = Number.isFinite(current) && current > 0 ? [...BUDGET_STEPS, current] : BUDGET_STEPS;
  return [...new Set(list)].sort((a, b) => a - b);
}

// The quick model select carries provider and model in one option value.
// Provider ids never contain "|"; the model takes the rest, verbatim.
export const modelValue = (provider: string, model: string) => `${provider}|${model}`;
export function parseModelValue(v: string): { provider: string; model: string } {
  const i = v.indexOf("|");
  return i < 0 ? { provider: "", model: v } : { provider: v.slice(0, i), model: v.slice(i + 1) };
}

// modelText names what a worker runs on, for the quick panel's status line.
export function modelText(w: Pick<WorkerSettings, "provider_id" | "model">, providers: { id: string; name: string }[]): string {
  const model = (w.model ?? "").trim();
  if (!w.provider_id) return model ? tl("{0}（工具自己的设置）", model) : tl("工具自己的设置");
  const p = providers.find((x) => x.id === w.provider_id);
  const name = p?.name || w.provider_id;
  return `${name} · ${model || tl("默认模型")}`;
}

export const MEMORY_LABELS: Record<string, string> = { get notes() { return tl("笔记"); }, get "fusion-memory"() { return tl("共享记忆库"); }, get off() { return tl("不记"); } };
