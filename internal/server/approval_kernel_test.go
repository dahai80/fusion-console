package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/chat"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/harness"
)

// TestAdmitDecisionKernelAsk: the kernel permission stage answers "ask" as
// allowed=false + needs_approval ("default mode requires approval", e.g.
// weekly_report). That must open the approval gate, not deny outright; a
// plain deny still stops and an undeclared tool still never runs.
func TestAdmitDecisionKernelAsk(t *testing.T) {
	tools := []chat.ToolDecl{{Name: "weekly_report"}}
	ask := harness.Admit{Allowed: false, NeedsApproval: true, Reason: "default mode requires approval", BlockedBy: "permission"}
	allowed, needs, _, _ := admitDecision(ask, "weekly_report", tools, false)
	if !allowed || !needs {
		t.Fatalf("kernel ask must route to approval: allowed=%v needs=%v", allowed, needs)
	}
	if allowed, _, _, _ := admitDecision(ask, "rm_rf", tools, false); allowed {
		t.Fatal("kernel ask on an undeclared tool must not run")
	}
	deny := harness.Admit{Allowed: false, Reason: "budget exceeded", BlockedBy: "budget"}
	if allowed, needs, reason, _ := admitDecision(deny, "weekly_report", tools, false); allowed || needs || reason != "budget exceeded" {
		t.Fatalf("plain deny changed: allowed=%v needs=%v reason=%q", allowed, needs, reason)
	}
}

func harnessPython(t *testing.T) string {
	t.Helper()
	if py := os.Getenv("FUSION_CONSOLE_HARNESS_PYTHON"); py != "" {
		return py
	}
	if exec.Command("python3", "-c", "import fusion_harness").Run() == nil {
		return "python3"
	}
	t.Skip("no python with fusion_harness available")
	return ""
}

// TestAwaitApprovalKernelRoundTrip drives the real sidecar: weekly_report
// asks, the browser gate shows an approval event bound to this call, and the
// user's decision goes back to the kernel — approve re-admits the call,
// deny keeps it blocked.
func TestAwaitApprovalKernelRoundTrip(t *testing.T) {
	t.Setenv("FUSION_CONSOLE_HARNESS_PYTHON", harnessPython(t))
	wd, _ := os.Getwd()
	t.Setenv("FUSION_CONSOLE_HARNESS_SIDECAR", filepath.Join(wd, "..", "..", "sidecar", "harnessd.py"))
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	hc := harness.New()
	t.Cleanup(hc.Close)
	s.harness = hc
	tools := []chat.ToolDecl{{Name: "weekly_report"}}

	for _, approve := range []bool{true, false} {
		conv := int64(41)
		if !approve {
			conv = 42
		}
		call := chat.ToolCall{ID: "c1", Name: "weekly_report", Arguments: `{"start":"2026-12-09","end":"2026-12-09"}`}
		admit, err := hc.ToolAdmit(conv, 0, call.Name, map[string]any{"start": "2026-12-09", "end": "2026-12-09"})
		if err != nil {
			t.Fatalf("tool_admit: %v", err)
		}
		allowed, needs, _, _ := admitDecision(admit, call.Name, tools, false)
		if !allowed || !needs || admit.ApprovalID == "" {
			t.Fatalf("weekly_report should ask for approval, got %+v", admit)
		}
		events := make(chan map[string]any, 4)
		done := make(chan [2]any, 1)
		go func() {
			ok, reason := s.awaitApproval(context.Background(), &providerOpts{convID: conv}, call, admit.ApprovalID,
				func(ev map[string]any) { events <- ev })
			done <- [2]any{ok, reason}
		}()
		var ev map[string]any
		select {
		case ev = <-events:
		case <-time.After(5 * time.Second):
			t.Fatal("no approval event surfaced")
		}
		if ev["type"] != "approval" || ev["tool"] != "weekly_report" || ev["detail"] != "weekly_report 2026-12-09..2026-12-09" {
			t.Fatalf("approval event not bound to the call: %v", ev)
		}
		v, ok := s.approvals.Load(ev["id"])
		if !ok {
			t.Fatal("approval gate not registered")
		}
		v.(chan bool) <- approve
		res := <-done
		if res[0].(bool) != approve {
			t.Fatalf("approve=%v gave ok=%v reason=%v", approve, res[0], res[1])
		}
	}
}
