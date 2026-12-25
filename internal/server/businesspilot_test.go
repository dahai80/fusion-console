package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

func newPilotJournal(t *testing.T, tenant string) *PilotJournal {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_DIR", dir)
	return NewPilotJournal(dir, tenant)
}

func ev(source, kind string, facts map[string]any) PilotEvent {
	e := PilotEvent{
		Kind:       kind,
		Source:     source,
		TenantID:   "tenant-a",
		OccurredAt: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
		Facts:      facts,
	}
	e.EventID = deriveEventID(&e)
	return e
}

func TestLeadProjectionForwardsModelScopeToGuard(t *testing.T) {
	dir := t.TempDir()
	scoutDir := filepath.Join(dir, "business-team", "scout")
	if err := os.MkdirAll(scoutDir, 0700); err != nil {
		t.Fatal(err)
	}
	leads := `{"canonical_id":"lead-auto","platform":"api","title":"auto","model_scope":"auto"}
{"canonical_id":"lead-local","platform":"api","title":"local","model_scope":"local_only"}
{"canonical_id":"lead-plain","platform":"api","title":"plain"}
`
	if err := os.WriteFile(filepath.Join(scoutDir, "unified_leads.jsonl"), []byte(leads), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: &config.Config{}}
	s.cfg.Server.DataDir = dir
	got := map[string]any{}
	for _, e := range s.businessLeadProjectionForPilot() {
		got[e.Facts["external_id"].(string)] = e.Facts["model_scope"]
	}
	if got["lead-auto"] != "auto" {
		t.Fatalf("lead-auto model_scope=%v, want auto (guard is the authority; dropped scope always rules unknown_scope)", got["lead-auto"])
	}
	if got["lead-local"] != "local_only" {
		t.Fatalf("lead-local model_scope=%v, want local_only", got["lead-local"])
	}
	if got["lead-plain"] != nil {
		t.Fatalf("lead-plain must omit model_scope, got %v", got["lead-plain"])
	}
}

func TestPilotJournalAppendReadStableEventID(t *testing.T) {
	j := newPilotJournal(t, "tenant-a")
	e1 := ev("api", "acquisition", map[string]any{"external_id": "f-1", "title": "Build a thing"})
	e2 := ev("email", "acquisition", map[string]any{"external_id": "f-1", "title": "Build a thing"})
	if e1.EventID == "" || e2.EventID == "" {
		t.Fatal("event IDs not derived")
	}
	if e1.EventID == e2.EventID {
		t.Fatalf("same fact from different sources must keep distinct stable IDs: %s", e1.EventID)
	}
	again := ev("api", "acquisition", map[string]any{"external_id": "f-1", "title": "Build a thing"})
	if again.EventID != e1.EventID {
		t.Fatalf("event ID not stable per source/fact: %s vs %s", again.EventID, e1.EventID)
	}
	for _, e := range []PilotEvent{e1, e2} {
		if err := j.Append(e); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	events, offset, quarantined, err := j.ReadAfter(0)
	if err != nil || quarantined != "" {
		t.Fatalf("read: %v quarantine=%q", err, quarantined)
	}
	if len(events) != 2 || offset == 0 {
		t.Fatalf("events=%d offset=%d", len(events), offset)
	}
	if events[0].EventID != e1.EventID || events[0].Source != "api" {
		t.Fatalf("roundtrip mismatch: %+v", events[0])
	}
	// Unicode-safe: non-ASCII facts survive the roundtrip byte-exactly.
	if events[0].Facts["title"] != "Build a thing" {
		t.Fatalf("facts mutated: %#v", events[0].Facts)
	}
}

func TestPilotJournalConcurrentAppendsStayLineAtomic(t *testing.T) {
	j := newPilotJournal(t, "tenant-a")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := j.Append(ev("api", "acquisition", map[string]any{"external_id": string(rune('a' + n))})); err != nil {
				t.Errorf("append %d: %v", n, err)
			}
		}(i)
	}
	wg.Wait()
	events, _, quarantined, err := j.ReadAfter(0)
	if err != nil || quarantined != "" {
		t.Fatalf("read: %v quarantine=%q", err, quarantined)
	}
	if len(events) != 20 {
		t.Fatalf("lost or merged lines: got %d events", len(events))
	}
}

