package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/harness"
	"github.com/dahai80/fusion-console/internal/store"
	"github.com/dahai80/fusion-console/internal/worker"
	"github.com/dahai80/fusion-console/internal/workspace"
)

// dispatchArgs is the parsed dispatch payload.
type dispatchArgs struct {
	runRowID     int64
	pinned       *workspace.Pin
	Agent        string `json:"agent"`
	Task         string `json:"task"`
	Path         string `json:"path"`
	Repo         string `json:"repo"`
	RequiresRepo bool   `json:"requires_repo,omitempty"`
	Stored       string `json:"stored"`
	Offset       int64  `json:"offset"`
	MaxBytes     int64  `json:"max_bytes"`
	Background   bool   `json:"background"`
	// User is the console user the dispatch is attributed to. Cost rows
	// land under this label so the Dashboard Workers tab (filtered by the
	// logged-in user) sees the spend; empty falls back to the legacy
	// "mcp-brain" bucket.
	User         string `json:"user,omitempty"`
	fromMCP      bool   // sidecar handoffs do not start a second agent-brain turn
	inferredRepo bool   // recheck unique CLI and repo match at launch
	// usage, when set, receives the run's final accounting so a background
	// run can store it on its own dispatch_runs row.
	usage *dispatchUsage
	// trace, when set, records the run's tool calls for the dispatch card.
	trace *runTrace
}

// dispatchUsage is the cost/token accounting of one finished dispatch.
type dispatchUsage struct {
	CostUSD   float64
	TokensIn  int
	TokensOut int
}

