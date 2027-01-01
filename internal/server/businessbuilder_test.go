package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
)

// fakeBuilderAdapter writes deliverables.json into the run workdir and
// emits a done event — simulating a successful fusion-code build.
type fakeBuilderAdapter struct {
	withoutDeliverables bool
	lastOpts            agent.RunOpts
}

func (f *fakeBuilderAdapter) Name() string { return "fusion-code" }
func (f *fakeBuilderAdapter) Detect() bool { return true }
func (f *fakeBuilderAdapter) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	events := make(chan agent.Event, 2)
	f.lastOpts = opts
	if !f.withoutDeliverables {
		_ = os.WriteFile(filepath.Join(opts.Workdir, "deliverables.json"),
			[]byte(`{"files":["output/report.md"]}`), 0o600)
	}
	events <- agent.Event{Type: agent.EventDone}
	close(events)
	return events, nil
}

func overrideBuilderAdapter(s *Server, fake agent.Adapter) func() {
	prev := builderAdapterFor
	builderAdapterFor = func(*Server) (agent.Adapter, error) { return fake, nil }
	_ = s
	return func() { builderAdapterFor = prev }
}

func seedAwardedLead(t *testing.T, s *Server) (string, string) {
	t.Helper()
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "awarded")
	if err != nil {
		t.Fatal(err)
	}
	return dir, ""
}

