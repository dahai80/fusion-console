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

	"github.com/dahai80/fusion-console/internal/config"
)

func installBidTestGuard(t *testing.T, s *Server) {
	t.Helper()
	s.businessOwnershipNow = func() time.Time { return time.Unix(testOwnershipNow, 0).UTC() }
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{
		ResourceType: "freelancer_account",
		ResourceKey:  "freelancer:authenticated-user",
		Owner:        "test-operator",
		Epoch:        1,
		TTL:          time.Hour,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBidOperationGuardFailsClosedWithoutOwnership(t *testing.T) {
	s := ownershipTestServer(t)
	if err := s.guardBusinessExecution(context.Background(), "freelancer_account", "freelancer:authenticated-user", "bid.submit"); err == nil {
		t.Fatal("missing ownership must block execution")
	}
}

func TestBidSubmitWritesDispatchStartedBeforeExternalPost(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			ops := readTestBidOperations(t, s, "freelancer:40877696")
			if len(ops) != 1 || ops[0].State != "dispatch_started" {
				t.Errorf("operation before POST = %+v", ops)
			} else {
				if ops[0].ApprovedBy != "reviewer" || ops[0].PayloadSHA256 == "" || ops[0].PreflightSHA256 == "" || ops[0].OwnershipEvidence == "" || ops[0].AccountID == "" {
					t.Errorf("operation binding incomplete: %+v", ops[0])
				}
				if strings.Contains(ops[0].Payload.Description, "test-secret") {
					t.Error("credential persisted in operation")
				}
			}
			once.Do(func() { close(started) })
			<-release
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("POST not reached")
	}
	close(release)
	if response := <-done; response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestBidPreDispatchCrashResidueBecomesRetryable(t *testing.T) {
	for _, persistedState := range []string{"reserved", "preflight_check"} {
		t.Run(persistedState, func(t *testing.T) {
			s, cookie := newTeamOperationsServer(t, "")
			seedQuoteDraftedLead(t, s, "freelancer:40877696")
			installBidTestGuard(t, s)
			dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
			if err != nil {
				t.Fatal(err)
			}
			op := &bidOperation{ID: "crash-before-post", CanonicalID: "freelancer:40877696", ProjectID: 40877696,
				ApprovedBy: "reviewer", State: persistedState}
			if err := writeBidOperation(dir, op); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
					w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
					return
				}
				writeTestFreelancerRead(t, w, r)
			}))
			defer srv.Close()
			restore := overrideFreelancerClient(s, srv.URL, "test-secret")
			defer restore()
			w := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("pre-dispatch residue status=%d body=%s", w.Code, w.Body.String())
			}
			operations := readTestBidOperations(t, s, "freelancer:40877696")
			var residue *testBidOperation
			for i := range operations {
				if operations[i].ID == "crash-before-post" {
					residue = &operations[i]
				}
			}
			if residue == nil || residue.State != "aborted_preflight" {
				t.Fatalf("residue=%+v, want aborted_preflight", residue)
			}
		})
	}
}

func TestBidOutcomeUnknownSurvivesRestartAndBlocksRetry(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			posts++
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("hijacker unavailable")
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "outcome unknown") {
		t.Fatalf("first response status=%d body=%s", response.Code, response.Body.String())
	}
	ops := readTestBidOperations(t, s, "freelancer:40877696")
	if len(ops) != 1 || ops[0].State != "manual_verify" || ops[0].Owner == "" || ops[0].ReconcileDueAt == "" {
		t.Fatalf("manual verification operation = %+v", ops)
	}
	restarted := New(&config.Config{Server: config.ServerConfig{DataDir: s.cfg.Server.DataDir}}, t.TempDir(), nil)
	restarted.businessOwnershipNow = s.businessOwnershipNow
	restarted.store = s.store
	cookie = loginCookie(t, restarted)
	response = postBusinessJSON(t, restarted, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":200,"duration_days":4,"pitch":"changed"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "manual_verify_required") {
		t.Fatalf("restart response status=%d body=%s", response.Code, response.Body.String())
	}
	if posts != 1 {
		t.Fatalf("bid POST count=%d, want 1", posts)
	}
}

