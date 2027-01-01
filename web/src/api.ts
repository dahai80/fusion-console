import { tl, tMsg } from "./i18n";
import type { DashboardProjects } from "./dashboard/operations";
import type { TeamOperations } from "./team/operations";
import type { BusinessAdvanceResponse, TeamBusiness } from "./team/business";
export type { TeamOperations, TeamBusiness };
export type Provider = {
  id: string;
  name: string;
  type: "openai_compat" | "anthropic_compat" | "gateway";
  base_url: string;
  model: string;
  models?: string[];
  api_key_id: string;
  enabled: boolean;
  lifecycle?: "fusion-gateway" | "macfabric" | "";
};

export type ModelCatalogItem = {
  provider_id: string;
  provider_name: string;
  kind: "gateway" | "direct";
  model: string;
  reachable: boolean;
  lifecycle?: string;
};

export type ChatDefault = { default_provider_id?: string; default_model?: string };

export type AgentInfo = {
  name: string;
  command: string;
  detected: boolean;
  permission_mode: string;
  max_budget_usd: number;
  model?: string;
  protocol?: string;
  max_budget_tokens?: number;
  provider_id?: string;
  is_worker?: boolean;
  agent_type?: string;
};

export type Conversation = {
  ID: number;
  User: string;
  Title: string;
  Kind: "chat" | "agent" | "team";
  AgentName: string;
  Workdir: string;
  ProviderID?: string;
  Model?: string;
  CreatedAt: string;
};

export type Message = {
  ID: number;
  ConvID: number;
  Role: string;
  Content: string;
  Meta: string;
  job_id?: string;
  artifact_ids?: string[];
  Run?: CoworkRun;
  CreatedAt: string;
};

export type CoworkRun = {
  job_id: string;
  run_state: "QUEUED" | "RUNNING" | "WAITING_HUMAN_APPROVAL" | "SUCCEEDED" | "SUCCEEDED_DEGRADED" | "FAILED" | "CANCELLED" | "APPROVAL_EXPIRED" | "REJECTED";
  phase?: string;
  progress?: number;
  event_seq?: number;
  artifacts?: { artifact_id: string; name?: string; media_type?: string; size?: number }[];
  pending_approvals?: CoworkApproval[];
  error?: { code: string; message: string; retryable: boolean };
};
export type CoworkApproval = {
  approval_id: string;
  job_id?: string;
  version: number;
  tool_name?: string;
  tool_input?: Record<string, unknown>;
  created_at?: string;
  workflow?: string;
  node_id?: string;
  restored?: boolean;
};

// ApiError carries the daemon's structured reason_code (issue #45 F1) when
// the backend classified the failure; plain Error otherwise.
export type PipelineAccess = { allowed: boolean; role?: "admin" | "member"; holder?: string; expires?: number; reason?: string };
export type PipelineIssuedInvite = { id: string; name?: string; code: string; created: number; expires?: number };
export type PipelineSetupStep = { id: string; label: string; status: "pending" | "running" | "done" | "error"; detail?: string };
export type PipelineSetup = {
  access: PipelineAccess;
  running: boolean;
  steps: PipelineSetupStep[];
  error?: string;
  error_detail?: string;
  logs?: string[];
  enabled: boolean;
  engine_version?: string;
  daemon_running: boolean;
  studio_running: boolean;
  ready: boolean;
};
export type PipelineWorker = {
  name: string;
  label: string;
  description: string;
  cli: string;
  provider_policy: string;
  model_family: string;
  work_dir: string;
  model_tier: string;
  model: string;
  budget_tokens: number;
  max_concurrency: number;
  permission_mode: string;
  tool_allowlist: string[];
  context: string;
  run_timeout_minutes: number;
};
export type PipelineUserWorker = {
  name: string;
  agent: string;
  model: string;
  provider_id?: string;
  permission_mode?: string;
  work_dir?: string;
  installed: boolean;
};
export type PipelineAvailableModel = {
  id: string;
  provider_id?: string;
  provider_name?: string;
  is_default?: boolean;
  on_studio_gateway: boolean;
};
export type PipelineTeam = {
  team: string;
  workers: PipelineWorker[];
  stages: { id: string; role: string; gates: { id: string; type: string }[]; outputs: string[] }[];
  limits: { max_budget_tokens: number; default_budget_tokens: number; max_concurrency: number; max_run_timeout_minutes: number; default_run_timeout_minutes: number };
  sync?: { team: string; registered: boolean; applied: boolean; pending?: string };
  sync_error?: string;
};
export type PipelineTeamRes = {
  team: PipelineTeam;
  executors: { name: string; installed: boolean }[];
  my_workers?: PipelineUserWorker[];
  available_models?: PipelineAvailableModel[];
  local_endpoint_up: boolean;
  stage_names: Record<string, string>;
  engine_supports_model?: boolean;
  studio_supports_model?: boolean;
};
export type PipelineIntakeRes = {
  lead_id: string;
  project_id?: string;
  code?: string;
  title: string;
  duplicate: boolean;
  stage?: string;
  stage_name?: string;
  dispatch?: string;
};

export class ApiError extends Error {
  status?: number;
  reason_code?: string;
  hint?: string;
}

function toApiError(status: number, body: { error?: string; reason_code?: string; hint?: string } | null): ApiError {
  const err = new ApiError(tMsg(body?.error || `HTTP ${status}`));
  err.status = status;
  err.reason_code = body?.reason_code;
  err.hint = body?.hint ? tMsg(body.hint) : body?.hint;
  return err;
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  // FormData bodies must keep the browser-generated multipart Content-Type.
  const isForm = typeof FormData !== "undefined" && init?.body instanceof FormData;
  const res = await fetch(path, {
    headers: isForm ? {} : { "Content-Type": "application/json" },
    credentials: "same-origin",
    ...init,
  });
  if (res.status === 401) {
    window.dispatchEvent(new Event("fc:logout"));
    throw new Error("unauthorized");
  }
  if (!res.ok) {
    let body: { error?: string; reason_code?: string; hint?: string } | null = null;
    try {
      body = await res.json();
    } catch {
      /* keep default */
    }
    throw toApiError(res.status, body);
  }
  // A non-JSON 200 (e.g. the SPA index.html from a proxy or a stale route)
  // must surface as a readable error, not the browser's raw JSON.parse text.
  const text = await res.text();
  try {
    return JSON.parse(text) as T;
  } catch {
    const err = new ApiError(tl("服务器返回的不是 JSON（{0}）", path.split("?")[0]));
    err.status = res.status;
    throw err;
  }
}

