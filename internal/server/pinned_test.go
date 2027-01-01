package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/auth"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/workspace"
)

func pinnedFixture(t *testing.T, adapter agent.Adapter) (*Server, config.AgentSettings, dispatchArgs, string) {
	t.Helper()
	s, settings := workerHostFixture(t, adapter)
	t.Setenv("FUSION_CONSOLE_DIR", s.cfgDir)
	root := t.TempDir()
	repo := filepath.Join(root, "allowed", "repo")
	initRepo(t, repo)
	s.cfg.Features.ManagedAgent = true
	s.cfg.Orchestrator.Repos = []string{filepath.Dir(repo)}
	s.cfg.Orchestrator.Workers = []config.WorkerConfig{{Name: "worker", Agent: "fixture", Repo: repo, Isolation: "worktree", Enabled: true}}
	return s, settings, dispatchArgs{Agent: "worker", Task: "fixture task", RequiresRepo: true, fromMCP: true}, repo
}

func pinnedWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pinnedWait(t *testing.T, s *Server) bgRun {
	t.Helper()
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		runs := s.bg.list(0)
		if len(runs) != 0 && !runs[0].FinishedAt.IsZero() {
			return runs[0]
		}
	}
	t.Fatal("background dispatch did not finish")
	return bgRun{}
}

func pinnedEnqueue(s *Server, settings config.AgentSettings, args dispatchArgs) error {
	_, err := s.enqueueBackgroundDispatch(0, "admin", args, &s.cfg.Orchestrator.Workers[0], settings.Name, settings, 0)
	return err
}

func TestPinnedDispatchUsesAdmissionHEADWithoutWIP(t *testing.T) {
	a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
	s, settings, args, repo := pinnedFixture(t, a)
	s.cfg.Orchestrator.Workers[0].Isolation = ""
	baseline := runGit(t, repo, "rev-parse", "HEAD")
	s.agentSema <- struct{}{}
	func() {
		defer func() { <-s.agentSema }()
		if err := pinnedEnqueue(s, settings, args); err != nil {
			t.Fatal(err)
		}
		pinnedWrite(t, filepath.Join(repo, "README.md"), "B")
		runGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qam", "advance")
		pinnedWrite(t, filepath.Join(repo, "README.md"), "staged")
		runGit(t, repo, "add", "README.md")
		pinnedWrite(t, filepath.Join(repo, "README.md"), "unstaged")
		pinnedWrite(t, filepath.Join(repo, "notes.txt"), "untracked")
	}()
	run := pinnedWait(t, s)
	if run.Status != "done" || len(a.starts) != 1 {
		t.Fatalf("status=%s, error=%q, starts=%d", run.Status, run.Err, len(a.starts))
	}
	opts := <-a.starts
	if got := runGit(t, opts.Workdir, "rev-parse", "HEAD"); got != baseline {
		t.Errorf("checkout used launch-time HEAD: got %q, want %q", got, baseline)
	}
	if branch := runGit(t, opts.Workdir, "rev-parse", "--abbrev-ref", "HEAD"); branch != "HEAD\n" {
		t.Errorf("checkout not detached: %q", branch)
	}
	if dirty := runGit(t, opts.Workdir, "status", "--porcelain"); dirty != "" {
		t.Errorf("checkout imported WIP: %q", dirty)
	}
	if dirty := runGit(t, repo, "status", "--porcelain"); dirty != "MM README.md\n?? notes.txt\n" {
		t.Errorf("source changes not preserved: %q", dirty)
	}
	if opts.Managed == nil || !opts.PinnedWorkspace {
		t.Fatal("managed gating or pinned environment options were dropped")
	}
}

