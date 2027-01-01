package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/server/freelancerapi"
)

// newFreelancerClient is the injection seam for tests; production resolves
// the real token (env then keychain) against the official API base.
var newFreelancerClient = func(s *Server) (*freelancerapi.Client, error) {
	token := freelancerapi.ResolveToken(nil)
	if token == "" {
		return nil, fmt.Errorf("freelancer api token not configured (set FREELANCER_OAUTH_TOKEN or the keychain entry)")
	}
	return &freelancerapi.Client{BaseURL: freelancerAPIBaseURL, Token: token}, nil
}

// freelancerAPIBaseURL is the official Freelancer public API endpoint.
const freelancerAPIBaseURL = "https://www.freelancer.com"

type businessBidRequest struct {
	CanonicalID         string   `json:"canonical_id"`
	Approved            bool     `json:"approved"`
	ApprovedBy          string   `json:"approved_by"`
	Amount              *float64 `json:"amount"`
	DurationDays        *int64   `json:"duration_days"`
	Pitch               string   `json:"pitch"`
	EstimatedCost       *float64 `json:"estimated_cost"`
	MilestonePercentage *int64   `json:"milestone_percentage"`
}

type businessAwardCheckRequest struct {
	CanonicalID string `json:"canonical_id"`
	BidID       int64  `json:"bid_id,omitempty"`
}

