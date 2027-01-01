package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/agent"
)

// fakeAuditAdapter simulates the independent auditor: writes audit.json with
// a scripted verdict into the run workdir.
type fakeAuditAdapter struct {
	name     string
	verdict  string
	calls    int
	lastOpts agent.RunOpts
}

func (f *fakeAuditAdapter) Name() string { return f.name }
func (f *fakeAuditAdapter) Detect() bool { return true }
func (f *fakeAuditAdapter) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	f.calls++
	f.lastOpts = opts
	payload, _ := json.Marshal(map[string]any{"verdict": f.verdict, "findings": []string{"find-1"}})
	_ = os.WriteFile(filepath.Join(opts.Workdir, "audit.json"), payload, 0o600)
	_ = os.WriteFile(filepath.Join(opts.Workdir, "audit.md"), []byte("review narrative"), 0o600)
	events := make(chan agent.Event, 1)
	events <- agent.Event{Type: agent.EventDone}
	close(events)
	return events, nil
}

func overrideAuditAdapter(s *Server, fake agent.Adapter) func() {
	prev := auditAdapterFor
	auditAdapterFor = func(*Server) (agent.Adapter, error) { return fake, nil }
	return func() { auditAdapterFor = prev }
}

func TestAuditAdapterNeverUsesBuilderFamily(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	s.agents["fusion-code"] = &fakeBuilderAdapter{}
	ad, err := auditAdapterFor(s)
	if err == nil {
		t.Fatalf("no auditor registered: want error, got adapter %q", ad.Name())
	}
	s.agents["claude"] = &fakeAuditAdapter{name: "claude", verdict: "pass"}
	ad, err = auditAdapterFor(s)
	if err != nil || ad.Name() != "claude" {
		t.Fatalf("audit adapter=%v err=%v, want claude", ad, err)
	}
}

func TestAcceptorPassChainsIndependentAudit(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	audit := &fakeAuditAdapter{name: "claude", verdict: "pass"}
	restore := overrideAuditAdapter(s, audit)
	t.Cleanup(restore)
	dir := seedBuilderDoneLead(t, s)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("acceptor+audit status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "accepted" {
		t.Fatalf("stage=%q, want accepted after audit pass", stage)
	}
	if audit.calls != 1 {
		t.Fatalf("audit calls=%d, want 1", audit.calls)
	}
	// The auditor's cwd is its own version dir; the builder output it must
	// review lives outside it. The claude-family harness denies reads
	// outside the session's working directories (2027-01-01 E2E finding),
	// so the run must grant the builder version dir via --add-dir.
	want := []string{"--add-dir", filepath.Join(dir, "builder", "v001")}
	if !slices.Equal(audit.lastOpts.ExtraArgs, want) {
		t.Fatalf("ExtraArgs=%v, want %v", audit.lastOpts.ExtraArgs, want)
	}
	// The audit run is headless too: it must be able to write audit.json
	// and audit.md into its own version dir without a human approval.
	if audit.lastOpts.PermissionMode != "acceptEdits" {
		t.Fatalf("PermissionMode=%q, want acceptEdits", audit.lastOpts.PermissionMode)
	}
	allow := map[string]bool{}
	for _, rule := range audit.lastOpts.PermissionsAllow {
		allow[rule] = true
	}
	for _, rule := range []string{"Write", "Edit", "Bash"} {
		if !allow[rule] {
			t.Fatalf("PermissionsAllow missing %q (got %v)", rule, audit.lastOpts.PermissionsAllow)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "auditor", "v001", "audit.json")); err != nil {
		t.Fatalf("audit report missing: %v", err)
	}
}

func TestAcceptorAuditFailStaysBuilderDone(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	restore := overrideAuditAdapter(s, &fakeAuditAdapter{name: "claude", verdict: "fail"})
	t.Cleanup(restore)
	seedBuilderDoneLead(t, s)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "builder_done" {
		t.Fatalf("stage=%q, want builder_done after audit fail", stage)
	}
	var resp struct {
		Audit businessAuditOutcome `json:"audit"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Audit.Verdict != "fail" || len(resp.Audit.Findings) == 0 {
		t.Fatalf("audit outcome not surfaced: %+v", resp.Audit)
	}
}

func TestAcceptorAuditUnavailableFailsVisible(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installBidTestGuard(t, s)
	seedBuilderDoneLead(t, s)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "independent auditor") {
		t.Fatalf("missing auditor must fail visible: status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "builder_done" {
		t.Fatalf("stage=%q, want builder_done", stage)
	}
}

func TestDeliveryBuildRequiresAuditPass(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	audit := &fakeAuditAdapter{name: "claude", verdict: "fail"}
	restore := overrideAuditAdapter(s, audit)
	t.Cleanup(restore)
	seedBuilderDoneLead(t, s)
	// Acceptor chains the audit; audit fail keeps builder_done.
	if w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`); w.Code != http.StatusOK {
		t.Fatalf("acceptor chain status=%d body=%s", w.Code, w.Body.String())
	}
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	if !strings.Contains(w.Body.String(), "audit_failed") {
		t.Fatalf("delivery with failed audit must 409 audit_failed: status=%d body=%s", w.Code, w.Body.String())
	}
	audit.verdict = "pass"
	if w2 := postBusinessJSON(t, s, cookie, "/api/team/business/audit/run", `{"canonical_id":"freelancer:40877696"}`); w2.Code != http.StatusOK {
		t.Fatalf("re-audit status=%d body=%s", w2.Code, w2.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "accepted" {
		t.Fatalf("stage=%q, want accepted after re-audit pass", stage)
	}
	w3 := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	if strings.Contains(w3.Body.String(), "audit_") {
		t.Fatalf("delivery after audit pass must not be blocked: %s", w3.Body.String())
	}
}

func TestAuditRunFailPullsBackAccepted(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	restore := overrideAuditAdapter(s, &fakeAuditAdapter{name: "claude", verdict: "fail"})
	t.Cleanup(restore)
	dir := seedBuilderDoneLead(t, s)
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "accepted"); err != nil {
		t.Fatal(err)
	}
	w := postBusinessJSON(t, s, cookie, "/api/team/business/audit/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("audit run status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "builder_done" {
		t.Fatalf("failed re-audit must pull accepted back: stage=%q", stage)
	}
}