func TestBidAwardCheckRejectsStaleReconciliationWithoutMutation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	_, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"project_id":40877696,"bidder_id":7,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696","bid_id":777}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "manual_verify operation missing") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "quote_drafted" {
		t.Fatalf("stale reconciliation changed stage=%q", stage)
	}
}

func TestActiveBidOperationBoundsAbortedPreflightRetention(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().UTC().Add(-25 * time.Hour).Format(time.RFC3339)
	for i := 0; i < 3; i++ {
		operation := &bidOperation{ID: fmt.Sprintf("aborted-%d", i), CanonicalID: "freelancer:40877696", State: "aborted_preflight", CreatedAt: old}
		if err := writeBidOperation(dir, operation); err != nil {
			t.Fatal(err)
		}
	}
	active, err := activeBidOperation(dir, "freelancer:40877696")
	if err != nil || active != nil {
		t.Fatalf("active=%+v err=%v", active, err)
	}
	operations, err := readBidOperations(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 1 {
		t.Fatalf("retained aborted operations=%d, want 1", len(operations))
	}
	if operations[0].ID != "aborted-2" {
		t.Fatalf("retained operation=%q, want newest aborted-2", operations[0].ID)
	}
}

func TestBidUnknownOutcomeReconcilesFromOfficialReadWithoutReceipt(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	op := &bidOperation{ID: "11111111-1111-4111-8111-111111111111", CanonicalID: "freelancer:40877696",
		ProjectID: 40877696, State: "manual_verify", ApprovedBy: "reviewer", Owner: "reviewer"}
	if err := writeBidOperation(dir, op); err != nil {
		t.Fatal(err)
	}
	var posts, reads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			posts++
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			reads++
			w.Write([]byte(`{"result":{"id":777,"project_id":40877696,"bidder_id":7,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696","bid_id":777}`)
	if response.Code != http.StatusOK {
		t.Fatalf("manual reconciliation status=%d body=%s", response.Code, response.Body.String())
	}
	operations := readTestBidOperations(t, s, "freelancer:40877696")
	if len(operations) != 1 || operations[0].State != "succeeded" || operations[0].BidID != 777 {
		t.Fatalf("reconciled operation = %+v", operations)
	}
	stage, _, _ := s.readBusinessProjectStage("freelancer:40877696")
	if stage != "bid_submitted" {
		t.Fatalf("reconciled stage=%q, want bid_submitted", stage)
	}
	if posts != 0 || reads != 1 {
		t.Fatalf("reconciliation POST count=%d official reads=%d", posts, reads)
	}
}

func TestBidReceiptOnlyRecoveryDoesNotPanic(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	if err := osWriteBusinessFile(dir, "bid", "receipt.json", map[string]any{
		"bid_id": 777, "project_id": 40877696, "bidder_id": 7, "status": "active",
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"project_id":40877696,"bidder_id":7,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("receipt-only recovery status=%d body=%s", response.Code, response.Body.String())
	}
	stage, _, _ := s.readBusinessProjectStage("freelancer:40877696")
	if stage != "bid_submitted" {
		t.Fatalf("receipt-only recovery stage=%q", stage)
	}
	events, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events), `"action":"bid_reconciled"`) {
		t.Fatalf("receipt-only reconciliation event missing: %s", events)
	}
}

func TestBidUnknownOutcomeReceiptWriteFailureKeepsManualVerification(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	op := &bidOperation{ID: "11111111-1111-4111-8111-111111111111", CanonicalID: "freelancer:40877696",
		ProjectID: 40877696, State: "manual_verify", ApprovedBy: "reviewer", Owner: "reviewer"}
	if err := writeBidOperation(dir, op); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "bid", "receipt.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"project_id":40877696,"bidder_id":7,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696","bid_id":777}`)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("receipt failure status=%d body=%s", response.Code, response.Body.String())
	}
	operations := readTestBidOperations(t, s, "freelancer:40877696")
	if len(operations) != 1 || operations[0].State != "manual_verify" || operations[0].BidID != 777 {
		t.Fatalf("receipt failure operation = %+v", operations)
	}
	stage, _, _ := s.readBusinessProjectStage("freelancer:40877696")
	if stage != "quote_drafted" {
		t.Fatalf("receipt failure stage=%q, want quote_drafted", stage)
	}
}

func TestBidUnknownOutcomeRejectsOfficialBidFromDifferentProject(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	op := &bidOperation{ID: "11111111-1111-4111-8111-111111111111", CanonicalID: "freelancer:40877696",
		ProjectID: 40877696, State: "manual_verify", ApprovedBy: "reviewer"}
	if err := writeBidOperation(dir, op); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"project_id":40877697,"bidder_id":7,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696","bid_id":777}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "reserved project") {
		t.Fatalf("mismatched reconciliation status=%d body=%s", response.Code, response.Body.String())
	}
	operations := readTestBidOperations(t, s, "freelancer:40877696")
	if len(operations) != 1 || operations[0].State != "manual_verify" {
		t.Fatalf("mismatched receipt settled operation: %+v", operations)
	}
}

func TestBidReconcileWithPositiveIDSettlesOnce(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			posts++
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("submit status=%d body=%s", response.Code, response.Body.String())
	}
	response = postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("reconcile status=%d body=%s", response.Code, response.Body.String())
	}
	ops := readTestBidOperations(t, s, "freelancer:40877696")
	if len(ops) != 1 || ops[0].State != "succeeded" || ops[0].BidID != 777 || ops[0].SettledAt == "" {
		t.Fatalf("settled operation = %+v", ops)
	}
	if posts != 1 {
		t.Fatalf("reconciliation posted a new bid: %d", posts)
	}
}

func TestBidReconcileMissingRecordDoesNotConfirmNotSent(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "bid_submitted")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "bid_submitted"); err != nil {
		t.Fatal(err)
	}
	if err := osWriteBusinessFile(dir, "bid", "receipt.json", map[string]any{"bid_id": 777, "status": "unknown"}); err != nil {
		t.Fatal(err)
	}
	op := newTestBidOperation("freelancer:40877696", "manual_verify")
	op.BidID = 777
	if err := osWriteBusinessFile(dir, filepath.Join("bid", "operations", op.ID), "operation.json", op); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/bids/777/" {
			http.NotFound(w, r)
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid/award-check", `{"canonical_id":"freelancer:40877696"}`)
	if response.Code != http.StatusBadGateway {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	for _, got := range readTestBidOperations(t, s, "freelancer:40877696") {
		if got.State == "confirmed_not_sent" {
			t.Fatal("missing remote bid is not evidence of no submission")
		}
	}
}

func TestBidSkillReadFailureBlocksWrite(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			posts++
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		if r.URL.Path == "/api/users/0.1/self/" {
			http.Error(w, "profile unavailable", http.StatusBadGateway)
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "skill pre-check failed") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if posts != 0 {
		t.Fatalf("profile read failure permitted %d writes", posts)
	}
}

func TestProjectPreflightRouteRejectsBeforePost(t *testing.T) {
	for _, tt := range []struct {
		name     string
		result   string
		terminal bool
	}{
		{name: "INR", result: `{"id":40877696,"status":"open","currency":{"code":"INR"}}`},
		{name: "unknown currency", result: `{"id":40877696,"status":"open","currency":{"code":"ZZZ"}}`},
		{name: "deleted", result: `{"id":40877696,"status":"open","currency":{"code":"USD"},"deleted":true}`, terminal: true},
		{name: "closed", result: `{"id":40877696,"status":"closed","currency":{"code":"USD"}}`, terminal: true},
		{name: "missing currency", result: `{"id":40877696,"status":"open"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, cookie := newTeamOperationsServer(t, "")
			seedQuoteDraftedLead(t, s, "freelancer:40877696")
			installBidTestGuard(t, s)
			posts := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
					posts++
					w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
					return
				}
				if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/projects/40877696/" {
					w.Write([]byte(`{"result":` + tt.result + `}`))
					return
				}
				writeTestFreelancerRead(t, w, r)
			}))
			defer srv.Close()
			restore := overrideFreelancerClient(s, srv.URL, "test-secret")
			defer restore()
			response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
			if response.Code != http.StatusConflict {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if posts != 0 {
				t.Fatalf("preflight permitted %d writes", posts)
			}
			// Terminal upstream states (closed/deleted) retire the lead so
			// it leaves the active queue; other preflight failures must not
			// touch lead state.
			if tt.terminal {
				if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "rejected" {
					t.Fatalf("terminal preflight left lead stage %q, want rejected", stage)
				}
				if _, err := os.Stat(filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40877696.json")); err != nil {
					t.Fatalf("terminal preflight tombstone missing: %v", err)
				}
				return
			}
			if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "quote_drafted" {
				t.Fatalf("historical lead stage changed to %q", stage)
			}
			if _, err := os.Stat(filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40877696.json")); !os.IsNotExist(err) {
				t.Fatalf("preflight rewrote historical INR cleanup state: %v", err)
			}
		})
	}
}

