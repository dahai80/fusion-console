package server

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/config"
)

// Managed-worker helpers. v1.6: the console keeps no private planner loop
// and no LLM tool registrations — dispatch decisions belong to fusion-cowork;
// these helpers back the retained UI dispatch routes and managed workers.

const contributionWorkflow = "Work on a topic branch and run the relevant tests. Follow the user's publication request. For a requested pull request, push only the topic branch, describe the problem, fix and test results in the PR, and report its URL. Leave the merge to the repository owner."

// agentsRoot is the worktree parent root and the managed workers' sandbox
// base. When the brain is bound to a local repo that repo dir
// is the root; otherwise the configured brain work dir (created on demand),
// else the historical <config dir>/agents default.
func (s *Server) agentsRoot() string {
	if repo := strings.TrimSpace(s.orchestrationSnapshot().BrainRepo); repo != "" && !isRepoURL(repo) {
		if st, err := os.Stat(repo); err == nil && st.IsDir() {
			return repo
		}
		log.Printf("orchestrator: brain repo %s not found or not a directory — falling back to work dir", repo)
	}
	return s.brainBaseDir()
}

// brainBaseDir resolves (and creates) the brain work dir: the configured
// value with ~ / relative paths expanded, else <config dir>/agents.
func (s *Server) brainBaseDir() string {
	d := strings.TrimSpace(s.orchestrationSnapshot().BrainWorkDir)
	if d != "" {
		if d == "~" || strings.HasPrefix(d, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				d = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(d, "~"), "/"))
			}
		}
		if !filepath.IsAbs(d) {
			if abs, err := filepath.Abs(d); err == nil {
				d = abs
			}
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			log.Printf("orchestrator: brain work dir %s unusable (%v) — falling back to default root", d, err)
		} else {
			return d
		}
	}
	return filepath.Join(s.cfgDir, "agents")
}

func (s *Server) orchestrationSnapshot() config.OrchestratorConfig {
	s.orchestrationMu.RLock()
	defer s.orchestrationMu.RUnlock()
	if s.cfg == nil {
		return config.OrchestratorConfig{}
	}
	orch := s.cfg.Orchestrator
	orch.Workers = slices.Clone(orch.Workers)
	orch.Repos = slices.Clone(orch.Repos)
	return orch
}

func (s *Server) workerConfig(name string) *config.WorkerConfig {
	return workerConfigFrom(s.orchestrationSnapshot().Workers, name)
}

func workerConfigFrom(workers []config.WorkerConfig, name string) *config.WorkerConfig {
	for i := range workers {
		w := &workers[i]
		if w.Name != "" && w.Name == name {
			return w
		}
	}
	for i := range workers {
		w := &workers[i]
		if w.Name == "" && w.Agent == name {
			return w
		}
	}
	return nil
}

// resolveWorkerTarget maps a dispatch id (worker name or agent type) to the
// agent CLI that backs it plus its worker entry (nil = bare agent type with
// no worker config). Named workers win over agent-type matches so multiple
// workers can share one CLI.
func (s *Server) resolveWorkerTarget(id string) (cli string, wk *config.WorkerConfig) {
	if w := s.workerConfig(id); w != nil {
		return w.Agent, w
	}
	return id, nil
}

// resolveWorkerByRepo maps a repo path a dispatch brief passed back to
// the worker that owns it: prefer its configured workspace, then its repo
// binding, then a legacy unbound worker named after the checkout.
func (s *Server) resolveWorkerByRepo(repoPath string) *config.WorkerConfig {
	repoPath = strings.TrimSpace(repoPath)
	if repoPath == "" {
		return nil
	}
	base := strings.TrimSuffix(filepath.Base(repoPath), "/")
	workers := s.orchestrationSnapshot().Workers
	for i := range workers {
		w := &workers[i]
		if !w.Enabled {
			continue
		}
		if wd := s.cfg.ResolveWorkerDir(*w); wd == repoPath {
			return w
		}
	}
	for i := range workers {
		w := &workers[i]
		if w.Enabled && w.Repo != "" && sameDispatchRepo(repoPath, w.Repo) {
			return w
		}
	}
	for i := range workers {
		w := &workers[i]
		if w.Enabled && w.Name == base && w.Repo == "" {
			return w
		}
	}
	return nil
}

