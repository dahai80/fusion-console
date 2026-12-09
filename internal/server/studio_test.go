package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The workspace method needs the monorepo checkout; without it the request
// must fail fast with a pointer to the PyPI/Homebrew alternatives — never
// fall through into the background job.
func TestStudioInstallWorkspaceRequiresDir(t *testing.T) {
	t.Setenv("FUSION_AGENT_STUDIO_DIR", "")
	if studioDir() != "" {
		t.Skip("workspace checkout present on this host; the 400 path is unreachable")
	}
	s := &Server{}
	req := httptest.NewRequest("POST", "/api/studio/install", strings.NewReader(`{"method":"workspace"}`))
	rec := httptest.NewRecorder()
	s.handleStudioInstall(rec, req)
	if rec.Code != 400 {
		t.Fatalf("workspace install without project dir: got %d, want 400", rec.Code)
	}
}

func TestStudioCandidatesIncludeManagedVenv(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cfgDir: dir}
	py := venvBin(s.managedVenvDir(), "python")
	if err := os.MkdirAll(filepath.Dir(py), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(py, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cands := s.allStudioPythonCandidates("")
	if len(cands) == 0 || cands[0] != py {
		t.Fatalf("first candidate = %v, want managed venv %s", cands, py)
	}
}