func TestBuilderRejectsOwnershipRevokedWhileWaitingForWorker(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedAwardedLead(t, s)
	probe := &semaProbeAdapter{release: make(chan struct{})}
	restore := overrideBuilderAdapter(s, probe)
	defer restore()
	for i := 0; i < cap(s.agentSema); i++ {
		s.agentSema <- struct{}{}
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- postBusinessJSON(t, s, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		stage, _, _ := s.readBusinessProjectStage("freelancer:40877696")
		if stage == "building" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("builder did not reach the worker-slot boundary")
		}
		time.Sleep(time.Millisecond)
	}
	<-s.agentSema
	close(probe.release)
	w := <-done
	if w.Code != http.StatusOK || probe.runCount() != 1 {
		t.Fatalf("builder must complete once before post-run revocation: status=%d runs=%d body=%s", w.Code, probe.runCount(), w.Body.String())
	}
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "test-operator", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "ownership_revoked") || probe.runCount() != 1 {
		t.Fatalf("revoked builder must not launch again: status=%d runs=%d body=%s", w.Code, probe.runCount(), w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "builder_done" {
		t.Fatalf("stage=%q, want builder_done", stage)
	}
}

func TestBuilderRunIndependentServersExecuteDistinctVersions(t *testing.T) {
	first, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, first)
	dir, _ := seedAwardedLead(t, first)
	second := New(first.cfg, t.TempDir(), nil)
	second.businessOwnershipNow = first.businessOwnershipNow
	secondCookie := loginCookie(t, second)
	probe := &semaProbeAdapter{release: make(chan struct{})}
	restore := overrideBuilderAdapter(first, probe)
	defer restore()
	responses := make(chan *httptest.ResponseRecorder, 2)
	go func() {
		responses <- postBusinessJSON(t, first, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	}()
	go func() {
		responses <- postBusinessJSON(t, second, secondCookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for probe.runCount() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if probe.runCount() != 1 {
		t.Fatalf("adapter runs=%d, want exactly one before release", probe.runCount())
	}
	close(probe.release)
	for range 2 {
		select {
		case w := <-responses:
			if w.Code != http.StatusOK {
				t.Fatalf("builder status=%d body=%s", w.Code, w.Body.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("serialized builder run did not complete")
		}
	}
	if probe.runCount() != 2 {
		t.Fatalf("adapter runs=%d, want two serialized runs", probe.runCount())
	}
	entries, err := os.ReadDir(filepath.Join(dir, "builder"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("builder versions=%v err=%v, want distinct v001 and v002", entries, err)
	}
	for _, version := range []string{"v001", "v002"} {
		if _, err := os.Stat(filepath.Join(dir, "builder", version, "deliverables.json")); err != nil {
			t.Fatalf("version %s missing deliverables: %v", version, err)
		}
	}
}

func TestBuilderRunHappyPath(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir, _ := seedAwardedLead(t, s)
	restore := overrideBuilderAdapter(s, &fakeBuilderAdapter{})
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"builder_done"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	entries, err := os.ReadDir(filepath.Join(dir, "builder"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("no builder version dir: %v", err)
	}
	vdir := filepath.Join(dir, "builder", entries[0].Name())
	if _, err := os.Stat(filepath.Join(vdir, "run.log")); err != nil {
		t.Errorf("run.log missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vdir, "deliverables.json")); err != nil {
		t.Errorf("deliverables.json missing: %v", err)
	}
	stage, found, _ := s.readBusinessProjectStage("freelancer:40877696")
	if !found || stage != "builder_done" {
		t.Errorf("stage=%q found=%v", stage, found)
	}
}

// The builder runs headless: no human can approve the child's Write prompts,
// so the run must request acceptEdits (workdir-scoped edit auto-approval,
// never bypass) or the completion gate can never see deliverables.json.
// Found by the 2027-01-01 Playwright E2E: the child wrote nothing and the
// run failed with "deliverables.json missing".
func TestBuilderRunRequestsAcceptEditsPermission(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedAwardedLead(t, s)
	fake := &fakeBuilderAdapter{}
	restore := overrideBuilderAdapter(s, fake)
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"builder_done"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if fake.lastOpts.PermissionMode != "acceptEdits" {
		t.Fatalf("PermissionMode=%q, want acceptEdits", fake.lastOpts.PermissionMode)
	}
	allow := map[string]bool{}
	for _, rule := range fake.lastOpts.PermissionsAllow {
		allow[rule] = true
	}
	for _, rule := range []string{"Bash", "Write", "Edit"} {
		if !allow[rule] {
			t.Fatalf("PermissionsAllow missing %q (got %v) — headless builder cannot build or verify without it", rule, fake.lastOpts.PermissionsAllow)
		}
	}
}

// A builder run must persist its actual spend (cost + tokens) and wall-clock
// duration on the terminal event: the quote-vs-actual calibration loop reads
// these numbers, so a run without them is invisible to pricing.
func TestBuilderRunRecordsCostAndDuration(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir, _ := seedAwardedLead(t, s)
	fake := &costedBuilderAdapter{cost: 1.25, tokensIn: 42000, tokensOut: 3900}
	restore := overrideBuilderAdapter(s, fake)
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"builder_done"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var done map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) == nil && ev["action"] == "builder_done" {
			done = ev
		}
	}
	if done == nil {
		t.Fatal("builder_done event missing")
	}
	if done["cost_usd"] != 1.25 {
		t.Errorf("cost_usd = %v, want 1.25", done["cost_usd"])
	}
	if done["tokens_in"] != float64(42000) || done["tokens_out"] != float64(3900) {
		t.Errorf("tokens = %v/%v, want 42000/3900", done["tokens_in"], done["tokens_out"])
	}
	if secs, ok := done["duration_seconds"].(float64); !ok || secs < 0 {
		t.Errorf("duration_seconds = %v, want a non-negative number", done["duration_seconds"])
	}
}

// costedBuilderAdapter emits a usage event with explicit cost/token figures
// before done, mimicking the claude/fusion-code stream-json accounting.
type costedBuilderAdapter struct {
	cost      float64
	tokensIn  int
	tokensOut int
}

func (f *costedBuilderAdapter) Name() string { return "fusion-code" }
func (f *costedBuilderAdapter) Detect() bool { return true }
func (f *costedBuilderAdapter) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	events := make(chan agent.Event, 3)
	_ = os.WriteFile(filepath.Join(opts.Workdir, "deliverables.json"),
		[]byte(`{"files":["out.md"]}`), 0o600)
	events <- agent.Event{Type: agent.EventUsage, CostUSD: f.cost, TokensIn: f.tokensIn, TokensOut: f.tokensOut}
	events <- agent.Event{Type: agent.EventDone}
	close(events)
	return events, nil
}

func TestBuilderRunIncompleteWhenNoDeliverables(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedAwardedLead(t, s)
	restore := overrideBuilderAdapter(s, &fakeBuilderAdapter{withoutDeliverables: true})
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/builder/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "builder_incomplete") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "awarded" {
		t.Fatalf("stage = %q, want awarded unchanged", stage)
	}
}

func TestBuilderReworkRequiresReason(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedAwardedLead(t, s)
	_ = s.setBusinessProjectStage("freelancer:40877696", func() string {
		dir, _ := findBusinessProjectDir(s.cfg.Server.DataDir, "freelancer:40877696")
		return dir
	}(), "builder_done")
	w := postBusinessJSON(t, s, cookie, "/api/team/business/builder/rework", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestBuilderReworkHappyPath(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir, _ := seedAwardedLead(t, s)
	_ = s.setBusinessProjectStage("freelancer:40877696", dir, "builder_done")

	w := postBusinessJSON(t, s, cookie, "/api/team/business/builder/rework", `{"canonical_id":"freelancer:40877696","reason":"summary missing english copy"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"building"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	events, _ := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if !strings.Contains(string(events), `"action":"builder_rework"`) {
		t.Errorf("rework event missing")
	}
}

// A disconnected browser (canceled request context) must surface as a
// distinguishable builder_cancelled event, not a silent builder_incomplete.
type cancelBuilderAdapter struct {
	cancel context.CancelFunc
}

func (a *cancelBuilderAdapter) Name() string { return "fusion-code" }
func (a *cancelBuilderAdapter) Detect() bool { return true }
func (a *cancelBuilderAdapter) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	a.cancel()
	events := make(chan agent.Event, 1)
	events <- agent.Event{Type: agent.EventDone}
	close(events)
	return events, nil
}

func TestBuilderRunCancelledContextEmitsBuilderCancelled(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedAwardedLead(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	restore := overrideBuilderAdapter(s, &cancelBuilderAdapter{cancel: cancel})
	defer restore()

	req := httptest.NewRequest(http.MethodPost, "/api/team/business/builder/run", strings.NewReader(`{"canonical_id":"freelancer:40877696"}`))
	req = req.WithContext(ctx)
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)

	if !strings.Contains(w.Body.String(), "builder_cancelled") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "awarded" {
		t.Fatalf("stage = %q, want awarded", stage)
	}
	pdir, _ := findBusinessProjectDir(s.cfg.Server.DataDir, "freelancer:40877696")
	events, _ := os.ReadFile(filepath.Join(pdir, "events.jsonl"))
	if !strings.Contains(string(events), `"action":"builder_cancelled"`) {
		t.Fatalf("builder_cancelled event missing: %s", string(events))
	}
}

// Builder runs are synchronous in-request: the timeout must be bounded at
// 30 minutes even when the dispatch timeout default is much larger.
func TestBuilderTimeoutCappedAt30Minutes(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	if got := s.businessBuilderTimeout(); got != 30*time.Minute {
		t.Fatalf("builder timeout = %v, want 30m cap", got)
	}
}

// The per-lead lock table is a fixed shard array: heavy churn across
// thousands of leads must neither allocate per lead nor move a live lead
// to a different mutex.
func TestBusinessLeadLockBounded(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	first := s.businessLeadLock("freelancer:1")
	if first != s.businessLeadLock("freelancer:1") {
		t.Fatal("same lead mapped to different mutexes")
	}
	for i := 0; i < maxBusinessLeadLocks*4; i++ {
		_ = s.businessLeadLock(fmt.Sprintf("freelancer:%d", i))
	}
	if s.businessLeadLock("freelancer:1") != first {
		t.Fatal("lock identity changed under churn")
	}
}

// semaProbeAdapter counts adapter.Run entries and blocks inside Run until
// released, so the test can observe whether the run ever started.
type semaProbeAdapter struct {
	fakeBuilderAdapter
	mu      sync.Mutex
	runs    int
	release chan struct{}
}

func (p *semaProbeAdapter) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	p.mu.Lock()
	p.runs++
	p.mu.Unlock()
	select {
	case <-p.release:
	case <-ctx.Done():
	}
	return p.fakeBuilderAdapter.Run(ctx, opts)
}

func (p *semaProbeAdapter) runCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs
}

// Builder runs spawn a real CLI subprocess: they must consume a worker slot
// from agentSema like every dispatched run, not bypass the concurrency cap.
func TestBuilderRunWaitsForWorkerSlot(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedAwardedLead(t, s)
	probe := &semaProbeAdapter{fakeBuilderAdapter: fakeBuilderAdapter{}, release: make(chan struct{})}
	restore := overrideBuilderAdapter(s, probe)
	defer restore()

	for i := 0; i < cap(s.agentSema); i++ {
		s.agentSema <- struct{}{}
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/team/business/builder/run", strings.NewReader(`{"canonical_id":"freelancer:40877696"}`))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		done <- w
	}()

	time.Sleep(150 * time.Millisecond)
	if n := probe.runCount(); n != 0 {
		t.Fatalf("adapter ran %d time(s) with all worker slots busy, want 0", n)
	}
	// free one slot, then let the run finish
	<-s.agentSema
	close(probe.release)
	select {
	case w := <-done:
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"builder_done"`) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("builder run never completed after a slot freed")
	}
	if n := probe.runCount(); n != 1 {
		t.Fatalf("adapter ran %d time(s), want 1", n)
	}
}

// TestBuilderDescriptionDaemonModeReadsLeadRaw: with daemon integration
// enabled, the builder task requirement comes from the daemon's lead.raw
// payload — unified_leads.jsonl is a retired authority and must not feed
// the builder in daemon mode.
func TestBuilderDescriptionDaemonModeReadsLeadRaw(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	srv := newSalesFakeDaemon(func(method string, params map[string]any) (any, int) {
		switch method {
		case "lead.export":
			return map[string]any{"rows": []map[string]any{{
				"id": "lead-77", "canonical_id": "freelancer:77",
			}}, "hidden_by_filter": 0}, 0
		case "lead.raw":
			if params["id"] != "lead-77" {
				return nil, -32010
			}
			return map[string]any{"id": "lead-77",
				"raw":        `{"description":"DAEMON REQUIREMENT TEXT"}`,
				"raw_sha256": "x", "raw_path": "leads/77.json"}, 0
		}
		return nil, -32601
	})
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	if got := s.businessLeadDescription("freelancer:77"); got != "DAEMON REQUIREMENT TEXT" {
		t.Fatalf("description=%q, want daemon lead.raw payload", got)
	}
}

// TestBuilderDescriptionDaemonFallbackToLegacyFile: when the daemon cannot
// answer, the legacy scout file still feeds the builder so an integration
// outage never silently empties the requirement.
func TestBuilderDescriptionDaemonFallbackToLegacyFile(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	srv := newSalesFakeDaemon(func(string, map[string]any) (any, int) { return nil, -32000 })
	t.Cleanup(srv.Close)
	s.domainFactory = testDomainFactoryClient(srv.URL)
	s.cfg.Server.DataDir = t.TempDir()
	scoutDir := filepath.Join(s.cfg.Server.DataDir, "business-team", "scout")
	if err := os.MkdirAll(scoutDir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"canonical_id":"freelancer:78","description":"LEGACY TEXT"}`
	if err := os.WriteFile(filepath.Join(scoutDir, "unified_leads.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.businessLeadDescription("freelancer:78"); got != "LEGACY TEXT" {
		t.Fatalf("description=%q, want legacy fallback text", got)
	}
}
