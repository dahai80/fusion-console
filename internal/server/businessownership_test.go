package server

import (
	"context"
	"encoding/json"
	"errors"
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

const testOwnershipNow = int64(1800000000)

func ownershipTestServer(t *testing.T) *Server {
	t.Helper()
	s, _ := newTestServerWithSocket(t, "")
	s.businessOwnershipNow = func() time.Time { return time.Unix(testOwnershipNow, 0).UTC() }
	return s
}

func ownershipErrorCode(t *testing.T, err error) string {
	t.Helper()
	var ownershipErr *BusinessOwnershipError
	if !errors.As(err, &ownershipErr) {
		t.Fatalf("error = %v, want BusinessOwnershipError", err)
	}
	return ownershipErr.Code
}

func mustBusinessOwnershipPath(t *testing.T, s *Server, key string) string {
	t.Helper()
	path, _ := businessOwnershipPaths(s.cfg.Server.DataDir, "freelancer_account", key)
	return path
}

func TestBusinessOwnershipRejectsInvalidStates(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, *Server) BusinessLease
		code   string
	}{
		{name: "missing", mutate: func(_ *testing.T, _ *Server) BusinessLease { return BusinessLease{} }, code: "ownership_missing"},
		{name: "malformed JSON", mutate: func(t *testing.T, s *Server) BusinessLease {
			path, _ := businessOwnershipPaths(s.cfg.Server.DataDir, "freelancer_account", "freelancer:authenticated-user")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			return BusinessLease{}
		}, code: "ownership_malformed"},
		{name: "wrong publisher", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "other", Epoch: 1, LeaseUntil: testOwnershipNow + 100, Status: "active"}
		}, code: "ownership_mismatch"},
		{name: "wrong resource", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "other", Owner: businessOwnershipPublisher, Epoch: 1, LeaseUntil: testOwnershipNow + 100, Status: "active"}
		}, code: "ownership_mismatch"},
		{name: "nonpositive epoch", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: businessOwnershipPublisher, Epoch: 0, LeaseUntil: testOwnershipNow + 100, Status: "active"}
		}, code: "ownership_epoch_invalid"},
		{name: "expired lease", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: businessOwnershipPublisher, Epoch: 1, LeaseUntil: testOwnershipNow, Status: "active"}
		}, code: "ownership_expired"},
		{name: "draining", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: businessOwnershipPublisher, Epoch: 1, LeaseUntil: testOwnershipNow + 100, Status: "draining"}
		}, code: "ownership_not_active"},
		{name: "unowned", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: businessOwnershipPublisher, Epoch: 1, LeaseUntil: testOwnershipNow + 100, Status: "unowned"}
		}, code: "ownership_not_active"},
		{name: "quarantined", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: businessOwnershipPublisher, Epoch: 1, LeaseUntil: testOwnershipNow + 100, Status: "quarantined"}
		}, code: "ownership_not_active"},
		{name: "revoked", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: businessOwnershipPublisher, Epoch: 1, LeaseUntil: testOwnershipNow + 100, Status: "revoked"}
		}, code: "ownership_not_active"},
		{name: "unsafe resource key", mutate: func(_ *testing.T, _ *Server) BusinessLease {
			return BusinessLease{}
		}, code: "ownership_resource_invalid"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := ownershipTestServer(t)
			lease := test.mutate(t, s)
			if lease.ResourceType != "" {
				seed := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 1, TTL: time.Hour}
				if _, err := s.claimBusinessOwnership(seed); err != nil {
					t.Fatal(err)
				}
				pathLease := lease
				pathLease.ResourceKey = "freelancer:authenticated-user"
				if err := s.writeBusinessOwnershipRecord(pathLease); err != nil {
					t.Fatal(err)
				}
				if lease.ResourceKey != "freelancer:authenticated-user" {
					data, _ := os.ReadFile(mustBusinessOwnershipPath(t, s, "freelancer:authenticated-user"))
					var raw map[string]any
					if err := json.Unmarshal(data, &raw); err != nil {
						t.Fatal(err)
					}
					raw["resource_key"] = lease.ResourceKey
					updated, _ := json.Marshal(raw)
					if err := os.WriteFile(mustBusinessOwnershipPath(t, s, "freelancer:authenticated-user"), updated, 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			resourceKey := "freelancer:authenticated-user"
			if test.name == "unsafe resource key" {
				resourceKey = "../default"
			}
			err := s.guardBusinessExecution(context.Background(), "freelancer_account", resourceKey, "bid")
			if got := ownershipErrorCode(t, err); got != test.code {
				t.Fatalf("code = %s err=%v, want %s", got, err, test.code)
			}
			if strings.Contains(err.Error(), testOwnershipNowString()) {
				t.Fatalf("error leaked record detail: %v", err)
			}
		})
	}
}

