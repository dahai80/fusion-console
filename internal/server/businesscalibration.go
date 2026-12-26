package server

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"
)

// businessCalibrationCategory is the per-category calibration factor the
// Python analyst consumes: cost_ratio is how many quote-currency units of
// estimated delivery cost the analyst historically wrote per USD of measured
// model spend, averaged over completed builder runs for USD-quoted leads.
type businessCalibrationCategory struct {
	Samples          int     `json:"samples"`
	CostRatio        float64 `json:"cost_ratio"`
	AvgQuote         float64 `json:"avg_quote"`
	AvgActualCostUSD float64 `json:"avg_actual_cost_usd"`
}

type businessCalibrationDoc struct {
	UpdatedAt  string                                 `json:"updated_at"`
	Categories map[string]businessCalibrationCategory `json:"categories"`
	Global     struct {
		Samples   int     `json:"samples"`
		CostRatio float64 `json:"cost_ratio"`
		AvgQuote  float64 `json:"avg_quote"`
		AvgActual float64 `json:"avg_actual_cost_usd"`
	} `json:"global"`
}

// writeBusinessCalibration recomputes business-team/calibration.json from the
// current retro rows. Only USD-quoted leads with a measured builder actual
// contribute: mixing currencies without an FX source would poison the ratio.
// Failures are logged, never fatal — calibration is advisory context.
func writeBusinessCalibration(dataDir string) error {
	doc := buildBusinessRetro(dataDir)
	perCat := map[string]*businessCalibrationCategory{}
	globalSamples := 0
	var globalRatioSum, globalQuoteSum, globalActualSum float64
	for _, row := range doc.Rows {
		if row.ActualCostUSD == nil || row.Currency != "USD" || *row.ActualCostUSD <= 0 || row.EstimatedCost <= 0 {
			continue
		}
		name := row.Category
		if name == "" {
			name = "uncategorized"
		}
		c, ok := perCat[name]
		if !ok {
			c = &businessCalibrationCategory{}
			perCat[name] = c
		}
		c.Samples++
		c.CostRatio += row.EstimatedCost / *row.ActualCostUSD
		c.AvgQuote += row.QuoteAmount
		c.AvgActualCostUSD += *row.ActualCostUSD
		globalSamples++
		globalRatioSum += row.EstimatedCost / *row.ActualCostUSD
		globalQuoteSum += row.QuoteAmount
		globalActualSum += *row.ActualCostUSD
	}
	out := businessCalibrationDoc{UpdatedAt: time.Now().UTC().Format(time.RFC3339), Categories: map[string]businessCalibrationCategory{}}
	for name, c := range perCat {
		out.Categories[name] = businessCalibrationCategory{
			Samples:          c.Samples,
			CostRatio:        c.CostRatio / float64(c.Samples),
			AvgQuote:         c.AvgQuote / float64(c.Samples),
			AvgActualCostUSD: c.AvgActualCostUSD / float64(c.Samples),
		}
	}
	out.Global.Samples = globalSamples
	if globalSamples > 0 {
		out.Global.CostRatio = globalRatioSum / float64(globalSamples)
		out.Global.AvgQuote = globalQuoteSum / float64(globalSamples)
		out.Global.AvgActual = globalActualSum / float64(globalSamples)
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(dataDir, "business-team")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "calibration.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	log.Printf("calibration: wrote %s (%d global samples, %d categories)", path, globalSamples, len(out.Categories))
	return nil
}
