package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/server/freelancerapi"
)

// seedBuilderDoneLead creates an awarded project with real-shaped Builder
// output (deliverables.json + run.log + bilingual summaries) at stage
// builder_done, without going through the builder HTTP route.
func seedBuilderDoneLead(t *testing.T, s *Server) string {
	t.Helper()
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "awarded")
	if err != nil {
		t.Fatal(err)
	}
	vdir := filepath.Join(dir, "builder", "v001")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"deliverables.json": `{"files":["output/report.md"]}`,
		"output/report.md":  "# Report",
		"summary.en.md":     "English summary",
		"summary.zh.md":     "中文摘要",
		"run.log":           "done\n",
		// Acceptance evidence contract: the deterministic acceptor requires
		// every quoted criterion bound to a produced file.
		"acceptance.json": `[{"criterion":"report exists","evidence":"output/report.md"}]`,
	}
	for name, content := range files {
		target := filepath.Join(vdir, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "builder_done"); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAcceptorRejectsMissingOwnership(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedBuilderDoneLead(t, s)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "ownership_missing") {
		t.Fatalf("acceptor must fail closed without ownership: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAcceptorRunWrongStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestDeliveryPackageRejectsSymlinkOutsideArtifactRoot(t *testing.T) {
	root := t.TempDir()
	builderDir := filepath.Join(root, "builder")
	if err := os.MkdirAll(filepath.Join(builderDir, "output"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"deliverables.json": `{"files":["output/report.md"]}`,
		"summary.en.md":     "English summary",
		"summary.zh.md":     "Chinese summary",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(builderDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("must not be archived"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(builderDir, "output", "report.md")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "package.zip")
	err := buildDeliveryPackage(builderDir, "", dest)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink package error = %v", err)
	}
	archive, openErr := os.Open(dest)
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer archive.Close()
	info, statErr := archive.Stat()
	if statErr != nil {
		t.Fatal(statErr)
	}
	reader, readErr := zip.NewReader(archive, info.Size())
	if readErr == nil {
		for _, entry := range reader.File {
			opened, entryErr := entry.Open()
			if entryErr != nil {
				t.Fatal(entryErr)
			}
			content, _ := io.ReadAll(opened)
			opened.Close()
			if bytes.Contains(content, []byte("must not be archived")) {
				t.Fatal("outside file content entered delivery archive")
			}
		}
	}
}

func TestAcceptorRunPassMovesToAccepted(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"pass"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "accepted" {
		t.Fatalf("stage = %q, want accepted", stage)
	}
	report, err := os.ReadFile(filepath.Join(dir, "acceptor", "v001", "report.json"))
	if err != nil {
		t.Fatalf("report.json missing: %v", err)
	}
	var verdict struct {
		CanonicalID string `json:"canonical_id"`
	}
	if err := json.Unmarshal(report, &verdict); err != nil {
		t.Fatalf("report parse: %v", err)
	}
	if verdict.CanonicalID != "freelancer:40877696" {
		t.Fatalf("report canonical_id = %q", verdict.CanonicalID)
	}
}

func TestAcceptorRunFailKeepsStage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	// break the bilingual contract
	vdirs, _ := filepath.Glob(filepath.Join(dir, "builder", "v*", "summary.en.md"))
	if len(vdirs) == 0 {
		t.Fatal("fixture missing summary")
	}
	_ = os.Remove(vdirs[0])
	w := postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"fail"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "builder_done" {
		t.Fatalf("stage = %q, want builder_done unchanged", stage)
	}
}

func TestDeliveryBuildPackagesArtifacts(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "package.zip") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "delivery", "v*", "package.zip"))
	if len(matches) != 1 {
		t.Fatalf("package count = %d", len(matches))
	}
}

func TestDeliveryBuildRequiresAcceptorPass(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedBuilderDoneLead(t, s)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestDeliveryConfirmRequiresConfirmedFlag(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	var sendCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sendCalls++
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","message":"here is the delivery"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "confirm_required") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if sendCalls != 0 {
		t.Fatal("SendMessage fired without confirmed flag")
	}
}