// providerEnv resolves a worker's forced provider (agent settings override,
// else the wizard worker config) into subprocess env vars plus an optional
// model override. The third return is a user-facing notice describing any
// fallback to the CLI's own default (empty when the configured provider
// applies cleanly) — surfaced to the chat stream so a silently ignored model
// binding is visible to the user, not only in server logs.
// Anthropic-compatible providers speak the ANTHROPIC_* env
// family; OpenAI-compatible and gateway providers speak the OPENAI_* family.
// Empty result = the CLI uses its own default login.
func (s *Server) providerEnv(cli string, wk *config.WorkerConfig) (map[string]string, string, string) {
	// A worker with no LLM settings at all runs on its own system
	// configuration (the CLI's own login and default model) — the agent-type
	// level provider forcing does not reach it. The worker card's
	// 「工具自己的设置」 label is the contract; partial settings (model
	// without a provider) still inherit the agent-type provider.
	if wk != nil && strings.TrimSpace(wk.ProviderID) == "" && strings.TrimSpace(wk.Model) == "" {
		return nil, "", ""
	}
	pid := ""
	agentModel := ""
	for _, a := range s.cfg.Agent {
		if a.Name == cli {
			if a.ProviderID != "" {
				pid = a.ProviderID
			}
			agentModel = a.Model
		}
	}
	if pid == "" && wk != nil {
		pid = wk.ProviderID
	}
	if wk != nil && wk.Model != "" {
		// Worker-level override beats the agent-type default.
		agentModel = wk.Model
	}
	if pid == "" {
		// No forced provider, but a per-worker model can still apply on top
		// of the CLI's own login.
		if wk != nil && strings.TrimSpace(wk.Model) != "" {
			return nil, strings.TrimSpace(wk.Model), ""
		}
		return nil, "", ""
	}
	var prov *config.Provider
	for i := range s.cfg.Provider {
		if s.cfg.Provider[i].ID == pid {
			prov = &s.cfg.Provider[i]
		}
	}
	if as := s.agentSettings(cli); agent.ProtocolFor(as.Name, as.Protocol) == agent.ProtocolAgyStreamJSON {
		// agy only runs on its own Google login; there is no endpoint/key
		// override to inject. Keep the model, report the ignored binding.
		log.Printf("orchestrator: worker %s: agy ignores provider %s, using its own login", cli, pid)
		return nil, strings.TrimSpace(agentModel), "agy runs on its own Google login — provider " + pid + " is ignored for " + cli
	}
	if prov == nil || !prov.Enabled {
		log.Printf("orchestrator: worker %s: provider %s not found or disabled, using CLI default", cli, pid)
		return nil, "", "configured provider " + pid + " not found or disabled for " + cli + " — falling back to the CLI default login/model"
	}
	key, err := config.GetAPIKey(providerKeyID(prov))
	if err != nil || key == "" {
		log.Printf("orchestrator: worker %s: provider %s has no stored key, using CLI default", cli, pid)
		return nil, "", "provider " + prov.Name + " has no stored API key for " + cli + " — falling back to the CLI default login/model"
	}
	// atlascode ignores OPENAI_* env when its settings.json resolves a
	// provider, so forcing goes through a settings.json merge instead
	// (user-ruled approach, see atlasconfig.go).
	settings := s.agentSettings(cli)
	cmdBase := filepath.Base(agent.CommandFor(settings.Name, settings.Command))
	if cmdBase == "atlascode" || cmdBase == "atlas" {
		if prov.Type != "openai_compat" && prov.Type != "gateway" {
			log.Printf("orchestrator: worker %s: atlascode needs an openai_compat provider, %s is %q", cli, pid, prov.Type)
			return nil, "", "provider " + prov.Name + " is " + string(prov.Type) + " but atlascode needs openai_compat — falling back to the CLI default login/model"
		}
		modelID := agentModel
		if modelID == "" {
			modelID = prov.DefaultModel()
		}
		ref, err := writeAtlasProvider(prov, modelID)
		if err != nil {
			log.Printf("orchestrator: worker %s: atlas settings write failed: %v", cli, err)
			return nil, "", "atlascode settings write failed (" + err.Error() + ") — falling back to the CLI default login/model"
		}
		log.Printf("orchestrator: worker %s forced to provider %s via atlas settings (%s)", cli, pid, ref)
		return map[string]string{"PROVIDER_ID": pid}, ref, ""
	}
	env := map[string]string{"PROVIDER_ID": pid}
	// Model precedence: per-agent override > provider default (pool head).
	// Anthropic keeps its historical contract: the model is forced via
	// ANTHROPIC_MODEL env only, so --model stays unset for claude.
	model := agentModel
	if model == "" {
		model = prov.DefaultModel()
	}
	// The env family follows the CLI protocol, not the provider type:
	// claude-protocol CLIs (claude, fusion-code) only honor ANTHROPIC_*,
	// codex/opencode CLIs only honor OPENAI_*. Injecting the wrong family
	// is silently ignored by the CLI, which then dials its default endpoint
	// and fails with "Unable to connect" (run #99: fusion-code + gateway).
	proto := agent.ProtocolFor(settings.Name, settings.Protocol)
	switch prov.Type {
	case "anthropic_compat":
		if proto != agent.ProtocolClaudeStreamJSON {
			log.Printf("orchestrator: worker %s: provider %s serves the Anthropic protocol but %s does not, using CLI default", cli, pid, cli)
			return nil, "", "provider " + prov.Name + " serves the Anthropic protocol but " + cli + " needs an OpenAI-compatible endpoint — falling back to the CLI default login/model"
		}
		env["ANTHROPIC_BASE_URL"] = prov.BaseURL
		env["ANTHROPIC_AUTH_TOKEN"] = key
		if model != "" {
			env["ANTHROPIC_MODEL"] = model
		}
		// fusion-code ignores ANTHROPIC_* entirely (its seam client resolves
		// x-api-key from FUSION_CLIENT_KEY and Bearer from FUSION_AUTH_TOKEN),
		// so the ANTHROPIC_* family alone authenticates nothing on it — the
		// request reaches the endpoint with no credential and fails with
		// "Missing API key" (run #106: code-research worker, 2026-12-05).
		if cmdBase == "fusion-code" {
			fusionCodeEnv(env, prov.BaseURL, key)
		}
		log.Printf("orchestrator: worker %s forced to provider %s (anthropic_compat) model=%q via env", cli, pid, model)
		return env, "", ""
	case "gateway":
		// The gateway is dual-protocol (/v1/messages and /v1/chat/completions
		// on the same base URL), so the env family follows the CLI protocol.
		if proto == agent.ProtocolClaudeStreamJSON {
			// Anthropic-family SDKs append /v1/messages themselves — strip
			// the OpenAI-style /v1 suffix the provider config carries.
			base := strings.TrimSuffix(strings.TrimSuffix(prov.BaseURL, "/"), "/v1")
			// fusion-code (claude fork) dials FUSION_BASE_URL for its cloud
			// path and ignores ANTHROPIC_BASE_URL alone (verified on 0.8.5);
			// plain claude reads ANTHROPIC_BASE_URL. Set both. Its auto-MLX
			// topology probe also hijacks localhost base URLs unless a
			// client key is present, so ride ANTHROPIC_AUTH_TOKEN.
			env["FUSION_BASE_URL"] = base
			env["ANTHROPIC_BASE_URL"] = base
			env["ANTHROPIC_AUTH_TOKEN"] = key
			if model != "" {
				env["ANTHROPIC_MODEL"] = model
			}
			// fusion-code reads the FUSION_* credential family, never
			// ANTHROPIC_* (see fusionCodeEnv).
			if cmdBase == "fusion-code" {
				fusionCodeEnv(env, "", key)
			}
			log.Printf("orchestrator: worker %s forced to provider %s (gateway, anthropic protocol) model=%q via env", cli, pid, model)
			// fusion-code's settings.json `model` field outranks
			// ANTHROPIC_MODEL env, so force the model via --model as well.
			return env, model, ""
		}
		env["OPENAI_BASE_URL"] = prov.BaseURL
		env["OPENAI_API_KEY"] = key
	case "openai_compat":
		if proto == agent.ProtocolClaudeStreamJSON {
			log.Printf("orchestrator: worker %s: provider %s serves only the OpenAI protocol but %s needs ANTHROPIC_*, using CLI default", cli, pid, cli)
			return nil, "", "provider " + prov.Name + " serves only the OpenAI protocol but " + cli + " needs an Anthropic-compatible endpoint — falling back to the CLI default login/model"
		}
		env["OPENAI_BASE_URL"] = prov.BaseURL
		env["OPENAI_API_KEY"] = key
	default:
		log.Printf("orchestrator: worker %s: provider %s type %q not injectable, using CLI default", cli, pid, prov.Type)
		return nil, "", "provider " + prov.Name + " type " + string(prov.Type) + " is not injectable for " + cli + " — falling back to the CLI default login/model"
	}
	log.Printf("orchestrator: worker %s forced to provider %s (%s) model=%q", cli, pid, prov.Type, model)
	// Per-worker model override wins over the provider default.
	if wk != nil && strings.TrimSpace(wk.Model) != "" {
		model = strings.TrimSpace(wk.Model)
		if _, ok := env["ANTHROPIC_BASE_URL"]; ok {
			env["ANTHROPIC_MODEL"] = model
		}
	}
	return env, model, ""
}

