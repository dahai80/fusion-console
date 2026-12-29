package server

import (
	"log"
	"os"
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

// StartBusinessAwardWatcher runs the periodic business watcher for the life
// of the process (operator budget sweep; ring scheduling belongs to the
// cowork lead_trigger since the 2026-12-30 duplicate-scheduler retirement).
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

// businessWatcherPass is one watcher tick. The console no longer dispatches
// the cowork factory_ring (2026-12-30 duplicate-scheduler retirement): the
// cowork lead_trigger scheduler is the only ring loop. What remains here is
// the operator budget sweep — purely local, no network needed.
func (s *Server) businessWatcherPass() {
	if n := s.businessBudgetRejectPass(); n > 0 {
		log.Printf("server: business budget pass retired %d lead(s)", n)
	}
}
