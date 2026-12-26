package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
)

// businessAwardCheckInterval returns the background award-poll interval.
// Default 120 minutes (operator decision 2026-12-23): Freelancer awards
// resolve on the scale of hours-to-days, so a two-hour read-only poll is
// responsive enough without hammering the API. Env override for tests and
// tuning, floored at 5 minutes.
func (s *Server) businessAwardCheckInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv("FUSION_CONSOLE_BUSINESS_AWARD_INTERVAL_MINUTES"))
	if raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n < 5 {
				n = 5
			}
			return time.Duration(n) * time.Minute
		}
	}
	return 120 * time.Minute
}

// StartBusinessAwardWatcher runs the periodic lead-sourcing + award poll +
// low-fit cleanup loop for the life of the process. Every tick: fetch fresh
// leads from the Freelancer API and the match email box (scout tick),
// auto-reject leads whose analysis fit score is below 4 (operator rule
// 2026-12-23), then poll every bid_submitted bid; an awarded bid advances
// the stage, notifies ntfy and auto-starts one builder run (operator
// decision 2026-12-23).
func (s *Server) StartBusinessAwardWatcher() {
	interval := s.businessAwardCheckInterval()
	log.Printf("server: business award watcher started interval=%s", interval)
	// Run one full pass immediately at startup so stale-queue cleanup
	// (excluded currencies, low fit) does not wait for the first tick.
	go func() {
		s.businessWatcherPass()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			s.businessWatcherPass()
		}
	}()
}

// businessWatcherPass is one full sweep: scout new leads, auto-reject
// excluded-currency and low-fit leads, check bid awards, refresh calibration
// and write the daily report.
func (s *Server) businessWatcherPass() {
	// Settlement P7 orchestration cutover: when the business cowork flag is
	// on, the ring (scout/award/watch) belongs to a cowork factory_ring
	// dispatch on the web plane — the legacy Go pass below never runs.
	// Explicit-only: enabling the flag without a real workflow id is a
	// configuration error, fail visible (skip the pass), never a silent
	// legacy fallback.
	if s.cfg != nil && s.cfg.Features.BusinessCoworkDispatch {
		workflowID := strings.TrimSpace(s.cfg.Cowork.BusinessWorkflowID)
		if workflowID == "" {
			log.Printf("server: business cowork dispatch enabled but cowork.business_workflow_id is empty; watcher pass skipped (config error)")
			return
		}
		res, err := s.cowork.dispatch(workflowID, map[string]any{"project_ref": businessTenant(s.cfg)}, nil)
		if err != nil {
			log.Printf("server: business cowork dispatch of workflow=%s failed: %v", workflowID, err)
			return
		}
		dir := filepath.Join(s.cfg.Server.DataDir, "business-team", "cowork_runs")
		if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
			log.Printf("server: business cowork run record dir create failed: %v", mkErr)
		} else if raw, jErr := json.Marshal(res); jErr != nil {
			log.Printf("server: business cowork run record marshal failed: %v", jErr)
		} else if wErr := os.WriteFile(filepath.Join(dir, res.JobID+".json"), raw, 0o600); wErr != nil {
			log.Printf("server: business cowork run record write failed: %v", wErr)
		}
		log.Printf("server: business ring dispatched to cowork workflow=%s job=%s state=%s", workflowID, res.JobID, res.RunState)
		return
	}
	sctx, scancel := context.WithTimeout(context.Background(), 15*time.Minute)
	s.businessScoutTick(sctx)
	scancel()
	s.pilotJournalAcquisitionTick()
	currencyRejected := s.autoRejectExcludedCurrencyLeads()
	if len(currencyRejected) > 0 {
		log.Printf("server: business auto-rejected %d excluded-currency leads: %s", len(currencyRejected), strings.Join(currencyRejected, ","))
	}
	rejected := s.autoRejectLowFitLeads()
	if len(rejected) > 0 {
		log.Printf("server: business auto-rejected %d low-fit leads: %s", len(rejected), strings.Join(rejected, ","))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	outcomes := s.businessAwardTick(ctx)
	cancel()
	for _, o := range outcomes {
		log.Printf("server: business award tick canonical=%s awarded=%v detail=%s", o.CanonicalID, o.Awarded, o.Detail)
	}
	if err := s.writeDailyBusinessReportFor(time.Now().UTC().Format("2006-01-02")); err != nil {
		log.Printf("server: business daily report failed: %v", err)
	}
}

