package server

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/server/freelancerapi"
)

type DeliveryFacts struct {
	MessageStatus          string `json:"message_status"`
	MessageID              int64  `json:"message_id"`
	PackageSHA256          string `json:"package_sha256"`
	FormalSubmissionStatus string `json:"formal_submission_status"`
	VerificationStatus     string `json:"verification_status"`
	VerificationOwner      string `json:"verification_owner"`
	VerificationDueAt      string `json:"verification_due_at"`
	EvidenceIntegrityError string `json:"evidence_integrity_error,omitempty"`
}

type formalDeliveryEvidence struct {
	ProjectID       string `json:"project_id"`
	MilestoneID     string `json:"milestone_id"`
	SubmissionID    string `json:"submission_id"`
	Status          string `json:"status"`
	ValidatedAt     string `json:"validated_at"`
	ValidatedBy     string `json:"validated_by"`
	ValidationBasis string `json:"validation_basis"`
}

type businessCanonicalOnlyRequest struct {
	CanonicalID string `json:"canonical_id"`
}

type businessAcceptorRequest struct {
	CanonicalID string `json:"canonical_id"`
	Light       bool   `json:"light"`
}

type businessDeliveryConfirmRequest struct {
	CanonicalID string `json:"canonical_id"`
	Confirmed   bool   `json:"confirmed"`
	Message     string `json:"message"`
}

type businessCloseRequest struct {
	CanonicalID string `json:"canonical_id"`
	Outcome     string `json:"outcome"`
	Reason      string `json:"reason"`
}

