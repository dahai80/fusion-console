package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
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
// or email lead to unified_leads.jsonl and returns how many were added.
// Transport errors are returned (the watcher logs them; a daemon outage
// never truncates or corrupts the evidence file) while per-lead failures
// are logged and skipped so one bad lead cannot block the rest.
func (s *Server) businessPlatformMergePass() (int, error) {
	rows, err := s.factoryAI.leadList()
	if err != nil {
		return 0, fmt.Errorf("platform lead merge: list: %w", err)
	}
	mergeable := make([]leadRow, 0, len(rows))
	for _, row := range rows {
		if row.Source == "platform" || row.Source == "email" {
			mergeable = append(mergeable, row)
		}
	}
	if len(mergeable) == 0 {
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

	added := make([]string, 0, len(mergeable))
	for _, row := range mergeable {
		canonical, err := businessLeadCanonical(row)
		if err != nil {
			log.Printf("server: platform lead merge: canonical failed lead=%s ref=%s: %v", row.ID, row.ExternalRef, err)
			continue
		}
		if known[canonical] {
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
		known[canonical] = true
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

// businessLeadCanonical derives the evidence canonical_id for a mergeable
// factory-ai lead: platform rows keep their "freelancer:<id>" external ref,
// email rows get "freelancer_email:" plus the angle-stripped message id —
// the same namespace the legacy email scout used, so records dedup across
// both writers.
func businessLeadCanonical(row leadRow) (string, error) {
	switch row.Source {
	case "platform":
		if row.ExternalRef == "" {
			return "", fmt.Errorf("platform lead has an empty external ref")
		}
		return row.ExternalRef, nil
	case "email":
		id := strings.Trim(row.ExternalRef, "<>")
		if id == "" {
			return "", fmt.Errorf("email lead has an empty message id")
		}
		return "freelancer_email:" + id, nil
	default:
		return "", fmt.Errorf("source %q is not mergeable", row.Source)
	}
}

// businessPlatformEvidenceLine maps one factory-ai platform lead plus its
// raw Freelancer project payload onto a unified evidence record. The raw
// payload carries the budget/currency/description the projection and the
// budget auto-reject need; a payload without an id fails closed (the
// canonical id is the dedup key half).
func businessPlatformEvidenceLine(row leadRow, payload leadRawResult) (string, error) {
	if row.Source == "email" {
		return businessEmailEvidenceLine(row, payload)
	}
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

// businessEmailEvidenceLine maps one factory-ai email lead plus its raw
// rfc822 payload onto a unified evidence record under the
// "freelancer_email:" namespace the legacy email scout used. The extracted
// text body becomes the record description so the analysis stage sees the
// same material the old scout records carried.
func businessEmailEvidenceLine(row leadRow, payload leadRawResult) (string, error) {
	canonical, err := businessLeadCanonical(row)
	if err != nil {
		return "", err
	}
	title := strings.TrimSpace(row.Title)
	if title == "" {
		return "", fmt.Errorf("email lead has an empty title")
	}
	body := businessEmailTextBody(payload.Raw)
	record := map[string]any{
		"canonical_id":  canonical,
		"title":         title,
		"collected_at":  row.CreatedAt,
		"first_seen_at": row.CreatedAt,
		"sources": map[string]any{
			"email": []map[string]any{{
				"source":       "factory-ai",
				"lead_id":      row.ID,
				"message_id":   row.ExternalRef,
				"raw_sha256":   payload.RawSHA256,
				"collected_at": row.CreatedAt,
				"subject":      title,
			}},
		},
	}
	if body != "" {
		record["description"] = body
	}
	line, err := json.Marshal(record)
	if err != nil {
		return "", fmt.Errorf("encode record: %w", err)
	}
	return string(line), nil
}

// businessEmailTextBody extracts the first text/plain part of a raw rfc822
// message, decoding quoted-printable and base64 transfer encodings. It
// falls back to the verbatim payload when the message does not parse.
func businessEmailTextBody(raw string) string {
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	body, ok := businessMultipartText(msg.Header, msg.Body)
	if !ok {
		return strings.TrimSpace(raw)
	}
	return strings.TrimSpace(body)
}

func businessMultipartText(header mail.Header, reader io.Reader) (string, bool) {
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		mediaType = "text/plain"
	}
	decoded := businessDecodeTransfer(header.Get("Content-Transfer-Encoding"), reader)
	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		mr := multipart.NewReader(decoded, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err != nil {
				return "", false
			}
			// Recursion covers both text/plain leaves and nested
			// multipart containers; non-text parts return false and
			// the walk continues.
			if body, ok := businessMultipartText(mail.Header(part.Header), part); ok {
				return body, true
			}
		}
	case mediaType == "text/plain":
		data, err := io.ReadAll(decoded)
		if err != nil {
			return "", false
		}
		return string(data), true
	default:
		return "", false
	}
}

func businessDecodeTransfer(encoding string, reader io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		return quotedprintable.NewReader(reader)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &whitespaceStripper{r: reader})
	default:
		return reader
	}
}

// whitespaceStripper drops line breaks and padding whitespace so
// base64.NewDecoder can stream wrapped MIME base64 bodies.
type whitespaceStripper struct {
	r io.Reader
}

func (w *whitespaceStripper) Read(p []byte) (int, error) {
	for {
		n, err := w.r.Read(p)
		kept := 0
		for _, b := range p[:n] {
			switch b {
			case '\r', '\n', ' ', '\t':
			default:
				p[kept] = b
				kept++
			}
		}
		if kept > 0 {
			return kept, nil
		}
		if err != nil {
			return 0, err
		}
	}
}