// bgRun is one background dispatch: queued by the dispatch handoff route,
// executed by a goroutine (bounded by maxConcurrentAgentRuns worker slots),
// and reported back into the originating conversation when it finishes.
type bgRun struct {
	ID             int64     `json:"id"`
	DBID           int64     `json:"-"` // dispatch_runs row id (same value once persisted)
	Worker         string    `json:"worker"`
	Agent          string    `json:"agent"`
	Task           string    `json:"task"`
	Repo           string    `json:"repo,omitempty"`
	RequiresRepo   bool      `json:"requires_repo,omitempty"`
	ConversationID int64     `json:"conversation_id"`
	User           string    `json:"user"`
	Status         string    `json:"status"` // queued | running | done | blocked | error
	StartedAt      time.Time `json:"started_at"`
	FinishedAt     time.Time `json:"finished_at"`
	ElapsedS       int       `json:"elapsed_s"`
	CostUSD        float64   `json:"cost_usd"`
	TokensIn       int       `json:"tokens_in"`
	TokensOut      int       `json:"tokens_out"`
	Detail         string    `json:"detail"`
	Result         string    `json:"result"`
	Err            string    `json:"error,omitempty"`
	Read           bool      `json:"read"`
	// RetryInFlight: another run for the same conversation+worker is queued or
	// running — soften the failure receipt so it does not read as the outcome.
	RetryInFlight bool `json:"-"`
	// Task-efficiency P1 (issue #163): retries/redispatches of the same
	// conversation+worker+task share one work_item_id with distinct attempt
	// numbers; the bill view reads them back from dispatch_runs.
	WorkItemID string `json:"work_item_id,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	// Tool-call trace (in memory only): the last steps plus per-kind counts,
	// filled from trace when the registry is listed.
	trace *runTrace
	Steps []runStep      `json:"steps,omitempty"`
	Calls map[string]int `json:"calls,omitempty"`
}

// dispatchToken returns the local loopback secret used by the MCP sidecar
// process to hand background dispatches to the long-lived server process.
// The MCP process dies with the claude turn, so it must never execute
// background runs itself; it proxies them over HTTP with this token.
func dispatchToken(dir string) string {
	path := filepath.Join(dir, "dispatch-token")
	if data, err := os.ReadFile(path); err == nil && len(bytes.TrimSpace(data)) >= 32 {
		return strings.TrimSpace(string(data))
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		log.Printf("dispatch: generate token: %v", err)
		return ""
	}
	tok := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(tok), 0o600); err != nil {
		log.Printf("dispatch: write token: %v", err)
		return ""
	}
	return tok
}

type dispatchHandoff struct {
	dispatchArgs
	ConversationID int64 `json:"conversation_id,omitempty"`
}

// enqueueViaServer proxies a background dispatch to the main server process
// (used only in MCP mode, where this process is ephemeral).
func (s *Server) enqueueViaServer(args dispatchArgs, convID int64) (string, error) {
	if s.dispatchTok == "" {
		return "", fmt.Errorf("background dispatch unavailable: no dispatch token")
	}
	if strings.TrimSpace(args.User) == "" {
		// MCP sidecar has no auth context of its own; default keeps legacy
		// rows distinguishable from real users.
		args.User = "mcp-brain"
	}
	body, _ := json.Marshal(dispatchHandoff{args, convID})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/api/dispatches/enqueue", s.cfg.Server.Port), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dispatch-Token", s.dispatchTok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("dispatch to console server: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("dispatch rejected: %s", out.Error)
	}
	return out.Message, nil
}

// handleDispatchEnqueue accepts a background dispatch handed over by the MCP
// sidecar process (loopback + shared secret only). The payload is validated
// exactly like an interactive dispatch before execution.
func (s *Server) handleDispatchEnqueue(w http.ResponseWriter, r *http.Request) {
	if s.dispatchTok == "" || r.Header.Get("X-Dispatch-Token") != s.dispatchTok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid dispatch token"})
		return
	}
	var args dispatchHandoff
	if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if strings.TrimSpace(args.Task) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty task"})
		return
	}
	cli, wk, inferred, err := s.resolveDispatchWorker(args.Agent, args.Repo, true)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	args.inferredRepo = inferred
	if _, ok := s.agents[cli]; !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown agent " + args.Agent})
		return
	}
	if wk != nil && !wk.Enabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "worker " + args.Agent + " is disabled in settings"})
		return
	}
	settings := s.agentSettings(cli)
	budget := settings.MaxBudgetUSD
	if wk != nil && wk.MaxBudgetUSD > 0 {
		budget = wk.MaxBudgetUSD
	}
	// Attribute the run to the requesting user when the brain passes it
	// through; cost rows under "mcp-brain" are invisible to the per-user
	// Workers tab spend query.
	user := strings.TrimSpace(args.User)
	if user == "" {
		user = "mcp-brain"
	}
	if args.ConversationID != 0 {
		if _, err := s.store.Conversation(user, args.ConversationID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown dispatch conversation"})
			return
		}
	}
	args.fromMCP = true
	msg, err := s.enqueueBackgroundDispatch(args.ConversationID, user, args.dispatchArgs, wk, cli, settings, budget)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": msg})
}

// dispatchRegistry tracks background dispatches. Runs are write-through
// persisted to SQLite: history and unread state survive console restarts,
// and runs still marked running at boot are restored with a note (their
// subprocess is reconciled separately by the orphan scan).
type dispatchRegistry struct {
	mu     sync.Mutex
	nextID int64
	runs   []*bgRun
}

func (r *dispatchRegistry) enqueue(run *bgRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run.ID > r.nextID {
		r.nextID = run.ID
	}
	r.runs = append(r.runs, run)
}

// loadPersisted pulls the persisted run history into the registry at boot.
// Runs still queued/running from a previous process get a restored note —
// they were interrupted mid-flight, and any surviving subprocess shows up
// via the worker orphan scan instead.
func (s *Server) loadPersistedRuns() {
	if s.store == nil {
		return
	}
	rows, err := s.store.ListDispatchRuns(500)
	if err != nil {
		log.Printf("dispatch: load persisted runs: %v", err)
		return
	}
	restored := 0
	for _, row := range rows {
		run := &bgRun{
			ID: row.ID, Worker: row.Worker, Agent: row.Agent, Task: row.Task,
			Repo: row.Repo, RequiresRepo: row.RequiresRepo,
			ConversationID: row.ConvID, User: row.User, Status: row.Status,
			CostUSD: row.CostUSD, TokensIn: row.TokensIn, TokensOut: row.TokensOut,
			Detail: row.Detail, Result: row.Result, Err: row.Error, Read: row.Read,
			WorkItemID: row.WorkItemID, Attempt: row.Attempt,
		}
		if t, err := time.Parse(time.RFC3339, row.StartedAt); err == nil {
			run.StartedAt = t
		}
		if t, err := time.Parse(time.RFC3339, row.FinishedAt); err == nil {
			run.FinishedAt = t
			run.ElapsedS = row.ElapsedS
		}
		if run.Status == "queued" || run.Status == "running" {
			run.Status = "error"
			run.Err = "interrupted by console restart"
			run.FinishedAt = time.Now()
			restored++
		}
		s.bg.enqueue(run)
	}
	if len(rows) > 0 {
		log.Printf("dispatch: restored %d persisted run(s) (%d interrupted in flight)", len(rows), restored)
	}
}

// persistRun saves a state transition and any terminal chat receipt together.
func (s *Server) persistRun(run *bgRun) error {
	if s.store == nil {
		return nil
	}
	row := &store.DispatchRunRow{
		ID: run.ID, ConvID: run.ConversationID, User: run.User,
		Worker: run.Worker, Agent: run.Agent, Task: run.Task, Status: run.Status,
		Repo: run.Repo, RequiresRepo: run.RequiresRepo,
		StartedAt:  run.StartedAt.UTC().Format(time.RFC3339),
		FinishedAt: run.FinishedAt.UTC().Format(time.RFC3339),
		ElapsedS:   run.ElapsedS, CostUSD: run.CostUSD,
		TokensIn: run.TokensIn, TokensOut: run.TokensOut,
		Detail: run.Detail, Result: run.Result, Error: run.Err, Read: run.Read,
		WorkItemID: run.WorkItemID, Attempt: run.Attempt,
	}
	var err error
	if run.DBID == 0 {
		if row.ID, err = s.store.CreateDispatchRun(row); err == nil {
			run.DBID = row.ID
			run.ID = row.ID // the DB row id is the canonical run id
			// The store assigns the work item binding on insert; adopt it so
			// the live registry and the bill view agree.
			run.WorkItemID, run.Attempt = row.WorkItemID, row.Attempt
			if run.WorkItemID != "" {
				log.Printf("dispatch: run #%d bound to work item %s attempt %d", run.ID, run.WorkItemID, run.Attempt)
			}
		}
	} else if run.ConversationID > 0 && !run.FinishedAt.IsZero() {
		meta := fmt.Sprintf(`{"background_run":%d,"status":%q}`, run.ID, run.Status)
		err = s.store.FinishDispatchWithReceipt(row, summarizeDispatch(run), meta)
	} else {
		err = s.store.SaveDispatchRun(row)
	}
	if err != nil {
		log.Printf("dispatch: persist run #%d: %v", run.ID, err)
	}
	return err
}

// list returns a snapshot copy; conversation filters by convID > 0.
func (r *dispatchRegistry) list(convID int64) []bgRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]bgRun, 0, len(r.runs))
	for i := len(r.runs) - 1; i >= 0; i-- {
		run := *r.runs[i]
		if convID > 0 && run.ConversationID != convID {
			continue
		}
		if run.Status == "running" {
			run.ElapsedS = int(time.Since(run.StartedAt).Seconds())
		}
		if run.trace != nil {
			run.Steps, run.Calls = run.trace.snapshot()
		}
		out = append(out, run)
	}
	return out
}

func (r *dispatchRegistry) ackLocked(convID int64) {
	for _, run := range r.runs {
		if run.ConversationID == convID && (run.Status == "done" || run.Status == "blocked") {
			run.Read = true
		}
	}
}

// dismiss removes one finished run from the registry.
func (r *dispatchRegistry) dismiss(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, run := range r.runs {
		if run.ID == id {
			r.runs = append(r.runs[:i], r.runs[i+1:]...)
			return
		}
	}
}

// supersedeLocked drops earlier failed runs of the same conversation+worker
// once a run finished successfully: a stale ❌ card must not outlive the ✅
// that replaced it (failed retries stay visible only while nothing succeeded).
// Returns the removed runs' DB ids for dismissal.
func (r *dispatchRegistry) supersedeLocked(convID int64, worker string, keepID int64) []int64 {
	if convID <= 0 || worker == "" {
		return nil
	}
	var ids []int64
	keep := r.runs[:0]
	for _, run := range r.runs {
		if run.ConversationID == convID && run.Worker == worker && run.Status == "error" && run.ID != keepID {
			ids = append(ids, run.DBID)
			continue
		}
		keep = append(keep, run)
	}
	r.runs = keep
	return ids
}

// hasActiveSiblingLocked reports whether another run for the same
// conversation+worker is still queued or running — a failing run with a live
// retry behind it should soften its receipt instead of crying ❌ mid-plan.
func (r *dispatchRegistry) hasActiveSiblingLocked(convID int64, worker string, excludeID int64) bool {
	if convID <= 0 {
		return false
	}
	for _, run := range r.runs {
		if run.ID != excludeID && run.ConversationID == convID && run.Worker == worker &&
			(run.Status == "queued" || run.Status == "running") {
			return true
		}
	}
	return false
}

// clearFinished removes terminal runs from the registry.
func (r *dispatchRegistry) clearFinishedLocked() {
	keep := r.runs[:0]
	for _, run := range r.runs {
		if run.Status != "done" && run.Status != "blocked" && run.Status != "error" {
			keep = append(keep, run)
		}
	}
	r.runs = keep
}

// unreadCounts returns unseen results per conversation.
func (r *dispatchRegistry) unreadCounts() map[int64]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[int64]int{}
	for _, run := range r.runs {
		if (run.Status == "done" || run.Status == "blocked") && !run.Read {
			out[run.ConversationID]++
		}
	}
	return out
}

// validateDispatchRepo runs before a background receipt or any repository sync.
func validateDispatchRepo(args dispatchArgs, wk *config.WorkerConfig) error {
	if wk == nil || wk.Isolation == "standalone" || strings.TrimSpace(wk.Repo) == "" || strings.TrimSpace(args.Repo) == "" {
		return nil
	}
	if sameDispatchRepo(args.Repo, wk.Repo) {
		return nil
	}
	name := wk.Name
	if name == "" {
		name = args.Agent
	}
	return fmt.Errorf("worker %s is bound to repo %s and cannot work on %s — dispatch the task to the worker that owns that repo", name, wk.Repo, args.Repo)
}

func (s *Server) managedWorktree(wk *config.WorkerConfig) bool {
	return s.cfg != nil && s.cfg.Features.ManagedAgent && wk != nil && (wk.Isolation == "worktree" || wk.Isolation == "")
}

func workerBindingKey(wk *config.WorkerConfig) string {
	if wk.Name != "" {
		return wk.Name
	}
	return wk.Agent
}

func (s *Server) resolveDispatchWorker(id, repo string, fromMCP bool) (string, *config.WorkerConfig, bool, error) {
	workers := s.orchestrationSnapshot().Workers
	wk := workerConfigFrom(workers, id)
	cli := id
	if wk != nil {
		cli = wk.Agent
	}
	if s.cfg.Features.ManagedAgent && repo != "" && (wk == nil || wk.Name == "") {
		// Direct retries can keep an existing exact non-worktree binding;
		// MCP handoffs and launch revalidation infer worktree bindings only.
		var legacyBinding *config.WorkerConfig
		if !fromMCP && wk != nil && wk.Enabled && wk.Repo == repo && (wk.Isolation == "github" || wk.Isolation == "standalone") {
			legacyBinding = wk
		}
		match, err := s.inferPinnedWorker(workers, cli, repo, legacyBinding)
		return cli, match, s.managedWorktree(match), err
	}
	if fromMCP && wk == nil && strings.TrimSpace(repo) != "" {
		if match := s.resolveWorkerByRepo(repo); match != nil {
			return match.Agent, match, false, nil
		}
	}
	return cli, wk, false, nil
}

func (s *Server) validateManagedIsolation(wk *config.WorkerConfig) error {
	if s.cfg == nil || !s.cfg.Features.ManagedAgent || wk == nil {
		return nil
	}
	switch wk.Isolation {
	case "", "worktree", "standalone", "github":
		return nil
	default:
		return errors.New("managed worker isolation must be worktree, standalone or github")
	}
}

func (s *Server) inferPinnedWorker(workers []config.WorkerConfig, cli, repo string, legacyBinding *config.WorkerConfig) (*config.WorkerConfig, error) {
	var match *config.WorkerConfig
	for i := range workers {
		candidate := &workers[i]
		if candidate.Agent != cli || candidate.Repo != repo {
			continue
		}
		if !s.managedWorktree(candidate) {
			if legacyBinding != nil && s.validateManagedIsolation(candidate) != nil {
				legacyBinding = nil
			}
			continue
		}
		legacyBinding = nil
		if !candidate.Enabled {
			continue
		}
		if match != nil {
			return nil, errors.New("ambiguous managed repository binding; select a named worker")
		}
		match = candidate
	}
	if match != nil {
		return match, nil
	}
	if legacyBinding != nil {
		return legacyBinding, nil
	}
	return nil, errors.New("managed repository handoff requires an exact worker binding; select a named worker")
}

func (s *Server) currentPinnedWorker(workers []config.WorkerConfig, wk *config.WorkerConfig, cli string, inferredRepo bool) (*config.WorkerConfig, error) {
	if !s.managedWorktree(wk) {
		return nil, errors.New("managed worktree mode is no longer available")
	}
	var current *config.WorkerConfig
	if inferredRepo {
		var err error
		current, err = s.inferPinnedWorker(workers, cli, wk.Repo, nil)
		if err != nil {
			return nil, err
		}
	} else {
		current = workerConfigFrom(workers, workerBindingKey(wk))
	}
	if !s.managedWorktree(current) || !current.Enabled || current.Name != wk.Name || current.Agent != cli ||
		current.Agent != wk.Agent || current.Isolation != wk.Isolation || current.Repo != wk.Repo {
		return nil, errors.New("managed worktree worker binding is missing or changed")
	}
	return current, nil
}

// enqueueBackgroundDispatch checks the binding before creating a receipt
// and starts the run in a goroutine. Execution takes one of the bounded
// worker slots, so runs queue only when all slots are busy.
func (s *Server) enqueueBackgroundDispatch(convID int64, user string, args dispatchArgs, wk *config.WorkerConfig, cli string, settings config.AgentSettings, budget float64) (string, error) {
	args.pinned = nil
	if err := s.validateManagedIsolation(wk); err != nil {
		return "", err
	}
	if s.cfg != nil && s.cfg.Features.ManagedAgent && wk == nil && (args.RequiresRepo || args.Repo != "") {
		return "", errors.New("managed repository dispatch requires a bound worker")
	}
	if s.managedWorktree(wk) {
		orch := s.orchestrationSnapshot()
		bound, err := s.currentPinnedWorker(orch.Workers, wk, cli, args.inferredRepo)
		if err != nil {
			return "", err
		}
		if args.Agent != workerBindingKey(bound) && args.Agent != cli {
			return "", errors.New("managed dispatch agent does not match the worker binding")
		}
		snapshot := *bound
		wk = &snapshot
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		pin, err := workspace.ResolvePin(ctx, wk.Repo, orch.Repos, args.Repo)
		if err != nil {
			return "", err
		}
		args.pinned = &pin
	} else if err := validateDispatchRepo(args, wk); err != nil {
		return "", err
	}
	// Display name: the resolved named worker, not the raw agent id the brain
	// passed (often the CLI type "claude" — cards and chat summaries must show
	// which worker ran, e.g. "fusion-web-shell").
	workerName := args.Agent
	if wk != nil && wk.Name != "" {
		workerName = wk.Name
	}
	run := &bgRun{
		Worker:         workerName,
		Agent:          cli,
		Task:           args.Task,
		Repo:           args.Repo,
		RequiresRepo:   args.RequiresRepo,
		ConversationID: convID,
		User:           user,
		Status:         "queued",
		trace:          &runTrace{},
	}
	if err := s.persistRun(run); err != nil {
		return "", err
	}
	args.runRowID = run.DBID
	s.bg.enqueue(run)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("orchestrator: background run #%d panicked: %v", run.ID, p)
				s.bg.mu.Lock()
				run.Status, run.Err, run.FinishedAt = "error", fmt.Sprintf("internal panic: %v", p), time.Now()
				s.persistRun(run)
				s.bg.mu.Unlock()
			}
		}()
		// Bounded concurrency: acquire one of the worker slots, logging when
		// the dispatch has to wait so queuing stays visible in the log.
		select {
		case s.agentSema <- struct{}{}:
		default:
			log.Printf("orchestrator: all %d worker slots busy — background run #%d queued", cap(s.agentSema), run.ID)
			s.agentSema <- struct{}{}
		}
		defer func() { <-s.agentSema }()
		s.bg.mu.Lock()
		run.Status, run.StartedAt = "running", time.Now()
		s.persistRun(run)
		s.bg.mu.Unlock()

		// The brain turn's context dies with its SSE stream; background runs
		// must outlive it, capped at the same 30 minutes as foreground runs.
		ctx, cancel := context.WithTimeout(context.Background(), s.dispatchTimeout())
		defer cancel()
		// The run row carried zero cost and tokens forever: the accounting
		// only went to cost_log. Record it on the run as well so the card,
		// the receipt and the weekly report show what the run used.
		used := &dispatchUsage{}
		args.usage = used
		args.trace = run.trace
		// RFC-012 stage 1b (#176): the store bound this run to a work item on
		// insert — propagate it so the worker's LLM requests carry the parent
		// task identity (role=worker).
		var tc *traceContext
		if run.WorkItemID != "" {
			tc = &traceContext{WorkItem: run.WorkItemID, Attempt: run.Attempt, Role: "worker", WorkerName: run.Worker}
		}
		final, err := s.finishDispatch(ctx, convID, user, "dispatch", args, wk, cli, settings, budget, nil, tc)

		s.bg.mu.Lock()
		run.FinishedAt = time.Now()
		run.ElapsedS = int(run.FinishedAt.Sub(run.StartedAt).Seconds())
		run.CostUSD, run.TokensIn, run.TokensOut = used.CostUSD, used.TokensIn, used.TokensOut
		if b, ok := err.(*dispatchBlocked); ok {
			run.Status, run.Detail = b.Status, b.Reason
			// Keep what the worker produced before blocking (research,
			// findings): the receipt and the brain still get to see it.
			run.Result = b.Partial
		} else if err != nil {
			run.Status, run.Err = "error", err.Error()
		} else {
			run.Status = "done"
			run.Result = final
		}
		// A failure mid-chain is noise when a retry is already in flight; a
		// success retires every earlier failure of the same task.
		run.RetryInFlight = run.Status == "error" && s.bg.hasActiveSiblingLocked(run.ConversationID, run.Worker, run.ID)
		s.persistRun(run)
		var superseded []int64
		if run.Status == "done" {
			superseded = s.bg.supersedeLocked(run.ConversationID, run.Worker, run.ID)
		}
		s.bg.mu.Unlock()
		log.Printf("orchestrator: background run #%d worker=%s status=%s", run.ID, run.Worker, run.Status)
		for _, id := range superseded {
			if err := s.store.DismissDispatchRun(id); err != nil {
				log.Printf("dispatch: supersede DB dismiss run #%d: %v", id, err)
				continue
			}
			log.Printf("dispatch: run #%d superseded by successful run #%d", id, run.ID)
		}

		// Chain continuation: wake the brain so a multi-step plan keeps
		// moving without a human nudge between background runs. Detached —
		// the worker slot must free before the next turn starts.
		if !args.fromMCP {
			go s.maybeAutoContinue(run)
		}
	}()
	return fmt.Sprintf("dispatched as background run #%d (worker %s). It runs after any current agent subprocess and reports back into this conversation when finished; progress is visible in the dispatch panel and via dispatch_status.", run.ID, workerName), nil
}

func (s *Server) dispatchPromptSettings(wk *config.WorkerConfig) (memoryMode, caveman string) {
	s.orchestrationMu.RLock()
	defer s.orchestrationMu.RUnlock()
	return s.workerMemoryModeFor(wk), s.cavemanPrompt()
}

// dispatchTimeout returns the configured per-run cap for dispatched agent
// subprocesses (foreground and background). Default 48 hours — long coding
// tasks outlive the old 5-hour cap.
func (s *Server) dispatchTimeout() time.Duration {
	s.orchestrationMu.RLock()
	m := s.cfg.Orchestrator.DispatchTimeoutMinutes
	s.orchestrationMu.RUnlock()
	if m > 0 {
		return time.Duration(m) * time.Minute
	}
	return 48 * time.Hour
}

// managedAdmitWait is the pending-approval wait cap for managed runs
// (spec 5.3: approval timeout defaults to deny).
const managedAdmitWait = 60 * time.Second

// managedOptsFor builds the harness admission wiring for dispatched runs when
// features.managed_agent is on (v1.6 spec 5.3): every tool call of the
// claude-family subprocess passes the shared harness tool_admit gate via a
// generated PreToolUse hook. Off (default) = legacy unmanaged runs. A gating
// setup failure is an error, never a silent unmanaged downgrade.
func managedOptsFor(exe string, cfg *config.Config) (*agent.ManagedOpts, error) {
	if !cfg.Features.ManagedAgent {
		return nil, nil
	}
	if strings.TrimSpace(exe) == "" {
		return nil, fmt.Errorf("features.managed_agent is on but the console binary path cannot be resolved — refusing unmanaged dispatch")
	}
	socket := cfg.Harness.SocketPath
	return &agent.ManagedOpts{
		AdmitSocket:  socket,
		AdmitTimeout: managedAdmitWait,
		HookCommand:  fmt.Sprintf("%s tooladmit -socket %s -timeout %d", exe, socket, int(managedAdmitWait.Seconds())),
	}, nil
}

func (s *Server) managedOpts() (*agent.ManagedOpts, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve console binary: %w", err)
	}
	return managedOptsFor(exe, s.cfg)
}

// maybeAutoContinue is the post-run hook for background runs reporting into
// a conversation. v1.6: the private brain wake paths are gone — the run
// receipt (already persisted by the caller) is the last word, and the next
// orchestration step belongs to the cowork workflow, not the console.
func (s *Server) maybeAutoContinue(run *bgRun) {
	log.Printf("orchestrator: background run #%d reported conv=%d status=%s — receipt only, no brain wake", run.ID, run.ConversationID, run.Status)
}

// summarizeDispatch renders the completion message persisted into the chat.
func summarizeDispatch(run *bgRun) string {
	var b strings.Builder
	switch run.Status {
	case "done":
		fmt.Fprintf(&b, "> ✅ background run #%d finished — **%s** · %ds · $%.4f\n\n", run.ID, run.Worker, run.ElapsedS, run.CostUSD)
	case "blocked":
		fmt.Fprintf(&b, "> ⏸ background run #%d blocked — **%s**\n\n%s\n\n", run.ID, run.Worker, run.Detail)
	default:
		fmt.Fprintf(&b, "> ❌ background run #%d failed — **%s**\n\n", run.ID, run.Worker)
	}
	if run.Status == "error" && run.RetryInFlight {
		fmt.Fprintf(&b, "_a retry is still running for this worker — this failure is not final_\n\n")
	}
	fmt.Fprintf(&b, "**task:** %s\n\n", oneLine(run.Task, 200))
	if run.Err != "" {
		fmt.Fprintf(&b, "**error:** %s\n", oneLine(run.Err, 500))
	}
	if run.Result != "" {
		fmt.Fprintf(&b, "**result:**\n\n%s\n", truncateRunes(run.Result, 2000))
	}
	return b.String()
}

func oneLine(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	return truncateRunes(s, n)
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// finishDispatch carries a validated dispatch from workdir resolution through
// subprocess execution to cost/memory bookkeeping. Shared by the foreground
// planner path and background runs; send may be nil for background runs.
// tc, when non-nil, stamps the RFC-012 stage 1b attribution headers (#176)
// onto the worker's LLM requests. The named error drives worktree failure
// preservation (issue #45 F6c): a failed worktree run is kept in place with a
// .console-preserved marker, so the work is re-deliverable instead of lost.
func (s *Server) finishDispatch(ctx context.Context, convID int64, user string, callName string, args dispatchArgs, wk *config.WorkerConfig, cli string, settings config.AgentSettings, budget float64, send func(map[string]any), tc *traceContext) (result string, err error) {
	if err := s.validateManagedIsolation(wk); err != nil {
		return "", err
	}
	orch := s.orchestrationSnapshot()
	if args.pinned != nil {
		if _, err := s.currentPinnedWorker(orch.Workers, wk, cli, args.inferredRepo); err != nil {
			return "", err
		}
	} else if s.managedWorktree(wk) {
		return "", errors.New("managed worktree dispatch has no admitted revision")
	} else if err := validateDispatchRepo(args, wk); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for {
		active := s.dispatchInFlight.Load()
		if active >= maxConcurrentAgentRuns {
			return "", errors.New("dispatch capacity exhausted: retry when an active execution ends")
		}
		if s.dispatchInFlight.CompareAndSwap(active, active+1) {
			break
		}
	}
	releaseSlot := true
	defer func() {
		if releaseSlot {
			s.dispatchInFlight.Add(-1)
		}
	}()
	var workdir string
	if args.pinned != nil {
		workdir, err = args.pinned.Prepare(ctx, wk.Repo, orch.Repos, s.cfgDir, args.runRowID)
		if err != nil {
			return "", err
		}
		log.Printf("dispatch: managed workspace prepared and retained for run #%d", args.runRowID)
	} else {
		workdir = s.cfg.ResolveWorkDir(cli)
	}
	// Updating the brain checkout is unrelated to a pinned local dispatch.
	if url := strings.TrimSpace(orch.BrainRepo); args.pinned == nil && url != "" && isRepoURL(url) {
		_, warn, err := syncRepo(s.brainBaseDir(), "brain", url, orch.BrainRepoBranch)
		if err != nil {
			return "", fmt.Errorf("brain repo sync: %v", err)
		}
		if warn != "" && send != nil {
			send(map[string]any{"type": "tool", "tool": callName, "status": "progress",
				"detail": "brain repo sync warning: " + warn})
		}
	}
	if args.pinned == nil && wk != nil {
		switch wk.Isolation {
		case "github":
			// Sync the configured repository into the work dir, then run
			// inside it. Warnings (dirty tree, local commits) surface in
			// the chat tool feed without failing the dispatch.
			dir, warn, err := syncRepo(s.cfg.ResolveWorkerDir(*wk), "worker "+args.Agent, wk.Repo, wk.RepoBranch)
			if err != nil {
				if args.RequiresRepo {
					return "", repoBlocked(err.Error())
				}
				return "", err
			}
			workdir = dir
			if warn != "" && send != nil {
				send(map[string]any{"type": "tool", "tool": callName, "status": "progress",
					"detail": fmt.Sprintf("%s: repo sync warning: %s", args.Agent, warn)})
			}
		case "standalone":
			workdir = s.cfg.ResolveWorkerDir(*wk)
		default: // worktree (also the empty-isolation default)
			// A remote alias can match the binding, but worktrees must
			// still use the owner's configured local checkout.
			repo := strings.TrimSpace(wk.Repo)
			if repo == "" || (isRepoURL(repo) && filepath.IsAbs(args.Repo)) {
				repo = args.Repo
			}
			if strings.TrimSpace(repo) != "" {
				wt, createErr := s.createWorktree(repo, args.Agent)
				if createErr != nil {
					if args.RequiresRepo {
						return "", repoBlocked(createErr.Error())
					}
					return "", createErr
				}
				workdir = wt
				defer func() { s.preserveFailedWorktree(wt, err) }()
			} else if args.RequiresRepo {
				return "", repoBlocked("Worktree isolation requires a source repository")
			}
		}
	}
	if args.pinned == nil {
		if args.RequiresRepo {
			if err := requireGitWorkspace(ctx, workdir); err != nil {
				return "", err
			}
		}
		log.Printf("orchestrator: dispatch worker=%s agent=%s isolation=%s workdir=%s budget=%.2f user=%s",
			args.Agent, cli, isolationOf(wk), workdir, budget, user)
	}
	pEnv, forcedModel, providerNotice := s.providerEnv(cli, wk)
	// RFC-012 stage 1b (#176): stamp attribution headers only when the
	// traffic actually rides a forced provider (gateway / anthropic_compat) —
	// a CLI on its own login gains nothing from them. Unsupported CLI
	// families (codex/opencode) stay unattributed by design.
	if tc != nil && pEnv != nil {
		cmdBase := filepath.Base(agent.CommandFor(settings.Name, settings.Command))
		if hdrEnv := attributionEnv(cmdBase, tc); hdrEnv != nil {
			for k, v := range hdrEnv {
				pEnv[k] = v
			}
			log.Printf("orchestrator: attribution work_item=%s attempt=%d role=%s corr=%s cli=%s", tc.WorkItem, tc.Attempt, tc.Role, tc.correlationID(), cli)
		} else {
			log.Printf("orchestrator: attribution unavailable for cli=%s (no header env) — usage stays unattributed", cli)
		}
	}
	if providerNotice != "" && send != nil {
		send(map[string]any{"type": "tool", "tool": callName, "status": "progress",
			"detail": fmt.Sprintf("%s provider notice: %s", args.Agent, providerNotice)})
	}
	memoryMode, caveman := s.dispatchPromptSettings(wk)
	taskText := s.prefixWorkerTask(ctx, args.Agent, args.Task, memoryMode)
	if brief := s.workspaceBrief(args.Agent, wk, workdir, args.pinned != nil); brief != "" {
		taskText = brief + "\n" + taskText
	}
	adapter, ok := s.agents[cli]
	if !ok {
		return "", fmt.Errorf("unknown agent %q", cli)
	}
	opts := agent.RunOpts{
		Task: workerResultContract + "\n" + taskText, Workdir: workdir, Timeout: s.dispatchTimeout(),
		Model:           forcedModel,
		PermissionMode:  settings.PermissionMode,
		MaxBudgetUSD:    budget,
		MaxBudgetTokens: settings.MaxBudgetTokens,
		Command:         settings.Command,
		Env:             pEnv,
		PinnedWorkspace: args.pinned != nil,
	}
	// Fail visible (v1.6 spec 5.3): a managed-gating setup failure must never
	// silently downgrade the run to unmanaged.
	managed, err := s.managedOpts()
	if err != nil {
		return "", fmt.Errorf("managed gating unavailable: %w", err)
	}
	if args.pinned != nil && managed == nil {
		return "", errors.New("managed gating is no longer enabled for the pinned dispatch")
	}
	opts.Managed = managed
	// Caveman default (issue #30): claude-family CLIs get the activation
	// ruleset as an appended system prompt; other families ride the task.
	claudeFamily := agent.ProtocolFor(cli, settings.Protocol) == agent.ProtocolClaudeStreamJSON
	strictResult := cli == "fusion-code" && claudeFamily
	injectCaveman(caveman, claudeFamily, &opts.Task, &opts)
	if note := s.versionChangeNotice(args.Agent, agent.CommandFor(settings.Name, settings.Command)); note != "" && send != nil {
		send(map[string]any{"type": "tool", "tool": callName, "status": "progress", "detail": note})
	}
	var key string
	if args.runRowID != 0 {
		key = "dispatch:row:" + strconv.FormatInt(args.runRowID, 10)
	} else {
		key = "dispatch:ephemeral:" + newTurnID()
	}
	// From adapter invocation onward, an unknown outcome holds capacity.
	releaseSlot = false
	run, err := s.workerHost.Start(ctx, key, adapter, opts)
	if err != nil {
		releaseSlot = !errors.Is(err, worker.ErrNoEventStream)
		s.tagFailure(convID, user, args.Agent, "fc3_tool", "failed to start: "+err.Error())
		return "", fmt.Errorf("agent %s failed to start: %v", args.Agent, err)
	}
	finish := func() {
		run.Finish()
		s.dispatchInFlight.Add(-1)
	}
	// The live loop or the asynchronous drain owns the stream, never both.
	forwardedStop := false
	forwardStop := func(stop *agent.StopEvidence) {
		if stop != nil && !forwardedStop {
			forwardedStop = true
			s.reportDispatchStop(convID, stop)
		}
	}
	finishAsync := false
	defer func() {
		if finishAsync {
			// Return to the caller immediately, but retain capacity and the host
			// reservation until the worker's stream actually closes.
			run.Cancel()
			go func() {
				defer finish()
				for event := range run.Events {
					if event.Type == agent.EventStopEvidence {
						forwardStop(event.Stop)
					}
				}
			}()
			return
		}
		finish()
	}()
	// Live dashboard state: mark the worker busy and publish progress.
	s.runs.start(args.Agent, args.Task)
	defer s.runs.end(args.Agent)
	full, result := "", ""
	var verifiedResult bool
	// issue #100 N2 (Paseo terminal watermarks): a runaway agent stream must
	// not grow the console's copy without bound. 4MiB is the soft watermark
	// (log once), 8MiB the hard high-watermark — further text is dropped.
	// The provider transcript stays authoritative; this is only the console
	// projection.
	const streamSoftWatermark = 4 << 20
	const streamHighWatermark = 8 << 20
	softLogged := false
	capStream := func(s string) string {
		if len(full)+len(s) > streamSoftWatermark && !softLogged {
			softLogged = true
			log.Printf("orchestrator: agent=%s stream past 4MiB soft watermark (worker=%s)", cli, args.Agent)
		}
		if len(full) >= streamHighWatermark {
			return ""
		}
		if len(full)+len(s) > streamHighWatermark {
			s = s[:max(0, streamHighWatermark-len(full))] + "\n\n[stream truncated at 8MiB high watermark]"
		}
		return s
	}
	var usage agent.Event
	if args.usage != nil {
		defer func() {
			*args.usage = dispatchUsage{CostUSD: usage.CostUSD, TokensIn: usage.TokensIn, TokensOut: usage.TokensOut}
		}()
	}
	// Live progress: forward the agent's own tool activity plus a periodic
	// heartbeat, so the chat shows the worker is actually running.
	start := time.Now()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	running := true
	for running {
		select {
		case ev, ok := <-run.Events:
			if !ok {
				running = false
				break
			}
			switch ev.Type {
			case agent.EventText:
				full += capStream(ev.Text)
			case agent.EventToolFail:
				args.trace.fail()
			case agent.EventTool:
				args.trace.add(ev.ToolName, ev.ToolDetail)
				s.runs.progress(args.Agent, ev.ToolDetail)
				if send != nil {
					send(map[string]any{"type": "tool", "tool": callName, "status": "progress",
						"detail": fmt.Sprintf("%s: %s", args.Agent, ev.ToolDetail)})
				}
			case agent.EventResult:
				if strictResult {
					// The adapter bounds and verifies this result independently
					// of the partial text already accumulated for display.
					verifiedResult = true
					result = ev.Text
				} else {
					result = capStream(ev.Text)
				}
			case agent.EventUsage:
				usage = ev
			case agent.EventStopEvidence:
				forwardStop(ev.Stop)
			case agent.EventNotice:
				// Non-fatal visibility signal (drift/version hints): pass
				// through to the chat stream without failing the dispatch.
				if send != nil {
					send(map[string]any{"type": "tool", "tool": callName, "status": "progress",
						"detail": fmt.Sprintf("%s notice: %s", args.Agent, ev.Text)})
				}
			case agent.EventError:
				s.tagFailure(convID, user, args.Agent, "fc3_tool", "agent error: "+ev.Text)
				finishAsync = true
				return "", fmt.Errorf("agent %s error: %s", args.Agent, ev.Text)
			}
		case <-heartbeat.C:
			s.runs.progress(args.Agent, fmt.Sprintf("running (%ds elapsed)", int(time.Since(start).Seconds())))
			if send != nil {
				send(map[string]any{"type": "tool", "tool": callName, "status": "progress",
					"detail": fmt.Sprintf("%s still running (%ds elapsed)", args.Agent, int(time.Since(start).Seconds()))})
			}
		case <-ctx.Done():
			finishAsync = true
			return "", fmt.Errorf("agent %s canceled: %v", args.Agent, ctx.Err())
		}
	}
	final := result
	if !verifiedResult && final == "" {
		final = full
	}
	// v1.6: cost accounting owned by harness via gateway post_llm — no console-side LogCost.
	log.Printf("orchestrator: agent=%s finished cost=%.4f tokens_in=%d tokens_out=%d", args.Agent, usage.CostUSD, usage.TokensIn, usage.TokensOut)
	missingResult := &dispatchBlocked{Status: "blocked", Reason: "Worker exited without a result. Check the workspace and run details before retrying."}
	if verifiedResult && strings.TrimSpace(final) == "" {
		return "", missingResult
	}
	if b := blockedResult(final); b != nil {
		b.Partial = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(full), strings.TrimSpace(final)))
		return "", b
	}
	// Publish audit: a worker that only fixed things locally must not read as
	// "solved". Prepend the note so it survives result truncation in the
	// dispatch summary (2000 runes) and the auto-continue wake message (1200).
	if args.pinned != nil {
		if strings.TrimSpace(final) != "" {
			final = "[dispatch audit] Publication is not verified by the retained managed checkout.\n\n" + final
		}
	} else if note := auditPublishState(workdir); note != "" {
		log.Printf("orchestrator: publish audit worker=%s workdir=%s: local-only work detected", args.Agent, workdir)
		final = note + "\n\n" + final
	}
	if memoryMode == "fusion-memory" && final != "" {
		s.commitWorkerMemory(ctx, args.Agent, args.Task, final)
	}
	if strings.TrimSpace(final) == "" {
		return "", missingResult
	}
	return final, nil
}

func (s *Server) reportDispatchStop(convID int64, stop *agent.StopEvidence) {
	log.Printf("orchestrator: stop evidence conv=%d request=%q@%s receipt=%q terminal=%q final_cost=%.4f",
		convID, stop.Request.Reason, stop.Request.RequestedAt.Format(time.RFC3339), stop.Receipt, stop.Terminal, stop.FinalCost)
	if s.harness == nil {
		log.Printf("orchestrator: stop evidence not forwarded conv=%d: harness unavailable", convID)
		return
	}
	// A canceled worker must still be able to report how the stop completed.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rep, err := s.harness.ReportStopEvidence(ctx, harness.StopEvidenceReport{
		Reason:      stop.Request.Reason,
		Receipt:     stop.Receipt,
		Terminal:    stop.Terminal,
		FinalCost:   stop.FinalCost,
		SessionID:   strconv.FormatInt(convID, 10),
		RequestedAt: stop.Request.RequestedAt,
	})
	if err != nil {
		log.Printf("orchestrator: stop evidence forward failed conv=%d error_type=%T", convID, err)
	} else if !rep.Emitted {
		log.Printf("orchestrator: harness did not journal stop evidence conv=%d", convID)
	}
}

// handleDispatches lists background dispatch runs, newest first. Optional
// ?conversation_id=<id> scopes the list to one conversation.
func (s *Server) handleDispatches(w http.ResponseWriter, r *http.Request) {
	convID := int64(0)
	if v := r.URL.Query().Get("conversation_id"); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &convID); err != nil {
			convID = 0
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dispatches":     s.bg.list(convID),
		"unread_by_conv": s.bg.unreadCounts(),
	})
}

// handleDispatchBill serves the task-efficiency bill of one work item
// (GET /api/dispatches/bill?id=WI-<n>, issue #163). Read leg only: it
// aggregates dispatch_runs rows — never cost_log — so a run's own accounting
// is never double counted against the chat cost ledger.
func (s *Server) handleDispatchBill(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "store unavailable"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !strings.HasPrefix(id, "WI-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid work item id"})
		return
	}
	rows, err := s.store.ListDispatchRunsByWorkItem(id)
	if err != nil {
		serverError(w, err, http.StatusInternalServerError)
		return
	}
	if len(rows) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown work item"})
		return
	}
	attempts := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		attempts = append(attempts, map[string]any{
			"id": row.ID, "attempt": row.Attempt, "status": row.Status,
			"started_at": row.StartedAt, "finished_at": row.FinishedAt,
			"elapsed_s": row.ElapsedS, "cost_usd": row.CostUSD,
			"tokens_in": row.TokensIn, "tokens_out": row.TokensOut,
			"error": row.Error, "result": oneLine(row.Result, 500),
		})
	}
	first := rows[0]
	totals, err := s.store.ConversationDispatchTotals(first.ConvID)
	if err != nil {
		log.Printf("dispatch: bill %s conversation totals: %v", id, err)
	}
	// RFC-012 stage 1b (#176): resolved counts at most once — the parent
	// task resolves when its first attempt finished done; later reworks do
	// not resolve it again. Gateway usage (unique-request sum) is read-leg
	// best effort: unavailable leaves the console numbers standing alone.
	resolved := 0
	maxAttempt := 0
	for _, row := range rows {
		if row.Status == "done" {
			resolved = 1
		}
		if row.Attempt > maxAttempt {
			maxAttempt = row.Attempt
		}
	}
	gateway := s.gatewayBillUsageFor(r, id, maxAttempt)
	writeJSON(w, http.StatusOK, map[string]any{
		"work_item_id":    id,
		"task":            first.Task,
		"worker":          first.Worker,
		"agent":           first.Agent,
		"user":            first.User,
		"conversation_id": first.ConvID,
		"attempts":        attempts,
		"resolved":        resolved,
		"gateway":         gateway,
		"stage": map[string]any{
			"runs": totals.Runs, "tokens": totals.Tokens, "cost_usd": totals.CostUSD,
		},
	})
}

// handleDispatchAck marks every finished run of one conversation as seen
// (called when the user opens that conversation).
func (s *Server) handleDispatchAck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConversationID int64 `json:"conversation_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ConversationID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	s.bg.mu.Lock()
	defer s.bg.mu.Unlock()
	if err := s.store.AckDispatchRuns(req.ConversationID); err != nil {
		serverError(w, err, http.StatusInternalServerError)
		return
	}
	s.bg.ackLocked(req.ConversationID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleDispatchDismiss takes one finished run off the task rail
// (POST /api/dispatches/{id}/dismiss). The stored row is kept for reports.
func (s *Server) handleDispatchDismiss(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid run id"})
		return
	}
	s.bg.dismiss(id)
	if err := s.store.DismissDispatchRun(id); err != nil {
		log.Printf("dispatch: dismiss run #%d: %v", id, err)
	}
	log.Printf("dispatch: run #%d dismissed", id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleDispatchClear takes every finished run off the task rail
// (POST /api/dispatches/clear). The stored rows are kept for reports.
func (s *Server) handleDispatchClear(w http.ResponseWriter, r *http.Request) {
	s.bg.mu.Lock()
	defer s.bg.mu.Unlock()
	if err := s.store.ClearFinishedDispatchRuns(); err != nil {
		serverError(w, err, http.StatusInternalServerError)
		return
	}
	s.bg.clearFinishedLocked()
	log.Printf("dispatch: finished runs cleared")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