// fusionCodeEnv adds the credential family the fusion-code CLI actually
// reads. Its seam client resolves the x-api-key from FUSION_CLIENT_KEY and
// the Bearer token from FUSION_AUTH_TOKEN, and dials FUSION_BASE_URL for the
// endpoint — the ANTHROPIC_* family is silently ignored (verified against
// 0.8.5 and 0.8.83 sources: zero references). Callers already set
// FUSION_BASE_URL on the gateway path, so an empty base leaves it untouched.
func fusionCodeEnv(env map[string]string, base, key string) {
	if base != "" {
		env["FUSION_BASE_URL"] = base
	}
	env["FUSION_AUTH_TOKEN"] = key
	env["FUSION_CLIENT_KEY"] = key
}

// normalizeRepo extracts the short name used by older planner calls.
func normalizeRepo(repo string) string {
	r := strings.TrimSpace(repo)
	r = strings.TrimSuffix(r, "/")
	r = strings.TrimSuffix(r, ".git")
	if i := strings.LastIndexAny(r, "/\\"); i >= 0 {
		r = r[i+1:]
	}
	return strings.ToLower(r)
}

func isolationOf(wk *config.WorkerConfig) string {
	if wk == nil || wk.Isolation == "" {
		return "workspace"
	}
	return wk.Isolation
}