func TestPinnedRejectsUnauthorizedSource(t *testing.T) {
	for _, name := range []string{"no policy", "no binding", "nonclean binding", "sibling", "symlink escape", "forged label", "nonroot", "invalid HEAD", "caller traversal"} {
		t.Run(name, func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}
			s, settings, args, repo := pinnedFixture(t, a)
			orch := &s.cfg.Orchestrator
			wk := &orch.Workers[0]
			switch name {
			case "no policy":
				orch.Repos = nil
			case "no binding":
				wk.Repo, args.Repo = "", repo
			case "nonclean binding":
				wk.Repo += "/../repo"
			case "sibling":
				wk.Repo = filepath.Dir(repo) + "-outside"
				initRepo(t, wk.Repo)
			case "symlink escape":
				other := filepath.Dir(repo) + "-outside"
				initRepo(t, other)
				wk.Repo = filepath.Join(filepath.Dir(repo), "escape")
				if err := os.Symlink(other, wk.Repo); err != nil {
					t.Fatal(err)
				}
			case "forged label":
				args.Agent = "../forged"
			case "nonroot":
				wk.Repo = filepath.Join(repo, "subdir")
				if err := os.Mkdir(wk.Repo, 0o700); err != nil {
					t.Fatal(err)
				}
			case "invalid HEAD":
				pinnedWrite(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/nonexistent\n")
			case "caller traversal":
				args.Repo = repo + "/../repo"
			}
			if err := pinnedEnqueue(s, settings, args); err == nil {
				pinnedWait(t, s)
				t.Fatal("unauthorized dispatch was enqueued")
			}
			if len(s.bg.list(0)) != 0 || len(a.starts) != 0 {
				t.Fatal("rejected dispatch created a run or invoked the adapter")
			}
		})
	}
}

func pinnedHandoff(t *testing.T, s *Server, args dispatchArgs) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	s.dispatchTok = "fixture-token"
	req := httptest.NewRequest(http.MethodPost, "/api/dispatches/enqueue", strings.NewReader(string(body)))
	req.Header.Set("X-Dispatch-Token", s.dispatchTok)
	w := httptest.NewRecorder()
	s.handleDispatchEnqueue(w, req)
	return w
}

func TestPinnedHandoffRequiresUniqueBinding(t *testing.T) {
	for _, name := range []string{"unresolved", "ambiguous", "mixed legacy", "unique", "second unnamed"} {
		t.Run(name, func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}
			s, settings, args, repo := pinnedFixture(t, a)
			args.Agent, args.Repo = settings.Name, repo
			wantWorker := "worker"
			switch name {
			case "ambiguous", "mixed legacy":
				other := s.cfg.Orchestrator.Workers[0]
				other.Name = "other"
				s.cfg.Orchestrator.Workers = append(s.cfg.Orchestrator.Workers, other)
				if name == "mixed legacy" {
					s.cfg.Orchestrator.Workers[0].Name = ""
				}
				pinnedWrite(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/nonexistent\n")
			case "unresolved":
				args.Repo += "/../repo"
			case "second unnamed":
				first := &s.cfg.Orchestrator.Workers[0]
				first.Name = ""
				second := *first
				first.Repo = filepath.Join(filepath.Dir(repo), "other")
				initRepo(t, first.Repo)
				s.cfg.Orchestrator.Workers = append(s.cfg.Orchestrator.Workers, second)
				pinnedWrite(t, filepath.Join(repo, "second.txt"), "second source")
				runGit(t, repo, "add", "second.txt")
				runGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "second source")
				wantWorker = settings.Name
			}
			positive := name == "unique" || name == "second unnamed"
			if positive {
				a.events = []agent.Event{{Type: agent.EventResult, Text: "ok"}}
			}
			w := pinnedHandoff(t, s, args)
			if positive {
				if w.Code != http.StatusOK {
					t.Fatalf("exact binding rejected: status=%d", w.Code)
				}
				if run := pinnedWait(t, s); run.Status != "done" || run.Worker != wantWorker || len(a.starts) != 1 {
					t.Fatalf("exact binding did not execute worker: status=%s starts=%d", run.Status, len(a.starts))
				}
				workdir := (<-a.starts).Workdir
				if runGit(t, workdir, "rev-parse", "HEAD") != runGit(t, repo, "rev-parse", "HEAD") {
					t.Fatal("handoff prepared a checkout of the wrong repository")
				}
				return
			}
			if w.Code != http.StatusBadRequest {
				if len(s.bg.list(0)) != 0 {
					pinnedWait(t, s)
				}
				t.Fatalf("handoff not rejected: status=%d body=%s", w.Code, w.Body.String())
			}
			if len(s.bg.list(0)) != 0 || len(a.starts) != 0 {
				t.Fatal("rejected handoff created a run or invoked the adapter")
			}
		})
	}
}