// freelancerProjectID extracts the numeric project id from an API-canonical
// lead id. Email-only leads carry no project id and cannot be bid on yet.
func freelancerProjectID(canonicalID string) (int64, bool) {
	if !strings.HasPrefix(canonicalID, "freelancer:") {
		return 0, false
	}
	raw := strings.TrimPrefix(canonicalID, "freelancer:")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// handleTeamBusinessBid submits one real Freelancer bid. Hard gates: the
// request must carry approved=true for THIS canonical id, the lead must sit
// at quote_drafted, and the Freelancer call must succeed before any stage
// change is recorded.
func (s *Server) handleTeamBusinessBid(w http.ResponseWriter, r *http.Request) {
	var req businessBidRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if !req.Approved {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "approval_required: every bid needs explicit per-project human approval"})
		return
	}
	if strings.TrimSpace(req.ApprovedBy) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "approved_by required"})
		return
	}
	if req.Amount == nil || *req.Amount <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "amount must be > 0"})
		return
	}
	if req.DurationDays == nil || *req.DurationDays <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "duration_days must be > 0"})
		return
	}
	if strings.TrimSpace(req.Pitch) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pitch required"})
		return
	}
	projectID, ok := freelancerProjectID(req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bid requires an API lead with a numeric project id"})
		return
	}
	// Freelancer requires milestone_percentage on every bid; default 50 when
	// the caller omits it so legacy payloads still bid sanely.
	milestone := int64(50)
	if req.MilestonePercentage != nil {
		milestone = *req.MilestonePercentage
	}
	if milestone < 0 || milestone > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "milestone_percentage must be between 0 and 100"})
		return
	}
	const accountID = "freelancer:authenticated-user"
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", accountID, "bid.submit")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	unlock, err := s.lockBusinessAccountChecked(accountID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	defer unlock()
	lease, _, err = s.readBusinessOwnershipState("freelancer_account", accountID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err := s.validateBusinessOwnership(lease, BusinessLease{}, "freelancer_account", accountID); err != nil {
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
	if stage != "quote_drafted" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "lead must be quote_drafted to bid, current stage: " + stage})
		return
	}
	title := s.businessLeadTitle(req.CanonicalID)
	dir, err := s.ensureBusinessProject(req.CanonicalID, title, "quote_drafted")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	client, err := newFreelancerClient(s)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if active, activeErr := activeBidOperation(dir, req.CanonicalID); activeErr != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": activeErr.Error()})
		return
	} else if active != nil {
		if active.State == "manual_verify" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "manual_verify_required: previous bid outcome is unresolved"})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "bid operation already active"})
		return
	}
	payload := freelancerapi.BidRequest{
		ProjectID:           projectID,
		Amount:              *req.Amount,
		PeriodDays:          int(*req.DurationDays),
		MilestonePercentage: int(milestone),
		Description:         req.Pitch,
	}
	operationID, err := newBidOperationID()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	operation := &bidOperation{
		ID:                operationID,
		CanonicalID:       req.CanonicalID,
		ProjectID:         projectID,
		State:             "reserved",
		CreatedAt:         time.Now().UTC().Format(time.RFC3339),
		ApprovedBy:        strings.TrimSpace(req.ApprovedBy),
		AccountID:         accountID,
		Payload:           payload,
		OwnershipEvidence: "business-execution-guard:bid.submit",
		ContractEvidence:  "quote_drafted",
	}
	operation.PayloadSHA256, err = bidDigest(payload)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := writeBidOperation(dir, operation); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	operation.State = "preflight_check"
	if err := writeBidOperation(dir, operation); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	preflight, preflightErr := client.ProjectPreflight(r.Context(), projectID)
	if preflightErr != nil {
		abortBidPreflight(dir, operation, "project_read_failed")
		if isFreelancerProjectMissing(preflightErr) {
			// A 404 at read time means the project no longer exists
			// upstream: retire the lead instead of failing on every retry.
			s.autoRejectPreflightLead(w, req.CanonicalID, "upstream project missing: "+preflightErr.Error())
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "current project preflight failed: " + preflightErr.Error()})
		return
	}
	if err := preflight.ValidateForBid(); err != nil {
		abortBidPreflight(dir, operation, "project_not_biddable")
		if isFreelancerProjectUnbiddable(err) {
			// closed / deleted upstream can never return to open: retire
			// the lead so it leaves the active queue.
			s.autoRejectPreflightLead(w, req.CanonicalID, "upstream project not biddable: "+err.Error())
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	missing, missErr := client.MissingBidSkills(r.Context(), projectID)
	if missErr != nil {
		abortBidPreflight(dir, operation, "skill_read_failed")
		log.Printf("server: business skill pre-check failed canonical=%s err=%v", req.CanonicalID, missErr)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "skill pre-check failed: " + missErr.Error()})
		return
	}
	if len(missing) > 0 {
		profile, pErr := client.ProfileJobs(r.Context())
		if pErr == nil {
			if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "profile.skills.update"); err != nil {
				abortBidPreflight(dir, operation, "ownership_denied")
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
				return
			}
			added, removed, swapErr := client.SwapBidSkills(r.Context(), missing, profile)
			if swapErr != nil {
				abortBidPreflight(dir, operation, "skill_swap_failed")
				log.Printf("server: business profile skill swap failed canonical=%s err=%v", req.CanonicalID, swapErr)
			} else {
				log.Printf("server: business profile skills swapped canonical=%s added=%v removed=%v", req.CanonicalID, added, removed)
				if evErr := s.appendBusinessEvent(dir, "profile_skills_swapped", map[string]any{
					"canonical_id":   req.CanonicalID,
					"added_skills":   added,
					"removed_skills": removed,
				}); evErr != nil {
					log.Printf("server: business event append failed dir=%s err=%v", dir, evErr)
				}
				if still, cErr := client.MissingBidSkills(r.Context(), projectID); cErr == nil {
					missing = still
				} else {
					abortBidPreflight(dir, operation, "skill_recheck_failed")
					writeJSON(w, http.StatusBadGateway, map[string]string{"error": "skill recheck failed: " + cErr.Error()})
					return
				}
			}
		} else {
			abortBidPreflight(dir, operation, "profile_read_failed")
			log.Printf("server: business profile read failed before swap canonical=%s err=%v", req.CanonicalID, pErr)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "skill pre-check failed: " + pErr.Error()})
			return
		}
	}
	if len(missing) > 0 {
		abortBidPreflight(dir, operation, "missing_skills")
		names := make([]string, len(missing))
		for i, j := range missing {
			names[i] = j.Name
		}
		msg := fmt.Sprintf("profile missing required skills: %s (auto-swap failed or insufficient droppable skills; fix on Freelancer before bidding)", strings.Join(names, ", "))
		log.Printf("server: business bid blocked by skill pre-check canonical=%s err=%s", req.CanonicalID, msg)
		if evErr := s.appendBusinessEvent(dir, "bid_blocked_skills", map[string]any{
			"canonical_id": req.CanonicalID,
			"error":        msg,
		}); evErr != nil {
			log.Printf("server: business event append failed dir=%s err=%v", dir, evErr)
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	preflight, preflightErr = client.ProjectPreflight(r.Context(), projectID)
	if preflightErr != nil {
		abortBidPreflight(dir, operation, "final_project_read_failed")
		if isFreelancerProjectMissing(preflightErr) {
			s.autoRejectPreflightLead(w, req.CanonicalID, "upstream project missing: "+preflightErr.Error())
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "final project preflight failed: " + preflightErr.Error()})
		return
	}
	if err := preflight.ValidateForBid(); err != nil {
		abortBidPreflight(dir, operation, "final_project_not_biddable")
		if isFreelancerProjectUnbiddable(err) {
			s.autoRejectPreflightLead(w, req.CanonicalID, "upstream project not biddable: "+err.Error())
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "final project preflight rejected bid: " + err.Error()})
		return
	}
	operation.Preflight = preflight
	operation.PreflightSHA256, err = bidDigest(preflight)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "bid.submit"); err != nil {
		abortBidPreflight(dir, operation, "ownership_denied")
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	operation.State = "dispatch_started"
	if err := writeBidOperation(dir, operation); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	receipt, err := client.SubmitBid(r.Context(), payload)
	if err != nil {
		if markErr := markBidManualVerify(dir, operation); markErr != nil {
			log.Printf("server: bid manual verification persistence failed operation=%s err=%v", operation.ID, markErr)
		}
		log.Printf("server: business bid submit failed canonical=%s err=%v", req.CanonicalID, err)
		if evErr := s.appendBusinessEvent(dir, "bid_failed", map[string]any{
			"canonical_id": req.CanonicalID,
			"error":        err.Error(),
		}); evErr != nil {
			log.Printf("server: business event append failed dir=%s err=%v", dir, evErr)
		}
		// A project deleted upstream can never be bid on again: retire the
		// lead immediately so it leaves the active queue instead of failing
		// on every retry.
		if strings.Contains(err.Error(), "PROJECT_DELETED") || strings.Contains(err.Error(), "has been deleted") {
			if delErr := s.autoRejectBusinessLead(req.CanonicalID, "system", "upstream project deleted: "+err.Error()); delErr != nil {
				log.Printf("server: business auto-reject after PROJECT_DELETED failed canonical=%s err=%v", req.CanonicalID, delErr)
			}
		}
		// Writes are not retried and the outcome is not reconciled: after a
		// failure the bid may still have landed upstream. Say so instead of
		// inviting a silent double-bid on retry.
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error() + " (bid outcome unknown: check Freelancer before retrying)"})
		return
	}
	if receipt.BidID <= 0 {
		if markErr := markBidManualVerify(dir, operation); markErr != nil {
			log.Printf("server: bid missing receipt persistence failed operation=%s err=%v", operation.ID, markErr)
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "bid outcome unknown: missing positive bid id"})
		return
	}
	operation.BidID = receipt.BidID
	if err := osWriteBusinessFile(dir, "bid", "receipt.json", receipt); err != nil {
		if markErr := markBidManualVerify(dir, operation); markErr != nil {
			log.Printf("server: bid receipt recovery persistence failed operation=%s err=%v", operation.ID, markErr)
		}
		log.Printf("server: business receipt write failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "bid receipt persistence failed: " + err.Error()})
		return
	}
	operation.State = "succeeded"
	operation.SettledAt = time.Now().UTC().Format(time.RFC3339)
	if err := writeBidOperation(dir, operation); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "bid submitted but operation persistence failed: " + err.Error()})
		return
	}
	if err := osWriteBusinessFile(dir, "bid", "pitch.txt", req.Pitch); err != nil {
		log.Printf("server: business pitch write failed canonical=%s err=%v", req.CanonicalID, err)
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "bid_submitted"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "bid submitted but stage record failed: " + err.Error()})
		return
	}
	bidEvent := map[string]any{
		"canonical_id":  req.CanonicalID,
		"bid_id":        receipt.BidID,
		"amount":        *req.Amount,
		"duration_days": *req.DurationDays,
		"approved_by":   req.ApprovedBy,
	}
	if req.EstimatedCost != nil {
		bidEvent["estimated_cost"] = *req.EstimatedCost
	}
	if err := s.appendBusinessEvent(dir, "bid_submitted", bidEvent); err != nil {
		log.Printf("server: business event append failed dir=%s err=%v", dir, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id": req.CanonicalID,
		"stage":        "bid_submitted",
		"bid_id":       receipt.BidID,
		"status":       receipt.Status,
	})
}

