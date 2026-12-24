package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/dahai80/fusion-console/internal/server/freelancerapi"
)

type bidOperation struct {
	ID                string                         `json:"operation_id"`
	CanonicalID       string                         `json:"canonical_id"`
	ProjectID         int64                          `json:"project_id"`
	State             string                         `json:"state"`
	CreatedAt         string                         `json:"created_at"`
	UpdatedAt         string                         `json:"updated_at"`
	ApprovedBy        string                         `json:"approved_by"`
	AccountID         string                         `json:"account_id"`
	Payload           freelancerapi.BidRequest       `json:"payload"`
	PayloadSHA256     string                         `json:"payload_sha256"`
	Preflight         freelancerapi.ProjectPreflight `json:"preflight"`
	PreflightSHA256   string                         `json:"preflight_sha256"`
	OwnershipEvidence string                         `json:"ownership_evidence"`
	ContractEvidence  string                         `json:"contract_evidence"`
	Owner             string                         `json:"owner,omitempty"`
	ReconcileDueAt    string                         `json:"reconcile_due_at,omitempty"`
	BidID             int64                          `json:"bid_id,omitempty"`
	SettledAt         string                         `json:"settled_at,omitempty"`
}

func newBidOperationID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	data[6] = (data[6] & 0x0f) | 0x40
	data[8] = (data[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(data)
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32], nil
}

func bidDigest(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func writeBidOperation(dir string, operation *bidOperation) error {
	operation.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return osWriteBusinessFile(dir, filepath.Join("bid", "operations", operation.ID), "operation.json", operation)
}

func readBidOperations(dir string) ([]bidOperation, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "bid", "operations"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var operations []bidOperation
	for _, entry := range entries {
		if !entry.IsDir() {
			return nil, fmt.Errorf("invalid bid operation entry")
		}
		data, err := os.ReadFile(filepath.Join(dir, "bid", "operations", entry.Name(), "operation.json"))
		if err != nil {
			return nil, fmt.Errorf("bid operation read failed: %w", err)
		}
		var operation bidOperation
		if err := json.Unmarshal(data, &operation); err != nil {
			return nil, fmt.Errorf("bid operation decode failed: %w", err)
		}
		if operation.ID != entry.Name() || operation.CanonicalID == "" {
			return nil, fmt.Errorf("bid operation identity mismatch")
		}
		operations = append(operations, operation)
	}
	sort.Slice(operations, func(i, j int) bool { return operations[i].CreatedAt < operations[j].CreatedAt })
	return operations, nil
}

func activeBidOperation(dir, canonicalID string) (*bidOperation, error) {
	if err := pruneAbortedBidOperations(dir); err != nil {
		return nil, err
	}
	operations, err := readBidOperations(dir)
	if err != nil {
		return nil, err
	}
	for i := range operations {
		operation := &operations[i]
		if operation.CanonicalID != canonicalID {
			return nil, fmt.Errorf("bid operation canonical mismatch")
		}
		switch operation.State {
		case "reserved", "preflight_check":
			operation.State = "aborted_preflight"
			if err := writeBidOperation(dir, operation); err != nil {
				return nil, err
			}
			log.Printf("server: recovered pre-dispatch bid operation as aborted operation=%s", operation.ID)
			continue
		case "dispatch_started":
			operation.State = "manual_verify"
			operation.Owner = operation.ApprovedBy
			operation.ReconcileDueAt = time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339)
			if err := writeBidOperation(dir, operation); err != nil {
				return nil, err
			}
			return operation, nil
		case "manual_verify":
			return operation, nil
		case "succeeded":
			return nil, fmt.Errorf("bid_already_submitted")
		}
	}
	return nil, nil
}

func pruneAbortedBidOperations(dir string) error {
	operations, err := readBidOperations(dir)
	if err != nil {
		return err
	}
	var newest *bidOperation
	for i := range operations {
		if operations[i].State == "aborted_preflight" {
			newest = &operations[i]
		}
	}
	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	for i := range operations {
		operation := &operations[i]
		if operation.State != "aborted_preflight" {
			continue
		}
		createdAt, err := time.Parse(time.RFC3339, operation.CreatedAt)
		if err != nil {
			return fmt.Errorf("invalid aborted operation timestamp: %w", err)
		}
		if newest != nil && operation.ID == newest.ID {
			continue
		}
		if createdAt.After(cutoff) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, "bid", "operations", operation.ID)); err != nil {
			return fmt.Errorf("prune aborted bid operation: %w", err)
		}
		log.Printf("server: pruned expired pre-dispatch bid operation operation=%s", operation.ID)
	}
	return nil
}

func abortBidPreflight(dir string, operation *bidOperation, reason string) {
	operation.State = "aborted_preflight"
	if err := writeBidOperation(dir, operation); err != nil {
		log.Printf("server: bid preflight abort persistence failed operation=%s err=%v", operation.ID, err)
	}
	log.Printf("server: bid preflight blocked operation=%s reason=%s", operation.ID, reason)
}

func markBidManualVerify(dir string, operation *bidOperation) error {
	operation.State = "manual_verify"
	operation.Owner = operation.ApprovedBy
	operation.ReconcileDueAt = time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339)
	return writeBidOperation(dir, operation)
}

func reconcileBidOperation(dir, canonicalID string, receipt freelancerapi.BidReceipt) (*bidOperation, error) {
	if receipt.BidID <= 0 {
		return nil, fmt.Errorf("positive bid id required")
	}
	operations, err := readBidOperations(dir)
	if err != nil {
		return nil, err
	}
	for i := range operations {
		operation := &operations[i]
		if operation.CanonicalID != canonicalID || operation.State != "manual_verify" {
			continue
		}
		if operation.BidID > 0 && operation.BidID != receipt.BidID {
			return nil, fmt.Errorf("receipt does not match bid reservation")
		}
		operation.BidID = receipt.BidID
		operation.State = "succeeded"
		operation.SettledAt = time.Now().UTC().Format(time.RFC3339)
		if err := writeBidOperation(dir, operation); err != nil {
			return nil, err
		}
		return operation, nil
	}
	return nil, fmt.Errorf("manual_verify operation missing")
}
