package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

type businessTestRole struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	Evidence   string  `json:"evidence"`
	RecordedAt *string `json:"recorded_at"`
	HumanGate  string  `json:"human_gate"`
	Artifact   *string `json:"artifact"`
}

type businessResponse struct {
	Source    string             `json:"source"`
	Team      string             `json:"team"`
	FetchedAt string             `json:"fetched_at"`
	Total     int                `json:"total"`
	Returned  int                `json:"returned"`
	Offset    int                `json:"offset"`
	Limit     int                `json:"limit"`
	Truncated bool               `json:"truncated"`
	Leads     []businessTestLead `json:"leads"`
	Roles     []businessTestRole `json:"roles"`
	Cards     []struct {
		Role  string `json:"role"`
		Count int    `json:"count"`
	} `json:"cards"`
	StageCounts    map[string]int `json:"stage_counts,omitempty"`
	StageTotal     int            `json:"stage_total,omitempty"`
	Warnings       []string       `json:"warnings"`
	HiddenByFilter int            `json:"hidden_by_filter"`
	RingHealth     *struct {
		State               string `json:"state"`
		ConsecutiveFailures int    `json:"consecutive_failures"`
		LastStatus          string `json:"last_status"`
		LastRunID           string `json:"last_run_id"`
		LastError           string `json:"last_error"`
		CheckedAt           string `json:"checked_at"`
	} `json:"ring_health"`
}

type businessTestLead struct {
	CanonicalID string          `json:"canonical_id"`
	Platform    string          `json:"platform"`
	Title       string          `json:"title"`
	URL         *string         `json:"url"`
	Description string          `json:"description"`
	Budget      json.RawMessage `json:"budget"`
	Currency    *string         `json:"currency"`
	CollectedAt *string         `json:"collected_at"`
	Sources     []struct {
		Kind       string  `json:"kind"`
		RawFile    *string `json:"raw_file"`
		RawSHA256  *string `json:"raw_sha256"`
		ObservedAt *string `json:"observed_at"`
	} `json:"sources"`
	Stage      string `json:"stage"`
	ProjectDir string `json:"project_dir"`
	Analysis   *struct {
		FitTier        *string  `json:"fit_tier"`
		FitScore       *float64 `json:"fit_score"`
		Recommendation *string  `json:"recommendation"`
		AnalyzedAt     *string  `json:"analyzed_at"`
	} `json:"analysis"`
	Quote *struct {
		Status       *string  `json:"status"`
		Submission   *string  `json:"submission"`
		Amount       *float64 `json:"amount"`
		Currency     *string  `json:"currency"`
		DurationDays *int64   `json:"duration_days"`
		ApprovedBy   *string  `json:"approved_by"`
		DraftedAt    *string  `json:"drafted_at"`
	} `json:"quote"`
	Rejected *struct {
		Reason    *string `json:"reason"`
		LastStage *string `json:"last_stage"`
	} `json:"rejected"`
}

func writeBusinessEvidence(t *testing.T, s *Server, lines string) string {
	t.Helper()
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(lines), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func getBusiness(t *testing.T, s *Server, cookie *http.Cookie, target string) (int, businessResponse, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var out businessResponse
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, out, w.Body.String()
}

func TestTeamBusinessRequiresAuthenticationAndTeam(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	req := httptest.NewRequest(http.MethodGet, "/api/team/business?team=freelancer-business", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d body=%s", w.Code, w.Body.String())
	}
	code, _, body := getBusiness(t, s, cookie, "/api/team/business")
	if code != http.StatusBadRequest || !strings.Contains(body, "team required") {
		t.Fatalf("missing team status=%d body=%s", code, body)
	}
}

func TestTeamBusinessMissingEvidenceIsHonestEmpty(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || out.Source != "empty" || out.Team != "freelancer-business" || len(out.Leads) != 0 {
		t.Fatalf("empty status=%d body=%s", code, body)
	}
	ids := make([]string, 0, len(out.Roles))
	for _, role := range out.Roles {
		ids = append(ids, role.ID)
		if role.Status != "not_started" || role.RecordedAt != nil || role.Artifact != nil {
			t.Fatalf("empty role inferred completion: %+v", role)
		}
		if role.ID == "bidder" && role.HumanGate != "quote_approval_required" {
			t.Fatalf("quote gate missing: %+v", role)
		}
	}
	if strings.Join(ids, ",") != "lead,scout,analyst,bidder,bid,builder,acceptor" {
		t.Fatalf("role order=%v", ids)
	}
	if _, err := time.Parse(time.RFC3339, out.FetchedAt); err != nil {
		t.Fatalf("invalid fetched_at: %v", err)
	}
}

func TestTeamBusinessProjectsCanonicalEvidenceWithoutCommercialInference(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	longDescription := strings.Repeat("需求", 1300)
	record := map[string]any{
		"canonical_id": "freelancer:12345", "project_id": 12345,
		"title": "Build a local dashboard", "description": longDescription,
		"url":      "https://www.freelancer.com/projects/example/dashboard",
		"currency": "USD", "budget": map[string]any{"minimum": 100, "maximum": 200, "currency": "USD"},
		"collected_at": "2026-12-22T10:00:00Z", "raw_file": "/private/raw.json",
		"authorization_code": "never-return", "token": "never-return",
		"quote": 2400, "revenue": 9999, "delivery_status": "accepted",
		"sources": map[string]any{
			"api":   []any{map[string]any{"collected_at": "2026-12-22T10:00:00Z", "raw_file": "raw/api-page.json", "token": "never-return"}},
			"email": []any{map[string]any{"observed_at": "2026-12-22T10:01:00Z", "raw_file": "raw/email/message.eml", "raw_sha256": strings.Repeat("a", 64), "authorization_code": "never-return"}},
		},
	}
	emailOnly := map[string]any{
		"canonical_id": "freelancer_email:one@example", "title": "Email-only project",
		"description": "No API record yet", "sources": map[string]any{
			"api": []any{}, "email": []any{map[string]any{"raw_file": "raw/email/only.eml", "raw_sha256": strings.Repeat("d", 64)}},
		},
	}
	var lines strings.Builder
	for _, item := range []map[string]any{record, emailOnly} {
		encoded, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		lines.Write(encoded)
		lines.WriteByte('\n')
	}
	path := writeBusinessEvidence(t, s, lines.String())
	if err := os.Chtimes(path, time.Date(2026, 12, 22, 10, 2, 0, 0, time.UTC), time.Date(2026, 12, 22, 10, 2, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || out.Source != "api" || len(out.Leads) != 2 || out.Total != 2 {
		t.Fatalf("projection status=%d body=%s", code, body)
	}
	lead := out.Leads[0]
	if lead.CanonicalID != "freelancer:12345" || lead.Stage != "scouted" || len(lead.Sources) != 2 || len([]rune(lead.Description)) > 2000 {
		t.Fatalf("lead projection wrong: %+v", lead)
	}
	if lead.Budget == nil || lead.Currency == nil || *lead.Currency != "USD" {
		t.Fatalf("observed commercial fields lost: %+v", lead)
	}
	for _, source := range lead.Sources {
		if source.RawFile == nil || strings.Contains(*source.RawFile, "/") {
			t.Fatalf("private path exposed: %+v", source)
		}
	}
	if out.Leads[1].CanonicalID != "freelancer_email:one@example" || len(out.Leads[1].Sources) != 1 {
		t.Fatalf("email-only identity lost: %+v", out.Leads[1])
	}
	for _, item := range out.Leads {
		if item.Platform != "Freelancer" {
			t.Fatalf("official platform not normalized: %+v", item)
		}
	}
	if out.Roles[0].Status != "recorded" || out.Roles[1].Status != "recorded" {
		t.Fatalf("lead/scout evidence not visible: %+v", out.Roles[:2])
	}
	for _, role := range out.Roles[2:] {
		if role.Status != "not_started" || role.RecordedAt != nil || role.Artifact != nil {
			t.Fatalf("downstream work inferred: %+v", role)
		}
	}
	for _, forbidden := range []string{"never-return", "authorization_code", "revenue", "delivery_status", "/private/"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("forbidden evidence %q in %s", forbidden, body)
		}
	}
}

func TestTeamBusinessMalformedLineIsPartialAndVisible(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, "{\"canonical_id\":\"freelancer:1\",\"project_id\":1,\"title\":\"Valid\",\"sources\":{\"api\":[{\"raw_file\":\"api.json\"}],\"email\":[]}}\nnot-json\n")
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || out.Source != "partial" || len(out.Leads) != 1 || len(out.Warnings) == 0 {
		t.Fatalf("malformed evidence status=%d body=%s", code, body)
	}
}

func TestTeamBusinessInvalidIdentityDoesNotVanish(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, "{\"canonical_id\":\"../../secret\",\"title\":\"Unsafe\",\"sources\":{}}\n")
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || out.Source != "partial" || len(out.Leads) != 0 || len(out.Warnings) == 0 {
		t.Fatalf("invalid identity status=%d body=%s", code, body)
	}
}

