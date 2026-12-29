package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// Daemon-mode auto-reject must keep the domain-factory stage.put authority leg
// and the per-lead history audit, but stop writing the legacy mirror
// surfaces (rejected/ tombstone, projects/ stage overwrite) so the legacy
// data dirs stop growing (2026-12-29 physical-retirement pass).
func TestAutoRejectDaemonModeSkipsLegacyMirrorWrites(t *testing.T) {
	s, _, fb := newBusinessTestServer(t, func(method string) string {
		switch method {
		case "stage.get":
			return `{"jsonrpc":"2.0","id":1,"result":{"canonical_id":"freelancer:40880001","stage":"analyzed"}}`
		case "stage.put":
			return okResult
		default:
			return ""
		}
	})
	canonical := "freelancer:40880001"
	if err := s.autoRejectBusinessLead(canonical, "system", "budget ceiling below operator minimum 30 USD"); err != nil {
		t.Fatalf("autoRejectBusinessLead: %v", err)
	}

	var sawStagePut bool
	for _, body := range fb.requests() {
		if strings.Contains(body, `"method":"stage.put"`) && strings.Contains(body, `"rejected"`) {
			sawStagePut = true
		}
	}
	if !sawStagePut {
		t.Fatalf("stage.put rejected never called; requests=%v", fb.requests())
	}

	tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40880001.json")
	if _, err := os.Stat(tomb); err == nil {
		t.Fatalf("legacy reject tombstone written in daemon mode: %s", tomb)
	}

	auditRoot := businessHistoryRoot(s.cfg.Server.DataDir, canonical)
	entries, err := os.ReadDir(auditRoot)
	if err != nil || len(entries) == 0 {
		t.Fatalf("history audit missing (err=%v, entries=%d)", err, len(entries))
	}
	foundAudit := false
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(auditRoot, e.Name(), "reject.json")); err == nil {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("history audit reject.json missing under %s", auditRoot)
	}
}

// Legacy-mode (domain-factory disabled) auto-reject keeps the full local path:
// tombstone on disk is the only state carrier there.
func TestAutoRejectLegacyModeKeepsTombstone(t *testing.T) {
	cfg := &config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}
	s := New(cfg, t.TempDir(), nil)
	canonical := "freelancer:40880002"
	if err := s.autoRejectBusinessLead(canonical, "system", "test reject"); err != nil {
		t.Fatalf("autoRejectBusinessLead: %v", err)
	}
	tomb := filepath.Join(s.cfg.Server.DataDir, "business-team", "rejected", "freelancer_40880002.json")
	if _, err := os.Stat(tomb); err != nil {
		t.Fatalf("legacy tombstone missing: %v", err)
	}
}

var _ = config.Config{}
