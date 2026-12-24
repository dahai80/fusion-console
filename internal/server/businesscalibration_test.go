package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteBusinessCalibrationAggregatesUSDLedes(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedRetroLead(t, s, "freelancer:3001", "Proofread books", "Writing & Content", 25000, 4200)
	appendRetroEvents(t, s, "freelancer:3001", "Proofread books", 25000, 4200, 1.25, 3600)
	seedRetroLead(t, s, "freelancer:3002", "Fix docs", "Writing & Content", 10000, 2000)
	appendRetroEvents(t, s, "freelancer:3002", "Fix docs", 10000, 2000, 2.5, 1800)
	seedRetroLead(t, s, "freelancer:3003", "CAD plan", "Design, Media & Architecture", 5000, 800)
	appendRetroEvents(t, s, "freelancer:3003", "CAD plan", 5000, 800, -1, 0)

	if err := writeBusinessCalibration(s.cfg.Server.DataDir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "calibration.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		UpdatedAt  string `json:"updated_at"`
		Categories map[string]struct {
			Samples   int     `json:"samples"`
			CostRatio float64 `json:"cost_ratio"`
			AvgQuote  float64 `json:"avg_quote"`
			AvgActual float64 `json:"avg_actual_cost_usd"`
		} `json:"categories"`
		Global struct {
			Samples int `json:"samples"`
		} `json:"global"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	wc, ok := doc.Categories["Writing & Content"]
	if !ok {
		t.Fatalf("Writing & Content category missing: %s", string(data))
	}
	if wc.Samples != 2 || wc.CostRatio != (4200/1.25+2000/2.5)/2 {
		t.Fatalf("Writing & Content = %+v", wc)
	}
	if _, ok := doc.Categories["Design, Media & Architecture"]; ok {
		t.Fatal("category without builder actuals must not appear in calibration")
	}
	if doc.Global.Samples != 2 {
		t.Fatalf("global samples = %d, want 2", doc.Global.Samples)
	}
}

func TestWriteBusinessCalibrationSkipsNonUSDQuotes(t *testing.T) {
	s, _ := newTestServerWithSocket(t, "")
	seedRetroLead(t, s, "freelancer:4001", "INR job", "Writing & Content", 25000, 4200)
	appendRetroEvents(t, s, "freelancer:4001", "INR job", 25000, 4200, 1.25, 60)
	// seed writes quote currency USD; patch the analysis currency to INR
	analysisPath, _ := businessLiveArtifactPaths(s.cfg.Server.DataDir, "freelancer:4001")
	data, err := os.ReadFile(analysisPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["currency"] = "INR"
	if qs, ok := doc["quote_suggestion"].(map[string]any); ok {
		qs["currency"] = "INR"
	}
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(analysisPath, out, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeBusinessCalibration(s.cfg.Server.DataDir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "calibration.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Global struct {
			Samples int `json:"samples"`
		} `json:"global"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Global.Samples != 0 {
		t.Fatalf("non-USD quote must be excluded from calibration, global samples = %d", parsed.Global.Samples)
	}
}