func TestTeamBusinessUnreadableEvidenceFailsVisibly(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	path := writeBusinessEvidence(t, s, "")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || out.Source != "offline" || len(out.Leads) != 0 || len(out.Warnings) == 0 {
		t.Fatalf("unreadable evidence status=%d body=%s", code, body)
	}
}

func TestTeamBusinessBoundsLeadsAndRejectsOtherTeams(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	var lines strings.Builder
	for i := 0; i < 105; i++ {
		lines.WriteString("{\"canonical_id\":\"freelancer_email:lead-")
		lines.WriteString(strings.Repeat("x", 1))
		lines.WriteString(string(rune('a' + i%26)))
		lines.WriteString(string(rune('a' + i/26)))
		lines.WriteString("\",\"title\":\"Lead\",\"sources\":{\"api\":[{\"raw_file\":\"api.json\"}],\"email\":[]}}\n")
	}
	writeBusinessEvidence(t, s, lines.String())
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	// Truncation is a normal paging state since offset/limit pagination
	// landed: no warning, source stays "api".
	if code != http.StatusOK || out.Returned != 100 || out.Total != 105 || !out.Truncated || len(out.Warnings) != 0 || out.Source != "api" {
		t.Fatalf("bound status=%d body=%s", code, body)
	}
	code, _, body = getBusiness(t, s, cookie, "/api/team/business?team=pair")
	if code != http.StatusNotFound || !strings.Contains(body, "workbench unavailable") {
		t.Fatalf("other team status=%d body=%s", code, body)
	}
}

func TestTeamBusinessPaginationReturnsAllLeads(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	var lines strings.Builder
	for i := 0; i < 105; i++ {
		lines.WriteString("{\"canonical_id\":\"freelancer_email:lead-")
		lines.WriteString(string(rune('a' + i%26)))
		lines.WriteString(string(rune('a' + i/26)))
		lines.WriteString("\",\"title\":\"Lead\",\"sources\":{\"api\":[{\"raw_file\":\"api.json\"}],\"email\":[]}}\n")
	}
	writeBusinessEvidence(t, s, lines.String())
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&offset=100&limit=100")
	if code != http.StatusOK || out.Returned != 5 || out.Total != 105 || out.Offset != 100 || out.Truncated {
		t.Fatalf("page two status=%d body=%s", code, body)
	}
	code, out, body = getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=40")
	if code != http.StatusOK || out.Returned != 40 || out.Total != 105 || out.Offset != 0 || out.Limit != 40 || !out.Truncated {
		t.Fatalf("page one status=%d body=%s", code, body)
	}
	code, out, body = getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || out.Returned != 100 || out.Total != 105 || out.Limit != 100 || !out.Truncated {
		t.Fatalf("default page status=%d body=%s", code, body)
	}
	code, _, body = getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&offset=-1")
	if code != http.StatusBadRequest {
		t.Fatalf("negative offset status=%d body=%s", code, body)
	}
	code, _, body = getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=501")
	if code != http.StatusBadRequest {
		t.Fatalf("limit above cap status=%d body=%s", code, body)
	}
}

func TestTeamBusinessDownstreamArtifactsPromoteStagesAndRoles(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	leadLine := "{\"canonical_id\":\"freelancer:777\",\"project_id\":777,\"title\":\"AI bot\",\"sources\":{\"api\":[{\"raw_file\":\"api.json\"}],\"email\":[]}}\n"
	writeBusinessEvidence(t, s, leadLine)
	analysisRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis")
	quoteRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "quotes")
	if err := os.MkdirAll(analysisRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(quoteRoot, 0700); err != nil {
		t.Fatal(err)
	}
	analysis := map[string]any{
		"schema_version": 1, "canonical_id": "freelancer:777",
		"fit_tier": "strong", "fit_score": 11, "recommendation": "proceed_to_quote_draft",
		"analyzed_at": "2026-12-22T14:00:00Z",
	}
	encoded, _ := json.Marshal(analysis)
	if err := os.WriteFile(filepath.Join(analysisRoot, "freelancer_777.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || len(out.Leads) != 1 {
		t.Fatalf("analysis read status=%d body=%s", code, body)
	}
	lead := out.Leads[0]
	if lead.Stage != "analyzed" || lead.Analysis == nil || lead.Analysis.FitTier == nil || *lead.Analysis.FitTier != "strong" {
		t.Fatalf("analysis not projected: %+v", lead)
	}
	if out.Roles[2].Status != "recorded" || out.Roles[2].Artifact == nil {
		t.Fatalf("analyst role not promoted: %+v", out.Roles[2])
	}
	for _, idx := range []int{3, 4, 5} {
		if out.Roles[idx].Status != "not_started" {
			t.Fatalf("later role inferred: %+v", out.Roles[idx])
		}
	}

	quote := map[string]any{
		"schema_version": 1, "canonical_id": "freelancer:777",
		"amount": 480.0, "currency": "USD", "duration_days": 7,
		"approved_by": "dahai", "drafted_at": "2026-12-22T14:05:00Z",
		"status": "draft_only", "submission": "not_submitted",
	}
	encoded, _ = json.Marshal(quote)
	if err := os.WriteFile(filepath.Join(quoteRoot, "freelancer_777.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}

	code, out, body = getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK {
		t.Fatalf("quote read status=%d body=%s", code, body)
	}
	lead = out.Leads[0]
	if lead.Stage != "quote_drafted" || lead.Quote == nil || lead.Quote.Amount == nil || *lead.Quote.Amount != 480.0 {
		t.Fatalf("quote not projected: %+v", lead)
	}
	if lead.Quote.Submission == nil || *lead.Quote.Submission != "not_submitted" {
		t.Fatalf("submission status wrong: %+v", lead.Quote)
	}
	if out.Roles[3].Status != "recorded" || out.Roles[3].HumanGate != "quote_approval_required" {
		t.Fatalf("bidder role not promoted with gate: %+v", out.Roles[3])
	}
	for _, idx := range []int{4, 5} {
		if out.Roles[idx].Status != "not_started" {
			t.Fatalf("builder/acceptor must remain not_started: %+v", out.Roles[idx])
		}
	}
}

func TestTeamBusinessAdvanceValidation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	cases := []struct {
		name string
		body string
		want string
	}{
		{"wrong team", `{"team":"other","stage":"analyst","lead_ids":["freelancer:1"]}`, "workbench unavailable"},
		{"bad stage", `{"team":"freelancer-business","stage":"builder","lead_ids":["freelancer:1"]}`, "stage must be"},
		{"empty ids", `{"team":"freelancer-business","stage":"analyst","lead_ids":[]}`, "lead_ids"},
		{"bad id", `{"team":"freelancer-business","stage":"analyst","lead_ids":["bogus"]}`, "invalid canonical_id"},
		{"bidder no approval", `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:1"],"amount":100,"duration_days":3,"pitch":"x"}`, "approved=true"},
		{"bidder no amount", `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:1"],"approved":true,"approved_by":"u","duration_days":3,"pitch":"x"}`, "amount"},
		{"bidder no duration", `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:1"],"approved":true,"approved_by":"u","amount":100,"pitch":"x"}`, "duration_days"},
		{"bidder no pitch", `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:1"],"approved":true,"approved_by":"u","amount":100,"duration_days":3}`, "pitch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/team/business/advance", strings.NewReader(tc.body))
			req.AddCookie(cookie)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			if w.Code == http.StatusOK {
				t.Fatalf("expected rejection for %s: %s", tc.name, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("body missing %q: %s", tc.want, w.Body.String())
			}
		})
	}
}

func TestTeamBusinessAdvanceAnalystInvokesScript(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	leadLine := "{\"canonical_id\":\"freelancer:888\",\"project_id\":888,\"title\":\"AI bot\",\"sources\":{\"api\":[{\"raw_file\":\"api.json\"}],\"email\":[]}}\n"
	writeBusinessEvidence(t, s, leadLine)
	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:888"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/advance", strings.NewReader(payload))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("analyst advance status=%d body=%s", w.Code, w.Body.String())
	}
	var resp businessAdvanceResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || resp.Results[0].CanonicalID != "freelancer:888" || resp.Results[0].Status != "analyzed" {
		t.Fatalf("advance result wrong: %+v", resp)
	}
	analysisPath := filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis", "freelancer_888.json")
	if _, err := os.Stat(analysisPath); err != nil {
		t.Fatalf("analysis file missing: %v", err)
	}
}