// workerWorkspaceBrief describes the worker's own workspace in one line so
// the agent never asks the user for its work dir or repository — it already
// runs in the right place with the repo synced.
func (s *Server) workerWorkspaceBrief(name string, wk *config.WorkerConfig, workdir string) string {
	return s.workspaceBrief(name, wk, workdir, false)
}

func (s *Server) workspaceBrief(name string, wk *config.WorkerConfig, workdir string, pinned bool) string {
	if wk == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("[workspace] You are worker " + name + ", running in " + workdir)
	switch wk.Isolation {
	case "github":
		b.WriteString(" — a checkout of GitHub repo " + strings.TrimSpace(wk.Repo))
		if wk.RepoBranch != "" {
			b.WriteString(" (branch " + strings.TrimSpace(wk.RepoBranch) + ")")
		}
		b.WriteString(", already synced to the latest upstream commit before this run")
	case "worktree":
		if repo := strings.TrimSpace(wk.Repo); repo != "" {
			b.WriteString(" — a fresh worktree branched from local repo " + repo)
		}
	default: // standalone
		b.WriteString(" — a dedicated workspace")
	}
	b.WriteString(". Work inside this directory and report any missing prerequisites.")
	b.WriteString("\n[workflow] " + contributionWorkflow)
	// The claude CLI auto-reads CLAUDE.md from the working dir; AGENTS.md is
	// injected explicitly so both convention files reach the worker.
	var g string
	if pinned {
		g = pinnedGuidelines(workdir)
	} else {
		g = workspaceGuidelines(workdir, 4*1024, "AGENTS.md")
	}
	if g != "" {
		b.WriteString("\nWorkspace conventions (AGENTS.md):\n" + g)
	}
	return b.String()
}