func testOwnershipNowString() string { return "1800000000" }

func TestBusinessOwnershipRejectsMissingEpochFloor(t *testing.T) {
	s := ownershipTestServer(t)
	claim := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 3, TTL: time.Hour}
	if _, err := s.claimBusinessOwnership(claim); err != nil {
		t.Fatal(err)
	}
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: claim.Epoch}); err != nil {
		t.Fatal(err)
	}
	_, floorPath := businessOwnershipPaths(s.cfg.Server.DataDir, claim.ResourceType, claim.ResourceKey)
	if err := os.Remove(floorPath); err != nil {
		t.Fatal(err)
	}
	stale := BusinessLease{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: businessOwnershipPublisher, Epoch: claim.Epoch, LeaseUntil: testOwnershipNow + 100, Status: "active"}
	if err := s.writeBusinessOwnershipRecord(stale); err != nil {
		t.Fatal(err)
	}
	if got := ownershipErrorCode(t, s.guardBusinessExecution(context.Background(), claim.ResourceType, claim.ResourceKey, "bid")); got != "ownership_malformed" {
		t.Fatalf("missing floor denial = %q", got)
	}
}

func TestBusinessOwnershipRejectsRolledBackEpoch(t *testing.T) {
	s := ownershipTestServer(t)
	claim := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 3, TTL: time.Hour}
	if _, err := s.claimBusinessOwnership(claim); err != nil {
		t.Fatal(err)
	}
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 3}); err != nil {
		t.Fatal(err)
	}
	stale := BusinessLease{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: businessOwnershipPublisher, Epoch: 2, LeaseUntil: testOwnershipNow + 100, Status: "active"}
	if err := s.writeBusinessOwnershipRecord(stale); err != nil {
		t.Fatal(err)
	}
	if got := ownershipErrorCode(t, s.guardBusinessExecution(context.Background(), claim.ResourceType, claim.ResourceKey, "bid")); got != "ownership_epoch_rollback" {
		t.Fatalf("rollback denial = %q", got)
	}
	if err := s.writeBusinessOwnershipRecord(BusinessLease{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: businessOwnershipPublisher, Epoch: 4, LeaseUntil: testOwnershipNow + 100, Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if got := ownershipErrorCode(t, s.guardBusinessExecution(context.Background(), claim.ResourceType, claim.ResourceKey, "bid")); got != "ownership_revoked" {
		t.Fatalf("revocation denial = %q", got)
	}
}

func TestBusinessOwnershipClaimRenewRevokeMonotonic(t *testing.T) {
	s := ownershipTestServer(t)
	claim := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 2}
	lease, err := s.claimBusinessOwnership(claim)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Status != "active" || lease.Epoch != 2 || lease.LeaseUntil != testOwnershipNow+int64((7*24*time.Hour)/time.Second) {
		t.Fatalf("claim = %+v", lease)
	}
	path, _ := businessOwnershipPaths(s.cfg.Server.DataDir, claim.ResourceType, claim.ResourceKey)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("lease mode = %v err=%v", info.Mode(), err)
	}
	renewed, err := s.renewBusinessOwnership(BusinessOwnershipRenew{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 2, TTL: time.Hour})
	if err != nil || renewed.LeaseUntil != testOwnershipNow+3600 || renewed.Epoch != 2 {
		t.Fatalf("renewed = %+v err=%v", renewed, err)
	}
	if _, err := s.renewBusinessOwnership(BusinessOwnershipRenew{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 1}); ownershipErrorCode(t, err) != "ownership_epoch_rollback" {
		t.Fatalf("stale epoch renewal = %v", err)
	}
	revoked, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 2})
	if err != nil || revoked.Status != "revoked" || revoked.Epoch != 2 {
		t.Fatalf("revoked = %+v err=%v", revoked, err)
	}
	if _, err := s.renewBusinessOwnership(BusinessOwnershipRenew{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 2}); ownershipErrorCode(t, err) != "ownership_not_active" {
		t.Fatalf("renewal after revocation = %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"resource_type":"freelancer_account","resource_key":"freelancer:authenticated-user","owner":"fusion-console","epoch":2,"lease_until":1800003600,"status":"active"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 2}); err == nil {
		t.Fatal("stale restored lease revoked a newer tombstone")
	}
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 1}); err == nil {
		t.Fatal("epoch rollback claim succeeded")
	}
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 3, TTL: time.Hour}); err != nil {
		t.Fatalf("new epoch after revocation failed: %v", err)
	}
}

