package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/server/freelancerapi"
)

func TestBidMissingReceiptBlocksRetry(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			posts++
			w.Write([]byte(`{"result":{"id":0,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	for attempt := range 2 {
		response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
		if attempt == 0 && (response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "outcome unknown")) {
			t.Fatalf("missing receipt status=%d body=%s", response.Code, response.Body.String())
		}
		if attempt == 1 && (response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "manual_verify_required")) {
			t.Fatalf("retry status=%d body=%s", response.Code, response.Body.String())
		}
	}
	if posts != 1 {
		t.Fatalf("missing receipt caused %d writes", posts)
	}
}

func TestBidSubmitRequiresPerProjectApproval(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	// approved flag missing entirely
	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved_by":"me","amount":100,"duration_days":3,"pitch":"hello"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "approval_required") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	// approved explicitly false
	w = postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":false,"approved_by":"me","amount":100,"duration_days":3,"pitch":"hello"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "approval_required") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestBidSubmitRejectsWrongStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	// lead exists but no quote → scouted
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40877696","project_id":40877696,"title":"X","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n")
	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"me","amount":100,"duration_days":3,"pitch":"hello"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestBidSubmitHappyPathRecordsEvidence(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok-secret-123")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"I can do this"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"bid_id":777`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := os.ReadFile(filepath.Join(dir, "bid", "receipt.json"))
	if err != nil {
		t.Fatalf("receipt missing: %v", err)
	}
	if strings.Contains(string(receipt), "tok-secret-123") {
		t.Fatal("token leaked into receipt")
	}
	if _, err := os.Stat(filepath.Join(dir, "bid", "pitch.txt")); err != nil {
		t.Fatalf("pitch missing: %v", err)
	}
	stage, found, err := s.readBusinessProjectStage("freelancer:40877696")
	if err != nil || !found || stage != "bid_submitted" {
		t.Fatalf("stage=%q found=%v err=%v", stage, found, err)
	}
	events, _ := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if !strings.Contains(string(events), `"action":"bid_submitted"`) {
		t.Errorf("bid_submitted event missing: %s", events)
	}
}

func TestBidSubmitRejectsINRBeforeProfileMutation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	profileMutations := 0
	bidWrites := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/projects/0.1/projects/40877696/" && r.URL.Query().Get("jobs") == "true":
			w.Write([]byte(`{"result":{"id":40877696,"jobs":[{"id":44,"name":"Mobile App Development"}]}}`))
		case r.URL.Path == "/api/projects/0.1/projects/40877696/":
			w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"INR"}}}`))
		case r.URL.Path == "/api/users/0.1/self/jobs/" && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
			profileMutations++
			w.Write([]byte(`{"status":"success"}`))
		case r.URL.Path == "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":13,"name":"Python"}]}}`))
		case r.URL.Path == "/api/projects/0.1/bids/" && r.Method == http.MethodPost:
			bidWrites++
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()

	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "currency") {
		t.Fatalf("INR preflight status=%d body=%s", response.Code, response.Body.String())
	}
	if profileMutations != 0 || bidWrites != 0 {
		t.Fatalf("INR preflight caused profile mutations=%d bid writes=%d", profileMutations, bidWrites)
	}
}

func TestBidReceiptPersistenceFailureDoesNotAdvanceStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bid", "receipt.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "receipt persistence failed") {
		t.Fatalf("receipt failure status=%d body=%s", response.Code, response.Body.String())
	}
	stage, found, err := s.readBusinessProjectStage("freelancer:40877696")
	if err != nil || !found || stage != "quote_drafted" {
		t.Fatalf("stage=%q found=%v err=%v after receipt failure", stage, found, err)
	}
	retry := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if retry.Code != http.StatusConflict {
		t.Fatalf("retry after receipt failure status=%d body=%s", retry.Code, retry.Body.String())
	}
}

