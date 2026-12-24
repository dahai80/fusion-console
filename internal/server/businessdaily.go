package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// businessDailyReport is the operator-facing daily digest of pipeline
// activity, all counts scoped to one UTC calendar day.
type businessDailyReport struct {
	Date             string   `json:"date"`
	NewLeads         int      `json:"new_leads"`
	QuotesSubmitted  int      `json:"quotes_submitted"`
	QuotesWon        int      `json:"quotes_won"`
	BuilderCompleted int      `json:"builder_completed"`
	LeadIDs          []string `json:"new_lead_ids"`
	BidIDs           []string `json:"quoted_lead_ids"`
	WonIDs           []string `json:"won_lead_ids"`
	BuilderIDs       []string `json:"builder_lead_ids"`
}

func businessEventsInDay(dir, day string, actions map[string]bool) ([]string, map[string]bool) {
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, nil
	}
	var ids []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		action, _ := ev["action"].(string)
		if !actions[action] {
			continue
		}
		ts, _ := ev["ts"].(string)
		if !strings.HasPrefix(ts, day+"T") && !strings.HasPrefix(ts, day+" ") {
			continue
		}
		cid, _ := ev["canonical_id"].(string)
		if cid == "" || seen[cid] {
			continue
		}
		seen[cid] = true
		ids = append(ids, cid)
	}
	return ids, seen
}

// businessEvidenceLeadDay returns the UTC day a lead first appeared in scout
// evidence. Valid first_seen_at values are immutable; legacy records fall back
// to the earliest source collection timestamp.
func businessEvidenceLeadDay(dataDir, canonicalID string) string {
	path := filepath.Join(dataDir, "business-team", "scout", "unified_leads.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	earliestFirstSeen := ""
	earliestLegacy := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		if cid, _ := record["canonical_id"].(string); cid != canonicalID {
			continue
		}
		if ts, ok := record["first_seen_at"].(string); ok && validBusinessEvidenceTimestamp(ts) {
			if earliestFirstSeen == "" || ts < earliestFirstSeen {
				earliestFirstSeen = ts
			}
			continue
		}
		sources, _ := record["sources"].(map[string]any)
		for _, group := range sources {
			rows, _ := group.([]any)
			for _, row := range rows {
				entry, _ := row.(map[string]any)
				ts, _ := entry["collected_at"].(string)
				if !validBusinessEvidenceTimestamp(ts) {
					continue
				}
				if earliestLegacy == "" || ts < earliestLegacy {
					earliestLegacy = ts
				}
			}
		}
	}
	earliest := earliestFirstSeen
	if earliest == "" {
		earliest = earliestLegacy
	}
	if len(earliest) >= 10 {
		return earliest[:10]
	}
	return ""
}

func validBusinessEvidenceTimestamp(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

// buildBusinessDailyReport aggregates one UTC day:
//   - new_leads: leads first seen in scout evidence that day, falling back to
//     the project_created event when evidence has no collected_at
//   - quotes_submitted: distinct leads with a bid_submitted event
//   - quotes_won: distinct leads with an award_detected event
//   - builder_completed: distinct leads with a builder_done event
func buildBusinessDailyReport(dataDir, day string) businessDailyReport {
	rep := businessDailyReport{Date: day, LeadIDs: []string{}, BidIDs: []string{}, WonIDs: []string{}, BuilderIDs: []string{}}
	countedBids := map[string]bool{}
	countedWins := map[string]bool{}
	countedBuilders := map[string]bool{}
	root := projectRoot(dataDir)
	entries, err := os.ReadDir(root)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "freelancer_") {
				continue
			}
			dir := filepath.Join(root, entry.Name())
			for _, spec := range []struct {
				actions map[string]bool
				counted map[string]bool
				ids     *[]string
				count   *int
			}{
				{map[string]bool{"bid_submitted": true}, countedBids, &rep.BidIDs, &rep.QuotesSubmitted},
				{map[string]bool{"award_detected": true}, countedWins, &rep.WonIDs, &rep.QuotesWon},
				{map[string]bool{"builder_done": true}, countedBuilders, &rep.BuilderIDs, &rep.BuilderCompleted},
			} {
				ids, _ := businessEventsInDay(dir, day, spec.actions)
				for _, cid := range ids {
					if spec.counted[cid] {
						continue
					}
					spec.counted[cid] = true
					*spec.count++
					*spec.ids = append(*spec.ids, cid)
				}
			}
			if ids, seen := businessEventsInDay(dir, day, map[string]bool{"project_created": true}); len(ids) > 0 {
				for _, cid := range ids {
					if seen[cid] && businessEvidenceLeadDay(dataDir, cid) == "" && !slices.Contains(rep.LeadIDs, cid) {
						rep.NewLeads++
						rep.LeadIDs = append(rep.LeadIDs, cid)
					}
				}
			}
		}
	}
	// Leads acquired that day per scout evidence, deduped against the
	// project_created fallback above.
	evidencePath := filepath.Join(dataDir, "business-team", "scout", "unified_leads.jsonl")
	data, err := os.ReadFile(evidencePath)
	if err == nil {
		counted := map[string]bool{}
		for _, id := range rep.LeadIDs {
			counted[id] = true
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var record map[string]any
			if json.Unmarshal([]byte(line), &record) != nil {
				continue
			}
			cid, _ := record["canonical_id"].(string)
			if cid == "" || counted[cid] {
				continue
			}
			if businessEvidenceLeadDay(dataDir, cid) == day {
				rep.NewLeads++
				rep.LeadIDs = append(rep.LeadIDs, cid)
			}
		}
	}
	return rep
}

// writeDailyBusinessReportFor renders the report for one UTC day into
// business-team/reports/daily-<day>.json and pushes one ntfy notification
// the first time the file is created (rewrites stay silent).
func (s *Server) writeDailyBusinessReportFor(day string) error {
	rep := buildBusinessDailyReport(s.cfg.Server.DataDir, day)
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(s.cfg.Server.DataDir, "business-team", "reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "daily-"+day+".json")
	_, statErr := os.Stat(path)
	isNew := os.IsNotExist(statErr)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	log.Printf("server: business daily report written day=%s leads=%d quotes=%d won=%d builders=%d", day, rep.NewLeads, rep.QuotesSubmitted, rep.QuotesWon, rep.BuilderCompleted)
	if isNew {
		s.notifyBusiness("daily_report", "Business daily report", fmt.Sprintf("%s: %d new lead(s), %d quote(s) submitted, %d won, %d builder run(s) finished", day, rep.NewLeads, rep.QuotesSubmitted, rep.QuotesWon, rep.BuilderCompleted))
	}
	return nil
}

func (s *Server) handleTeamBusinessDailyReport(w http.ResponseWriter, r *http.Request) {
	day := strings.TrimSpace(r.URL.Query().Get("date"))
	if day == "" {
		day = time.Now().UTC().Format("2006-01-02")
	}
	if len(day) != 10 || day[4] != '-' || day[7] != '-' {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "date must be YYYY-MM-DD"})
		return
	}
	writeJSON(w, http.StatusOK, buildBusinessDailyReport(s.cfg.Server.DataDir, day))
}
