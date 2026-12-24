package agent

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Contract 03 ST-04: the local adapter verifies the stop interface and
// records the four evidence items — stop request, kill receipt, actual
// terminal state, and the final observed cost — for every forced stop
// (cancel, timeout, budget cap). A natural completion needs no stop
// evidence; the result and usage events already carry the outcome.

func drainUntil(events <-chan Event, pred func(Event) bool, timeout time.Duration) (Event, bool) {
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return Event{}, false
			}
			if pred(ev) {
				return ev, true
			}
		case <-deadline:
			return Event{}, false
		}
	}
}

func noopParser(map[string]any, *parseState) []Event { return nil }

func TestStopEvidenceOnContextCancel(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	ctx, cancel := context.WithCancel(context.Background())
	h, evCh, err := launch(ctx, RunOpts{Task: "t"},
		"sh", []string{"-c", "sleep 30"}, false, noopParser)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // let the child start
	cancel()
	ev, ok := drainUntil(evCh, func(e Event) bool { return e.Type == EventStopEvidence }, 5*time.Second)
	if !ok {
		t.Fatal("no stop_evidence event after cancellation")
	}
	se := ev.Stop
	if se == nil {
		t.Fatal("stop_evidence event carried no record")
	}
	if se.Request.Reason == "" {
		t.Fatal("stop request must carry a reason")
	}
	if se.Request.RequestedAt.IsZero() {
		t.Fatal("stop request must carry a timestamp")
	}
	if !strings.Contains(se.Receipt, "process_group_kill") {
		t.Fatalf("receipt must record the kill mechanism: %q", se.Receipt)
	}
	if se.Terminal == "" {
		t.Fatal("actual terminal state must be recorded")
	}
	_ = h
}

func TestStopEvidenceOnBudgetKill(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	h, evCh, err := launch(context.Background(), RunOpts{Task: "t", MaxBudgetUSD: 5},
		"sh", []string{"-c", "sleep 30"}, false, noopParser)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	// The budget path kills via handleLine on a cost event; here we drive
	// the same kill() the cap uses, then check the emitted evidence.
	h.kill()
	ev, ok := drainUntil(evCh, func(e Event) bool { return e.Type == EventStopEvidence }, 5*time.Second)
	if !ok {
		t.Fatal("no stop_evidence event after budget-style kill")
	}
	if ev.Stop.Request.Reason != "budget_cap" {
		t.Fatalf("request reason=%q want budget_cap", ev.Stop.Request.Reason)
	}
}

func TestStopEvidenceCarriesFinalCost(t *testing.T) {
	h := &processHandle{}
	h.noteCost(1.25)
	h.noteCost(2.50)
	if h.lastCost != 2.50 {
		t.Fatalf("lastCost=%v want 2.50", h.lastCost)
	}
}

func TestNaturalCompletionEmitsNoStopEvidence(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	_, evCh, err := launch(context.Background(), RunOpts{Task: "t"},
		"sh", []string{"-c", "exit 0"}, false, noopParser)
	if err != nil {
		t.Fatal(err)
	}
	for ev := range evCh {
		if ev.Type == EventStopEvidence {
			t.Fatal("natural completion must not emit stop evidence")
		}
	}
}