export const api = {
  login: (user: string, password: string) =>
    req<{ user: string }>("/api/login", { method: "POST", body: JSON.stringify({ user, password }) }),
  memoryStatus: () =>
    req<{ mode: string; healthy: boolean; outbox_pending: number }>("/api/memory/status"),
  autoLogin: (token: string) =>
    req<{ user: string }>("/api/autologin", { method: "POST", body: JSON.stringify({ token }) }),
  logout: () => req<{ ok: boolean }>("/api/logout", { method: "POST" }),
  authHint: () => req<{ user: string; factory_default: boolean }>("/api/auth/hint"),
  provisionGatewayKey: () =>
    req<{ ok: boolean; key_id: string; key_prefix: string; raw_key: string }>("/api/gateway/key", { method: "POST" }),
  me: () => req<{ user: string }>("/api/me"),
  conversations: () => req<{ conversations: Conversation[] }>("/api/conversations"),
  createConversation: (title: string, kind: "chat" | "agent" | "team", agentName = "", workdir = "") =>
    req<{ id: number }>("/api/conversations", {
      method: "POST",
      body: JSON.stringify({ title, kind, agent_name: agentName, workdir }),
    }),
  messages: (id: number) =>
    req<{ messages: Message[] }>(`/api/conversations/${id}/messages`),
  conversationTurn: (id: number) =>
    req<{ turn: ChatTurn | null }>(`/api/conversations/${id}/turn`, { cache: "no-store" }),
  coworkRun: (jobId: string) =>
    req<CoworkRun>(`/api/cowork/run/${encodeURIComponent(jobId)}`),
  cancelCoworkRun: (jobId: string) =>
    req<{ cascaded_to?: string[] }>(`/api/cowork/run/${encodeURIComponent(jobId)}/cancel`, { method: "POST", body: "{}" }),
  coworkApprovals: () =>
    req<{ approvals: CoworkApproval[] }>("/api/cowork/approvals/pending"),
  decideCoworkApproval: (id: string, decision: "approve" | "reject", expectedVersion: number, comment = "") =>
    req<{ ok: boolean }>(`/api/cowork/approvals/${encodeURIComponent(id)}`, {
      method: "POST", body: JSON.stringify({ decision, comment, expected_version: expectedVersion }),
    }),
  deleteConversation: (id: number) =>
    req<{ ok: boolean }>(`/api/conversations/${id}`, { method: "DELETE" }),
  renameConversation: (id: number, title: string) =>
    req<{ ok: boolean }>(`/api/conversations/${id}`, { method: "PATCH", body: JSON.stringify({ title }) }),
  setConversationModel: (id: number, providerId: string, model: string) =>
    req<{ ok: boolean }>(`/api/conversations/${id}/model`, {
      method: "PUT",
      body: JSON.stringify({ provider_id: providerId, model }),
    }),
  agents: () => req<{ agents: AgentInfo[] }>("/api/agents"),
  agentRun: (p: { conversation_id: number; agent: string; task: string; workdir?: string; background?: boolean; requires_repo?: boolean; repo?: string }) =>
    req<{ ok: boolean; note?: string }>("/api/agent/run", { method: "POST", body: JSON.stringify(p) }),
  providers: () => req<{ providers: Provider[] }>("/api/settings/providers"),
  saveProvider: (p: Provider) =>
    req<{ ok: boolean; warning?: string; base_url?: string }>("/api/settings/providers", {
      method: "POST",
      body: JSON.stringify(p),
    }),
  deleteProvider: (id: string) =>
    req<{ ok: boolean }>(`/api/settings/providers/${encodeURIComponent(id)}`, { method: "DELETE" }),
  storeApiKey: (keyId: string, secret: string) =>
    req<{ ok: boolean }>("/api/settings/apikey", { method: "POST", body: JSON.stringify({ key_id: keyId, secret }) }),
  models: (provider: string) =>
    req<{ models: string[] }>(`/api/settings/models?provider=${encodeURIComponent(provider)}`),
  modelCatalog: () => req<{ items: ModelCatalogItem[] }>("/api/model-catalog"),
  mlxStatus: () =>
    req<{ supported: boolean; installed: boolean; enabled: boolean; healthy: boolean; port: number; model: string; install_dir: string; ram_gb: number; chat_default: boolean; recommendations: { model: string; params: string; gb: number; tier: string }[] }>("/api/mlx/status"),
  mlxOp: (p: { op: string; model?: string }) =>
    req<{ ok: boolean; note?: string }>("/api/mlx/op", { method: "POST", body: JSON.stringify(p) }),
  setChatDefault: (providerId: string, model: string) =>
    req<{ ok: boolean }>("/api/settings/chat-default", {
      method: "POST",
      body: JSON.stringify({ provider_id: providerId, model }),
    }),
  sourceAction: (id: string, action: "start" | "stop" | "install") =>
    req<{ ok: boolean; note?: string }>(`/api/sources/${encodeURIComponent(id)}/action`, {
      method: "POST",
      body: JSON.stringify({ action }),
    }),
  sourceInstallJob: () =>
    req<{ phase: string; logs: string[]; error: string }>("/api/sources/install-job"),
  gatewayStart: () => req<{ ok: boolean; note?: string }>("/api/gateway/start", { method: "POST" }),
  gatewayStop: () => req<{ ok: boolean; note?: string }>("/api/gateway/stop", { method: "POST" }),
  testCall: (provider: string) =>
    req<{ ok: boolean; sample?: string; error?: string; latency_ms?: number }>("/api/settings/testcall", {
      method: "POST",
      body: JSON.stringify({ provider_id: provider }),
    }),
  costs: () =>
    req<{ source?: string; report: Record<string, unknown>[] }>(
      `/api/costs?tz=${-new Date().getTimezoneOffset()}`,
    ),
  // Today / 7 / 30 days are the viewer's calendar days, not UTC's.
  dashboard: (range: UsageRange) =>
    req<DashboardData>(`/api/dashboard?range=${encodeURIComponent(range)}&tz=${-new Date().getTimezoneOffset()}`),
  // Year of per-day, per-participant tokens bucketed in the viewer's time zone.
  dashboardSeries: () =>
    req<UsageSeriesData>(`/api/dashboard/series?tz=${-new Date().getTimezoneOffset()}`),
  gatewayStatus: () =>
    req<{
      base_url: string;
      admin_url: string;
      reachable: boolean;
      installed: boolean;
      binary: string;
    }>("/api/gateway/status"),
  gatewayInstall: () =>
    req<{ ok: boolean; binary: string; version: string; note: string }>(
      "/api/gateway/install",
      { method: "POST" }
    ),
  gatewaySSO: () => req<{ ok: boolean }>("/api/gateway/sso", { method: "POST" }),
  gatewayBackends: () =>
    req<{ backends: GatewayBackend[] }>("/api/gateway/backends"),
  addGatewayBackend: (b: { name: string; type: string; base_url: string; api_key: string; models: string[] }) =>
    req<{ ok: boolean; note?: string }>("/api/gateway/backend", { method: "POST", body: JSON.stringify(b) }),
  deleteGatewayBackend: (name: string, models?: string[]) =>
    req<{ ok: boolean }>(`/api/gateway/backend/${encodeURIComponent(name)}${models?.length ? `?models=${encodeURIComponent(models.join(","))}` : ""}`, { method: "DELETE" }),
  gatewayKeys: () =>
    req<{ keys: GatewayKey[] }>("/api/gateway/keys"),
  deleteGatewayKey: (name: string) =>
    req<{ ok: boolean }>(`/api/gateway/keys/${encodeURIComponent(name)}`, { method: "DELETE" }),
  gatewayModels: () =>
    req<{ models: string[]; items: GatewayModelItem[] }>("/api/gateway/models"),
  skills: (repo?: string) =>
    req<{ skills: SkillEntry[] }>(`/api/skills${repo ? `?repo=${encodeURIComponent(repo)}` : ""}`),
  readSkill: (path: string, repo?: string) =>
    req<{ content: string; doc: SkillDoc }>(`/api/skills/read?path=${encodeURIComponent(path)}${repo ? `&repo=${encodeURIComponent(repo)}` : ""}`),
  saveSkill: (s: { name: string; description: string; extra: string; body: string; scope: string; repo?: string }) =>
    req<{ ok: boolean; path: string }>("/api/skills", { method: "POST", body: JSON.stringify(s) }),
  deleteSkill: (name: string, scope: string, repo?: string) =>
    req<{ ok: boolean }>(`/api/skills/${encodeURIComponent(name)}?scope=${scope}${repo ? `&repo=${encodeURIComponent(repo)}` : ""}`, { method: "DELETE" }),
  draftSkill: (d: { hint: string; text: string }) =>
    req<{ content: string; doc: SkillDoc; warnings: string[] | null }>("/api/skills/draft", { method: "POST", body: JSON.stringify(d) }),
  importSkill: (source: string) =>
    req<SkillImport>("/api/skills/import", { method: "POST", body: JSON.stringify({ source }) }),
  localImportSkill: (path: string) =>
    req<SkillImport>("/api/skills/local-import", { method: "POST", body: JSON.stringify({ path }) }),
  orchestration: () =>
    req<{ orchestrator: Orchestrator }>("/api/settings/orchestration"),
  cavemanStatus: () =>
    req<CavemanStatus>("/api/caveman"),
  saveOrchestration: (o: Orchestrator) =>
    req<{ ok: boolean }>("/api/settings/orchestration", { method: "POST", body: JSON.stringify(o) }),
  ragStatus: () => req<RagStatus>("/api/rag/status"),
  studioStatus: () => req<StudioStatus>("/api/studio/status"),
  studioInstall: (method?: "auto" | "workspace" | "pypi" | "brew") =>
    req<{ status: string }>("/api/studio/install", { method: "POST", body: JSON.stringify({ method }) }),
  ragInstall: () => req<{ status: string }>("/api/rag/install", { method: "POST" }),
  ragStart: () => req<{ running: boolean }>("/api/rag/start", { method: "POST" }),
  ragStop: () => req<{ running: boolean }>("/api/rag/stop", { method: "POST" }),
  ragSetEnabled: (enabled: boolean) =>
    req<{ enabled: boolean }>("/api/rag/enabled", { method: "POST", body: JSON.stringify({ enabled }) }),
  workersStatus: () => req<{ workers: WorkerStatus[] }>("/api/workers/status"),
  uploadAttachment: (file: File) =>
    req<{ name: string; size: number; artifact_id: string }>("/api/attachments", {
      method: "POST",
      body: (() => { const f = new FormData(); f.append("file", file); return f; })(),
    }),
  readAttachment: (artifactId: string, offset: number, maxBytes: number) =>
    req<{
      stored: string; total: number; offset: number; bytes_read: number;
      next_offset: number; encoding: string; content: string; eof: boolean;
    }>(`/api/attachments/read?artifact_id=${encodeURIComponent(artifactId)}&offset=${offset}&max_bytes=${maxBytes}`),
  dispatches: () => req<{ dispatches: DispatchRun[]; unread_by_conv: Record<string, number> }>("/api/dispatches"),
  ackDispatches: (conversationId: number) =>
    req<{ ok: boolean }>("/api/dispatches/ack", { method: "POST", body: JSON.stringify({ conversation_id: conversationId }) }),
  dismissDispatch: (id: number) =>
    req<{ ok: boolean }>(`/api/dispatches/${id}/dismiss`, { method: "POST" }),
  clearDispatches: () => req<{ ok: boolean }>("/api/dispatches/clear", { method: "POST" }),
  // Task-efficiency bill (issue #163): one work item's dispatch_runs rows.
  dispatchBill: (workItemId: string) =>
    req<DispatchBill>(`/api/dispatches/bill?id=${encodeURIComponent(workItemId)}`),
  failuresList: () => req<{ failures: FailureRow[] }>("/api/failures"),
  failuresAdd: (body: { agent?: string; category: string; note: string }) =>
    req<{ ok: boolean }>("/api/failures", { method: "POST", body: JSON.stringify(body) }),
  teamView: (team?: string) =>
    req<TeamSnapshot>(`/api/team/view${team ? `?team=${encodeURIComponent(team)}` : ""}`),
    teamChatPoll: (id: number) =>
    req<{ messages: { role: string; content: string; meta?: string }[] }>(`/api/team/chat_poll?conversation_id=${id}`),
  teamTeams: () => req<{ teams: Record<string, any>[] }>("/api/team/teams"),
  // Daemon registered agents for the add-member pick-list (real workers only).
  teamAgents: () => req<{ agents: Record<string, any>[] }>("/api/team/agents"),
  // Run replay (issue #45 F2): read-only proxies over the daemon RPCs.
  teamRuns: (team: string | undefined, taskId: string) =>
    req<Record<string, any>>(`/api/team/runs?task_id=${encodeURIComponent(taskId)}${team ? `&team=${encodeURIComponent(team)}` : ""}`),
  teamRunMessages: (team: string | undefined, taskId: string, attempt: number) =>
    req<Record<string, any>>(`/api/team/run_messages?task_id=${encodeURIComponent(taskId)}&attempt=${attempt}${team ? `&team=${encodeURIComponent(team)}` : ""}`),
  teamRunUsage: (team: string | undefined, taskId: string) =>
    req<Record<string, any>>(`/api/team/run_usage?task_id=${encodeURIComponent(taskId)}${team ? `&team=${encodeURIComponent(team)}` : ""}`),
  // Per-member cumulative token spend (agent-studio #872 ledger view).
  teamSpend: (team: string | undefined) =>
    req<{ status: string; team: string; spend: Record<string, number> }>(`/api/team/spend${team ? `?team=${encodeURIComponent(team)}` : ""}`),
  dashboardProjects: () => req<DashboardProjects>("/api/dashboard/projects"),
  teamOperations: (team: string) =>
    req<TeamOperations>(`/api/team/operations?team=${encodeURIComponent(team)}`),
  teamBusiness: (team: string, page?: { offset?: number; limit?: number; stage?: string }) => {
    const params = new URLSearchParams({ team });
    if (page?.offset) params.set("offset", String(page.offset));
    if (page?.limit) params.set("limit", String(page.limit));
    if (page?.stage && page.stage !== "all") params.set("stage", page.stage);
    return req<TeamBusiness>(`/api/team/business?${params.toString()}`);
  },
  teamBusinessBidQueueRefresh: (team: string) =>
    req<{ team: string; checked: number; open: number; quotes_drafted: number; rejected: { canonical_id: string; reason: string }[]; errors?: string[] }>(
      "/api/team/business/bids/refresh-queue",
      { method: "POST", body: JSON.stringify({ team }) },
    ),
  teamBusinessFiltersGet: (team: string) =>
    req<{ team: string; min_budget_max: number | null }>(`/api/team/business/filters?team=${encodeURIComponent(team)}`),
  teamBusinessFiltersSet: (team: string, minBudgetMax: number | null) =>
    req<{ team: string; min_budget_max: number | null }>(
      "/api/team/business/filters",
      { method: "POST", body: JSON.stringify({ team, min_budget_max: minBudgetMax }) },
    ),
  teamBusinessAdvance: (body: {
    team: string;
    stage: "analyst" | "bidder";
    lead_ids: string[];
    approved?: boolean;
    approved_by?: string;
    amount?: number;
    currency?: string;
    duration_days?: number;
    pitch?: string;
  }) =>
    req<BusinessAdvanceResponse>("/api/team/business/advance", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessReject: (body: { team: string; lead_ids: string[]; reason: string; rejected_by: string }) =>
    req<{ team: string; results: { canonical_id: string; status: string; detail?: string }[] }>("/api/team/business/reject", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessRework: (body: { team: string; lead_id: string; reason: string; reworked_by: string }) =>
    req<{ team: string; canonical_id: string; status: string; archived_version: string }>("/api/team/business/rework", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessHistory: (team: string, leadID: string) =>
    req<import("./team/business").BusinessHistoryResponse>(`/api/team/business/history?team=${encodeURIComponent(team)}&lead_id=${encodeURIComponent(leadID)}`),
  teamBusinessRetro: () =>
    req<{ rows: { canonical_id: string; title: string; category: string; currency: string; quote_amount: number; estimated_cost: number; actual_cost_usd?: number; duration_seconds?: number }[]; categories: { category: string; count: number; quote_currency: string; total_quote: number; avg_estimated_cost: number; avg_actual_cost_usd?: number }[] }>("/api/team/business/retro"),
  teamBusinessBid: (body: { canonical_id: string; approved: true; approved_by: string; amount: number; duration_days: number; pitch: string; estimated_cost: number; milestone_percentage: number }) =>
    req<import("./team/business").BusinessBidResponse>("/api/team/business/bid", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessAwardCheck: (canonical_id: string) =>
    req<import("./team/business").BusinessAwardCheckResponse>("/api/team/business/bid/award-check", { method: "POST", body: JSON.stringify({ canonical_id }) }),
  getSalesThread: (canonicalId: string) =>
    req<import("./sales/sales").SalesThread>(`/api/team/business/sales/thread?canonical_id=${encodeURIComponent(canonicalId)}`),
  getSalesLearning: (capability: string) =>
    req<import("./sales/sales").SalesLearning>(`/api/team/business/sales/learning?capability=${encodeURIComponent(capability)}`),
  appendSalesMessage: (body: { canonical_id: string; direction: string; body: string; upstream_message_id?: string; created_at?: string }) =>
    req<{ id: string; thread_id: number; direction: string; created_at: string; duplicate: boolean }>("/api/team/business/sales/thread/append", { method: "POST", body: JSON.stringify(body) }),
  draftSalesReply: (body: { canonical_id: string; capability: string; playbook_id?: string; instruction?: string }) =>
    req<import("./sales/sales").SalesReplyDraft>("/api/team/business/sales/reply/draft", { method: "POST", body: JSON.stringify(body) }),
  updateSalesReply: (body: { canonical_id: string; draft_id: string; body?: string; requires_requote?: boolean; requote_resolution?: string; expected_version: number }) =>
    req<import("./sales/sales").SalesReplyDraft>("/api/team/business/sales/reply/update", { method: "POST", body: JSON.stringify(body) }),
  markSalesReplySent: (body: { canonical_id: string; draft_id: string; expected_version: number }) =>
    req<{ operator_attestation: boolean; message_id: string; sent_at: string }>("/api/team/business/sales/reply/mark_sent", { method: "POST", body: JSON.stringify(body) }),
  refineSalesPitch: (body: { canonical_id: string; base_revision_id: number }) =>
    req<import("./sales/sales").SalesQuoteRevision>("/api/team/business/sales/pitch/refine", { method: "POST", body: JSON.stringify(body) }),
  reviseSalesQuote: (body: { canonical_id: string; kind: string; amount: number; currency: string; duration_days: number; pitch: string; approved_by: string; estimated_cost?: number; rationale?: string; base_revision_id: number }) =>
    req<import("./sales/sales").SalesQuoteRevision>("/api/team/business/sales/quote/revise", { method: "POST", body: JSON.stringify(body) }),
  recordSalesOutcome: (body: { canonical_id: string; outcome: string; occurred_at: string; actual_amount?: number; actual_currency?: string; actual_duration_days?: number; source?: string }) =>
    req<{ outcome_id: string; canonical_id: string; outcome: string }>("/api/team/business/sales/outcome", { method: "POST", body: JSON.stringify(body) }),
  rollbackSalesLearning: (body: { capability: string; profile_id: string }) =>
    req<{ rolled_back: boolean; capability: string; profile_id: string }>("/api/team/business/sales/learning/rollback", { method: "POST", body: JSON.stringify(body) }),
  businessGatesPending: () =>
    req<{ approvals: import("./team/business").BusinessGate[]; count: number }>("/api/team/business/gates/pending"),
  decideBusinessGate: (id: number, decision: "approve" | "reject") =>
    req<{ id: number; decision: string }>(`/api/team/business/gates/${id}/decide`, { method: "POST", body: JSON.stringify({ decision }) }),
  teamBusinessLeadDispatch: (canonical_id: string) =>
    req<{ job_id: string; project_id: string; run_state: string }>(`/api/team/business/leads/${encodeURIComponent(canonical_id)}/dispatch`, { method: "POST", body: "{}" }),
  teamBusinessBuilderRun: (canonical_id: string) =>
    req<import("./team/business").BusinessBuilderRunResponse>("/api/team/business/builder/run", { method: "POST", body: JSON.stringify({ canonical_id }) }),
  teamBusinessBuilderRework: (body: { canonical_id: string; reason: string }) =>
    req<{ canonical_id: string; stage: string }>("/api/team/business/builder/rework", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessAcceptorRun: (body: { canonical_id: string; light: boolean }) =>
    req<import("./team/business").BusinessAcceptorRunResponse>("/api/team/business/acceptor/run", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessAuditRun: (body: { canonical_id: string }) =>
    req<{ canonical_id: string; stage: string; audit: import("./team/business").BusinessAuditOutcome; notice?: string }>("/api/team/business/audit/run", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessDeliveryBuild: (canonical_id: string) =>
    req<import("./team/business").BusinessDeliveryBuildResponse>("/api/team/business/delivery/build", { method: "POST", body: JSON.stringify({ canonical_id }) }),
  teamBusinessDeliveryConfirm: (body: { canonical_id: string; confirmed: true; message: string }) =>
    req<import("./team/business").BusinessDeliveryConfirmResponse>("/api/team/business/delivery/confirm", { method: "POST", body: JSON.stringify(body) }),
  teamBusinessClose: (body: { canonical_id: string; outcome: "employer_accepted" | "manual"; reason?: string }) =>
    req<import("./team/business").BusinessCloseResponse>("/api/team/business/close", { method: "POST", body: JSON.stringify(body) }),
  setTeamDisplayName: (team: string, member: string, displayName: string) =>
    req<{ team: string; display_names: Record<string, string> }>("/api/team/display-names", { method: "PUT", body: JSON.stringify({ team, member_name: member, display_name: displayName }) }),
  teamCreate: (body: TeamCreateReq) =>
    req<TeamCreateRes>("/api/team/create", { method: "POST", body: JSON.stringify(body) }),
  teamOp: (body: { op: string; task_id?: string; entry_id?: string; max_concurrent?: number; max_depth?: number; agent_id?: string; name?: string; team?: string; status?: string; capabilities?: string[]; goal?: string; max_rounds?: number; team_budget?: unknown; cleanup_inboxes?: boolean; confirm?: boolean; text?: string; wakeup?: Record<string, unknown>; message_id?: string; decision?: string; answered?: boolean; }) =>
    req<Record<string, any>>("/api/team/op", { method: "POST", body: JSON.stringify(body) }),
  codeStatus: () => req<CodeStatus>("/api/code/status"),
  memoryHubStatus: () => req<MemoryHubStatus>("/api/memoryhub/status"),
  feedbackEnv: () => req<Record<string, string>>("/api/feedback/env"),
  feedbackDraft: (rough: string, component: string) =>
    req<FeedbackDraft>("/api/feedback/draft", { method: "POST", body: JSON.stringify({ rough, component }) }),
  feedbackSubmit: (component: string, title: string, body: string) =>
    req<{ url: string; repo: string }>("/api/feedback/submit", { method: "POST", body: JSON.stringify({ component, title, body }) }),
  marketRegistry: () => req<MarketRegistry>("/api/market/registry"),
  marketInstall: (id: string, overwrite = false) =>
    req<MarketInstallResult>("/api/market/install", { method: "POST", body: JSON.stringify({ id, overwrite }) }),
  memoryHubInstall: () =>
    req<{ status: string }>("/api/memoryhub/install", { method: "POST", body: "{}" }),
  memoryHubStart: () => req<{ running: boolean }>("/api/memoryhub/start", { method: "POST", body: "{}" }),
  memoryHubStop: () => req<{ running: boolean }>("/api/memoryhub/stop", { method: "POST", body: "{}" }),
  codeInstall: (agent: string) =>
    req<{ status: string }>("/api/code/install", { method: "POST", body: JSON.stringify({ agent }) }),
  codeStart: () => req<{ running: boolean }>("/api/code/start", { method: "POST" }),
  codeStop: () => req<{ running: boolean }>("/api/code/stop", { method: "POST" }),
  codeSetEnabled: (enabled: boolean) =>
    req<{ enabled: boolean }>("/api/code/enabled", { method: "POST", body: JSON.stringify({ enabled }) }),
  codeSetKey: (providerId: string) =>
    req<{ ok: boolean; env_vars: string[] }>("/api/code/key", { method: "POST", body: JSON.stringify({ provider_id: providerId }) }),
  pipelineState: () =>
    req<PipelineStateRes>("/api/pipeline/state"),
  pipelineAccess: () =>
    req<PipelineAccess>("/api/pipeline/access"),
  pipelineAccessRedeem: (invite: string, force = false) =>
    req<PipelineAccess>("/api/pipeline/access", { method: "POST", body: JSON.stringify({ invite, force }) }),
  pipelineInvites: () =>
    req<{ self: string; items: PipelineIssuedInvite[] }>("/api/pipeline/invites"),
  pipelineInviteCreate: (name: string, days: number) =>
    req<PipelineIssuedInvite>("/api/pipeline/invites", { method: "POST", body: JSON.stringify({ name, days }) }),
  pipelineInviteDelete: (id: string) =>
    req<{ ok: boolean }>(`/api/pipeline/invites/${encodeURIComponent(id)}`, { method: "DELETE" }),
  pipelineSetup: () =>
    req<PipelineSetup>("/api/pipeline/setup"),
  pipelineSetupStart: () =>
    req<PipelineSetup>("/api/pipeline/setup", { method: "POST", body: "{}" }),
  pipelineTeam: () =>
    req<PipelineTeamRes>("/api/pipeline/team"),
  pipelineTeamUpdate: (body: { workers: PipelineWorker[]; stage_roles?: Record<string, string> }) =>
    req<{ team: PipelineTeam }>("/api/pipeline/team", { method: "POST", body: JSON.stringify(body) }),
  pipelineIntake: (text: string, source?: string) =>
    req<PipelineIntakeRes>("/api/pipeline/intake", { method: "POST", body: JSON.stringify({ text, source }) }),
  pipelineDaemonStatus: () =>
    req<{ enabled: boolean; running: boolean }>("/api/pipeline/daemon/status"),
  pipelineDaemonStart: () =>
    req<{ started: boolean; running: boolean; already?: boolean; output?: string }>("/api/pipeline/daemon/start", { method: "POST" }),
  pipelineDaemonStop: () =>
    req<{ stopped: boolean; running: boolean; already?: boolean; output?: string }>("/api/pipeline/daemon/stop", { method: "POST" }),
  pipelineLeadSubmit: (body: { source: string; external_ref?: string; title: string; raw?: string; attachments?: Record<string, string> }) =>
    req<PipelineLeadRes>("/api/pipeline/lead", { method: "POST", body: JSON.stringify(body) }),
  pipelineLeadOp: (id: string, op: string) =>
    req<PipelineLeadOpRes>(`/api/pipeline/lead/${encodeURIComponent(id)}/op`, { method: "POST", body: JSON.stringify({ op }) }),
  pipelineGate: (projectId: string, body: { action: "approve" | "reject" | "review"; artifact?: string; verdict?: string; price?: string }) =>
    req<PipelineGateRes>(`/api/pipeline/task/${encodeURIComponent(projectId)}/gate`, { method: "POST", body: JSON.stringify(body) }),
  pipelineProjectAudit: (id: string) =>
    req<PipelineAuditRes>(`/api/pipeline/project/${encodeURIComponent(id)}/audit`),
  pipelineOutbound: (projectId: string, artifact: string) =>
    req<PipelineOutboundRes>(`/api/pipeline/project/${encodeURIComponent(projectId)}/outbound`, { method: "POST", body: JSON.stringify({ artifact }) }),
  pipelineAccept: (projectId: string) =>
    req<PipelineAcceptRes>(`/api/pipeline/project/${encodeURIComponent(projectId)}/accept`, { method: "POST" }),
  pipelineTransmit: (projectId: string) =>
    req<PipelineTransmitRes>(`/api/pipeline/project/${encodeURIComponent(projectId)}/transmit`, { method: "POST", body: "{}" }),
  pipelineProjectResume: (projectId: string) =>
    req<PipelineResumeRes>(`/api/pipeline/project/${encodeURIComponent(projectId)}/resume`, { method: "POST", body: "{}" }),
  pipelineReports: () =>
    req<PipelineReportsRes>("/api/pipeline/reports"),
  pipelineReport: (id: string) =>
    req<PipelineReportRes>(`/api/pipeline/report/${encodeURIComponent(id)}`),
  pipelineRetro: (projectId: string) =>
    req<PipelineRetroRes>(`/api/pipeline/project/${encodeURIComponent(projectId)}/retro`),
  pipelineTrace: (code: string) =>
    req<PipelineTraceRes>(`/api/pipeline/task/${encodeURIComponent(code)}/trace`),
  pipelineFiles: (code: string) =>
    req<PipelineFilesRes>(`/api/pipeline/task/${encodeURIComponent(code)}/files`),
  pipelineFileUrl: (code: string, path: string, download = false) =>
    `/api/pipeline/task/${encodeURIComponent(code)}/file?path=${encodeURIComponent(path)}${download ? "&download=1" : ""}`,
  pipelineSourceBrowse: (id: string, limit?: number) =>
    req<PipelineBrowseRes>(`/api/pipeline/source/${encodeURIComponent(id)}/browse${limit ? `?limit=${limit}` : ""}`),
  pipelineSourceIngest: (id: string, uid: number) =>
    req<PipelineIngestRes>(`/api/pipeline/source/${encodeURIComponent(id)}/ingest`, { method: "POST", body: JSON.stringify({ uid }) }),
  pipelineSourceFeedback: (id: string, body: { external_ref: string; decision: "accept" | "reject"; ingest: boolean; snapshot: { subject: string; from_addr: string; excerpt: string } }) =>
    req<PipelineFeedbackRes>(`/api/pipeline/source/${encodeURIComponent(id)}/feedback`, { method: "POST", body: JSON.stringify(body) }),

  // V2.2.1 commercial workbench: authenticated thin proxy to the domain-factory
  // commercial RPC plane. Results pass through unchanged (typed conflict /
  // manual_verify / review states, evidence refs); mutations fail visible
  // with the daemon message and never return an offline envelope.
  businessPolicy: (policyKey: string, tenantId: string) =>
    req<BusinessRPCRes>(`/api/business/policy?policy_key=${encodeURIComponent(policyKey)}&tenant_id=${encodeURIComponent(tenantId)}`),
  businessIntent: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/intent", { method: "POST", body: JSON.stringify(body) }),
  businessIntentTransition: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/intent/transition", { method: "POST", body: JSON.stringify(body) }),
  businessOperationGet: (tenantId: string, operationId: string) =>
    req<BusinessRPCRes>(`/api/business/operation?tenant_id=${encodeURIComponent(tenantId)}&operation_id=${encodeURIComponent(operationId)}`),
  businessOperationReserve: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/operation/reserve", { method: "POST", body: JSON.stringify(body) }),
  businessOperationPreflight: (tenantId: string, operationId: string) =>
    req<BusinessRPCRes>(`/api/business/operation/preflight?tenant_id=${encodeURIComponent(tenantId)}&operation_id=${encodeURIComponent(operationId)}`),
  businessOperationDispatch: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/operation/dispatch", { method: "POST", body: JSON.stringify(body) }),
  businessOperationManual: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/operation/manual", { method: "POST", body: JSON.stringify(body) }),
  businessOperationReconcile: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/operation/reconcile", { method: "POST", body: JSON.stringify(body) }),
  businessComplianceScan: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/compliance/scan", { method: "POST", body: JSON.stringify(body) }),
  businessComplianceApprove: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/compliance/approve", { method: "POST", body: JSON.stringify(body) }),
  businessComplianceRecheck: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/compliance/recheck", { method: "POST", body: JSON.stringify(body) }),
  businessOwnership: (tenantId: string, resource: string) =>
    req<BusinessRPCRes>(`/api/business/ownership?tenant_id=${encodeURIComponent(tenantId)}&resource=${encodeURIComponent(resource)}`),
  businessOwnershipIssue: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/ownership/issue", { method: "POST", body: JSON.stringify(body) }),
  businessLedgerAvailable: (tenantId: string) =>
    req<BusinessRPCRes>(`/api/business/ledger/available?tenant_id=${encodeURIComponent(tenantId)}`),
  businessLedgerReserve: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/ledger/reserve", { method: "POST", body: JSON.stringify(body) }),
  businessLedgerSettle: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/ledger/settle", { method: "POST", body: JSON.stringify(body) }),
  businessLedgerRelease: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/ledger/release", { method: "POST", body: JSON.stringify(body) }),
  businessLedgerPaymentFact: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/ledger/payment_fact", { method: "POST", body: JSON.stringify(body) }),
  businessProductionRegister: (body: Record<string, unknown>) =>
    req<BusinessRPCRes>("/api/business/production/register", { method: "POST", body: JSON.stringify(body) }),
  businessProductionLookup: (tenantId: string, runId: string) =>
    req<BusinessRPCRes>(`/api/business/production/lookup?tenant_id=${encodeURIComponent(tenantId)}&run_id=${encodeURIComponent(runId)}`),
  businessReport: (tenantId: string, reportId: string) =>
    req<BusinessRPCRes>(`/api/business/report?tenant_id=${encodeURIComponent(tenantId)}&report_id=${encodeURIComponent(reportId)}`),
  pipelineSourceRulesPropose: (id: string) =>
    req<PipelineRulesProposeRes>(`/api/pipeline/source/${encodeURIComponent(id)}/rules/propose`),
  pipelineSourceRulesApply: (id: string, rules: { field: string; matches: string }[]) =>
    req<PipelineRulesApplyRes>(`/api/pipeline/source/${encodeURIComponent(id)}/rules/apply`, { method: "POST", body: JSON.stringify({ rules }) }),
  pipelineOutboundConfigGet: () =>
    req<PipelineOutboundConfig>("/api/pipeline/outbound/config"),
  pipelineOutboundConfigUpdate: (cfg: PipelineOutboundConfig) =>
    req<PipelineOutboundConfig>("/api/pipeline/outbound/config", { method: "POST", body: JSON.stringify(cfg) }),
};

// DomainFactory pipeline proxy (GET /api/pipeline/state): source "api" carries the
// adapted PipelineConfig; "offline" (HTTP 200, no config) means the frontend
// falls back to the embedded demo config.
export type PipelineStateRes = {
  source: "api" | "offline";
  config?: Record<string, unknown>;
};

// V2.2.1 commercial workbench: the domain-factory commercial RPC result passes
// through unchanged — typed conflict / manual_verify / review states and
// evidence references stay on the wire, never flattened into console shapes.
export type BusinessRPCRes = Record<string, unknown>;

export type PipelineLeadRes = { id: string; created: boolean; status: string };

export type PipelineLeadOpRes = { id: string; lead_id: string; code: string; status: string };

export type PipelineGateRes = { ok: boolean; notice: string };

export type PipelineAuditRes = {
  events: Record<string, unknown>[];
  count: number;
  next_after_seq: number;
};

// M1 outbound proxy: outbound.send always reports sent:false — the daemon
// only writes an .eml draft.
export type PipelineOutboundRes = { draft_path: string; package_hash: string; sent: boolean };

export type PipelineAcceptRes = { delivery_id?: string; accepted_at?: string; [key: string]: unknown };

// M2 outbound.transmit: sent=false + draft_mode=true is the normal
// sidecar-unavailable fallback (nothing sent, no receipt) — not an error.
export type PipelineTransmitRes = { delivery_id: string; message_id?: string; sent: boolean; draft_mode: boolean };

// M3a project.resume: clears the paused overlay of the project's open stage
// run after a budget cap trip (overlay only — no auto re-dispatch).
export type PipelineResumeRes = { project_id: string; stage: string; state: string };

// M2 weekly report proxies: sent_at is "" until the daemon's self-send to
// the operator address actually completed (sidecar down = artifact-only).
// The offline envelope ({"source": "offline"}, HTTP 200) carries no reports
// field — the reports tab must render it as a distinct degraded state, never
// as an empty-but-healthy ledger.
export type PipelineReportsRes = {
  source?: "api" | "offline";
  reports?: { id: string; generated_at: string; sent_at: string }[];
  count?: number;
};

export type PipelineReportRes = {
  id: string;
  generated_at: string;
  sent_at: string;
  markdown: string;
};

// M3a retro proxy: one archived project's quote-vs-actual retro. Missing-data
// sentinels mirror the domain-factory wire: quote_price "" = no approved price
// recorded; actual_cost 0 = no money actual recorded; variance_pct null = not
// computable; zero token actuals = token data missing upstream (#826). The
// retro panel renders each as an explicit missing line, never as "0". The
// offline envelope ({"source": "offline"}, HTTP 200) carries no retro field;
// the -32000 no-retro case surfaces as HTTP 404.
export type PipelineRetro = {
  project_id: string;
  code: string;
  title: string;
  quote_price: string;
  actual_cost: number;
  actual_spend: { tokens_in: number; tokens_out: number };
  variance_pct: number | null;
  generated_at: string;
};

export type PipelineFileKind = "html" | "doc" | "code" | "data" | "image" | "other";
export type PipelineFile = { path: string; size: number; mtime: string; kind: PipelineFileKind };
export type PipelineStageReview = { stage: string; artifact: string; verdict: "pass" | "fail"; summary: string; issues?: string[]; reviewer: string; model: string; at: string };
export type PipelineStageRead = { tool: string; path: string; ok: boolean };
export type PipelineStageTrace = { inputs: string[]; outputs: string[]; review?: PipelineStageReview; current: boolean; reads: PipelineStageRead[] | null };
export type PipelineTraceRes = { stages: Record<string, PipelineStageTrace> };
export type PipelineFilesRes = { dir: string; files: PipelineFile[]; preview?: string; truncated?: boolean };

export type PipelineRetroRes = {
  source?: "api" | "offline";
  retro?: PipelineRetro | null;
};

// M4 source browse proxies: one configured source's rows (email tab = mailbox
// messages; other kinds = queue rows). The offline envelope ({"source":
// "offline"}, HTTP 200) carries no items — the browse panel renders it as a
// distinct degraded state, never as an empty-but-healthy mailbox. Ingest is a
// mutation: errors surface as 502 with the daemon message (fail visible).
export type PipelineBrowseEmailItem = {
  uid: number;
  message_id: string;
  subject: string;
  from_addr: string;
  date: string;
  excerpt: string;
  ingested: boolean;
  lead_id?: string;
};

export type PipelineBrowseQueueItem = {
  lead_id: string;
  title: string;
  status: string;
  received_at: string;
};

export type PipelineBrowseItem = PipelineBrowseEmailItem | PipelineBrowseQueueItem;

export const isBrowseEmailItem = (item: PipelineBrowseItem): item is PipelineBrowseEmailItem =>
  "uid" in item;

export type PipelineBrowseRes = {
  source?: string;
  kind?: string;
  items?: PipelineBrowseItem[];
  note?: string;
};

export type PipelineIngestRes = { lead_id: string; created: boolean };

// M4b feedback markup: external_ref = message_id (email rows), decision =
// accept (ingest as lead) or reject (ignore). The proposal card re-fetches
// propose after every feedback — the daemon re-inducts from the labeled rows.
export type PipelineFeedbackRes = { feedback_id: number; lead_id: string; created: boolean };

export type PipelineRulesProposal = {
  field: string;
  matches: string;
  matched_accept: number;
  matched_reject: number;
};

export type PipelineRulesProposeRes = {
  source?: string;
  rules?: PipelineRulesProposal[];
  based_on?: { accept: number; reject: number };
};

export type PipelineRulesApplyRes = { applied: number };

// P4 outbound editor proxy: the daemon's outbound.yaml editor payload.
// Credentials travel as keychain REF strings only — no secret material.
// The offline envelope ({"source":"offline"}, HTTP 200) carries no fields.
export type PipelineOutboundConfig = {
  source?: "offline";
  smtp_host?: string;
  smtp_port?: number;
  from?: string;
  username?: string;
  credential?: string;
  transmit?: { enabled: boolean; credential: string };
  report?: { to: string; credential: string; interval: string };
};

export type TeamSnapshot = {
  fetched_at: string;
  connected: boolean;
  team?: string;
  error?: string;
  tasks: Record<string, any>[];
  roster: Record<string, any>[];
  health?: Record<string, any>;
  limits?: Record<string, any>;
  brief_warnings: Record<string, { item: string; fix: string }[]>;
  alerts: string[];
  lifecycle?: string;
};

// teams.lead_status result (lead loop on the daemon, issue #17).
export type LeadStatus = {
  running: boolean;
  lead_id?: string;
  round?: number;
  n_stalls?: number;
  replan_count?: number;
  last_verdict?: string;
};

// Team creation wizard payload (issue #16). Field names mirror the kernel
// TeamDefinition/TeamMember exactly — the review step shows this verbatim.
export type TeamCreateMember = {
  name: string;
  role: string;
  skills: string[];
  tool_allowlist: string[];
  permission_mode: string;
  budget_tokens: number;
  max_concurrency: number;
  // Resident member context (issue #41): role description + key worker
  // conventions, injected into every member turn by the harness.
  context?: string;
};

export type TeamCreateReq = {
  team: {
    name: string;
    namespace_key: string;
    members: TeamCreateMember[];
    lead_budget_tokens: number;
    playbook: boolean;
    max_depth: number;
    metadata: Record<string, unknown>;
  };
  tasks: { title: string; detail: string }[];
  lead_start: boolean;
  lead_goal: string;
  // Optional initial SPEC.md body — seeded by the daemon at register time.
  spec?: string;
};

// One queued task's outcome — a rejected task is an entry with an error,
// never a dropped row (partial success stays visible).
export type TeamCreateTaskResult = {
  index: number;
  title: string;
  task_id?: string;
  error?: string;
};

export type TeamCreateRes = {
  status: string;
  team: string;
  namespace_key: string;
  tasks: TeamCreateTaskResult[];
  lead_started: boolean;
  lead_error?: string;
};

export type FailureRow = {
  id: number;
  conv_id: number;
  agent: string;
  category: string;
  note: string;
  created_at: string;
};

export type WorkerStatus = {
  name: string;
  agent: string;
  enabled: boolean;
  detected: boolean;
  isolation: string;
  work_dir: string;
  repo: string;
  provider_id: string;
  max_budget_usd: number;
  calls: number;
  cost_usd: number;
  tokens_in: number;
  tokens_out: number;
  last_run: string;
  // Live dispatch state (from the in-memory run registry).
  busy?: boolean;
  task?: string;
  detail?: string;
  elapsed_s?: number;
  last_task?: string;
  last_elapsed_s?: number;
};

// One background dispatch (run_agent with background=true), newest first.
export type DispatchRun = {
  id: number;
  worker: string;
  agent: string;
  task: string;
  conversation_id: number;
  user: string;
  requires_repo?: boolean;
  repo?: string;
  status: "queued" | "running" | "done" | "blocked" | "error";
  started_at: string;
  finished_at: string;
  elapsed_s: number;
  cost_usd: number;
  tokens_in: number;
  tokens_out: number;
  detail: string;
  result: string;
  error?: string;
  read: boolean;
  // Task-efficiency P1 (issue #163): retries/redispatches of the same
  // request share one work_item_id with distinct attempt numbers.
  work_item_id?: string;
  attempt?: number;
  // Tool-call trace of a background run (in memory on the server): the
  // newest steps plus per-kind counts covering every call ("fail" included).
  steps?: RunStep[];
  calls?: Record<string, number>;
};

// One tool call of a background run: k = look | run | edit | web | agent | tool.
export type RunStep = { k: string; s?: string; at?: number; fail?: boolean };

// Task-efficiency bill (issue #163): one work item's attempts read back from
// dispatch_runs — never cost_log, so run accounting is not double counted.
export type DispatchBillAttempt = {
  id: number;
  attempt: number;
  status: DispatchRun["status"];
  started_at: string;
  finished_at: string;
  elapsed_s: number;
  cost_usd: number;
  tokens_in: number;
  tokens_out: number;
  error?: string;
  result?: string;
};
// RFC-012 stage 1b (#176): gateway-side usage evidence for a work item —
// the parent total is the sum of the gateway's unique requests, never a
// console aggregate. source "unavailable" = correlation store off or
// unreachable; usage then stays unset (never estimated).
export type DispatchBillGatewayUsage = {
  requests: number;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
};
export type DispatchBillGateway = {
  source: "gateway" | "unavailable";
  brain: DispatchBillGatewayUsage;
  worker: DispatchBillGatewayUsage;
  attempts: Record<string, DispatchBillGatewayUsage>;
  note?: string;
};
export type DispatchBill = {
  work_item_id: string;
  task: string;
  worker: string;
  agent: string;
  user: string;
  conversation_id: number;
  attempts: DispatchBillAttempt[];
  resolved: number;
  stage: { runs: number; tokens: number; cost_usd: number };
  gateway: DispatchBillGateway;
};

export type StudioStatus = {
  installed: boolean; daemon_running: boolean; enabled: boolean;
  dir: string; socket: string; phase: string; logs?: string[]; error?: string;
};

export type RagStatus = {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  phase: "idle" | "downloading" | "extracting" | "installing" | "done" | "error" | string;
  logs?: string[];
  error?: string;
  port: number;
};

export type CodeAgentRow = {
  id: string;
  name: string;
  installed: boolean;
  detail?: string;
  running: boolean;
};

export type CodeStatus = {
  agents: CodeAgentRow[];
  fusion: {
    phase: "idle" | "downloading" | "extracting" | "installing" | "done" | "error" | string;
    logs?: string[];
    error?: string;
    port: number;
    web_port: number;
    key_configured: boolean;
  };
};

export type MarketEntry = {
  id: string;
  name: string;
  kind: "plugin" | "connector" | "skill" | "app" | string;
  category?: string;
  source?: string;
  description?: { zh?: string; en?: string };
  releases_url?: string;
  doc_url?: string;
  version?: string;
  installable?: boolean;
  installed?: MarketInstalled;
};

export type MarketInstalled = {
  id?: string;
  version?: string;
  anchor: "sha256" | "commit" | "local" | string;
  digest?: string;
  installed_at?: string;
  link?: boolean;
};

export type MarketInstallResult = {
  name: string;
  path: string;
  installed: MarketInstalled;
  warnings: string[];
};

export type MarketRegistry = {
  version: number;
  entries: MarketEntry[];
  fetched_at: string;
  cached: boolean;
  stale?: boolean;
};

export type FeedbackDraft = {
  title: string;
  steps: string;
  expect: string;
  actual: string;
  extra: string;
  component: string;
};

export type MemoryHubStatus = {
  installed: boolean;
  enabled: boolean;
  running: boolean;
  detail?: string;
  phase: "idle" | "downloading" | "installing" | "done" | "error" | string;
  logs?: string[];
  error?: string;
  port: number;
};

export type WorkerSettings = {
  name?: string;
  agent: string;
  enabled: boolean;
  isolation: "github" | "worktree" | "standalone";
  permission_mode: string;
  max_budget_usd: number;
  provider_id: string;
  model?: string;
  work_dir: string;
  repo?: string;
  repo_branch?: string;
  memory?: string;
};

export type UsageRange = "today" | "week" | "month" | "all";

export type GatewayBackend = {
  name: string;
  type: string;
  base_url: string;
  api_key: string;
  enabled: boolean;
  models: string[];
};

export type GatewayKey = {
  name: string;
  key_prefix?: string;
  created_at?: string;
  in_use?: boolean;
};

// One selectable gateway model. value is what clients must send — bare id
// for local backends, qualified "backend/id" for cloud backends (the gateway
// pins qualified ids to their backend).
export type GatewayModelItem = {
  id: string;
  backend: string;
  value: string;
  local: boolean;
};

export type SkillEntry = {
  name: string;
  description: string;
  scope: "global" | "project";
  path: string;
};

// SkillDoc is a SKILL.md parsed server-side: name/description are edited in
// the form, extra holds every other frontmatter line verbatim.
export type SkillDoc = {
  name: string;
  description: string;
  extra: string;
  body: string;
};

export type SkillImport = {
  content: string;
  doc: SkillDoc;
  url: string;
  via_mirror: boolean;
  warnings: string[] | null;
  missing_files: string[] | null;
};

export type DashboardBucket = {
  brain_measured: number;
  worker_measured: number;
  bucket: string;
  brain_tokens_in: number;
  brain_tokens_out: number;
  worker_tokens_in: number;
  worker_tokens_out: number;
  brain_cost_usd: number;
  worker_cost_usd: number;
};

export type UsageParticipant = {
  role: "brain" | "worker"; name: string; records: number; measured: number; tokens_in: number; tokens_out: number;
};
export type UsageSeriesData = {
  source?: string;
  tz_offset_min: number;
  today: string;
  start: string;
  first_day: string;
  series: { name: string; role: "brain" | "worker"; total: number }[];
  days: { day: string; total: number; records: number; measured: number; values: number[] }[];
  hours: { today: number[]; yesterday: number[] };
};
export type DashboardData = {
  source?: string;
  start: string;
  end: string;
  daily: { day: string; tokens: number; measured: number }[];
  participants: UsageParticipant[];
  range: UsageRange;
  bucket_unit: "hour" | "day" | "month";
  buckets: DashboardBucket[];
  totals: {
    records: number;
    measured: number;
    brain_tokens: number;
    worker_tokens: number;
    brain_cost_usd: number;
    worker_cost_usd: number;
  };
};

export type CavemanStatus = {
  enabled: boolean;
  level: string;
  source: string;
  ruleset_bytes: number;
  targets: string[];
};

export type Orchestrator = {
  mode: "off" | "confirm" | "auto";
  brain_agent: string;
  repos: string[];
  workers: WorkerSettings[];
  configured: boolean;
  worker_memory?: "notes" | "fusion-memory" | "off";
  brain_work_dir?: string;
  brain_repo?: string;
  brain_repo_branch?: string;
  brain_mode?: "chat" | "agent";
  brain_context_files?: string[];
  brain_provider_id?: string;
  brain_model?: string;
};

// ChatTurn is the server's record of the latest streamed chat / agent turn
// of a conversation: it keeps running when the stream drops, and the browser
// replays its events to pick the reply back up.
export type ChatTurn = {
  id: string;
  kind: "chat" | "agent";
  request: string;
  running: boolean;
  started_at: string;
  ended_at?: string;
  events: Record<string, unknown>[];
  truncated?: boolean;
};

export type SSEFrame = { id: string; event: string; data: string };

// Parse exactly one complete frame. Comments are ignored and multiline data
// is joined with LF per the SSE protocol.
export function parseSSEFrame(input: string): ({ consumed: number; event: SSEFrame }) | null {
  const match = input.match(/\r?\n\r?\n/);
  if (!match || match.index === undefined) return null;
  const raw = input.slice(0, match.index);
  let id = "", event = "message";
  const data: string[] = [];
  for (const line of raw.split(/\r?\n/)) {
    if (line.startsWith(":")) continue;
    const colon = line.indexOf(":");
    const field = colon < 0 ? line : line.slice(0, colon);
    const value = colon < 0 ? "" : line.slice(colon + 1).replace(/^ /, "");
    if (field === "id") id = value;
    else if (field === "event") event = value;
    else if (field === "data") data.push(value);
  }
  const consumed = match.index + match[0].length;
  return { consumed, event: { id, event, data: data.join("\n") } };
}

async function readSSEStream(res: Response, onFrame: (frame: SSEFrame) => void): Promise<void> {
  if (!res.body) throw new ApiError(tl("服务器没有返回事件流"));
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  try {
    for (;;) {
      const { done, value } = await reader.read();
      buffer += decoder.decode(value, { stream: !done });
      for (;;) {
        const parsed = parseSSEFrame(buffer);
        if (!parsed) break;
        buffer = buffer.slice(parsed.consumed);
        if (parsed.event.data) onFrame(parsed.event);
      }
      if (done) return;
    }
  } finally {
    reader.releaseLock();
  }
}

function requireStream(res: Response) {
  if (res.status === 401) {
    window.dispatchEvent(new Event("fc:logout"));
    throw new Error("unauthorized");
  }
}

export async function streamPOST(
  path: string,
  body: unknown,
  onEvent: (ev: Record<string, unknown>) => void,
  signal?: AbortSignal
): Promise<void> {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    credentials: "same-origin",
    body: JSON.stringify(body),
    signal,
  });
  requireStream(res);
  if (!res.ok || !res.body) {
    let body: { error?: string; reason_code?: string; hint?: string } | null = null;
    try {
      body = await res.json();
    } catch {
      /* keep default */
    }
    throw toApiError(res.status, body);
  }
  await readSSEStream(res, (frame) => {
    try {
      onEvent(JSON.parse(frame.data));
    } catch (err) {
      console.error("bad SSE payload", err);
    }
  });
}

// GET is safe to reconnect. POST chat dispatch never enters this helper:
// dispatch retries must come from the server's recorded turn instead.
export async function streamCoworkRun(
  jobId: string,
  onEvent: (event: Omit<SSEFrame, "data"> & { data: Record<string, unknown> }) => void,
  options: {
    lastEventID?: string;
    signal?: AbortSignal;
    onState?: (state: "connecting" | "connected" | "reconnecting" | "failed") => void;
    retryDelay?: (failures: number) => number;
    maxReconnects?: number;
  } = {},
): Promise<void> {
  let lastEventID = options.lastEventID ?? "";
  const seenEventIDs = new Set<string>();
  let failures = 0;
  const maxReconnects = options.maxReconnects ?? 40;
  for (;;) {
    if (options.signal?.aborted) return;
    options.onState?.(failures ? "reconnecting" : "connecting");
    try {
      const headers: Record<string, string> = { Accept: "text/event-stream" };
      if (lastEventID) headers["Last-Event-ID"] = lastEventID;
      const res = await fetch(`/api/cowork/run/${encodeURIComponent(jobId)}/events`, {
        credentials: "same-origin", headers, signal: options.signal, cache: "no-store",
      });
      requireStream(res);
      if (!res.ok || !res.body) {
        let body: { error?: string; reason_code?: string; hint?: string } | null = null;
        try { body = await res.json(); } catch { /* keep default */ }
        throw toApiError(res.status, body);
      }
      options.onState?.("connected");
      let terminal = false;
      await readSSEStream(res, (frame) => {
        if (frame.id && seenEventIDs.has(frame.id)) return;
        if (frame.id) {
          seenEventIDs.add(frame.id);
          lastEventID = frame.id;
        }
        const data = JSON.parse(frame.data) as Record<string, unknown>;
        onEvent({ ...frame, data });
        if (["SUCCEEDED", "SUCCEEDED_DEGRADED", "FAILED", "CANCELLED", "APPROVAL_EXPIRED", "REJECTED"].includes(String(data.run_state))) terminal = true;
      });
      if (terminal) return;
      failures++;
    } catch (err) {
      if (options.signal?.aborted) return;
      if (!(err instanceof TypeError)) {
        options.onState?.("failed");
        throw err;
      }
      failures++;
    }
    if (failures > maxReconnects) {
      options.onState?.("failed");
      throw new ApiError(tl("任务事件流断开，重连次数已达上限"));
    }
    const delay = options.retryDelay ? options.retryDelay(failures) : Math.min(2000 * failures, 10000);
    if (delay > 0) await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, delay);
      options.signal?.addEventListener("abort", () => {
        clearTimeout(timer);
        resolve();
      }, { once: true });
    });
  }
}