// autoRejectLowFitLeads moves every analyzed lead whose fit_score is below 4
// into the rejected stage with a tombstone, so the workbench queues stay
// clean without manual sweeps. Returns the canonical ids it rejected.
func (s *Server) autoRejectLowFitLeads() []string {
	dir := filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var rejected []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var doc struct {
			CanonicalID string  `json:"canonical_id"`
			FitScore    float64 `json:"fit_score"`
		}
		if err := json.Unmarshal(data, &doc); err != nil || doc.CanonicalID == "" {
			continue
		}
		if doc.FitScore >= 4 {
			continue
		}
		id := doc.CanonicalID
		mu := s.businessLeadLock(id)
		mu.Lock()
		stage, stageErr := s.businessLeadStageFor(id)
		if stageErr != nil || (stage != "scouted" && stage != "analyzed" && stage != "quote_drafted") {
			mu.Unlock()
			continue
		}
		version, err := archiveBusinessArtifacts(s.cfg.Server.DataDir, id)
		if err == nil && version == "" {
			version = "v001"
		}
		if err == nil {
			err = writeBusinessRejectTombstone(s.cfg.Server.DataDir, id, "system", "auto-rejected: fit score below 4", stage, version)
		}
		if err == nil {
			if pdir, found := findBusinessProjectDir(s.cfg.Server.DataDir, id); found {
				err = s.setBusinessProjectStage(id, pdir, "rejected")
			}
		}
		mu.Unlock()
		if err != nil {
			log.Printf("server: business auto-reject failed canonical=%s err=%v", id, err)
			continue
		}
		log.Printf("server: business auto-rejected low-fit lead canonical=%s score=%.1f", id, doc.FitScore)
		rejected = append(rejected, id)
	}
	return rejected
}

// awardTickOutcome is one bid_submitted lead processed by the tick.
type awardTickOutcome struct {
	CanonicalID string
	Awarded     bool
	Detail      string
}

// businessAwardTick polls every bid_submitted project once. Read-only for
// active bids; an awarded bid flips the stage, notifies ntfy and auto-starts
// a builder run. Transport errors skip the lead and are logged (the next
// tick retries); they never block the other leads.
func (s *Server) businessAwardTick(ctx context.Context) []awardTickOutcome {
	var outcomes []awardTickOutcome
	for _, id := range s.businessLeadIDsAtStage("bid_submitted") {
		// Serialize award verification + stage advance + auto-Builder under
		// the account lock so they cannot interleave with bid submission,
		// delivery notification, or another account-level mutation.
		lease, accountUnlock, lockErr := s.acquireBusinessAccountLockWithLease("freelancer:authenticated-user")
		if lockErr != nil {
			log.Printf("server: business award tick skipped canonical=%s err=%v", id, lockErr)
			continue
		}
		mu := s.businessLeadLock(id)
		mu.Lock()
		outcome := s.checkAwardedLocked(ctx, id)
		mu.Unlock()
		if outcome == nil {
			accountUnlock()
			continue
		}
		outcomes = append(outcomes, *outcome)
		if outcome.Awarded {
			s.notifyBusiness("award_detected", "Award detected", id+" — bid awarded, auto-starting builder")
			// Synchronous on purpose: the tick loop is a background goroutine,
			// so holding it for one builder run (capped by
			// businessBuilderTimeout) is fine and keeps ordering/observability
			// simple. The next tick simply starts later.
			builderCtx, builderCancel := context.WithTimeout(context.Background(), s.businessBuilderTimeout())
			res := s.runBusinessBuilderWithLease(builderCtx, id, lease)
			builderCancel()
			if res.Err != nil {
				log.Printf("server: business auto builder failed canonical=%s err=%v", id, res.Err)
				s.notifyBusiness("builder_autostart_failed", "Builder auto-start failed", id+" — "+res.Err.Error())
			} else {
				log.Printf("server: business auto builder finished canonical=%s status=%s stage=%s", id, res.Outcome.Status, res.Outcome.Stage)
				s.notifyBusiness("builder_finished", "Builder run finished", id+" — status "+res.Outcome.Status)
			}
			if err := writeBusinessCalibration(s.cfg.Server.DataDir); err != nil {
				log.Printf("server: business calibration refresh failed err=%v", err)
			}
		}
		accountUnlock()
	}
	return outcomes
}

