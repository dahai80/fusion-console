package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var businessVersionDirPattern = regexp.MustCompile(`^v(\d{3})$`)

func businessCanonicalSafe(canonicalID string) string {
	trimmed := strings.TrimSpace(canonicalID)
	if trimmed == "" {
		return ""
	}
	safe, ok := businessArtifactBasename(trimmed)
	if !ok {
		return ""
	}
	return safe
}

func businessCanonicalIDValid(canonicalID string) error {
	if canonicalID == "" {
		return fmt.Errorf("empty canonical id")
	}
	if strings.TrimSpace(canonicalID) != canonicalID {
		return fmt.Errorf("canonical id has leading/trailing whitespace")
	}
	id := canonicalID
	if len(id) > 256 {
		return fmt.Errorf("canonical id too long")
	}
	if strings.HasPrefix(id, "freelancer:") {
		suffix := strings.TrimPrefix(id, "freelancer:")
		if suffix == "" {
			return fmt.Errorf("freelancer id missing project number")
		}
		for _, ch := range suffix {
			if ch < '0' || ch > '9' {
				return fmt.Errorf("freelancer id suffix must be numeric")
			}
		}
		return nil
	}
	if strings.HasPrefix(id, "freelancer_email:") {
		suffix := strings.TrimPrefix(id, "freelancer_email:")
		if suffix == "" {
			return fmt.Errorf("freelancer_email id missing suffix")
		}
		if strings.ContainsAny(suffix, `/\`) || strings.Contains(suffix, "..") {
			return fmt.Errorf("freelancer_email suffix contains path traversal characters")
		}
		if strings.TrimSpace(suffix) != suffix {
			return fmt.Errorf("freelancer_email suffix has leading/trailing whitespace")
		}
		return nil
	}
	return fmt.Errorf("unrecognized canonical id prefix")
}

func businessHistoryRoot(consoleDir, canonicalID string) string {
	return filepath.Join(consoleDir, "business-team", "history", businessCanonicalSafe(canonicalID))
}

func businessRejectedRoot(consoleDir string) string {
	return filepath.Join(consoleDir, "business-team", "rejected")
}

func businessRejectTombstonePath(consoleDir, canonicalID string) string {
	return filepath.Join(businessRejectedRoot(consoleDir), businessCanonicalSafe(canonicalID)+".json")
}

func businessNextVersionDir(historyRoot string) (string, string, error) {
	entries, err := os.ReadDir(historyRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return "v001", filepath.Join(historyRoot, "v001"), nil
		}
		return "", "", fmt.Errorf("read history root: %w", err)
	}
	max := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m := businessVersionDirPattern.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if n > max {
			max = n
		}
	}
	next := fmt.Sprintf("v%03d", max+1)
	return next, filepath.Join(historyRoot, next), nil
}

func businessLatestVersionDir(historyRoot string) (string, string) {
	entries, err := os.ReadDir(historyRoot)
	if err != nil {
		return "", ""
	}
	max := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m := businessVersionDirPattern.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if n > max {
			max = n
		}
	}
	if max == 0 {
		return "", ""
	}
	v := fmt.Sprintf("v%03d", max)
	return v, filepath.Join(historyRoot, v)
}

func businessLiveArtifactPaths(consoleDir, canonicalID string) (string, string) {
	base, ok := businessArtifactBasename(canonicalID)
	if !ok {
		base = businessCanonicalSafe(canonicalID)
	}
	analysis := filepath.Join(consoleDir, "business-team", "analysis", base+".json")
	quote := filepath.Join(consoleDir, "business-team", "quotes", base+".json")
	return analysis, quote
}

type businessRejection struct {
	CanonicalID string `json:"canonical_id"`
	RejectedAt  string `json:"rejected_at"`
	RejectedBy  string `json:"rejected_by"`
	Reason      string `json:"reason"`
	LastStage   string `json:"last_stage"`
	LastVersion string `json:"last_version"`
}

type businessReworkAudit struct {
	ReworkedAt string `json:"reworked_at"`
	ReworkedBy string `json:"reworked_by"`
	Reason     string `json:"reason"`
}

func archiveBusinessArtifacts(consoleDir, canonicalID string) (string, error) {
	analysisPath, quotePath := businessLiveArtifactPaths(consoleDir, canonicalID)
	analysisBytes, aErr := os.ReadFile(analysisPath)
	quoteBytes, qErr := os.ReadFile(quotePath)
	aLive := aErr == nil
	qLive := qErr == nil
	if !aLive && !qLive {
		return "", nil
	}
	historyRoot := businessHistoryRoot(consoleDir, canonicalID)
	if latestV, latestPath := businessLatestVersionDir(historyRoot); latestV != "" {
		if archiveVersionMatches(latestPath, analysisBytes, aLive, quoteBytes, qLive) {
			if aLive {
				if err := os.Remove(analysisPath); err != nil && !os.IsNotExist(err) {
					return "", fmt.Errorf("remove live analysis: %w", err)
				}
			}
			if qLive {
				if err := os.Remove(quotePath); err != nil && !os.IsNotExist(err) {
					return "", fmt.Errorf("remove live quote: %w", err)
				}
			}
			log.Printf("server: business archive reuse version=%s canonical=%s", latestV, canonicalID)
			return latestV, nil
		}
	}
	v, targetDir, err := businessNextVersionDir(historyRoot)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir version dir: %w", err)
	}
	if aLive {
		tmp := filepath.Join(targetDir, "analysis.json.tmp")
		if err := os.WriteFile(tmp, analysisBytes, 0o644); err != nil {
			return "", fmt.Errorf("archive analysis: %w", err)
		}
		if err := os.Rename(tmp, filepath.Join(targetDir, "analysis.json")); err != nil {
			return "", fmt.Errorf("commit archive analysis: %w", err)
		}
	}
	if qLive {
		tmp := filepath.Join(targetDir, "quote.json.tmp")
		if err := os.WriteFile(tmp, quoteBytes, 0o644); err != nil {
			return "", fmt.Errorf("archive quote: %w", err)
		}
		if err := os.Rename(tmp, filepath.Join(targetDir, "quote.json")); err != nil {
			return "", fmt.Errorf("commit archive quote: %w", err)
		}
	}
	// Live removal happens only after archives are durable. A failed remove
	// leaves the live artifact in place; the next read will still surface it
	// (stage remains analyzed/quote_drafted), but the audit exists.
	if aLive {
		if err := os.Remove(analysisPath); err != nil && !os.IsNotExist(err) {
			log.Printf("server: business archive live analysis remove failed canonical=%s err=%v", canonicalID, err)
		}
	}
	if qLive {
		if err := os.Remove(quotePath); err != nil && !os.IsNotExist(err) {
			log.Printf("server: business archive live quote remove failed canonical=%s err=%v", canonicalID, err)
		}
	}
	log.Printf("server: business archive version=%s canonical=%s analysis=%v quote=%v", v, canonicalID, aLive, qLive)
	return v, nil
}

func archiveVersionMatches(versionDir string, analysisBytes []byte, aLive bool, quoteBytes []byte, qLive bool) bool {
	if aLive {
		existing, err := os.ReadFile(filepath.Join(versionDir, "analysis.json"))
		if err != nil || !bytes.Equal(existing, analysisBytes) {
			return false
		}
	} else {
		if _, err := os.Stat(filepath.Join(versionDir, "analysis.json")); err == nil {
			return false
		}
	}
	if qLive {
		existing, err := os.ReadFile(filepath.Join(versionDir, "quote.json"))
		if err != nil || !bytes.Equal(existing, quoteBytes) {
			return false
		}
	} else {
		if _, err := os.Stat(filepath.Join(versionDir, "quote.json")); err == nil {
			return false
		}
	}
	return true
}

func buildBusinessRejection(canonicalID, rejectedBy, reason, lastStage, lastVersion string) ([]byte, string, error) {
	tombstone := businessRejection{
		CanonicalID: canonicalID,
		RejectedAt:  time.Now().UTC().Format(time.RFC3339),
		RejectedBy:  rejectedBy,
		Reason:      reason,
		LastStage:   lastStage,
		LastVersion: lastVersion,
	}
	body, err := json.MarshalIndent(tombstone, "", "  ")
	if err != nil {
		return nil, "", fmt.Errorf("marshal tombstone: %w", err)
	}
	version := lastVersion
	if version == "" {
		version = "v001"
	}
	return body, version, nil
}

// writeBusinessRejectAudit records the per-lead versioned reject.json under
// history/ — the durable audit trail shared by both the legacy and the
// daemon-mode reject paths.
func writeBusinessRejectAudit(consoleDir, canonicalID string, body []byte, version string) error {
	auditDir := filepath.Join(businessHistoryRoot(consoleDir, canonicalID), version)
	if err := os.MkdirAll(auditDir, 0o755); err != nil {
		return fmt.Errorf("mkdir audit dir: %w", err)
	}
	auditTmp := filepath.Join(auditDir, "reject.json.tmp")
	if err := os.WriteFile(auditTmp, body, 0o644); err != nil {
		return fmt.Errorf("write audit reject: %w", err)
	}
	if err := os.Rename(auditTmp, filepath.Join(auditDir, "reject.json")); err != nil {
		return fmt.Errorf("commit audit reject: %w", err)
	}
	return nil
}

// writeBusinessRejectTombstone is the legacy full-local reject write: the
// history audit plus the top-level rejected/ tombstone (the legacy state
// carrier for integration-disabled installs). Daemon-mode callers use
// writeBusinessRejectAudit + stage.put instead (2026-12-29 mirror
// retirement — the top-level tombstone no longer grows).
func writeBusinessRejectTombstone(consoleDir, canonicalID, rejectedBy, reason, lastStage, lastVersion string) error {
	body, version, err := buildBusinessRejection(canonicalID, rejectedBy, reason, lastStage, lastVersion)
	if err != nil {
		return err
	}
	// Write audit first; if it fails the top-level tombstone is never created,
	// so the lead never enters the rejected state without a durable audit.
	if err := writeBusinessRejectAudit(consoleDir, canonicalID, body, version); err != nil {
		return err
	}
	topPath := businessRejectTombstonePath(consoleDir, canonicalID)
	if err := os.MkdirAll(filepath.Dir(topPath), 0o755); err != nil {
		return fmt.Errorf("mkdir rejected root: %w", err)
	}
	topTmp := topPath + ".tmp"
	if err := os.WriteFile(topTmp, body, 0o644); err != nil {
		return fmt.Errorf("write tombstone: %w", err)
	}
	if err := os.Rename(topTmp, topPath); err != nil {
		return fmt.Errorf("commit tombstone: %w", err)
	}
	log.Printf("server: business rejected canonical=%s by=%s version=%s", canonicalID, rejectedBy, version)
	return nil
}

func readBusinessRejectTombstone(consoleDir, canonicalID string) (*businessRejection, error) {
	data, err := os.ReadFile(businessRejectTombstonePath(consoleDir, canonicalID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read tombstone: %w", err)
	}
	var r businessRejection
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("unmarshal tombstone: %w", err)
	}
	return &r, nil
}

func archiveBusinessQuote(consoleDir, canonicalID string) (string, error) {
	_, quotePath := businessLiveArtifactPaths(consoleDir, canonicalID)
	quoteBytes, err := os.ReadFile(quotePath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read live quote: %w", err)
	}
	historyRoot := businessHistoryRoot(consoleDir, canonicalID)
	if latestV, latestPath := businessLatestVersionDir(historyRoot); latestV != "" {
		existing, eErr := os.ReadFile(filepath.Join(latestPath, "quote.json"))
		if eErr == nil && bytes.Equal(existing, quoteBytes) {
			if rmErr := os.Remove(quotePath); rmErr != nil && !os.IsNotExist(rmErr) {
				return "", fmt.Errorf("remove live quote: %w", rmErr)
			}
			log.Printf("server: business quote archive reuse version=%s canonical=%s", latestV, canonicalID)
			return latestV, nil
		}
	}
	v, targetDir, err := businessNextVersionDir(historyRoot)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir version dir: %w", err)
	}
	// Preserve live analysis by copying it into the version dir when present.
	analysisPath, _ := businessLiveArtifactPaths(consoleDir, canonicalID)
	if analysisBytes, aErr := os.ReadFile(analysisPath); aErr == nil {
		tmp := filepath.Join(targetDir, "analysis.json.tmp")
		if wErr := os.WriteFile(tmp, analysisBytes, 0o644); wErr != nil {
			return "", fmt.Errorf("archive analysis snapshot: %w", wErr)
		}
		if rErr := os.Rename(tmp, filepath.Join(targetDir, "analysis.json")); rErr != nil {
			return "", fmt.Errorf("commit archive analysis: %w", rErr)
		}
	}
	quoteTmp := filepath.Join(targetDir, "quote.json.tmp")
	if err := os.WriteFile(quoteTmp, quoteBytes, 0o644); err != nil {
		return "", fmt.Errorf("archive quote: %w", err)
	}
	if err := os.Rename(quoteTmp, filepath.Join(targetDir, "quote.json")); err != nil {
		return "", fmt.Errorf("commit archive quote: %w", err)
	}
	if err := os.Remove(quotePath); err != nil && !os.IsNotExist(err) {
		log.Printf("server: business archive quote live remove failed canonical=%s err=%v", canonicalID, err)
	}
	log.Printf("server: business quote archived version=%s canonical=%s", v, canonicalID)
	return v, nil
}

// maxBusinessLeadLocks is the fixed shard count of the per-lead lock table.
const maxBusinessLeadLocks = 512

// businessLeadLock returns the shard mutex for a canonical id. A fixed
// sharded table keeps memory bounded and guarantees the same lead always
// maps to the same mutex — no per-entry allocation, no eviction races.
func (s *Server) businessLeadLock(canonicalID string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(canonicalID))
	return &s.businessLockShards[h.Sum32()%uint32(len(s.businessLockShards))]
}

func writeBusinessReworkAudit(consoleDir, canonicalID, version, reworkedBy, reason string) error {
	audit := businessReworkAudit{
		ReworkedAt: time.Now().UTC().Format(time.RFC3339),
		ReworkedBy: reworkedBy,
		Reason:     reason,
	}
	body, err := json.MarshalIndent(audit, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal rework audit: %w", err)
	}
	dir := filepath.Join(businessHistoryRoot(consoleDir, canonicalID), version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir rework dir: %w", err)
	}
	tmp := filepath.Join(dir, "rework.json.tmp")
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return fmt.Errorf("write rework audit: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "rework.json")); err != nil {
		return fmt.Errorf("commit rework audit: %w", err)
	}
	log.Printf("server: business rework canonical=%s by=%s version=%s", canonicalID, reworkedBy, version)
	return nil
}
