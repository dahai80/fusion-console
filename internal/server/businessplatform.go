package server

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Platform-source lead merge: the Business workbench projects its leads from
// the local unified_leads.jsonl evidence file (written by the email scout),
// while factory-ai's platform connector ingests Freelancer search leads into
// its own lead store. This pass bridges the two: every factory-ai
// source=platform lead missing from the evidence file is fetched via
// lead.raw and appended as a platform-observed record, so platform leads
// flow through the exact same projection, analysis, quote, and bid paths as
// email leads. The factory-ai UNIQUE (source, external_ref) index and the
// evidence file's canonical_id dedup stay the authoritative dedups.

// businessPlatformEvidenceLock is the advisory lock file the email scout
// (Python fcntl.flock) takes on the evidence store; the Go merge uses the
// same flock so the two writers never interleave a read-modify-write.
const businessPlatformEvidenceLock = ".evidence-store.lock"

// businessPlatformMergePass appends every not-yet-known factory-ai platform
// lead to unified_leads.jsonl and returns how many were added. Transport
// errors are returned (the watcher logs them; a daemon outage never
// truncates or corrupts the evidence file) while per-lead failures are
// logged and skipped so one bad lead cannot block the rest.
func (s *Server) businessPlatformMergePass() (int, error) {
	rows, err := s.factoryAI.leadList()
	if err != nil {
		return 0, fmt.Errorf("platform lead merge: list: %w", err)
	}
	platform := make([]leadRow, 0, len(rows))
	for _, row := range rows {
		if row.Source == "platform" {
			platform = append(platform, row)
		}
	}
	if len(platform) == 0 {
		return 0, nil
	}
	scoutDir := filepath.Join(s.cfg.Server.DataDir, "business-team", "scout")
	evidencePath := filepath.Join(scoutDir, "unified_leads.jsonl")

	lockPath := filepath.Join(scoutDir, businessPlatformEvidenceLock)
	lockFile, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return 0, fmt.Errorf("platform lead merge: open lock: %w", err)
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return 0, fmt.Errorf("platform lead merge: flock: %w", err)
	}
	defer func() { _ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) }()

	existing, err := os.ReadFile(evidencePath)
	if err != nil && !os.IsNotExist(err) {
		return 0, fmt.Errorf("platform lead merge: read evidence: %w", err)
	}
	known := map[string]bool{}
	for _, line := range strings.Split(string(existing), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record struct {
			CanonicalID string `json:"canonical_id"`
		}
		if json.Unmarshal([]byte(line), &record) == nil && record.CanonicalID != "" {
			known[record.CanonicalID] = true
		}
	}

	added := make([]string, 0, len(platform))
	for _, row := range platform {
		if row.ExternalRef == "" || known[row.ExternalRef] {
			continue
		}
		raw, err := s.factoryAI.leadRaw(row.ID)
		if err != nil {
			log.Printf("server: platform lead merge: raw fetch failed lead=%s ref=%s: %v", row.ID, row.ExternalRef, err)
			continue
		}
		line, err := businessPlatformEvidenceLine(row, raw)
		if err != nil {
			log.Printf("server: platform lead merge: map failed lead=%s ref=%s: %v", row.ID, row.ExternalRef, err)
			continue
		}
		added = append(added, line)
		known[row.ExternalRef] = true
	}
	if len(added) == 0 {
		return 0, nil
	}

	content := string(existing)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	for _, line := range added {
		content += line + "\n"
	}
	tmp := evidencePath + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return 0, fmt.Errorf("platform lead merge: write temp: %w", err)
	}
	if err := os.Rename(tmp, evidencePath); err != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("platform lead merge: replace evidence: %w", err)
	}
	log.Printf("server: platform lead merge appended %d lead(s)", len(added))
	return len(added), nil
}

// businessPlatformEvidenceLine maps one factory-ai platform lead plus its
// raw Freelancer project payload onto a unified evidence record. The raw
// payload carries the budget/currency/description the projection and the
// budget auto-reject need; a payload without an id fails closed (the
// canonical id is the dedup key half).
func businessPlatformEvidenceLine(row leadRow, payload leadRawResult) (string, error) {
	var proj struct {
		ID                 int64   `json:"id"`
		Title              string  `json:"title"`
		Description        *string `json:"description"`
		PreviewDescription *string `json:"preview_description"`
		Submitdate         int64   `json:"submitdate"`
		Status             string  `json:"status"`
		Budget             struct {
			Minimum float64 `json:"minimum"`
			Maximum float64 `json:"maximum"`
		} `json:"budget"`
		Currency struct {
			Code string `json:"code"`
		} `json:"currency"`
		BidStats *struct {
			BidCount float64 `json:"bid_count"`
			BidAvg   float64 `json:"bid_avg"`
		} `json:"bid_stats"`
	}
	if err := json.Unmarshal([]byte(payload.Raw), &proj); err != nil {
		return "", fmt.Errorf("decode raw payload: %w", err)
	}
	if proj.ID == 0 {
		// The connector stores the mapping wrapper {"kind":"project",
		// "project":{...}}; unwrap it before failing closed.
		var wrapper struct {
			Kind    string          `json:"kind"`
			Project json.RawMessage `json:"project"`
		}
		if json.Unmarshal([]byte(payload.Raw), &wrapper) == nil && wrapper.Kind == "project" && len(wrapper.Project) > 0 {
			if err := json.Unmarshal(wrapper.Project, &proj); err != nil {
				return "", fmt.Errorf("decode wrapped raw payload: %w", err)
			}
		}
	}
	if proj.ID == 0 {
		return "", fmt.Errorf("raw payload has no project id")
	}
	title := strings.TrimSpace(row.Title)
	if title == "" {
		title = strings.TrimSpace(proj.Title)
	}
	if title == "" {
		return "", fmt.Errorf("lead and payload both carry an empty title")
	}
	record := map[string]any{
		"canonical_id":  row.ExternalRef,
		"project_id":    proj.ID,
		"title":         title,
		"collected_at":  row.CreatedAt,
		"first_seen_at": row.CreatedAt,
		"sources": map[string]any{
			"platform": []map[string]any{{
				"source":       "factory-ai",
				"lead_id":      row.ID,
				"raw_sha256":   payload.RawSHA256,
				"collected_at": row.CreatedAt,
			}},
		},
	}
	if proj.Description != nil && strings.TrimSpace(*proj.Description) != "" {
		record["description"] = *proj.Description
	} else if proj.PreviewDescription != nil && strings.TrimSpace(*proj.PreviewDescription) != "" {
		record["description"] = *proj.PreviewDescription
	}
	if proj.Budget.Minimum > 0 || proj.Budget.Maximum > 0 {
		budget := map[string]any{}
		if proj.Budget.Minimum > 0 {
			budget["minimum"] = proj.Budget.Minimum
		}
		if proj.Budget.Maximum > 0 {
			budget["maximum"] = proj.Budget.Maximum
		}
		record["budget"] = budget
	}
	if code := strings.TrimSpace(proj.Currency.Code); code != "" {
		record["currency"] = map[string]any{"code": code}
	}
	if proj.Status != "" {
		record["status"] = proj.Status
	}
	if proj.Submitdate > 0 {
		record["time_updated"] = proj.Submitdate
	}
	if proj.BidStats != nil {
		record["bid_stats"] = map[string]any{"bid_count": proj.BidStats.BidCount, "bid_avg": proj.BidStats.BidAvg}
	}
	line, err := json.Marshal(record)
	if err != nil {
		return "", fmt.Errorf("encode record: %w", err)
	}
	return string(line), nil
}