func TestBidSubmitRecordsEstimatedCostInEvent(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var gotMilestone float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/projects/0.1/bids/" {
			writeTestFreelancerRead(t, w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		gotMilestone, _ = payload["milestone_percentage"].(float64)
		w.Write([]byte(`{"result":{"id":778,"status":"active"}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p","estimated_cost":400,"milestone_percentage":50}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	events, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events), `"estimated_cost":400`) {
		t.Errorf("estimated_cost missing from bid event: %s", events)
	}
	if gotMilestone != 50 {
		t.Errorf("milestone_percentage passed upstream = %v, want 50", gotMilestone)
	}
	// absent field must not break the request
	s2, cookie2 := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s2, "freelancer:40877696")
	installBidTestGuard(t, s2)
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.Write([]byte(`{"result":{"id":779,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv2.Close()
	restore2 := overrideFreelancerClient(s2, srv2.URL, "tok")
	defer restore2()
	w2 := postBusinessJSON(t, s2, cookie2, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("bid without estimated_cost rejected: %d %s", w2.Code, w2.Body.String())
	}
}

func TestBidSubmitBlockedBySkillPreCheck(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var bidPosted bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/":
			bidPosted = true
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
		case r.URL.Path == "/api/projects/0.1/projects/40877696/":
			w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"USD"},"jobs":[{"id":39,"name":"Data Entry"},{"id":197,"name":"Word"}]}}`))
		case r.URL.Path == "/api/users/0.1/self/":
			w.Write([]byte(`{"result":{"id":95656208,"jobs":[{"id":292,"name":"Machine Learning (ML)"}]}}`))
		default:
			w.Write([]byte(`{"result":{}}`))
		}
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"r","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Data Entry") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if bidPosted {
		t.Fatal("bid POST must not fire when the skill pre-check fails")
	}
	if stage, found, _ := s.readBusinessProjectStage("freelancer:40877696"); found && stage != "quote_drafted" {
		t.Fatalf("stage = %q after blocked bid, want quote_drafted", stage)
	}
}

func TestBidSubmitTransportFailureKeepsStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			http.Error(w, "upstream exploded", http.StatusBadGateway)
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"r","amount":100,"duration_days":1,"pitch":"p"}`)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "upstream exploded") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, found, _ := s.readBusinessProjectStage("freelancer:40877696"); found && stage != "quote_drafted" {
		t.Fatalf("stage = %q after failed bid, want quote_drafted", stage)
	}
}

func TestAwardCheckRequiresAwardedStatus(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	// active bid → stage unchanged
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" ||
			r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"r","amount":100,"duration_days":1,"pitch":"p"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("bid submit failed: %d %s", w.Code, w.Body.String())
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"bid_status":"active"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "bid_submitted" {
		t.Fatalf("stage = %q, want bid_submitted", stage)
	}

	// awarded bid → stage awarded + evidence
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"status":"awarded"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv2.Close()
	restore2 := overrideFreelancerClient(s, srv2.URL, "tok")
	defer restore2()

	w = postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"awarded"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	dir, _ := s.ensureBusinessProject("freelancer:40877696", "AI bot", "awarded")
	if _, err := os.Stat(filepath.Join(dir, "award", "api_receipt.json")); err != nil {
		t.Fatalf("award evidence missing: %v", err)
	}
}

func TestAwardCheckWrongStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d", w.Code)
	}
}

// overrideFreelancerClient points the handler seam at a test server URL.
func overrideFreelancerClient(s *Server, url, token string) func() {
	prev := newFreelancerClient
	newFreelancerClient = func(*Server) (*freelancerapi.Client, error) {
		return &freelancerapi.Client{BaseURL: url, Token: token}, nil
	}
	_ = s
	return func() { newFreelancerClient = prev }
}

func TestBidQueueRefreshRetiresClosedLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	// seedScoutedLead overwrites the evidence file, so seed all three
	// leads in one write and add the analysis/quote artifacts per lead.
	var lines strings.Builder
	for _, id := range []string{"40877696", "40882577", "40882711"} {
		lines.WriteString(`{"canonical_id":"freelancer:` + id + `","project_id":` + id + `,"title":"AI bot","sources":{"api":[{"raw_file":"api.json"}],"email":[]}}` + "\n")
	}
	writeBusinessEvidence(t, s, lines.String())
	quoteIDs := map[string]bool{"freelancer:40877696": true, "freelancer:40882577": true}
	for _, id := range []string{"freelancer:40877696", "freelancer:40882577", "freelancer:40882711"} {
		analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, id)
		if err := os.MkdirAll(filepath.Dir(analysisPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(analysisPath, []byte(`{"canonical_id":"`+id+`","fit_tier":"strong","fit_score":0.9,"recommendation":"bid","analyzed_at":"2026-12-22T22:00:00Z"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if !quoteIDs[id] {
			continue
		}
		_, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, id)
		if err := os.MkdirAll(filepath.Dir(quotePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(quotePath, []byte(`{"canonical_id":"`+id+`","status":"draft_only","amount":480,"currency":"USD","approved_by":"dahai","drafted_at":"2026-12-22T22:01:00Z"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/") {
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/projects/0.1/projects/"), "/")
			switch id {
			case "40877696":
				w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"USD"}}}`))
			case "40882577":
				w.Write([]byte(`{"result":{"id":40882577,"status":"closed","currency":{"code":"USD"}}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{"status":"error","error_code":"RestExceptionCodes.NOT_FOUND"}`))
			}
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Checked  int `json:"checked"`
		Rejected []struct {
			CanonicalID string `json:"canonical_id"`
		} `json:"rejected"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Checked != 3 || len(out.Rejected) != 2 {
		t.Fatalf("checked=%d rejected=%d body=%s", out.Checked, len(out.Rejected), w.Body.String())
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877696"); stageErr != nil || stage != "quote_drafted" {
		t.Fatalf("open lead stage = %q err=%v, want quote_drafted", stage, stageErr)
	}
	for _, id := range []string{"freelancer:40882577", "freelancer:40882711"} {
		if stage, stageErr := s.businessLeadStageFor(id); stageErr != nil || stage != "rejected" {
			t.Fatalf("%s stage = %q err=%v, want rejected", id, stage, stageErr)
		}
	}
}

func TestBidQueueRefreshAnalyzesScoutedLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	// Force rules-mode analyst (see TestAnalystAdvanceAutoDraftsQuoteFromSuggestion).
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	// Python + 1000-2000 budget + low competition: rules-mode analyst scores
	// this strong and produces a quote suggestion.
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40877701","project_id":40877701,"title":"AI bot","jobs":[{"id":1,"name":"Python"}],"budget":{"minimum":1000,"maximum":2000},"bid_stats":{"bid_count":3},"sources":{"api":[{"raw_file":"api.json"}],"email":[]}}`+"\n")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":40877701,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	t.Logf("sweep body: %s", w.Body.String())
	_, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:40877701")
	if _, err := os.Stat(quotePath); err != nil {
		t.Fatalf("scouted lead not analyzed+drafted by sweep: %v", err)
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877701"); stageErr != nil || stage != "quote_drafted" {
		t.Fatalf("stage = %q err=%v, want quote_drafted", stage, stageErr)
	}
}

func TestBidQueueRefreshRejectsSkippedAnalyses(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40877702","project_id":40877702,"title":"Logo design","sources":{"api":[{"raw_file":"api.json"}],"email":[]}}`+"\n")
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:40877702")
	if err := os.MkdirAll(filepath.Dir(analysisPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(analysisPath, []byte(`{"canonical_id":"freelancer:40877702","fit_tier":"weak","recommendation":"skip","quote_suggestion":null}`), 0o644); err != nil {
		t.Fatal(err)
	}
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":40877702,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Rejected []struct {
			CanonicalID string `json:"canonical_id"`
			Reason      string `json:"reason"`
		} `json:"rejected"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Rejected) != 1 || out.Rejected[0].CanonicalID != "freelancer:40877702" {
		t.Fatalf("rejected=%+v body=%s", out.Rejected, w.Body.String())
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877702"); stageErr != nil || stage != "rejected" {
		t.Fatalf("stage = %q err=%v, want rejected", stage, stageErr)
	}
}

func TestBidQueueRefreshDraftsQuotesForAnalyzedLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40877696","project_id":40877696,"title":"AI bot","sources":{"api":[{"raw_file":"api.json"}],"email":[]}}`+"\n")
	analysisPath, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:40877696")
	if err := os.MkdirAll(filepath.Dir(analysisPath), 0o755); err != nil {
		t.Fatal(err)
	}
	analysis := `{"canonical_id":"freelancer:40877696","fit_tier":"strong","fit_score":9,"recommendation":"proceed_to_quote_draft","quote_suggestion":{"amount":1650,"currency":"USD","duration_days":7,"estimated_cost":660,"pitch":"I can deliver this project.","rationale":"midpoint estimate"}}`
	if err := os.WriteFile(analysisPath, []byte(analysis), 0o644); err != nil {
		t.Fatal(err)
	}
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		QuotesDrafted int `json:"quotes_drafted"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.QuotesDrafted != 1 {
		t.Fatalf("quotes_drafted=%d body=%s", out.QuotesDrafted, w.Body.String())
	}
	raw, err := os.ReadFile(quotePath)
	if err != nil {
		t.Fatalf("quote draft missing: %v", err)
	}
	if !strings.Contains(string(raw), `"status":"draft"`) || !strings.Contains(string(raw), `"amount":1650`) {
		t.Fatalf("quote draft content wrong: %s", raw)
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877696"); stageErr != nil || stage != "quote_drafted" {
		t.Fatalf("stage = %q err=%v, want quote_drafted", stage, stageErr)
	}
}

func TestBidSubmitAcceptsActiveStatus(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/") {
			w.Write([]byte(`{"result":{"id":40877696,"status":"active","currency":{"code":"USD"},"jobs":[{"id":39,"name":"Data Entry"}]}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.Write([]byte(`{"result":{"id":888,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"bid_id":888`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877696"); stageErr != nil || stage != "bid_submitted" {
		t.Fatalf("stage = %q err=%v, want bid_submitted", stage, stageErr)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40877696.json")); !os.IsNotExist(err) {
		t.Fatalf("active project wrongly tombstoned: %v", err)
	}
}

func TestBidSubmitFrozenProjectNotRetired(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/") {
			w.Write([]byte(`{"result":{"id":40877696,"status":"frozen","currency":{"code":"USD"}}}`))
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877696"); stageErr != nil || stage != "quote_drafted" {
		t.Fatalf("frozen project stage = %q err=%v, want quote_drafted untouched", stage, stageErr)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40877696.json")); !os.IsNotExist(err) {
		t.Fatalf("frozen project wrongly tombstoned: %v", err)
	}
}

func TestBidSubmitAutoRejectsClosedProject(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/") {
			w.Write([]byte(`{"result":{"id":40877696,"status":"closed","currency":{"code":"USD"}}}`))
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	stage, stageErr := s.businessLeadStageFor("freelancer:40877696")
	if stageErr != nil || stage != "rejected" {
		t.Fatalf("lead stage = %q err=%v, want rejected (auto-reject on closed project)", stage, stageErr)
	}
	tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40877696.json")
	if _, err := os.Stat(tomb); err != nil {
		t.Fatalf("tombstone missing: %v", err)
	}
}

func TestBidSubmitAutoRejectsMissingProject(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40882577")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/") {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":"error","message":"Object doesn't exist","error_code":"RestExceptionCodes.NOT_FOUND"}`))
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40882577","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	stage, stageErr := s.businessLeadStageFor("freelancer:40882577")
	if stageErr != nil || stage != "rejected" {
		t.Fatalf("lead stage = %q err=%v, want rejected (auto-reject on missing project)", stage, stageErr)
	}
	tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40882577.json")
	if _, err := os.Stat(tomb); err != nil {
		t.Fatalf("tombstone missing: %v", err)
	}
}

func TestBidSubmitAutoRejectsDeletedProject(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"status":"error","message":"The specified project has been deleted.","error_code":"ProjectExceptionCodes.PROJECT_DELETED"}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "PROJECT_DELETED") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	stage, stageErr := s.businessLeadStageFor("freelancer:40877696")
	if stageErr != nil || stage != "rejected" {
		t.Fatalf("lead stage = %q err=%v, want rejected (auto-reject on deleted project)", stage, stageErr)
	}
	tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40877696.json")
	if _, err := os.Stat(tomb); err != nil {
		t.Fatalf("tombstone missing: %v", err)
	}
}

func TestBidSubmitAutoSwapsMissingProfileSkills(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	// Upstream: project requires skills 44+1031; profile has 13 (Python) and
	// 22 (Translation, droppable). Add succeeds (no platform cap hit), so
	// the swap must NOT evict anything — eviction is a cap fallback only.
	profile := map[int64]string{13: "Python", 22: "Translation", 32: "Logo Design"}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/projects/0.1/projects/40877696/" && r.Method == http.MethodGet && r.URL.Query().Get("jobs") == "true":
			w.Write([]byte(`{"result":{"id":40877696,"jobs":[{"id":44,"name":"Mobile App Development"},{"id":1031,"name":"Web Development"}]}}`))
		case r.URL.Path == "/api/projects/0.1/projects/40877696/" && r.Method == http.MethodGet:
			w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"USD"}}}`))
		case r.URL.Path == "/api/users/0.1/self/jobs/" && r.Method == http.MethodDelete:
			for _, id := range r.URL.Query()["jobs[]"] {
				n := int64(0)
				fmt.Sscanf(id, "%d", &n)
				delete(profile, n)
			}
			w.Write([]byte(`{"status":"success"}`))
		case r.URL.Path == "/api/users/0.1/self/jobs/" && r.Method == http.MethodPost:
			var body struct {
				Jobs []int64 `json:"jobs[]"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, id := range body.Jobs {
				profile[id] = "added"
			}
			w.Write([]byte(`{"status":"success"}`))
		case r.URL.Path == "/api/users/0.1/self/":
			var jobs []map[string]any
			for id, name := range profile {
				jobs = append(jobs, map[string]any{"id": id, "name": name})
			}
			w.Write([]byte(`{"result":{"id":7,"jobs":`))
			_ = json.NewEncoder(w).Encode(jobs)
			w.Write([]byte(`}}`))
		case r.URL.Path == "/api/projects/0.1/bids/":
			w.Write([]byte(`{"result":{"id":909,"status":"active"}}`))
		default:
			t.Errorf("unexpected path %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":1000,"duration_days":3,"pitch":"p"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"bid_id":909`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := profile[22]; !ok {
		t.Fatal("droppable skill 22 must stay when the add succeeds directly")
	}
	if _, ok := profile[44]; !ok {
		t.Fatal("missing skill 44 should have been added")
	}
}

func analyzedLeadLine(id int64, budgetMax int) string {
	return fmt.Sprintf(`{"canonical_id":"freelancer:%d","project_id":%d,"title":"AI bot","currency":"USD","budget":{"minimum":50,"maximum":%d},"sources":{"api":[{"raw_file":"api.json"}],"email":[]}}`+"\n", id, id, budgetMax)
}

func seedAnalyzedLeadWithBudget(t *testing.T, s *Server, id int64, budgetMax int) {
	t.Helper()
	writeBusinessEvidence(t, s, analyzedLeadLine(id, budgetMax))
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, fmt.Sprintf("freelancer:%d", id))
	if err := os.MkdirAll(filepath.Dir(analysisPath), 0o755); err != nil {
		t.Fatal(err)
	}
	analysis := fmt.Sprintf(`{"canonical_id":"freelancer:%d","fit_tier":"strong","fit_score":9,"recommendation":"proceed_to_quote_draft","quote_suggestion":{"amount":1650,"currency":"USD","duration_days":7,"estimated_cost":660,"pitch":"I can deliver this project.","rationale":"midpoint estimate"}}`, id)
	if err := os.WriteFile(analysisPath, []byte(analysis), 0o644); err != nil {
		t.Fatal(err)
	}
}

// analyzedExportRows builds lead.export rows carrying the analyzed stage
// state (the daemon annotates rows from lead_stage_state).
func analyzedExportRows(t *testing.T, lines ...string) []map[string]any {
	t.Helper()
	rows := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		row := exportRowFromLine(t, line)
		var analysis struct {
			CanonicalID string `json:"canonical_id"`
		}
		_ = json.Unmarshal([]byte(line), &analysis)
		analysisJSON := fmt.Sprintf(`{"canonical_id":"freelancer:%s","fit_tier":"strong","fit_score":9,"recommendation":"proceed_to_quote_draft","quote_suggestion":{"amount":1650,"currency":"USD","duration_days":7,"estimated_cost":660,"pitch":"I can deliver this project.","rationale":"midpoint estimate"}}`, strings.TrimPrefix(analysis.CanonicalID, "freelancer:"))
		row["stage"] = "analyzed"
		row["analysis_json"] = analysisJSON
		rows = append(rows, row)
	}
	return rows
}

// exportRowFromLine wraps a legacy evidence line as a lead.export row so
// daemon-mode fixtures carry the same record the snapshot used to.
func exportRowFromLine(t *testing.T, line string) map[string]any {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal([]byte(line), &record); err != nil {
		t.Fatal(err)
	}
	canonical, _ := record["canonical_id"].(string)
	return map[string]any{
		"id": "lead-" + canonical, "source": "platform",
		"external_ref": canonical, "canonical_id": canonical, "record": record,
	}
}

func TestBidQueueRefreshAutoRejectsLowBudgetLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	seedAnalyzedLeadWithBudget(t, s, 40877801, 200)
	seedAnalyzedLeadWithBudget(t, s, 40877802, 500)
	writeBusinessEvidence(t, s, analyzedLeadLine(40877801, 200)+analyzedLeadLine(40877802, 500))
	rows := analyzedExportRows(t,
		analyzedLeadLine(40877801, 200),
		analyzedLeadLine(40877802, 500))
	daemon := newFilterDaemonWithExport(t, rows)
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	if w := postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":300}`); w.Code != http.StatusOK {
		t.Fatalf("filters save status=%d", w.Code)
	}
	installBidTestGuard(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"result":{"id":40877802,"status":"open","currency":{"code":"USD"}}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Rejected []struct {
			CanonicalID string `json:"canonical_id"`
			Reason      string `json:"reason"`
		} `json:"rejected"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rejected) != 1 || out.Rejected[0].CanonicalID != "freelancer:40877801" || !strings.Contains(out.Rejected[0].Reason, "budget ceiling") {
		t.Fatalf("low budget lead not auto-rejected: %s", w.Body.String())
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877801"); stageErr != nil || stage != "rejected" {
		t.Fatalf("low budget lead stage = %q err=%v, want rejected", stage, stageErr)
	}
	if stage, _ := s.businessLeadStageFor("freelancer:40877802"); stage != "quote_drafted" {
		t.Fatalf("healthy lead stage = %q, want quote_drafted", stage)
	}
}

func TestBidQueueRefreshRejectsLowBudgetScoutedWithoutAnalysis(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("low-budget rejection must not call the Freelancer API")
		http.Error(w, "unexpected Freelancer API request", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(overrideFreelancerClient(s, srv.URL, "tok"))
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40877803","project_id":40877803,"title":"Small","currency":"USD","budget":{"minimum":50,"maximum":200},"sources":{"api":[{"raw_file":"api.json"}],"email":[]}}`+"\n")
	daemon := newFilterDaemonWithExport(t, []map[string]any{{
		"id": "lead-03", "source": "platform", "external_ref": "freelancer:40877803",
		"title": "Small", "canonical_id": "freelancer:40877803",
		"record": map[string]any{
			"canonical_id": "freelancer:40877803", "project_id": 40877803,
			"title": "Small", "collected_at": "2026-12-28T03:00:00Z",
			"budget":   map[string]any{"minimum": 50, "maximum": 200},
			"currency": map[string]any{"code": "USD"},
			"sources":  map[string]any{"platform": []map[string]any{{"source": "domain-factory", "lead_id": "lead-03"}}},
		},
	}})
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	if w := postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":300}`); w.Code != http.StatusOK {
		t.Fatalf("filters save status=%d", w.Code)
	}
	w := postBusinessJSON(t, s, cookie, "/api/team/business/bids/refresh-queue", `{"team":"freelancer-business"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:40877803")
	if _, err := os.Stat(analysisPath); !os.IsNotExist(err) {
		t.Fatalf("low budget scouted lead was analyzed: %v", err)
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877803"); stageErr != nil || stage != "rejected" {
		t.Fatalf("stage = %q err=%v, want rejected", stage, stageErr)
	}
}

func TestBusinessBudgetRejectPassRetiresLowBudgetLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLeadWithBudget(t, s, 40877811, 200)
	seedAnalyzedLeadWithBudget(t, s, 40877812, 500)
	writeBusinessEvidence(t, s, analyzedLeadLine(40877811, 200)+analyzedLeadLine(40877812, 500))
	rows := analyzedExportRows(t,
		analyzedLeadLine(40877811, 200),
		analyzedLeadLine(40877812, 500))
	daemon := newFilterDaemonWithExport(t, rows)
	t.Cleanup(daemon.Close)
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	if w := postBusinessJSON(t, s, cookie, "/api/team/business/filters", `{"team":"freelancer-business","min_budget_max":300}`); w.Code != http.StatusOK {
		t.Fatalf("filters save status=%d", w.Code)
	}
	if n := s.businessBudgetRejectPass(); n != 1 {
		t.Fatalf("budget reject pass count = %d, want 1", n)
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:40877811"); stageErr != nil || stage != "rejected" {
		t.Fatalf("low budget stage = %q err=%v, want rejected", stage, stageErr)
	}
	if stage, _ := s.businessLeadStageFor("freelancer:40877812"); stage != "analyzed" {
		t.Fatalf("healthy stage = %q, want analyzed", stage)
	}
	if n := s.businessBudgetRejectPass(); n != 0 {
		t.Fatalf("second pass count = %d, want 0 (idempotent)", n)
	}
}