func TestDeliveryConfirmWaitsForAccountSerialization(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	var sendCalls atomic.Int64
	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSend) }) }
	defer release()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sendCalls.Add(1)
		close(sendEntered)
		<-releaseSend
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()
	done := make(chan int, 1)
	go func() {
		w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
			`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
		done <- w.Code
	}()
	select {
	case <-sendEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("SendMessage never started")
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
		t.Fatal("account lock acquired while SendMessage was executing: delivery notification is not account-serialized")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	var code int
	select {
	case code = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("delivery confirm did not finish")
	}
	if code != http.StatusOK {
		t.Fatalf("status=%d", code)
	}
	if sendCalls.Load() != 1 {
		t.Fatalf("send calls=%d, want exactly one", sendCalls.Load())
	}
	if err := <-acquired; err != nil {
		t.Fatalf("account lock unavailable after send finished: %v", err)
	}
}

func TestDeliveryConfirmMessageOnlyRequiresVerification(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok-secret")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Stage            string `json:"stage"`
		MessageID        int64  `json:"message_id"`
		NotificationOnly bool   `json:"notification_only"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Stage != "delivery_verification" || !resp.NotificationOnly || resp.MessageID != 9 {
		t.Fatalf("message success must be notification-only pending verification: %+v", resp)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "delivery", "v*", "receipt.json"))
	if len(matches) != 1 {
		t.Fatal("delivery receipt missing")
	}
	receipt, _ := os.ReadFile(matches[0])
	if strings.Contains(string(receipt), "tok-secret") {
		t.Fatal("token leaked into delivery receipt")
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "delivery_verification" {
		t.Fatalf("stage = %q", stage)
	}
	facts := readDeliveryFactsForTest(t, s, "freelancer:40877696")
	if facts.MessageStatus != "sent" || facts.MessageID != 9 || facts.PackageSHA256 == "" {
		t.Fatalf("delivery facts = %+v", facts)
	}
	if facts.FormalSubmissionStatus != "unverified" || facts.VerificationStatus != "verification_required" {
		t.Fatalf("message receipt must not become formal delivery evidence: %+v", facts)
	}
}

func TestDeliveryConfirmUnknownMessageOutcomeDoesNotClaimDelivery(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	var sendCalls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sendCalls.Add(1)
		w.Write([]byte(`{"result":{}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("invalid receipt must fail visible, status=%d body=%s", w.Code, w.Body.String())
	}
	if sendCalls.Load() != 1 {
		t.Fatalf("send calls=%d, want exactly one", sendCalls.Load())
	}
	facts := readDeliveryFactsForTest(t, s, "freelancer:40877696")
	if facts.MessageStatus != "unknown" || facts.VerificationStatus != "verification_required" || facts.FormalSubmissionStatus != "unverified" {
		t.Fatalf("unknown message outcome must remain verification-needed: %+v", facts)
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "delivery_verification" {
		t.Fatalf("stage=%q, want delivery_verification", stage)
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"duplicate attempt"}`)
	if w.Code != http.StatusConflict || sendCalls.Load() != 1 {
		t.Fatalf("restart/reconfirm must not resend unknown outcome: status=%d sends=%d", w.Code, sendCalls.Load())
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/close",
		`{"canonical_id":"freelancer:40877696","outcome":"employer_accepted"}`)
	if w.Code != http.StatusConflict || sendCalls.Load() != 1 {
		t.Fatalf("unknown message outcome must not close as accepted: status=%d sends=%d", w.Code, sendCalls.Load())
	}
	_ = dir
}

func TestDeliveryConfirmTransportFailureKeepsVerificationNeeded(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("transport lost")
	}))
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	srv.Close()
	restore()
	if w.Code != http.StatusBadGateway {
		t.Fatalf("transport failure status=%d body=%s", w.Code, w.Body.String())
	}
	facts := readDeliveryFactsForTest(t, s, "freelancer:40877696")
	if facts.MessageStatus != "unknown" || facts.VerificationStatus != "verification_required" {
		t.Fatalf("transport outcome must remain unknown, facts=%+v", facts)
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "delivery_verification" {
		t.Fatalf("stage=%q", stage)
	}
}

