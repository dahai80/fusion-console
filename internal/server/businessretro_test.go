package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func seedRetroLead(t *testing.T, s *Server, canonicalID, title, category string, amount, estimatedCost float64) {
	t.Helper()
	seedAnalyzedLeadWithCost(t, s, canonicalID, amount, estimatedCost)
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	data, err := os.ReadFile(analysisPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["title"] = title
	doc["jobs"] = []any{map[string]any{
		"name":     "Proofreading",
		"category": map[string]any{"id": 12, "name": category},
	}}
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(analysisPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendRetroEvents(t *testing.T, s *Server, canonicalID, title string, bidAmount, bidCost, actualCostUSD float64, durationSeconds int) {
	t.Helper()
	dir, err := s.ensureBusinessProject(canonicalID, title, "scouted")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.appendBusinessEvent(dir, "bid_submitted", map[string]any{
		"canonical_id": canonicalID, "amount": bidAmount, "estimated_cost": bidCost,
	}); err != nil {
		t.Fatal(err)
	}
	if actualCostUSD >= 0 {
		if err := s.appendBusinessEvent(dir, "builder_done", map[string]any{
			"canonical_id": canonicalID, "cost_usd": actualCostUSD, "duration_seconds": durationSeconds,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func getBusinessRetro(t *testing.T, s *Server, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/team/business/retro", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestTeamBusinessRetroAggregatesQuoteVsActual(t *testing.T) {
	s, cookie := newTestServerWithSocket(t, "")
	seedRetroLead(t, s, "freelancer:2001", "Proofread books", "Writing & Content", 25000, 4200)
	appendRetroEvents(t, s, "freelancer:2001", "Proofread books", 25000, 4200, 1.25, 3600)
	seedRetroLead(t, s, "freelancer:2002", "Fix docs", "Writing & Content", 10000, 2000)
	appendRetroEvents(t, s, "freelancer:2002", "Fix docs", 10000, 2000, 2.5, 1800)
	seedRetroLead(t, s, "freelancer:2003", "CAD plan", "Design, Media & Architecture", 5000, 800)
	appendRetroEvents(t, s, "freelancer:2003", "CAD plan", 5000, 800, -1, 0)

	w := getBusinessRetro(t, s, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("retro status = %d, want 200, body %s", w.Code, w.Body.String())
	}
	var doc struct {
		Rows []struct {
			CanonicalID    string   `json:"canonical_id"`
			Category       string   `json:"category"`
			Currency       string   `json:"currency"`
			QuoteAmount    float64  `json:"quote_amount"`
			EstimatedCost  float64  `json:"estimated_cost"`
			ActualCostUSD  *float64 `json:"actual_cost_usd"`
			DurationSecond *int     `json:"duration_seconds"`
		} `json:"rows"`
		Categories []struct {
			Category      string   `json:"category"`
			Count         int      `json:"count"`
			QuoteCurrency string   `json:"quote_currency"`
			TotalQuote    float64  `json:"total_quote"`
			AvgEstimated  float64  `json:"avg_estimated_cost"`
			AvgActualUSD  *float64 `json:"avg_actual_cost_usd"`
		} `json:"categories"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(doc.Rows))
	}
	var row01 *float64
	var row03 *float64
	for i := range doc.Rows {
		switch doc.Rows[i].CanonicalID {
		case "freelancer:2001":
			row01 = doc.Rows[i].ActualCostUSD
			if doc.Rows[i].Category != "Writing & Content" {
				t.Fatalf("row 2001 category = %q, want Writing & Content", doc.Rows[i].Category)
			}
			if doc.Rows[i].DurationSecond == nil || *doc.Rows[i].DurationSecond != 3600 {
				t.Fatalf("row 2001 duration = %v, want 3600", doc.Rows[i].DurationSecond)
			}
		case "freelancer:2003":
			row03 = doc.Rows[i].ActualCostUSD
			if doc.Rows[i].Category != "Design, Media & Architecture" {
				t.Fatalf("row 2003 category = %q, want Design, Media & Architecture", doc.Rows[i].Category)
			}
		}
	}
	if row01 == nil || *row01 != 1.25 {
		t.Fatalf("row 2001 actual_cost_usd = %v, want 1.25", row01)
	}
	if row03 != nil {
		t.Fatalf("row 2003 has no builder run, actual_cost_usd should be null, got %v", *row03)
	}
	if len(doc.Categories) != 2 {
		t.Fatalf("categories = %d, want 2", len(doc.Categories))
	}
	for _, c := range doc.Categories {
		if c.Category == "Writing & Content" {
			if c.Count != 2 || c.QuoteCurrency != "USD" || c.TotalQuote != 35000 || c.AvgEstimated != 3100 {
				t.Fatalf("Writing & Content aggregate = %+v", c)
			}
			if c.AvgActualUSD == nil || *c.AvgActualUSD != 1.875 {
				t.Fatalf("Writing & Content avg_actual = %v, want 1.875", c.AvgActualUSD)
			}
		}
	}
}

func TestTeamBusinessRetroEmptyWhenNoBids(t *testing.T) {
	s, cookie := newTestServerWithSocket(t, "")
	w := getBusinessRetro(t, s, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("retro status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"rows":[]`) {
		t.Fatalf("expected empty rows, got %s", body)
	}
}
