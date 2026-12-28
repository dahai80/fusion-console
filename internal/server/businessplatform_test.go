package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// platformMergeFixture seeds one existing email lead and a fake factory-ai
// daemon that serves lead.list (two platform rows: one already known, one
// new) and lead.raw (the verbatim Freelancer project payload).
func platformMergeFixture(t *testing.T, s *Server) {
	t.Helper()
	writeBusinessEvidence(t, s, "{\"canonical_id\":\"freelancer:40886237\",\"project_id\":40886237,\"title\":\"Known lead\",\"sources\":{\"email\":[{\"raw_file\":\"a.eml\",\"raw_sha256\":\""+strings.Repeat("b", 64)+"\",\"collected_at\":\"2026-12-27T00:00:00Z\"}]}}\n")
}

func platformFakeDaemon(rawPayload string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch env.Method {
		case "lead.list":
			result = []map[string]any{
				{"id": "lead-p1", "source": "platform", "external_ref": "freelancer:40886237", "title": "Known lead", "status": "intake", "raw_hash": strings.Repeat("b", 64), "created_at": "2026-12-28T01:00:00Z", "updated_at": "2026-12-28T01:00:00Z"},
				{"id": "lead-p2", "source": "platform", "external_ref": "freelancer:40886300", "title": "Fresh platform lead", "status": "intake", "raw_hash": strings.Repeat("c", 64), "created_at": "2026-12-28T02:00:00Z", "updated_at": "2026-12-28T02:00:00Z"},
			}
		case "lead.raw":
			var p struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(env.Params, &p)
			if p.ID != "lead-p2" {
				result = map[string]any{"error": "not found"}
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "error": map[string]any{"code": -32000, "message": "lead not found"}})
				return
			}
			result = map[string]any{"id": "lead-p2", "raw_sha256": strings.Repeat("c", 64), "raw_path": "leads/lead-p2/raw/raw.json", "raw": rawPayload}
		default:
			result = map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
}

func TestBusinessPlatformMergePassAddsNewLeads(t *testing.T) {
	raw := `{"kind":"project","project":{"id":40886300,"title":"Fresh platform lead","status":"active","submitdate":1798428445,"budget":{"minimum":250,"maximum":900},"currency":{"code":"USD"},"preview_description":"Build a dashboard","bid_stats":{"bid_count":3,"bid_avg":450.5}}}`
	srv := platformFakeDaemon(raw)
	t.Cleanup(srv.Close)
	s, _ := newTeamOperationsServer(t, "")
	platformMergeFixture(t, s)
	s.factoryAI = testFactoryAIClient(srv.URL)

	created, err := s.businessPlatformMergePass()
	if err != nil {
		t.Fatalf("merge pass: %v", err)
	}
	if created != 1 {
		t.Fatalf("created = %d, want 1 (the known lead must not duplicate)", created)
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl"))
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("evidence lines = %d, want 2", len(lines))
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &record); err != nil {
		t.Fatalf("decode new record: %v", err)
	}
	if record["canonical_id"] != "freelancer:40886300" {
		t.Fatalf("canonical = %v", record["canonical_id"])
	}
	if record["description"] != "Build a dashboard" {
		t.Fatalf("description = %v, want the preview description", record["description"])
	}
	budget, _ := record["budget"].(map[string]any)
	if budget == nil || budget["maximum"] != 900.0 {
		t.Fatalf("budget = %v, want maximum 900", record["budget"])
	}
	if record["time_updated"] != 1798428445.0 {
		t.Fatalf("time_updated = %v, want epoch 1798428445", record["time_updated"])
	}
	sources, _ := record["sources"].(map[string]any)
	observations, _ := sources["platform"].([]any)
	if len(observations) != 1 {
		t.Fatalf("platform observations = %v", sources)
	}

	// Second pass is idempotent: every row is now known.
	created, err = s.businessPlatformMergePass()
	if err != nil || created != 0 {
		t.Fatalf("second pass created=%d err=%v, want 0/nil", created, err)
	}
}

func TestBusinessPlatformMergePassDegradesWithoutDaemon(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	platformMergeFixture(t, s)
	s.factoryAI = &factoryAIClient{cfg: &config.Config{}}
	created, err := s.businessPlatformMergePass()
	if err == nil {
		t.Fatalf("merge without a reachable daemon must report the error")
	}
	if created != 0 {
		t.Fatalf("created = %d, want 0", created)
	}
}
