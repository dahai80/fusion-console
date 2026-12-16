package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/auth"
	"github.com/dahai80/fusion-console/internal/config"
)

// initRepo creates a minimal git repo with one commit at dir.
func initRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("test repo"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	run("add", ".")
	run("commit", "-qm", "init")
}

func TestCreateWorktree(t *testing.T) {
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	repo := filepath.Join(t.TempDir(), "fusion-demo")
	initRepo(t, repo)

	wt, err := s.createWorktree(repo, "claude")
	if err != nil {
		t.Fatalf("createWorktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt, "README.md")); err != nil {
		t.Fatalf("worktree missing files: %v", err)
	}
	if !strings.HasPrefix(filepath.Base(wt), "claude-wt-") {
		t.Errorf("unexpected worktree name %s", wt)
	}
	// whitelist: outside paths must fail
	s.cfg.Orchestrator.Repos = []string{filepath.Join(t.TempDir(), "other")}
	if _, err := s.createWorktree(repo, "claude"); err == nil {
		t.Error("non-whitelisted repo accepted")
	}
	// relative paths must fail
	s.cfg.Orchestrator.Repos = nil
	if _, err := s.createWorktree("relative/path", "claude"); err == nil {
		t.Error("relative repo path accepted")
	}
}

// TestCreateWorktreeUncommittedSnapshot (issue #45 F6): a worktree created
// from a repo with work-in-progress exposes that diff to the agent — tracked
// changes via a stash snapshot, untracked files copied — while the source
// repo stays untouched (no stash entry, working tree unchanged).
func TestCreateWorktreeUncommittedSnapshot(t *testing.T) {
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	repo := filepath.Join(t.TempDir(), "fusion-demo")
	initRepo(t, repo)
	mod := filepath.Join(repo, "README.md")
	if err := os.WriteFile(mod, []byte("work in progress"), 0o644); err != nil {
		t.Fatalf("modify: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("untracked"), 0o644); err != nil {
		t.Fatalf("untracked: %v", err)
	}

	wt, err := s.createWorktree(repo, "claude")
	if err != nil {
		t.Fatalf("createWorktree: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(wt, "README.md"))
	if err != nil || string(got) != "work in progress" {
		t.Fatalf("tracked change missing in worktree: %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(wt, "notes.txt")); err != nil {
		t.Fatalf("untracked file not copied: %v", err)
	}
	// Source repo untouched: working tree still dirty, no stash created.
	out, err := exec.Command("git", "-C", repo, "status", "--porcelain").CombinedOutput()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(string(out), "README.md") {
		t.Fatalf("source working tree changed: %s", out)
	}
	if stash, _ := exec.Command("git", "-C", repo, "stash", "list").CombinedOutput(); len(strings.TrimSpace(string(stash))) > 0 {
		t.Fatalf("source stash list not empty: %s", stash)
	}
}

// TestCreateWorktreeHiddenRef (issue #45 F6b): the hidden ref pins the
// worktree's HEAD in the source repo so the commits survive collection.
func TestCreateWorktreeHiddenRef(t *testing.T) {
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	repo := filepath.Join(t.TempDir(), "fusion-demo")
	initRepo(t, repo)

	wt, err := s.createWorktree(repo, "claude")
	if err != nil {
		t.Fatalf("createWorktree: %v", err)
	}
	slug := filepath.Base(wt)
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "refs/console-tasks/"+slug).CombinedOutput()
	if err != nil {
		t.Fatalf("hidden ref missing: %v: %s", err, out)
	}
	ref := strings.TrimSpace(string(out))
	wtHead, err := exec.Command("git", "-C", wt, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("worktree head: %v", err)
	}
	if ref != strings.TrimSpace(string(wtHead)) {
		t.Fatalf("hidden ref %s != worktree HEAD %s", ref, wtHead)
	}
	// Cleanup must never remove the hidden ref.
	if err := os.RemoveAll(wt); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	_ = exec.Command("git", "-C", repo, "worktree", "prune").Run()
	if out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "refs/console-tasks/"+slug).CombinedOutput(); err != nil {
		t.Fatalf("hidden ref lost after cleanup: %v: %s", err, out)
	}
}

// TestPreserveFailedWorktree (issue #45 F6c): the marker records the failure
// and nothing is deleted.
func TestPreserveFailedWorktree(t *testing.T) {
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	wt := t.TempDir()
	s.preserveFailedWorktree(wt, fmt.Errorf("agent claude failed: budget exceeded"))
	body, err := os.ReadFile(filepath.Join(wt, ".console-preserved"))
	if err != nil {
		t.Fatalf("marker missing: %v", err)
	}
	if !strings.Contains(string(body), "budget exceeded") {
		t.Fatalf("marker body = %s", body)
	}
	entries, err := os.ReadDir(wt)
	if err != nil || len(entries) == 0 {
		t.Fatalf("worktree contents lost: %v", err)
	}
}

func TestWorkerConfigGuards(t *testing.T) {
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	s.cfg.Orchestrator.Workers = []config.WorkerConfig{
		{Agent: "claude", Enabled: false, Isolation: "worktree", MaxBudgetUSD: 3},
	}
	if wk := s.workerConfig("claude"); wk == nil || wk.Enabled {
		t.Fatalf("workerConfig lookup wrong: %+v", wk)
	}
	if wk := s.workerConfig("codex"); wk != nil {
		t.Fatalf("unconfigured agent returned entry: %+v", wk)
	}
}

func TestProviderEnv(t *testing.T) {
	t.Setenv("FUSION_CONSOLE_APIKEY_KEYANTH", "sk-test-anthropic")
	t.Setenv("FUSION_CONSOLE_APIKEY_KEYOAI", "sk-test-openai")
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	s.cfg.Provider = []config.Provider{
		{ID: "p-anth", Name: "anth", Type: "anthropic_compat", BaseURL: "https://anth.example", Model: "claude-sonnet-5-5", APIKeyID: "keyanth", Enabled: true},
		{ID: "p-oai", Name: "oai", Type: "openai_compat", BaseURL: "https://oai.example/v1", Model: "gpt-test", APIKeyID: "keyoai", Enabled: true},
		{ID: "p-off", Name: "off", Type: "openai_compat", BaseURL: "https://x.example", APIKeyID: "keyoai", Enabled: false},
	}
	s.cfg.Orchestrator.Workers = []config.WorkerConfig{
		{Agent: "claude", Enabled: true, ProviderID: "p-anth"},
		{Agent: "codex", Enabled: true, ProviderID: "p-oai"},
		{Agent: "opencode", Enabled: true, ProviderID: "p-off"},
		{Agent: "fusion-code", Enabled: true},
		{Agent: "unset-worker", Enabled: true},
	}

	env, model, _ := s.providerEnv("claude", s.workerConfig("claude"))
	if env == nil || env["ANTHROPIC_BASE_URL"] != "https://anth.example" || env["ANTHROPIC_AUTH_TOKEN"] != "sk-test-anthropic" || env["ANTHROPIC_MODEL"] != "claude-sonnet-5-5" {
		t.Fatalf("anthropic env wrong: %v", env)
	}
	if env["FUSION_AUTH_TOKEN"] != "" || env["FUSION_CLIENT_KEY"] != "" {
		t.Fatalf("plain claude must not receive FUSION_* credentials: %v", env)
	}
	if model != "" {
		t.Fatalf("anthropic path must not force --model, got %q", model)
	}

	env, model, _ = s.providerEnv("codex", s.workerConfig("codex"))
	if env == nil || env["OPENAI_BASE_URL"] != "https://oai.example/v1" || env["OPENAI_API_KEY"] != "sk-test-openai" || model != "gpt-test" {
		t.Fatalf("openai env wrong: %v model=%q", env, model)
	}

	if env, _, _ := s.providerEnv("opencode", s.workerConfig("opencode")); env != nil {
		t.Fatalf("disabled provider must fall back to CLI default: %v", env)
	}
	if env, model, _ := s.providerEnv("fusion-code", s.workerConfig("fusion-code")); env != nil || model != "" {
		t.Fatalf("no provider configured must be empty: %v %q", env, model)
	}

	// fusion-code reads the FUSION_* family, never ANTHROPIC_* — both must
	// ride along so the run authenticates (run #106: "Missing API key").
	for i := range s.cfg.Orchestrator.Workers {
		if s.cfg.Orchestrator.Workers[i].Agent == "fusion-code" {
			s.cfg.Orchestrator.Workers[i].ProviderID = "p-anth"
		}
	}
	env, _, _ = s.providerEnv("fusion-code", s.workerConfig("fusion-code"))
	if env == nil || env["ANTHROPIC_BASE_URL"] != "https://anth.example" || env["ANTHROPIC_AUTH_TOKEN"] != "sk-test-anthropic" {
		t.Fatalf("fusion-code anthropic env wrong: %v", env)
	}
	if env["FUSION_BASE_URL"] != "https://anth.example" || env["FUSION_AUTH_TOKEN"] != "sk-test-anthropic" || env["FUSION_CLIENT_KEY"] != "sk-test-anthropic" {
		t.Fatalf("fusion-code FUSION_* env wrong: %v", env)
	}

	// Agent-settings override beats the wizard worker config: an OpenAI-only
	// provider cannot serve a claude-protocol CLI, so the binding falls back
	// with a notice instead of injecting dead OPENAI_* env.
	s.cfg.Agent = []config.AgentSettings{{Name: "claude", ProviderID: "p-oai"}}
	env, model, notice := s.providerEnv("claude", s.workerConfig("claude"))
	if env != nil || notice == "" {
		t.Fatalf("openai provider on claude CLI must fall back with notice: %v %q", env, notice)
	}

	// A worker with no LLM settings at all runs on its own system
	// configuration: agent-level provider forcing does not reach it.
	s.cfg.Agent = []config.AgentSettings{{Name: "claude", ProviderID: "p-anth", Model: "claude-sonnet-5-5"}}
	if env, model, _ := s.providerEnv("claude", s.workerConfig("unset-worker")); env != nil || model != "" {
		t.Fatalf("unset worker must bypass agent-level forcing: %v %q", env, model)
	}
	// A model-only worker still inherits the agent-type provider.
	for i := range s.cfg.Orchestrator.Workers {
		if s.cfg.Orchestrator.Workers[i].Agent == "fusion-code" {
			s.cfg.Orchestrator.Workers[i].ProviderID = ""
			s.cfg.Orchestrator.Workers[i].Model = "glm-5"
		}
	}
	s.cfg.Agent = []config.AgentSettings{{Name: "fusion-code", ProviderID: "p-anth"}}
	env, _, _ = s.providerEnv("fusion-code", s.workerConfig("fusion-code"))
	if env == nil || env["ANTHROPIC_BASE_URL"] != "https://anth.example" || env["ANTHROPIC_MODEL"] != "glm-5" {
		t.Fatalf("model-only worker must inherit agent provider: %v", env)
	}
	s.cfg.Agent = nil

	// Gateway is dual-protocol: a claude-protocol CLI (fusion-code) gets
	// ANTHROPIC_* with the /v1 suffix stripped; an OpenAI-protocol CLI
	// (codex) gets OPENAI_* unchanged.
	// Gateway providers resolve their key under the fixed "gateway-key" id.
	t.Setenv("FUSION_CONSOLE_APIKEY_GATEWAY_KEY", "sk-test-gw")
	s.cfg.Provider = append(s.cfg.Provider, config.Provider{ID: "p-gw", Name: "gw", Type: "gateway", BaseURL: "http://127.0.0.1:11432/v1", Model: "glm-5", APIKeyID: "keyoai", Enabled: true})
	for i := range s.cfg.Orchestrator.Workers {
		if s.cfg.Orchestrator.Workers[i].Agent == "fusion-code" {
			s.cfg.Orchestrator.Workers[i].ProviderID = "p-gw"
			s.cfg.Orchestrator.Workers[i].Model = "glm-5"
		}
	}
	s.cfg.Agent = nil
	env, model, _ = s.providerEnv("fusion-code", s.workerConfig("fusion-code"))
	if env == nil || env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:11432" || env["FUSION_BASE_URL"] != "http://127.0.0.1:11432" || env["ANTHROPIC_AUTH_TOKEN"] != "sk-test-gw" || env["ANTHROPIC_MODEL"] != "glm-5" {
		t.Fatalf("gateway anthropic env wrong: %v", env)
	}
	if env["FUSION_AUTH_TOKEN"] != "sk-test-gw" || env["FUSION_CLIENT_KEY"] != "sk-test-gw" {
		t.Fatalf("gateway path must inject FUSION_* credentials for fusion-code: %v", env)
	}
	if model != "glm-5" {
		t.Fatalf("gateway anthropic path must force --model for fusion-code (settings.json model outranks env), got %q", model)
	}
	for i := range s.cfg.Orchestrator.Workers {
		if s.cfg.Orchestrator.Workers[i].Agent == "codex" {
			s.cfg.Orchestrator.Workers[i].ProviderID = "p-gw"
		}
	}
	env, model, _ = s.providerEnv("codex", s.workerConfig("codex"))
	if env == nil || env["OPENAI_BASE_URL"] != "http://127.0.0.1:11432/v1" || env["OPENAI_API_KEY"] != "sk-test-gw" || model != "glm-5" {
		t.Fatalf("gateway openai env wrong: %v model=%q", env, model)
	}
}

func TestAuthHintLoopbackOnly(t *testing.T) {
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	hash, err := auth.HashPassword("fusion-admin-2026")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	s.cfg.Users = []config.UserEntry{{Name: "admin", PasswordHash: hash}}

	// loopback: factory default active -> prefill allowed
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/auth/hint", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	s.handleAuthHint(rec, req)
	var hint struct {
		FactoryDefault bool `json:"factory_default"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&hint)
	if !hint.FactoryDefault {
		t.Error("loopback + factory password: expected factory_default=true")
	}

	// remote: never prefill, even with factory password unchanged
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/auth/hint", nil)
	req.RemoteAddr = "10.1.2.3:5000"
	s.handleAuthHint(rec, req)
	_ = json.NewDecoder(rec.Body).Decode(&hint)
	if hint.FactoryDefault {
		t.Error("remote request must not reveal factory password state")
	}
}

func TestNormalizeRepoMatchesURLAndCheckoutPath(t *testing.T) {
	// A GitHub URL and the local checkout of the same repo must compare
	// equal — the brain dispatches with the checkout path it sees.
	if normalizeRepo("https://github.com/dahai80/fusion-web-shell") != normalizeRepo("/Users/dahai/fusion/fusion-web-shell") {
		t.Fatal("URL and checkout path of the same repo should match")
	}
	if normalizeRepo("https://github.com/dahai80/fusion-web-shell.git/") != normalizeRepo("https://github.com/dahai80/fusion-web-shell") {
		t.Fatal(".git suffix and trailing slash should not matter")
	}
	if normalizeRepo("https://github.com/dahai80/fusion-health") == normalizeRepo("/Users/dahai/fusion/fusion-web-shell") {
		t.Fatal("different repos must not match")
	}
}

func TestProviderEnvFallbackNotice(t *testing.T) {
	t.Setenv("FUSION_CONSOLE_APIKEY_KEYOAI", "sk-test-openai")
	s := New(&config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}, t.TempDir(), nil)
	s.cfg.Provider = []config.Provider{
		{ID: "p-off", Name: "off", Type: "openai_compat", BaseURL: "https://x.example", APIKeyID: "keyoai", Enabled: false},
		{ID: "p-nokey", Name: "nokey", Type: "openai_compat", BaseURL: "https://x.example", APIKeyID: "missing-key", Enabled: true},
		{ID: "p-oai", Name: "oai", Type: "openai_compat", BaseURL: "https://oai.example/v1", Model: "gpt-test", APIKeyID: "keyoai", Enabled: true},
	}
	s.cfg.Orchestrator.Workers = []config.WorkerConfig{
		{Agent: "claude", Enabled: true, ProviderID: "p-off"},
		{Agent: "codex", Enabled: true, ProviderID: "p-nokey"},
		{Agent: "opencode", Enabled: true, ProviderID: "p-oai"},
	}

	env, model, notice := s.providerEnv("claude", s.workerConfig("claude"))
	if env != nil || model != "" || notice == "" || !strings.Contains(notice, "p-off") {
		t.Fatalf("disabled provider: env=%v model=%q notice=%q", env, model, notice)
	}

	env, model, notice = s.providerEnv("codex", s.workerConfig("codex"))
	if env != nil || model != "" || notice == "" || !strings.Contains(notice, "nokey") {
		t.Fatalf("missing key: env=%v model=%q notice=%q", env, model, notice)
	}

	env, model, notice = s.providerEnv("opencode", s.workerConfig("opencode"))
	if env == nil || notice != "" {
		t.Fatalf("clean binding must have no notice: env=%v notice=%q", env, notice)
	}
}