func TestAnalystAdvanceAutoDraftsQuoteFromSuggestion(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	// Force the rules-mode analyst: the LLM path would call the live gateway
	// (key leaks from the OS keychain on this host) and is non-hermetic.
	s.lookupGatewayKey = func(string) (string, error) { return "", nil }
	leadLine := `{"canonical_id":"freelancer:889","project_id":889,"title":"AI bot","jobs":[{"id":1,"name":"Python"}],"budget":{"minimum":1000,"maximum":2000},"bid_stats":{"bid_count":3},"sources":{"api":[{"raw_file":"api.json"}],"email":[]}}` + "\n"
	writeBusinessEvidence(t, s, leadLine)
	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:889"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/advance", strings.NewReader(payload))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("analyst advance status=%d body=%s", w.Code, w.Body.String())
	}
	_, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:889")
	raw, err := os.ReadFile(quotePath)
	if err != nil {
		t.Fatalf("quote draft missing after analyst advance: %v", err)
	}
	if !strings.Contains(string(raw), `"status":"draft"`) || !strings.Contains(string(raw), `"amount":`) {
		t.Fatalf("quote draft content wrong: %s", raw)
	}
	if stage, stageErr := s.businessLeadStageFor("freelancer:889"); stageErr != nil || stage != "quote_drafted" {
		t.Fatalf("stage = %q err=%v, want quote_drafted", stage, stageErr)
	}
}

func TestAnalystProviderEnvUsesGatewayKeyAndConfiguredModel(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(id string) (string, error) { return "test-gw-key", nil }
	s.cfg.Business.ProviderID = "gw"
	s.cfg.Business.Model = "glm-5.3-flash"
	s.cfg.Provider = []config.Provider{
		{ID: "gw", Type: "gateway", Enabled: true, BaseURL: "http://127.0.0.1:11432/v1", Model: "glm-5-default"},
	}
	env := s.analystProviderEnv()
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "FUSION_GATEWAY_URL=http://127.0.0.1:11432") {
		t.Fatalf("gateway url missing/wrong: %v", env)
	}
	if !strings.Contains(joined, "FUSION_GATEWAY_API_KEY=test-gw-key") {
		t.Fatalf("gateway key not propagated: %v", env)
	}
	if !strings.Contains(joined, "FUSION_ANALYST_MODEL=glm-5.3-flash") {
		t.Fatalf("business.model not used: %v", env)
	}
}

func TestAnalystProviderEnvFallsBackToProviderDefault(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(id string) (string, error) { return "test-gw-key", nil }
	s.cfg.Provider = []config.Provider{
		{ID: "gw", Type: "gateway", Enabled: true, BaseURL: "http://127.0.0.1:11432/v1", Model: "glm-5-default"},
	}
	env := s.analystProviderEnv()
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "FUSION_ANALYST_MODEL=glm-5-default") {
		t.Fatalf("provider default model not used: %v", env)
	}
}

func TestAnalystProviderEnvMissingKeyYieldsEmpty(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	s.lookupGatewayKey = func(id string) (string, error) { return "", os.ErrNotExist }
	env := s.analystProviderEnv()
	if len(env) != 0 {
		t.Fatalf("expected empty env when gateway key missing, got %v", env)
	}
}

func seedScoutedLead(t *testing.T, s *Server, canonicalID string) {
	t.Helper()
	var line string
	if strings.HasPrefix(canonicalID, "freelancer:") {
		pid := strings.TrimPrefix(canonicalID, "freelancer:")
		line = "{\"canonical_id\":\"" + canonicalID + "\",\"project_id\":" + pid + ",\"title\":\"AI bot\",\"sources\":{\"api\":[{\"raw_file\":\"api.json\"}],\"email\":[]}}\n"
	} else {
		line = "{\"canonical_id\":\"" + canonicalID + "\",\"title\":\"AI bot\",\"sources\":{\"api\":[],\"email\":[{\"raw_file\":\"mail.eml\"}]}}\n"
	}
	writeBusinessEvidence(t, s, line)
}