func TestPinnedQueuedHandoffRechecksInferredUniqueness(t *testing.T) {
	for _, inferred := range []bool{true, false} {
		t.Run(fmt.Sprintf("inferred=%t", inferred), func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
			s, settings, args, repo := pinnedFixture(t, a)
			args.Repo = repo
			if inferred {
				args.Agent = settings.Name
			}
			s.agentSema <- struct{}{}
			func() {
				defer func() { <-s.agentSema }()
				if w := pinnedHandoff(t, s, args); w.Code != http.StatusOK {
					t.Fatalf("handoff not queued: status=%d", w.Code)
				}
				other := s.cfg.Orchestrator.Workers[0]
				other.Name = "other"
				s.cfg.Orchestrator.Workers = append(s.cfg.Orchestrator.Workers, other)
			}()
			got := pinnedWait(t, s)
			if inferred && (got.Status != "error" || len(a.starts) != 0) {
				t.Fatalf("ambiguous queued handoff reached execution: status=%s starts=%d", got.Status, len(a.starts))
			}
			if !inferred && (got.Status != "done" || got.Worker != args.Agent || len(a.starts) != 1) {
				t.Fatalf("explicit selection did not survive alternate binding: status=%s starts=%d", got.Status, len(a.starts))
			}
		})
	}
}

func TestPinnedRejectsInvalidIsolationLoadedFromDisk(t *testing.T) {
	a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 2), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
	s, settings, args, repo := pinnedFixture(t, a)
	s.cfg.Orchestrator.Workers[0].Isolation = "worktree "
	if err := s.cfg.Save(s.cfgDir); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(s.cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	s.cfg = cfg
	if err := pinnedEnqueue(s, settings, args); err == nil {
		pinnedWait(t, s)
		t.Error("invalid managed isolation created a dispatch")
	}
	if _, err := s.finishDispatch(t.Context(), 0, "admin", "dispatch", args, &cfg.Orchestrator.Workers[0], settings.Name, settings, 0, nil, nil); err == nil {
		t.Error("invalid managed isolation passed launch validation")
	}
	if len(s.bg.list(0)) != 0 || len(a.starts) != 0 || strings.Count(runGit(t, repo, "worktree", "list", "--porcelain"), "worktree ") != 1 {
		t.Fatal("invalid managed isolation queued, prepared, or launched a run")
	}
}

func TestPinnedDispatchWithConcurrentSettingsSave(t *testing.T) {
	a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
	s, settings, args, repo := pinnedFixture(t, a)
	args.Agent, args.Repo = settings.Name, repo
	orch := s.cfg.Orchestrator
	orch.Mode = "confirm"
	body, err := json.Marshal(orch)
	if err != nil {
		t.Fatal(err)
	}
	start, saved := make(chan struct{}), make(chan int, 1)
	go func() {
		<-start
		for range 20 {
			w := httptest.NewRecorder()
			s.handleSaveOrchestration(w, httptest.NewRequest(http.MethodPost, "/api/settings/orchestrator", strings.NewReader(string(body))))
			if w.Code != http.StatusOK {
				saved <- w.Code
				return
			}
		}
		saved <- http.StatusOK
	}()
	close(start)
	w := pinnedHandoff(t, s, args)
	if w.Code != http.StatusOK {
		<-saved
		t.Fatalf("handoff was rejected during equivalent settings save: status=%d", w.Code)
	}
	run := pinnedWait(t, s)
	if status := <-saved; status != http.StatusOK || run.Status != "done" || len(a.starts) != 1 {
		t.Fatalf("save=%d, run=%s, starts=%d", status, run.Status, len(a.starts))
	}
}

