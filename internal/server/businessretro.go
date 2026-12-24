package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// businessRetroRow is one lead's quote-vs-actual comparison: the bid as
// submitted (bid_submitted event) against the builder's measured spend
// (builder_done events, summed across rework versions).
type businessRetroRow struct {
	CanonicalID     string   `json:"canonical_id"`
	Title           string   `json:"title"`
	Category        string   `json:"category"`
	Currency        string   `json:"currency"`
	QuoteAmount     float64  `json:"quote_amount"`
	EstimatedCost   float64  `json:"estimated_cost"`
	ActualCostUSD   *float64 `json:"actual_cost_usd"`
	DurationSeconds *int     `json:"duration_seconds"`
}

type businessRetroCategory struct {
	Category      string   `json:"category"`
	Count         int      `json:"count"`
	QuoteCurrency string   `json:"quote_currency"`
	TotalQuote    float64  `json:"total_quote"`
	AvgEstimated  float64  `json:"avg_estimated_cost"`
	AvgActualUSD  *float64 `json:"avg_actual_cost_usd"`
}

type businessRetroDoc struct {
	Rows       []businessRetroRow      `json:"rows"`
	Categories []businessRetroCategory `json:"categories"`
}

// retroLeadDir is one project dir scanned for retro rows.
type retroLeadDir struct {
	canonicalID string
	dir         string
}

func listBusinessLeadDirs(dataDir string) []retroLeadDir {
	root := projectRoot(dataDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []retroLeadDir
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "freelancer_") {
			continue
		}
		pj := filepath.Join(root, e.Name(), "project.json")
		data, err := os.ReadFile(pj)
		if err != nil {
			continue
		}
		var st businessProjectState
		if json.Unmarshal(data, &st) != nil || st.CanonicalID == "" {
			continue
		}
		out = append(out, retroLeadDir{canonicalID: st.CanonicalID, dir: filepath.Join(root, e.Name())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].canonicalID < out[j].canonicalID })
	return out
}

// readBusinessRetroEvents pulls the bid and builder facts out of a project
// dir's events.jsonl. builder_done costs are summed so rework versions count
// toward the actual spend.
func readBusinessRetroEvents(dir string) (quoteAmount, estimatedCost, actualCostUSD float64, durationSeconds int, hasBid, hasActual bool) {
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return 0, 0, 0, 0, false, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev["action"] {
		case "bid_submitted":
			quoteAmount = businessRetroFloat(ev["amount"])
			estimatedCost = businessRetroFloat(ev["estimated_cost"])
			hasBid = true
		case "builder_done":
			cost := businessRetroFloat(ev["cost_usd"])
			if dur, ok := ev["duration_seconds"].(float64); ok {
				durationSeconds += int(dur)
			}
			actualCostUSD += cost
			hasActual = true
		}
	}
	return quoteAmount, estimatedCost, actualCostUSD, durationSeconds, hasBid, hasActual
}

func businessRetroFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	default:
		return 0
	}
}

// businessRetroAnalysis grabs the category (lead's primary freelancer job
// category), display title, and quote currency from the live analysis file.
func businessRetroAnalysis(dataDir, canonicalID string) (category, title, currency string) {
	analysisPath, _ := businessLiveArtifactPaths(dataDir, canonicalID)
	data, err := os.ReadFile(analysisPath)
	if err != nil {
		return "", "", ""
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return "", "", ""
	}
	title, _ = doc["title"].(string)
	if qs, ok := doc["quote_suggestion"].(map[string]any); ok {
		if c, ok := qs["currency"].(string); ok && strings.TrimSpace(c) != "" {
			currency = strings.ToUpper(strings.TrimSpace(c))
		}
	}
	if jobs, ok := doc["jobs"].([]any); ok && len(jobs) > 0 {
		if job, ok := jobs[0].(map[string]any); ok {
			if cat, ok := job["category"].(map[string]any); ok {
				category, _ = cat["name"].(string)
			}
		}
	}
	return category, title, currency
}

func (s *Server) handleTeamBusinessRetro(w http.ResponseWriter, r *http.Request) {
	doc := buildBusinessRetro(s.cfg.Server.DataDir)
	writeJSON(w, http.StatusOK, doc)
}

// buildBusinessRetro aggregates every lead dir with a submitted bid into
// per-lead rows and per-category summaries.
func buildBusinessRetro(dataDir string) businessRetroDoc {
	rows := []businessRetroRow{}
	for _, lead := range listBusinessLeadDirs(dataDir) {
		quoteAmount, estimatedCost, actualCostUSD, durationSeconds, hasBid, hasActual := readBusinessRetroEvents(lead.dir)
		if !hasBid {
			continue
		}
		category, title, currency := businessRetroAnalysis(dataDir, lead.canonicalID)
		if currency == "" {
			currency = "USD"
		}
		row := businessRetroRow{
			CanonicalID:   lead.canonicalID,
			Title:         title,
			Category:      category,
			Currency:      currency,
			QuoteAmount:   quoteAmount,
			EstimatedCost: estimatedCost,
		}
		if hasActual {
			cost := actualCostUSD
			dur := durationSeconds
			row.ActualCostUSD = &cost
			row.DurationSeconds = &dur
		}
		rows = append(rows, row)
	}

	cats := map[string]*businessRetroCategory{}
	order := []string{}
	for _, row := range rows {
		name := row.Category
		if strings.TrimSpace(name) == "" {
			name = "uncategorized"
		}
		c, ok := cats[name]
		if !ok {
			c = &businessRetroCategory{Category: name, QuoteCurrency: row.Currency}
			cats[name] = c
			order = append(order, name)
		}
		if c.QuoteCurrency != row.Currency {
			c.QuoteCurrency = "mixed"
		}
		c.Count++
		c.TotalQuote += row.QuoteAmount
		c.AvgEstimated += row.EstimatedCost
		if row.ActualCostUSD != nil {
			if c.AvgActualUSD == nil {
				v := *row.ActualCostUSD
				c.AvgActualUSD = &v
			} else {
				v := *c.AvgActualUSD + *row.ActualCostUSD
				c.AvgActualUSD = &v
			}
		}
	}
	var categories []businessRetroCategory
	for _, name := range order {
		c := cats[name]
		estimatedSum := c.AvgEstimated
		c.AvgEstimated = estimatedSum / float64(c.Count)
		if c.AvgActualUSD != nil {
			v := *c.AvgActualUSD / float64(c.Count)
			c.AvgActualUSD = &v
		}
		categories = append(categories, *c)
	}
	if categories == nil {
		categories = []businessRetroCategory{}
	}

	return businessRetroDoc{Rows: rows, Categories: categories}
}