func seedAnalyzedLead(t *testing.T, s *Server, canonicalID string) {
	t.Helper()
	seedScoutedLead(t, s, canonicalID)
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	body := []byte(`{"canonical_id":"` + canonicalID + `","fit_tier":"strong","fit_score":0.9,"recommendation":"bid","summary":"s","analyzed_at":"2026-12-22T22:00:00Z","quote_suggestion":{"amount":480,"currency":"USD","duration_days":10,"pitch":"p","rationale":"r"}}`)
	if err := os.MkdirAll(filepath.Dir(analysisPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(analysisPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedAnalyzedLeadWithCost(t *testing.T, s *Server, canonicalID string, amount, cost float64) {
	t.Helper()
	seedScoutedLead(t, s, canonicalID)
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	body := []byte(`{"canonical_id":"` + canonicalID + `","fit_tier":"strong","fit_score":0.9,"recommendation":"bid","summary":"s","analyzed_at":"2026-12-22T22:00:00Z","quote_suggestion":{"amount":` + strconv.FormatFloat(amount, 'f', -1, 64) + `,"estimated_cost":` + strconv.FormatFloat(cost, 'f', -1, 64) + `,"currency":"USD","duration_days":10,"pitch":"p","rationale":"r"}}`)
	if err := os.MkdirAll(filepath.Dir(analysisPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(analysisPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedQuoteDraftedLead(t *testing.T, s *Server, canonicalID string) {
	t.Helper()
	seedAnalyzedLead(t, s, canonicalID)
	_, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	body := []byte(`{"canonical_id":"` + canonicalID + `","status":"draft_only","amount":480,"currency":"USD","duration_days":10,"pitch":"p","approved_by":"dahai","drafted_at":"2026-12-22T22:01:00Z"}`)
	if err := os.MkdirAll(filepath.Dir(quotePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(quotePath, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func postBusinessJSON(t *testing.T, s *Server, cookie *http.Cookie, target string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestReadBusinessAnalysisPassesEstimatedCost(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedAnalyzedLeadWithCost(t, s, "freelancer:40877696", 480, 150)
	analysis := readBusinessAnalysis(s.cfg.Server.DataDir, "freelancer:40877696")
	if analysis == nil || analysis.QuoteSuggestion == nil {
		t.Fatal("analysis or quote_suggestion missing")
	}
	if analysis.QuoteSuggestion.EstimatedCost == nil || *analysis.QuoteSuggestion.EstimatedCost != 150 {
		t.Fatalf("estimated_cost = %v, want 150", analysis.QuoteSuggestion.EstimatedCost)
	}
}

func TestReadBusinessAnalysisEstimatedCostOptional(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedAnalyzedLead(t, s, "freelancer:40877696")
	analysis := readBusinessAnalysis(s.cfg.Server.DataDir, "freelancer:40877696")
	if analysis == nil || analysis.QuoteSuggestion == nil {
		t.Fatal("analysis or quote_suggestion missing")
	}
	if analysis.QuoteSuggestion.EstimatedCost != nil {
		t.Fatalf("estimated_cost = %v, want nil", *analysis.QuoteSuggestion.EstimatedCost)
	}
}

func TestTeamBusinessRejectHappyPath(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_ids":["freelancer:40877696"],"reason":"budget too low","rejected_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/reject", body)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Results []struct {
			CanonicalID string `json:"canonical_id"`
			Status      string `json:"status"`
			Detail      string `json:"detail"`
		} `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 1 || out.Results[0].Status != "rejected" {
		t.Fatalf("unexpected: %+v", out)
	}
	r, err := readBusinessRejectTombstone(s.cfg.Server.DataDir, "freelancer:40877696")
	if err != nil || r == nil || r.Reason != "budget too low" {
		t.Fatalf("tombstone: r=%v err=%v", r, err)
	}
}

func TestTeamBusinessRejectSkipsWrongStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedScoutedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_ids":["freelancer:40877696"],"reason":"nope","rejected_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/reject", body)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Results) == 0 || out.Results[0].Status != "skipped" {
		t.Fatalf("expected skipped, got %+v", out)
	}
}

func TestTeamBusinessRejectIsIdempotent(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_ids":["freelancer:40877696"],"reason":"first","rejected_by":"dahai"}`
	postBusinessJSON(t, s, cookie, "/api/team/business/reject", body)
	body2 := `{"team":"freelancer-business","lead_ids":["freelancer:40877696"],"reason":"second","rejected_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/reject", body2)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Results) == 0 || out.Results[0].Status != "already_rejected" {
		t.Fatalf("expected already_rejected, got %+v", out)
	}
}

func TestTeamBusinessReworkWrongStageReturns400(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_id":"freelancer:40877696","reason":"redo","reworked_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/rework", body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamBusinessReworkHappyPath(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_id":"freelancer:40877696","reason":"redo","reworked_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/rework", body)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	analysis, quote := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:40877696")
	if _, err := os.Stat(analysis); !os.IsNotExist(err) {
		t.Fatalf("analysis should be cleared, err=%v", err)
	}
	if _, err := os.Stat(quote); !os.IsNotExist(err) {
		t.Fatalf("quote should be cleared, err=%v", err)
	}
	root := businessHistoryRoot(s.cfg.Server.DataDir, "freelancer:40877696")
	if _, err := os.Stat(filepath.Join(root, "v001", "rework.json")); err != nil {
		t.Fatalf("rework audit missing: %v", err)
	}
}

func TestTeamBusinessAnalystArchivesBeforeOverwrite(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:888")
	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:888"]}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/advance", payload)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	root := businessHistoryRoot(s.cfg.Server.DataDir, "freelancer:888")
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected archived version, entries=%d err=%v", len(entries), err)
	}
}

func TestTeamBusinessAnalystRefusesRejectedLead(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:888")
	if err := writeBusinessRejectTombstone(s.cfg.Server.DataDir, "freelancer:888", "dahai", "nope", "analyzed", "v001"); err != nil {
		t.Fatal(err)
	}
	payload := `{"team":"freelancer-business","stage":"analyst","lead_ids":["freelancer:888"]}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/advance", payload)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamBusinessBidderRefusesRejectedLead(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:888")
	if err := writeBusinessRejectTombstone(s.cfg.Server.DataDir, "freelancer:888", "dahai", "nope", "analyzed", "v001"); err != nil {
		t.Fatal(err)
	}
	payload := `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:888"],"approved":true,"approved_by":"dahai","amount":100,"duration_days":3,"pitch":"x"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/advance", payload)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamBusinessBidderRejectsMissingOwnershipBeforeQuoteArchive(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.businessOwnershipNow = func() time.Time { return time.Unix(testOwnershipNow, 0).UTC() }
	seedQuoteDraftedLead(t, s, "freelancer:888")
	_, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:888")
	before, err := os.ReadFile(quotePath)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:888"],"approved":true,"approved_by":"dahai","amount":100,"duration_days":3,"pitch":"x"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/advance", payload)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "ownership_missing") {
		t.Fatalf("expected ownership conflict, got %d body=%s", w.Code, w.Body.String())
	}
	after, err := os.ReadFile(quotePath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("quote changed or archived: err=%v", err)
	}
	history := filepath.Join(s.cfg.Server.DataDir, "business-team", "history", "freelancer_888")
	if entries, err := os.ReadDir(history); err == nil && len(entries) != 0 {
		t.Fatalf("quote archived despite missing ownership: %d entries", len(entries))
	}
}

func TestTeamBusinessBidderRechecksOwnershipBeforeQuoteArchive(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedQuoteDraftedLead(t, s, "freelancer:888")
	originalRequire := requireBusinessOwnershipForTest
	t.Cleanup(func() { requireBusinessOwnershipForTest = originalRequire })
	revoke := func() {
		if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{
			ResourceType: "freelancer_account",
			ResourceKey:  "freelancer:authenticated-user",
			Owner:        "test-operator",
			Epoch:        1,
		}); err != nil {
			t.Error(err)
		}
	}
	requireBusinessOwnershipForTest = func(server *Server, ctx context.Context, resourceType, resourceKey, action string) (BusinessLease, error) {
		lease, err := originalRequire(server, ctx, resourceType, resourceKey, action)
		revoke()
		return lease, err
	}
	payload := `{"team":"freelancer-business","stage":"bidder","lead_ids":["freelancer:888"],"approved":true,"approved_by":"dahai","amount":100,"duration_days":3,"pitch":"x"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/advance", payload)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "ownership_revoked") {
		t.Fatalf("expected revoked ownership conflict, got %d body=%s", w.Code, w.Body.String())
	}
}

func getBusinessJSON(t *testing.T, s *Server, cookie *http.Cookie, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestTeamBusinessHistoryListsVersions(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	postBusinessJSON(t, s, cookie, "/api/team/business/rework",
		`{"team":"freelancer-business","lead_id":"freelancer:40877696","reason":"redo","reworked_by":"dahai"}`)
	w := getBusinessJSON(t, s, cookie,
		"/api/team/business/history?team=freelancer-business&lead_id=freelancer:40877696")
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		CanonicalID string `json:"canonical_id"`
		Versions    []struct {
			Version     string `json:"version"`
			HasAnalysis bool   `json:"has_analysis"`
			HasQuote    bool   `json:"has_quote"`
			Rework      *struct {
				Reason string `json:"reason"`
			} `json:"rework"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Versions) != 1 || out.Versions[0].Version != "v001" {
		t.Fatalf("unexpected versions: %+v", out)
	}
	if !out.Versions[0].HasAnalysis || !out.Versions[0].HasQuote {
		t.Fatalf("expected both artifacts in v001: %+v", out.Versions[0])
	}
	if out.Versions[0].Rework == nil || out.Versions[0].Rework.Reason != "redo" {
		t.Fatalf("expected rework audit: %+v", out.Versions[0].Rework)
	}
}

func TestTeamBusinessHistoryEmptyWhenNoHistory(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedScoutedLead(t, s, "freelancer:40877696")
	w := getBusinessJSON(t, s, cookie,
		"/api/team/business/history?team=freelancer-business&lead_id=freelancer:40877696")
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Versions []any `json:"versions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Versions) != 0 {
		t.Fatalf("expected empty versions, got %+v", out.Versions)
	}
}

func TestTeamBusinessListIncludesRejectedCardAndStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:40877696")
	if err := writeBusinessRejectTombstone(s.cfg.Server.DataDir,
		"freelancer:40877696", "dahai", "nope", "analyzed", "v001"); err != nil {
		t.Fatal(err)
	}
	w := getBusinessJSON(t, s, cookie, "/api/team/business?team=freelancer-business")
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Cards []struct {
			Role  string `json:"role"`
			Count int    `json:"count"`
		} `json:"cards"`
		Leads []struct {
			CanonicalID string `json:"canonical_id"`
			Stage       string `json:"stage"`
			Rejected    *struct {
				Reason string `json:"reason"`
			} `json:"rejected"`
		} `json:"leads"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rejectedCard := -1
	for _, c := range out.Cards {
		if c.Role == "rejected" {
			rejectedCard = c.Count
		}
	}
	if rejectedCard != 1 {
		t.Fatalf("expected rejected card count=1, got %d (cards=%+v body=%s)", rejectedCard, out.Cards, w.Body.String())
	}
	found := false
	for _, l := range out.Leads {
		if l.CanonicalID == "freelancer:40877696" {
			found = true
			if l.Stage != "rejected" || l.Rejected == nil || l.Rejected.Reason != "nope" {
				t.Fatalf("lead mismatch: %+v", l)
			}
		}
	}
	if !found {
		t.Fatalf("lead not in response")
	}
}

func TestTeamBusinessRejectTraversalIDRejected(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	body := `{"team":"freelancer-business","lead_ids":["freelancer_email:../etc/passwd"],"reason":"nope","rejected_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/reject", body)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with invalid result, got %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Results) == 0 || out.Results[0].Status != "invalid" {
		t.Fatalf("expected invalid, got %+v", out)
	}
}

func TestTeamBusinessReworkTraversalIDRejected(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	body := `{"team":"freelancer-business","lead_id":"freelancer_email:a/b","reason":"nope","reworked_by":"dahai"}`
	w := postBusinessJSON(t, s, cookie, "/api/team/business/rework", body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamBusinessHistoryTraversalIDRejected(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	w := getBusinessJSON(t, s, cookie, "/api/team/business/history?team=freelancer-business&lead_id=freelancer_email%3A..%2Fetc")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamBusinessHistoryEmptyVersionsIsArray(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	w := getBusinessJSON(t, s, cookie, "/api/team/business/history?team=freelancer-business&lead_id=freelancer%3A99999999")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"versions":[]`) {
		t.Fatalf("expected versions:[], got %s", w.Body.String())
	}
}

func TestTeamBusinessConcurrentRejectIsIdempotent(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedAnalyzedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_ids":["freelancer:40877696"],"reason":"race","rejected_by":"dahai"}`
	const workers = 8
	results := make(chan string, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			w := postBusinessJSON(t, s, cookie, "/api/team/business/reject", body)
			var out struct {
				Results []struct {
					Status string `json:"status"`
				} `json:"results"`
			}
			json.Unmarshal(w.Body.Bytes(), &out)
			if len(out.Results) > 0 {
				results <- out.Results[0].Status
			} else {
				results <- "empty"
			}
		}()
	}
	wg.Wait()
	close(results)
	counts := map[string]int{}
	for status := range results {
		counts[status]++
	}
	if counts["rejected"] != 1 {
		t.Fatalf("expected exactly one 'rejected', got counts=%v", counts)
	}
	if counts["already_rejected"] != workers-1 {
		t.Fatalf("expected %d 'already_rejected', got counts=%v", workers-1, counts)
	}
}

func TestTeamBusinessConcurrentReworkSingleWinner(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	body := `{"team":"freelancer-business","lead_id":"freelancer:40877696","reason":"redo","reworked_by":"dahai"}`
	const workers = 6
	codes := make(chan int, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			w := postBusinessJSON(t, s, cookie, "/api/team/business/rework", body)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for c := range codes {
		counts[c]++
	}
	if counts[http.StatusOK] != 1 {
		t.Fatalf("expected exactly one 200, got counts=%v", counts)
	}
}

func TestBusinessRolesIncludeBidPendingStage(t *testing.T) {
	leads := []businessLead{
		{CanonicalID: "freelancer:1", Stage: "bid_submitted"},
		{CanonicalID: "freelancer:2", Stage: "quote_drafted"},
	}
	roles := businessRoles(leads)
	byID := map[string]businessRole{}
	for _, r := range roles {
		byID[r.ID] = r
	}
	bid, ok := byID["bid"]
	if !ok {
		t.Fatalf("bid role missing: %+v", roles)
	}
	if bid.Status != "recorded" {
		t.Fatalf("bid role status = %q, want recorded", bid.Status)
	}
	bidderIdx, bidIdx, builderIdx := -1, -1, -1
	for i, r := range roles {
		switch r.ID {
		case "bidder":
			bidderIdx = i
		case "bid":
			bidIdx = i
		case "builder":
			builderIdx = i
		}
	}
	if !(bidderIdx < bidIdx && bidIdx < builderIdx) {
		t.Fatalf("bid role must sit between bidder and builder: bidder=%d bid=%d builder=%d", bidderIdx, bidIdx, builderIdx)
	}
	empty := businessRoles([]businessLead{{CanonicalID: "freelancer:3", Stage: "scouted"}})
	for _, r := range empty {
		if r.ID == "bid" && r.Status == "recorded" {
			t.Fatalf("bid role recorded without any submitted bid: %+v", r)
		}
	}
}

func TestTeamBusinessPlatformSourceObservationProjects(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, "{\"canonical_id\":\"freelancer:40886237\",\"project_id\":40886237,\"title\":\"Interpretation gig\",\"budget\":{\"minimum\":100,\"maximum\":300},\"currency\":{\"code\":\"USD\"},\"sources\":{\"platform\":[{\"source\":\"domain-factory\",\"lead_id\":\"lead-platform-1\",\"raw_sha256\":\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\",\"collected_at\":\"2026-12-28T00:00:00Z\"}]}}\n")
	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || len(out.Leads) != 1 {
		t.Fatalf("platform-sourced lead status=%d body=%s", code, body)
	}
	lead := out.Leads[0]
	if lead.Platform != "Freelancer" || len(lead.Sources) != 1 || lead.Sources[0].Kind != "platform" {
		t.Fatalf("platform lead projected wrong: %+v", lead)
	}
	if lead.Sources[0].RawSHA256 == nil || *lead.Sources[0].RawSHA256 != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("platform observation hash lost: %+v", lead.Sources[0])
	}
}

func TestTeamBusinessReadsDomainFactoryLeadExport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			result = map[string]any{"rows": []map[string]any{{
				"id": "lead-x1", "source": "platform", "external_ref": "freelancer:40886500",
				"title": "Exported platform lead", "status": "intake",
				"raw_sha256":   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				"collected_at": "2026-12-28T03:00:00Z", "canonical_id": "freelancer:40886500",
				"record": map[string]any{
					"canonical_id": "freelancer:40886500", "project_id": 40886500,
					"title": "Exported platform lead", "collected_at": "2026-12-28T03:00:00Z",
					"first_seen_at": "2026-12-28T03:00:00Z",
					"description":   "Build the export projection",
					"budget":        map[string]any{"minimum": 250, "maximum": 900},
					"currency":      map[string]any{"code": "USD"},
					"sources": map[string]any{"platform": []map[string]any{{
						"source": "domain-factory", "lead_id": "lead-x1",
						"raw_sha256":   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
						"collected_at": "2026-12-28T03:00:00Z",
					}}},
				},
			}}, "hidden_count": 0}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK || len(out.Leads) != 1 {
		t.Fatalf("exported lead status=%d leads=%d body=%s", code, len(out.Leads), body)
	}
	lead := out.Leads[0]
	if lead.CanonicalID != "freelancer:40886500" || lead.Title != "Exported platform lead" {
		t.Fatalf("exported lead projected wrong: %+v", lead)
	}
	if lead.Budget == nil || !strings.Contains(string(lead.Budget), "900") {
		t.Fatalf("exported lead budget lost: %s", string(lead.Budget))
	}
	if out.Source != "api" {
		t.Fatalf("source = %q, want api for the daemon read", out.Source)
	}
}

func TestTeamBusinessStageStateReplacesLegacyStageFiles(t *testing.T) {
	// 2026-12-29 cutover: the domain-factory lead_stage_state table is the only
	// pipeline-state authority. Staged leads arrive inside the export rows
	// (with stage/analysis/quote docs annotated); console stage files are
	// retired and must not be consulted even when they still exist on disk.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			result = map[string]any{
				"rows": []map[string]any{
					{
						"id": "lead-x2", "source": "platform", "external_ref": "freelancer:40886500",
						"title": "Exported platform lead", "status": "intake",
						"canonical_id": "freelancer:40886500",
						"record": map[string]any{
							"canonical_id": "freelancer:40886500", "project_id": 40886500,
							"title": "Exported platform lead", "collected_at": "2026-12-28T03:00:00Z",
							"first_seen_at": "2026-12-28T03:00:00Z",
							"description":   "Build the export projection",
							"budget":        map[string]any{"minimum": 250, "maximum": 900},
							"currency":      map[string]any{"code": "USD"},
							"sources": map[string]any{"platform": []map[string]any{{
								"source": "domain-factory", "lead_id": "lead-x2",
								"raw_sha256":   "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
								"collected_at": "2026-12-28T03:00:00Z",
							}}},
						},
					},
					{
						"id": "lead-x1", "source": "platform", "external_ref": "freelancer:40861660",
						"title": "Legacy quoted lead", "status": "intake",
						"canonical_id": "freelancer:40861660",
						"record": map[string]any{
							"canonical_id": "freelancer:40861660", "project_id": 40861660,
							"title": "Legacy quoted lead", "collected_at": "2026-12-28T03:00:00Z",
							"budget":   map[string]any{"minimum": 100, "maximum": 200},
							"currency": map[string]any{"code": "USD"},
							"sources": map[string]any{"platform": []map[string]any{{
								"source": "domain-factory", "lead_id": "lead-x1",
								"raw_sha256":   "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
								"collected_at": "2026-12-28T03:00:00Z",
							}}},
						},
						"stage":         "quote_drafted",
						"analysis_json": `{"canonical_id":"freelancer:40861660","fit_tier":"medium","fit_score":5,"recommendation":"bid","summary":"daemon analysis","analyzed_at":"2026-12-24T02:55:49Z"}`,
						"quote_json":    `{"canonical_id":"freelancer:40861660","amount":150,"currency":"USD","duration_days":21,"drafted_at":"2026-12-24T03:00:00Z"}`,
					},
				},
				"hidden_count": 0,
			}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)
	// Stale console stage files still on disk: the projection must ignore
	// them entirely (daemon amount 150 wins over the file's 140).
	writeBusinessArtifact(t, s, "analysis", "freelancer_40861660", map[string]any{
		"canonical_id": "freelancer:40861660", "fit_tier": "weak", "fit_score": 2,
		"recommendation": "skip", "summary": "legacy analysis", "analyzed_at": "2026-12-24T02:55:49Z",
	})
	writeBusinessArtifact(t, s, "quotes", "freelancer_40861660", map[string]any{
		"canonical_id": "freelancer:40861660", "amount": 140, "currency": "USD",
		"duration_days": 21, "drafted_at": "2026-12-24T03:00:00Z",
	})

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=500")
	if code != http.StatusOK {
		t.Fatalf("read status=%d body=%s", code, body)
	}
	seen := map[string]businessTestLead{}
	for _, lead := range out.Leads {
		seen[lead.CanonicalID] = lead
	}
	exported, ok := seen["freelancer:40886500"]
	if !ok || exported.Stage != "scouted" {
		t.Fatalf("export lead missing or mistaged: %+v", exported)
	}
	if _, ok := seen["freelancer:40869999"]; ok {
		t.Fatalf("legacy snapshot-only lead must not appear: %s", body)
	}
	legacy, ok := seen["freelancer:40861660"]
	if !ok {
		t.Fatalf("staged lead vanished from the workbench: %s", body)
	}
	if legacy.Stage != "quote_drafted" {
		t.Fatalf("staged lead must keep its quote_drafted stage, got %q", legacy.Stage)
	}
	if legacy.Quote == nil || legacy.Quote.Amount == nil || *legacy.Quote.Amount != 150 {
		t.Fatalf("daemon quote doc must win over the retired stage file: %+v", legacy.Quote)
	}
	if legacy.Analysis == nil || legacy.Analysis.Recommendation == nil || *legacy.Analysis.Recommendation != "bid" {
		t.Fatalf("daemon analysis doc must win over the retired stage file: %+v", legacy.Analysis)
	}
}

func writeBusinessArtifact(t *testing.T, s *Server, dir, base string, payload map[string]any) {
	t.Helper()
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", dir, base+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestTeamBusinessLeadDispatchBindsProject(t *testing.T) {
	// Per-project ring dispatch (operator decision 2026-12-28): the Business
	// page trigger binds the lead to a domain-factory project and dispatches one
	// factory_ring run carrying project_id — the console stays a thin GUI
	// trigger, all logic lives in domain-factory/cowork.
	var dispatchParams map[string]any
	var createdLeadID string
	var listedProjects bool
	factory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
			Params struct {
				LeadID string `json:"lead_id"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			result = map[string]any{"rows": []map[string]any{{
				"id": "lead-x1", "source": "platform", "external_ref": "freelancer:40886500",
				"title": "Exported platform lead", "status": "intake",
				"raw_sha256":   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				"collected_at": "2026-12-28T03:00:00Z", "canonical_id": "freelancer:40886500",
				"record": map[string]any{
					"canonical_id": "freelancer:40886500", "project_id": 40886500,
					"title": "Exported platform lead", "collected_at": "2026-12-28T03:00:00Z",
					"first_seen_at": "2026-12-28T03:00:00Z", "description": "Build it",
					"budget":   map[string]any{"minimum": 250, "maximum": 900},
					"currency": map[string]any{"code": "USD"},
					"sources": map[string]any{"platform": []map[string]any{{
						"source": "domain-factory", "lead_id": "lead-x1",
						"raw_sha256":   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
						"collected_at": "2026-12-28T03:00:00Z",
					}}},
				},
			}}, "hidden_count": 0}
		case "project.list":
			listedProjects = true
			result = []map[string]any{}
		case "project.create":
			createdLeadID = env.Params.LeadID
			result = map[string]any{"id": "ai-9001", "code": "OP-0042", "lead_id": env.Params.LeadID, "status": "active"}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(factory.Close)

	cowork := startCoworkHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/dispatch" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			WorkflowID string         `json:"workflow_id"`
			Params     map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		dispatchParams = body.Params
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"run_id": "run-dispatch-1", "status": "queued",
			"events_url": "/api/runs/run-dispatch-1/events", "created_at": "2026-12-28T12:00:00Z",
		})
	}))
	_ = cowork

	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(factory.URL)
	s.cfg.Features.CoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.Cowork.StudioTeam = "biz"
	// synchronous outcome watcher would dial the fixture for run status; the
	// dispatch route itself must not block on polling in tests
	businessRingPollInterval = time.Millisecond
	t.Cleanup(func() { businessRingPollInterval = 5 * time.Second })

	req := httptest.NewRequest(http.MethodPost, "/api/team/business/leads/freelancer:40886500/dispatch", strings.NewReader(`{}`))
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dispatch status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		JobID     string `json:"job_id"`
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.JobID != "run-dispatch-1" || out.ProjectID != "ai-9001" {
		t.Fatalf("dispatch result = %+v body=%s", out, rec.Body.String())
	}
	if createdLeadID != "lead-x1" || !listedProjects {
		t.Fatalf("project binding calls wrong: lead=%q listed=%v", createdLeadID, listedProjects)
	}
	if dispatchParams == nil {
		t.Fatalf("cowork dispatch never received params")
	}
	if dispatchParams["project_id"] != "ai-9001" || dispatchParams["lead_id"] != "lead-x1" {
		t.Fatalf("dispatch params missing binding: %+v", dispatchParams)
	}
	if dispatchParams["project_ref"] != "freelancer:40886500" || dispatchParams["studio_team"] != "biz" {
		t.Fatalf("dispatch params missing ref/team: %+v", dispatchParams)
	}
}

func TestTeamBusinessLeadDispatchUnknownLeadFailsVisible(t *testing.T) {
	factory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		if env.Method == "lead.export" {
			result = map[string]any{"rows": []map[string]any{}, "hidden_count": 0}
		} else {
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(factory.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(factory.URL)
	s.cfg.Features.CoworkDispatch = true
	s.cfg.Cowork.BusinessWorkflowID = "factory_ring"
	s.cfg.Cowork.StudioTeam = "biz"
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/leads/freelancer:00000000/dispatch", strings.NewReader(`{}`))
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown lead status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestTeamBusinessGatesPendingProxiesFactoryApprovals(t *testing.T) {
	// G1 approval records live in the domain-factory approval store (operator
	// architecture 2026-12-28): the Business card reads approval.list and
	// decides via approval.decide (CAS rowid). The console is still a thin
	// proxy — no approval state stored console-side.
	var decided struct {
		ID       int64
		Decision string
	}
	factory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "approval.list":
			result = map[string]any{"approvals": []map[string]any{
				{
					"id": 41, "ref": "apr-1", "subject_type": "g1_quote",
					"subject_hash": "abc", "action": "quote-approve",
					"status": "pending", "requested_at": "2026-12-28T12:00:00Z",
				},
				{
					"id": 42, "ref": "apr-2", "subject_type": "g1_quote",
					"subject_hash": "def", "action": "quote-approve",
					"status": "approved", "requested_at": "2026-12-28T11:00:00Z",
					"decided_at": "2026-12-28T11:05:00Z",
				},
				{
					"id": 43, "ref": "apr-3", "subject_type": "artifact",
					"subject_hash": "ghi", "action": "award",
					"status": "pending", "requested_at": "2026-12-28T10:00:00Z",
				},
			}, "count": 3}
		case "approval.decide":
			var params struct {
				ID       int64  `json:"id"`
				Decision string `json:"decision"`
			}
			_ = json.Unmarshal(env.Params, &params)
			decided.ID = params.ID
			decided.Decision = params.Decision
			result = map[string]any{"id": params.ID, "decision": params.Decision}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(factory.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(factory.URL)

	req := httptest.NewRequest(http.MethodGet, "/api/team/business/gates/pending", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("gates pending status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Approvals []struct {
			ID          int64  `json:"id"`
			SubjectHash string `json:"subject_hash"`
			Action      string `json:"action"`
			Status      string `json:"status"`
			RequestedAt string `json:"requested_at"`
		} `json:"approvals"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Approvals) != 1 || out.Approvals[0].ID != 41 || out.Approvals[0].Status != "pending" {
		t.Fatalf("pending filter wrong: %+v", out.Approvals)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/team/business/gates/41/decide", strings.NewReader(`{"decision":"approve"}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("decide status=%d body=%s", rec.Code, rec.Body.String())
	}
	if decided.ID != 41 || decided.Decision != "approve" {
		t.Fatalf("approval.decide params wrong: %+v", decided)
	}
}

func TestTeamBusinessGateDecideInvalidDecisionFails(t *testing.T) {
	factory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		if env.Method == "approval.decide" {
			result = map[string]any{"id": 41, "decision": "maybe"}
		} else {
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(factory.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(factory.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/team/business/gates/41/decide", strings.NewReader(`{"decision":"maybe"}`))
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid decision status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestTeamBusinessStageCountsAreGlobalNotPageScoped(t *testing.T) {
	// The Business page stage cards must count the whole lead set, not the
	// returned page: with 1092 leads and a 100-per-page response, cards 3-8
	// (rejected, quote_drafted, bid_submitted, ...) read 0 today because the
	// frontend recomputed stats over the page slice.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			rows := []map[string]any{}
			// Newest lead is scouted: it alone fills the single-lead page.
			rows = append(rows, map[string]any{
				"id": "lead-new", "source": "platform", "external_ref": "freelancer:90000001",
				"title": "Newest scouted lead", "status": "intake",
				"canonical_id": "freelancer:90000001",
				"collected_at": "2026-12-30T12:00:00Z",
				"record": map[string]any{
					"canonical_id": "freelancer:90000001", "project_id": 90000001,
					"title": "Newest scouted lead", "collected_at": "2026-12-30T12:00:00Z",
					"sources": map[string]any{"platform": []map[string]any{{
						"source": "domain-factory", "lead_id": "lead-new",
						"collected_at": "2026-12-30T12:00:00Z",
					}}},
				},
			})
			// Three rejected leads sit beyond the page: the cards must still
			// see them.
			for i := 0; i < 3; i++ {
				cid := fmt.Sprintf("freelancer:9000010%d", i)
				rows = append(rows, map[string]any{
					"id": fmt.Sprintf("lead-rej-%d", i), "source": "platform",
					"external_ref": cid,
					"title":        "Rejected lead", "status": "intake",
					"canonical_id": cid,
					"collected_at": fmt.Sprintf("2026-12-2%dT00:00:00Z", i),
					"stage":        "rejected",
					"record": map[string]any{
						"canonical_id": cid, "project_id": 90000100 + i,
						"title": "Rejected lead", "collected_at": fmt.Sprintf("2026-12-2%dT00:00:00Z", i),
						"sources": map[string]any{"platform": []map[string]any{{
							"source": "domain-factory", "lead_id": fmt.Sprintf("lead-rej-%d", i),
							"collected_at": fmt.Sprintf("2026-12-2%dT00:00:00Z", i),
						}}},
					},
				})
			}
			result = map[string]any{"rows": rows, "hidden_count": 0}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&limit=1")
	if code != http.StatusOK || len(out.Leads) != 1 {
		t.Fatalf("page read status=%d leads=%d body=%s", code, len(out.Leads), body)
	}
	if out.Leads[0].CanonicalID != "freelancer:90000001" {
		t.Fatalf("page should hold the newest lead, got %s", out.Leads[0].CanonicalID)
	}
	if out.StageCounts == nil {
		t.Fatalf("stage_counts missing from response: %s", body)
	}
	if out.StageCounts["rejected"] != 3 {
		t.Fatalf("stage_counts[rejected] = %d, want 3 (global, not page-scoped)", out.StageCounts["rejected"])
	}
	if out.StageCounts["scout"] != 1 {
		t.Fatalf("stage_counts[scout] = %d, want 1", out.StageCounts["scout"])
	}
}

func TestTeamBusinessStageFilterCoversWholeSet(t *testing.T) {
	// Clicking a stage card (Bidder = 68 quote_drafted, Bid = 7 bid_submitted)
	// filtered only the returned page, so every staged lead beyond page 1
	// vanished from the list. The stage param must filter the WHOLE lead set
	// and page over the filtered result.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.export":
			rows := []map[string]any{}
			mk := func(id, cid, ts, stage string, pid int) map[string]any {
				return map[string]any{
					"id": id, "source": "platform", "external_ref": cid,
					"title": "Lead " + id, "status": "intake",
					"canonical_id": cid, "collected_at": ts, "stage": stage,
					"record": map[string]any{
						"canonical_id": cid, "project_id": pid,
						"title": "Lead " + id, "collected_at": ts,
						"sources": map[string]any{"platform": []map[string]any{{
							"source": "domain-factory", "lead_id": id, "collected_at": ts,
						}}},
					},
				}
			}
			// 5 scouted leads are newest: they alone would fill the page.
			for i := 0; i < 5; i++ {
				rows = append(rows, mk(fmt.Sprintf("lead-s%d", i),
					fmt.Sprintf("freelancer:8000000%d", i),
					fmt.Sprintf("2026-12-30T0%d:00:00Z", i), "", 80000000+i))
			}
			// 3 quote_drafted leads sit beyond the default page size.
			for i := 0; i < 3; i++ {
				rows = append(rows, mk(fmt.Sprintf("lead-q%d", i),
					fmt.Sprintf("freelancer:8000010%d", i),
					fmt.Sprintf("2026-12-2%dT00:00:00Z", i), "quote_drafted", 80000100+i))
			}
			result = map[string]any{"rows": rows, "hidden_count": 0}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

	code, out, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business&stage=quote_drafted&limit=2")
	if code != http.StatusOK {
		t.Fatalf("status=%d body=%s", code, body)
	}
	if len(out.Leads) != 2 {
		t.Fatalf("filtered page returned %d leads, want 2 (limit): %s", len(out.Leads), body[:400])
	}
	for _, lead := range out.Leads {
		if lead.Stage != "quote_drafted" {
			t.Fatalf("unfiltered lead leaked into stage page: %+v", lead)
		}
	}
	if out.StageTotal != 3 {
		t.Fatalf("stage_total = %d, want 3 (whole-set filtered count)", out.StageTotal)
	}
	if !out.Truncated {
		t.Fatal("truncated must compare against the filtered count")
	}
}

func TestTeamBusinessGateCardsCarryLeadEvidence(t *testing.T) {
	// A G1 card with no lead evidence is undecidable: the operator would be
	// approving or rejecting blind. Cards must carry the bound lead's
	// title/budget/analysis/quote, and approvals whose project cannot be
	// resolved must be filtered out instead of rendering empty.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "approval.list":
			result = map[string]any{"approvals": []map[string]any{
				{
					"id": 401, "ref": "apr-401", "subject_type": "g1_quote",
					"subject_hash": "hash401", "action": "quote-approve",
					"status": "pending", "requested_at": "2026-12-30T10:00:00Z",
					"project_id": "proj-a",
				},
				{
					"id": 402, "ref": "apr-402", "subject_type": "g1_quote",
					"subject_hash": "hash402", "action": "quote-approve",
					"status": "pending", "requested_at": "2026-12-30T10:01:00Z",
					"project_id": "proj-missing",
				},
			}, "count": 2}
		case "project.list":
			result = []map[string]any{
				{"id": "proj-a", "lead_id": "lead-a", "code": "AI-1", "status": "active", "created_at": "2026-12-30T09:00:00Z"},
			}
		case "lead.export":
			result = map[string]any{"rows": []map[string]any{{
				"id": "lead-a", "source": "platform", "external_ref": "freelancer:82000001",
				"title": "Dashboard gig", "status": "intake",
				"canonical_id": "freelancer:82000001",
				"record": map[string]any{
					"canonical_id": "freelancer:82000001", "project_id": 82000001,
					"title":    "Dashboard gig",
					"budget":   map[string]any{"minimum": 200, "maximum": 500},
					"currency": map[string]any{"code": "USD"},
					"sources":  map[string]any{"platform": []map[string]any{{"source": "domain-factory", "lead_id": "lead-a"}}},
				},
				"analysis_json": `{"fit_tier":"strong","recommendation":"bid","summary":"Solid match"}`,
				"quote_json":    `{"amount":350,"currency":"USD","duration_days":14}`,
			}}, "hidden_count": 0}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	t.Cleanup(srv.Close)
	s, cookie := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(srv.URL)

	req := httptest.NewRequest(http.MethodGet, "/api/team/business/gates/pending", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Approvals []struct {
			ID   int64 `json:"id"`
			Lead struct {
				CanonicalID    string   `json:"canonical_id"`
				Title          string   `json:"title"`
				BudgetMin      *float64 `json:"budget_min"`
				BudgetMax      *float64 `json:"budget_max"`
				Currency       string   `json:"currency"`
				FitTier        string   `json:"fit_tier"`
				Recommendation string   `json:"recommendation"`
				QuoteAmount    *float64 `json:"quote_amount"`
			} `json:"lead"`
		} `json:"approvals"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Approvals) != 1 || out.Count != 1 {
		t.Fatalf("want 1 resolvable approval (402 filtered), got %d count=%d: %s", len(out.Approvals), out.Count, w.Body.String())
	}
	gate := out.Approvals[0]
	if gate.ID != 401 || gate.Lead.Title != "Dashboard gig" || gate.Lead.CanonicalID != "freelancer:82000001" {
		t.Fatalf("gate lead join wrong: %+v", gate)
	}
	if gate.Lead.BudgetMin == nil || *gate.Lead.BudgetMin != 200 || gate.Lead.Currency != "USD" {
		t.Fatalf("gate lead budget lost: %+v", gate.Lead)
	}
	if gate.Lead.Recommendation != "bid" || gate.Lead.QuoteAmount == nil || *gate.Lead.QuoteAmount != 350 {
		t.Fatalf("gate lead analysis/quote lost: %+v", gate.Lead)
	}
}

func TestEmptyStageCountsAsScouted(t *testing.T) {
	// Ring dispatches park gated leads at stage "" until the operator's G1
	// decision; if the empty stage matched no card the gates would be
	// invisible outside the "all" bucket (1000+ paginated rows).
	if !leadMatchesStageFilter("", "scout") {
		t.Fatal("empty stage must match the scout filter")
	}
	counts := businessStageCounts([]businessLead{{CanonicalID: "c1", Stage: ""}})
	if counts["scout"] != 1 || counts["all"] != 1 {
		t.Fatalf("empty stage counts = %v, want scout=1 all=1", counts)
	}
}