// handleTeamBusinessAwardCheck reads the real bid status from Freelancer.
// Only an awarded status moves the stage; everything else stays visible
// without mutating state.
func (s *Server) handleTeamBusinessAwardCheck(w http.ResponseWriter, r *http.Request) {
	var req businessAwardCheckRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "bid_submitted" && stage != "quote_drafted" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "award check requires bid_submitted or unresolved quote_drafted, current stage: " + stage})
		return
	}
	receipt := readBusinessBidReceipt(s.cfg.Server.DataDir, req.CanonicalID)
	if receipt != nil && receipt.BidID <= 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "bid receipt has no positive bid id"})
		return
	}
	manualOperation := (*bidOperation)(nil)
	if receipt == nil && req.BidID > 0 && stage == "quote_drafted" {
		dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
		if !ok {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "manual_verify operation missing"})
			return
		}
		operations, err := readBidOperations(dir)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		for i := range operations {
			operation := &operations[i]
			if operation.CanonicalID == req.CanonicalID && operation.State == "manual_verify" {
				manualOperation = operation
			}
		}
		if manualOperation == nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "manual_verify operation missing"})
			return
		}
		if manualOperation.BidID > 0 && manualOperation.BidID != req.BidID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "official bid does not match operation reservation"})
			return
		}
	}
	if receipt == nil && manualOperation == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "positive bid_id required for manual verification"})
		return
	}
	bidID := req.BidID
	if receipt != nil {
		bidID = receipt.BidID
		if req.BidID > 0 && req.BidID != bidID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "bid id does not match persisted receipt"})
			return
		}
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "bid.reconcile")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	unlock, err := s.lockBusinessAccountChecked("freelancer:authenticated-user")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	defer unlock()
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "bid.reconcile"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err = s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "bid_submitted" && stage != "quote_drafted" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "award check requires bid_submitted or unresolved quote_drafted, current stage: " + stage})
		return
	}
	receipt = readBusinessBidReceipt(s.cfg.Server.DataDir, req.CanonicalID)
	if receipt != nil && receipt.BidID <= 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "bid receipt has no positive bid id"})
		return
	}
	manualOperation = nil
	if receipt == nil && req.BidID > 0 && stage == "quote_drafted" {
		dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
		if !ok {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "manual_verify operation missing"})
			return
		}
		operations, err := readBidOperations(dir)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		for i := range operations {
			operation := &operations[i]
			if operation.CanonicalID == req.CanonicalID && operation.State == "manual_verify" {
				manualOperation = operation
			}
		}
		if manualOperation == nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "manual_verify operation missing"})
			return
		}
		if manualOperation.BidID > 0 && manualOperation.BidID != req.BidID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "official bid does not match operation reservation"})
			return
		}
	}
	if receipt == nil && manualOperation == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "positive bid_id required for manual verification"})
		return
	}
	bidID = req.BidID
	if receipt != nil {
		bidID = receipt.BidID
		if req.BidID > 0 && req.BidID != bidID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "bid id does not match persisted receipt"})
			return
		}
	}
	client, err := newFreelancerClient(s)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	live, err := client.BidStatus(r.Context(), bidID)
	if err != nil {
		log.Printf("server: business award check failed canonical=%s err=%v", req.CanonicalID, err)
		if strings.Contains(err.Error(), "PROJECT_DELETED") || strings.Contains(err.Error(), "has been deleted") {
			if delErr := s.autoRejectBusinessLead(req.CanonicalID, "system", "upstream project deleted: "+err.Error()); delErr != nil {
				log.Printf("server: business auto-reject after PROJECT_DELETED failed canonical=%s err=%v", req.CanonicalID, delErr)
			}
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	title := s.businessLeadTitle(req.CanonicalID)
	dir, err := s.ensureBusinessProject(req.CanonicalID, title, "bid_submitted")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if live.BidID != bidID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "bid status id does not match reservation"})
		return
	}
	if manualOperation != nil && live.ProjectID != manualOperation.ProjectID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "official bid does not match reserved project"})
		return
	}
	if manualOperation != nil {
		manualOperation.BidID = live.BidID
		if err := writeBidOperation(dir, manualOperation); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reconciled operation reservation persistence failed: " + err.Error()})
			return
		}
		if err := osWriteBusinessFile(dir, "bid", "receipt.json", live); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reconciled receipt persistence failed: " + err.Error()})
			return
		}
	}
	if manualOperation != nil {
		settled, err := reconcileBidOperation(dir, req.CanonicalID, live)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		manualOperation = settled
	}
	if stage == "quote_drafted" {
		if err := s.setBusinessProjectStage(req.CanonicalID, dir, "bid_submitted"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reconciled stage persistence failed: " + err.Error()})
			return
		}
		operationID := ""
		if manualOperation != nil {
			operationID = manualOperation.ID
		}
		if err := s.appendBusinessEvent(dir, "bid_reconciled", map[string]any{
			"canonical_id": req.CanonicalID,
			"operation_id": operationID,
			"bid_id":       live.BidID,
			"bid_status":   live.Status,
		}); err != nil {
			log.Printf("server: business reconciliation event append failed dir=%s err=%v", dir, err)
		}
		log.Printf("server: business bid reconciled from official read canonical=%s operation=%s", req.CanonicalID, operationID)
	}
	if live.Status != "awarded" {
		if err := s.appendBusinessEvent(dir, "award_check", map[string]any{
			"canonical_id": req.CanonicalID,
			"bid_status":   live.Status,
		}); err != nil {
			log.Printf("server: business event append failed dir=%s err=%v", dir, err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"canonical_id": req.CanonicalID,
			"stage":        "bid_submitted",
			"bid_status":   live.Status,
		})
		return
	}
	if err := osWriteBusinessFile(dir, "award", "api_receipt.json", live); err != nil {
		log.Printf("server: business award evidence write failed canonical=%s err=%v", req.CanonicalID, err)
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "awarded"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "awarded but stage record failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id": req.CanonicalID,
		"stage":        "awarded",
		"bid_status":   live.Status,
	})
}

