package server

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// businessLeadFilters is the operator-controlled projection filter for the
// Business workbench. It hides leads from the workbench view (and the
// queue sweep); it never mutates or rejects anything on disk.
type businessLeadFilters struct {
	MinBudgetMax *float64 `json:"min_budget_max"`
}

func businessFiltersPath(dataDir string) string {
	return filepath.Join(dataDir, "business-team", "filters.json")
}

func readBusinessLeadFilters(dataDir string) businessLeadFilters {
	filters := businessLeadFilters{}
	content, err := os.ReadFile(businessFiltersPath(dataDir))
	if err != nil {
		return filters
	}
	if err := json.Unmarshal(content, &filters); err != nil {
		log.Printf("server: business lead filters unreadable, ignoring: %v", err)
	}
	return filters
}

// keep reports whether a projected lead survives the filter. Leads without
// a comparable USD budget ceiling always pass: the filter never hides what
// it cannot judge.
func (f businessLeadFilters) keep(lead businessLead) bool {
	if f.MinBudgetMax == nil {
		return true
	}
	return !f.budgetBelow(lead.Budget, lead.Currency)
}

// budgetBelow reports whether a lead's USD budget ceiling sits under the
// operator minimum. Non-USD and budget-less leads are never below.
func (f businessLeadFilters) budgetBelow(budget json.RawMessage, currency *string) bool {
	if f.MinBudgetMax == nil {
		return false
	}
	cur := ""
	if currency != nil {
		cur = strings.ToUpper(strings.TrimSpace(*currency))
	}
	if cur != "" && cur != "USD" {
		return false
	}
	if len(budget) == 0 {
		return false
	}
	var parsed struct {
		Maximum *float64 `json:"maximum"`
	}
	if err := json.Unmarshal(budget, &parsed); err != nil || parsed.Maximum == nil {
		return false
	}
	return *parsed.Maximum < *f.MinBudgetMax
}

func (s *Server) handleTeamBusinessFiltersGet(w http.ResponseWriter, r *http.Request) {
	team := r.URL.Query().Get("team")
	if team != freelancerBusinessTeam {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team must be freelancer-business"})
		return
	}
	filters := readBusinessLeadFilters(s.cfg.Server.DataDir)
	writeJSON(w, http.StatusOK, map[string]any{"team": team, "min_budget_max": filters.MinBudgetMax})
}

func (s *Server) handleTeamBusinessFiltersSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Team         string   `json:"team"`
		MinBudgetMax *float64 `json:"min_budget_max"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid filter payload"})
		return
	}
	if req.Team != freelancerBusinessTeam {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team must be freelancer-business"})
		return
	}
	if req.MinBudgetMax != nil && (*req.MinBudgetMax <= 0 || *req.MinBudgetMax > 1e9) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "min_budget_max must be a positive USD amount"})
		return
	}
	path := businessFiltersPath(s.cfg.Server.DataDir)
	if req.MinBudgetMax == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Printf("server: business lead filters clear failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "filter clear failed"})
			return
		}
	} else {
		encoded, err := json.Marshal(businessLeadFilters{MinBudgetMax: req.MinBudgetMax})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "filter encode failed"})
			return
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "filter write failed"})
			return
		}
		if err := os.WriteFile(path, encoded, 0600); err != nil {
			log.Printf("server: business lead filters write failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "filter write failed"})
			return
		}
	}
	log.Printf("server: business lead filters updated: team=%s min_budget_max=%v", req.Team, derefFloat(req.MinBudgetMax))
	writeJSON(w, http.StatusOK, map[string]any{"team": req.Team, "min_budget_max": req.MinBudgetMax})
}

func derefFloat(value *float64) any {
	if value == nil {
		return "unset"
	}
	return *value
}
