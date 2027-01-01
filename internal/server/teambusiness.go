package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	freelancerBusinessTeam = "freelancer-business"
	businessLeadLimit      = 100
	businessLeadLimitMax   = 500
	businessFileLimit      = 16 * 1024 * 1024
	businessLineLimit      = 1024 * 1024
)

type businessEvidence struct {
	Kind       string  `json:"kind"`
	RawFile    *string `json:"raw_file"`
	RawSHA256  *string `json:"raw_sha256"`
	ObservedAt *string `json:"observed_at"`
}

type businessQuoteSuggestion struct {
	Amount        *float64 `json:"amount"`
	Currency      *string  `json:"currency"`
	DurationDays  *int64   `json:"duration_days"`
	EstimatedCost *float64 `json:"estimated_cost,omitempty"`
	Pitch         *string  `json:"pitch"`
	Rationale     *string  `json:"rationale"`
}

type businessAnalysis struct {
	FitTier         *string                  `json:"fit_tier"`
	FitScore        *float64                 `json:"fit_score"`
	Recommendation  *string                  `json:"recommendation"`
	Summary         *string                  `json:"summary"`
	AnalyzedAt      *string                  `json:"analyzed_at"`
	QuoteSuggestion *businessQuoteSuggestion `json:"quote_suggestion,omitempty"`
}

type businessQuote struct {
	Status       *string  `json:"status"`
	Submission   *string  `json:"submission"`
	Amount       *float64 `json:"amount"`
	Currency     *string  `json:"currency"`
	DurationDays *int64   `json:"duration_days"`
	ApprovedBy   *string  `json:"approved_by"`
	DraftedAt    *string  `json:"drafted_at"`
}

type businessLead struct {
	CanonicalID   string             `json:"canonical_id"`
	Platform      string             `json:"platform"`
	ProjectID     *int64             `json:"project_id"`
	Title         string             `json:"title"`
	Description   string             `json:"description"`
	URL           *string            `json:"url"`
	Currency      *string            `json:"currency"`
	Budget        json.RawMessage    `json:"budget"`
	Jobs          []string           `json:"jobs"`
	Status        *string            `json:"status"`
	BidStats      json.RawMessage    `json:"bid_stats"`
	CollectedAt   *string            `json:"collected_at"`
	UpdatedAt     *string            `json:"updated_at"`
	Stage         string             `json:"stage"`
	ProjectDir    string             `json:"project_dir,omitempty"`
	Sources       []businessEvidence `json:"sources"`
	Analysis      *businessAnalysis  `json:"analysis,omitempty"`
	Quote         *businessQuote     `json:"quote,omitempty"`
	DeliveryFacts *DeliveryFacts     `json:"delivery_facts,omitempty"`
	Rejected      *businessRejection `json:"rejected,omitempty"`
	ReadWarning   string             `json:"read_warning,omitempty"`
}

type businessRole struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	Evidence   string  `json:"evidence"`
	RecordedAt *string `json:"recorded_at"`
	HumanGate  string  `json:"human_gate,omitempty"`
	Artifact   *string `json:"artifact"`
}

// leadMatchesStageFilter mirrors the frontend leadMatchesFilter vocabulary
// (web/src/team/BusinessWorkbench.tsx) so the server-side stage filter
// selects exactly what the card counts promise.
func leadMatchesStageFilter(stage, filter string) bool {
	switch filter {
	case "", "all":
		return stage != "rejected"
	case "scout":
		// Empty stage = not transitioned yet (ring dispatches park gated
		// leads at "" until the operator's G1 decision): scout is their
		// findable home, same as an untransitioned scouted lead.
		return stage == "scouted" || stage == ""
	case "analyzed":
		return stage == "analyzed"
	case "quote_drafted":
		return stage == "quote_drafted"
	case "rejected":
		return stage == "rejected"
	case "bid":
		return stage == "bid_submitted"
	case "builder":
		return stage == "awarded" || stage == "building" || stage == "builder_done"
	case "acceptor":
		return stage == "builder_done"
	case "delivery":
		return stage == "accepted" || stage == "delivery_verification" || stage == "delivered"
	case "closed":
		return stage == "closed"
	}
	return true
}

// businessStageCounts mirrors the frontend stage-card filter vocabulary
// (web/src/team/BusinessWorkbench.tsx stageStats): counts are keyed by the
// card filter ids, aggregated over every projected lead so paging cannot
// zero out stages that only appear on later pages.
func businessStageCounts(leads []businessLead) map[string]int {
	counts := map[string]int{
		"all": 0, "scout": 0, "analyzed": 0, "quote_drafted": 0,
		"rejected": 0, "bid": 0, "builder": 0, "acceptor": 0,
		"delivery": 0, "closed": 0,
	}
	for _, l := range leads {
		if l.Stage != "rejected" {
			counts["all"]++
		}
		switch l.Stage {
		case "scouted", "":
			counts["scout"]++
		case "analyzed":
			counts["analyzed"]++
		case "quote_drafted":
			counts["quote_drafted"]++
		case "rejected":
			counts["rejected"]++
		case "bid_submitted":
			counts["bid"]++
		case "awarded", "building", "builder_done":
			counts["builder"]++
			if l.Stage == "builder_done" {
				counts["acceptor"]++
			}
		case "accepted", "delivery_verification", "delivered":
			counts["delivery"]++
		case "closed":
			counts["closed"]++
		}
	}
	return counts
}

type businessCard struct {
	Role        string `json:"role"`
	Count       int    `json:"count"`
	Description string `json:"description"`
}

type teamBusinessResponse struct {
	Source         string              `json:"source"`
	Team           string              `json:"team"`
	FetchedAt      string              `json:"fetched_at"`
	UpdatedAt      *string             `json:"updated_at"`
	Total          int                 `json:"total"`
	Returned       int                 `json:"returned"`
	Offset         int                 `json:"offset"`
	Limit          int                 `json:"limit"`
	Truncated      bool                `json:"truncated"`
	Leads          []businessLead      `json:"leads"`
	Roles          []businessRole      `json:"roles"`
	Cards          []businessCard      `json:"cards"`
	Warnings       []string            `json:"warnings"`
	HiddenByFilter int                 `json:"hidden_by_filter"`
	RingHealth     *businessRingHealth `json:"ring_health,omitempty"`
	// Stage counts over the WHOLE lead set (not the returned page); the
	// frontend stage cards read these so counts stay honest with paging.
	StageCounts map[string]int `json:"stage_counts,omitempty"`
	// Filtered lead count when a stage filter is active (whole set).
	StageTotal int `json:"stage_total,omitempty"`
}

func businessText(value any, limit int) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}
	text = strings.TrimSpace(text)
	if limit > 0 && utf8.RuneCountInString(text) > limit {
		runes := []rune(text)
		text = string(runes[:limit])
	}
	return text
}

func businessTime(value any) *string {
	text := businessText(value, 64)
	if text == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return nil
	}
	result := parsed.UTC().Format(time.RFC3339)
	return &result
}

func businessNumber(value any) *int64 {
	switch number := value.(type) {
	case float64:
		if number >= 0 && number <= 1<<53 && number == float64(int64(number)) {
			result := int64(number)
			return &result
		}
	case json.Number:
		if result, err := number.Int64(); err == nil && result >= 0 {
			return &result
		}
	}
	return nil
}

func businessScalar(value any) json.RawMessage {
	switch value.(type) {
	case string, float64, json.Number:
		encoded, err := json.Marshal(value)
		if err == nil {
			return encoded
		}
	}
	return nil
}

func businessObject(value any, keys ...string) json.RawMessage {
	object, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	filtered := map[string]any{}
	for _, key := range keys {
		if number := businessNumber(object[key]); number != nil {
			filtered[key] = *number
			continue
		}
		if scalar := businessScalar(object[key]); scalar != nil {
			filtered[key] = json.RawMessage(scalar)
		}
	}
	encoded, err := json.Marshal(filtered)
	if err != nil {
		return nil
	}
	return encoded
}

func businessCurrency(value any) *string {
	var code string
	switch currency := value.(type) {
	case string:
		code = currency
	case map[string]any:
		code = businessText(currency["code"], 12)
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) < 3 || len(code) > 12 {
		return nil
	}
	for _, char := range code {
		if char < 'A' || char > 'Z' {
			return nil
		}
	}
	return &code
}

func businessURL(value any) *string {
	text := businessText(value, 2048)
	parsed, err := url.Parse(text)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Fragment != "" {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "freelancer.com" && !strings.HasSuffix(host, ".freelancer.com") {
		return nil
	}
	result := parsed.String()
	return &result
}

func businessSHA(value any) *string {
	text := strings.ToLower(businessText(value, 64))
	if len(text) != 64 {
		return nil
	}
	for _, char := range text {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return nil
		}
	}
	return &text
}

