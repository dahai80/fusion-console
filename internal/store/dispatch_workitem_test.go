package store

import (
	"testing"
)

// Issue #163: retries/redispatches of the same conversation+worker+task share
// one work_item_id with distinct attempt numbers; a different task, worker or
// conversation starts a new work item.
func TestDispatchWorkItemBinding(t *testing.T) {
	s := openTestStore(t)
	mk := func(conv int64, worker, task string) *DispatchRunRow {
		return &DispatchRunRow{ConvID: conv, User: "admin", Worker: worker, Agent: "claude", Task: task, Status: "queued"}
	}
	first, err := s.CreateDispatchRun(mk(7, "fusion-code", "fix the bug"))
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	r1 := getRow(t, s, first)
	if r1.WorkItemID == "" || r1.Attempt != 1 {
		t.Fatalf("first run binding = %q/%d, want WI-*/1", r1.WorkItemID, r1.Attempt)
	}
	// Redispatch of the same request: same work item, next attempt.
	second, err := s.CreateDispatchRun(mk(7, "fusion-code", "fix the bug"))
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	r2 := getRow(t, s, second)
	if r2.WorkItemID != r1.WorkItemID || r2.Attempt != 2 {
		t.Fatalf("redispatch binding = %q/%d, want %q/2", r2.WorkItemID, r2.Attempt, r1.WorkItemID)
	}
	// A different task in the same conversation starts its own work item.
	other, err := s.CreateDispatchRun(mk(7, "fusion-code", "write the docs"))
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	r3 := getRow(t, s, other)
	if r3.WorkItemID == r1.WorkItemID || r3.Attempt != 1 {
		t.Fatalf("different task binding = %q/%d, want new work item attempt 1", r3.WorkItemID, r3.Attempt)
	}
	// A different worker on the same task also starts its own work item.
	otherWorker, err := s.CreateDispatchRun(mk(7, "fusion-web-shell", "fix the bug"))
	if err != nil {
		t.Fatalf("create other worker: %v", err)
	}
	r4 := getRow(t, s, otherWorker)
	if r4.WorkItemID == r1.WorkItemID || r4.Attempt != 1 {
		t.Fatalf("different worker binding = %q/%d, want new work item attempt 1", r4.WorkItemID, r4.Attempt)
	}
}

// getRow reads one run's binding back through the single-row getter.
func getRow(t *testing.T, s *Store, id int64) *DispatchRunRow {
	t.Helper()
	r, err := s.GetDispatchRun(id)
	if err != nil {
		t.Fatalf("get run %d: %v", id, err)
	}
	if r == nil {
		t.Fatalf("run %d not found", id)
	}
	return r
}

// TestWorkItemBillReadsDismissedAttempts: superseded failed attempts stay in
// the bill — the per-attempt rows must sum to the item total.
func TestWorkItemBillReadsDismissedAttempts(t *testing.T) {
	s := openTestStore(t)
	mk := func(status string) *DispatchRunRow {
		return &DispatchRunRow{ConvID: 3, User: "admin", Worker: "w", Agent: "claude",
			Task: "t", Status: status, TokensIn: 100, TokensOut: 50, CostUSD: 0.01}
	}
	id1, err := s.CreateDispatchRun(mk("error"))
	if err != nil {
		t.Fatalf("create attempt 1: %v", err)
	}
	id2, err := s.CreateDispatchRun(mk("done"))
	if err != nil {
		t.Fatalf("create attempt 2: %v", err)
	}
	r1 := getRow(t, s, id1)
	r2 := getRow(t, s, id2)
	if r1.WorkItemID != r2.WorkItemID {
		t.Fatalf("attempts split across work items: %q vs %q", r1.WorkItemID, r2.WorkItemID)
	}
	// Supersede dismisses the failed attempt; the bill must still list it.
	if err := s.DismissDispatchRun(id1); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	rows, err := s.ListDispatchRunsByWorkItem(r1.WorkItemID)
	if err != nil {
		t.Fatalf("list by work item: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("bill rows = %d, want 2 (dismissed attempt stays)", len(rows))
	}
	if rows[0].Attempt != 1 || rows[1].Attempt != 2 {
		t.Fatalf("attempt order = %d,%d, want 1,2", rows[0].Attempt, rows[1].Attempt)
	}
	totals, err := s.ConversationDispatchTotals(3)
	if err != nil {
		t.Fatalf("conversation totals: %v", err)
	}
	if totals.Runs != 2 || totals.Tokens != 300 {
		t.Fatalf("stage totals = %d runs/%d tokens, want 2/300", totals.Runs, totals.Tokens)
	}
}

func TestWorkItemBillUnknownID(t *testing.T) {
	s := openTestStore(t)
	rows, err := s.ListDispatchRunsByWorkItem("WI-9999")
	if err != nil {
		t.Fatalf("unknown work item should not error: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("unknown work item rows = %d, want 0", len(rows))
	}
	if _, err := s.ListDispatchRunsByWorkItem(""); err == nil {
		t.Fatal("empty work item id should error")
	}
}
