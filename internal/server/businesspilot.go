package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// V2.2.1 pilot journal: the append-only local record of every commercial
// fact the console observes (acquisition, filtering, G1/G2 decisions,
// operations, receipts, disputes, acceptance, payments, labor handling
// time). One JSON object per line, Unicode-safe, fsynced after each append.
// The journal is evidence, not authority: factory-ai owns commercial state.

// PilotEvent is one journal line. EventID is derived from source + the
// stable fact keys (external_id/bid_id/message_id) so the same fact seen
// twice — API and email say — keeps one identity, while the same external
// id from a different source stays distinct.
type PilotEvent struct {
	EventID    string         `json:"event_id"`
	Kind       string         `json:"kind"`
	Source     string         `json:"source"`
	TenantID   string         `json:"tenant_id"`
	OccurredAt time.Time      `json:"occurred_at"`
	Facts      map[string]any `json:"facts"`
}

// stableFactKeys are the fact fields that identify a fact across imports.
// Sorted before hashing so JSON key order never changes the identity.
var stableFactKeys = []string{"bid_id", "external_id", "message_id", "operation_id", "report_id"}

func deriveEventID(e *PilotEvent) string {
	parts := []string{e.Source, e.Kind}
	for _, k := range stableFactKeys {
		if v, ok := e.Facts[k]; ok {
			parts = append(parts, fmt.Sprintf("%v", v))
		}
	}
	sort.Strings(parts[2:])
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:12])
}

// PilotJournal is the per-tenant append-only journal.
type PilotJournal struct {
	mu     sync.Mutex
	dir    string
	path   string
	tenant string
}

// NewPilotJournal targets <dir>/business-team/pilot/<tenant>/events.jsonl.
func NewPilotJournal(dataDir, tenant string) *PilotJournal {
	dir := filepath.Join(dataDir, "business-team", "pilot", tenant)
	return &PilotJournal{dir: dir, path: filepath.Join(dir, "events.jsonl"), tenant: tenant}
}

// Path exposes the journal file for tests and the import tooling.
func (j *PilotJournal) Path() string { return j.path }

// Append writes one event with a fsync (atomic line append protocol).
func (j *PilotJournal) Append(e PilotEvent) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return fmt.Errorf("pilot journal mkdir: %w", err)
	}
	if e.EventID == "" {
		e.EventID = deriveEventID(&e)
	}
	if e.TenantID == "" {
		e.TenantID = j.tenant
	}
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("pilot journal encode: %w", err)
	}
	f, err := os.OpenFile(j.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("pilot journal open: %w", err)
	}
	defer f.Close()
	// One Write call per line: O_APPEND makes it atomic on local filesystems.
	if _, err := f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("pilot journal write: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("pilot journal fsync: %w", err)
	}
	return nil
}

// ReadAfter returns valid events after offset, the new safe offset, and a
// quarantine note when the next line was malformed or torn. A bad line never
// advances the cursor: the torn bytes are moved to a quarantine file and the
// journal is truncated back to the valid prefix; reads stop there so the
// operator sees the boundary instead of silently skipping data.
func (j *PilotJournal) ReadAfter(offset int64) ([]PilotEvent, int64, string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	data, err := os.ReadFile(j.path)
	if os.IsNotExist(err) {
		return nil, offset, "", nil
	}
	if err != nil {
		return nil, offset, "", fmt.Errorf("pilot journal read: %w", err)
	}
	if int64(len(data)) < offset {
		return nil, offset, "", fmt.Errorf("pilot journal shrank under the cursor (offset %d > size %d)", offset, len(data))
	}
	events := []PilotEvent{}
	pos := offset
	quarantine := ""
	for pos < int64(len(data)) {
		nl := strings.IndexByte(string(data[pos:]), '\n')
		if nl < 0 {
			// Torn tail: crash mid-append. Quarantine and truncate.
			q, qerr := j.quarantine(data[pos:], "truncated tail")
			if qerr != nil {
				return events, pos, "", qerr
			}
			if err := os.Truncate(j.path, pos); err != nil {
				return events, pos, "", fmt.Errorf("pilot journal truncate: %w", err)
			}
			quarantine = q
			break
		}
		line := string(data[pos : pos+int64(nl)])
		var e PilotEvent
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.EventID == "" {
			q, qerr := j.quarantine(data[pos:pos+int64(nl)+1], "malformed line")
			if qerr != nil {
				return events, pos, "", qerr
			}
			if err := os.Truncate(j.path, pos); err != nil {
				return events, pos, "", fmt.Errorf("pilot journal truncate: %w", err)
			}
			quarantine = q
			break
		}
		events = append(events, e)
		pos += int64(nl) + 1
	}
	return events, pos, quarantine, nil
}