func TestBidAndSkillMutationShareAccountMutex(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	seedQuoteDraftedLead(t, s, "freelancer:40877697")
	installBidTestGuard(t, s)
	var mu sync.Mutex
	active := 0
	maxActive := 0
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			mu.Lock()
			active++
			if active > maxActive {
				maxActive = active
			}
			posts++
			mu.Unlock()
			time.Sleep(80 * time.Millisecond)
			w.Write([]byte(fmt.Sprintf(`{"result":{"id":%d,"status":"active"}}`, 700+posts)))
			mu.Lock()
			active--
			mu.Unlock()
			return
		}
		if r.URL.Path == "/api/users/0.1/self/" && r.Method == http.MethodGet {
			mu.Lock()
			active++
			if active > maxActive {
				maxActive = active
			}
			mu.Unlock()
			time.Sleep(80 * time.Millisecond)
			w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":39,"name":"Data Entry"}]}}`))
			mu.Lock()
			active--
			mu.Unlock()
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	start := make(chan struct{})
	responses := make(chan int, 2)
	for _, id := range []string{"freelancer:40877696", "freelancer:40877697"} {
		go func(canonicalID string) {
			<-start
			body := fmt.Sprintf(`{"canonical_id":%q,"approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`, canonicalID)
			responses <- postBusinessJSON(t, s, cookie, "/api/team/business/bid", body).Code
		}(id)
	}
	close(start)
	for range 2 {
		if code := <-responses; code != http.StatusOK {
			t.Errorf("status=%d", code)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if posts != 2 || maxActive != 1 {
		t.Fatalf("posts=%d overlapping account operations=%d", posts, maxActive)
	}
}

func TestBidSubmitRechecksOwnershipBeforeProfileMutation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	readStarted := make(chan struct{})
	releaseRead := make(chan struct{})
	var readOnce sync.Once
	var swaps int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/projects/40877696/" && r.URL.RawQuery == "" {
			readOnce.Do(func() { close(readStarted) })
			<-releaseRead
			w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"USD"},"jobs":[{"id":40,"name":"Other"}]}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/users/0.1/self/jobs/" {
			swaps++
			w.Write([]byte(`{"result":{"status":"success"}}`))
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/api/users/0.1/self/jobs/" {
			w.Write([]byte(`{"result":{"status":"success"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	}()
	<-readStarted
	originalNow := s.businessOwnershipNow
	s.businessOwnershipNow = func() time.Time { return time.Unix(testOwnershipNow, 0).Add(2 * time.Hour).UTC() }
	defer func() { s.businessOwnershipNow = originalNow }()
	close(releaseRead)
	if response := <-done; response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "ownership") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if swaps != 0 {
		t.Fatalf("profile mutations=%d, want 0", swaps)
	}
}

func TestBidSubmitRechecksProjectAfterProfileMutation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	installBidTestGuard(t, s)
	var posts, preflightReads int
	var mu sync.Mutex
	profileSkills := []int64{22}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/projects/0.1/projects/40877696/" && r.URL.RawQuery == "" {
			mu.Lock()
			preflightReads++
			currency := "USD"
			if preflightReads > 1 {
				currency = "INR"
			}
			mu.Unlock()
			w.Write([]byte(`{"result":{"id":40877696,"status":"open","currency":{"code":"` + currency + `"},"jobs":[{"id":40,"name":"Other"}]}}`))
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/") {
			w.Write([]byte(`{"result":{"jobs":[{"id":40,"name":"Other"}]}}`))
			return
		}
		if r.URL.Path == "/api/users/0.1/self/" {
			mu.Lock()
			jobs := make([]string, 0, len(profileSkills))
			for _, id := range profileSkills {
				jobs = append(jobs, fmt.Sprintf(`{"id":%d,"name":"Skill %d"}`, id, id))
			}
			mu.Unlock()
			w.Write([]byte(`{"result":{"id":7,"jobs":[` + strings.Join(jobs, ",") + `]}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/users/0.1/self/jobs/" {
			mu.Lock()
			profileSkills = []int64{40}
			mu.Unlock()
			w.Write([]byte(`{"result":{"status":"success"}}`))
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/api/users/0.1/self/jobs/" {
			mu.Lock()
			profileSkills = nil
			mu.Unlock()
			w.Write([]byte(`{"result":{"status":"success"}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			posts++
			w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "test-secret")
	defer restore()
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "currency") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if posts != 0 {
		t.Fatalf("bid POST count=%d, want 0", posts)
	}
}

func TestBidOwnershipBlocksPreDispatchRecoveryWrite(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatal(err)
	}
	op := &bidOperation{ID: "crash-before-post", CanonicalID: "freelancer:40877696", ProjectID: 40877696, State: "reserved"}
	if err := writeBidOperation(dir, op); err != nil {
		t.Fatal(err)
	}
	response := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"reviewer","amount":100,"duration_days":3,"pitch":"pitch"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "ownership") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	operations := readTestBidOperations(t, s, "freelancer:40877696")
	if len(operations) != 1 || operations[0].State != "reserved" {
		t.Fatalf("operations=%+v, recovery mutated without ownership", operations)
	}
}

type testBidOperation struct {
	ID          string `json:"operation_id"`
	CanonicalID string `json:"canonical_id"`
	State       string `json:"state"`
	ApprovedBy  string `json:"approved_by"`
	AccountID   string `json:"account_id"`
	Payload     struct {
		Description string `json:"Description"`
	} `json:"payload"`
	PayloadSHA256     string `json:"payload_sha256"`
	PreflightSHA256   string `json:"preflight_sha256"`
	OwnershipEvidence string `json:"ownership_evidence"`
	Owner             string `json:"owner"`
	ReconcileDueAt    string `json:"reconcile_due_at"`
	BidID             int64  `json:"bid_id"`
	SettledAt         string `json:"settled_at"`
}

func newTestBidOperation(canonicalID, state string) testBidOperation {
	return testBidOperation{ID: "11111111-1111-4111-8111-111111111111", CanonicalID: canonicalID, State: state}
}

func readTestBidOperations(t *testing.T, s *Server, canonicalID string) []testBidOperation {
	t.Helper()
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, canonicalID)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "bid", "operations"))
	if err != nil {
		return nil
	}
	var operations []testBidOperation
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, "bid", "operations", entry.Name(), "operation.json"))
		if err != nil {
			continue
		}
		var operation testBidOperation
		if json.Unmarshal(data, &operation) == nil {
			operations = append(operations, operation)
		}
	}
	return operations
}

func writeTestFreelancerRead(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/projects/0.1/projects/"):
		w.Write([]byte(`{"result":{"id":` + strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/projects/0.1/projects/"), "/") + `,"status":"open","currency":{"code":"USD"},"jobs":[{"id":39,"name":"Data Entry"}]}}`))
	case r.URL.Path == "/api/users/0.1/self/":
		w.Write([]byte(`{"result":{"id":7,"jobs":[{"id":39,"name":"Data Entry"}]}}`))
	default:
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}