// businessLeadTitle looks up the lead title from scout evidence so the
// project work directory name carries a readable slug. Falls back to the
// canonical id when the title is unavailable.
func (s *Server) businessLeadTitle(canonicalID string) string {
	data, err := os.ReadFile(filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl"))
	if err != nil {
		return strings.ReplaceAll(canonicalID, ":", "_")
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			continue
		}
		if id, _ := record["canonical_id"].(string); id == canonicalID {
			if title := strings.TrimSpace(businessText(record["title"], 300)); title != "" {
				return title
			}
		}
	}
	return strings.ReplaceAll(canonicalID, ":", "_")
}

// osWriteBusinessFile writes a role artifact file (mode 0600, atomic via
// temp+rename) under the project work directory.
func osWriteBusinessFile(projectDir, roleDir, name string, value any) error {
	if err := os.MkdirAll(filepath.Join(projectDir, roleDir), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "    ")
	if err != nil {
		return err
	}
	target := filepath.Join(projectDir, roleDir, name)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// findBusinessProjectDir locates the project work directory for a canonical
// id by scanning project.json records (directory names carry a slug that
// is not derivable without the title).
func findBusinessProjectDir(consoleDir, canonicalID string) (string, bool) {
	root := projectRoot(consoleDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, e.Name(), "project.json"))
		if err != nil {
			continue
		}
		var st businessProjectState
		if err := json.Unmarshal(data, &st); err != nil {
			continue
		}
		if st.CanonicalID == canonicalID {
			return filepath.Join(root, e.Name()), true
		}
	}
	return "", false
}