// checkAwardedLocked polls one bid's live status; caller holds the lead
// lock. Returns nil when the poll failed (logged) or the receipt is missing.
func (s *Server) checkAwardedLocked(ctx context.Context, canonicalID string) *awardTickOutcome {
	receipt := readBusinessBidReceipt(s.cfg.Server.DataDir, canonicalID)
	if receipt == nil || receipt.BidID <= 0 {
		log.Printf("server: business award tick skipped canonical=%s: receipt missing", canonicalID)
		return nil
	}
	client, err := newFreelancerClient(s)
	if err != nil {
		log.Printf("server: business award tick skipped canonical=%s err=%v", canonicalID, err)
		return nil
	}
	live, err := client.BidStatus(ctx, receipt.BidID)
	if err != nil {
		log.Printf("server: business award poll failed canonical=%s err=%v", canonicalID, err)
		return nil
	}
	if live.Status != "awarded" {
		return &awardTickOutcome{CanonicalID: canonicalID, Awarded: false, Detail: live.Status}
	}
	title := s.businessLeadTitle(canonicalID)
	dir, err := s.ensureBusinessProject(canonicalID, title, "bid_submitted")
	if err != nil {
		log.Printf("server: business award tick stage advance failed canonical=%s err=%v", canonicalID, err)
		return nil
	}
	if err := osWriteBusinessFile(dir, "award", "api_receipt.json", live); err != nil {
		log.Printf("server: business award evidence write failed canonical=%s err=%v", canonicalID, err)
	}
	if err := s.setBusinessProjectStage(canonicalID, dir, "awarded"); err != nil {
		log.Printf("server: business award stage write failed canonical=%s err=%v", canonicalID, err)
		return nil
	}
	if err := s.appendBusinessEvent(dir, "award_detected", map[string]any{
		"canonical_id": canonicalID,
		"bid_id":       receipt.BidID,
		"source":       "background_tick",
	}); err != nil {
		log.Printf("server: business award event failed canonical=%s err=%v", canonicalID, err)
	}
	return &awardTickOutcome{CanonicalID: canonicalID, Awarded: true, Detail: live.Status}
}

// businessLeadIDsAtStage lists canonical ids whose project record sits at the
// given stage. Unknown projects are ignored.
func (s *Server) businessLeadIDsAtStage(stage string) []string {
	root := projectRoot(s.cfg.Server.DataDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var ids []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "freelancer_") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, entry.Name(), "project.json"))
		if err != nil {
			continue
		}
		var st struct {
			CanonicalID string `json:"canonical_id"`
			Stage       string `json:"stage"`
		}
		if err := json.Unmarshal(data, &st); err != nil || st.CanonicalID == "" {
			continue
		}
		if st.Stage == stage {
			ids = append(ids, st.CanonicalID)
		}
	}
	return ids
}

// builderRunResult bundles the synchronous builder outcome for callers that
// do not write HTTP responses (the auto-start goroutine).
type builderRunResult struct {
	Outcome builderRunOutcome
	Err     error
}