// runAcceptorScript invokes scripts/freelancer_acceptor.py against the
// project work directory and decodes its JSON verdict. canonicalID is
// recorded verbatim in the acceptor report.
func (s *Server) runAcceptorScript(ctx context.Context, projectDir, canonicalID string, light bool) (status string, checks json.RawMessage, err error) {
	scriptDir := locateBusinessScriptDir()
	if scriptDir == "" {
		return "", nil, fmt.Errorf("script directory unavailable")
	}
	args := []string{"--project-dir", projectDir, "--canonical-id", canonicalID}
	if light {
		args = append(args, "--light")
	}
	stdout, _, runErr := s.runBusinessScript(ctx, filepath.Join(scriptDir, "freelancer_acceptor.py"), args...)
	if runErr != nil && strings.TrimSpace(stdout) == "" {
		// No stdout means the script never produced a verdict (transport or
		// usage failure). Exit 2 with a verdict JSON is a real FAIL result.
		return "", nil, fmt.Errorf("acceptor script failed: %v", runErr)
	}
	var verdict struct {
		Status string          `json:"status"`
		Report string          `json:"report"`
		Checks json.RawMessage `json:"checks"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &verdict); err != nil {
		return "", nil, fmt.Errorf("acceptor verdict unreadable: %w", err)
	}
	return verdict.Status, verdict.Checks, nil
}

// handleTeamBusinessAcceptorRun runs the deterministic acceptor. Pass moves
// the stage to accepted; fail stays visible at builder_done with checks.
func (s *Server) handleTeamBusinessAcceptorRun(w http.ResponseWriter, r *http.Request) {
	var req businessAcceptorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "acceptor.run")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "builder_done" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "acceptor requires builder_done, current stage: " + stage})
		return
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project dir missing"})
		return
	}
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "acceptor.run"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	status, checks, err := s.runAcceptorScript(r.Context(), dir, req.CanonicalID, req.Light)
	if err != nil {
		log.Printf("server: business acceptor failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if err := s.appendBusinessEvent(dir, "acceptor_run", map[string]any{
		"canonical_id": req.CanonicalID,
		"verdict":      status,
	}); err != nil {
		log.Printf("server: business event append failed dir=%s err=%v", dir, err)
	}
	if status != "pass" {
		writeJSON(w, http.StatusOK, map[string]any{
			"canonical_id": req.CanonicalID,
			"stage":        "builder_done",
			"status":       status,
			"checks":       checks,
		})
		return
	}
	// Independent audit leg: the deterministic acceptor alone is no longer
	// sufficient. A second agent from a different adapter family reviews the
	// builder output; fail-visible on every failure path.
	builderVersion, _ := latestVersionDir(dir, "builder")
	audit, auditErr := s.runAuditLeg(r.Context(), dir, req.CanonicalID, builderVersion)
	if auditErr != nil {
		log.Printf("server: business audit leg failed canonical=%s err=%v", req.CanonicalID, auditErr)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  auditErr.Error(),
			"stage":  "builder_done",
			"status": status,
			"checks": checks,
		})
		return
	}
	if audit.Verdict != "pass" {
		writeJSON(w, http.StatusOK, map[string]any{
			"canonical_id": req.CanonicalID,
			"stage":        "builder_done",
			"status":       status,
			"checks":       checks,
			"audit":        audit,
		})
		return
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "accepted"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id": req.CanonicalID,
		"stage":        "accepted",
		"status":       status,
		"checks":       checks,
		"audit":        audit,
	})
}

// zipEntry copies baseDir/rel into the archive under zipName. The resolved
// path must stay inside baseDir: declared deliverable paths are untrusted.
func zipEntry(writer *zip.Writer, baseDir, rel, zipName string) error {
	base, err := filepath.Abs(baseDir)
	if err != nil {
		return err
	}
	full, err := filepath.Abs(filepath.Join(baseDir, rel))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(full, base+string(filepath.Separator)) {
		return fmt.Errorf("declared path escapes %s: %s", baseDir, rel)
	}
	info, err := os.Lstat(full)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("declared path is a symlink: %s", rel)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("declared path is not a regular file: %s", rel)
	}
	resolvedBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	resolvedFull, err := filepath.EvalSymlinks(full)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(resolvedFull, resolvedBase+string(filepath.Separator)) {
		return fmt.Errorf("declared path resolves outside %s: %s", baseDir, rel)
	}
	file, err := os.Open(full)
	if err != nil {
		return err
	}
	defer file.Close()
	entry, err := writer.Create(filepath.ToSlash(zipName))
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, file)
	return err
}

// buildDeliveryPackage writes the employer-facing package: the deliverable
// contract with its declared files plus the bilingual summaries — never the
// builder's run.log transcript — and the latest acceptor report appended.
func buildDeliveryPackage(builderDir, acceptorReportDir, destPath string) error {
	manifest, err := os.ReadFile(filepath.Join(builderDir, "deliverables.json"))
	if err != nil {
		return fmt.Errorf("read deliverables.json: %w", err)
	}
	var decl struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(manifest, &decl); err != nil {
		return fmt.Errorf("parse deliverables.json: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()
	writer := zip.NewWriter(out)
	entries := append([]string{"deliverables.json", "summary.en.md", "summary.zh.md"}, decl.Files...)
	for _, rel := range entries {
		if rel == "run.log" {
			continue
		}
		if err := zipEntry(writer, builderDir, rel, rel); err != nil {
			writer.Close()
			return err
		}
	}
	if acceptorReportDir != "" {
		for _, name := range []string{"report.json", "report.en.md", "report.zh.md"} {
			if _, err := os.Stat(filepath.Join(acceptorReportDir, name)); err != nil {
				continue
			}
			if err := zipEntry(writer, acceptorReportDir, name, name); err != nil {
				writer.Close()
				return err
			}
		}
	}
	return writer.Close()
}

// latestVersionDir picks the highest vNNN directory inside roleDir.
func latestVersionDir(projectDir, roleDir string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(projectDir, roleDir))
	if err != nil {
		return "", err
	}
	best := ""
	bestNum := -1
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(e.Name(), "v%d", &n); err == nil && n > bestNum {
			bestNum = n
			best = e.Name()
		}
	}
	if best == "" {
		return "", fmt.Errorf("no version directory under %s", roleDir)
	}
	return best, nil
}

// handleTeamBusinessDeliveryBuild packages the latest Builder version plus
// the acceptance report into delivery/vNNN/package.zip. No external call.
func (s *Server) handleTeamBusinessDeliveryBuild(w http.ResponseWriter, r *http.Request) {
	var req businessCanonicalOnlyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "delivery.build")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Audit gate first: a failed audit report names the real blocker even
	// when the audit fail already pulled the stage back to builder_done.
	if err := s.requireAuditPassed(w, req.CanonicalID); err != nil {
		return
	}
	if stage != "accepted" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery build requires accepted (Acceptor pass), current stage: " + stage})
		return
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project dir missing"})
		return
	}
	builderVersion, err := latestVersionDir(dir, "builder")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	acceptorVersion, err := latestVersionDir(dir, "acceptor")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "acceptor report missing: " + err.Error()})
		return
	}
	deliveryVersion := nextBusinessVersion(dir, "delivery")
	packagePath := filepath.Join(dir, "delivery", deliveryVersion, "package.zip")
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "delivery.build"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err := buildDeliveryPackage(filepath.Join(dir, "builder", builderVersion), filepath.Join(dir, "acceptor", acceptorVersion), packagePath); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "package builder output: " + err.Error()})
		return
	}
	if err := s.appendBusinessEvent(dir, "delivery_built", map[string]any{
		"canonical_id":    req.CanonicalID,
		"builder_version": builderVersion,
		"package":         packagePath,
	}); err != nil {
		log.Printf("server: business event append failed dir=%s err=%v", dir, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id":    req.CanonicalID,
		"package":         packagePath,
		"builder_version": builderVersion,
	})
}

func deliveryPackageSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func pendingDeliveryFacts(packageSHA256 string) DeliveryFacts {
	return DeliveryFacts{
		MessageStatus:          "unknown",
		PackageSHA256:          packageSHA256,
		FormalSubmissionStatus: "unverified",
		VerificationStatus:     "verification_required",
		VerificationOwner:      "local_operator",
		VerificationDueAt:      time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
	}
}

func validFormalDeliveryEvidence(canonicalID string, evidence formalDeliveryEvidence) bool {
	projectID, ok := freelancerProjectID(canonicalID)
	if !ok || evidence.ProjectID != fmt.Sprintf("%d", projectID) {
		return false
	}
	if strings.TrimSpace(evidence.MilestoneID) == "" || strings.TrimSpace(evidence.SubmissionID) == "" {
		return false
	}
	switch strings.TrimSpace(evidence.Status) {
	case "submitted", "uploaded", "delivered":
	default:
		return false
	}
	validatedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(evidence.ValidatedAt))
	if err != nil || validatedAt.After(time.Now().UTC().Add(5*time.Minute)) {
		return false
	}
	return strings.TrimSpace(evidence.ValidatedBy) != "" && strings.TrimSpace(evidence.ValidationBasis) != ""
}

func deliveryIntegrityFailure(canonicalID, reason string) DeliveryFacts {
	log.Printf("server: business delivery evidence integrity failure canonical=%s reason=%s", canonicalID, reason)
	return DeliveryFacts{
		MessageStatus:          "unknown",
		FormalSubmissionStatus: "unverified",
		VerificationStatus:     "evidence_integrity_error",
		VerificationOwner:      "local_operator",
		EvidenceIntegrityError: reason,
	}
}

func (s *Server) readBusinessDeliveryFacts(dir string) (DeliveryFacts, error) {
	version, err := latestVersionDir(dir, "delivery")
	if err != nil {
		return DeliveryFacts{}, err
	}
	factsPath := filepath.Join(dir, "delivery", version, "facts.json")
	file, err := os.Open(factsPath)
	if err != nil {
		return DeliveryFacts{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var facts DeliveryFacts
	if err := decoder.Decode(&facts); err != nil {
		return DeliveryFacts{}, fmt.Errorf("delivery facts malformed")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return DeliveryFacts{}, fmt.Errorf("delivery facts trailing data")
	}
	return facts, nil
}

func (s *Server) resolveBusinessDelivery(canonicalID string) (string, DeliveryFacts, bool) {
	stage, _, found, err := s.readBusinessProjectRecord(canonicalID)
	if err != nil || !found || (stage != "delivery_verification" && stage != "delivered") {
		return stage, DeliveryFacts{}, false
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, canonicalID)
	if !ok {
		return stage, deliveryIntegrityFailure(canonicalID, "project_directory_missing"), true
	}
	version, err := latestVersionDir(dir, "delivery")
	if err != nil {
		return "delivery_verification", deliveryIntegrityFailure(canonicalID, "delivery_version_missing"), true
	}
	deliveryDir := filepath.Join(dir, "delivery", version)
	factsPath := filepath.Join(deliveryDir, "facts.json")
	factsData, factsErr := os.ReadFile(factsPath)
	var facts DeliveryFacts
	factsPresent := factsErr == nil
	if factsPresent {
		if err := json.Unmarshal(factsData, &facts); err != nil {
			return "delivery_verification", deliveryIntegrityFailure(canonicalID, "facts_malformed"), true
		}
	} else if !os.IsNotExist(factsErr) {
		return "delivery_verification", deliveryIntegrityFailure(canonicalID, "facts_unreadable"), true
	}
	packageSHA256, err := deliveryPackageSHA256(filepath.Join(deliveryDir, "package.zip"))
	if err != nil {
		return "delivery_verification", deliveryIntegrityFailure(canonicalID, "package_unreadable"), true
	}
	if factsPresent && facts.PackageSHA256 != "" && facts.PackageSHA256 != packageSHA256 {
		return "delivery_verification", deliveryIntegrityFailure(canonicalID, "package_hash_mismatch"), true
	}
	facts.PackageSHA256 = packageSHA256
	if facts.MessageStatus == "" {
		facts.MessageStatus = "unknown"
		receiptData, err := os.ReadFile(filepath.Join(deliveryDir, "receipt.json"))
		if err == nil {
			var receipt freelancerapi.MessageReceipt
			if json.Unmarshal(receiptData, &receipt) != nil || receipt.MessageID <= 0 {
				return "delivery_verification", deliveryIntegrityFailure(canonicalID, "receipt_malformed"), true
			}
			facts.MessageStatus = "sent"
			facts.MessageID = receipt.MessageID
		} else if !os.IsNotExist(err) {
			return "delivery_verification", deliveryIntegrityFailure(canonicalID, "receipt_unreadable"), true
		}
	}
	facts.FormalSubmissionStatus = "unverified"
	facts.VerificationStatus = "verification_required"
	if stage == "delivered" && !factsPresent {
		facts.VerificationStatus = "historical_review_required"
	}
	proofData, err := os.ReadFile(filepath.Join(deliveryDir, "formal_submission.json"))
	if err == nil {
		var proof formalDeliveryEvidence
		if json.Unmarshal(proofData, &proof) != nil {
			return "delivery_verification", deliveryIntegrityFailure(canonicalID, "formal_evidence_malformed"), true
		}
		if validFormalDeliveryEvidence(canonicalID, proof) {
			log.Printf("server: local formal delivery declaration remains unverified canonical=%s", canonicalID)
		}
	} else if !os.IsNotExist(err) {
		return "delivery_verification", deliveryIntegrityFailure(canonicalID, "formal_evidence_unreadable"), true
	}
	return "delivery_verification", facts, true
}

// handleTeamBusinessDeliveryConfirm sends an employer notification only.
// Formal delivery remains unverified until independently validated evidence
// binds a project and milestone to a formal submission.
func (s *Server) handleTeamBusinessDeliveryConfirm(w http.ResponseWriter, r *http.Request) {
	var req businessDeliveryConfirmRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if !req.Confirmed {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "confirm_required: delivery to the employer needs an explicit confirmation"})
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message required"})
		return
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "delivery.notify")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	accountUnlock, err := s.acquireBusinessAccountLock("freelancer:authenticated-user")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	defer accountUnlock()
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "accepted" && stage != "delivery_verification" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery confirm requires accepted, current stage: " + stage})
		return
	}
	if err := s.requireAuditPassed(w, req.CanonicalID); err != nil {
		return
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project dir missing"})
		return
	}
	if _, factsErr := s.readBusinessDeliveryFacts(dir); factsErr == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery_notification_unresolved: reconcile existing message outcome before any new notification"})
		return
	} else if !os.IsNotExist(factsErr) && !strings.Contains(factsErr.Error(), "no version directory") {
		log.Printf("server: business delivery facts preflight failed canonical=%s err=%v", req.CanonicalID, factsErr)
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery_notification_unresolved: existing evidence is unreadable"})
		return
	}
	// Gate on a real built package: confirming without one would write a
	// receipt into a fresh delivery version dir that carries no package.zip.
	deliveryVersion, err := latestVersionDir(dir, "delivery")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery confirm requires a built package (run delivery build first)"})
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "delivery", deliveryVersion, "package.zip")); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery confirm requires a built package (run delivery build first)"})
		return
	}
	packageSHA256, err := deliveryPackageSHA256(filepath.Join(dir, "delivery", deliveryVersion, "package.zip"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "delivery package hash failed: " + err.Error()})
		return
	}
	projectID, ok := freelancerProjectID(req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "delivery requires an API lead with a numeric project id"})
		return
	}
	client, err := newFreelancerClient(s)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	facts := pendingDeliveryFacts(packageSHA256)
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "delivery.notify"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err := osWriteBusinessFile(filepath.Join(dir, "delivery", deliveryVersion), "", "facts.json", facts); err != nil {
		log.Printf("server: business delivery pending facts write failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "message pending state could not be recorded: " + err.Error()})
		return
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "delivery_verification"); err != nil {
		log.Printf("server: business delivery pending stage write failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "message pending stage could not be recorded: " + err.Error()})
		return
	}
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "delivery.notify"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	receipt, err := client.SendMessage(r.Context(), projectID, req.Message)
	if err == nil && receipt.MessageID > 0 {
		facts.MessageStatus = "sent"
		facts.MessageID = receipt.MessageID
	}
	if err := osWriteBusinessFile(filepath.Join(dir, "delivery", deliveryVersion), "", "facts.json", facts); err != nil {
		log.Printf("server: business delivery facts write failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "message outcome could not be recorded: " + err.Error()})
		return
	}
	if err != nil || receipt.MessageID <= 0 {
		if err == nil {
			err = fmt.Errorf("invalid message receipt")
		}
		log.Printf("server: business delivery notification outcome unknown canonical=%s err=%v", req.CanonicalID, err)
		_ = s.appendBusinessEvent(dir, "delivery_notification_unknown", map[string]any{"canonical_id": req.CanonicalID, "error": err.Error()})
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "stage": "delivery_verification", "notification_only": true})
		return
	}
	if err := osWriteBusinessFile(filepath.Join(dir, "delivery", deliveryVersion), "", "receipt.json", receipt); err != nil {
		log.Printf("server: business delivery receipt write failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "message sent but receipt record failed: " + err.Error()})
		return
	}
	_ = s.appendBusinessEvent(dir, "delivery_notification_sent", map[string]any{"canonical_id": req.CanonicalID, "notification_only": true})
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id":      req.CanonicalID,
		"stage":             "delivery_verification",
		"message_id":        receipt.MessageID,
		"notification_only": true,
	})
}

// handleTeamBusinessClose permits employer acceptance only with verified
// formal delivery evidence. Manual close is a local operator disposition.
func (s *Server) handleTeamBusinessClose(w http.ResponseWriter, r *http.Request) {
	var req businessCloseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	outcome := strings.TrimSpace(req.Outcome)
	if outcome != "employer_accepted" && outcome != "manual" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "outcome must be employer_accepted or manual"})
		return
	}
	if outcome == "manual" && strings.TrimSpace(req.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reason required for manual close"})
		return
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "business.close")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "delivered" && stage != "delivery_verification" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "close requires delivery evidence, current stage: " + stage})
		return
	}
	_, facts, found := s.resolveBusinessDelivery(req.CanonicalID)
	if !found {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery facts unavailable; formal_delivery_verification_required"})
		return
	}
	if outcome == "employer_accepted" && (facts.FormalSubmissionStatus != "verified" || facts.VerificationStatus != "verified") {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "formal_delivery_verification_required"})
		return
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project dir missing"})
		return
	}
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "business.close"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "closed"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	payload := map[string]any{"canonical_id": req.CanonicalID, "outcome": outcome, "local_disposition": outcome == "manual"}
	if req.Reason != "" {
		payload["reason"] = req.Reason
	}
	if err := s.appendBusinessEvent(dir, "closed", payload); err != nil {
		log.Printf("server: business event append failed dir=%s err=%v", dir, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"canonical_id": req.CanonicalID, "stage": "closed", "local_disposition": outcome == "manual"})
}