// readBusinessBidReceipt loads the stored bid receipt for a lead.
func readBusinessBidReceipt(consoleDir, canonicalID string) *struct {
	BidID  int64           `json:"bid_id"`
	Status string          `json:"status"`
	Raw    json.RawMessage `json:"raw"`
} {
	dir, ok := findBusinessProjectDir(consoleDir, canonicalID)
	if !ok {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "bid", "receipt.json"))
	if err != nil {
		return nil
	}
	var out struct {
		BidID  int64           `json:"bid_id"`
		Status string          `json:"status"`
		Raw    json.RawMessage `json:"raw"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		log.Printf("server: business bid receipt unreadable canonical=%s err=%v", canonicalID, err)
		return nil
	}
	return &out
}

// autoRejectBusinessLead retires a lead after an upstream terminal condition
// (deleted project): archive current artifacts, write the reject tombstone,
// and flip the project stage to rejected. Best-effort — callers log failures.
// handleTeamBusinessBidQueueRefresh sweeps the pre-bid queue (analyzed and
// quote_drafted leads) against the Freelancer API and retires leads whose
// upstream project is closed, deleted or missing. One operator click
// replaces one failed bid attempt per stale lead.
func (s *Server) handleTeamBusinessBidQueueRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Team string `json:"team"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Team != freelancerBusinessTeam {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "business workbench unavailable for this team"})
		return
	}
	client, err := newFreelancerClient(s)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	type rejectedLead struct {
		CanonicalID string `json:"canonical_id"`
		Reason      string `json:"reason"`
	}
	out := struct {
		Team          string         `json:"team"`
		Checked       int            `json:"checked"`
		Open          int            `json:"open"`
		QuotesDrafted int            `json:"quotes_drafted"`
		Rejected      []rejectedLead `json:"rejected"`
		Errors        []string       `json:"errors,omitempty"`
	}{Team: req.Team, Rejected: []rejectedLead{}}
	// Sweep every page of the projection: pre-bid leads may sit beyond the
	// first 100. The sweep pushes every pre-bid lead forward so leads only
	// ever rest at the Bidder queue (quote_drafted) or a terminal stage:
	// scouted leads are analyzed, analyzed leads get their quote drafted or
	// are rejected when the analyst said skip, and leads whose upstream
	// project died are retired.
	type sweepLead struct {
		CanonicalID string
		Stage       string
		Budget      json.RawMessage
		Currency    *string
	}
	var sweep []sweepLead
	for offset := 0; ; {
		// The sweep reads the unfiltered projection: leads hidden by the
		// operator view filter must still be retired, not left invisible.
		projection := readTeamBusinessProjection(s.cfg.Server.DataDir, s.businessLeadRecords(), offset, businessLeadLimitMax, "", s.resolveBusinessDelivery)
		for _, lead := range projection.Leads {
			sweep = append(sweep, sweepLead{CanonicalID: lead.CanonicalID, Stage: lead.Stage, Budget: lead.Budget, Currency: lead.Currency})
		}
		if !projection.Truncated || len(projection.Leads) == 0 {
			break
		}
		offset += len(projection.Leads)
	}

	// Phase 0: operator budget rule. Leads below the minimum budget ceiling
	// are auto-rejected without analysis, preflight, or any Freelancer write.
	filters := s.businessBudgetRule()
	budgetRejected := map[string]bool{}
	if filters.MinBudgetMax != nil {
		reason := fmt.Sprintf("budget ceiling below operator minimum %g USD", *filters.MinBudgetMax)
		for _, l := range sweep {
			if l.Stage != "scouted" && l.Stage != "analyzed" && l.Stage != "quote_drafted" {
				continue
			}
			if !filters.budgetBelow(l.Budget, l.Currency) {
				continue
			}
			if cur, err := s.businessLeadStageFor(l.CanonicalID); err == nil && cur == "rejected" {
				continue
			}
			mu := s.businessLeadLock(l.CanonicalID)
			mu.Lock()
			rejectErr := s.autoRejectBusinessLead(l.CanonicalID, "system", reason)
			mu.Unlock()
			if rejectErr != nil {
				out.Errors = append(out.Errors, l.CanonicalID+": "+rejectErr.Error())
				continue
			}
			log.Printf("server: business queue refresh retired lead canonical=%s reason=%s", l.CanonicalID, reason)
			out.Rejected = append(out.Rejected, rejectedLead{CanonicalID: l.CanonicalID, Reason: reason})
			budgetRejected[l.CanonicalID] = true
		}
	}

	// Phase 1: analyze scouted leads (same batch cap as the advance route).
	scouted := []string{}
	for _, l := range sweep {
		if l.Stage == "scouted" && !budgetRejected[l.CanonicalID] {
			scouted = append(scouted, l.CanonicalID)
		}
	}
	if len(scouted) > 0 {
		if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
			// Daemon mode: lead.analyze owns the whole analyst leg (scoring,
			// quote draft, quote_drafted transition). Bounded four-lead worker
			// group, batch cap 25, deterministic error order; skip verdicts
			// retire the lead exactly like the legacy phase-2 pass.
			batch := scouted
			if len(batch) > 25 {
				batch = batch[:25]
				out.Errors = append(out.Errors, fmt.Sprintf("scouted backlog is %d; analyzed the first 25 this pass", len(scouted)))
			}
			results := make([]leadAnalyzeResult, len(batch))
			fails := make([]error, len(batch))
			sem := make(chan struct{}, 4)
			var wg sync.WaitGroup
			for i, id := range batch {
				wg.Add(1)
				go func(i int, id string) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					results[i], fails[i] = s.analyzeBusinessLeadDaemon(r.Context(), id)
				}(i, id)
			}
			wg.Wait()
			for i, id := range batch {
				if fails[i] != nil {
					out.Errors = append(out.Errors, id+": "+fails[i].Error())
					continue
				}
				if results[i].Recommendation == "skip" {
					mu := s.businessLeadLock(id)
					mu.Lock()
					rejErr := s.autoRejectBusinessLead(id, "system", "analyst recommendation skip (weak fit, no quote suggestion)")
					mu.Unlock()
					if rejErr != nil {
						out.Errors = append(out.Errors, id+": "+rejErr.Error())
						continue
					}
					out.Rejected = append(out.Rejected, rejectedLead{CanonicalID: id, Reason: "analyst recommendation skip (weak fit, no quote suggestion)"})
					log.Printf("server: business queue refresh daemon skipped lead canonical=%s", id)
					continue
				}
				log.Printf("server: business queue refresh daemon analyzed canonical=%s tier=%s", id, results[i].FitTier)
			}
		} else if scriptDir := locateBusinessScriptDir(); scriptDir == "" {
			out.Errors = append(out.Errors, "analyst script directory unavailable; scouted leads left unanalyzed")
		} else {
			batch := scouted
			if len(batch) > 25 {
				batch = batch[:25]
				out.Errors = append(out.Errors, fmt.Sprintf("scouted backlog is %d; analyzed the first 25 this pass", len(scouted)))
			}
			args := []string{filepath.Join(scriptDir, "freelancer_analyst.py"), "--data-root", filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis")}
			for _, id := range batch {
				args = append(args, "--lead-id", id)
			}
			ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
			stdout, stderr, runErr := s.runBusinessScript(ctx, args[0], args[1:]...)
			cancel()
			if runErr != nil {
				log.Printf("server: business queue refresh analyst failed: %v stderr=%s", runErr, strings.TrimSpace(stderr))
				out.Errors = append(out.Errors, "analyst run failed: "+strings.TrimSpace(stderr))
			} else {
				var summary struct {
					Written []struct {
						CanonicalID string `json:"canonical_id"`
					} `json:"written"`
				}
				if parseErr := json.Unmarshal([]byte(stdout), &summary); parseErr != nil {
					out.Errors = append(out.Errors, "analyst output unreadable: "+parseErr.Error())
				}
				log.Printf("server: business queue refresh analyzed scouted=%d written=%d", len(batch), len(summary.Written))
			}
		}
	}

	// Phase 2: per-lead forward pass with fresh stages.
	for _, l := range sweep {
		if budgetRejected[l.CanonicalID] {
			continue
		}
		stage, stageErr := s.businessLeadStageFor(l.CanonicalID)
		if stageErr != nil || (stage != "analyzed" && stage != "quote_drafted") {
			continue
		}
		projectID, convErr := strconv.ParseInt(strings.TrimPrefix(l.CanonicalID, "freelancer:"), 10, 64)
		if convErr != nil || projectID <= 0 {
			continue
		}
		out.Checked++
		preflight, preflightErr := client.ProjectPreflight(r.Context(), projectID)
		var verdict string
		switch {
		case preflightErr != nil:
			if !isFreelancerProjectMissing(preflightErr) {
				out.Errors = append(out.Errors, l.CanonicalID+": "+preflightErr.Error())
				continue
			}
			verdict = "upstream project missing: " + preflightErr.Error()
		default:
			if validateErr := preflight.ValidateForBid(); validateErr != nil {
				if !isFreelancerProjectUnbiddable(validateErr) {
					out.Errors = append(out.Errors, l.CanonicalID+": "+validateErr.Error())
					continue
				}
				verdict = "upstream project not biddable: " + validateErr.Error()
			}
		}
		if verdict == "" {
			// Project is live. Analyzed leads move forward: the analyst's
			// skip recommendation rejects the lead, otherwise the quote
			// suggestion becomes a draft (idempotent) and the lead lands
			// in the Bidder queue.
			if stage == "analyzed" {
				analysis := readBusinessAnalysis(s.cfg.Server.DataDir, l.CanonicalID)
				if analysis != nil && analysis.Recommendation != nil && *analysis.Recommendation == "skip" {
					verdict = "analyst recommendation skip (weak fit, no quote suggestion)"
				} else {
					mu := s.businessLeadLock(l.CanonicalID)
					mu.Lock()
					drafted, draftErr := draftBusinessQuoteFromAnalysis(s.cfg.Server.DataDir, l.CanonicalID)
					mu.Unlock()
					if draftErr != nil {
						out.Errors = append(out.Errors, l.CanonicalID+": quote draft failed: "+draftErr.Error())
					} else if drafted {
						// Cutover: mirror the drafted quote into stage.put so
						// daemon-mode projections see quote_drafted.
						if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
							base, baseOK := businessArtifactBasename(l.CanonicalID)
							if !baseOK {
								out.QuotesDrafted++
								continue
							}
							quotePath := filepath.Join(s.cfg.Server.DataDir, "business-team", "quotes", base+".json")
							quoteBytes, readErr := os.ReadFile(quotePath)
							if readErr == nil {
								if err := s.domainFactory.stagePut(l.CanonicalID, "quote_drafted", nil, json.RawMessage(quoteBytes), nil); err != nil {
									out.Errors = append(out.Errors, l.CanonicalID+": stage.put quote_drafted failed: "+err.Error())
									continue
								}
							}
						}
						out.QuotesDrafted++
						log.Printf("server: business queue refresh auto-drafted quote canonical=%s", l.CanonicalID)
					}
					out.Open++
					continue
				}
			} else {
				out.Open++
				continue
			}
		}
		mu := s.businessLeadLock(l.CanonicalID)
		mu.Lock()
		rejectErr := s.autoRejectBusinessLead(l.CanonicalID, "system", verdict)
		mu.Unlock()
		if rejectErr != nil {
			out.Errors = append(out.Errors, l.CanonicalID+": "+rejectErr.Error())
			continue
		}
		log.Printf("server: business queue refresh retired lead canonical=%s reason=%s", l.CanonicalID, verdict)
		out.Rejected = append(out.Rejected, rejectedLead{CanonicalID: l.CanonicalID, Reason: verdict})
	}
	writeJSON(w, http.StatusOK, out)
}