// runBusinessBuilder executes one builder run for an awarded project outside
// the HTTP layer. It holds account serialization through version selection and
// adapter execution; the lead lock follows the account lock.
func (s *Server) runBusinessBuilder(ctx context.Context, canonicalID string) builderRunResult {
	lease, accountUnlock, err := s.acquireBusinessAccountLockWithLease("freelancer:authenticated-user")
	if err != nil {
		return builderRunResult{Err: err}
	}
	defer accountUnlock()
	return s.runBusinessBuilderWithLease(ctx, canonicalID, lease)
}

// runBusinessBuilderWithLease runs the builder using an already-validated
// ownership lease. It must NOT re-acquire the ownership/account file lock:
// the watcher calls it while already holding the account lock, and a nested
// same-process flock on the same sidecar deadlocks. The supplied lease is the
// snapshot rechecked immediately before adapter execution.
func (s *Server) runBusinessBuilderWithLease(ctx context.Context, canonicalID string, lease BusinessLease) builderRunResult {
	mu := s.businessLeadLock(canonicalID)
	mu.Lock()
	defer mu.Unlock()

	stage, err := s.businessLeadStageFor(canonicalID)
	if err != nil {
		return builderRunResult{Err: err}
	}
	if stage != "awarded" && stage != "building" && stage != "builder_done" {
		return builderRunResult{Err: fmt.Errorf("builder run requires awarded/building/builder_done, current stage: %s", stage)}
	}
	title := s.businessLeadTitle(canonicalID)
	dir, err := s.ensureBusinessProject(canonicalID, title, stage)
	if err != nil {
		return builderRunResult{Err: err}
	}
	version := nextBusinessVersion(dir, "builder")
	vdir := filepath.Join(dir, "builder", version)
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		return builderRunResult{Err: fmt.Errorf("create builder version dir: %w", err)}
	}
	adapter, err := builderAdapterFor(s)
	if err != nil {
		return builderRunResult{Err: err}
	}
	if err := s.setBusinessProjectStage(canonicalID, dir, "building"); err != nil {
		return builderRunResult{Err: err}
	}
	opts := agent.RunOpts{
		Task:         s.builderTaskText(canonicalID),
		Workdir:      vdir,
		Timeout:      s.businessBuilderTimeout(),
		Env:          s.builderProviderEnv(),
		MaxBudgetUSD: s.agentSettings("fusion-code").MaxBudgetUSD,
	}
	outcome := s.runBuilderAdapter(ctx, adapter, opts, vdir, canonicalID, version, dir, lease)
	return builderRunResult{Outcome: outcome}
}

var _ = io.Discard