func TestPinnedDirectRetryResolvesExactRepository(t *testing.T) {
	for _, kind := range []string{"exact", "worktree-over-standalone", "unbound", "ambiguous", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
			s, settings, _, repo := pinnedFixture(t, a)
			s.auth = auth.NewManager()
			worker := s.cfg.Orchestrator.Workers[0]
			worker.Name = ""
			first := worker
			first.Repo = filepath.Join(filepath.Dir(repo), "first")
			initRepo(t, first.Repo)
			standalone := worker
			standalone.Isolation = "standalone"
			switch kind {
			case "unbound":
				standalone.Repo = first.Repo
				s.cfg.Orchestrator.Workers = []config.WorkerConfig{standalone}
			case "ambiguous":
				s.cfg.Orchestrator.Workers = []config.WorkerConfig{standalone, worker, worker}
			case "invalid":
				worker.Isolation = "worktree "
				s.cfg.Orchestrator.Workers = []config.WorkerConfig{standalone, worker}
			case "exact":
				s.cfg.Orchestrator.Workers = []config.WorkerConfig{first, standalone, worker}
			case "worktree-over-standalone":
				s.cfg.Orchestrator.Workers = []config.WorkerConfig{standalone, worker}
			}
			wantPinned := kind == "exact" || kind == "worktree-over-standalone"
			if wantPinned {
				pinnedWrite(t, filepath.Join(repo, "retry.txt"), "fresh retry baseline")
				runGit(t, repo, "add", "retry.txt")
				runGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "retry baseline")
			}
			conv, err := s.store.CreateConversation("", "fixture", "agent", "", "")
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"conversation_id":%d,"agent":%q,"repo":%q,"task":"retry fixture","background":true}`, conv, settings.Name, repo)
			w := httptest.NewRecorder()
			s.handleAgentRun(w, httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(body)))
			if !wantPinned {
				if len(s.bg.list(0)) != 0 {
					pinnedWait(t, s)
					t.Fatal("unbound, ambiguous or invalid retry was queued")
				}
				if w.Code < http.StatusBadRequest {
					t.Fatalf("expected retry rejection, status=%d", w.Code)
				}
				return
			}
			if w.Code != http.StatusOK {
				t.Fatalf("exact direct retry rejected: status=%d", w.Code)
			}
			if run := pinnedWait(t, s); run.Status != "done" || len(a.starts) != 1 {
				t.Fatalf("direct retry run=%s, starts=%d", run.Status, len(a.starts))
			}
			opts := <-a.starts
			if !opts.PinnedWorkspace || opts.Workdir == repo {
				t.Fatal("retry did not use a separate pinned checkout")
			}
			if runGit(t, opts.Workdir, "rev-parse", "HEAD") != runGit(t, repo, "rev-parse", "HEAD") {
				t.Fatal("retry did not pin the requested source's new commit")
			}
		})
	}
}

func TestPinnedDirectRetryPreservesBoundNonWorktreeIsolation(t *testing.T) {
	for _, isolation := range []string{"github", "standalone"} {
		t.Run(isolation, func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
			s, settings, args, repo := pinnedFixture(t, a)
			s.auth = auth.NewManager()
			worker := config.WorkerConfig{Agent: settings.Name, Repo: repo, Isolation: isolation, Enabled: true, WorkDir: t.TempDir()}
			otherCLI := worker
			otherCLI.Agent, otherCLI.Isolation = "other", "worktree"
			s.cfg.Orchestrator.Workers = []config.WorkerConfig{otherCLI, worker}
			args.Agent, args.Repo = settings.Name, repo
			if w := pinnedHandoff(t, s, args); w.Code != http.StatusBadRequest {
				t.Fatalf("unnamed non-worktree binding accepted by MCP: status=%d", w.Code)
			}
			conv, err := s.store.CreateConversation("", "fixture", "agent", "", "")
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"conversation_id":%d,"agent":%q,"repo":%q,"task":"retry fixture","background":true}`, conv, settings.Name, repo)
			w := httptest.NewRecorder()
			s.handleAgentRun(w, httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(body)))
			if w.Code != http.StatusOK {
				t.Fatalf("direct retry rejected bound %s worker: status=%d", isolation, w.Code)
			}
			if run := pinnedWait(t, s); run.Status != "done" || len(a.starts) != 1 {
				t.Fatalf("direct retry run=%s, starts=%d", run.Status, len(a.starts))
			}
			wantDir := worker.WorkDir
			if isolation == "github" {
				wantDir = filepath.Join(wantDir, "repo")
			}
			if opts := <-a.starts; opts.PinnedWorkspace || opts.Workdir != wantDir {
				t.Errorf("direct %s retry pinned=%t, wrong workdir=%t", isolation, opts.PinnedWorkspace, opts.Workdir != wantDir)
			}
		})
	}
}

func TestPinnedRejectsRepoDispatchWithoutWorker(t *testing.T) {
	for _, requiresRepo := range []bool{false, true} {
		t.Run(fmt.Sprintf("requiresRepo=%t", requiresRepo), func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}
			s, settings, _, repo := pinnedFixture(t, a)
			args := dispatchArgs{Agent: settings.Name, Task: "fixture task", RequiresRepo: requiresRepo, fromMCP: true}
			if !requiresRepo {
				args.Repo = repo
			}
			if _, err := s.enqueueBackgroundDispatch(0, "admin", args, nil, settings.Name, settings, 0); err == nil {
				pinnedWait(t, s)
				t.Fatal("unbound repository request was queued")
			}
			if len(s.bg.list(0)) != 0 || len(a.starts) != 0 {
				t.Fatal("unbound request created a receipt or invoked an adapter")
			}
		})
	}
}