func TestPilotJournalTruncatedTailQuarantinesWithoutAdvancingCursor(t *testing.T) {
	j := newPilotJournal(t, "tenant-a")
	if err := j.Append(ev("api", "acquisition", map[string]any{"external_id": "ok-1"})); err != nil {
		t.Fatal(err)
	}
	events, offset, _, err := j.ReadAfter(0)
	if err != nil || len(events) != 1 {
		t.Fatalf("baseline read: %v", err)
	}
	// Simulate a crash mid-append: a torn final line without newline.
	f, err := os.OpenFile(j.Path(), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"kind":"acquisition","source":"api","trunc`); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	events, newOffset, quarantined, err := j.ReadAfter(0)
	if err != nil {
		t.Fatalf("read after torn tail: %v", err)
	}
	if quarantined == "" {
		t.Fatal("torn tail not quarantined")
	}
	if len(events) != 1 {
		t.Fatalf("valid prefix lost: %d events", len(events))
	}
	if newOffset != offset {
		t.Fatalf("cursor advanced past quarantine: %d -> %d", offset, newOffset)
	}
	// The journal file itself must be clean again (torn bytes moved aside).
	data, err := os.ReadFile(j.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"trunc`) {
		t.Fatalf("torn bytes still in journal: %q", data)
	}
}

func TestPilotJournalMalformedLineQuarantines(t *testing.T) {
	j := newPilotJournal(t, "tenant-a")
	if err := j.Append(ev("api", "acquisition", map[string]any{"external_id": "ok-1"})); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(j.Path(), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("not json at all\n")
	_ = f.Close()
	if err := j.Append(ev("api", "acquisition", map[string]any{"external_id": "ok-2"})); err != nil {
		t.Fatal(err)
	}
	events, _, quarantined, err := j.ReadAfter(0)
	if err != nil {
		t.Fatal(err)
	}
	if quarantined == "" {
		t.Fatal("malformed line not quarantined")
	}
	if len(events) != 1 {
		t.Fatalf("read must stop at first malformed line, got %d events", len(events))
	}
}

func TestPilotAdmissionCreatesReviewCandidateOnly(t *testing.T) {
	installLegacyScopeGate(t)
	j := newPilotJournal(t, "tenant-a")
	admission := PilotAdmitLead(PilotPolicy{FitMin: 4, BudgetMax: 250, DailyQuota: 5}, ev("api", "acquisition", map[string]any{
		"external_id": "f-9", "title": "Golang scraper", "fit_score": 7, "budget": 180, "currency": "USD", "model_scope": "explicit",
	}))
	if admission.Decision != "review_candidate" {
		t.Fatalf("decision=%s reasons=%v", admission.Decision, admission.Reasons)
	}
	if len(admission.Dispatched) != 0 {
		t.Fatalf("admission must not dispatch: %+v", admission.Dispatched)
	}
	for _, k := range admission.CandidateKinds {
		if strings.Contains(k, "dispatch") || strings.Contains(k, "run") {
			t.Fatalf("candidate kind implies execution: %s", k)
		}
	}
	// Rejected lead also never dispatches.
	rejected := PilotAdmitLead(PilotPolicy{FitMin: 8, BudgetMax: 100, DailyQuota: 5}, ev("api", "acquisition", map[string]any{
		"external_id": "f-10", "fit_score": 3, "budget": 500, "model_scope": "explicit",
	}))
	if rejected.Decision != "rejected" || len(rejected.Reasons) == 0 {
		t.Fatalf("expected structured rejection: %+v", rejected)
	}
	_ = j
}

func TestP1AP1BNeverCallRunDispatch(t *testing.T) {
	installLegacyScopeGate(t)
	// Recording fake cowork socket: any run.dispatch attempt from the
	// admission path lands here and fails the test.
	dir, err := os.MkdirTemp("", "fc-cowork-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "cowork.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var methods []string
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			var req struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal([]byte(line), &req)
			mu.Lock()
			methods = append(methods, req.Method)
			mu.Unlock()
		}
	}()
	t.Setenv("FUSION_COWORK_SOCKET", sock)

	cfg := testPilotConfig(t)
	s := New(cfg, t.TempDir(), nil)
	if _, err := s.PilotAdmitP1A(PilotPolicy{FitMin: 4, BudgetMax: 250, DailyQuota: 5}, ev("api", "acquisition", map[string]any{
		"external_id": "f-11", "fit_score": 9, "budget": 100,
	})); err != nil {
		t.Fatalf("P1A: %v", err)
	}
	if _, err := s.PilotAdmitP1B(ev("api", "award", map[string]any{
		"external_id": "f-11", "bid_id": "b-1", "award_state": "awarded",
	})); err != nil {
		t.Fatalf("P1B: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 0 {
		t.Fatalf("P1A/P1B called the execution plane: %v", methods)
	}
}

func TestPilotP1BAwardBlockedByOutstandingReviews(t *testing.T) {
	cfg := testPilotConfig(t)
	s := New(cfg, t.TempDir(), nil)
	award := ev("api", "award", map[string]any{
		"external_id": "f-12", "bid_id": "b-2", "award_state": "awarded",
	})
	// P1B with no resolved reviews: no delivery-intent candidate is created.
	out, err := s.PilotAdmitP1B(award)
	if err != nil {
		t.Fatal(err)
	}
	if out.CandidateCreated {
		t.Fatalf("award created a delivery-intent candidate with unresolved reviews: %+v", out)
	}
	if len(out.Outstanding) == 0 {
		t.Fatal("outstanding review items not reported")
	}
	// After the reviews resolve, the same award evidence yields a candidate.
	s.PilotResolveReviewItems("f-12")
	out, err = s.PilotAdmitP1B(award)
	if err != nil {
		t.Fatal(err)
	}
	if !out.CandidateCreated {
		t.Fatalf("resolved reviews still block candidate: %+v", out)
	}
}

func TestPilotJournalIsUnicodeSafe(t *testing.T) {
	j := newPilotJournal(t, "tenant-a")
	e := ev("email", "acquisition", map[string]any{"external_id": "f-13", "title": "数据看板开发 / ダッシュボード"})
	if err := j.Append(e); err != nil {
		t.Fatal(err)
	}
	events, _, _, err := j.ReadAfter(0)
	if err != nil || len(events) != 1 {
		t.Fatalf("read: %v", err)
	}
	got, _ := events[0].Facts["title"].(string)
	if got != "数据看板开发 / ダッシュボード" {
		t.Fatalf("unicode mangled: %q", got)
	}
	// The file must carry escaped or raw unicode but never invalid JSON.
	f, err := os.Open(j.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var probe map[string]any
		if err := json.Unmarshal(sc.Bytes(), &probe); err != nil {
			t.Fatalf("journal line is not valid JSON: %v (%q)", err, sc.Text())
		}
	}
}

func testPilotConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FUSION_BUSINESS_DIR", dir)
	cfg := &config.Config{Server: config.ServerConfig{DataDir: dir}}
	cfg.Features.CoworkDispatch = true
	return cfg
}

func TestPilotAdmissionBlocksUnapprovedMaterialScope(t *testing.T) {
	installLegacyScopeGate(t)
	policy := PilotPolicy{FitMin: 4, BudgetMax: 250, DailyQuota: 5}
	cases := []struct {
		name  string
		facts map[string]any
	}{
		{"no_llm scope stays at source", map[string]any{"external_id": "s-1", "fit_score": 7, "budget": 100, "model_scope": "no_llm"}},
		{"strict local_only scope stays at source", map[string]any{"external_id": "s-2", "fit_score": 7, "budget": 100, "model_scope": "local_only"}},
		{"missing scope is unknown", map[string]any{"external_id": "s-3", "fit_score": 7, "budget": 100}},
		{"unregistered scope is unknown", map[string]any{"external_id": "s-4", "fit_score": 7, "budget": 100, "model_scope": "maybe_cloud"}},
		{"restricted data flag blocks", map[string]any{"external_id": "s-5", "fit_score": 7, "budget": 100, "model_scope": "explicit", "restricted": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := PilotAdmitLead(policy, ev("api", "acquisition", tc.facts))
			if a.Decision != "blocked_scope" {
				t.Fatalf("decision=%s reasons=%v", a.Decision, a.Reasons)
			}
			if len(a.CandidateKinds) != 0 {
				t.Fatalf("blocked material must not become a candidate: %+v", a.CandidateKinds)
			}
			if len(a.Reasons) == 0 {
				t.Fatal("blocked verdict must carry a reason")
			}
		})
	}
	// Cleared scope with declared routes admits normally.
	ok := PilotAdmitLead(policy, ev("api", "acquisition", map[string]any{
		"external_id": "s-9", "fit_score": 7, "budget": 100, "model_scope": "explicit",
	}))
	if ok.Decision != "review_candidate" {
		t.Fatalf("cleared material must admit: %+v", ok)
	}
}

// installLegacyScopeGate pins the deprecated local scope mapping so
// admission tests keep exercising fit/budget logic without a guard
// daemon. The authoritative mapping lives in fusion-guard#62 and is
// differentially fuzzed there.
func installLegacyScopeGate(t *testing.T) {
	old := SetScopeGateForTest(func(kind string, facts map[string]any, source string) (string, error) {
		if v, ok := facts["restricted"]; ok {
			if b, is := v.(bool); is && b {
				return "restricted", nil
			}
		}
		scope, _ := facts["model_scope"].(string)
		switch scope {
		case "":
			return "unknown_scope", nil
		case "no_llm":
			return "no_llm", nil
		case "local_only":
			return "local_only", nil
		case "auto", "local_first", "cloud_first", "cloud_only", "explicit":
			return "", nil
		default:
			return "unknown_scope", nil
		}
	})
	t.Cleanup(old)
}

func TestScopeGateNilFailsClosed(t *testing.T) {
	old := SetScopeGateForTest(nil)
	t.Cleanup(old)
	a := PilotAdmitLead(PilotPolicy{FitMin: 1, BudgetMax: 100}, ev("api", "acquisition", map[string]any{
		"external_id": "f-1", "model_scope": "explicit",
	}))
	if a.Decision != "blocked_scope" {
		t.Fatalf("unconfigured guard must fail closed, got %s (%v)", a.Decision, a.Reasons)
	}
}

func TestScopeGateErrorFailsClosed(t *testing.T) {
	old := SetScopeGateForTest(func(kind string, facts map[string]any, source string) (string, error) {
		return "", errors.New("guard daemon unreachable")
	})
	t.Cleanup(old)
	a := PilotAdmitLead(PilotPolicy{FitMin: 1, BudgetMax: 100}, ev("api", "acquisition", map[string]any{
		"external_id": "f-1", "model_scope": "explicit",
	}))
	if a.Decision != "blocked_scope" {
		t.Fatalf("guard failure must fail closed, got %s (%v)", a.Decision, a.Reasons)
	}
}

func TestScopeGateGuardReasonMapped(t *testing.T) {
	old := SetScopeGateForTest(func(kind string, facts map[string]any, source string) (string, error) {
		if facts["restricted"] == true {
			return "restricted", nil
		}
		return "", nil
	})
	t.Cleanup(old)
	blocked := PilotAdmitLead(PilotPolicy{FitMin: 1, BudgetMax: 100}, ev("api", "acquisition", map[string]any{
		"external_id": "f-1", "restricted": true,
	}))
	if blocked.Decision != "blocked_scope" || len(blocked.Reasons) == 0 {
		t.Fatalf("guard block must surface: %+v", blocked)
	}
	admitted := PilotAdmitLead(PilotPolicy{FitMin: 1, BudgetMax: 100}, ev("api", "acquisition", map[string]any{
		"external_id": "f-2", "model_scope": "explicit",
	}))
	if admitted.Decision != "review_candidate" {
		t.Fatalf("guard admit must pass through: %+v", admitted)
	}
}
