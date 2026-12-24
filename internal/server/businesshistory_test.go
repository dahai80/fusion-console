package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBusinessCanonicalSafeReplacesColon(t *testing.T) {
	if got := businessCanonicalSafe("freelancer:40877696"); got != "freelancer_40877696" {
		t.Fatalf("got %q", got)
	}
	if got := businessCanonicalSafe("freelancer_email:abc-def"); got != "freelancer_email_abc-def" {
		t.Fatalf("got %q", got)
	}
}

func TestBusinessCanonicalSafeOnValidatorAcceptedIDs(t *testing.T) {
	// businessCanonicalSafe only ever receives IDs that passed businessCanonicalIdentity.
	// Mirror that gate here: only valid inputs must produce a safe, non-empty,
	// separator-free filename.
	validatorAccepted := []struct {
		in, want string
	}{
		{"freelancer:40877696", "freelancer_40877696"},
		{"freelancer_email:abc-def", "freelancer_email_abc-def"},
		{"freelancer_email:a:b", "freelancer_email_a_b"},
		{"freelancer_email:a_b", "freelancer_email_a_b"},
	}
	for _, tc := range validatorAccepted {
		got := businessCanonicalSafe(tc.in)
		if got != tc.want {
			t.Errorf("in=%q want=%q got=%q", tc.in, tc.want, got)
		}
		if got == "" || strings.ContainsAny(got, "/\\") {
			t.Errorf("unsafe output for %q: %q", tc.in, got)
		}
	}
}

func TestBusinessCanonicalSafeRejectsInvalidInputs(t *testing.T) {
	// IDs that businessCanonicalIdentity would reject must yield "".
	invalid := []string{
		"",
		"   ",
		"freelancer_email:../etc/passwd",
		"freelancer_email:a/b",
		"freelancer_email:a\\b",
		"freelancer_email:../../x",
	}
	for _, in := range invalid {
		if got := businessCanonicalSafe(in); got != "" {
			t.Errorf("expected empty for %q, got %q", in, got)
		}
	}
}

func TestBusinessCanonicalSafeCollapsesByDesign(t *testing.T) {
	// By design `:` and `_` both map to `_`, so "a:b" and "a_b" collide.
	// This is intentional — same as the artifact basename encoding — and any
	// consumer that cares about identity must keep the original canonical_id.
	a := businessCanonicalSafe("freelancer_email:a:b")
	b := businessCanonicalSafe("freelancer_email:a_b")
	if a != b {
		t.Fatalf("expected both to collapse: %q vs %q", a, b)
	}
}

func TestBusinessCanonicalSafeMatchesArtifactBasename(t *testing.T) {
	cases := []string{
		"freelancer:40877696",
		"freelancer_email:abc-def",
		"freelancer_email:a:b",
		"freelancer_email:a_b",
	}
	for _, c := range cases {
		safe := businessCanonicalSafe(c)
		base, ok := businessArtifactBasename(c)
		if !ok {
			t.Fatalf("basename rejected valid id %q", c)
		}
		if safe != base {
			t.Errorf("parity broken for %q: safe=%q base=%q", c, safe, base)
		}
	}
}

func TestReadRejectTombstoneCorruptReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := businessRejectTombstonePath(dir, "freelancer:40877696")
	mustWriteFile(t, path, []byte(`{not-json`))
	r, err := readBusinessRejectTombstone(dir, "freelancer:40877696")
	if err == nil {
		t.Fatalf("expected error for corrupt tombstone, got nil r=%v", r)
	}
	if r != nil {
		t.Fatalf("expected nil record on corrupt tombstone, got %+v", r)
	}
}

func TestBusinessCanonicalIDValid(t *testing.T) {
	valid := []string{
		"freelancer:42",
		"freelancer:40877696",
		"freelancer_email:abc-def",
		"freelancer_email:a@b.com",
		"freelancer_email:a:b",
	}
	for _, c := range valid {
		if err := businessCanonicalIDValid(c); err != nil {
			t.Errorf("expected valid %q: %v", c, err)
		}
	}
	invalid := []string{
		"",
		"   ",
		"freelancer:",
		"freelancer:none",
		"freelancer_email:",
		"freelancer_email:../etc",
		"freelancer_email:a/b",
		"freelancer_email:a\\b",
		"freelancer_email:a..b",
		"freelancer_email: abc",
		"freelancer_email:abc ",
		"bogus:42",
		" freelancer:42",
		"freelancer:42 ",
	}
	for _, c := range invalid {
		if err := businessCanonicalIDValid(c); err == nil {
			t.Errorf("expected invalid %q, got nil", c)
		}
	}
}

