package server

import (
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/dahai80/fusion-console/internal/store"
)

// weeklyReportRange resolves the [start, end) window from start/end query
// dates (YYYY-MM-DD). Dates are calendar days in the server's local time
// zone — the console runs on the user's machine, so "this week" has to mean
// their week, not UTC's. Missing values default to the last 7 days including
// today.
func weeklyReportRange(startQ, endQ string) (time.Time, time.Time, error) {
	now := time.Now()
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, 1)
	start := end.AddDate(0, 0, -7)
	if startQ != "" {
		t, err := time.ParseInLocation(time.DateOnly, startQ, time.Local)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid start %q: use YYYY-MM-DD", startQ)
		}
		start = t
	}
	if endQ != "" {
		t, err := time.ParseInLocation(time.DateOnly, endQ, time.Local)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid end %q: use YYYY-MM-DD", endQ)
		}
		end = t.AddDate(0, 0, 1) // end date is inclusive on the wire
	}
	if !start.Before(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("start must be before end")
	}
	return start, end, nil
}

// handleWeeklyReport serves GET /api/report/weekly — the deterministic
// weekly work report (issue #114): dispatch activity per worker over a date
// range, optionally filtered to selected workers.
func (s *Server) handleWeeklyReport(w http.ResponseWriter, r *http.Request) {
	start, end, err := weeklyReportRange(r.URL.Query().Get("start"), r.URL.Query().Get("end"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	user := s.auth.User(r)
	reports, err := s.store.WeeklyReport(user, start, end, r.URL.Query()["worker"])
	if err != nil {
		log.Printf("server: weekly report: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "weekly report failed"})
		return
	}
	if reports == nil {
		reports = []store.WeeklyWorkerReport{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"start":      start.Format(time.DateOnly),
		"end":        end.AddDate(0, 0, -1).Format(time.DateOnly),
		"utc_offset": start.Format("-07:00"),
		"workers":    reports,
	})
}

func weeklyTaskDay(startedAt string) string {
	t, err := time.Parse(time.RFC3339, startedAt)
	if err != nil || t.Year() < 2000 {
		return ""
	}
	return t.Local().Format("01-02") + " "
}
