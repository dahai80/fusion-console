package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type businessScoutSummary struct {
	Collected int
	New       int
	Total     int
}

type businessScoutSourceSummary struct {
	Collected *int `json:"collected"`
	Accepted  *int `json:"accepted"`
	New       *int `json:"new"`
	Total     *int `json:"total"`
}

func aggregateScoutSummary(raw []byte, canonicalTotal int) (businessScoutSummary, error) {
	if canonicalTotal < 0 {
		return businessScoutSummary{}, fmt.Errorf("canonical total must be nonnegative")
	}
	var output struct {
		API   *businessScoutSourceSummary `json:"api"`
		Email *businessScoutSourceSummary `json:"email"`
	}
	if err := json.Unmarshal(raw, &output); err != nil {
		return businessScoutSummary{}, fmt.Errorf("decode scout summary: %w", err)
	}
	if output.API == nil || output.Email == nil {
		return businessScoutSummary{}, fmt.Errorf("combined scout run requires API and email summaries")
	}
	if output.API.Collected == nil || output.Email.Accepted == nil || output.Email.New == nil {
		return businessScoutSummary{}, fmt.Errorf("scout collected, accepted and canonical new counts are required")
	}
	if output.API.Total == nil || output.Email.Total == nil || output.API.New == nil {
		return businessScoutSummary{}, fmt.Errorf("API and email totals and API new are required")
	}
	for name, value := range map[string]int{
		"API collected":  *output.API.Collected,
		"API new":        *output.API.New,
		"API total":      *output.API.Total,
		"email accepted": *output.Email.Accepted,
		"email new":      *output.Email.New,
		"email total":    *output.Email.Total,
	} {
		if value < 0 {
			return businessScoutSummary{}, fmt.Errorf("%s must be nonnegative", name)
		}
	}
	return businessScoutSummary{
		Collected: *output.API.Collected + *output.Email.Accepted,
		New:       *output.Email.New,
		Total:     canonicalTotal,
	}, nil
}

func businessScoutCanonicalTotal(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("open unified scout evidence: %w", err)
	}
	defer file.Close()
	ids := make(map[string]struct{})
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), businessLineLimit)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var record struct {
			CanonicalID string `json:"canonical_id"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return 0, fmt.Errorf("decode unified scout evidence: %w", err)
		}
		if strings.TrimSpace(record.CanonicalID) == "" {
			return 0, fmt.Errorf("unified scout evidence has no canonical ID")
		}
		ids[record.CanonicalID] = struct{}{}
	}
	if err := scanner.Err(); err != nil {
		return 0, fmt.Errorf("read unified scout evidence: %w", err)
	}
	return len(ids), nil
}
