package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

const (
	businessOwnershipPublisher = "fusion-console"
	businessDefaultLeaseTTL    = 7 * 24 * time.Hour
)

var businessSafeResourcePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

var writeBusinessOwnershipAtomicForTest = writeBusinessOwnershipAtomic

type BusinessLease struct {
	ResourceType string   `json:"resource_type"`
	ResourceKey  string   `json:"resource_key"`
	Owner        string   `json:"owner"`
	Epoch        uint64   `json:"epoch"`
	LeaseUntil   int64    `json:"lease_until"`
	Status       string   `json:"status"`
	Warnings     []string `json:"-"`
}

type BusinessOwnershipClaim struct {
	ResourceType string
	ResourceKey  string
	Owner        string
	Epoch        uint64
	TTL          time.Duration
}

type BusinessOwnershipRenew = BusinessOwnershipClaim

type BusinessOwnershipRevoke struct {
	ResourceType string
	ResourceKey  string
	Owner        string
	Epoch        uint64
}

type BusinessOwnershipError struct {
	Code string
}

func (e *BusinessOwnershipError) Error() string { return e.Code }

type businessOwnershipFloor struct {
	ResourceType string `json:"resource_type"`
	ResourceKey  string `json:"resource_key"`
	EpochFloor   uint64 `json:"epoch_floor"`
	Status       string `json:"status"`
	Manager      string `json:"manager"`
}

type businessOwnershipLock struct {
	mu sync.Mutex
}

func ownershipError(code string) error { return &BusinessOwnershipError{Code: code} }

func businessOwnershipPaths(dataDir, resourceType, resourceKey string) (string, string) {
	root := filepath.Join(dataDir, "business-team", "ownership", resourceType)
	return filepath.Join(root, resourceKey+".json"), filepath.Join(root, resourceKey+".state.json")
}

func validBusinessOwnershipResource(resourceType, resourceKey string) bool {
	return resourceType == "freelancer_account" && businessSafeResourcePattern.MatchString(resourceType) && businessSafeResourcePattern.MatchString(resourceKey) && resourceKey != "." && resourceKey != ".."
}

func (s *Server) businessOwnershipSnapshot(resourceType, resourceKey string) (BusinessLease, error) {
	if s.businessOwnershipNow == nil || s.cfg == nil || strings.TrimSpace(s.cfg.Server.DataDir) == "" {
		return BusinessLease{}, ownershipError("ownership_unavailable")
	}
	if !validBusinessOwnershipResource(resourceType, resourceKey) {
		return BusinessLease{}, ownershipError("ownership_resource_invalid")
	}
	unlock, err := lockBusinessOwnershipSidecar(s.cfg.Server.DataDir, resourceType, resourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	defer unlock()
	lease, _, err := s.readBusinessOwnershipState(resourceType, resourceKey)
	return lease, err
}

func (s *Server) readBusinessOwnershipState(resourceType, resourceKey string) (BusinessLease, businessOwnershipFloor, error) {
	floor, err := s.readBusinessOwnershipFloor(resourceType, resourceKey)
	if err != nil {
		return BusinessLease{}, floor, err
	}
	lease, err := s.readBusinessOwnershipRecord(resourceType, resourceKey)
	if err != nil {
		return BusinessLease{}, floor, err
	}
	if lease.ResourceType == "" {
		if floor.Status == "revoked" {
			return lease, floor, ownershipError("ownership_revoked")
		}
		return lease, floor, ownershipError("ownership_missing")
	}
	if floor.ResourceType == "" || floor.EpochFloor == 0 {
		return lease, floor, ownershipError("ownership_malformed")
	}
	if floor.ResourceType != resourceType || floor.ResourceKey != resourceKey {
		return lease, floor, ownershipError("ownership_mismatch")
	}
	if lease.Epoch == 0 {
		return lease, floor, ownershipError("ownership_epoch_invalid")
	}
	if lease.ResourceType != resourceType || lease.ResourceKey != resourceKey || lease.Owner != businessOwnershipPublisher {
		return lease, floor, ownershipError("ownership_mismatch")
	}
	if lease.Epoch < floor.EpochFloor {
		return lease, floor, ownershipError("ownership_epoch_rollback")
	}
	if floor.Status == "revoked" {
		return lease, floor, ownershipError("ownership_revoked")
	}
	if floor.Status != "active" {
		return lease, floor, ownershipError("ownership_not_active")
	}
	return lease, floor, nil
}

func (s *Server) readBusinessOwnershipRecord(resourceType, resourceKey string) (BusinessLease, error) {
	path, _ := businessOwnershipPaths(s.cfg.Server.DataDir, resourceType, resourceKey)
	var lease BusinessLease
	err := readBusinessOwnershipJSON(path, &lease)
	return lease, err
}

func (s *Server) readBusinessOwnershipFloor(resourceType, resourceKey string) (businessOwnershipFloor, error) {
	_, path := businessOwnershipPaths(s.cfg.Server.DataDir, resourceType, resourceKey)
	var floor businessOwnershipFloor
	err := readBusinessOwnershipJSON(path, &floor)
	return floor, err
}

func readBusinessOwnershipJSON(path string, target any) error {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return ownershipError("ownership_malformed")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ownershipError("ownership_malformed")
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return ownershipError("ownership_malformed")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ownershipError("ownership_malformed")
	}
	return nil
}

