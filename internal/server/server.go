// Package server wires HTTP routes: static SPA, auth endpoints, chat SSE,
// agent SSE, config CRUD. All business routes sit behind session auth.
package server

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/auth"
	"github.com/dahai80/fusion-console/internal/chat"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/guard"
	"github.com/dahai80/fusion-console/internal/harness"
	"github.com/dahai80/fusion-console/internal/store"
	"github.com/dahai80/fusion-console/internal/worker"
)

// Server holds shared dependencies for all handlers.
type Server struct {
	workerHost             worker.Host
	dispatchInFlight       atomic.Int32
	updates                consoleUpdateGate
	cfg                    *config.Config
	orchestrationMu        sync.RWMutex // guards orchestration publication and dispatch snapshots
	cfgDir                 string
	auth                   *auth.Manager
	store                  *store.Store
	models                 *chat.ModelList
	agents                 map[string]agent.Adapter
	agentSema              chan struct{}                    // bounded concurrent worker slots (was a host-wide mutex: every dispatch serialized behind one subprocess)
	approvals              sync.Map                         // confirm-mode dispatch gates: id -> chan bool
	turns                  chatTurnRegistry                 // latest streamed chat/agent turn per conversation (reconnect after a dropped stream)
	harness                *harness.Client                  // shared fusion-harness service client (usage.query / gates.query / tool_admit)
	lookupGatewayKey       func(string) (string, error)     // test seam over config.GetAPIKey (#147)
	lookupNtfyToken        func(string) (string, error)     // test seam over the business ntfy keychain read
	notifyCalls            []businessNotifyCall             // test-only capture of business notifications (nil in production)
	autoToken              string                           // one-time auto-login token for --open; empty = disabled
	ragInstall             ragInstallState                  // background fusion-rag install job (zero value = idle)
	studioInstall          ragInstallState                  // background agent-studio install job (same job-state shape)
	codeInstall            ragInstallState                  // background fusion-code install job (same job-state shape)
	memoryInstall          ragInstallState                  // background fusion-memory install job (same job-state shape)
	runs                   workerRuns                       // live worker dispatch registry (busy/idle + current task)
	bg                     dispatchRegistry                 // background dispatch runs (queued/running/done)
	dispatchTok            string                           // loopback secret for MCP background-dispatch handoff
	team                   teamDialer                       // agent-studio team observer (poller + snapshot cache)
	pipeSetup              pipelineSetupState               // Pipeline one-click setup job + supervisor
	domainFactory          *domainFactoryClient             // domain-factory pipeline daemon UDS proxy (Task 2 handlers consume it)
	cowork                 *coworkClient                    // fusion-cowork dispatch UDS proxy (v1.6 orchestration handoff)
	verMu                  sync.Mutex                       // guards verLast + verCache (CLI version fingerprint)
	verLast                map[string]string                // agent name -> last-seen CLI version
	verCache               map[string]verCacheEntry         // command -> --version result (TTL)
	gwAdmin                gatewayAdminSession              // shared, cached gateway admin login (lockout-safe)
	catMu                  sync.Mutex                       // guards catalog cache (model-catalog reachability)
	catCache               []modelCatalogItem               // nil = cache empty
	catAt                  time.Time                        // when the cache was filled
	marketMu               sync.Mutex                       // guards marketCache (fusion-skills registry)
	marketCache            *marketRegistry                  // nil = never fetched
	businessLockShards     [maxBusinessLeadLocks]sync.Mutex // fixed sharded per-lead mutex table (bounded memory, no eviction races)
	businessAccountLocksMu sync.Mutex
	businessAccountLocks   map[string]*businessOwnershipLock
	businessOwnershipNow   func() time.Time
	businessRingMu         sync.Mutex
	businessRingState      *businessRingHealth // last factory_ring watcher outcome (fail-visible on the workbench)
	pilotReviews           *pilotReviewTracker
	srcInstall             ragInstallState // background source install job (macfabric stage-1)
	mux                    *http.ServeMux
}

