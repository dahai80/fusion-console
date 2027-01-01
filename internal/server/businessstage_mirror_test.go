package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The domain-factory lead_stage_state table is the stage authority in daemon
// mode, but only quote_drafted/rejected mirrored their stage.put. Builder and
// acceptor advances (building/builder_done/accepted) stayed console-side, so
// the daemon-first stage guards saw a stale stage and the acceptor refused
// every real run ("requires builder_done, current stage: awarded") — found
// by the 2027-01-01 Playwright E2E rehearsal.
func TestSetBusinessProjectStageMirrorsBuilderStagesToDaemon(t *testing.T) {
	var gotStage string
	var gotCID string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "stage.put" {
			w.WriteHeader(http.StatusOK)
			return
		}
		var p struct {
			CanonicalID string `json:"canonical_id"`
			Stage       string `json:"stage"`
		}
		_ = json.Unmarshal(req.Params, &p)
		gotCID = p.CanonicalID
		gotStage = p.Stage
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer daemon.Close()

	s, _ := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	s.cfg.DomainFactory.Enabled = true
	dir, _ := seedAwardedLead(t, s)

	for _, step := range []string{"building", "builder_done", "accepted"} {
		if err := s.setBusinessProjectStage("freelancer:40877696", dir, step); err != nil {
			t.Fatalf("setBusinessProjectStage(%s): %v", step, err)
		}
		if gotStage != step || gotCID != "freelancer:40877696" {
			t.Fatalf("mirror after %s: got stage=%q cid=%q", step, gotStage, gotCID)
		}
	}
}

func TestSetBusinessProjectStageMirrorFailureFailsVisible(t *testing.T) {
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"daemon write failed"}}`))
	}))
	defer daemon.Close()

	s, _ := newTeamOperationsServer(t, "")
	s.domainFactory = testDomainFactoryClient(daemon.URL)
	s.cfg.DomainFactory.Enabled = true
	dir, _ := seedAwardedLead(t, s)

	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "building"); err == nil {
		t.Fatal("stage.put daemon error must fail visible, got nil")
	}
}