// isFreelancerProjectMissing reports whether a preflight transport error
// means the project no longer exists upstream (Freelancer REST 404).
func isFreelancerProjectMissing(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "404") || strings.Contains(msg, "NOT_FOUND") || strings.Contains(msg, "Object doesn't exist")
}

// isFreelancerProjectUnbiddable reports whether a validation error is a
// terminal upstream state that can never return to biddable. Only these
// statuses retire a lead automatically; transient states like "frozen"
// fail visible without touching lead state.
func isFreelancerProjectUnbiddable(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "project deleted") {
		return true
	}
	for _, terminal := range []string{`"closed"`, `"completed"`, `"cancelled"`, `"expired"`, `"archived"`} {
		if strings.Contains(msg, terminal) {
			return true
		}
	}
	return false
}

// autoRejectPreflightLead retires a lead whose upstream project is gone and
// answers the bid request with an operator-readable 409.
func (s *Server) autoRejectPreflightLead(w http.ResponseWriter, canonicalID, reason string) {
	if rejectErr := s.autoRejectBusinessLead(canonicalID, "system", reason); rejectErr != nil {
		log.Printf("server: business auto-reject after preflight failed canonical=%s err=%v", canonicalID, rejectErr)
	}
	writeJSON(w, http.StatusConflict, map[string]string{
		"error": "This project is no longer open on Freelancer and the lead was moved to rejected. Reason: " + reason,
	})
}