func (s *Server) validateBusinessOwnership(lease, snapshot BusinessLease, resourceType, resourceKey string) error {
	if lease.Epoch == 0 {
		return ownershipError("ownership_epoch_invalid")
	}
	if lease.ResourceType != resourceType || lease.ResourceKey != resourceKey || lease.Owner != businessOwnershipPublisher {
		return ownershipError("ownership_mismatch")
	}
	if snapshot.Epoch != 0 && snapshot.Epoch != lease.Epoch {
		return ownershipError("ownership_epoch_changed")
	}
	if lease.LeaseUntil <= s.businessOwnershipNow().UTC().Unix() {
		return ownershipError("ownership_expired")
	}
	if lease.Status != "active" {
		return ownershipError("ownership_not_active")
	}
	return nil
}

func (s *Server) requireBusinessOwnership(ctx context.Context, resourceType, resourceKey, action string) (BusinessLease, error) {
	if err := ctx.Err(); err != nil {
		return BusinessLease{}, ownershipError("ownership_context_cancelled")
	}
	if s.businessOwnershipNow == nil || s.cfg == nil || !validBusinessOwnershipResource(resourceType, resourceKey) {
		return BusinessLease{}, ownershipError("ownership_resource_invalid")
	}
	unlock, err := lockBusinessOwnershipSidecar(s.cfg.Server.DataDir, resourceType, resourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	defer unlock()
	lease, _, err := s.readBusinessOwnershipState(resourceType, resourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	if err := s.validateBusinessOwnership(lease, BusinessLease{}, resourceType, resourceKey); err != nil {
		return BusinessLease{}, err
	}
	log.Printf("server: business ownership accepted resource=%s/%s epoch=%d action=%s", resourceType, resourceKey, lease.Epoch, action)
	return lease, nil
}

func (s *Server) guardBusinessExecution(ctx context.Context, resourceType, resourceKey, action string) error {
	_, err := s.requireBusinessOwnership(ctx, resourceType, resourceKey, action)
	return err
}

func (s *Server) guardBusinessExecutionSnapshot(ctx context.Context, snapshot BusinessLease, action string) error {
	if err := ctx.Err(); err != nil {
		return ownershipError("ownership_context_cancelled")
	}
	if s.businessOwnershipNow == nil || s.cfg == nil || !validBusinessOwnershipResource(snapshot.ResourceType, snapshot.ResourceKey) {
		return ownershipError("ownership_resource_invalid")
	}
	lease, _, err := s.readBusinessOwnershipState(snapshot.ResourceType, snapshot.ResourceKey)
	if err != nil {
		return err
	}
	return s.validateBusinessOwnership(lease, snapshot, snapshot.ResourceType, snapshot.ResourceKey)
}

func (s *Server) claimBusinessOwnership(request BusinessOwnershipClaim) (BusinessLease, error) {
	if err := s.validateBusinessOwnershipMutation(request); err != nil {
		return BusinessLease{}, err
	}
	unlock, err := lockBusinessOwnershipSidecar(s.cfg.Server.DataDir, request.ResourceType, request.ResourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	defer unlock()
	floor, err := s.readBusinessOwnershipFloor(request.ResourceType, request.ResourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	if request.Epoch <= floor.EpochFloor {
		return BusinessLease{}, ownershipError("ownership_epoch_rollback")
	}
	if floor.Status == "active" {
		lease, readErr := s.readBusinessOwnershipRecord(request.ResourceType, request.ResourceKey)
		if readErr != nil {
			return BusinessLease{}, readErr
		}
		if lease.Epoch == floor.EpochFloor && lease.Status == "active" && lease.LeaseUntil > s.businessOwnershipNow().Unix() {
			return BusinessLease{}, ownershipError("ownership_already_claimed")
		}
		if lease.Epoch != floor.EpochFloor {
			log.Printf("server: business ownership torn state repair resource=%s/%s floor_epoch=%d lease_epoch=%d new_epoch=%d", request.ResourceType, request.ResourceKey, floor.EpochFloor, lease.Epoch, request.Epoch)
		}
	}
	lease, err := s.newBusinessOwnershipLease(request)
	if err != nil {
		return BusinessLease{}, err
	}
	if err := s.persistBusinessOwnership(lease, request.Owner); err != nil {
		return BusinessLease{}, err
	}
	log.Printf("server: business ownership claimed resource=%s/%s epoch=%d", request.ResourceType, request.ResourceKey, request.Epoch)
	return lease, nil
}

func (s *Server) renewBusinessOwnership(request BusinessOwnershipRenew) (BusinessLease, error) {
	return s.updateBusinessOwnership(request, "renew")
}

func (s *Server) revokeBusinessOwnership(request BusinessOwnershipRevoke) (BusinessLease, error) {
	return s.updateBusinessOwnership(BusinessOwnershipClaim{ResourceType: request.ResourceType, ResourceKey: request.ResourceKey, Owner: request.Owner, Epoch: request.Epoch}, "revoke")
}

func (s *Server) validateBusinessOwnershipMutation(request BusinessOwnershipClaim) error {
	if s.businessOwnershipNow == nil || s.cfg == nil || strings.TrimSpace(s.cfg.Server.DataDir) == "" {
		return ownershipError("ownership_unavailable")
	}
	if !validBusinessOwnershipResource(request.ResourceType, request.ResourceKey) || !businessSafeResourcePattern.MatchString(request.Owner) {
		return ownershipError("ownership_resource_invalid")
	}
	if request.Epoch == 0 {
		return ownershipError("ownership_epoch_invalid")
	}
	return nil
}

func (s *Server) newBusinessOwnershipLease(request BusinessOwnershipClaim) (BusinessLease, error) {
	ttl := request.TTL
	if ttl == 0 {
		ttl = businessDefaultLeaseTTL
	}
	now := s.businessOwnershipNow().UTC()
	leaseUntil := now.Add(ttl).Unix()
	if ttl <= 0 || leaseUntil <= now.Unix() {
		return BusinessLease{}, ownershipError("ownership_ttl_invalid")
	}
	return BusinessLease{ResourceType: request.ResourceType, ResourceKey: request.ResourceKey, Owner: businessOwnershipPublisher, Epoch: request.Epoch, LeaseUntil: leaseUntil, Status: "active"}, nil
}

func (s *Server) updateBusinessOwnership(request BusinessOwnershipClaim, operation string) (BusinessLease, error) {
	if err := s.validateBusinessOwnershipMutation(request); err != nil {
		return BusinessLease{}, err
	}
	unlock, err := lockBusinessOwnershipSidecar(s.cfg.Server.DataDir, request.ResourceType, request.ResourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	defer unlock()
	floor, err := s.readBusinessOwnershipFloor(request.ResourceType, request.ResourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	lease, err := s.readBusinessOwnershipRecord(request.ResourceType, request.ResourceKey)
	if err != nil {
		return BusinessLease{}, err
	}
	if lease.ResourceType == "" {
		return BusinessLease{}, ownershipError("ownership_missing")
	}
	if lease.ResourceType != request.ResourceType || lease.ResourceKey != request.ResourceKey || lease.Owner != businessOwnershipPublisher || floor.Manager != request.Owner {
		return BusinessLease{}, ownershipError("ownership_mismatch")
	}
	if request.Epoch != floor.EpochFloor || lease.Epoch != request.Epoch {
		if request.Epoch < floor.EpochFloor {
			return BusinessLease{}, ownershipError("ownership_epoch_rollback")
		}
		return BusinessLease{}, ownershipError("ownership_mismatch")
	}
	if floor.Status != "active" || lease.Status != "active" {
		return BusinessLease{}, ownershipError("ownership_not_active")
	}
	if operation == "renew" {
		lease, err = s.newBusinessOwnershipLease(request)
		if err != nil {
			return BusinessLease{}, err
		}
	} else {
		lease.Status = "revoked"
	}
	if err := s.persistBusinessOwnership(lease, request.Owner); err != nil {
		return BusinessLease{}, err
	}
	log.Printf("server: business ownership %s resource=%s/%s epoch=%d", operation, request.ResourceType, request.ResourceKey, request.Epoch)
	return lease, nil
}

func (s *Server) persistBusinessOwnership(lease BusinessLease, manager string) error {
	leasePath, floorPath := businessOwnershipPaths(s.cfg.Server.DataDir, lease.ResourceType, lease.ResourceKey)
	if err := os.MkdirAll(filepath.Dir(leasePath), 0o700); err != nil {
		return ownershipError("ownership_io_error")
	}
	floor := businessOwnershipFloor{ResourceType: lease.ResourceType, ResourceKey: lease.ResourceKey, EpochFloor: lease.Epoch, Status: lease.Status, Manager: manager}
	if err := writeBusinessOwnershipAtomicForTest(floorPath, floor); err != nil {
		return err
	}
	return writeBusinessOwnershipAtomicForTest(leasePath, lease)
}

func writeBusinessOwnershipAtomic(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return ownershipError("ownership_io_error")
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".ownership-*.tmp")
	if err != nil {
		return ownershipError("ownership_io_error")
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return ownershipError("ownership_io_error")
	}
	if _, err := temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return ownershipError("ownership_io_error")
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return ownershipError("ownership_io_error")
	}
	if err := temp.Close(); err != nil {
		return ownershipError("ownership_io_error")
	}
	if err := os.Rename(name, path); err != nil {
		return ownershipError("ownership_io_error")
	}
	return nil
}

func lockBusinessOwnershipSidecar(dataDir, resourceType, resourceKey string) (func(), error) {
	if strings.TrimSpace(dataDir) == "" || !validBusinessOwnershipResource(resourceType, resourceKey) {
		return nil, ownershipError("ownership_resource_invalid")
	}
	_, statePath := businessOwnershipPaths(dataDir, resourceType, resourceKey)
	lockPath := statePath + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, ownershipError("ownership_lock_unavailable")
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, ownershipError("ownership_lock_unavailable")
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return nil, ownershipError("ownership_lock_unavailable")
	}
	if err := lockBusinessOwnershipFile(file); err != nil {
		file.Close()
		return nil, ownershipError("ownership_lock_unavailable")
	}
	return func() {
		_ = unlockBusinessOwnershipFile(file)
		_ = file.Close()
	}, nil
}

func lockBusinessOwnershipFile(file *os.File) error {
	return lockBusinessOwnershipPlatformFile(file)
}

func unlockBusinessOwnershipFile(file *os.File) error {
	return unlockBusinessOwnershipPlatformFile(file)
}

func ManageBusinessOwnership(dataDir, operation string, request BusinessOwnershipClaim, now func() time.Time) (BusinessLease, error) {
	s := &Server{cfg: &config.Config{Server: config.ServerConfig{DataDir: dataDir}}, businessOwnershipNow: now}
	switch operation {
	case "claim":
		return s.claimBusinessOwnership(request)
	case "renew":
		return s.renewBusinessOwnership(request)
	case "revoke":
		return s.revokeBusinessOwnership(BusinessOwnershipRevoke{ResourceType: request.ResourceType, ResourceKey: request.ResourceKey, Owner: request.Owner, Epoch: request.Epoch})
	case "status":
		if !validBusinessOwnershipResource(request.ResourceType, request.ResourceKey) {
			return BusinessLease{}, ownershipError("ownership_resource_invalid")
		}
		unlock, err := lockBusinessOwnershipSidecar(dataDir, request.ResourceType, request.ResourceKey)
		if err != nil {
			return BusinessLease{}, err
		}
		defer unlock()
		lease, err := s.readBusinessOwnershipRecord(request.ResourceType, request.ResourceKey)
		if err != nil {
			return BusinessLease{}, err
		}
		if lease.ResourceType == "" {
			return BusinessLease{}, ownershipError("ownership_missing")
		}
		return s.withBusinessOwnershipWarnings(lease), nil
	default:
		return BusinessLease{}, ownershipError("ownership_operation_invalid")
	}
}

func (s *Server) BusinessOwnershipStatus(ctx context.Context, resourceType, resourceKey string) (BusinessLease, error) {
	return ManageBusinessOwnership(s.cfg.Server.DataDir, "status", BusinessOwnershipClaim{ResourceType: resourceType, ResourceKey: resourceKey}, s.businessOwnershipNow)
}

func (s *Server) withBusinessOwnershipWarnings(lease BusinessLease) BusinessLease {
	remaining := time.Unix(lease.LeaseUntil, 0).Sub(s.businessOwnershipNow().UTC())
	lease.Warnings = nil
	if lease.Status == "active" && remaining > 0 && remaining <= 48*time.Hour {
		lease.Warnings = append(lease.Warnings, "renew_within_48h")
	}
	if lease.Status == "active" && remaining > 0 && remaining <= 24*time.Hour {
		lease.Warnings = append(lease.Warnings, "renew_within_24h")
	}
	return lease
}

func (s *Server) lockBusinessAccountChecked(accountID string) (func(), error) {
	if accountID == "" {
		accountID = "default"
	}
	s.businessAccountLocksMu.Lock()
	lock := s.businessAccountLocks[accountID]
	if lock == nil {
		lock = &businessOwnershipLock{}
		s.businessAccountLocks[accountID] = lock
	}
	s.businessAccountLocksMu.Unlock()
	lock.mu.Lock()
	unlock, err := lockBusinessAccount(accountID, s.cfg.Server.DataDir)
	if err != nil {
		lock.mu.Unlock()
		return nil, err
	}
	return func() {
		unlock()
		lock.mu.Unlock()
	}, nil
}

// acquireBusinessAccountLock serializes account-level mutations while
// retaining the pre-validated ownership lease for snapshot rechecks. The
// caller must already hold a valid lease; this combines the in-process mutex
// and cross-process sidecar lock and fails closed on lock errors.
func (s *Server) acquireBusinessAccountLock(accountID string) (func(), error) {
	lease, unlock, err := s.acquireBusinessAccountLockWithLease(accountID)
	_ = lease
	return unlock, err
}

// acquireBusinessAccountLockWithLease additionally returns the validated
// ownership lease so the holder (watcher) can pass it to lock-free builder
// execution without re-acquiring the sidecar file lock.
func (s *Server) acquireBusinessAccountLockWithLease(accountID string) (BusinessLease, func(), error) {
	lease, err := s.requireBusinessOwnership(context.Background(), "freelancer_account", accountID, "account.serialize")
	if err != nil {
		return BusinessLease{}, nil, err
	}
	unlock, err := s.lockBusinessAccountChecked(accountID)
	if err != nil {
		return BusinessLease{}, nil, err
	}
	if err := s.guardBusinessExecutionSnapshot(context.Background(), lease, "account.serialize"); err != nil {
		unlock()
		return BusinessLease{}, nil, err
	}
	return lease, unlock, nil
}

func lockBusinessAccount(accountID, dataDir string) (func(), error) {
	if accountID == "" {
		accountID = "default"
	}
	return lockBusinessOwnershipSidecar(dataDir, "freelancer_account", accountID)
}

func (s *Server) writeBusinessOwnershipRecord(lease BusinessLease) error {
	if s.cfg == nil || !validBusinessOwnershipResource(lease.ResourceType, lease.ResourceKey) {
		return ownershipError("ownership_resource_invalid")
	}
	path, _ := businessOwnershipPaths(s.cfg.Server.DataDir, lease.ResourceType, lease.ResourceKey)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return ownershipError("ownership_io_error")
	}
	return writeBusinessOwnershipAtomic(path, lease)
}
