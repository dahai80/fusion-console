package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectDirName(t *testing.T) {
	cases := []struct {
		id, title, want string
	}{
		{"freelancer:40877696", "Scan-to-Word Exact Document Recreation", "freelancer_40877696_scan-to-word-exact-document-recreation"},
		{"freelancer_email:abc-def", "Proofread Books & Stories!", "freelancer_email_abc-def_proofread-books-stories"},
		{"freelancer:123", "", "freelancer_123"},
	}
	for _, tc := range cases {
		if got := projectDirName(tc.id, tc.title); got != tc.want {
			t.Errorf("projectDirName(%q,%q) = %q, want %q", tc.id, tc.title, got, tc.want)
		}
	}
}

func TestProjectDirNameSlugLengthCap(t *testing.T) {
	got := projectDirName("freelancer:1", strings.Repeat("a", 100))
	if len(got) > len("freelancer_1_")+40 {
		t.Errorf("slug not capped: %q (%d)", got, len(got))
	}
	if strings.HasSuffix(got, "-") {
		t.Errorf("trailing dash: %q", got)
	}
}

func TestEnsureBusinessProjectIdempotent(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir1, err := s.ensureBusinessProject("freelancer:40877696", "Scan to Word", "scouted")
	if err != nil {
		t.Fatalf("first ensure: %v", err)
	}
	dir2, err := s.ensureBusinessProject("freelancer:40877696", "Scan to Word", "scouted")
	if err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	if dir1 != dir2 {
		t.Fatalf("dir changed: %q vs %q", dir1, dir2)
	}
	for _, sub := range []string{"scout", "analyst", "bidder", "bid", "award", "builder", "acceptor", "delivery"} {
		if fi, err := os.Stat(filepath.Join(dir1, sub)); err != nil || !fi.IsDir() {
			t.Errorf("missing subdir %s", sub)
		}
	}
	if _, err := os.Stat(filepath.Join(dir1, "project.json")); err != nil {
		t.Errorf("missing project.json: %v", err)
	}
}

func TestEnsureBusinessProjectRefusesSymlink(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	target := t.TempDir()
	if err := os.MkdirAll(projectRoot(s.cfg.Server.DataDir), 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(projectRoot(s.cfg.Server.DataDir), "freelancer_999_evil")); err != nil {
		t.Fatalf("symlink setup: %v", err)
	}
	if _, err := s.ensureBusinessProject("freelancer:999", "evil", "scouted"); err == nil {
		t.Fatal("expected error for symlinked project dir")
	}
}

func TestBusinessProjectStageRoundTrip(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir, err := s.ensureBusinessProject("freelancer:40877696", "Scan to Word", "scouted")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := s.setBusinessProjectStage("freelancer:40877696", dir, "bid_submitted"); err != nil {
		t.Fatalf("set stage: %v", err)
	}
	stage, found, err := s.readBusinessProjectStage("freelancer:40877696")
	if err != nil || !found {
		t.Fatalf("read stage: found=%v err=%v", found, err)
	}
	if stage != "bid_submitted" {
		t.Fatalf("stage = %q", stage)
	}
	_, found, _ = s.readBusinessProjectStage("freelancer:404")
	if found {
		t.Fatal("unknown id must not be found")
	}
}

func TestBusinessProjectEventsRedactSecrets(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir, err := s.ensureBusinessProject("freelancer:40877696", "Scan to Word", "scouted")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := s.appendBusinessEvent(dir, "bid_submitted", map[string]any{
		"bid_id":      123,
		"oauth_token": "secret-value",
		"apiKey":      "another-secret",
	}); err != nil {
		t.Fatalf("append event: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	line := string(data)
	if strings.Contains(line, "secret-value") || strings.Contains(line, "another-secret") {
		t.Fatal("secret leaked into events.jsonl")
	}
	if !strings.Contains(line, `"bid_id":123`) {
		t.Errorf("bid_id missing from event: %s", line)
	}
	if !strings.Contains(line, `"action":"bid_submitted"`) {
		t.Errorf("action missing: %s", line)
	}
}

// Redaction must recurse: a secret-looking key at any depth is dropped,
// including inside nested maps and slices of maps.
func TestBusinessProjectEventsRedactNestedSecrets(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir, err := s.ensureBusinessProject("freelancer:40877699", "Nested Secrets", "scouted")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := s.appendBusinessEvent(dir, "bid_failed", map[string]any{
		"error": map[string]any{
			"detail": "upstream rejected",
			"context": []any{
				map[string]any{"note": "clean", "auth_token": "nested-secret-1"},
				map[string]any{"note": "also clean"},
			},
		},
		"retry_token": "flat-secret-2",
	}); err != nil {
		t.Fatalf("append event: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	line := string(data)
	for _, secret := range []string{"nested-secret-1", "flat-secret-2"} {
		if strings.Contains(line, secret) {
			t.Fatalf("secret leaked into events.jsonl: %s", secret)
		}
	}
	if !strings.Contains(line, `"clean"`) {
		t.Errorf("non-secret nested data missing: %s", line)
	}
	if !strings.Contains(line, `"detail":"upstream rejected"`) {
		t.Errorf("nested non-secret detail missing: %s", line)
	}
}

func TestMigrateBusinessLegacy(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	// Legacy layout: analysis + quote artifacts + one history version.
	base := "freelancer_40877696"
	analysisRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "analysis")
	quoteRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "quotes")
	historyRoot := filepath.Join(s.cfg.Server.DataDir, "business-team", "history", base, "v001")
	for _, dir := range []string{analysisRoot, quoteRoot, historyRoot} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(analysisRoot, base+".json"), []byte(`{"canonical_id":"freelancer:40877696","fit_tier":"strong"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(quoteRoot, base+".json"), []byte(`{"canonical_id":"freelancer:40877696","amount":1000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(historyRoot, "analysis.json"), []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted"); err != nil {
		t.Fatal(err)
	}
	dir, err := s.migrateBusinessLegacy("freelancer:40877696")
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "analyst", "v001", "analysis.json")); err != nil {
		t.Errorf("analysis not migrated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bidder", "v001", "quote.json")); err != nil {
		t.Errorf("quote not migrated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "analyst", "v002", "analysis.json")); err != nil {
		t.Errorf("history version not migrated: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "migrated_from") {
		t.Errorf("migrated_from not recorded: %s", data)
	}
	// Legacy originals stay (grace period).
	if _, err := os.Stat(filepath.Join(analysisRoot, base+".json")); err != nil {
		t.Errorf("legacy analysis removed during migration: %v", err)
	}
	// Idempotent second run: no duplicate version dirs.
	if _, err := s.migrateBusinessLegacy("freelancer:40877696"); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "analyst"))
	if len(entries) != 2 {
		t.Errorf("analyst versions = %d, want 2", len(entries))
	}
}

func TestMigrateBusinessLegacyNoop(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	dir, err := s.migrateBusinessLegacy("freelancer:40400000")
	if err != nil {
		t.Fatalf("noop migrate: %v", err)
	}
	if dir != "" {
		t.Errorf("noop migrate returned dir %q", dir)
	}
}
