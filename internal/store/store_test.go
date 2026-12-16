package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func seedLegacyCost(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(fmt.Sprintf(legacyCostTableDDL, "cost_legacy_ro")); err != nil {
		t.Fatal(err)
	}
}

func seedLegacyCostRow(t *testing.T, s *Store, user, source string, cost float64, in, out int) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO cost_legacy_ro (conv_id,user,source,cost_usd,tokens_in,tokens_out,created_at) VALUES (0,?,?,?,?,?,?)`,
		user, source, cost, in, out, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestConversationAndMessages(t *testing.T) {
	s := openTestStore(t)
	id, err := s.CreateConversation("admin", "first", "chat", "", "")
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	if _, err := s.AppendMessage(id, "user", "hi", "{}"); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if _, err := s.AppendMessage(id, "assistant", "hello", `{"model":"glm-5"}`); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	msgs, err := s.ListMessages(id)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Content != "hello" {
		t.Fatalf("messages wrong: %+v", msgs)
	}
	convs, err := s.ListConversations("admin")
	if err != nil || len(convs) != 1 || convs[0].Title != "first" {
		t.Fatalf("conversations wrong: %+v err=%v", convs, err)
	}
	if _, err := s.ListConversations("other"); err != nil || len(convs) == 0 {
		t.Fatalf("user isolation broken")
	}
}

func TestCostReport(t *testing.T) {
	s := openTestStore(t)
	seedLegacyCost(t, s)
	_, _ = s.CreateConversation("admin", "c", "agent", "claude", "")
	seedLegacyCostRow(t, s, "admin", "agent:claude", 0.1234, 100, 50)
	seedLegacyCostRow(t, s, "admin", "agent:claude", 0.2, 10, 5)
	rep, err := s.CostReport("admin")
	if err != nil {
		t.Fatalf("CostReport: %v", err)
	}
	if len(rep) != 1 {
		t.Fatalf("want 1 row, got %d", len(rep))
	}
	if rep[0]["calls"].(int) != 2 {
		t.Errorf("calls = %v", rep[0]["calls"])
	}
}

func TestUsageDashboard(t *testing.T) {
	s := openTestStore(t)
	seedLegacyCost(t, s)
	_, _ = s.CreateConversation("admin", "c", "chat", "", "")
	seedLegacyCostRow(t, s, "admin", "chat:gw", 0.02, 1000, 500)
	seedLegacyCostRow(t, s, "admin", "agent:claude", 0.10, 4000, 2000)
	for _, r := range []string{"today", "week", "month", "all"} {
		d, err := s.UsageDashboard("admin", r, 0)
		if err != nil {
			t.Fatalf("UsageDashboard(%s): %v", r, err)
		}
		tot := d["totals"].(map[string]any)
		if tot["brain_tokens"].(int64) != 1500 || tot["worker_tokens"].(int64) != 6000 {
			t.Errorf("%s totals = %v", r, tot)
		}
		rawB, _ := json.Marshal(d["buckets"])
		var bk []map[string]any
		if err := json.Unmarshal(rawB, &bk); err != nil || len(bk) == 0 {
			t.Errorf("%s buckets empty: %s", r, rawB)
		}
	}
	if _, err := s.UsageDashboard("admin", "bogus", 0); err == nil {
		t.Error("bogus range should error")
	}
	// user isolation
	other, _ := s.UsageDashboard("other", "all", 0)
	rawOther, _ := json.Marshal(other["buckets"])
	if string(rawOther) != "[]" {
		t.Errorf("user isolation broken: %s", rawOther)
	}
}

func TestDeleteAndRenameConversation(t *testing.T) {
	s := openTestStore(t)
	id, _ := s.CreateConversation("admin", "old", "chat", "", "")
	if _, err := s.AppendMessage(id, "user", "hi", "{}"); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := s.RenameConversation("admin", id, "new"); err != nil {
		t.Fatalf("RenameConversation: %v", err)
	}
	convs, _ := s.ListConversations("admin")
	if convs[0].Title != "new" {
		t.Errorf("title = %s", convs[0].Title)
	}
	if err := s.RenameConversation("other", id, "x"); err == nil {
		t.Error("cross-user rename allowed")
	}
	if err := s.DeleteConversation("admin", id); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	if msgs, _ := s.ListMessages(id); len(msgs) != 0 {
		t.Error("messages not cascade-deleted")
	}
	if err := s.DeleteConversation("other", id); err == nil {
		t.Error("cross-user delete allowed")
	}
}

func TestConversationModelColumnsAndRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Fresh DB: columns exist (created with them); idempotent re-open must
	// not fail on ALTER of an existing column.
	s2, err := Open(filepath.Join(t.TempDir(), "t2.db"))
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()

	id, err := s.CreateConversation("u", "t", "chat", "", "")
	if err != nil {
		t.Fatal(err)
	}
	pid, model := "", ""
	if pid, model, err = s.ConversationModel(id); err != nil || pid != "" || model != "" {
		t.Fatalf("fresh conversation model = %q/%q err=%v", pid, model, err)
	}
	// User-scoped binding (upstream hardening): wrong user must not match.
	if err := s.SetConversationModel("other", id, "iff-local", "fabric-small"); err == nil {
		t.Fatal("cross-user model set allowed")
	}
	if err := s.SetConversationModel("u", id, "iff-local", "fabric-small"); err != nil {
		t.Fatal(err)
	}
	if pid, model, err = s.ConversationModel(id); err != nil || pid != "iff-local" || model != "fabric-small" {
		t.Fatalf("after set = %q/%q err=%v", pid, model, err)
	}
	users, err := s.ConversationProviderUsers("iff-local")
	if err != nil || len(users) != 1 || users[0] != id {
		t.Fatalf("provider users = %v err=%v", users, err)
	}
}

func TestDispatchRunPersistence(t *testing.T) {
	s := openTestStore(t)
	row := &DispatchRunRow{ConvID: 1, User: "admin", Worker: "fusion-site", Agent: "claude",
		Task: "fix issue", Status: "queued", RequiresRepo: true, Repo: "/work/project", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	id, err := s.CreateDispatchRun(row)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	row.ID = id
	row.Status, row.Result, row.Read, row.ElapsedS = "done", "all good", true, 42
	if err := s.SaveDispatchRun(row); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := s.ListDispatchRuns(10)
	if err != nil || len(got) != 1 {
		t.Fatalf("list: %v %d", err, len(got))
	}
	if got[0].Status != "done" || got[0].Result != "all good" || !got[0].Read || got[0].ElapsedS != 42 ||
		!got[0].RequiresRepo || got[0].Repo != row.Repo {
		t.Fatalf("round trip mismatch: %+v", got[0])
	}
	if err := s.AckDispatchRuns(1); err != nil {
		t.Fatalf("ack: %v", err)
	}
}

func TestDispatchLegacyRowMigration(t *testing.T) {
	s := openTestStore(t)
	for _, q := range []string{
		"ALTER TABLE dispatch_runs DROP COLUMN requires_repo",
		"ALTER TABLE dispatch_runs DROP COLUMN repo",
		"INSERT INTO dispatch_runs(task, status, result) VALUES('old task', 'done', 'blocked by an earlier step')",
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListDispatchRuns(1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("load legacy dispatch: %v, %v", rows, err)
	}
	if row := rows[0]; row.RequiresRepo || row.Repo != "" || row.Status != "done" || row.Result != "blocked by an earlier step" {
		t.Fatalf("legacy dispatch changed: %+v", row)
	}
}

func TestConversationModelMigrationIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	id, err := s.CreateConversation("admin", "bound", "chat", "", "")
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	if err := s.SetConversationModel("admin", id, "p-direct", "glm-5"); err != nil {
		t.Fatalf("SetConversationModel: %v", err)
	}
	if err := s.SetConversationModel("admin", id, "p-direct", "glm-5"); err != nil {
		t.Fatalf("SetConversationModel repeat: %v", err)
	}
	s.Close()

	// Restart on the same file: migration must be a no-op, binding survives.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	conv, err := s2.Conversation("admin", id)
	if err != nil {
		t.Fatalf("Conversation: %v", err)
	}
	if conv.ProviderID != "p-direct" || conv.Model != "glm-5" {
		t.Fatalf("binding not persisted: %+v", conv)
	}
	convs, err := s2.ListConversations("admin")
	if err != nil || len(convs) != 1 || convs[0].ProviderID != "p-direct" || convs[0].Model != "glm-5" {
		t.Fatalf("list missing binding: %+v err=%v", convs, err)
	}
}

func TestConversationModelOwnership(t *testing.T) {
	s := openTestStore(t)
	id, _ := s.CreateConversation("admin", "mine", "chat", "", "")
	if err := s.SetConversationModel("other", id, "p", "m"); err == nil {
		t.Fatal("other user may set binding")
	}
	if err := s.SetConversationModel("admin", 99999, "p", "m"); err == nil {
		t.Fatal("unknown conversation accepted")
	}
	if err := s.SetConversationModel("admin", id, "", ""); err != nil {
		t.Fatalf("clearing binding failed: %v", err)
	}
	conv, err := s.Conversation("admin", id)
	if err != nil || conv.ProviderID != "" || conv.Model != "" {
		t.Fatalf("binding not cleared: %+v err=%v", conv, err)
	}
}

func TestWorkerSpendIncludesLegacyMCPBrainRows(t *testing.T) {
	s := openTestStore(t)
	seedLegacyCost(t, s)
	seedLegacyCostRow(t, s, "mcp-brain", "agent:fusion-console", 4.7, 256614, 25457)
	seedLegacyCostRow(t, s, "admin", "agent:claude", 2.2, 40964, 3186)
	seedLegacyCostRow(t, s, "someone-else", "agent:fusion-rag", 1.0, 1000, 100)
	spend, err := s.WorkerSpend("admin")
	if err != nil {
		t.Fatalf("WorkerSpend: %v", err)
	}
	row, ok := spend["agent:fusion-console"]
	if !ok {
		t.Fatalf("legacy mcp-brain row missing: %+v", spend)
	}
	if row["tokens_in"].(int64) != 256614 {
		t.Errorf("tokens_in = %v", row["tokens_in"])
	}
	if _, ok := spend["agent:fusion-rag"]; ok {
		t.Errorf("other-user row must not leak into spend")
	}
	if _, ok := spend["agent:claude"]; !ok {
		t.Errorf("direct row missing")
	}
}

// TestUsageDashboardViewerDay: "today" is the viewer's calendar day. At 10:00
// Taipei, usage from 07:30 Taipei (23:30 UTC the day before) is today's, not
// yesterday's, and the hour axis reads Taipei hours.
func TestUsageDashboardViewerDay(t *testing.T) {
	s := openTestStore(t)
	seedLegacyCost(t, s)
	for _, at := range []string{"2026-12-09T15:00:00Z", "2026-12-09T23:30:00Z", "2026-12-10T01:00:00Z"} {
		if _, err := s.db.Exec("INSERT INTO cost_legacy_ro (conv_id,user,source,created_at,tokens_in,tokens_out) VALUES (0,'admin','chat:gw',?,10,0)", at); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC) // 10:00 Taipei
	buckets := func(d map[string]any) string {
		raw, _ := json.Marshal(d["buckets"])
		var bk []struct{ Bucket string }
		_ = json.Unmarshal(raw, &bk)
		out := ""
		for _, b := range bk {
			out += b.Bucket + " "
		}
		return out
	}
	for _, tc := range []struct {
		tz, rangeID   string
		off           int
		tokens        int64
		start, bucket string
	}{
		{"taipei", "today", 480, 20, "2026-12-10", "07 09 "},
		{"utc", "today", 0, 10, "2026-12-10", "01 "},
		{"taipei", "week", 480, 30, "2026-12-04", "2026-12-09 2026-12-10 "},
		{"utc", "week", 0, 30, "2026-12-04", "2026-12-09 2026-12-10 "},
	} {
		d, err := s.usageDashboardAt(now, "admin", tc.rangeID, tc.off)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.tz, tc.rangeID, err)
		}
		tot := d["totals"].(map[string]any)
		if tot["brain_tokens"] != tc.tokens || d["start"] != tc.start || d["end"] != "2026-12-10" || buckets(d) != tc.bucket {
			t.Errorf("%s %s: tokens=%v start=%v end=%v buckets=%q", tc.tz, tc.rangeID, tot["brain_tokens"], d["start"], d["end"], buckets(d))
		}
	}
	d, _ := s.usageDashboardAt(now, "admin", "week", 480)
	raw, _ := json.Marshal(d["daily"])
	if want := `[{"day":"2026-12-09","tokens":10,"measured":1},{"day":"2026-12-10","tokens":20,"measured":2}]`; string(raw) != want {
		t.Errorf("taipei daily = %s, want %s", raw, want)
	}
	if _, err := s.usageDashboardAt(now, "admin", "today", 15*60); err == nil {
		t.Error("out-of-range tz should error")
	}
}

func TestUsageDashboardCountsLegacyMCPBrainWorkerRows(t *testing.T) {
	s := openTestStore(t)
	seedLegacyCost(t, s)
	seedLegacyCostRow(t, s, "mcp-brain", "agent:fusion-console", 4.7, 256614, 25457)
	seedLegacyCostRow(t, s, "admin", "chat:gw", 0.02, 1000, 500)
	d, err := s.UsageDashboard("admin", "all", 0)
	if err != nil {
		t.Fatalf("UsageDashboard: %v", err)
	}
	totals := d["totals"].(map[string]any)
	if totals["worker_tokens"].(int64) != 256614+25457 {
		t.Errorf("worker_tokens = %v", totals["worker_tokens"])
	}
	if totals["brain_tokens"].(int64) != 1500 {
		t.Errorf("brain_tokens = %v, want 1500", totals["brain_tokens"])
	}
}

func TestUsagePeriodsAndParticipants(t *testing.T) {
	s := openTestStore(t)
	seedLegacyCost(t, s)
	now := time.Now().UTC()
	add := func(owner, source string, days, in, out int) {
		t.Helper()
		_, err := s.db.Exec("INSERT INTO cost_legacy_ro (conv_id,user,source,created_at,tokens_in,tokens_out) VALUES (0,?,?,?,?,?)", owner, source, now.AddDate(0, 0, -days).Format(time.RFC3339), in, out)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("admin", "brain:claude", 0, 9, 1)
	add("admin", "chat:gw", 6, 7, 3)
	add("admin", "agent:one", 0, 100, 1)
	add("admin", "agent:one", 0, 0, 0)
	add("admin", "agent:two", 7, 200, 2)
	add("admin", "agent:old", 30, 300, 3)
	add("mcp-brain", "agent:two", 29, 5, 1)
	add("else", "agent:one", 0, 900, 1)
	for _, tc := range []struct {
		period            string
		brain, worker     int64
		records, measured int64
	}{
		{"week", 20, 101, 4, 3}, {"month", 20, 309, 6, 5}, {"all", 20, 612, 7, 6},
	} {
		t.Run(tc.period, func(t *testing.T) {
			report, err := s.UsageDashboard("admin", tc.period, 0, "one", "two", "empty")
			if err != nil {
				t.Fatal(err)
			}
			tot := report["totals"].(map[string]any)
			if tot["brain_tokens"] != tc.brain || tot["worker_tokens"] != tc.worker || tot["records"] != tc.records || tot["measured"] != tc.measured {
				t.Fatalf("unexpected totals: %v", tot)
			}
			parts := report["participants"].([]UsageParticipant)
			if parts[0].Name != "Brain" || parts[0].Input+parts[0].Output != tc.brain {
				t.Fatalf("brain: %+v", parts[0])
			}
			var workers int64
			seen := map[string]UsageParticipant{}
			for _, r := range parts[1:] {
				workers += r.Input + r.Output
				seen[r.Name] = r
			}
			if workers != tc.worker || seen["one"].Measured != 1 || seen["one"].Records != 2 || seen["empty"].Name != "empty" || seen["empty"].Records != 0 {
				t.Fatalf("participants: %+v", parts)
			}
			if _, ok := seen["old"]; ok != (tc.period == "all") {
				t.Fatalf("historical worker: %v", seen)
			}
		})
	}
}
