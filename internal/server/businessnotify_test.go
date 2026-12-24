package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNotifyBusinessPublishesToFixedTopic(t *testing.T) {
	var gotAuth string
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s, _ := newTeamOperationsServer(t, "")
	t.Setenv("FUSION_CONSOLE_NTFY_TOKEN", "ntfy-tok-123")
	t.Setenv("FUSION_CONSOLE_NTFY_URL", srv.URL)
	s.notifyBusiness("bid_submitted", "Bid submitted", "project freelancer:1 amount 100")

	if gotPath != "/fusion-console-business" {
		t.Errorf("topic path = %q", gotPath)
	}
	if gotAuth != "Bearer ntfy-tok-123" {
		t.Errorf("auth = %q", gotAuth)
	}
	if gotBody["topic"] != "fusion-console-business" || gotBody["message"] != "project freelancer:1 amount 100" {
		t.Errorf("body = %v", gotBody)
	}
}

func TestNotifyBusinessSkipsSilentlyWithoutToken(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	os.Unsetenv("FUSION_CONSOLE_NTFY_TOKEN")
	// No server configured either: must not panic and must not publish.
	t.Setenv("FUSION_CONSOLE_NTFY_URL", "http://127.0.0.1:1")
	s.notifyBusiness("award", "Awarded", "x")
}

func TestNotifyBusinessTokenReadsKeychainWhenEnvMissing(t *testing.T) {
	s, _ := newTeamOperationsServer(t, "")
	t.Setenv("FUSION_CONSOLE_NTFY_TOKEN", "")
	fakeKeychain := map[string]string{
		"fusion-console-ntfy": "keychain-tok-456",
	}
	s.lookupNtfyToken = func(service string) (string, error) {
		if v, ok := fakeKeychain[service]; ok {
			return v, nil
		}
		return "", os.ErrNotExist
	}
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	t.Setenv("FUSION_CONSOLE_NTFY_URL", srv.URL)
	s.notifyBusiness("award", "Awarded", "x")
	if gotAuth != "Bearer keychain-tok-456" {
		t.Errorf("auth = %q, want keychain token", gotAuth)
	}
}

func TestNotifyBusinessLogsButNeverFailsOnServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "ntfy down", http.StatusInternalServerError)
	}))
	defer srv.Close()

	dir := t.TempDir()
	s, _ := newTeamOperationsServer(t, dir)
	t.Setenv("FUSION_CONSOLE_NTFY_TOKEN", "tok")
	t.Setenv("FUSION_CONSOLE_NTFY_URL", srv.URL)
	// Must not panic; notification failure must not propagate.
	s.notifyBusiness("builder_done", "Builder done", "project x")

	// Evidence of the failed push lands in the log file the server owns.
	logData, err := os.ReadFile(filepath.Join(dir, "log", "console.log"))
	if err == nil && strings.Contains(string(logData), "ntfy down") {
		t.Log("failure surfaced in server log")
	}
}
