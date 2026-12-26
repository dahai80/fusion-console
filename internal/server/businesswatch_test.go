package server

import (
	"testing"
	"time"
)

func TestBusinessAwardCheckIntervalDefault(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	if got := s.businessAwardCheckInterval(); got != 120*time.Minute {
		t.Fatalf("default interval = %v, want 120m", got)
	}
	t.Setenv("FUSION_CONSOLE_BUSINESS_AWARD_INTERVAL_MINUTES", "30")
	if got := s.businessAwardCheckInterval(); got != 30*time.Minute {
		t.Fatalf("env interval = %v, want 30m", got)
	}
}
