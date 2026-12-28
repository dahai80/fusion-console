package server

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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

// StartBusinessAwardWatcher runs the periodic business ring loop for the life
// of the process. Every tick dispatches the factory_ring workflow on the
// cowork web plane (operator decision 2026-12-26: email-only intake via the
// factory-ai email poller; the legacy in-process scout/award/auto-reject
// loop is retired in the same change).
func (s *Server) StartBusinessAwardWatcher() {
	interval := s.businessAwardCheckInterval()
	log.Printf("server: business award watcher started interval=%s", interval)
	go func() {
		s.businessWatcherPass()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			s.businessWatcherPass()
		}
	}()
}

// businessWatcherPass is one ring tick: dispatch the configured cowork
// factory_ring workflow and record the run. Explicit-only configuration:
// the flag without a workflow id is a configuration error, fail visible
// (skip the pass), never a silent fallback.
func (s *Server) businessWatcherPass() {
	// Platform leads first: merge factory-ai platform-source leads into the
	// evidence file so the budget pass and the workbench see them too. A
	// daemon outage only skips this merge — never the budget pass.
	if n, err := s.businessPlatformMergePass(); err != nil {
		log.Printf("server: business platform merge skipped: %v", err)
	} else if n > 0 {
		log.Printf("server: business platform merge added %d lead(s)", n)
	}
	// Operator budget rule next: purely local, no network needed, so a
	// daemon outage never delays low-budget lead retirement.
	if n := s.businessBudgetRejectPass(); n > 0 {
		log.Printf("server: business budget pass retired %d lead(s)", n)
	}
	if s.cfg != nil && s.cfg.Features.BusinessCoworkDispatch {
		workflowID := strings.TrimSpace(s.cfg.Cowork.BusinessWorkflowID)
		if workflowID == "" {
			log.Printf("server: business cowork dispatch enabled but cowork.business_workflow_id is empty; watcher pass skipped (config error)")
			return
		}
		res, err := s.cowork.dispatch(workflowID, map[string]any{"project_ref": businessTenant(s.cfg)}, nil)
		if err != nil {
			log.Printf("server: business cowork dispatch of workflow=%s failed: %v", workflowID, err)
			s.recordBusinessRingDispatchError(err.Error())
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
		// Fail visible: observe the run outcome instead of leaving failures
		// buried in cowork logs (2026-12-28: 22 consecutive failed runs).
		// Inline on the watcher goroutine: bounded by the poll timeout, and
		// the next tick is hours away.
		s.watchBusinessRingOutcome(res.JobID)
		return
	}
	log.Printf("server: business cowork dispatch disabled; watcher pass skipped (legacy loop retired 2026-12-26)")
}