// verCacheEntry is a cached `--version` probe result.
type verCacheEntry struct {
	version string
	at      time.Time
}

// maxConcurrentAgentRuns bounds how many background worker subprocesses run
// at once. Was a host-wide mutex (exactly one at a time) — dispatching
// several issues queued them all behind each other; 4 slots keep memory and
// API concurrency sane while letting independent tasks proceed in parallel.
const maxConcurrentAgentRuns = 4

// New builds the server and its route table.
func New(cfg *config.Config, cfgDir string, st *store.Store) *Server {
	s := &Server{
		cfg: cfg, cfgDir: cfgDir,
		auth:                 auth.NewManager(),
		store:                st,
		models:               chat.NewModelList(),
		agents:               map[string]agent.Adapter{},
		agentSema:            make(chan struct{}, maxConcurrentAgentRuns),
		harness:              harness.New(cfg.Harness.SocketPath),
		verLast:              map[string]string{},
		verCache:             map[string]verCacheEntry{},
		dispatchTok:          dispatchToken(cfgDir),
		businessAccountLocks: make(map[string]*businessOwnershipLock),
		businessOwnershipNow: func() time.Time { return time.Now().UTC() },
		pilotReviews:         newPilotReviewTracker(),
	}
	// P2 cutover (fusion-guard#62): the guard daemon owns the
	// material-scope admission ruling; the console keeps no local
	// duplicate. Gate unavailability fails closed inside PilotAdmitLead.
	guardClient := guard.New(cfg.Guard.SocketPath, os.Getenv("FUSION_GUARD_SHARED_SECRET"), cfg.Guard.Tenant)
	SetScopeGate(func(kind string, facts map[string]any, source string) (string, error) {
		d, err := guardClient.AdmitMaterial(source, kind, facts)
		if err != nil {
			return "", err
		}
		if d.Decision == "blocked_scope" {
			return d.Reason, nil
		}
		return "", nil
	})
	s.domainFactory = &domainFactoryClient{cfg: cfg}
	if cfg.DomainFactory.Enabled {
		log.Printf("server: domain-factory client enabled (rpc=%s lifecycle_socket=%s)", domainFactoryURL(cfg), domainFactorySocketPath(cfg))
		// Warm the heavy read snapshots in the background so the first
		// Business page load answers from cache instead of the cold export.
		go func() {
			time.Sleep(2 * time.Second)
			s.domainFactory.warmReadCaches()
			log.Printf("server: domain-factory read cache warmed")
		}()
	}
	s.cowork = &coworkClient{cfg: cfg}
	if cfg.Features.CoworkDispatch {
		log.Printf("server: cowork dispatch enabled (socket=%s)", coworkSocketPath(cfg))
	}
	// Protocol-driven agent registry: one adapter per enabled agent settings
	// entry, resolved by protocol family (legacy entries fall back to a
	// name-based mapping inside agent.NewFor).
	for _, a := range cfg.Agent {
		if !a.Enabled {
			continue
		}
		ad := agent.NewFor(a.Name, a.Protocol, a.Command)
		s.agents[ad.Name()] = ad
	}
	s.mux = http.NewServeMux()
	s.routes()
	s.loadPersistedRuns()
	s.startTeamPoller()
	s.startMemoryOutboxLoop()
	// TokenEconomizer ships with the console by default: best-effort plugin
	// registration for the dispatch CLIs already on PATH (fail-soft).
	go s.ensureTokenEconomizerStartup()
	return s
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/health", s.handleHealth)
	s.consoleUpdateRoutes(m)
	m.HandleFunc("GET /api/memory/status", s.handleMemoryStatus)
	m.HandleFunc("GET /api/mlx/status", s.handleMLXStatus)
	m.HandleFunc("POST /api/mlx/op", s.handleMLXOp)
	m.HandleFunc("POST /api/login", s.handleLogin)
	m.HandleFunc("POST /api/autologin", s.handleAutoLogin)
	m.HandleFunc("GET /api/autologin/exchange", s.handleAutoLoginExchange)
	m.HandleFunc("POST /api/logout", s.handleLogout)
	m.HandleFunc("GET /api/me", s.auth.Require(s.handleMe))
	m.HandleFunc("GET /api/gateway/status", s.auth.Require(s.handleGatewayStatus))
	m.HandleFunc("POST /api/gateway/install", s.auth.Require(s.handleGatewayInstall))
	m.HandleFunc("POST /api/gateway/sso", s.auth.Require(s.handleGatewaySSO))
	m.HandleFunc("GET /api/gateway/backends", s.auth.Require(s.handleGatewayBackends))
	m.HandleFunc("POST /api/gateway/backend", s.auth.Require(s.handleGatewayBackendAdd))
	m.HandleFunc("DELETE /api/gateway/backend/{name}", s.auth.Require(s.handleGatewayBackendDelete))
	m.HandleFunc("GET /api/gateway/keys", s.auth.Require(s.handleGatewayKeys))
	m.HandleFunc("DELETE /api/gateway/keys/{name}", s.auth.Require(s.handleGatewayKeyDelete))
	m.HandleFunc("GET /api/gateway/models", s.auth.Require(s.handleGatewayModels))
	m.HandleFunc("GET /api/skills", s.auth.Require(s.handleSkillsList))
	m.HandleFunc("GET /api/skills/read", s.auth.Require(s.handleSkillsRead))
	m.HandleFunc("POST /api/skills", s.auth.Require(s.handleSkillsSave))
	m.HandleFunc("DELETE /api/skills/{name}", s.auth.Require(s.handleSkillsDelete))
	m.HandleFunc("POST /api/skills/draft", s.auth.Require(s.handleSkillsDraft))
	m.HandleFunc("POST /api/skills/import", s.auth.Require(s.handleSkillsImport))
	m.HandleFunc("POST /api/skills/local-import", s.auth.Require(s.handleSkillsLocalImport))

	m.HandleFunc("GET /api/conversations", s.auth.Require(s.handleListConversations))
	m.HandleFunc("POST /api/conversations", s.auth.Require(s.handleCreateConversation))
	m.HandleFunc("GET /api/conversations/{id}/messages", s.auth.Require(s.handleListMessages))
	m.HandleFunc("GET /api/conversations/{id}/turn", s.auth.Require(s.handleConversationTurn))
	m.HandleFunc("DELETE /api/conversations/{id}", s.auth.Require(s.handleDeleteConversation))
	m.HandleFunc("PATCH /api/conversations/{id}", s.auth.Require(s.handleRenameConversation))
	m.HandleFunc("PUT /api/conversations/{id}/model", s.auth.Require(s.handleSetConversationModel))
	m.HandleFunc("POST /api/chat", s.auth.Require(s.handleChat))
	m.HandleFunc("GET /api/cowork/run/{job_id}", s.auth.Require(s.handleCoworkRun))
	m.HandleFunc("GET /api/cowork/run/{job_id}/events", s.auth.Require(s.handleCoworkRunEvents))
	m.HandleFunc("POST /api/cowork/run/{job_id}/cancel", s.auth.Require(s.handleCoworkRunCancel))
	m.HandleFunc("GET /api/cowork/approvals/pending", s.auth.Require(s.handleCoworkPendingApprovals))
	m.HandleFunc("POST /api/cowork/approvals/{approval_id}", s.auth.Require(s.handleCoworkApproval))
	m.HandleFunc("POST /api/agent/run", s.auth.Require(s.handleAgentRun))
	m.HandleFunc("POST /api/attachments", s.auth.Require(s.handleAttachmentUpload))
	m.HandleFunc("GET /api/attachments/read", s.auth.Require(s.handleAttachmentRead))
	m.HandleFunc("GET /api/artifact", s.auth.Require(s.handleArtifact))
	m.HandleFunc("GET /api/agents", s.auth.Require(s.handleAgents))

	m.HandleFunc("GET /api/settings/providers", s.auth.Require(s.handleListProviders))
	m.HandleFunc("POST /api/settings/providers", s.auth.Require(s.handleSaveProvider))
	m.HandleFunc("DELETE /api/settings/providers/{id}", s.auth.Require(s.handleDeleteProvider))
	m.HandleFunc("POST /api/settings/apikey", s.auth.Require(s.handleStoreAPIKey))
	m.HandleFunc("GET /api/settings/models", s.auth.Require(s.handleModels))
	m.HandleFunc("GET /api/model-catalog", s.auth.Require(s.handleModelCatalog))
	m.HandleFunc("POST /api/settings/chat-default", s.auth.Require(s.handleSetChatDefault))
	m.HandleFunc("POST /api/sources/{id}/action", s.auth.Require(s.handleSourceAction))
	m.HandleFunc("GET /api/sources/install-job", s.auth.Require(s.handleSourceInstallJob))
	m.HandleFunc("POST /api/gateway/start", s.auth.Require(s.handleGatewayStart))
	m.HandleFunc("POST /api/gateway/stop", s.auth.Require(s.handleGatewayStop))
	m.HandleFunc("POST /api/settings/testcall", s.auth.Require(s.handleTestCall))
	m.HandleFunc("GET /api/auth/hint", s.handleAuthHint)
	m.HandleFunc("POST /api/gateway/key", s.auth.Require(s.handleGatewayKeyProvision))
	m.HandleFunc("GET /api/costs", s.auth.Require(s.handleCosts))
	m.HandleFunc("GET /api/dashboard", s.auth.Require(s.handleDashboard))
	m.HandleFunc("GET /api/dashboard/series", s.auth.Require(s.handleDashboardSeries))
	m.HandleFunc("GET /api/caveman", s.auth.Require(s.handleCavemanStatus))
	m.HandleFunc("GET /api/settings/orchestration", s.auth.Require(s.handleGetOrchestration))
	m.HandleFunc("POST /api/settings/orchestration", s.auth.Require(s.handleSaveOrchestration))

	// Optional fusion-rag knowledge base: menu status/actions plus a
	// path-preserving reverse proxy for its UI and REST API. Auth-gated like
	// every other console surface.
	m.HandleFunc("GET /api/rag/status", s.auth.Require(s.handleRagStatus))
	m.HandleFunc("GET /api/studio/status", s.auth.Require(s.handleStudioStatus))
	m.HandleFunc("POST /api/studio/install", s.auth.Require(s.handleStudioInstall))
	m.HandleFunc("POST /api/rag/install", s.auth.Require(s.handleRagInstall))
	m.HandleFunc("POST /api/rag/start", s.auth.Require(s.handleRagStart))
	m.HandleFunc("POST /api/rag/stop", s.auth.Require(s.handleRagStop))
	m.HandleFunc("POST /api/rag/enabled", s.auth.Require(s.handleRagEnabled))
	// Optional fusion-memory hub: install/lifecycle for the Agents > Memory
	// tab. The workers' memory modes talk to the hub directly (workermemory).
	// Prefix /api/memoryhub — /api/memory/status is the worker-memory
	// dashboard surface above.
	m.HandleFunc("GET /api/memoryhub/status", s.auth.Require(s.handleMemoryHubStatus))
	m.HandleFunc("POST /api/memoryhub/install", s.auth.Require(s.handleMemoryHubInstall))
	m.HandleFunc("POST /api/memoryhub/start", s.auth.Require(s.handleMemoryHubStart))
	m.HandleFunc("POST /api/memoryhub/stop", s.auth.Require(s.handleMemoryHubStop))
	m.HandleFunc("GET /api/workers/status", s.auth.Require(s.handleWorkersStatus))
	m.HandleFunc("GET /api/dispatches", s.auth.Require(s.handleDispatches))
	// Task-efficiency P1 (issue #163): per-work-item bill over dispatch_runs.
	m.HandleFunc("GET /api/dispatches/bill", s.auth.Require(s.handleDispatchBill))
	// Weekly work report (issue #114): deterministic dispatch aggregation
	// per worker over a date range; the weekly_report brain tool reuses it.
	m.HandleFunc("GET /api/report/weekly", s.auth.Require(s.handleWeeklyReport))
	m.HandleFunc("POST /api/dispatches/ack", s.auth.Require(s.handleDispatchAck))
	m.HandleFunc("POST /api/dispatches/enqueue", s.handleDispatchEnqueue)
	m.HandleFunc("POST /api/dispatches/clear", s.auth.Require(s.handleDispatchClear))
	m.HandleFunc("POST /api/dispatches/{id}/dismiss", s.auth.Require(s.handleDispatchDismiss))
	// Method-qualified registrations: a bare "/shell/fusion-rag/" subtree
	// pattern conflicts with the "GET /" SPA fallback in Go's mux.
	ragProxyHandler := s.auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.ragProxy().ServeHTTP(w, r)
	}))
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		m.Handle(method+" /shell/fusion-rag/", ragProxyHandler)
	}

	// Optional fusion-code Coding Agent menu: same shape as the RAG menu.
	m.HandleFunc("GET /api/code/status", s.auth.Require(s.handleCodeStatus))
	m.HandleFunc("POST /api/code/install", s.auth.Require(s.handleCodeInstall))
	m.HandleFunc("POST /api/code/start", s.auth.Require(s.handleCodeStart))
	m.HandleFunc("POST /api/code/stop", s.auth.Require(s.handleCodeStop))
	m.HandleFunc("POST /api/code/enabled", s.auth.Require(s.handleCodeEnabled))
	m.HandleFunc("POST /api/code/key", s.auth.Require(s.handleCodeKey))
	m.HandleFunc("GET /api/failures", s.auth.Require(s.handleFailureList))
	m.HandleFunc("POST /api/failures", s.auth.Require(s.handleFailureList))
	m.HandleFunc("GET /api/failures/export", s.auth.Require(s.handleFailureExport))
	m.HandleFunc("GET /api/team/view", s.auth.Require(s.handleTeamView))
	// Feedback: GitHub issue filing from the console (manual form, error
	// toasts, and the feedback draft suggestion card all land here).
	m.HandleFunc("GET /api/feedback/env", s.auth.Require(s.handleFeedbackEnv))
	m.HandleFunc("POST /api/feedback/draft", s.auth.Require(s.handleFeedbackDraft))
	m.HandleFunc("POST /api/feedback/submit", s.auth.Require(s.handleFeedbackSubmit))
	// Skills Market: fusion-skills registry consumer (Agents -> Skills -> Market).
	m.HandleFunc("GET /api/market/registry", s.auth.Require(s.handleMarketRegistry))
	m.HandleFunc("POST /api/market/install", s.auth.Require(s.handleMarketInstall))
	m.HandleFunc("GET /api/team/agents", s.auth.Require(s.handleTeamAgents))
	m.HandleFunc("GET /api/team/chat_poll", s.auth.Require(s.handleTeamChatPoll))
	m.HandleFunc("GET /api/team/teams", s.auth.Require(s.handleTeamTeams))
	// Run replay (issue #45 F2): read-only proxies over the daemon's
	// teams.runs_list / run_messages / run_usage.
	m.HandleFunc("GET /api/team/runs", s.auth.Require(s.handleTeamRuns))
	m.HandleFunc("GET /api/team/run_messages", s.auth.Require(s.handleTeamRunMessages))
	m.HandleFunc("GET /api/team/run_usage", s.auth.Require(s.handleTeamRunUsage))
	// Per-member cumulative spend (agent-studio #872): read-only ledger view.
	m.HandleFunc("GET /api/team/spend", s.auth.Require(s.handleTeamSpend))
	m.HandleFunc("GET /api/team/display-names", s.auth.Require(s.handleTeamDisplayNames))
	m.HandleFunc("GET /api/team/operations", s.auth.Require(s.handleTeamOperations))
	m.HandleFunc("GET /api/team/business", s.auth.Require(s.handleTeamBusiness))
	m.HandleFunc("GET /api/team/business/filters", s.auth.Require(s.handleTeamBusinessFiltersGet))
	m.HandleFunc("POST /api/team/business/filters", s.auth.Require(s.handleTeamBusinessFiltersSet))
	m.HandleFunc("POST /api/team/business/advance", s.auth.Require(s.handleTeamBusinessAdvance))
	m.HandleFunc("POST /api/team/business/reject", s.auth.Require(s.handleTeamBusinessReject))
	m.HandleFunc("POST /api/team/business/rework", s.auth.Require(s.handleTeamBusinessRework))
	m.HandleFunc("POST /api/team/business/bid", s.auth.Require(s.handleTeamBusinessBid))
	m.HandleFunc("POST /api/team/business/bids/refresh-queue", s.auth.Require(s.handleTeamBusinessBidQueueRefresh))
	m.HandleFunc("POST /api/team/business/bid/award-check", s.auth.Require(s.handleTeamBusinessAwardCheck))
	m.HandleFunc("POST /api/team/business/builder/run", s.auth.Require(s.handleTeamBusinessBuilderRun))
	m.HandleFunc("POST /api/team/business/builder/rework", s.auth.Require(s.handleTeamBusinessBuilderRework))
	m.HandleFunc("POST /api/team/business/acceptor/run", s.auth.Require(s.handleTeamBusinessAcceptorRun))
	m.HandleFunc("POST /api/team/business/audit/run", s.auth.Require(s.handleTeamBusinessAuditRun))
	m.HandleFunc("POST /api/team/business/delivery/build", s.auth.Require(s.handleTeamBusinessDeliveryBuild))
	m.HandleFunc("POST /api/team/business/delivery/confirm", s.auth.Require(s.handleTeamBusinessDeliveryConfirm))
	m.HandleFunc("POST /api/team/business/close", s.auth.Require(s.handleTeamBusinessClose))
	m.HandleFunc("POST /api/team/business/leads/{canonical_id}/dispatch", s.auth.Require(s.handleTeamBusinessLeadDispatch))
	m.HandleFunc("GET /api/team/business/gates/pending", s.auth.Require(s.handleTeamBusinessGatesPending))
	m.HandleFunc("POST /api/team/business/gates/{gate_id}/decide", s.auth.Require(s.handleTeamBusinessGateDecide))
	m.HandleFunc("GET /api/team/business/history", s.auth.Require(s.handleTeamBusinessHistory))
	m.HandleFunc("GET /api/team/business/retro", s.auth.Require(s.handleTeamBusinessRetro))
	m.HandleFunc("GET /api/team/business/daily-report", s.auth.Require(s.handleTeamBusinessDailyReport))
	m.HandleFunc("PUT /api/team/display-names", s.auth.Require(s.handleTeamDisplayNames))
	m.HandleFunc("POST /api/team/op", s.auth.Require(s.handleTeamOp))
	m.HandleFunc("POST /api/team/send", s.auth.Require(s.handleTeamSend))
	m.HandleFunc("POST /api/team/create", s.auth.Require(s.handleTeamCreate))
	codeProxyHandler := s.auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.codeProxy().ServeHTTP(w, r)
	}))
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		m.Handle(method+" /shell/fusion-code/", codeProxyHandler)
	}

	// domain-factory pipeline proxy (opt-in; see pipelinehandlers.go). All routes
	// auth-gated, registered before the SPA fallback.
	m.HandleFunc("GET /api/pipeline/access", s.auth.Require(s.handlePipelineAccessGet))
	m.HandleFunc("POST /api/pipeline/access", s.auth.Require(s.handlePipelineAccessRedeem))
	m.HandleFunc("GET /api/pipeline/invites", s.auth.Require(s.requirePipelineAdmin(s.handlePipelineInvitesList)))
	m.HandleFunc("POST /api/pipeline/invites", s.auth.Require(s.requirePipelineAdmin(s.handlePipelineInviteCreate)))
	m.HandleFunc("DELETE /api/pipeline/invites/{id}", s.auth.Require(s.requirePipelineAdmin(s.handlePipelineInviteDelete)))
	m.HandleFunc("GET /api/pipeline/setup", s.auth.Require(s.requirePipeline(s.handlePipelineSetupGet)))
	m.HandleFunc("POST /api/pipeline/setup", s.auth.Require(s.requirePipeline(s.handlePipelineSetupStart)))
	m.HandleFunc("GET /api/pipeline/team", s.auth.Require(s.requirePipeline(s.handlePipelineTeamGet)))
	m.HandleFunc("POST /api/pipeline/team", s.auth.Require(s.requirePipeline(s.handlePipelineTeamUpdate)))
	m.HandleFunc("POST /api/pipeline/intake", s.auth.Require(s.requirePipeline(s.handlePipelineIntake)))
	m.HandleFunc("GET /api/dashboard/projects", s.auth.Require(s.handleDashboardProjects))
	m.HandleFunc("GET /api/pipeline/state", s.auth.Require(s.requirePipeline(s.handlePipelineState)))
	m.HandleFunc("GET /api/pipeline/daemon/status", s.auth.Require(s.requirePipeline(s.handlePipelineDaemonStatus)))
	m.HandleFunc("POST /api/pipeline/daemon/start", s.auth.Require(s.requirePipeline(s.handlePipelineDaemonStart)))
	m.HandleFunc("POST /api/pipeline/daemon/stop", s.auth.Require(s.requirePipeline(s.handlePipelineDaemonStop)))
	m.HandleFunc("POST /api/pipeline/lead", s.auth.Require(s.requirePipeline(s.handlePipelineLeadSubmit)))
	m.HandleFunc("POST /api/pipeline/lead/{id}/op", s.auth.Require(s.requirePipeline(s.handlePipelineLeadOp)))
	m.HandleFunc("POST /api/pipeline/task/{id}/gate", s.auth.Require(s.requirePipeline(s.handlePipelineGate)))
	m.HandleFunc("GET /api/pipeline/task/{id}/trace", s.auth.Require(s.requirePipeline(s.handlePipelineTrace)))
	m.HandleFunc("POST /api/pipeline/task/{id}/run", s.auth.Require(s.requirePipeline(s.handlePipelineTaskRun)))
	m.HandleFunc("GET /api/pipeline/task/{id}/files", s.auth.Require(s.requirePipeline(s.handlePipelineTaskFiles)))
	m.HandleFunc("GET /api/pipeline/task/{id}/file", s.auth.Require(s.requirePipeline(s.handlePipelineTaskFile)))
	m.HandleFunc("POST /api/pipeline/project/{id}/outbound", s.auth.Require(s.requirePipeline(s.handlePipelineProjectOutbound)))
	m.HandleFunc("POST /api/pipeline/project/{id}/transmit", s.auth.Require(s.requirePipeline(s.handlePipelineProjectTransmit)))
	m.HandleFunc("POST /api/pipeline/project/{id}/accept", s.auth.Require(s.requirePipeline(s.handlePipelineProjectAccept)))
	m.HandleFunc("POST /api/pipeline/project/{id}/resume", s.auth.Require(s.requirePipeline(s.handlePipelineProjectResume)))
	m.HandleFunc("GET /api/pipeline/project/{id}/audit", s.auth.Require(s.requirePipeline(s.handlePipelineProjectAudit)))
	m.HandleFunc("GET /api/pipeline/project/{id}/retro", s.auth.Require(s.requirePipeline(s.handlePipelineProjectRetro)))
	m.HandleFunc("GET /api/pipeline/reports", s.auth.Require(s.requirePipeline(s.handlePipelineReports)))
	m.HandleFunc("GET /api/pipeline/report/{id}", s.auth.Require(s.requirePipeline(s.handlePipelineReportGet)))
	m.HandleFunc("GET /api/pipeline/source/{id}/browse", s.auth.Require(s.requirePipeline(s.handlePipelineSourceBrowse)))
	m.HandleFunc("POST /api/pipeline/source/{id}/ingest", s.auth.Require(s.requirePipeline(s.handlePipelineSourceIngest)))
	m.HandleFunc("POST /api/pipeline/source/{id}/feedback", s.auth.Require(s.requirePipeline(s.handlePipelineSourceFeedback)))
	m.HandleFunc("GET /api/pipeline/source/{id}/rules/propose", s.auth.Require(s.requirePipeline(s.handlePipelineSourceRulesPropose)))
	m.HandleFunc("POST /api/pipeline/source/{id}/rules/apply", s.auth.Require(s.requirePipeline(s.handlePipelineSourceRulesApply)))
	m.HandleFunc("GET /api/pipeline/outbound/config", s.auth.Require(s.requirePipeline(s.handlePipelineOutboundConfigGet)))
	m.HandleFunc("POST /api/pipeline/outbound/config", s.auth.Require(s.requirePipeline(s.handlePipelineOutboundConfigUpdate)))

	// V2.2.1 commercial workbench: authenticated thin proxy to the
	// domain-factory commercial RPC plane (no console-side commercial state).
	s.registerBusinessRoutes(m)
	s.registerSalesCopilotRoutes(m)

	m.HandleFunc("GET /", s.handleStatic)
}