func TestPinnedGuidelinesDoNotReadOutsideCheckout(t *testing.T) {
	for _, symlink := range []bool{false, true} {
		t.Run(fmt.Sprintf("symlink=%t", symlink), func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
			s, settings, args, repo := pinnedFixture(t, a)
			const content = "synthetic-guideline-test-text"
			guidelines := filepath.Join(repo, "AGENTS.md")
			if symlink {
				outside := filepath.Join(t.TempDir(), "outside.txt")
				pinnedWrite(t, outside, content)
				if err := os.Symlink(outside, guidelines); err != nil {
					t.Fatal(err)
				}
			} else {
				pinnedWrite(t, guidelines, content+strings.Repeat(".", 4096)+"past-limit-marker")
			}
			runGit(t, repo, "add", "AGENTS.md")
			runGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "guidelines")
			if err := pinnedEnqueue(s, settings, args); err != nil {
				t.Fatal(err)
			}
			if run := pinnedWait(t, s); run.Status != "done" || len(a.starts) != 1 {
				t.Fatalf("status=%s, error=%q, starts=%d", run.Status, run.Err, len(a.starts))
			}
			prompt := (<-a.starts).Task
			if strings.Contains(prompt, content) == symlink || strings.Contains(prompt, "past-limit-marker") {
				t.Fatal("managed guideline read was not confined and bounded")
			}
		})
	}
}

func TestPinnedRejectsSourceAsRetentionRoot(t *testing.T) {
	for _, leaf := range []string{"managed-worktrees", "MANAGED-WORKTREES"} {
		t.Run(leaf, func(t *testing.T) { pinnedRejectRetentionRoot(t, leaf) })
	}
}

func pinnedRejectRetentionRoot(t *testing.T, leaf string) {
	t.Helper()
	a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}
	s, settings, args, _ := pinnedFixture(t, a)
	repo := filepath.Join(s.cfgDir, leaf)
	initRepo(t, repo)
	if _, err := os.Stat(filepath.Join(s.cfgDir, "managed-worktrees")); os.IsNotExist(err) {
		t.Skip("filesystem aliases with different case are distinct")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	s.cfg.Orchestrator.Workers[0].Repo = repo
	s.cfg.Orchestrator.Repos = []string{repo}
	if err := pinnedEnqueue(s, settings, args); err != nil {
		t.Fatal(err)
	}
	if run := pinnedWait(t, s); run.Status != "error" || len(a.starts) != 0 {
		t.Errorf("source used as retention root: status=%s starts=%d", run.Status, len(a.starts))
	}
	if runGit(t, repo, "status", "--porcelain", "--untracked-files=all") != "" {
		t.Error("workspace preparation modified source")
	}
}

func TestPinnedRejectsRevokedQueuedDispatch(t *testing.T) {
	for _, change := range []string{"mode", "binding", "policy", "source replacement"} {
		t.Run(change, func(t *testing.T) {
			a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}
			s, settings, args, repo := pinnedFixture(t, a)
			s.agentSema <- struct{}{}
			func() {
				defer func() { <-s.agentSema }()
				if err := pinnedEnqueue(s, settings, args); err != nil {
					t.Fatal(err)
				}
				switch change {
				case "mode":
					s.cfg.Features.ManagedAgent = false
				case "binding":
					s.cfg.Orchestrator.Workers = nil
				case "policy":
					s.cfg.Orchestrator.Repos = nil
				case "source replacement":
					if err := os.Rename(repo, repo+"-moved"); err != nil {
						t.Fatal(err)
					}
					initRepo(t, repo)
				}
			}()
			run := pinnedWait(t, s)
			if run.Status != "error" || len(a.starts) != 0 {
				t.Fatalf("revoked dispatch reached execution: status=%s starts=%d", run.Status, len(a.starts))
			}
		})
	}
}

