package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"
)

func (s *Server) handleTeamDisplayNames(w http.ResponseWriter, r *http.Request) {
	team := strings.TrimSpace(r.URL.Query().Get("team"))
	if r.Method == http.MethodPut {
		var in struct {
			Team        string `json:"team"`
			MemberName  string `json:"member_name"`
			DisplayName string `json:"display_name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		team = strings.TrimSpace(in.Team)
		in.MemberName = strings.TrimSpace(in.MemberName)
		in.DisplayName = strings.TrimSpace(in.DisplayName)
		if utf8.RuneCountInString(in.DisplayName) > 64 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "display name must not exceed 64 characters"})
			return
		}
		if team == "" || in.MemberName == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team and member_name required"})
			return
		}
		res, err := s.teamCall("teams.status", map[string]any{"team": team})
		if err == nil {
			res, err = teamResult(res)
		}
		if err != nil {
			log.Printf("server: validate display-name member team=%s: %v", team, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		found := false
		members, _ := res["members"].([]any)
		for _, raw := range members {
			member, _ := raw.(map[string]any)
			if name, _ := member["name"].(string); name == in.MemberName {
				found = true
				break
			}
		}
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "immutable member not found in current roster"})
			return
		}
		if err := s.store.SetTeamDisplayName(team, in.MemberName, in.DisplayName); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save display name"})
			return
		}
	}
	if team == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team required"})
		return
	}
	aliases, err := s.store.TeamDisplayNames(team)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read display names"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"team": team, "display_names": aliases})
}