// createWorktree adds a detached git worktree of repo under the agents root.
// The repo path must pass the configured whitelist (empty whitelist = any
// fusion repo under the workspace root). The worktree is left in place after
// the run so results stay inspectable via read_artifact.
func (s *Server) createWorktree(repo, agentName string) (string, error) {
	abs := repo
	if !filepath.IsAbs(abs) {
		return "", fmt.Errorf("repo path must be absolute: %s", repo)
	}
	if allowed := s.orchestrationSnapshot().Repos; len(allowed) > 0 {
		ok := false
		for _, a := range allowed {
			if a == abs || strings.HasPrefix(abs, a+string(filepath.Separator)) {
				ok = true
				break
			}
		}
		if !ok {
			return "", fmt.Errorf("repo %s is not in the configured whitelist", repo)
		}
	}
	if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
		return "", fmt.Errorf("repo has no .git: %s", abs)
	}
	root := s.agentsRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("agents root: %v", err)
	}
	wt := filepath.Join(root, fmt.Sprintf("%s-wt-%d", agentName, time.Now().Unix()))
	cmd := exec.Command("git", "-C", abs, "worktree", "add", "--detach", wt, "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("worktree add failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	slug := filepath.Base(wt)
	// Hidden ref (issue #45 F6b): pin the worktree's HEAD in the source repo
	// before any delivery so the run's commits survive collection — the ref
	// lives in the shared refs namespace and no cleanup path touches it.
	head, err := exec.Command("git", "-C", wt, "rev-parse", "HEAD").Output()
	if err == nil {
		ref := "refs/console-tasks/" + slug
		if out, err := exec.Command("git", "-C", abs, "update-ref", ref, strings.TrimSpace(string(head))).CombinedOutput(); err != nil {
			log.Printf("orchestrator: hidden ref write failed %s: %v: %s", ref, err, strings.TrimSpace(string(out)))
		} else {
			log.Printf("orchestrator: hidden ref written %s = %s", ref, strings.TrimSpace(string(head)))
		}
	} else {
		log.Printf("orchestrator: worktree HEAD read failed: %v", err)
	}
	// Uncommitted snapshot replay (issue #45 F6a): agents must see
	// work-in-progress. git stash create records tracked changes as a
	// dangling commit WITHOUT touching the source working tree or stash list;
	// untracked files are copied over separately (bounded).
	if snap := strings.TrimSpace(runGitOut(abs, "stash", "create")); snap != "" {
		if out, err := exec.Command("git", "-C", wt, "checkout", snap, "--", ".").CombinedOutput(); err != nil {
			log.Printf("orchestrator: snapshot replay failed (%s): %v: %s", snap, err, strings.TrimSpace(string(out)))
		} else {
			log.Printf("orchestrator: uncommitted snapshot replayed into %s (%s)", wt, snap)
		}
	}
	copyUntrackedFiles(abs, wt)
	log.Printf("orchestrator: worktree created %s (from %s)", wt, abs)
	return wt, nil
}

