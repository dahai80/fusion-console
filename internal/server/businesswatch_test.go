package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestAutoRejectLowFitLeads(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedAnalyzedLead(t, s, "freelancer:1001")
	// Production analyses carry the 0-10 scale: a 2 is a reject, a 6 stays.
	patchAnalysisFitScore(t, s, "freelancer:1001", 2)
	seedAnalyzedLead(t, s, "freelancer:1002")
	patchAnalysisFitScore(t, s, "freelancer:1002", 6)

	rejected := s.autoRejectLowFitLeads()
	if len(rejected) != 1 || rejected[0] != "freelancer:1001" {
		t.Fatalf("rejected = %v, want [freelancer:1001]", rejected)
	}
	if stage, err := s.businessLeadStageFor("freelancer:1001"); err != nil || stage != "rejected" {
		t.Fatalf("low-fit stage = %q err=%v, want rejected", stage, err)
	}
	if stage, found, _ := s.readBusinessProjectStage("freelancer:1002"); found && stage == "rejected" {
		t.Fatal("score 6 lead must not be rejected")
	}
	// Idempotent: a second pass rejects nothing new.
	if again := s.autoRejectLowFitLeads(); len(again) != 0 {
		t.Fatalf("second pass rejected %v, want none", again)
	}
}

func TestAwardTickDetectsAwardAndAutoRunsBuilder(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40879237")
	installBidTestGuard(t, s)
	awarded := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.Write([]byte(`{"result":{"id":888,"status":"active"}}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/888/" {
			if awarded {
				w.Write([]byte(`{"result":{"id":888,"status":"awarded"}}`))
			} else {
				w.Write([]byte(`{"result":{"id":888,"status":"active"}}`))
			}
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40879237","approved":true,"approved_by":"r","amount":100,"duration_days":2,"pitch":"p"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("bid submit failed: %d %s", w.Code, w.Body.String())
	}
	awarded = true

	restoreAdapter := overrideBuilderAdapter(s, &fakeBuilderAdapter{})
	defer restoreAdapter()

	s.notifyCalls = []businessNotifyCall{}
	outcomes := s.businessAwardTick(context.Background())
	if len(outcomes) != 1 || !outcomes[0].Awarded {
		t.Fatalf("outcomes = %+v, want one awarded", outcomes)
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40879237"); stage != "builder_done" {
		t.Fatalf("stage = %q, want builder_done (auto builder ran)", stage)
	}
	kinds := []string{}
	for _, n := range s.notifyCalls {
		kinds = append(kinds, n.Kind)
	}
	if len(kinds) == 0 {
		t.Fatal("no notifications captured for award + builder outcomes")
	}
}

func TestAwardTickLeavesActiveBidsUntouched(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40879248")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.Write([]byte(`{"result":{"id":889,"status":"active"}}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/889/" {
			w.Write([]byte(`{"result":{"id":889,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40879248","approved":true,"approved_by":"r","amount":100,"duration_days":2,"pitch":"p"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("bid submit failed: %d %s", w.Code, w.Body.String())
	}

	outcomes := s.businessAwardTick(context.Background())
	if len(outcomes) != 1 || outcomes[0].Awarded {
		t.Fatalf("outcomes = %+v, want not awarded", outcomes)
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40879248"); stage != "bid_submitted" {
		t.Fatalf("stage = %q, want bid_submitted", stage)
	}
}

func patchAnalysisFitScore(t *testing.T, s *Server, canonicalID string, score int) {
	t.Helper()
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	data, err := os.ReadFile(analysisPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["fit_score"] = score
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(analysisPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBusinessScoutTickFetchesAndAnalyzesNewLeads(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedAnalyzedLead(t, s, "freelancer:6002")
	writeBusinessEvidence(t, s,
		`{"canonical_id":"freelancer:6001","project_id":6001,"title":"New lead","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n"+
			`{"canonical_id":"freelancer:6002","project_id":6002,"title":"Already analyzed","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n")
	var scoutCalled, analystCalled bool
	var analystIDs []string
	s.scoutScriptRunner = func(ctx context.Context, script string, args ...string) (string, string, error) {
		if strings.Contains(script, "freelancer_scout.py") {
			scoutCalled = true
			found := false
			for _, a := range args {
				if a == "--email" {
					found = true
				}
			}
			if !found {
				t.Errorf("scout must run with --email, args=%v", args)
			}
			return `{"api":{"collected":2,"new":2,"total":2,"updated":0,"pages":1},"email":{"accepted":1,"new":1,"total":2}}`, "", nil
		}
		if strings.Contains(script, "freelancer_analyst.py") {
			analystCalled = true
			for i, a := range args {
				if a == "--lead-id" && i+1 < len(args) {
					analystIDs = append(analystIDs, args[i+1])
				}
			}
			return `{"written":[{"canonical_id":"freelancer:6001","fit_tier":"strong","path":"/tmp/x"}],"missing":[]}`, "", nil
		}
		t.Errorf("unexpected script %s", script)
		return "", "", nil
	}

	s.notifyCalls = []businessNotifyCall{}
	s.businessScoutTick(context.Background())

	if !scoutCalled || !analystCalled {
		t.Fatalf("scout=%v analyst=%v, both must run", scoutCalled, analystCalled)
	}
	if len(analystIDs) != 1 || analystIDs[0] != "freelancer:6001" {
		t.Fatalf("analyst ids = %v, want only the lead without analysis", analystIDs)
	}
	if len(s.notifyCalls) == 0 {
		t.Fatal("scout tick should notify when new leads are analyzed")
	}
}

func TestBusinessScoutTickSurvivesScoutFailure(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	s.scoutScriptRunner = func(ctx context.Context, script string, args ...string) (string, string, error) {
		return "", "scout boom", errors.New("exit 1")
	}
	s.businessScoutTick(context.Background()) // must not panic
}

func TestAutoRejectExcludedCurrencyLeads(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	inr := `{"canonical_id":"freelancer:7001","sources":{"api":[{"currency":{"id":104,"code":"INR"},"collected_at":"2026-12-23T00:00:00Z"}]}}`
	usd := `{"canonical_id":"freelancer:7002","sources":{"api":[{"currency":{"id":1,"code":"USD"},"collected_at":"2026-12-23T00:00:00Z"}]}}`
	writeBusinessEvidence(t, s, inr+"\n"+usd)

	rejected := s.autoRejectExcludedCurrencyLeads()
	if len(rejected) != 1 || rejected[0] != "freelancer:7001" {
		t.Fatalf("rejected = %v, want [freelancer:7001]", rejected)
	}
	tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_7001.json")
	if _, err := os.Stat(tomb); err != nil {
		t.Fatalf("INR tombstone missing: %v", err)
	}
	tombUSD := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_7002.json")
	if _, err := os.Stat(tombUSD); !os.IsNotExist(err) {
		t.Fatalf("USD lead must stay in queue: stat err=%v", err)
	}

	// Idempotent: second pass rejects nothing new.
	if again := s.autoRejectExcludedCurrencyLeads(); len(again) != 0 {
		t.Fatalf("second pass rejected %v, want none", again)
	}
}

func TestAutoRejectExcludedCurrencySkipsQuoteDrafted(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:7003")
	inr := `{"canonical_id":"freelancer:7003","sources":{"api":[{"currency":{"code":"INR"},"collected_at":"2026-12-23T00:00:00Z"}]}}`
	writeBusinessEvidence(t, s, inr)
	if rejected := s.autoRejectExcludedCurrencyLeads(); len(rejected) != 0 {
		t.Fatalf("quote_drafted lead rejected %v, drafted quotes must not auto-reject", rejected)
	}
}

func TestBusinessWatcherPassRejectsImmediatelyAtStartup(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	s.scoutScriptRunner = func(ctx context.Context, script string, args ...string) (string, string, error) {
		return `{"api":{"collected":0,"new":0,"total":0},"email":{"accepted":0,"new":0,"total":0}}`, "", nil
	}
	inr := `{"canonical_id":"freelancer:7101","sources":{"api":[{"currency":{"code":"INR"},"collected_at":"2026-12-23T00:00:00Z"}]}}`
	writeBusinessEvidence(t, s, inr)

	s.StartBusinessAwardWatcher()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_7101.json")
		if _, err := os.Stat(tomb); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("watcher startup pass did not reject the INR lead within 5s")
}