func readDeliveryFactsForTest(t *testing.T, s *Server, canonicalID string) DeliveryFacts {
	t.Helper()
	stage, facts, found := s.resolveBusinessDelivery(canonicalID)
	if !found {
		t.Fatal("delivery facts missing")
	}
	if stage != "delivery_verification" && stage != "delivered" {
		t.Fatalf("stage=%q", stage)
	}
	return facts
}

func installDeliveryTestOwnership(t *testing.T, s *Server) {
	t.Helper()
	if s == nil {
		t.Fatal("nil server")
	}
	restore := overrideAuditAdapter(s, &fakeAuditAdapter{name: "claude", verdict: "pass"})
	t.Cleanup(restore)
	lease, err := s.readBusinessOwnershipRecord("freelancer_account", "freelancer:authenticated-user")
	if err == nil && lease.ResourceType != "" {
		return
	}
	installBidTestGuard(t, s)
}

func seedLegacyDelivered(t *testing.T, s *Server, stage string) string {
	t.Helper()
	dir := seedBuilderDoneLead(t, s)
	vdir := filepath.Join(dir, "delivery", "v001")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vdir, "package.zip"), []byte("legacy package"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := osWriteBusinessFile(dir, "delivery/v001", "receipt.json", freelancerapi.MessageReceipt{MessageID: 7, Raw: json.RawMessage(`{"id":7}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, stage); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestHistoricalDeliveredWithoutFormalEvidenceRequiresVerification(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40877696","project_id":40877696,"title":"Legacy delivered","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n")
	seedLegacyDelivered(t, s, "delivered")
	stage, facts, found := s.resolveBusinessDelivery("freelancer:40877696")
	if !found || stage != "delivery_verification" || facts.VerificationStatus != "historical_review_required" {
		t.Fatalf("legacy delivered stage=%q facts=%+v found=%v", stage, facts, found)
	}
	before := readBusinessTree(t, s)
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Write([]byte(`{"result":{}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()
	code, _, body := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != http.StatusOK {
		t.Fatalf("read status=%d body=%s", code, body)
	}
	if !strings.Contains(body, `"stage":"delivery_verification"`) || !strings.Contains(body, `"verification_status":"historical_review_required"`) {
		t.Fatalf("lead payload must expose read-only historical verification truth: %s", body)
	}
	if after := readBusinessTree(t, s); !bytes.Equal(before, after) {
		t.Fatal("historical read mutated project files")
	}
	if calls.Load() != 0 {
		t.Fatalf("historical read made %d external requests", calls.Load())
	}
}

func readBusinessTree(t *testing.T, s *Server) []byte {
	t.Helper()
	var buffer bytes.Buffer
	root := projectRoot(s.cfg.Server.DataDir)
	if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		buffer.WriteString(rel)
		buffer.WriteByte(0)
		buffer.Write(data)
		buffer.WriteByte(0)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestCloseRequiresFormalDeliveryEvidence(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/close",
		`{"canonical_id":"freelancer:40877696","outcome":"employer_accepted"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "formal_delivery_verification_required") {
		t.Fatalf("message-only employer close status=%d body=%s", w.Code, w.Body.String())
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/close",
		`{"canonical_id":"freelancer:40877696","outcome":"manual","reason":"operator disposition only"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"local_disposition":true`) {
		t.Fatalf("manual close must remain local disposition: status=%d body=%s", w.Code, w.Body.String())
	}
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "closed" {
		t.Fatalf("stage=%q", stage)
	}
}

func TestCloseLegacyMessageCannotEmployerAccept(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedLegacyDelivered(t, s, "delivered")
	w := postBusinessJSON(t, s, cookie, "/api/team/business/close",
		`{"canonical_id":"freelancer:40877696","outcome":"employer_accepted"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "formal_delivery_verification_required") {
		t.Fatalf("legacy message-only close status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDeliveryPendingFactsBlockResendAfterRawStageRollback(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	var sendCalls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sendCalls.Add(1)
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm", `{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "accepted"); err != nil {
		t.Fatal(err)
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm", `{"canonical_id":"freelancer:40877696","confirmed":true,"message":"duplicate"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "delivery_notification_unresolved") || sendCalls.Load() != 1 {
		t.Fatalf("facts must block resend independently of raw stage: status=%d sends=%d body=%s", w.Code, sendCalls.Load(), w.Body.String())
	}
}

func TestDeliveryLocalFormalDeclarationDoesNotVerify(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir := seedLegacyDelivered(t, s, "delivered")
	proof := formalDeliveryEvidence{
		ProjectID:       "40877696",
		MilestoneID:     "milestone-17",
		SubmissionID:    "submission-42",
		Status:          "submitted",
		ValidatedAt:     "2026-12-23T01:00:00Z",
		ValidatedBy:     "operator",
		ValidationBasis: "official project submission read-back",
	}
	if err := osWriteBusinessFile(dir, "delivery/v001", "formal_submission.json", proof); err != nil {
		t.Fatal(err)
	}
	stage, facts, found := s.resolveBusinessDelivery("freelancer:40877696")
	if !found || stage != "delivery_verification" || facts.FormalSubmissionStatus != "unverified" || facts.VerificationStatus != "historical_review_required" {
		t.Fatalf("local declaration must not prove formal delivery: stage=%q facts=%+v", stage, facts)
	}
}

func TestMalformedDeliveryEvidenceIsVisible(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir := seedLegacyDelivered(t, s, "delivered")
	if err := os.WriteFile(filepath.Join(dir, "delivery", "v001", "facts.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, facts, found := s.resolveBusinessDelivery("freelancer:40877696")
	if !found || facts.VerificationStatus != "evidence_integrity_error" {
		t.Fatalf("malformed facts must surface integrity error: %+v found=%v", facts, found)
	}
}

func TestDeliveryFactsRejectUnboundOrMessageOnlyFormalEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		proof formalDeliveryEvidence
	}{
		{name: "message only", proof: formalDeliveryEvidence{ProjectID: "40877696", MilestoneID: "milestone-17", SubmissionID: "submission-42", Status: "message_sent", ValidatedAt: "2026-12-23T01:00:00Z", ValidatedBy: "operator", ValidationBasis: "message receipt"}},
		{name: "wrong project", proof: formalDeliveryEvidence{ProjectID: "other", MilestoneID: "milestone-17", SubmissionID: "submission-42", Status: "submitted", ValidatedAt: "2026-12-23T01:00:00Z", ValidatedBy: "operator", ValidationBasis: "official read-back"}},
		{name: "unvalidated", proof: formalDeliveryEvidence{ProjectID: "40877696", MilestoneID: "milestone-17", SubmissionID: "submission-42", Status: "submitted", ValidatedBy: "operator", ValidationBasis: "official read-back"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTeamOperationsServer(t, "")
			dir := seedLegacyDelivered(t, s, "delivered")
			if err := osWriteBusinessFile(dir, "delivery/v001", "formal_submission.json", tc.proof); err != nil {
				t.Fatal(err)
			}
			stage, facts, _ := s.resolveBusinessDelivery("freelancer:40877696")
			if stage != "delivery_verification" || facts.FormalSubmissionStatus != "unverified" {
				t.Fatalf("untrusted proof promoted delivery: stage=%q facts=%+v", stage, facts)
			}
		})
	}
}

func TestDeliveryFactsIOFailureFailsVisible(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir := seedBuilderDoneLead(t, s)
	version := filepath.Join(dir, "delivery", "v001")
	if err := os.MkdirAll(filepath.Join(version, "facts.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "delivery_verification"); err != nil {
		t.Fatal(err)
	}
	_, facts, found := s.resolveBusinessDelivery("freelancer:40877696")
	if !found || facts.VerificationStatus != "evidence_integrity_error" {
		t.Fatalf("unreadable facts must fail visible: facts=%+v found=%v", facts, found)
	}
}

func TestDeliveryStageWriteFailurePersistsUnknownFactsAndBlocksResend(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	projectPath := filepath.Join(dir, "project.json")
	originalWrite := writeBusinessProjectStateAtomicForTest
	t.Cleanup(func() { writeBusinessProjectStateAtomicForTest = originalWrite })
	writeBusinessProjectStateAtomicForTest = func(path string, state businessProjectState) error {
		if filepath.Clean(path) == filepath.Clean(projectPath) {
			return os.ErrPermission
		}
		return originalWrite(path, state)
	}
	var sends atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm", `{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	if w.Code != http.StatusInternalServerError || sends.Load() != 0 {
		t.Fatalf("stage persistence must precede send: status=%d sends=%d body=%s", w.Code, sends.Load(), w.Body.String())
	}
	writeBusinessProjectStateAtomicForTest = originalWrite
	if _, err := s.readBusinessDeliveryFacts(dir); err != nil {
		t.Fatalf("pending facts must remain readable: %v", err)
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm", `{"canonical_id":"freelancer:40877696","confirmed":true,"message":"retry"}`)
	if w.Code != http.StatusConflict || sends.Load() != 0 {
		t.Fatalf("pending facts must survive stage write failure: status=%d sends=%d body=%s", w.Code, sends.Load(), w.Body.String())
	}
}

func TestCloseRequiresReasonForManual(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"sent"}`)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/close", `{"canonical_id":"freelancer:40877696","outcome":"manual"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d", w.Code)
	}
	w = postBusinessJSON(t, s, cookie, "/api/team/business/close",
		`{"canonical_id":"freelancer:40877696","outcome":"manual","reason":"employer went silent"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stage":"closed"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	_ = dir
	var payload struct {
		Stage string `json:"stage"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &payload)
	if stage, _, _ := s.readBusinessProjectStage("freelancer:40877696"); stage != "closed" {
		t.Fatalf("stage = %q", stage)
	}
}

// The delivery package carries the deliverable contract, not the builder's
// internal transcript: run.log stays out, the acceptor report goes in.
func TestDeliveryBuildZipExcludesRunLogIncludesAcceptorReport(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	dir := seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/build", `{"canonical_id":"freelancer:40877696"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "delivery", "v*", "package.zip"))
	if len(matches) != 1 {
		t.Fatalf("package count = %d", len(matches))
	}
	zr, err := zip.OpenReader(matches[0])
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"deliverables.json", "output/report.md", "summary.en.md", "summary.zh.md", "report.json", "report.en.md", "report.zh.md"} {
		if !names[want] {
			t.Errorf("package missing %s", want)
		}
	}
	if names["run.log"] {
		t.Error("run.log must not ship in the delivery package")
	}
}

// Confirming delivery without a built package must be refused: never write
// a receipt into a fresh version dir that carries no package.zip.
func TestDeliveryConfirmRequiresPackage(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	installDeliveryTestOwnership(t, s)
	seedBuilderDoneLead(t, s)
	_ = postBusinessJSON(t, s, cookie, "/api/team/business/acceptor/run", `{"canonical_id":"freelancer:40877696"}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"id":9}}`))
	}))
	defer srv.Close()
	restore := overrideFreelancerClient(s, srv.URL, "tok")
	defer restore()

	w := postBusinessJSON(t, s, cookie, "/api/team/business/delivery/confirm",
		`{"canonical_id":"freelancer:40877696","confirmed":true,"message":"Delivery attached"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	matches, _ := filepath.Glob(filepath.Join(func() string { d, _ := findBusinessProjectDir(s.cfg.Server.DataDir, "freelancer:40877696"); return d }(), "delivery", "v*", "receipt.json"))
	if len(matches) != 0 {
		t.Fatal("receipt written without a package")
	}
}