// quarantine moves bad journal bytes aside (never deleted) and returns the
// quarantine file name.
func (j *PilotJournal) quarantine(bad []byte, reason string) (string, error) {
	name := fmt.Sprintf("events.quarantine-%d.jsonl", time.Now().UnixNano())
	qpath := filepath.Join(j.dir, name)
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return "", err
	}
	entry := map[string]string{"reason": reason, "bytes": string(bad)}
	blob, err := json.Marshal(entry)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(qpath, append(blob, '\n'), 0600); err != nil {
		return "", err
	}
	log.Printf("server: pilot journal quarantined %s (%s, %d bytes)", name, reason, len(bad))
	return name, nil
}

// PilotPolicy is the structured admission policy: minimum fit score, maximum
// budget, and the daily lead quota.
type PilotPolicy struct {
	FitMin     int     `json:"fit_min"`
	BudgetMax  float64 `json:"budget_max"`
	DailyQuota int     `json:"daily_quota"`
}

// PilotAdmission is a structured admission verdict. There is no dispatch
// here by construction: admission only classifies and proposes review
// candidates; humans decide through G1/G2.
type PilotAdmission struct {
	Decision       string   `json:"decision"` // review_candidate | rejected
	Reasons        []string `json:"reasons,omitempty"`
	CandidateKinds []string `json:"candidate_kinds,omitempty"`
	Dispatched     []string `json:"dispatched,omitempty"`
	FitScore       int      `json:"fit_score"`
	Budget         float64  `json:"budget"`
}

func factInt(facts map[string]any, key string) (int, bool) {
	switch v := facts[key].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	}
	return 0, false
}

func factFloat(facts map[string]any, key string) (float64, bool) {
	switch v := facts[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	}
	return 0, false
}

// approvedMaterialScopes mirrors the gateway task-policy vocabulary.
// Contract 01: before gateway strong binding, materials with no_llm,
// strict local-only, restricted data, or unknown scope stay at the
// source — they never enter the pilot journal.
var approvedMaterialScopes = map[string]bool{
	"auto":        true,
	"local_first": true,
	"cloud_first": true,
	"cloud_only":  true,
	"explicit":    true,
}

// ScopeGate consults the material-scope admission authority
// (fusion-guard#62, settlement P2). It returns "" when the material is
// cleared, a canonical guard reason (restricted / no_llm / local_only /
// unknown_scope) when blocked, or an error when the authority is
// unreachable — consumers must fail closed on error.
type ScopeGate func(kind string, facts map[string]any, source string) (string, error)

var scopeGate ScopeGate

// SetScopeGate installs the guard-backed admission gate at server init.
func SetScopeGate(g ScopeGate) { scopeGate = g }

// SetScopeGateForTest swaps the gate and returns the restore func.
func SetScopeGateForTest(g ScopeGate) func() {
	old := scopeGate
	scopeGate = g
	return func() { scopeGate = old }
}

// guardReasonMessage maps a canonical guard admission reason onto the
// operator-facing block message (vocabulary owned by fusion-guard#62).
func guardReasonMessage(reason string) string {
	switch reason {
	case "restricted":
		return "restricted data flagged — material stays at source"
	case "no_llm":
		return "model_scope no_llm — material stays at source"
	case "local_only":
		return "model_scope local_only — strict local handling required, material stays at source"
	default:
		return fmt.Sprintf("material scope %q unregistered — treated as unknown", reason)
	}
}