// Handler returns the root handler. A panic-recovery wrapper turns handler
// panics into HTTP 500 responses — without it a panicking handler kills the
// connection and the browser only shows an opaque "Failed to fetch".
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("server: panic in %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error (see console log)"})
			}
		}()
		gzipAPI(http.HandlerFunc(s.serveWithUpdateGate)).ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "revision": upstreamRevision})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	u, ok := s.cfg.User(req.User)
	if !ok {
		log.Printf("server: login unknown user=%s", req.User)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	if err := s.auth.Login(w, r, u.Name, u.PasswordHash, req.Password); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u.Name})
}

// SetAutoLoginToken arms a one-time auto-login token (used by --open so the
// browser that the console itself launched signs in without typing
// credentials). Only the first redemption succeeds.
func (s *Server) SetAutoLoginToken(token string) { s.autoToken = token }

// handleAutoLogin redeems the one-time auto-login token for a session cookie.
func (s *Server) handleAutoLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if s.autoToken == "" || req.Token != s.autoToken {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid auto-login token"})
		return
	}
	if len(s.cfg.Users) == 0 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "no users configured"})
		return
	}
	u := s.cfg.Users[0]
	s.autoToken = "" // one-time use
	if err := s.auth.LoginHash(w, r, u.Name); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "auto-login failed"})
		return
	}
	log.Printf("server: auto-login ok user=%s (one-time token)", u.Name)
	writeJSON(w, http.StatusOK, map[string]any{"user": u.Name})
}

