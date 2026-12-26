package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedDailyEvents writes a project dir with backdated events (timestamps
// hand-written, bypassing appendBusinessEvent's clock).
func seedDailyEvents(t *testing.T, s *Server, dirName string, lines []string) {
	t.Helper()
	dir := filepath.Join(s.cfg.Server.DataDir, "projects", dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), []byte(`{"canonical_id":"freelancer:7001","stage":"bid_submitted","dir_name":"`+dirName+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBuildBusinessDailyReportCounts(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedDailyEvents(t, s, "freelancer_7001_alpha", []string{
		`{"action":"project_created","canonical_id":"freelancer:7001","ts":"2026-12-23T01:00:00Z"}`,
		`{"action":"bid_submitted","canonical_id":"freelancer:7001","amount":100,"ts":"2026-12-23T02:00:00Z"}`,
		`{"action":"builder_done","canonical_id":"freelancer:7001","cost_usd":1.2,"ts":"2026-12-23T03:00:00Z"}`,
		`{"action":"project_created","canonical_id":"freelancer:7002","ts":"2026-12-22T01:00:00Z"}`,
		`{"action":"bid_submitted","canonical_id":"freelancer:7002","amount":200,"ts":"2026-12-23T04:00:00Z"}`,
	})
	seedDailyEvents(t, s, "freelancer_7001_duplicate", []string{
		`{"action":"project_created","canonical_id":"freelancer:7001","ts":"2026-12-23T01:00:00Z"}`,
		`{"action":"bid_submitted","canonical_id":"freelancer:7001","amount":100,"ts":"2026-12-23T02:00:00Z"}`,
		`{"action":"builder_done","canonical_id":"freelancer:7001","cost_usd":1.2,"ts":"2026-12-23T03:00:00Z"}`,
	})
	// lead 7003 created on the 23rd, awarded on the 23rd
	seedDailyEvents(t, s, "freelancer_7003_beta", []string{
		`{"action":"project_created","canonical_id":"freelancer:7003","ts":"2026-12-23T05:00:00Z"}`,
		`{"action":"bid_submitted","canonical_id":"freelancer:7003","amount":300,"ts":"2026-12-23T06:00:00Z"}`,
		`{"action":"award_detected","canonical_id":"freelancer:7003","ts":"2026-12-23T07:00:00Z"}`,
	})

	rep := buildBusinessDailyReport(s.cfg.Server.DataDir, "2026-12-23")
	if rep.NewLeads != 2 {
		t.Errorf("new_leads = %d, want 2 (7001+7003 created on the day)", rep.NewLeads)
	}
	if rep.QuotesSubmitted != 3 {
		t.Errorf("quotes_submitted = %d, want 3", rep.QuotesSubmitted)
	}
	if rep.QuotesWon != 1 {
		t.Errorf("quotes_won = %d, want 1", rep.QuotesWon)
	}
	if rep.BuilderCompleted != 1 {
		t.Errorf("builder_completed = %d, want 1", rep.BuilderCompleted)
	}
}

func TestBuildBusinessDailyReportCountsLeadsFromEvidence(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	writeBusinessEvidence(t, s,
		`{"canonical_id":"freelancer:8001","project_id":8001,"title":"A","sources":{"api":[{"collected_at":"2026-12-23T08:00:00Z"}]}}`+"\n"+
			`{"canonical_id":"freelancer:8002","project_id":8002,"title":"B","sources":{"email":[{"collected_at":"2026-12-23T09:00:00Z"}]}}`+"\n"+
			`{"canonical_id":"freelancer:8003","project_id":8003,"title":"C","sources":{"api":[{"collected_at":"2026-12-22T09:00:00Z"}]}}`+"\n")
	rep := buildBusinessDailyReport(s.cfg.Server.DataDir, "2026-12-23")
	if rep.NewLeads != 2 {
		t.Errorf("new_leads = %d, want 2 (8001+8002 collected on the day)", rep.NewLeads)
	}
}

func TestBusinessDailyEvidenceFirstSeenSurvivesRescrapeAndDuplicateRows(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	writeBusinessEvidence(t, s,
		`{"canonical_id":"freelancer:8004","project_id":8004,"first_seen_at":"2026-12-21T08:00:00Z","sources":{"api":[{"collected_at":"2026-12-23T08:00:00Z"}]}}`+"\n"+
			`{"canonical_id":"freelancer:8004","project_id":8004,"first_seen_at":"2026-12-23T09:00:00Z","sources":{"email":[{"collected_at":"2026-12-23T09:00:00Z"}]}}`+"\n"+
			`{"canonical_id":"freelancer:8005","project_id":8005,"sources":{"api":[{"collected_at":"2026-12-23T07:00:00Z"}],"email":[{"collected_at":"2026-12-22T07:00:00Z"}]}}`+"\n")
	if got := businessEvidenceLeadDay(s.cfg.Server.DataDir, "freelancer:8004"); got != "2026-12-21" {
		t.Fatalf("immutable first_seen_at day = %q, want 2026-12-21", got)
	}
	if got := businessEvidenceLeadDay(s.cfg.Server.DataDir, "freelancer:8005"); got != "2026-12-22" {
		t.Fatalf("legacy fallback day = %q, want 2026-12-22", got)
	}
	rep := buildBusinessDailyReport(s.cfg.Server.DataDir, "2026-12-23")
	if rep.NewLeads != 0 || len(rep.LeadIDs) != 0 {
		t.Fatalf("rescrape counted as new leads: %+v", rep)
	}
}

func TestDailyReportWrittenAndNotifiedOncePerDay(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	s.notifyCalls = []businessNotifyCall{}
	day := "2026-12-23"
	seedDailyEvents(t, s, "freelancer_7001_alpha", []string{
		`{"action":"bid_submitted","canonical_id":"freelancer:7001","ts":"` + day + `T02:00:00Z"}`,
	})
	if err := s.writeDailyBusinessReportFor(day); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "reports", "daily-"+day+".json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("report file missing: %v", err)
	}
	if len(s.notifyCalls) != 1 {
		t.Fatalf("notify calls = %d, want 1 on first write", len(s.notifyCalls))
	}
	if err := s.writeDailyBusinessReportFor(day); err != nil {
		t.Fatal(err)
	}
	if len(s.notifyCalls) != 1 {
		t.Fatalf("notify calls = %d, want still 1 on rewrite", len(s.notifyCalls))
	}
}

func TestDailyReportRoute(t *testing.T) {
	s, cookie := newTestServerWithSocket(t, "")
	seedDailyEvents(t, s, "freelancer_7001_alpha", []string{
		`{"action":"bid_submitted","canonical_id":"freelancer:7001","ts":"2026-12-23T02:00:00Z"}`,
	})
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/daily-report?date=2026-12-23", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var doc struct {
		Date            string `json:"date"`
		QuotesSubmitted int    `json:"quotes_submitted"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Date != "2026-12-23" || doc.QuotesSubmitted != 1 {
		t.Fatalf("doc = %+v", doc)
	}
	_ = context.Background()
}