func businessRawFile(value any) *string {
	text := businessText(value, 1024)
	if text == "" || strings.ContainsRune(text, '\x00') {
		return nil
	}
	name := filepath.Base(filepath.FromSlash(text))
	if name == "." || name == ".." || name == string(filepath.Separator) || strings.ContainsAny(name, `/\`) {
		return nil
	}
	result := businessText(name, 255)
	return &result
}

func businessJobs(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return []string{}
	}
	jobs := make([]string, 0, 12)
	seen := map[string]bool{}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := businessText(object["name"], 120)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		jobs = append(jobs, name)
		if len(jobs) == 12 {
			break
		}
	}
	return jobs
}

func businessCanonicalIdentity(record map[string]any) (string, *int64, bool) {
	identity := businessText(record["canonical_id"], 256)
	var projectID *int64
	if strings.HasPrefix(identity, "freelancer:") {
		projectID = businessNumber(record["project_id"])
		if projectID == nil || fmt.Sprintf("freelancer:%d", *projectID) != identity {
			return "", nil, false
		}
	} else if strings.HasPrefix(identity, "freelancer_email:") && len(identity) > len("freelancer_email:") {
		suffix := strings.TrimPrefix(identity, "freelancer_email:")
		if strings.ContainsAny(suffix, `/\`) || strings.Contains(suffix, "..") || strings.TrimSpace(suffix) != suffix {
			return "", nil, false
		}
	} else {
		return "", nil, false
	}
	return identity, projectID, true
}

func businessPlatform(canonicalID string) string {
	if strings.HasPrefix(canonicalID, "freelancer:") || strings.HasPrefix(canonicalID, "freelancer_email:") {
		return "Freelancer"
	}
	namespace, _, ok := strings.Cut(canonicalID, ":")
	if !ok || namespace == "" {
		return "Unknown"
	}
	return namespace
}

func projectBusinessLead(record map[string]any) (businessLead, error) {
	identity, projectID, valid := businessCanonicalIdentity(record)
	if !valid {
		return businessLead{}, errors.New("invalid canonical lead identity")
	}
	title := businessText(record["title"], 300)
	if title == "" {
		title = identity
	}
	lead := businessLead{
		CanonicalID: identity, Platform: businessPlatform(identity), ProjectID: projectID, Title: title,
		Description: businessText(record["description"], 2000),
		URL:         businessURL(record["url"]), Currency: businessCurrency(record["currency"]),
		Budget: businessObject(record["budget"], "minimum", "maximum"),
		Jobs:   businessJobs(record["jobs"]), CollectedAt: businessTime(record["collected_at"]),
		UpdatedAt: businessTime(record["time_updated"]), Stage: "scouted",
		Status: nil, Sources: []businessEvidence{},
	}
	lead.BidStats = businessObject(record["bid_stats"], "bid_count", "bid_avg")
	if status := businessText(record["status"], 64); status != "" {
		lead.Status = &status
	}
	if lead.UpdatedAt == nil {
		if seconds := businessNumber(record["time_updated"]); seconds != nil && *seconds > 0 {
			value := time.Unix(*seconds, 0).UTC().Format(time.RFC3339)
			lead.UpdatedAt = &value
		}
	}
	sources, _ := record["sources"].(map[string]any)
	for _, kind := range []string{"api", "email", "platform"} {
		observations, _ := sources[kind].([]any)
		for _, item := range observations {
			observation, ok := item.(map[string]any)
			if !ok {
				continue
			}
			observedAt := businessTime(observation["observed_at"])
			if observedAt == nil {
				observedAt = businessTime(observation["collected_at"])
			}
			lead.Sources = append(lead.Sources, businessEvidence{
				Kind: kind, RawFile: businessRawFile(observation["raw_file"]),
				RawSHA256: businessSHA(observation["raw_sha256"]), ObservedAt: observedAt,
			})
		}
		if kind == "api" && lead.CollectedAt == nil && len(observations) > 0 {
			if observation, ok := observations[0].(map[string]any); ok {
				lead.CollectedAt = businessTime(observation["collected_at"])
			}
		}
	}
	if lead.CollectedAt == nil && lead.UpdatedAt != nil {
		lead.CollectedAt = lead.UpdatedAt
	}
	if len(lead.Sources) == 0 {
		return businessLead{}, errors.New("lead has no source provenance")
	}
	return lead, nil
}

func businessRoles(leads []businessLead) []businessRole {
	roles := make([]businessRole, 0, 7)
	for _, id := range []string{"lead", "scout", "analyst", "bidder", "bid", "builder", "acceptor"} {
		role := businessRole{ID: id, Status: "not_started", Evidence: "No role artifact or execution record is available"}
		if id == "bidder" {
			role.HumanGate = "quote_approval_required"
		}
		roles = append(roles, role)
	}
	var bidLatest *string
	submitted := 0
	for _, lead := range leads {
		if lead.Stage == "bid_submitted" || lead.Stage == "awarded" {
			submitted++
			if lead.UpdatedAt != nil && (bidLatest == nil || *lead.UpdatedAt > *bidLatest) {
				bidLatest = lead.UpdatedAt
			}
		}
	}
	if submitted > 0 {
		roles[4].Status = "recorded"
		roles[4].Evidence = fmt.Sprintf("%d bid(s) submitted and awaiting award decision on Freelancer", submitted)
		roles[4].RecordedAt = bidLatest
	}
	if len(leads) > 0 {
		var latest *string
		for _, lead := range leads {
			if lead.CollectedAt != nil && (latest == nil || *lead.CollectedAt > *latest) {
				latest = lead.CollectedAt
			}
		}
		roles[0].Status = "recorded"
		roles[0].Evidence = "Canonical business leads are available"
		roles[0].RecordedAt = latest
		roles[1].Status = "recorded"
		roles[1].Evidence = "Read-only Scout observations are available; no downstream role is implied"
		roles[1].RecordedAt = latest

		var analyzedLatest *string
		analyzed := 0
		var quotedLatest *string
		quoted := 0
		for _, lead := range leads {
			if lead.Analysis != nil {
				analyzed++
				if lead.Analysis.AnalyzedAt != nil && (analyzedLatest == nil || *lead.Analysis.AnalyzedAt > *analyzedLatest) {
					analyzedLatest = lead.Analysis.AnalyzedAt
				}
			}
			if lead.Quote != nil {
				quoted++
				if lead.Quote.DraftedAt != nil && (quotedLatest == nil || *lead.Quote.DraftedAt > *quotedLatest) {
					quotedLatest = lead.Quote.DraftedAt
				}
			}
		}
		if analyzed > 0 {
			roles[2].Status = "recorded"
			roles[2].Evidence = fmt.Sprintf("Deterministic analysis artifacts for %d lead(s); no quoting is implied", analyzed)
			roles[2].RecordedAt = analyzedLatest
			artifact := fmt.Sprintf("analysis/*.jsonl (%d)", analyzed)
			roles[2].Artifact = &artifact
		}
		if quoted > 0 {
			roles[3].Status = "recorded"
			roles[3].Evidence = fmt.Sprintf("Quote drafts for %d lead(s); human review still required before any external submission", quoted)
			roles[3].RecordedAt = quotedLatest
			artifact := fmt.Sprintf("quotes/*.json (%d)", quoted)
			roles[3].Artifact = &artifact
		}
	}
	return roles
}

var businessBasenamePattern = regexp.MustCompile(`[^a-zA-Z0-9_.@-]+`)

func businessArtifactBasename(canonicalID string) (string, bool) {
	if strings.HasPrefix(canonicalID, "freelancer:") {
		rest := strings.TrimPrefix(canonicalID, "freelancer:")
		for _, ch := range rest {
			if ch < '0' || ch > '9' {
				return "", false
			}
		}
		if rest == "" {
			return "", false
		}
		return "freelancer_" + rest, true
	}
	if strings.HasPrefix(canonicalID, "freelancer_email:") {
		rest := strings.TrimPrefix(canonicalID, "freelancer_email:")
		if rest == "" || strings.ContainsAny(rest, "/\\") || strings.Contains(rest, "..") {
			return "", false
		}
		return "freelancer_email_" + businessBasenamePattern.ReplaceAllString(rest, "_"), true
	}
	return "", false
}

// businessArtifactIdentity normalizes a canonical id so legacy snapshot
// records and domain-factory export rows compare equal across the vocabulary
// drift (freelancer:40861660 vs freelancer_40861660).
func businessArtifactIdentity(canonicalID string) string {
	if base, ok := businessArtifactBasename(canonicalID); ok {
		return base
	}
	return canonicalID
}

func readBusinessAnalysis(root, canonicalID string) *businessAnalysis {
	base, ok := businessArtifactBasename(canonicalID)
	if !ok {
		return nil
	}
	path := filepath.Join(root, "business-team", "analysis", base+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(data) > 1024*1024 {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	if businessText(raw["canonical_id"], 256) != canonicalID {
		return nil
	}
	out := &businessAnalysis{}
	if v := businessText(raw["fit_tier"], 32); v != "" {
		out.FitTier = &v
	}
	if v, ok := raw["fit_score"].(float64); ok {
		out.FitScore = &v
	}
	if v := businessText(raw["recommendation"], 64); v != "" {
		out.Recommendation = &v
	}
	if v := businessText(raw["summary"], 600); v != "" {
		out.Summary = &v
	}
	if v := businessTime(raw["analyzed_at"]); v != nil {
		out.AnalyzedAt = v
	}
	if rawQ, ok := raw["quote_suggestion"].(map[string]any); ok && rawQ != nil {
		q := &businessQuoteSuggestion{}
		if v, ok := rawQ["amount"].(float64); ok && v > 0 {
			q.Amount = &v
		}
		if v := businessText(rawQ["currency"], 8); v != "" {
			q.Currency = &v
		}
		if v, ok := rawQ["duration_days"].(float64); ok && v > 0 {
			n := int64(v)
			q.DurationDays = &n
		}
		if v, ok := rawQ["estimated_cost"].(float64); ok && v >= 0 {
			q.EstimatedCost = &v
		}
		if v := businessText(rawQ["pitch"], 2000); v != "" {
			q.Pitch = &v
		}
		if v := businessText(rawQ["rationale"], 400); v != "" {
			q.Rationale = &v
		}
		if q.Amount != nil && q.Pitch != nil {
			out.QuoteSuggestion = q
		}
	}
	return out
}

// draftBusinessQuoteFromAnalysis turns an analyst quote_suggestion into a
// local quote draft (quotes/<id>.json), moving the lead to quote_drafted so
// it lands in the Bidder queue. The draft is NOT an approval: submitting the
// bid still requires the human approve/confirm flow. Idempotent — an
// existing quote file wins and nothing is overwritten.
func draftBusinessQuoteFromAnalysis(dataDir, canonicalID string) (bool, error) {
	base, ok := businessArtifactBasename(canonicalID)
	if !ok {
		return false, fmt.Errorf("canonical id not encodable: %s", canonicalID)
	}
	analysisPath := filepath.Join(dataDir, "business-team", "analysis", base+".json")
	data, err := os.ReadFile(analysisPath)
	if err != nil {
		return false, fmt.Errorf("analysis read failed: %w", err)
	}
	if len(data) > 1024*1024 {
		return false, fmt.Errorf("analysis file too large")
	}
	var analysis struct {
		QuoteSuggestion *struct {
			Amount        float64 `json:"amount"`
			Currency      string  `json:"currency"`
			DurationDays  int64   `json:"duration_days"`
			EstimatedCost float64 `json:"estimated_cost"`
			Pitch         string  `json:"pitch"`
			Rationale     string  `json:"rationale"`
		} `json:"quote_suggestion"`
	}
	if err := json.Unmarshal(data, &analysis); err != nil {
		return false, fmt.Errorf("analysis parse failed: %w", err)
	}
	if analysis.QuoteSuggestion == nil || analysis.QuoteSuggestion.Amount <= 0 {
		return false, nil
	}
	quotePath := filepath.Join(dataDir, "business-team", "quotes", base+".json")
	if _, err := os.Stat(quotePath); err == nil {
		return false, nil
	}
	suggestion := analysis.QuoteSuggestion
	currency := strings.ToUpper(strings.TrimSpace(suggestion.Currency))
	if currency == "" {
		currency = "USD"
	}
	duration := suggestion.DurationDays
	if duration <= 0 {
		duration = 7
	}
	draft := map[string]any{
		"canonical_id":  canonicalID,
		"status":        "draft",
		"amount":        suggestion.Amount,
		"currency":      currency,
		"duration_days": duration,
		"pitch":         suggestion.Pitch,
		"rationale":     suggestion.Rationale,
		"drafted_by":    "analyst-auto",
		"approved_by":   "",
		"drafted_at":    time.Now().UTC().Format(time.RFC3339),
	}
	if suggestion.EstimatedCost >= 0 && suggestion.EstimatedCost > 0 {
		draft["estimated_cost"] = suggestion.EstimatedCost
	}
	if err := os.MkdirAll(filepath.Dir(quotePath), 0o700); err != nil {
		return false, fmt.Errorf("quotes dir create failed: %w", err)
	}
	encoded, err := json.Marshal(draft)
	if err != nil {
		return false, fmt.Errorf("quote draft marshal failed: %w", err)
	}
	if err := os.WriteFile(quotePath, encoded, 0o600); err != nil {
		return false, fmt.Errorf("quote draft write failed: %w", err)
	}
	return true, nil
}

func readBusinessQuote(root, canonicalID string) *businessQuote {
	base, ok := businessArtifactBasename(canonicalID)
	if !ok {
		return nil
	}
	path := filepath.Join(root, "business-team", "quotes", base+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(data) > 1024*1024 {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	if businessText(raw["canonical_id"], 256) != canonicalID {
		return nil
	}
	out := &businessQuote{}
	if v := businessText(raw["status"], 32); v != "" {
		out.Status = &v
	}
	if v := businessText(raw["submission"], 32); v != "" {
		out.Submission = &v
	}
	if v, ok := raw["amount"].(float64); ok {
		out.Amount = &v
	}
	if v := businessText(raw["currency"], 12); v != "" {
		out.Currency = &v
	}
	if v, ok := raw["duration_days"].(float64); ok {
		days := int64(v)
		out.DurationDays = &days
	}
	if v := businessText(raw["approved_by"], 120); v != "" {
		out.ApprovedBy = &v
	}
	if v := businessTime(raw["drafted_at"]); v != nil {
		out.DraftedAt = v
	}
	return out
}

// businessLeadRecordSource yields the raw evidence records the projection
// consumes plus the read state ("daemon", "snapshot", "empty",
// "unreadable"), any read warnings, and the count of rows the daemon-side
// operator budget filter hid (0 for legacy reads, which never filter).
type businessLeadRecordSource func() (records []map[string]any, state string, warnings []string, hidden int)

// legacyEvidenceRecordSource scans the legacy unified_leads.jsonl
// snapshot. It is the offline fallback when the domain-factory daemon cannot
// answer lead.export.
func legacyEvidenceRecordSource(root string) businessLeadRecordSource {
	return func() ([]map[string]any, string, []string, int) {
		var warnings []string
		records := []map[string]any{}
		path := filepath.Join(root, "business-team", "scout", "unified_leads.jsonl")
		file, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				return records, "empty", warnings, 0
			}
			log.Printf("server: business workbench evidence unavailable: %v", err)
			warnings = append(warnings, "Scout evidence is unreadable; no business results are substituted")
			return records, "unreadable", warnings, 0
		}
		defer file.Close()
		reader := io.LimitReader(file, businessFileLimit+1)
		content, err := io.ReadAll(reader)
		if err != nil {
			log.Printf("server: business workbench evidence read failed: %v", err)
			warnings = append(warnings, "Scout evidence could not be read; no business results are substituted")
			return records, "unreadable", warnings, 0
		}
		if len(content) > businessFileLimit {
			content = content[:businessFileLimit]
			warnings = append(warnings, "Scout evidence exceeds the 16 MiB read limit; the projection is partial")
		}
		scanner := bufio.NewScanner(bytes.NewReader(content))
		scanner.Buffer(make([]byte, 64*1024), businessLineLimit)
		invalid := 0
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			decoder := json.NewDecoder(bytes.NewReader(line))
			decoder.UseNumber()
			var record map[string]any
			if err := decoder.Decode(&record); err != nil {
				invalid++
				continue
			}
			records = append(records, record)
		}
		if err := scanner.Err(); err != nil {
			log.Printf("server: business workbench evidence parse failed: %v", err)
			warnings = append(warnings, "Scout evidence contains an oversized line; later records were not read")
		}
		if invalid > 0 {
			warnings = append(warnings, fmt.Sprintf("%d malformed Scout records were skipped", invalid))
		}
		return records, "snapshot", warnings, 0
	}
}

// businessLeadRecords prefers the domain-factory daemon's lead.export (the
// single lead store, one RPC per read) and degrades to the last synced
// evidence snapshot when the daemon is unreachable, so an outage shows
// stale real data instead of an empty workbench. The export comes back
// already narrowed by the daemon-side operator budget filter; the fourth
// return carries the rows the filter hid (hidden_by_filter).
func (s *Server) businessLeadRecords() businessLeadRecordSource {
	if s.domainFactory == nil || !s.domainFactory.cfg.DomainFactory.Enabled {
		return legacyEvidenceRecordSource(s.cfg.Server.DataDir)
	}
	return func() ([]map[string]any, string, []string, int) {
		export, err := s.domainFactory.leadExport()
		if err == nil {
			records := make([]map[string]any, 0, len(export.Rows))
			for _, row := range export.Rows {
				if row.Record == nil || row.CanonicalID == "" {
					continue
				}
				// Migrated stage state rides the same row (ea5fc7d): the
				// projection consumes it instead of console stage files.
				// The record map is owned by the client's read cache, so
				// annotate a clone — never the cached map.
				if row.Stage != "" {
					row.Record = maps.Clone(row.Record)
					state := map[string]any{"stage": row.Stage}
					if row.AnalysisJSON != "" {
						state["analysis"] = json.RawMessage(row.AnalysisJSON)
					}
					if row.QuoteJSON != "" {
						state["quote"] = json.RawMessage(row.QuoteJSON)
					}
					if row.RejectJSON != "" {
						state["reject"] = json.RawMessage(row.RejectJSON)
					}
					row.Record["_stage_state"] = state
				}
				records = append(records, row.Record)
			}
			log.Printf("server: business projection read %d lead(s) from domain-factory (%d hidden by the operator filter)", len(records), export.HiddenCount)
			return records, "daemon", nil, export.HiddenCount
		}
		log.Printf("server: business projection unavailable, domain-factory export failed: %v", err)
		return []map[string]any{}, "offline", []string{"Factory-ai is unreachable; the workbench shows no leads instead of stale snapshot data"}, 0
	}
}

// readTeamBusinessProjection projects every lead without the operator view
// filter. The queue sweep uses it: it must see hidden leads so it can
// retire them instead of leaving them invisible forever.
func readTeamBusinessProjection(root string, records businessLeadRecordSource, offset, limit int, stageFilter string, deliveryRecord func(string) (string, DeliveryFacts, bool)) teamBusinessResponse {
	response := teamBusinessResponse{
		Source: "empty", Team: freelancerBusinessTeam,
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Leads:     []businessLead{}, Warnings: []string{},
	}
	leadRecords, readState, recordWarnings, hidden := records()
	response.HiddenByFilter = hidden
	if readState == "daemon" {
		response.Source = "api"
		now := time.Now().UTC().Format(time.RFC3339)
		response.UpdatedAt = &now
	} else {
		path := filepath.Join(root, "business-team", "scout", "unified_leads.jsonl")
		if info, statErr := os.Stat(path); statErr == nil {
			updatedAt := info.ModTime().UTC().Format(time.RFC3339)
			response.UpdatedAt = &updatedAt
		}
	}
	response.Warnings = append(response.Warnings, recordWarnings...)
	identities := map[string]bool{}
	invalid := 0
	for _, record := range leadRecords {
		lead, err := projectBusinessLead(record)
		if err != nil || identities[lead.CanonicalID] {
			invalid++
			continue
		}
		identities[lead.CanonicalID] = true
		response.Total++
		response.Leads = append(response.Leads, lead)
	}
	if invalid > 0 {
		response.Warnings = append(response.Warnings, fmt.Sprintf("%d malformed or duplicate Scout records were not projected", invalid))
	}
	sort.SliceStable(response.Leads, func(i, j int) bool {
		left, right := response.Leads[i], response.Leads[j]
		if left.CollectedAt != nil && right.CollectedAt != nil && *left.CollectedAt != *right.CollectedAt {
			return *left.CollectedAt > *right.CollectedAt
		}
		if (left.CollectedAt == nil) != (right.CollectedAt == nil) {
			return left.CollectedAt != nil
		}
		return left.CanonicalID < right.CanonicalID
	})
	// Source vocabulary: "api" for clean reads (daemon or a valid
	// snapshot), "partial" when some records were dropped, "empty" when
	// nothing was ever collected, "offline" when the snapshot is
	// unreadable. No demo data is ever substituted.
	switch readState {
	case "daemon", "snapshot":
		if len(response.Warnings) > 0 {
			response.Source = "partial"
		} else {
			response.Source = "api"
		}
	case "unreadable":
		response.Source = "offline"
	}
	// Post-bid stage truth lives in each project work directory's
	// project.json. Reading those on every lookup cost 1117 ReadDir scans
	// (~23s measured); load the directory once and look up in memory.
	projectStages := loadBusinessProjectStages(projectRoot(root))
	// Stage-state lookups index by canonical id once instead of scanning the
	// whole record list per lead (O(n²) at 1117 rows).
	stageStates := make(map[string]map[string]any, len(leadRecords))
	for _, record := range leadRecords {
		if id := businessText(record["canonical_id"], 256); id != "" {
			state, _ := record["_stage_state"].(map[string]any)
			stageStates[id] = state
		}
	}
	for idx := range response.Leads {
		// Stage state rides the export row (_stage_state, ea5fc7d cutover):
		// the domain-factory lead_stage_state table is the only pipeline-state
		// authority; console stage files are retired.
		if state := stageStates[response.Leads[idx].CanonicalID]; state != nil {
			if analysis, ok := state["analysis"].(json.RawMessage); ok {
				var doc businessAnalysis
				if json.Unmarshal(analysis, &doc) == nil {
					response.Leads[idx].Analysis = &doc
				}
			}
			if quote, ok := state["quote"].(json.RawMessage); ok {
				var doc businessQuote
				if json.Unmarshal(quote, &doc) == nil {
					response.Leads[idx].Quote = &doc
				}
			}
			if reject, ok := state["reject"].(json.RawMessage); ok {
				var tombstone businessRejection
				if err := json.Unmarshal(reject, &tombstone); err != nil {
					log.Printf("server: business stage state reject doc corrupt canonical=%s err=%v", response.Leads[idx].CanonicalID, err)
					response.Leads[idx].Stage = "unknown"
					response.Leads[idx].ReadWarning = "reject record unreadable"
					response.Leads[idx].Quote = nil
					response.Leads[idx].Analysis = nil
					continue
				}
				// Rejected is terminal: it wins over every other stage source.
				response.Leads[idx].Stage = "rejected"
				response.Leads[idx].Rejected = &tombstone
				continue
			}
			if stage, ok := state["stage"].(string); ok && stage != "" {
				response.Leads[idx].Stage = stage
			}
		} else if readState != "daemon" {
			// Integration-disabled (legacy) mode: stage files remain the
			// only pipeline-state source. Daemon mode never consults them.
			if analysis := readBusinessAnalysis(root, response.Leads[idx].CanonicalID); analysis != nil {
				response.Leads[idx].Analysis = analysis
				if response.Leads[idx].Stage == "scouted" {
					response.Leads[idx].Stage = "analyzed"
				}
			}
			if quote := readBusinessQuote(root, response.Leads[idx].CanonicalID); quote != nil {
				response.Leads[idx].Quote = quote
				response.Leads[idx].Stage = "quote_drafted"
			}
			tombstone, tombErr := readBusinessRejectTombstone(root, response.Leads[idx].CanonicalID)
			if tombErr != nil {
				log.Printf("server: business read tombstone corrupt canonical=%s err=%v", response.Leads[idx].CanonicalID, tombErr)
				response.Leads[idx].Stage = "unknown"
				response.Leads[idx].ReadWarning = "tombstone unreadable"
				response.Leads[idx].Quote = nil
				response.Leads[idx].Analysis = nil
				continue
			}
			if tombstone != nil {
				// Rejected is terminal: the tombstone wins over project.json.
				response.Leads[idx].Stage = "rejected"
				response.Leads[idx].Rejected = tombstone
				continue
			}
		}
		// Post-bid stage truth lives in the project work directory's
		// project.json; it overrides the artifact-derived stage. ProjectDir
		// comes from the recorded dir_name, never recomputed from the
		// lead's current title.
		if st, found := projectStages[response.Leads[idx].CanonicalID]; found {
			response.Leads[idx].Stage = st.Stage
			if st.DirName != "" {
				response.Leads[idx].ProjectDir = st.DirName
			}
		}
		if deliveryRecord != nil && (response.Leads[idx].Stage == "delivered" || response.Leads[idx].Stage == "delivery_verification") {
			stage, facts, deliveryFound := deliveryRecord(response.Leads[idx].CanonicalID)
			if !deliveryFound {
				log.Printf("server: business delivery facts unavailable canonical=%s", response.Leads[idx].CanonicalID)
				response.Leads[idx].Stage = "delivery_verification"
				response.Leads[idx].ReadWarning = "delivery verification evidence unreadable"
			} else {
				response.Leads[idx].Stage = stage
				response.Leads[idx].DeliveryFacts = &facts
			}
		}
	}
	// Roles and cards reflect every projected lead, not just the returned
	// page; the page slice happens last so dashboard counts stay honest.
	response.Roles = businessRoles(response.Leads)
	response.Cards = businessCards(response.Leads)
	response.StageCounts = businessStageCounts(response.Leads)
	// Stage-card click filters the WHOLE lead set before the page slice, so
	// staged leads on later pages still show up (they are invisible to a
	// page-scoped filter). StageTotal reports the filtered count; the page
	// slice below then works on the filtered list.
	paged := response.Leads
	if stageFilter != "" {
		filtered := make([]businessLead, 0, len(response.Leads))
		for _, lead := range response.Leads {
			if leadMatchesStageFilter(lead.Stage, stageFilter) {
				filtered = append(filtered, lead)
			}
		}
		response.StageTotal = len(filtered)
		paged = filtered
	}
	filteredTotal := len(paged)
	if offset < 0 || offset >= len(paged) {
		response.Leads = []businessLead{}
	} else {
		end := offset + limit
		if end > len(paged) {
			end = len(paged)
		}
		response.Leads = paged[offset:end]
	}
	response.Offset = offset
	response.Limit = limit
	response.Returned = len(response.Leads)
	response.Truncated = offset+response.Returned < filteredTotal
	return response
}

func businessCards(leads []businessLead) []businessCard {
	var scouted, analyzed, quoteDrafted, bidSubmitted, building, acceptorReady, delivered, closed, rejected int
	for _, l := range leads {
		switch l.Stage {
		case "scouted":
			scouted++
		case "analyzed":
			analyzed++
		case "quote_drafted":
			quoteDrafted++
		case "bid_submitted", "awarded":
			bidSubmitted++
		case "building", "builder_done":
			building++
		case "accepted", "delivery_verification":
			acceptorReady++
		case "delivered":
			delivered++
		case "closed":
			closed++
		case "rejected":
			rejected++
		}
	}
	return []businessCard{
		{Role: "scout", Count: len(leads), Description: "Collected leads"},
		{Role: "analyst", Count: analyzed, Description: "Analysis complete"},
		{Role: "bidder", Count: quoteDrafted, Description: "Quote drafted"},
		{Role: "bid", Count: bidSubmitted, Description: "Bids submitted"},
		{Role: "builder", Count: building, Description: "In build"},
		{Role: "acceptor", Count: acceptorReady, Description: "Awaiting acceptance"},
		{Role: "delivery", Count: delivered, Description: "Delivered"},
		{Role: "closed", Count: closed, Description: "Closed"},
		{Role: "rejected", Count: rejected, Description: "Terminal — refused by reviewer"},
	}
}

type businessAdvanceRequest struct {
	Team         string   `json:"team"`
	Stage        string   `json:"stage"`
	LeadIDs      []string `json:"lead_ids"`
	Approved     bool     `json:"approved"`
	ApprovedBy   string   `json:"approved_by"`
	Amount       *float64 `json:"amount"`
	Currency     string   `json:"currency"`
	DurationDays *int64   `json:"duration_days"`
	Pitch        string   `json:"pitch"`
}

type businessAdvanceResult struct {
	CanonicalID string `json:"canonical_id"`
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
}

type businessAdvanceResponse struct {
	Team    string                  `json:"team"`
	Stage   string                  `json:"stage"`
	Results []businessAdvanceResult `json:"results"`
	Errors  []businessAdvanceResult `json:"errors"`
}

var businessPythonCandidates = []string{"python3", "python"}

func locateBusinessScriptDir() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for i := 0; i < 6; i++ {
			candidates = append(candidates, filepath.Join(dir, "scripts"))
			dir = filepath.Dir(dir)
		}
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 6; i++ {
			candidates = append(candidates, filepath.Join(dir, "scripts"))
			dir = filepath.Dir(dir)
		}
	}
	for _, cand := range candidates {
		if _, err := os.Stat(filepath.Join(cand, "freelancer_analyst.py")); err == nil {
			return cand
		}
	}
	return ""
}

func resolveBusinessPython() string {
	for _, name := range businessPythonCandidates {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func (s *Server) runBusinessScript(ctx context.Context, script string, args ...string) (string, string, error) {
	python := resolveBusinessPython()
	if python == "" {
		return "", "", errors.New("python interpreter not found on host")
	}
	full := append([]string{script}, args...)
	cmd := exec.CommandContext(ctx, python, full...)
	cmd.Env = append(os.Environ(), "FUSION_CONSOLE_DIR="+s.cfg.Server.DataDir)
	if filepath.Base(script) == "freelancer_analyst.py" {
		cmd.Env = append(cmd.Env, s.analystProviderEnv()...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// analystProviderEnv resolves gateway URL + key + model for the analyst
// subprocess, using the console's own [business] config + the configured
// providers/gateway-key. The analyst NEVER calls upstream model providers
// directly; traffic always flows through fusion-gateway.
func (s *Server) analystProviderEnv() []string {
	key, err := s.gatewayKey()
	if err != nil || strings.TrimSpace(key) == "" {
		return nil
	}
	base := s.gatewayBase()
	model := s.businessAnalystModel()
	return []string{
		"FUSION_GATEWAY_URL=" + base,
		"FUSION_GATEWAY_API_KEY=" + key,
		"FUSION_ANALYST_MODEL=" + model,
	}
}

// businessAnalystModel picks the analyst model:
//  1. business.model when set explicitly
//  2. the provider's default model when business.provider_id is set
//  3. the first enabled gateway provider's default model
//  4. the first enabled provider's default model
//  5. empty string (Python falls back to its built-in default)
func (s *Server) businessAnalystModel() string {
	if m := strings.TrimSpace(s.cfg.Business.Model); m != "" {
		return m
	}
	if pid := strings.TrimSpace(s.cfg.Business.ProviderID); pid != "" {
		for i := range s.cfg.Provider {
			if s.cfg.Provider[i].ID == pid {
				return strings.TrimSpace(s.cfg.Provider[i].DefaultModel())
			}
		}
	}
	for i := range s.cfg.Provider {
		p := &s.cfg.Provider[i]
		if p.Enabled && p.Type == "gateway" {
			if m := strings.TrimSpace(p.DefaultModel()); m != "" {
				return m
			}
		}
	}
	for i := range s.cfg.Provider {
		p := &s.cfg.Provider[i]
		if p.Enabled {
			if m := strings.TrimSpace(p.DefaultModel()); m != "" {
				return m
			}
		}
	}
	return ""
}

var requireBusinessOwnershipForTest = func(s *Server, ctx context.Context, resourceType, resourceKey, action string) (BusinessLease, error) {
	return s.requireBusinessOwnership(ctx, resourceType, resourceKey, action)
}

func (s *Server) handleTeamBusinessAdvance(w http.ResponseWriter, r *http.Request) {
	var req businessAdvanceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Team != freelancerBusinessTeam {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "business workbench unavailable for this team"})
		return
	}
	stage := strings.ToLower(strings.TrimSpace(req.Stage))
	if stage != "analyst" && stage != "bidder" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stage must be 'analyst' or 'bidder'"})
		return
	}
	if len(req.LeadIDs) == 0 || len(req.LeadIDs) > 25 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lead_ids must contain 1..25 canonical ids"})
		return
	}
	for _, id := range req.LeadIDs {
		if _, _, ok := businessCanonicalIdentity(map[string]any{"canonical_id": id, "project_id": json.Number(strings.TrimPrefix(id, "freelancer:"))}); !ok && strings.HasPrefix(id, "freelancer:") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid canonical_id: " + id})
			return
		}
		if !strings.HasPrefix(id, "freelancer:") && !strings.HasPrefix(id, "freelancer_email:") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid canonical_id: " + id})
			return
		}
	}
	if stage == "bidder" {
		if !req.Approved || strings.TrimSpace(req.ApprovedBy) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bidder stage requires approved=true and approved_by"})
			return
		}
		if req.Amount == nil || *req.Amount <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bidder stage requires amount > 0"})
			return
		}
		if req.DurationDays == nil || *req.DurationDays <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bidder stage requires duration_days > 0"})
			return
		}
		if strings.TrimSpace(req.Pitch) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bidder stage requires pitch"})
			return
		}
	}

	scriptDir := locateBusinessScriptDir()
	if scriptDir == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "script directory unavailable"})
		return
	}
	analysisRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis")
	quoteRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "quotes")

	resp := businessAdvanceResponse{Team: req.Team, Stage: stage, Results: []businessAdvanceResult{}, Errors: []businessAdvanceResult{}}

	if stage == "analyst" {
		// Lock in sorted canonical-id order: two concurrent batch requests
		// with overlapping leads in different orders would otherwise ABBA-
		// deadlock while the analyst script runs under the held locks.
		orderedIDs := append([]string(nil), req.LeadIDs...)
		sort.Strings(orderedIDs)
		filtered := make([]string, 0, len(req.LeadIDs))
		heldLocks := make([]*sync.Mutex, 0, len(req.LeadIDs))
		defer func() {
			for _, mu := range heldLocks {
				mu.Unlock()
			}
		}()
		for _, id := range orderedIDs {
			mu := s.businessLeadLock(id)
			mu.Lock()
			tomb, tombErr := readBusinessRejectTombstone(s.cfg.Server.DataDir, id)
			if tombErr != nil {
				mu.Unlock()
				log.Printf("server: business analyst tombstone failed canonical=%s err=%v", id, tombErr)
				if len(req.LeadIDs) == 1 {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "tombstone read failed: " + tombErr.Error(), "canonical_id": id})
					return
				}
				resp.Errors = append(resp.Errors, businessAdvanceResult{CanonicalID: id, Status: "error", Detail: "tombstone read failed"})
				continue
			}
			if tomb != nil {
				mu.Unlock()
				if len(req.LeadIDs) == 1 {
					writeJSON(w, http.StatusConflict, map[string]string{"error": "lead is rejected", "canonical_id": id})
					return
				}
				resp.Errors = append(resp.Errors, businessAdvanceResult{CanonicalID: id, Status: "rejected"})
				continue
			}
			if _, err := archiveBusinessArtifacts(s.cfg.Server.DataDir, id); err != nil {
				mu.Unlock()
				log.Printf("server: business analyst archive failed canonical=%s err=%v", id, err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "archive failed: " + err.Error()})
				return
			}
			heldLocks = append(heldLocks, mu)
			filtered = append(filtered, id)
		}
		if len(filtered) == 0 {
			log.Printf("server: business advance stage=analyst all filtered rejected=%d", len(resp.Errors))
			writeJSON(w, http.StatusOK, resp)
			return
		}
		if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
			// Daemon mode: the daemon owns analysis, quote drafting, and the
			// quote_drafted transition. Route every lead through lead.analyze
			// with a bounded worker group; results surface in deterministic
			// input order. The filtered leads' locks are still held by this
			// request, so the skip auto-reject runs lock-free like the legacy
			// quote auto-draft below.
			results := make([]businessAdvanceResult, len(filtered))
			fails := make([]businessAdvanceResult, len(filtered))
			sem := make(chan struct{}, 4)
			var wg sync.WaitGroup
			for i, id := range filtered {
				wg.Add(1)
				go func(i int, id string) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					res, err := s.analyzeBusinessLeadDaemon(r.Context(), id)
					if err != nil {
						fails[i] = businessAdvanceResult{CanonicalID: id, Status: "analysis_failed", Detail: err.Error()}
						return
					}
					if res.Recommendation == "skip" {
						reason := "analyst recommendation skip (weak fit, no quote suggestion)"
						if rejErr := s.autoRejectBusinessLead(id, "system", reason); rejErr != nil {
							log.Printf("server: business analyst daemon skip reject failed canonical=%s err=%v", id, rejErr)
							fails[i] = businessAdvanceResult{CanonicalID: id, Status: "error", Detail: rejErr.Error()}
							return
						}
						log.Printf("server: business analyst daemon skipped lead canonical=%s", id)
						fails[i] = businessAdvanceResult{CanonicalID: id, Status: "rejected", Detail: reason}
						return
					}
					results[i] = businessAdvanceResult{CanonicalID: id, Status: "analyzed", Detail: res.FitTier}
				}(i, id)
			}
			wg.Wait()
			for _, f := range fails {
				if f.CanonicalID != "" {
					resp.Errors = append(resp.Errors, f)
				}
			}
			for _, res := range results {
				if res.CanonicalID != "" {
					resp.Results = append(resp.Results, res)
				}
			}
			log.Printf("server: business advance stage=analyst daemon analyzed=%d errors=%d", len(resp.Results), len(resp.Errors))
			writeJSON(w, http.StatusOK, resp)
			return
		}
		args := []string{filepath.Join(scriptDir, "freelancer_analyst.py"), "--data-root", analysisRoot}
		for _, id := range filtered {
			args = append(args, "--lead-id", id)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		stdout, stderr, runErr := s.runBusinessScript(ctx, args[0], args[1:]...)
		if runErr != nil {
			log.Printf("server: business analyst failed: %v stderr=%s", runErr, strings.TrimSpace(stderr))
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "analyst execution failed", "detail": strings.TrimSpace(stderr)})
			return
		}
		var summary struct {
			Written []struct {
				CanonicalID string `json:"canonical_id"`
				FitTier     string `json:"fit_tier"`
				Path        string `json:"path"`
			} `json:"written"`
			Missing []string `json:"missing"`
		}
		if err := json.Unmarshal([]byte(stdout), &summary); err != nil {
			log.Printf("server: business analyst stdout parse failed: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "analyst output unreadable"})
			return
		}
		for _, row := range summary.Written {
			// Auto-draft the quote from the analyst suggestion so the lead
			// lands in the Bidder queue without a manual drafting step. The
			// bid itself still needs the human approve/confirm flow.
			drafted, draftErr := draftBusinessQuoteFromAnalysis(s.cfg.Server.DataDir, row.CanonicalID)
			if draftErr != nil {
				log.Printf("server: business analyst quote auto-draft failed canonical=%s err=%v", row.CanonicalID, draftErr)
			} else if drafted {
				log.Printf("server: business analyst quote auto-drafted canonical=%s", row.CanonicalID)
			}
			resp.Results = append(resp.Results, businessAdvanceResult{CanonicalID: row.CanonicalID, Status: "analyzed", Detail: row.FitTier})
		}
		for _, cid := range summary.Missing {
			resp.Errors = append(resp.Errors, businessAdvanceResult{CanonicalID: cid, Status: "missing_lead"})
		}
		log.Printf("server: business advance stage=analyst analyzed=%d missing=%d", len(resp.Results), len(resp.Errors))
		writeJSON(w, http.StatusOK, resp)
		return
	}

	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "USD"
	}
	for _, id := range req.LeadIDs {
		lease, err := requireBusinessOwnershipForTest(s, r.Context(), "freelancer_account", "freelancer:authenticated-user", "bidder.draft")
		if err != nil {
			log.Printf("server: business bidder ownership denied canonical=%s err=%v", id, err)
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "canonical_id": id})
			return
		}
		mu := s.businessLeadLock(id)
		mu.Lock()
		outcome, isErr, detail, hardFail := func() (string, bool, string, bool) {
			defer mu.Unlock()
			tomb, tombErr := readBusinessRejectTombstone(s.cfg.Server.DataDir, id)
			if tombErr != nil {
				log.Printf("server: business bidder tombstone failed canonical=%s err=%v", id, tombErr)
				return "error", true, "tombstone read failed: " + tombErr.Error(), len(req.LeadIDs) == 1
			}
			if tomb != nil {
				return "rejected", true, "lead is rejected", len(req.LeadIDs) == 1
			}
			if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "bidder.archive"); err != nil {
				log.Printf("server: business bidder archive ownership denied canonical=%s err=%v", id, err)
				return "ownership_denied", true, err.Error(), true
			}
			if _, err := archiveBusinessQuote(s.cfg.Server.DataDir, id); err != nil {
				log.Printf("server: business bidder archive failed canonical=%s err=%v", id, err)
				return "error", true, "archive failed: " + err.Error(), true
			}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			stdout, stderr, runErr := s.runBusinessScript(ctx,
				filepath.Join(scriptDir, "freelancer_bidder.py"),
				"--lead-id", id,
				"--amount", fmt.Sprintf("%.2f", *req.Amount),
				"--currency", currency,
				"--duration-days", fmt.Sprintf("%d", *req.DurationDays),
				"--pitch", req.Pitch,
				"--approved-by", req.ApprovedBy,
				"--analysis-root", analysisRoot,
				"--quote-root", quoteRoot,
			)
			cancel()
			if runErr != nil {
				return "bidder_failed", true, strings.TrimSpace(stderr), false
			}
			var summary struct {
				CanonicalID string `json:"canonical_id"`
				Status      string `json:"status"`
				Written     string `json:"written"`
			}
			if err := json.Unmarshal([]byte(stdout), &summary); err != nil {
				return "bidder_output_unreadable", true, "", false
			}
			return summary.Status, false, summary.Written, false
		}()
		if hardFail {
			code := http.StatusBadGateway
			if outcome == "rejected" || outcome == "ownership_denied" {
				code = http.StatusConflict
			}
			writeJSON(w, code, map[string]string{"error": detail, "canonical_id": id})
			return
		}
		if isErr {
			resp.Errors = append(resp.Errors, businessAdvanceResult{CanonicalID: id, Status: outcome, Detail: detail})
			continue
		}
		resp.Results = append(resp.Results, businessAdvanceResult{CanonicalID: id, Status: outcome, Detail: detail})
	}
	log.Printf("server: business advance stage=bidder drafted=%d failed=%d", len(resp.Results), len(resp.Errors))
	writeJSON(w, http.StatusOK, resp)
}

func parseBusinessLeadPage(query url.Values) (int, int, string) {
	offset := 0
	limit := businessLeadLimit
	if v := query.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, "offset must be a non-negative integer"
		}
		offset = n
	}
	if v := query.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > businessLeadLimitMax {
			return 0, 0, fmt.Sprintf("limit must be an integer between 1 and %d", businessLeadLimitMax)
		}
		limit = n
	}
	return offset, limit, ""
}

func (s *Server) handleTeamBusiness(w http.ResponseWriter, r *http.Request) {
	team := r.URL.Query().Get("team")
	if team == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team required"})
		return
	}
	if team != freelancerBusinessTeam {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "business workbench unavailable for this team"})
		return
	}
	offset, limit, bad := parseBusinessLeadPage(r.URL.Query())
	if bad != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": bad})
		return
	}
	stageFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("stage")))
	response := readTeamBusinessProjection(s.cfg.Server.DataDir, s.businessLeadRecords(), offset, limit, stageFilter, s.resolveBusinessDelivery)
	response.RingHealth = s.businessRingHealth()
	response.Team = team
	log.Printf("server: business workbench read: team=%s source=%s leads=%d warnings=%d", team, response.Source, len(response.Leads), len(response.Warnings))
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleTeamBusinessHistory(w http.ResponseWriter, r *http.Request) {
	team := r.URL.Query().Get("team")
	if team == "" || team != freelancerBusinessTeam {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team must be freelancer-business"})
		return
	}
	canonicalID := strings.TrimSpace(r.URL.Query().Get("lead_id"))
	if canonicalID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lead_id required"})
		return
	}
	if err := businessCanonicalIDValid(canonicalID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid lead_id: " + err.Error()})
		return
	}
	if businessCanonicalSafe(canonicalID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid lead_id: not encodable"})
		return
	}
	historyRoot := businessHistoryRoot(s.cfg.Server.DataDir, canonicalID)
	entries, err := os.ReadDir(historyRoot)
	if err != nil && !os.IsNotExist(err) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history unreadable: " + err.Error()})
		return
	}
	type versionEntry struct {
		Version     string               `json:"version"`
		HasAnalysis bool                 `json:"has_analysis"`
		HasQuote    bool                 `json:"has_quote"`
		Rework      *businessReworkAudit `json:"rework"`
		Reject      *businessRejection   `json:"reject"`
	}
	versions := make([]versionEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "v") {
			continue
		}
		vdir := filepath.Join(historyRoot, e.Name())
		ve := versionEntry{Version: e.Name()}
		if _, err := os.Stat(filepath.Join(vdir, "analysis.json")); err == nil {
			ve.HasAnalysis = true
		}
		if _, err := os.Stat(filepath.Join(vdir, "quote.json")); err == nil {
			ve.HasQuote = true
		}
		if data, err := os.ReadFile(filepath.Join(vdir, "rework.json")); err == nil {
			var rw businessReworkAudit
			if json.Unmarshal(data, &rw) == nil {
				ve.Rework = &rw
			}
		}
		if data, err := os.ReadFile(filepath.Join(vdir, "reject.json")); err == nil {
			var rj businessRejection
			if json.Unmarshal(data, &rj) == nil {
				ve.Reject = &rj
			}
		}
		versions = append(versions, ve)
	}
	currentVersion := ""
	if len(versions) > 0 {
		currentVersion = versions[len(versions)-1].Version
	}
	log.Printf("server: business history read canonical=%s versions=%d", canonicalID, len(versions))
	writeJSON(w, http.StatusOK, map[string]any{
		"team":            team,
		"canonical_id":    canonicalID,
		"current_version": currentVersion,
		"versions":        versions,
	})
}

type businessRejectRequest struct {
	Team       string   `json:"team"`
	LeadIDs    []string `json:"lead_ids"`
	Reason     string   `json:"reason"`
	RejectedBy string   `json:"rejected_by"`
}

type businessRejectResult struct {
	CanonicalID string `json:"canonical_id"`
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
}

type businessRejectResponse struct {
	Team    string                 `json:"team"`
	Results []businessRejectResult `json:"results"`
}

type businessReworkRequest struct {
	Team       string `json:"team"`
	LeadID     string `json:"lead_id"`
	Reason     string `json:"reason"`
	ReworkedBy string `json:"reworked_by"`
}

type businessReworkResponse struct {
	Team            string `json:"team"`
	CanonicalID     string `json:"canonical_id"`
	Status          string `json:"status"`
	ArchivedVersion string `json:"archived_version"`
}

func (s *Server) businessLeadStageFor(canonicalID string) (string, error) {
	// 2026-12-29 cutover: the domain-factory lead_stage_state table is the
	// stage authority. Any stage.get failure (transport or unknown lead)
	// falls back to the legacy stage files so integration-disabled
	// installs and not-yet-migrated leads keep working.
	if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
		if state, err := s.domainFactory.stageGet(canonicalID); err == nil && state.Stage != "" {
			return state.Stage, nil
		} else if err != nil {
			log.Printf("server: business stage.get unavailable canonical=%s err=%v (legacy stage-file fallback)", canonicalID, err)
		}
	}
	// The reject tombstone is always the later human decision: it wins over
	// a project.json stage written before the reject, so a tombstoned lead
	// can never re-enter the bid gate.
	r, err := readBusinessRejectTombstone(s.cfg.Server.DataDir, canonicalID)
	if err != nil {
		return "", fmt.Errorf("tombstone read failed: %w", err)
	}
	if r != nil {
		return "rejected", nil
	}
	if stage, found, err := s.readBusinessProjectStage(canonicalID); err != nil {
		return "", fmt.Errorf("project stage read failed: %w", err)
	} else if found {
		return stage, nil
	}
	analysisPath, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	_, qErr := os.Stat(quotePath)
	if qErr == nil {
		return "quote_drafted", nil
	}
	_, aErr := os.Stat(analysisPath)
	if aErr == nil {
		return "analyzed", nil
	}
	return "scouted", nil
}

func (s *Server) handleTeamBusinessReject(w http.ResponseWriter, r *http.Request) {
	var req businessRejectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Team != freelancerBusinessTeam {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "business workbench unavailable for this team"})
		return
	}
	if len(req.LeadIDs) == 0 || len(req.LeadIDs) > 25 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lead_ids must contain 1..25 canonical ids"})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || len(reason) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reason must be 1..500 chars"})
		return
	}
	rejectedBy := strings.TrimSpace(req.RejectedBy)
	if rejectedBy == "" || len(rejectedBy) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rejected_by must be 1..120 chars"})
		return
	}
	resp := businessRejectResponse{Team: req.Team, Results: []businessRejectResult{}}
	for _, id := range req.LeadIDs {
		if err := businessCanonicalIDValid(id); err != nil {
			resp.Results = append(resp.Results, businessRejectResult{CanonicalID: id, Status: "invalid", Detail: err.Error()})
			continue
		}
		if businessCanonicalSafe(id) == "" {
			resp.Results = append(resp.Results, businessRejectResult{CanonicalID: id, Status: "invalid", Detail: "canonical id not encodable"})
			continue
		}
		mu := s.businessLeadLock(id)
		mu.Lock()
		result := func() businessRejectResult {
			defer mu.Unlock()
			stage, stageErr := s.businessLeadStageFor(id)
			if stageErr != nil {
				return businessRejectResult{CanonicalID: id, Status: "error", Detail: stageErr.Error()}
			}
			if stage == "rejected" {
				return businessRejectResult{CanonicalID: id, Status: "already_rejected"}
			}
			if stage != "analyzed" && stage != "quote_drafted" {
				return businessRejectResult{CanonicalID: id, Status: "skipped", Detail: "lead in stage " + stage}
			}
			version, err := archiveBusinessArtifacts(s.cfg.Server.DataDir, id)
			if err != nil {
				log.Printf("server: business reject archive failed canonical=%s err=%v", id, err)
				return businessRejectResult{CanonicalID: id, Status: "error", Detail: "archive failed: " + err.Error()}
			}
			if version == "" {
				version = "v001"
			}
			if err := writeBusinessRejectTombstone(s.cfg.Server.DataDir, id, rejectedBy, reason, stage, version); err != nil {
				log.Printf("server: business reject tombstone failed canonical=%s err=%v", id, err)
				return businessRejectResult{CanonicalID: id, Status: "error", Detail: "tombstone failed: " + err.Error()}
			}
			// Keep the project workdir stage in sync: rejected is terminal
			// and must win over any pre-bid stage recorded in project.json.
			if dir, found := findBusinessProjectDir(s.cfg.Server.DataDir, id); found {
				if err := s.setBusinessProjectStage(id, dir, "rejected"); err != nil {
					log.Printf("server: business reject project stage sync failed canonical=%s err=%v", id, err)
					return businessRejectResult{CanonicalID: id, Status: "error", Detail: "project stage sync failed: " + err.Error()}
				}
			}
			return businessRejectResult{CanonicalID: id, Status: "rejected", Detail: version}
		}()
		resp.Results = append(resp.Results, result)
	}
	log.Printf("server: business reject team=%s results=%d", req.Team, len(resp.Results))
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTeamBusinessRework(w http.ResponseWriter, r *http.Request) {
	var req businessReworkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Team != freelancerBusinessTeam {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "business workbench unavailable for this team"})
		return
	}
	cid := strings.TrimSpace(req.LeadID)
	if cid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lead_id required"})
		return
	}
	if err := businessCanonicalIDValid(cid); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid lead_id: " + err.Error()})
		return
	}
	if businessCanonicalSafe(cid) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid lead_id: not encodable"})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || len(reason) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reason must be 1..500 chars"})
		return
	}
	reworkedBy := strings.TrimSpace(req.ReworkedBy)
	if reworkedBy == "" || len(reworkedBy) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reworked_by must be 1..120 chars"})
		return
	}
	mu := s.businessLeadLock(cid)
	mu.Lock()
	defer mu.Unlock()
	stage, stageErr := s.businessLeadStageFor(cid)
	if stageErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "stage read failed: " + stageErr.Error()})
		return
	}
	if stage == "rejected" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "lead is rejected"})
		return
	}
	if stage != "quote_drafted" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rework requires quote_drafted stage, got " + stage})
		return
	}
	version, err := archiveBusinessArtifacts(s.cfg.Server.DataDir, cid)
	if err != nil {
		log.Printf("server: business rework archive failed canonical=%s err=%v", cid, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "archive failed: " + err.Error()})
		return
	}
	if version == "" {
		version = "v001"
	}
	if err := writeBusinessReworkAudit(s.cfg.Server.DataDir, cid, version, reworkedBy, reason); err != nil {
		log.Printf("server: business rework audit failed canonical=%s err=%v", cid, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "rework audit failed: " + err.Error()})
		return
	}
	// Rework sends the lead back to the analyst: the project workdir stage
	// must follow, otherwise the lead stays bidable at quote_drafted.
	if dir, found := findBusinessProjectDir(s.cfg.Server.DataDir, cid); found {
		if err := s.setBusinessProjectStage(cid, dir, "analyzed"); err != nil {
			log.Printf("server: business rework project stage sync failed canonical=%s err=%v", cid, err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project stage sync failed: " + err.Error()})
			return
		}
	}
	log.Printf("server: business rework canonical=%s version=%s by=%s", cid, version, reworkedBy)
	writeJSON(w, http.StatusOK, businessReworkResponse{Team: req.Team, CanonicalID: cid, Status: "reworked", ArchivedVersion: version})
}

// handleTeamBusinessLeadDispatch is the Business page per-lead ring trigger.
// GUI only (operator architecture 2026-12-28): the console binds the lead to
// a domain-factory project (idempotent — project.create has no dedupe, so an
// existing project for the lead is reused) and forwards one factory_ring
// dispatch to cowork carrying project_id/lead_id/studio_team. All business
// logic stays in domain-factory/cowork; the console stores nothing.
func (s *Server) handleTeamBusinessLeadDispatch(w http.ResponseWriter, r *http.Request) {
	if !s.requireCowork(w) {
		return
	}
	workflowID := strings.TrimSpace(s.cfg.Cowork.BusinessWorkflowID)
	if workflowID == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "cowork.business_workflow_id is not configured", "code": "workflow_not_configured"})
		return
	}
	studioTeam := strings.TrimSpace(s.cfg.Cowork.StudioTeam)
	if studioTeam == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "cowork.studio_team is not configured: the ring work stages need an agent-studio team to execute", "code": "studio_team_not_configured"})
		return
	}
	canonicalID := r.PathValue("canonical_id")
	if strings.TrimSpace(canonicalID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "canonical_id required"})
		return
	}
	rows, err := s.domainFactory.leadExport()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory lead export failed: " + err.Error()})
		return
	}
	var lead *leadExportRow
	for i := range rows.Rows {
		if rows.Rows[i].CanonicalID == canonicalID {
			lead = &rows.Rows[i]
			break
		}
	}
	if lead == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "lead not found in domain-factory export: " + canonicalID, "code": "lead_not_found"})
		return
	}
	projects, err := s.domainFactory.projectList()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory project list failed: " + err.Error()})
		return
	}
	projectID := ""
	for _, p := range projects {
		if p.LeadID == lead.ID {
			projectID = p.ID
			break
		}
	}
	if projectID == "" {
		created, err := s.domainFactory.projectCreate(lead.ID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory project create failed: " + err.Error()})
			return
		}
		projectID = created.ID
		log.Printf("server: business lead bound to new domain-factory project canonical=%s lead=%s project=%s", canonicalID, lead.ID, projectID)
	}
	res, err := s.cowork.dispatch(workflowID, map[string]any{
		"project_ref": canonicalID,
		"project_id":  projectID,
		"lead_id":     lead.ID,
		"studio_team": studioTeam,
	}, map[string]any{"source": "business_workbench", "canonical_id": canonicalID, "project_id": projectID})
	if err != nil {
		log.Printf("server: business lead dispatch failed canonical=%s workflow=%s err=%v", canonicalID, workflowID, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "cowork dispatch failed: " + err.Error()})
		return
	}
	// Observe the run outcome for the workbench health banner without
	// blocking the operator's click.
	go s.watchBusinessRingOutcome(res.JobID)
	log.Printf("server: business lead dispatched canonical=%s project=%s workflow=%s job=%s state=%s", canonicalID, projectID, workflowID, res.JobID, res.RunState)
	writeJSON(w, http.StatusOK, map[string]string{"job_id": res.JobID, "project_id": projectID, "run_state": res.RunState})
}

// handleTeamBusinessGatesPending proxies the domain-factory approval store for
// the Business page G1 card (2026-12-28: the G1 record lives in domain-factory,
// the cowork gate pause consumes its decision). Filter is server-side thin:
// only pending quote-approve rows are surfaced; the console stores nothing.
// businessGateLead is the evidence a human needs to decide a G1 gate:
// without it the operator would approve or reject blind.
type businessGateLead struct {
	LeadID         string   `json:"lead_id"`
	CanonicalID    string   `json:"canonical_id"`
	Title          string   `json:"title"`
	Stage          string   `json:"stage,omitempty"`
	BudgetMin      *float64 `json:"budget_min,omitempty"`
	BudgetMax      *float64 `json:"budget_max,omitempty"`
	Currency       string   `json:"currency,omitempty"`
	FitTier        string   `json:"fit_tier,omitempty"`
	Recommendation string   `json:"recommendation,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	QuoteAmount    *float64 `json:"quote_amount,omitempty"`
	QuoteCurrency  string   `json:"quote_currency,omitempty"`
}

type businessGateApproval struct {
	approvalRow
	Lead *businessGateLead `json:"lead,omitempty"`
}

func businessGateLeadEvidence(projectID string, projects []projectRow, export *leadExportResult) *businessGateLead {
	leadID := ""
	for _, project := range projects {
		if project.ID == projectID {
			leadID = project.LeadID
			break
		}
	}
	if leadID == "" {
		return nil
	}
	for _, row := range export.Rows {
		if row.ID != leadID {
			continue
		}
		lead := &businessGateLead{LeadID: row.ID, CanonicalID: row.CanonicalID, Title: row.Title, Stage: row.Stage}
		if row.Record != nil {
			if budget, ok := row.Record["budget"].(map[string]any); ok {
				if v, ok := budget["minimum"].(float64); ok {
					lead.BudgetMin = &v
				}
				if v, ok := budget["maximum"].(float64); ok {
					lead.BudgetMax = &v
				}
			}
			if currency, ok := row.Record["currency"].(map[string]any); ok {
				if code, ok := currency["code"].(string); ok {
					lead.Currency = code
				}
			}
		}
		var analysis struct {
			FitTier        string `json:"fit_tier"`
			Recommendation string `json:"recommendation"`
			Summary        string `json:"summary"`
		}
		if row.AnalysisJSON != "" && json.Unmarshal([]byte(row.AnalysisJSON), &analysis) == nil {
			lead.FitTier = analysis.FitTier
			lead.Recommendation = analysis.Recommendation
			lead.Summary = analysis.Summary
		}
		var quote struct {
			Amount   *float64 `json:"amount"`
			Currency string   `json:"currency"`
		}
		if row.QuoteJSON != "" && json.Unmarshal([]byte(row.QuoteJSON), &quote) == nil {
			lead.QuoteAmount = quote.Amount
			lead.QuoteCurrency = quote.Currency
		}
		return lead
	}
	return nil
}

func (s *Server) handleTeamBusinessGatesPending(w http.ResponseWriter, r *http.Request) {
	res, err := s.domainFactory.approvalList()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory approval list failed: " + err.Error()})
		return
	}
	pending := []businessGateApproval{}
	needsEvidence := false
	for _, row := range res.Approvals {
		if row.Status == "pending" && row.Action == "quote-approve" {
			if row.ProjectID != "" {
				needsEvidence = true
			}
			pending = append(pending, businessGateApproval{approvalRow: row})
		}
	}
	if needsEvidence {
		projects, err := s.domainFactory.projectList()
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory project list failed: " + err.Error()})
			return
		}
		export, err := s.domainFactory.leadExport()
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory lead export failed: " + err.Error()})
			return
		}
		resolvable := pending[:0]
		for i := range pending {
			lead := businessGateLeadEvidence(pending[i].ProjectID, projects, &export)
			if lead == nil {
				// An approval whose project cannot be resolved is undecidable:
				// filter it instead of rendering a blind card.
				log.Printf("server: gate approval id=%d project=%s unresolvable, filtered from the card list", pending[i].ID, pending[i].ProjectID)
				continue
			}
			pending[i].Lead = lead
			resolvable = append(resolvable, pending[i])
		}
		pending = resolvable
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": pending, "count": len(pending)})
}

// handleTeamBusinessGateDecide forwards the human G1 decision into the
// domain-factory approval store (approval.decide, CAS rowid via harness gates
// when wired). Decision vocabulary is domain-factory's: approve | reject.
func (s *Server) handleTeamBusinessGateDecide(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Decision string `json:"decision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "decision must be approve or reject"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("gate_id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gate id must be a positive approval rowid"})
		return
	}
	if _, err := s.domainFactory.approvalDecide(id, req.Decision, nil); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "domain-factory approval decide failed: " + err.Error()})
		return
	}
	log.Printf("server: business gate decided id=%d decision=%s", id, req.Decision)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "decision": req.Decision})
}