func TestArchiveBusinessQuotePreservesAnalysis(t *testing.T) {
	dir := t.TempDir()
	cid := "freelancer:888"
	analysisPath, quotePath := businessLiveArtifactPaths(dir, cid)
	mustWriteFile(t, analysisPath, []byte(`{"fit":"strong"}`))
	mustWriteFile(t, quotePath, []byte(`{"amount":100}`))
	v, err := archiveBusinessQuote(dir, cid)
	if err != nil || v != "v001" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	// Live analysis preserved; live quote removed.
	if _, err := os.Stat(analysisPath); err != nil {
		t.Fatalf("analysis should still exist: %v", err)
	}
	if _, err := os.Stat(quotePath); !os.IsNotExist(err) {
		t.Fatalf("quote should be removed, err=%v", err)
	}
	// Version dir has both analysis (snapshot) and quote.
	vdir := filepath.Join(businessHistoryRoot(dir, cid), "v001")
	if _, err := os.Stat(filepath.Join(vdir, "analysis.json")); err != nil {
		t.Fatalf("version analysis missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vdir, "quote.json")); err != nil {
		t.Fatalf("version quote missing: %v", err)
	}
}

func TestArchiveBusinessQuoteNoLiveIsNoop(t *testing.T) {
	dir := t.TempDir()
	v, err := archiveBusinessQuote(dir, "freelancer:999")
	if err != nil || v != "" {
		t.Fatalf("expected noop, v=%q err=%v", v, err)
	}
}

func TestBusinessNextVersionDirStartsAtV001(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "history", "freelancer_40877696")
	v, p, err := businessNextVersionDir(root)
	if err != nil || v != "v001" || !strings.HasSuffix(p, "v001") {
		t.Fatalf("v=%q p=%q err=%v", v, p, err)
	}
}

func TestBusinessNextVersionDirIncrements(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "history", "x")
	if err := os.MkdirAll(filepath.Join(root, "v001"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "v007"), 0o755); err != nil {
		t.Fatal(err)
	}
	v, _, err := businessNextVersionDir(root)
	if err != nil || v != "v008" {
		t.Fatalf("v=%q err=%v", v, err)
	}
}

func mustWriteFile(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveBusinessArtifactsNoopWhenNothingLive(t *testing.T) {
	dir := t.TempDir()
	v, err := archiveBusinessArtifacts(dir, "freelancer:40877696")
	if err != nil || v != "" {
		t.Fatalf("v=%q err=%v", v, err)
	}
}

func TestArchiveBusinessArtifactsMovesBothFiles(t *testing.T) {
	dir := t.TempDir()
	analysis, quote := businessLiveArtifactPaths(dir, "freelancer:40877696")
	mustWriteFile(t, analysis, []byte(`{"fit":"strong"}`))
	mustWriteFile(t, quote, []byte(`{"amount":1000}`))
	v, err := archiveBusinessArtifacts(dir, "freelancer:40877696")
	if err != nil || v != "v001" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if _, err := os.Stat(analysis); !os.IsNotExist(err) {
		t.Fatalf("analysis still present: %v", err)
	}
	if _, err := os.Stat(quote); !os.IsNotExist(err) {
		t.Fatalf("quote still present: %v", err)
	}
	root := businessHistoryRoot(dir, "freelancer:40877696")
	if _, err := os.Stat(filepath.Join(root, "v001", "analysis.json")); err != nil {
		t.Fatalf("archived analysis missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "v001", "quote.json")); err != nil {
		t.Fatalf("archived quote missing: %v", err)
	}
}

func TestArchiveBusinessArtifactsIdempotentWhenBytesMatch(t *testing.T) {
	dir := t.TempDir()
	analysis, quote := businessLiveArtifactPaths(dir, "freelancer:40877696")
	body := []byte(`{"fit":"strong"}`)
	mustWriteFile(t, analysis, body)
	mustWriteFile(t, quote, []byte(`{"amount":1000}`))
	if _, err := archiveBusinessArtifacts(dir, "freelancer:40877696"); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, analysis, body)
	mustWriteFile(t, quote, []byte(`{"amount":1000}`))
	v, err := archiveBusinessArtifacts(dir, "freelancer:40877696")
	if err != nil || v != "v001" {
		t.Fatalf("expected reuse of v001, got v=%q err=%v", v, err)
	}
}

func TestWriteAndReadRejectTombstone(t *testing.T) {
	dir := t.TempDir()
	if err := writeBusinessRejectTombstone(dir, "freelancer:40877696",
		"dahai", "budget too low", "analyzed", "v002"); err != nil {
		t.Fatal(err)
	}
	r, err := readBusinessRejectTombstone(dir, "freelancer:40877696")
	if err != nil || r == nil {
		t.Fatalf("r=%v err=%v", r, err)
	}
	if r.RejectedBy != "dahai" || r.Reason != "budget too low" ||
		r.LastStage != "analyzed" || r.LastVersion != "v002" {
		t.Fatalf("tombstone mismatch: %+v", r)
	}
}

func TestReadRejectTombstoneMissingReturnsNil(t *testing.T) {
	dir := t.TempDir()
	r, err := readBusinessRejectTombstone(dir, "freelancer:40877696")
	if err != nil || r != nil {
		t.Fatalf("r=%v err=%v", r, err)
	}
}