// businessScoutTick is the proactive lead-sourcing step of the watcher:
// run the scout script once (Freelancer API search plus the matching email
// box) and hand every scouted lead that has no analysis yet to the analyst,
// so the pipeline keeps moving without manual nudging. Human gates stay
// untouched: quoting still requires an explicit operator approval.
func (s *Server) businessScoutTick(ctx context.Context) {
	scriptDir := locateBusinessScriptDir()
	if scriptDir == "" {
		log.Printf("server: business scout tick skipped, business scripts not found")
		return
	}
	runner := s.scoutScriptRunner
	if runner == nil {
		runner = s.runBusinessScript
	}
	stdout, stderr, err := runner(ctx, filepath.Join(scriptDir, "freelancer_scout.py"), "--email")
	if err != nil {
		log.Printf("server: business scout run failed err=%v stderr=%s", err, strings.TrimSpace(stderr))
		return
	}
	canonicalTotal, countErr := businessScoutCanonicalTotal(filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl"))
	if countErr != nil {
		log.Printf("server: business scout evidence unreadable err=%v", countErr)
		return
	}
	summary, summaryErr := aggregateScoutSummary([]byte(strings.TrimSpace(stdout)), canonicalTotal)
	if summaryErr != nil {
		log.Printf("server: business scout summary unreadable err=%v", summaryErr)
		return
	}
	log.Printf("server: business scout tick collected=%d new=%d total=%d", summary.Collected, summary.New, summary.Total)

	ids := s.businessScoutedNeedingAnalysis()
	if len(ids) == 0 {
		return
	}
	analysisRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis")
	args := []string{filepath.Join(scriptDir, "freelancer_analyst.py"), "--data-root", analysisRoot}
	for _, id := range ids {
		args = append(args, "--lead-id", id)
	}
	actx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	aout, aerr, aerrRun := runner(actx, args[0], args[1:]...)
	if aerrRun != nil {
		log.Printf("server: business auto-analyst failed leads=%d err=%v stderr=%s", len(ids), aerrRun, strings.TrimSpace(aerr))
		return
	}
	var parsed struct {
		Written []struct {
			CanonicalID string `json:"canonical_id"`
			FitTier     string `json:"fit_tier"`
		} `json:"written"`
		Missing []string `json:"missing"`
	}
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(aout)), &parsed); jsonErr != nil {
		log.Printf("server: business auto-analyst stdout unreadable: %v", jsonErr)
		return
	}
	tiers := make([]string, 0, len(parsed.Written))
	for _, row := range parsed.Written {
		tiers = append(tiers, row.CanonicalID+"="+row.FitTier)
	}
	log.Printf("server: business auto-analyst analyzed=%d missing=%d tiers=%s", len(parsed.Written), len(parsed.Missing), strings.Join(tiers, ","))
	if len(parsed.Written) > 0 {
		s.notifyBusiness("scout_new_leads", "New leads analyzed", fmt.Sprintf("%d new lead(s) analyzed: %s", len(parsed.Written), strings.Join(tiers, ", ")))
	}
}

// businessScoutedNeedingAnalysis lists canonical ids present in scout
// evidence whose stage is still scouted (not rejected, not analyzed).
func (s *Server) businessScoutedNeedingAnalysis() []string {
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		cid, _ := record["canonical_id"].(string)
		if cid == "" || seen[cid] {
			continue
		}
		seen[cid] = true
		stage, stageErr := s.businessLeadStageFor(cid)
		if stageErr != nil || stage != "scouted" {
			continue
		}
		analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, cid)
		if _, statErr := os.Stat(analysisPath); statErr == nil {
			continue
		}
		ids = append(ids, cid)
	}
	return ids
}

// businessExcludedCurrencies lists quote currencies never bid on (operator
// rule 2026-12-23: no INR-quoted projects).
var businessExcludedCurrencies = map[string]bool{"INR": true}

// autoRejectExcludedCurrencyLeads rejects every still-open lead whose scouted
// payload quotes in an excluded currency (e.g. INR), so they leave the
// workbench queue without a manual sweep. Leads that already have a drafted
// quote or a submitted bid stay untouched — a human already invested in them.
// Returns the canonical ids it rejected.
func (s *Server) autoRejectExcludedCurrencyLeads() []string {
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var rejected []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record struct {
			CanonicalID string `json:"canonical_id"`
			Sources     map[string][]struct {
				Currency struct {
					Code string `json:"code"`
				} `json:"currency"`
			} `json:"sources"`
		}
		if json.Unmarshal([]byte(line), &record) != nil || record.CanonicalID == "" {
			continue
		}
		code := ""
		for _, rows := range record.Sources {
			for _, row := range rows {
				if row.Currency.Code != "" {
					code = row.Currency.Code
				}
			}
		}
		if !businessExcludedCurrencies[code] {
			continue
		}
		id := record.CanonicalID
		mu := s.businessLeadLock(id)
		mu.Lock()
		stage, stageErr := s.businessLeadStageFor(id)
		if stageErr != nil || (stage != "scouted" && stage != "analyzed") {
			mu.Unlock()
			continue
		}
		err := s.autoRejectBusinessLead(id, "system", "auto-rejected: quoted in excluded currency "+code)
		mu.Unlock()
		if err != nil {
			log.Printf("server: business currency auto-reject failed canonical=%s err=%v", id, err)
			continue
		}
		rejected = append(rejected, id)
	}
	return rejected
}
