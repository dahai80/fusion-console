package server

import (
	"encoding/json"
	"net/http"
)

// The operator budget filter is a business rule and lives in the
// domain-factory lead store since the 2026-12-28 boundary ruling; the console
// filter endpoints are thin GUI proxies (filter.get / filter.set) and the
// workbench read consumes the already-narrowed lead.export rows.

func (s *Server) handleTeamBusinessFiltersGet(w http.ResponseWriter, r *http.Request) {
	team := r.URL.Query().Get("team")
	if team != freelancerBusinessTeam {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team must be freelancer-business"})
		return
	}
	if s.domainFactory == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory client not configured"})
		return
	}
	res, err := s.domainFactory.filterGet()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory filter get failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"team": team, "min_budget_max": res.MinBudgetMax})
}

func (s *Server) handleTeamBusinessFiltersSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Team         string   `json:"team"`
		MinBudgetMax *float64 `json:"min_budget_max"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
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
	if s.domainFactory == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory client not configured"})
		return
	}
	res, err := s.domainFactory.filterSet(req.MinBudgetMax)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory filter set failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"team": req.Team, "min_budget_max": res.MinBudgetMax})
}