func TestPinnedIgnoresInheritedGitOverridesAndHooks(t *testing.T) {
	a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventResult, Text: "ok"}}}
	s, settings, args, repo := pinnedFixture(t, a)
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	pinnedWrite(t, hook, "#!/bin/sh\nprintf ran > hook-ran\n")
	if err := os.Chmod(hook, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "missing.git"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	if err := pinnedEnqueue(s, settings, args); err != nil {
		t.Fatal(err)
	}
	run := pinnedWait(t, s)
	if run.Status != "done" || len(a.starts) != 1 {
		t.Fatalf("status=%s, error=%q, starts=%d", run.Status, run.Err, len(a.starts))
	}
	if _, err := os.Stat(filepath.Join((<-a.starts).Workdir, "hook-ran")); !os.IsNotExist(err) {
		t.Fatalf("post-checkout hook was not suppressed: %v", err)
	}
}

type pinnedHeldAdapter struct {
	dispatchTestAgent
	stream chan agent.Event
}

func (a *pinnedHeldAdapter) Run(_ context.Context, opts agent.RunOpts) (<-chan agent.Event, error) {
	a.starts <- opts
	return a.stream, nil
}

func TestPinnedCancellationRetainsDirtyWorkspace(t *testing.T) {
	a := &pinnedHeldAdapter{dispatchTestAgent: dispatchTestAgent{starts: make(chan agent.RunOpts, 1)}, stream: make(chan agent.Event)}
	defer close(a.stream)
	s, settings, args, repo := pinnedFixture(t, a)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pin, err := workspace.ResolvePin(ctx, repo, s.cfg.Orchestrator.Repos, "")
	if err != nil {
		t.Fatal(err)
	}
	row := &bgRun{Status: "running"}
	if err := s.persistRun(row); err != nil {
		t.Fatal(err)
	}
	args.pinned, args.runRowID = &pin, row.DBID
	done := make(chan error, 1)
	go func() {
		_, err := s.finishDispatch(ctx, 0, "admin", "dispatch", args, &s.cfg.Orchestrator.Workers[0], settings.Name, settings, 0, nil, nil)
		done <- err
	}()
	var dir string
	select {
	case opts := <-a.starts:
		dir = opts.Workdir
	case err := <-done:
		t.Fatalf("dispatch exited before cancellation: %v", err)
	case <-time.After(6 * time.Second):
		t.Fatal("dispatch never started")
	}
	file := filepath.Join(dir, "dirty.txt")
	pinnedWrite(t, file, "retained after cancel")
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("dispatch did not report cancellation: %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("canceled dispatch did not return while adapter was still draining")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "retained after cancel" {
		t.Fatal("dirty workspace was not retained")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "owner")); err != nil {
		t.Fatal("canceled run lost its workspace ownership record")
	}
}

func TestPinnedRetainsFailedAttemptsSeparately(t *testing.T) {
	a := &dispatchTestAgent{starts: make(chan agent.RunOpts, 1), events: []agent.Event{{Type: agent.EventError, Text: "fixture failure"}}}
	s, settings, args, repo := pinnedFixture(t, a)
	pinnedWrite(t, filepath.Join(repo, ".console-preserved"), "tracked marker")
	runGit(t, repo, "add", ".console-preserved")
	runGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "marker")
	baseline := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	first := ""
	for range 2 {
		if err := pinnedEnqueue(s, settings, args); err != nil {
			t.Fatal(err)
		}
		run := pinnedWait(t, s)
		if run.Status != "error" || len(a.starts) != 1 {
			t.Fatalf("status=%s, error=%q, starts=%d", run.Status, run.Err, len(a.starts))
		}
		wt := (<-a.starts).Workdir
		marker, err := os.ReadFile(filepath.Join(wt, ".console-preserved"))
		if err != nil || string(marker) != "tracked marker" {
			t.Errorf("tracked marker overwritten: got %q, err=%v", marker, err)
		}
		owner, err := os.ReadFile(filepath.Join(filepath.Dir(wt), "owner"))
		if want := fmt.Sprintf("run_id=%d\nbaseline=%s\n", run.ID, baseline); err != nil || string(owner) != want {
			t.Errorf("missing or incorrect ownership record: got %q, want %q, err=%v", owner, want, err)
		}
		if first == "" {
			first = wt
			pinnedWrite(t, filepath.Join(wt, "retained.txt"), "first attempt")
		} else {
			data, err := os.ReadFile(filepath.Join(first, "retained.txt"))
			if wt == first || err != nil || string(data) != "first attempt" {
				t.Fatal("second attempt did not preserve the first checkout")
			}
		}
	}
}