// preserveFailedWorktree writes the .console-preserved marker into a failed
// worktree run's workspace (issue #45 F6c): the worktree stays in place with
// the failure recorded, and the failed dispatch card offers one-click
// re-dispatch. Never deletes anything — preservation is the point.
func (s *Server) preserveFailedWorktree(workdir string, runErr error) {
	if workdir == "" || runErr == nil {
		return
	}
	marker := filepath.Join(workdir, ".console-preserved")
	body := fmt.Sprintf("preserved after failed delivery at %s\nerror: %s\n", time.Now().UTC().Format(time.RFC3339), runErr)
	if err := os.WriteFile(marker, []byte(body), 0o644); err != nil {
		log.Printf("orchestrator: preserved marker write failed %s: %v", marker, err)
		return
	}
	log.Printf("orchestrator: failed worktree preserved %s (%v) — re-dispatch from the dispatch panel", workdir, runErr)
}

// runGitOut runs git in dir and returns trimmed stdout (empty on error).
// The single-spread form matches repo.go — this toolchain (go1.26.3) rejects
// mixing fixed args with a slice spread in one variadic call.
func runGitOut(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// copyUntrackedFiles copies the source repo's untracked files (git
// ls-files --others --exclude-standard) into the worktree so agents see the
// full work-in-progress state. Bounded: at most 200 files and 1MB each —
// anything beyond is skipped with a log line, never fails the worktree.
func copyUntrackedFiles(src, dst string) {
	out, err := exec.Command("git", "-C", src, "ls-files", "--others", "--exclude-standard").Output()
	if err != nil {
		log.Printf("orchestrator: untracked file list failed: %v", err)
		return
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return
	}
	if len(lines) > 200 {
		log.Printf("orchestrator: %d untracked files, copying first 200 only", len(lines))
		lines = lines[:200]
	}
	for _, rel := range lines {
		rel = strings.TrimSpace(rel)
		if rel == "" || strings.Contains(rel, "..") {
			continue
		}
		in, err := os.Open(filepath.Join(src, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		st, statErr := in.Stat()
		if statErr != nil || st.IsDir() || st.Size() > 1024*1024 {
			in.Close()
			if statErr == nil {
				log.Printf("orchestrator: untracked file skipped %s (%d bytes)", rel, st.Size())
			}
			continue
		}
		dstPath := filepath.Join(dst, filepath.FromSlash(rel))
		if mkdirErr := os.MkdirAll(filepath.Dir(dstPath), 0o755); mkdirErr != nil {
			in.Close()
			continue
		}
		outFile, err := os.Create(dstPath)
		if err != nil {
			in.Close()
			continue
		}
		if _, err := io.Copy(outFile, in); err != nil {
			log.Printf("orchestrator: untracked copy failed %s: %v", rel, err)
		}
		in.Close()
		outFile.Close()
	}
}

func pinnedGuidelines(dir string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		log.Print("dispatch: cannot open pinned checkout for guidelines")
		return ""
	}
	defer root.Close()
	info, err := root.Lstat("AGENTS.md")
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil || !info.Mode().IsRegular() {
		log.Print("dispatch: pinned AGENTS.md is not a readable regular file; ignored")
		return ""
	}
	f, err := root.Open("AGENTS.md")
	if err != nil {
		log.Print("dispatch: cannot open pinned AGENTS.md")
		return ""
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		log.Print("dispatch: pinned AGENTS.md changed during read; ignored")
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 4*1024))
	if err != nil {
		log.Print("dispatch: cannot read pinned AGENTS.md")
		return ""
	}
	return string(data)
}

var guidelineFiles = []string{"CLAUDE.md", "AGENTS.md"}

// workspaceGuidelines reads the requested convention files found directly in
// dir, capped to budget bytes overall. Missing files are skipped silently —
// a workspace may have either, both, or neither.
func workspaceGuidelines(dir string, budget int, names ...string) string {
	if len(names) == 0 {
		names = guidelineFiles
	}
	var b strings.Builder
	for _, name := range names {
		if b.Len() >= budget {
			break
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if len(data) > budget-b.Len() {
			data = data[:budget-b.Len()]
		}
		b.WriteString("--- " + path + " ---\n")
		b.Write(data)
		b.WriteString("\n")
	}
	return b.String()
}