// materialScopeBlocked reports the contract-01 interception reason for a
// fact set, or "" when the material scope is cleared for pilot import.
// Deprecated: single authority moves to fusion-guard (dahai80/fusion-guard#62).
// Delete this gate at P2 cutover per architecture/fusion-factory-platform-settlement-2026-12-25.md section 4.
func materialScopeBlocked(facts map[string]any) string {
	if v, ok := facts["restricted"]; ok {
		if b, isBool := v.(bool); isBool && b {
			return "restricted data flagged — material stays at source"
		}
	}
	scope, _ := facts["model_scope"].(string)
	switch {
	case scope == "":
		return "material scope unknown — gateway task binding not verified"
	case scope == "no_llm":
		return "model_scope no_llm — material stays at source"
	case scope == "local_only":
		return "model_scope local_only — strict local handling required, material stays at source"
	case !approvedMaterialScopes[scope]:
		return fmt.Sprintf("material scope %q unregistered — treated as unknown", scope)
	}
	return ""
}

// PilotAdmitLead (P1A) classifies one acquisition fact against the policy.
// A pass produces a review candidate — never a bid, never a dispatch.
func PilotAdmitLead(policy PilotPolicy, e PilotEvent) PilotAdmission {
	fit, hasFit := factInt(e.Facts, "fit_score")
	budget, hasBudget := factFloat(e.Facts, "budget")
	admission := PilotAdmission{FitScore: fit, Budget: budget}
	// P2 cutover: the guard daemon owns the scope ruling. No gate
	// installed, or gate error = fail closed (never a silent admit).
	gate := scopeGate
	if gate == nil {
		admission.Decision = "blocked_scope"
		admission.Reasons = append(admission.Reasons, "material admission gate unavailable — guard not configured (fail closed)")
		return admission
	}
	reason, err := gate(e.Kind, e.Facts, e.Source)
	if err != nil {
		admission.Decision = "blocked_scope"
		admission.Reasons = append(admission.Reasons, fmt.Sprintf("material admission gate error (fail closed): %v", err))
		return admission
	}
	if reason != "" {
		admission.Decision = "blocked_scope"
		admission.Reasons = append(admission.Reasons, guardReasonMessage(reason))
		return admission
	}
	if hasFit && fit < policy.FitMin {
		admission.Decision = "rejected"
		admission.Reasons = append(admission.Reasons, fmt.Sprintf("fit %d below minimum %d", fit, policy.FitMin))
	}
	if hasBudget && budget > policy.BudgetMax {
		admission.Decision = "rejected"
		admission.Reasons = append(admission.Reasons, fmt.Sprintf("budget %.0f above maximum %.0f", budget, policy.BudgetMax))
	}
	if admission.Decision == "rejected" {
		return admission
	}
	admission.Decision = "review_candidate"
	admission.CandidateKinds = []string{"review_candidate"}
	return admission
}

// PilotP1BResult reports the award-admission outcome. CandidateCreated is
// only ever true when every outstanding review item for the opportunity has
// resolved — award evidence alone never creates a delivery intent.
type PilotP1BResult struct {
	CandidateCreated bool     `json:"candidate_created"`
	Outstanding      []string `json:"outstanding,omitempty"`
	Dispatched       []string `json:"dispatched,omitempty"`
}

// pilotOutstandingReviews tracks unresolved review items per opportunity.
// Server-scoped, in-memory for the pilot phase; the journal carries the
// durable record.
type pilotReviewTracker struct {
	mu          sync.Mutex
	outstanding map[string]map[string]bool
	seen        map[string]bool
}

func newPilotReviewTracker() *pilotReviewTracker {
	return &pilotReviewTracker{outstanding: map[string]map[string]bool{}, seen: map[string]bool{}}
}

func (t *pilotReviewTracker) add(opportunityID, item string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.outstanding[opportunityID] == nil {
		t.outstanding[opportunityID] = map[string]bool{}
	}
	t.outstanding[opportunityID][item] = true
}

// register adds the review item when this opportunity has not been seen
// before; ok=true means the item is newly outstanding.
func (t *pilotReviewTracker) register(opportunityID, item string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, seen := t.seen[opportunityID]; seen {
		return "", false
	}
	if t.seen == nil {
		t.seen = map[string]bool{}
	}
	t.seen[opportunityID] = true
	if t.outstanding[opportunityID] == nil {
		t.outstanding[opportunityID] = map[string]bool{}
	}
	t.outstanding[opportunityID][item] = true
	return item, true
}

func (t *pilotReviewTracker) resolveAll(opportunityID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.outstanding, opportunityID)
}