func (s *Server) autoRejectBusinessLead(canonicalID, rejectedBy, reason string) error {
	stage, stageErr := s.businessLeadStageFor(canonicalID)
	if stageErr != nil {
		return stageErr
	}
	if stage == "rejected" {
		return nil
	}
	if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
		// Daemon mode: the domain-factory store is the stage authority. Build
		// the rejection payload in memory, keep the history audit, and
		// stage.put — the legacy mirror writes (rejected/ tombstone,
		// projects/ stage overwrite) stay local-mode only (2026-12-29
		// mirror retirement).
		body, version, err := buildBusinessRejection(canonicalID, rejectedBy, reason, stage, "")
		if err != nil {
			return err
		}
		if err := writeBusinessRejectAudit(s.cfg.Server.DataDir, canonicalID, body, version); err != nil {
			return err
		}
		if err := s.domainFactory.stagePut(canonicalID, "rejected", nil, nil, json.RawMessage(body)); err != nil {
			return fmt.Errorf("stage.put rejected failed: %w", err)
		}
		log.Printf("server: business lead auto-rejected canonical=%s stage=%s reason=%s (daemon mode)", canonicalID, stage, reason)
		return nil
	}
	version, err := archiveBusinessArtifacts(s.cfg.Server.DataDir, canonicalID)
	if err != nil {
		return err
	}
	if version == "" {
		version = "v001"
	}
	if err := writeBusinessRejectTombstone(s.cfg.Server.DataDir, canonicalID, rejectedBy, reason, stage, version); err != nil {
		return err
	}
	if dir, found := findBusinessProjectDir(s.cfg.Server.DataDir, canonicalID); found {
		if err := s.setBusinessProjectStage(canonicalID, dir, "rejected"); err != nil {
			return err
		}
	}
	log.Printf("server: business lead auto-rejected canonical=%s stage=%s reason=%s", canonicalID, stage, reason)
	return nil
}