// handleAutoLoginExchange redeems the one-time token via a GET redirect.
// The browser opens /api/autologin/exchange?code=<token>; the server
// validates the code, sets the session cookie (HttpOnly), and 302-redirects
// to /. The token never touches JavaScript and the redirect clears the URL.
func (s *Server) handleAutoLoginExchange(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if code == "" || s.autoToken == "" || code != s.autoToken {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if len(s.cfg.Users) == 0 {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	u := s.cfg.Users[0]
	s.autoToken = "" // one-time use
	if err := s.auth.LoginHash(w, r, u.Name); err != nil {
		log.Printf("server: auto-login exchange failed: %v", err)
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	log.Printf("server: auto-login exchange ok user=%s (one-time token, redirect)", u.Name)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": s.auth.User(r)})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	// Unknown API paths get a JSON 404, not the SPA index: a 200 text/html
	// answer to a fetch() surfaces in the browser as a cryptic JSON.parse
	// error and leaves the caller stuck on its loading state.
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found: " + r.URL.Path})
		return
	}
	if r.URL.Path == "/login" || r.URL.Path == "/" || !strings.Contains(r.URL.Path, ".") {
		serveIndex(w)
		return
	}
	serveStatic(w, r)
}

// writeJSON encodes v as JSON, gzipping when the client accepts it and the
// body is large enough to be worth the cycles (business reads reach ~150KB;
// gzip cuts them to ~20KB, which matters on Tailscale links).
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func serverError(w http.ResponseWriter, err error, code int) {
	log.Printf("server: %v", err)
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