func TestDelayedWatcherCannotExecuteAfterOwnershipChange(t *testing.T) {
	s := ownershipTestServer(t)
	seedAwardedLead(t, s)
	claim := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 1, TTL: time.Hour}
	if _, err := s.claimBusinessOwnership(claim); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.businessOwnershipSnapshot("freelancer_account", "freelancer:authenticated-user")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		<-release
		done <- s.guardBusinessExecutionSnapshot(context.Background(), snapshot, "builder")
	}()
	<-started
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; ownershipErrorCode(t, err) != "ownership_revoked" {
		t.Fatalf("delayed Builder denial = %q err=%v", ownershipErrorCode(t, err), err)
	}
	restarted := &Server{cfg: s.cfg, businessOwnershipNow: s.businessOwnershipNow}
	if got := ownershipErrorCode(t, restarted.guardBusinessExecutionSnapshot(context.Background(), snapshot, "builder")); got != "ownership_revoked" {
		t.Fatalf("restart denial = %q", got)
	}
}

func TestValidOwnershipPreservesAutomaticBuilder(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.businessOwnershipNow = func() time.Time { return time.Unix(testOwnershipNow, 0).UTC() }
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 1, TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	seedQuoteDraftedLead(t, s, "freelancer:40879237")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			_, _ = w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		if strings.Contains(r.URL.Path, "/bids/") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"result":{"id":777,"status":"awarded"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restoreClient := overrideFreelancerClient(s, srv.URL, "test-token")
	defer restoreClient()
	adapter := &countingOwnershipBuilder{}
	restoreAdapter := overrideBuilderAdapter(s, adapter)
	defer restoreAdapter()
	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40879237","approved":true,"approved_by":"reviewer","amount":100,"duration_days":2,"pitch":"p"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("bid submit failed: %d %s", w.Code, w.Body.String())
	}
	outcomes := s.businessAwardTick(context.Background())
	if len(outcomes) != 1 || !outcomes[0].Awarded {
		t.Fatalf("outcomes = %+v", outcomes)
	}
	if adapter.calls != 1 {
		t.Fatalf("Builder calls = %d, want one", adapter.calls)
	}
}

