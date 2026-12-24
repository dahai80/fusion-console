package server

import (
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type teamAttemptView struct {
	TaskID         string `json:"task_id"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	Assignee       string `json:"assignee"`
	LatestAttempt  int    `json:"latest_attempt"`
	RunStatus      string `json:"run_status"`
	EventCount     int    `json:"event_count"`
	UsageAvailable bool   `json:"usage_available"`
	TokensIn       *int64 `json:"tokens_in,omitempty"`
	TokensOut      *int64 `json:"tokens_out,omitempty"`
	Error          string `json:"error,omitempty"`
}

type teamActivityView struct {
	TaskID     string  `json:"task_id"`
	Title      string  `json:"title"`
	Attempt    int     `json:"attempt"`
	MemberName string  `json:"member_name"`
	Timestamp  *string `json:"timestamp"`
	UnixTime   float64 `json:"-"`
	Sequence   int     `json:"-"`
	Type       string  `json:"type"`
	Summary    string  `json:"summary"`
}

func teamEventTime(unix float64) *string {
	if unix <= 0 {
		return nil
	}
	formatted := time.Unix(int64(unix), 0).UTC().Format(time.RFC3339)
	return &formatted
}

func (s *Server) teamRead(method string, params map[string]any) (map[string]any, error) {
	res, err := s.teamCall(method, params)
	if err != nil {
		return nil, err
	}
	return teamResult(res)
}

func (s *Server) handleTeamOperations(w http.ResponseWriter, r *http.Request) {
	team := strings.TrimSpace(r.URL.Query().Get("team"))
	if team == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team required"})
		return
	}
	snapshot := s.pollTeam(team)
	warnings := append([]string{}, snapshot.Alerts...)
	var spend map[string]float64
	if res, err := s.teamRead("teams.spend", map[string]any{"team": team}); err != nil {
		warnings = append(warnings, "Token spend unavailable: "+err.Error())
		log.Printf("server: team operations spend team=%s: %v", team, err)
	} else {
		spend = map[string]float64{}
		for member, raw := range res {
			if member == "spend" {
				if values, ok := raw.(map[string]any); ok {
					for name, value := range values {
						if n, ok := value.(float64); ok {
							spend[name] = n
						}
					}
				}
			}
		}
	}
	aliases := map[string]string{}
	if s.store != nil {
		var err error
		aliases, err = s.store.TeamDisplayNames(team)
		if err != nil {
			warnings = append(warnings, "Display names unavailable")
			aliases = map[string]string{}
		}
	}
	tasks := snapshot.Tasks
	truncated := len(tasks) > 100
	if truncated {
		tasks = tasks[:100]
		warnings = append(warnings, "Task history exceeds 100; operations cover the first 100 only")
	}
	attempts := make([]teamAttemptView, len(tasks))
	activities := make([][]teamActivityView, len(tasks))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var warningMu sync.Mutex
	for i, task := range tasks {
		wg.Add(1)
		go func(i int, task map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			taskID, _ := task["task_id"].(string)
			if taskID == "" {
				taskID, _ = task["id"].(string)
			}
			view := teamAttemptView{TaskID: taskID}
			view.Title, _ = task["title"].(string)
			view.Status, _ = task["status"].(string)
			view.Assignee, _ = task["assignee"].(string)
			if view.Assignee == "" {
				view.Assignee, _ = task["member"].(string)
			}
			attempts[i] = view
			if taskID == "" {
				return
			}
			params := map[string]any{"team": team, "task_id": taskID}
			runs, err := s.teamRead("teams.runs_list", params)
			if err != nil {
				attempts[i].Error = err.Error()
				return
			}
			latest := map[string]any{}
			if rows, ok := runs["runs"].([]any); ok {
				for _, raw := range rows {
					row, _ := raw.(map[string]any)
					attempt := int(teamNumber(row["attempt"]))
					if attempt >= attempts[i].LatestAttempt {
						attempts[i].LatestAttempt = attempt
						latest = row
					}
				}
			}
			attempts[i].RunStatus, _ = latest["status"].(string)
			attempts[i].EventCount = int(teamNumber(latest["events"]))
			if attempts[i].LatestAttempt <= 0 {
				return
			}
			usage, err := s.teamRead("teams.run_usage", params)
			if err != nil {
				warningMu.Lock()
				warnings = append(warnings, fmt.Sprintf("Attempt usage unavailable for %s: %s", taskID, err))
				warningMu.Unlock()
			} else if rows, ok := usage["usage"].([]any); ok {
				for _, raw := range rows {
					row, _ := raw.(map[string]any)
					if int(teamNumber(row["attempt"])) != attempts[i].LatestAttempt {
						continue
					}
					values, _ := row["usage"].(map[string]any)
					attempts[i].UsageAvailable = true
					attempts[i].TokensIn = teamOptionalInt(values, "tokens_in", "prompt_tokens", "input_tokens")
					attempts[i].TokensOut = teamOptionalInt(values, "tokens_out", "completion_tokens", "output_tokens")
				}
			}
			messages, err := s.teamRead("teams.run_messages", map[string]any{"team": team, "task_id": taskID, "attempt": attempts[i].LatestAttempt})
			if err != nil {
				attempts[i].Error = err.Error()
				warningMu.Lock()
				warnings = append(warnings, fmt.Sprintf("Activity unavailable for %s: %s", taskID, err))
				warningMu.Unlock()
				return
			}
			rows, _ := messages["messages"].([]any)
			for _, raw := range rows {
				row, _ := raw.(map[string]any)
				payload, _ := row["payload"].(map[string]any)
				member, _ := payload["member"].(string)
				if member == "" {
					member = attempts[i].Assignee
				}
				kind, _ := row["type"].(string)
				summary := ""
				for _, key := range []string{"detail", "summary", "content", "text", "tool", "status"} {
					if text, ok := payload[key].(string); ok && text != "" {
						summary = text
						break
					}
				}
				if len([]rune(summary)) > 240 {
					summary = string([]rune(summary)[:240]) + "…"
				}
				unix := teamNumber(row["ts"])
				activities[i] = append(activities[i], teamActivityView{
					TaskID: taskID, Title: view.Title, Attempt: attempts[i].LatestAttempt,
					MemberName: member, Timestamp: teamEventTime(unix), UnixTime: unix,
					Sequence: int(teamNumber(row["seq"])), Type: kind, Summary: summary,
				})
			}
		}(i, task)
	}
	wg.Wait()
	activity := []teamActivityView{}
	for _, rows := range activities {
		activity = append(activity, rows...)
	}
	sort.SliceStable(activity, func(i, j int) bool {
		if activity[i].UnixTime == activity[j].UnixTime {
			return activity[i].Sequence > activity[j].Sequence
		}
		return activity[i].UnixTime > activity[j].UnixTime
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"source": "api", "fetched_at": time.Now().UTC().Format(time.RFC3339), "team": team,
		"snapshot": snapshot, "display_names": aliases, "spend": spend,
		"attempts": attempts, "activity": activity, "warnings": warnings,
	})
}

func teamNumber(value any) float64 {
	switch n := value.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}

func teamOptionalInt(values map[string]any, keys ...string) *int64 {
	for _, key := range keys {
		value, ok := values[key]
		if !ok {
			continue
		}
		switch n := value.(type) {
		case float64:
			result := int64(n)
			return &result
		case int:
			result := int64(n)
			return &result
		case int64:
			return &n
		default:
			return nil
		}
	}
	return nil
}
