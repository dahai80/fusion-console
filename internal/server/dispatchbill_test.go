package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/store"
)

// Issue #163: the bill endpoint aggregates one work item's dispatch_runs
// rows — dismissed attempts included — and never touches cost_log.
func TestDispatchBillHandler(t *testing.T) {
	t.Setenv("FUSION_CONSOLE_DIR", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &config.Config{Orchestrator: config.DefaultOrchestrator()}
	s := New(cfg, t.TempDir(), st)
	cookie := loginCookie(t, s)

	mk := func(status string, in, out int) *store.DispatchRunRow {
		return &store.DispatchRunRow{ConvID: 11, User: "admin", Worker: "fusion-code", Agent: "claude",
			Task: "fix the export bug", Status: status, TokensIn: in, TokensOut: out, CostUSD: 0.02}
	}
	if _, err := st.CreateDispatchRun(mk("error", 0, 0)); err != nil {
		t.Fatalf("seed attempt 1: %v", err)
	}
	if _, err := st.CreateDispatchRun(mk("done", 1600, 400)); err != nil {
		t.Fatalf("seed attempt 2: %v", err)
	}
	// Supersede semantics: the failed first attempt is dismissed but must
	// stay in the bill.
	if err := st.DismissDispatchRun(1); err != nil {
		t.Fatalf("dismiss attempt 1: %v", err)
	}

	do := func(url string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", url, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Attempt 1's work item: WI-1. Both attempts, attempt order, stage totals.
	rec := do("/api/dispatches/bill?id=WI-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("bill status = %d: %s", rec.Code, rec.Body.String())
	}
	var bill struct {
		WorkItemID     string `json:"work_item_id"`
		Task           string `json:"task"`
		ConversationID int64  `json:"conversation_id"`
		Attempts       []struct {
			ID       int    `json:"id"`
			Attempt  int    `json:"attempt"`
			Status   string `json:"status"`
			TokensIn int    `json:"tokens_in"`
		} `json:"attempts"`
		Stage struct {
			Runs   int `json:"runs"`
			Tokens int `json:"tokens"`
		} `json:"stage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bill); err != nil {
		t.Fatalf("decode bill: %v", err)
	}
	if bill.WorkItemID != "WI-1" || bill.Task != "fix the export bug" || bill.ConversationID != 11 {
		t.Fatalf("bill header = %+v", bill)
	}
	if len(bill.Attempts) != 2 {
		t.Fatalf("attempts = %d, want 2 (dismissed attempt stays in the bill)", len(bill.Attempts))
	}
	if bill.Attempts[0].Attempt != 1 || bill.Attempts[0].Status != "error" ||
		bill.Attempts[1].Attempt != 2 || bill.Attempts[1].Status != "done" {
		t.Fatalf("attempt order/status = %+v", bill.Attempts)
	}
	if bill.Stage.Runs != 2 || bill.Stage.Tokens != 2000 {
		t.Fatalf("stage totals = %+v, want 2 runs / 2000 tokens", bill.Stage)
	}

	// Error paths: bad id shape and unknown work item.
	if rec := do("/api/dispatches/bill?id=nope"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status = %d, want 400", rec.Code)
	}
	if rec := do("/api/dispatches/bill?id=WI-999"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown item status = %d, want 404", rec.Code)
	}
}