func TestBusinessAwardTickWaitsForAccountSerialization(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	s.businessOwnershipNow = func() time.Time { return time.Unix(testOwnershipNow, 0).UTC() }
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 1, TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	seedQuoteDraftedLead(t, s, "freelancer:40879237")
	bidPollEntered := make(chan struct{})
	releaseBidPoll := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseBidPoll) }) }
	defer release()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/projects/0.1/bids/" {
			_, _ = w.Write([]byte(`{"result":{"id":777,"status":"active"}}`))
			return
		}
		if strings.Contains(r.URL.Path, "/bids/") && r.Method == http.MethodGet {
			close(bidPollEntered)
			<-releaseBidPoll
			_, _ = w.Write([]byte(`{"result":{"id":777,"status":"awarded"}}`))
			return
		}
		writeTestFreelancerRead(t, w, r)
	}))
	defer srv.Close()
	restoreClient := overrideFreelancerClient(s, srv.URL, "test-token")
	defer restoreClient()
	adapter := &countingOwnershipBuilder{}
	restoreAdapter := overrideBuilderAdapter(s, adapter)
	defer restoreAdapter()
	w := postBusinessJSON(t, s, cookie, "/api/team/business/bid", `{"canonical_id":"freelancer:40879237","approved":true,"approved_by":"reviewer","amount":100,"duration_days":2,"pitch":"p"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("bid submit failed: %d %s", w.Code, w.Body.String())
	}
	done := make(chan []awardTickOutcome, 1)
	go func() { done <- s.businessAwardTick(context.Background()) }()
	select {
	case <-bidPollEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("award poll never started")
	}
	acquired := make(chan error, 1)
	go func() {
		unlock, err := s.lockBusinessAccountChecked("freelancer:authenticated-user")
		if err == nil {
			unlock()
		}
		acquired <- err
	}()
	select {
	case <-acquired:
		t.Fatal("account lock acquired while award poll was executing: watcher award check is not account-serialized")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	var outcomes []awardTickOutcome
	select {
	case outcomes = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("award tick did not finish")
	}
	if len(outcomes) != 1 || !outcomes[0].Awarded {
		t.Fatalf("outcomes = %+v", outcomes)
	}
	if adapter.calls != 1 {
		t.Fatalf("Builder calls = %d, want one", adapter.calls)
	}
}

func TestAccountMutexSpansDifferentProjects(t *testing.T) {
	s := ownershipTestServer(t)
	unlockFirst, err := s.lockBusinessAccountChecked("freelancer:authenticated-user")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	resume := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		unlockSecond, err := s.lockBusinessAccountChecked("freelancer:authenticated-user")
		if err != nil {
			t.Error(err)
			return
		}
		close(started)
		<-resume
		unlockSecond()
		close(finished)
	}()
	unlockFirst()
	<-started
	select {
	case <-finished:
		t.Fatal("second project released the account lock before its critical section")
	default:
	}
	close(resume)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("account mutex waiter did not finish")
	}
}

func TestBusinessOwnershipTornRenewAndRevokeFailClosed(t *testing.T) {
	s := ownershipTestServer(t)
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	leasePath, floorPath := businessOwnershipPaths(s.cfg.Server.DataDir, "freelancer_account", "default")
	originalWrite := writeBusinessOwnershipAtomicForTest
	t.Cleanup(func() { writeBusinessOwnershipAtomicForTest = originalWrite })
	writeBusinessOwnershipAtomicForTest = func(path string, value any) error {
		if filepath.Clean(path) == filepath.Clean(leasePath) {
			return os.ErrPermission
		}
		return originalWrite(path, value)
	}
	if _, err := s.renewBusinessOwnership(BusinessOwnershipRenew{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1, TTL: time.Hour}); err == nil {
		t.Fatal("torn renewal unexpectedly succeeded")
	}
	if err := s.guardBusinessExecution(context.Background(), "freelancer_account", "default", "test.restart"); err != nil {
		t.Fatalf("unexpired renewed lease must remain valid after failed second write: %v", err)
	}
	writeBusinessOwnershipAtomicForTest = originalWrite
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	writeBusinessOwnershipAtomicForTest = func(path string, value any) error {
		if filepath.Clean(path) == filepath.Clean(leasePath) {
			return os.ErrPermission
		}
		return originalWrite(path, value)
	}
	if _, err := s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1}); err == nil {
		t.Fatal("torn revoke unexpectedly succeeded")
	}
	restarted := &Server{cfg: s.cfg, businessOwnershipNow: s.businessOwnershipNow}
	if got := ownershipErrorCode(t, restarted.guardBusinessExecution(context.Background(), "freelancer_account", "default", "test.restart")); got != "ownership_revoked" {
		t.Fatalf("torn revoke after restart = %q, want ownership_revoked", got)
	}
	_ = floorPath
}

func TestBusinessOwnershipHigherEpochRepairsTornClaimAfterRestart(t *testing.T) {
	s := ownershipTestServer(t)
	claim := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1, TTL: time.Hour}
	if _, err := s.claimBusinessOwnership(claim); err != nil {
		t.Fatal(err)
	}
	leasePath, floorPath := businessOwnershipPaths(s.cfg.Server.DataDir, claim.ResourceType, claim.ResourceKey)
	originalWrite := writeBusinessOwnershipAtomicForTest
	t.Cleanup(func() { writeBusinessOwnershipAtomicForTest = originalWrite })
	claim.Epoch = 2
	if err := writeBusinessOwnershipAtomicForTest(floorPath, businessOwnershipFloor{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, EpochFloor: 2, Status: "active", Manager: claim.Owner}); err != nil {
		t.Fatal(err)
	}
	leaseData, err := os.ReadFile(leasePath)
	if err != nil || !strings.Contains(string(leaseData), `"epoch":1`) || !strings.Contains(string(leaseData), `"status":"active"`) {
		t.Fatalf("torn fixture must retain the unexpired epoch-1 lease: %s err=%v", leaseData, err)
	}
	restarted := New(s.cfg, t.TempDir(), nil)
	restarted.businessOwnershipNow = s.businessOwnershipNow
	claim.Epoch = 3
	claim.TTL = time.Hour
	lease, err := restarted.claimBusinessOwnership(claim)
	if err != nil {
		t.Fatalf("fresh higher-epoch repair failed after restart: %v", err)
	}
	if lease.Epoch != 3 || lease.LeaseUntil <= testOwnershipNow {
		t.Fatalf("repaired lease = %+v", lease)
	}
	floorData, err := os.ReadFile(floorPath)
	if err != nil || !strings.Contains(string(floorData), `"epoch_floor":3`) {
		t.Fatalf("floor not advanced: %s err=%v", floorData, err)
	}
	if _, err := restarted.claimBusinessOwnership(claim); ownershipErrorCode(t, err) != "ownership_epoch_rollback" {
		t.Fatalf("same-epoch replay = %v, want ownership_epoch_rollback", err)
	}
	if _, err := restarted.renewBusinessOwnership(BusinessOwnershipRenew{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 2}); ownershipErrorCode(t, err) != "ownership_epoch_rollback" {
		t.Fatalf("stale renew = %v", err)
	}
	if _, err := restarted.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: claim.ResourceType, ResourceKey: claim.ResourceKey, Owner: claim.Owner, Epoch: 2}); ownershipErrorCode(t, err) != "ownership_epoch_rollback" {
		t.Fatalf("stale revoke = %v", err)
	}
}

func TestBusinessOwnershipConsistentLeaseBlocksHigherEpochTakeover(t *testing.T) {
	s := ownershipTestServer(t)
	claim := BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1, TTL: time.Hour}
	if _, err := s.claimBusinessOwnership(claim); err != nil {
		t.Fatal(err)
	}
	claim.Epoch = 2
	if _, err := s.claimBusinessOwnership(claim); ownershipErrorCode(t, err) != "ownership_already_claimed" {
		t.Fatalf("consistent lease takeover = %v, want ownership_already_claimed", err)
	}
}

func TestBusinessOwnershipExpiryWarnings(t *testing.T) {
	s := ownershipTestServer(t)
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1, TTL: 23 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	lease, err := s.BusinessOwnershipStatus(context.Background(), "freelancer_account", "default")
	if err != nil {
		t.Fatal(err)
	}
	if len(lease.Warnings) != 2 || lease.Warnings[0] != "renew_within_48h" || lease.Warnings[1] != "renew_within_24h" {
		t.Fatalf("23 hour warnings = %v", lease.Warnings)
	}
	if _, err := s.renewBusinessOwnership(BusinessOwnershipRenew{ResourceType: "freelancer_account", ResourceKey: "default", Owner: "operator", Epoch: 1, TTL: 47 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	lease, err = s.BusinessOwnershipStatus(context.Background(), "freelancer_account", "default")
	if err != nil {
		t.Fatal(err)
	}
	if len(lease.Warnings) != 1 || lease.Warnings[0] != "renew_within_48h" {
		t.Fatalf("47 hour warnings = %v", lease.Warnings)
	}
}

func TestBusinessOwnershipRecordStrictFields(t *testing.T) {
	s := ownershipTestServer(t)
	if _, err := s.claimBusinessOwnership(BusinessOwnershipClaim{ResourceType: "freelancer_account", ResourceKey: "freelancer:authenticated-user", Owner: "console-operator", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	path, _ := businessOwnershipPaths(s.cfg.Server.DataDir, "freelancer_account", "freelancer:authenticated-user")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["unexpected"] = json.RawMessage(`true`)
	tampered, _ := json.Marshal(raw)
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ownershipErrorCode(t, s.guardBusinessExecution(context.Background(), "freelancer_account", "freelancer:authenticated-user", "bid")); got != "ownership_malformed" {
		t.Fatalf("strict fields denial = %q", got)
	}
}

type countingOwnershipBuilder struct{ calls int }

func (b *countingOwnershipBuilder) Name() string { return "fusion-code" }
func (b *countingOwnershipBuilder) Detect() bool { return true }
func (b *countingOwnershipBuilder) Run(ctx context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	b.calls++
	if err := os.WriteFile(filepath.Join(opts.Workdir, "deliverables.json"), []byte(`{"files":[]}`), 0o600); err != nil {
		return nil, err
	}
	events := make(chan agent.Event, 1)
	events <- agent.Event{Type: agent.EventDone}
	close(events)
	return events, nil
}