// businessBudgetRejectPass retires every pre-bid lead whose USD budget
// ceiling sits under the operator budget minimum (filters.json). It is
// purely local — no Freelancer call, no analyst run — so the watcher can
// run it on every pass and at startup without network dependency.
// Returns the number of leads retired this pass.
func (s *Server) businessBudgetRejectPass() int {
	filters := s.businessBudgetRule()
	if filters.MinBudgetMax == nil {
		return 0
	}
	reason := fmt.Sprintf("budget ceiling below operator minimum %g USD", *filters.MinBudgetMax)
	rejected := 0
	for offset := 0; ; {
		projection := readTeamBusinessProjection(s.cfg.Server.DataDir, s.businessLeadRecords(), offset, businessLeadLimitMax, "", s.resolveBusinessDelivery)
		for _, lead := range projection.Leads {
			if lead.Stage != "scouted" && lead.Stage != "analyzed" && lead.Stage != "quote_drafted" {
				continue
			}
			if !filters.budgetBelow(lead.Budget, lead.Currency) {
				continue
			}
			if cur, err := s.businessLeadStageFor(lead.CanonicalID); err == nil && cur == "rejected" {
				continue
			}
			mu := s.businessLeadLock(lead.CanonicalID)
			mu.Lock()
			rejectErr := s.autoRejectBusinessLead(lead.CanonicalID, "system", reason)
			mu.Unlock()
			if rejectErr != nil {
				log.Printf("server: business budget reject failed canonical=%s err=%v", lead.CanonicalID, rejectErr)
				continue
			}
			log.Printf("server: business budget pass retired lead canonical=%s reason=%s", lead.CanonicalID, reason)
			rejected++
		}
		if !projection.Truncated || len(projection.Leads) == 0 {
			break
		}
		offset += len(projection.Leads)
	}
	return rejected
}

// localBudgetFilter is the console-side view of the operator budget rule.
// The rule's authority is the domain-factory filters.json (2026-12-28 boundary
// ruling); the queue sweep evaluation stays console-side until the watcher
// itself migrates to the integration layer.
type localBudgetFilter struct {
	MinBudgetMax *float64
}

// businessBudgetRule reads the operator filter from the domain-factory lead
// store. Daemon down or unset means no rule: the sweep never auto-rejects
// on a filter it cannot see.
func (s *Server) businessBudgetRule() localBudgetFilter {
	if s.domainFactory == nil {
		return localBudgetFilter{}
	}
	res, err := s.domainFactory.filterGet()
	if err != nil {
		log.Printf("server: business budget rule read failed, sweep skips auto-reject: %v", err)
		return localBudgetFilter{}
	}
	return localBudgetFilter{MinBudgetMax: res.MinBudgetMax}
}

// budgetBelow reports whether a lead's USD budget ceiling sits under the
// operator minimum. Non-USD and budget-less leads are never below.
func (f localBudgetFilter) budgetBelow(budget json.RawMessage, currency *string) bool {
	if f.MinBudgetMax == nil {
		return false
	}
	cur := ""
	if currency != nil {
		cur = strings.ToUpper(strings.TrimSpace(*currency))
	}
	if cur != "" && cur != "USD" {
		return false
	}
	if len(budget) == 0 {
		return false
	}
	var parsed struct {
		Maximum *float64 `json:"maximum"`
	}
	if err := json.Unmarshal(budget, &parsed); err != nil || parsed.Maximum == nil {
		return false
	}
	return *parsed.Maximum < *f.MinBudgetMax
}
