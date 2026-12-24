package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/server"
)

func TestBusinessOwnershipCLIRequiresExplicitClaim(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if code := runBusinessOwnerCommand([]string{"claim", "--data-dir", dir, "--resource-type", "freelancer_account", "--resource-key", "default", "--owner", "operator", "--epoch", "1"}, &out); code == 0 {
		t.Fatalf("claim without affirmative activation succeeded: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "business-team", "ownership")); !os.IsNotExist(err) {
		t.Fatalf("claim created ownership state without activation: %v", err)
	}
}

func TestBusinessOwnershipCLILifecycleAndStatus(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	now := time.Unix(1800000000, 0).UTC()
	restore := setBusinessOwnershipCLIClockForTest(func() time.Time { return now })
	defer restore()
	args := []string{"claim", "--data-dir", dir, "--resource-type", "freelancer_account", "--resource-key", "default", "--owner", "operator", "--epoch", "1", "--activate"}
	if code := runBusinessOwnerCommand(args, &out); code != 0 {
		t.Fatalf("claim code=%d output=%s", code, out.String())
	}
	var lease server.BusinessLease
	if err := json.Unmarshal(out.Bytes(), &lease); err != nil {
		t.Fatalf("claim output=%q err=%v", out.String(), err)
	}
	if lease.LeaseUntil != now.Add(7*24*time.Hour).Unix() || lease.Status != "active" {
		t.Fatalf("lease=%+v", lease)
	}
	out.Reset()
	if code := runBusinessOwnerCommand([]string{"status", "--data-dir", dir, "--resource-type", "freelancer_account", "--resource-key", "default"}, &out); code != 0 {
		t.Fatalf("status code=%d output=%s", code, out.String())
	}
	out.Reset()
	if code := runBusinessOwnerCommand([]string{"renew", "--data-dir", dir, "--resource-type", "freelancer_account", "--resource-key", "default", "--owner", "operator", "--epoch", "1", "--ttl", "1h"}, &out); code != 0 {
		t.Fatalf("renew code=%d output=%s", code, out.String())
	}
	out.Reset()
	if code := runBusinessOwnerCommand([]string{"revoke", "--data-dir", dir, "--resource-type", "freelancer_account", "--resource-key", "default", "--owner", "operator", "--epoch", "1"}, &out); code != 0 {
		t.Fatalf("revoke code=%d output=%s", code, out.String())
	}
	out.Reset()
	if code := runBusinessOwnerCommand([]string{"status", "--data-dir", dir, "--resource-type", "freelancer_account", "--resource-key", "default"}, &out); code != 0 || !strings.Contains(out.String(), `"status":"revoked"`) {
		t.Fatalf("revoked status code=%d output=%s", code, out.String())
	}
}
