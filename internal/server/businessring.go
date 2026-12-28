package server

import (
	"context"
	"log"
	"time"
)

// The business ring (factory_ring on the cowork web plane) used to fail for
// days with 22 consecutive errors visible only in cowork logs while the
// workbench showed a quiet pipeline. This tracker records the watcher's
// observed run outcomes so the workbench can fail visible.

const businessRingFailureThreshold = 2

// Poll timing for the post-dispatch outcome check. Package vars so tests can
// shrink them; production waits up to 90s for a terminal status before
// giving up on this pass (the run keeps going either way — the next pass
// records its own outcome).
var (
	businessRingPollInterval = 5 * time.Second
	businessRingPollTimeout  = 90 * time.Second
)

// businessRingHealth is the workbench-visible state of the factory_ring loop.
type businessRingHealth struct {
	State               string `json:"state"` // "ok" | "failing"
	ConsecutiveFailures int    `json:"consecutive_failures"`
	LastStatus          string `json:"last_status"` // mapped upstream run state, "" on dispatch errors
	LastRunID           string `json:"last_run_id"`
	LastError           string `json:"last_error,omitempty"`
	CheckedAt           string `json:"checked_at"`
}

// businessRingHealthCopy returns the current snapshot (nil = never checked).
func (s *Server) businessRingHealth() *businessRingHealth {
	s.businessRingMu.Lock()
	defer s.businessRingMu.Unlock()
	if s.businessRingState == nil {
		return nil
	}
	snapshot := *s.businessRingState
	return &snapshot
}

// recordBusinessRingDispatchError folds a dispatch transport failure (the
// watcher never reached the cowork plane, e.g. the 2026-12-28 401) into the
// tracker: same accounting as a failed run.
func (s *Server) recordBusinessRingDispatchError(errText string) {
	s.businessRingMu.Lock()
	defer s.businessRingMu.Unlock()
	h := &businessRingHealth{CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	if current := s.businessRingState; current != nil {
		h.ConsecutiveFailures = current.ConsecutiveFailures + 1
	} else {
		h.ConsecutiveFailures = 1
	}
	if h.ConsecutiveFailures >= businessRingFailureThreshold {
		h.State = "failing"
	} else {
		h.State = "ok"
	}
	h.LastError = errText
	s.businessRingState = h
	log.Printf("server: business ring dispatch failed (consecutive=%d): %s", h.ConsecutiveFailures, errText)
}

// recordBusinessRingRunOutcome folds one observed run state into the
// tracker. Terminal healthy states (SUCCEEDED, and WAITING_HUMAN_APPROVAL —
// the G1 gate waiting on a human is the loop progressing as designed) reset
// the failure counter; FAILED increments it; anything else keeps the counter
// and refreshes the observation.
func (s *Server) recordBusinessRingRunOutcome(jobID, state, errText string) {
	s.businessRingMu.Lock()
	defer s.businessRingMu.Unlock()
	h := &businessRingHealth{CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	if current := s.businessRingState; current != nil {
		h.ConsecutiveFailures = current.ConsecutiveFailures
	}
	h.LastRunID = jobID
	h.LastStatus = state
	h.LastError = errText
	switch state {
	case "SUCCEEDED", "WAITING_HUMAN_APPROVAL":
		h.ConsecutiveFailures = 0
		h.State = "ok"
	case "FAILED":
		h.ConsecutiveFailures++
		if h.ConsecutiveFailures >= businessRingFailureThreshold {
			h.State = "failing"
		} else {
			h.State = "ok"
		}
	default:
		if h.ConsecutiveFailures >= businessRingFailureThreshold {
			h.State = "failing"
		} else {
			h.State = "ok"
		}
	}
	s.businessRingState = h
	if state == "FAILED" {
		log.Printf("server: business ring run failed job=%s (consecutive=%d): %s", jobID, h.ConsecutiveFailures, errText)
	} else {
		log.Printf("server: business ring run outcome job=%s state=%s consecutive_failures=%d", jobID, state, h.ConsecutiveFailures)
	}
}

// watchBusinessRingOutcome polls the dispatched run until a terminal status
// or the timeout, then records the outcome. Non-terminal observations
// (QUEUED/RUNNING) keep polling — recording the first RUNNING snapshot
// would leave last_status stale and hide the run's real ending. A pause at
// the G1 human gate (WAITING_HUMAN_APPROVAL) is terminal for polling: the
// run can sit there for hours waiting on a person. Best-effort: a transport
// failure here leaves the previous health untouched (the next pass
// re-observes).
func (s *Server) watchBusinessRingOutcome(jobID string) {
	if s.cowork == nil || jobID == "" {
		return
	}
	deadline := time.Now().Add(businessRingPollTimeout)
	lastState, lastErr := "", ""
	for {
		run, err := s.cowork.runStatus(context.Background(), jobID)
		if err == nil {
			errText := ""
			if run.Error != nil {
				errText = run.Error.Message
			}
			lastState, lastErr = run.RunState, errText
			switch run.RunState {
			case "SUCCEEDED", "FAILED", "CANCELLED", "WAITING_HUMAN_APPROVAL":
				s.recordBusinessRingRunOutcome(jobID, run.RunState, errText)
				return
			}
		}
		if time.Now().After(deadline) {
			if lastState != "" {
				s.recordBusinessRingRunOutcome(jobID, lastState, lastErr)
			} else {
				log.Printf("server: business ring outcome unknown job=%s: %v", jobID, err)
			}
			return
		}
		time.Sleep(businessRingPollInterval)
	}
}