func (t *pilotReviewTracker) list(opportunityID string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for item := range t.outstanding[opportunityID] {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

// PilotAdmitP1B (P1B) admits award evidence: it may only create a
// delivery-intent candidate after all outstanding review items for the
// opportunity resolved. The first admission of an opportunity registers the
// award-evidence review itself — award notification is never mistaken for a
// formal delivery. Never dispatches; never starts a Builder.
func (s *Server) PilotAdmitP1B(e PilotEvent) (PilotP1BResult, error) {
	opportunity, _ := e.Facts["external_id"].(string)
	if item, ok := s.pilotReviews.register(opportunity, "award_evidence_review"); ok {
		return PilotP1BResult{Outstanding: []string{item}}, nil
	}
	outstanding := s.pilotReviews.list(opportunity)
	if len(outstanding) > 0 {
		return PilotP1BResult{Outstanding: outstanding}, nil
	}
	return PilotP1BResult{CandidateCreated: true}, nil
}

// PilotResolveReviewItems marks every outstanding review item for the
// opportunity resolved (called after the operator actually resolved them).
func (s *Server) PilotResolveReviewItems(opportunityID string) {
	s.pilotReviews.resolveAll(opportunityID)
}

// PilotAdmitP1A (P1A) records an acquisition through the journal and returns
// its admission verdict. Only review candidates are ever produced.
func (s *Server) PilotAdmitP1A(policy PilotPolicy, e PilotEvent) (PilotAdmission, error) {
	j := NewPilotJournal(s.cfg.Server.DataDir, e.TenantID)
	admission := PilotAdmitLead(policy, e)
	record := e
	record.Kind = "g1_decision"
	record.Facts = map[string]any{
		"external_id": e.Facts["external_id"],
		"decision":    admission.Decision,
		"reasons":     admission.Reasons,
		"phase":       "P1A",
	}
	if err := j.Append(record); err != nil {
		return admission, fmt.Errorf("pilot journal record P1A: %w", err)
	}
	return admission, nil
}

// businessLeadProjectionForPilot reads the workbench lead projection
// (unified_leads.jsonl, same source as readTeamBusiness) and turns each
// observed lead into one acquisition PilotEvent for P1A admission.
func (s *Server) businessLeadProjectionForPilot() []PilotEvent {
	path := filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var events []PilotEvent
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var raw struct {
			CanonicalID string  `json:"canonical_id"`
			Platform    string  `json:"platform"`
			Title       string  `json:"title"`
			Budget      any     `json:"budget"`
			Currency    *string `json:"currency"`
			ModelScope  *string `json:"model_scope"`
			Analysis    *struct {
				FitScore *float64 `json:"fit_score"`
			} `json:"analysis"`
		}
		if json.Unmarshal([]byte(line), &raw) != nil || raw.CanonicalID == "" {
			continue
		}
		facts := map[string]any{"external_id": raw.CanonicalID, "title": raw.Title}
		if raw.Budget != nil {
			facts["budget"] = raw.Budget
		}
		if raw.Currency != nil {
			facts["currency"] = *raw.Currency
		}
		if raw.ModelScope != nil && *raw.ModelScope != "" {
			// The guard daemon owns the scope ruling; the projection must
			// forward the declared scope or every lead rules unknown_scope.
			facts["model_scope"] = *raw.ModelScope
		}
		if raw.Analysis != nil && raw.Analysis.FitScore != nil {
			facts["fit_score"] = *raw.Analysis.FitScore
		}
		source := raw.Platform
		if source == "" {
			source = "workbench"
		}
		events = append(events, PilotEvent{
			Kind:       "acquisition",
			Source:     source,
			TenantID:   businessTenant(s.cfg),
			OccurredAt: time.Now().UTC(),
			Facts:      facts,
		})
	}
	return events
}

// pilotJournalAcquisitionTick records observed leads into the pilot journal
// (P1A admission, default policy) so the journal carries the acquisition
// trail from the watcher pass. Best-effort: journal failures are logged and
// never break the legacy watcher loop.
func (s *Server) pilotJournalAcquisitionTick() {
	policy := PilotPolicy{FitMin: 4, BudgetMax: 250, DailyQuota: 5}
	for _, lead := range s.businessLeadProjectionForPilot() {
		if _, err := s.PilotAdmitP1A(policy, lead); err != nil {
			log.Printf("server: pilot journal acquisition record failed: %v", err)
			return
		}
	}
}
