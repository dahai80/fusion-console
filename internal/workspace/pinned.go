package workspace

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Pin struct {
	repo, commit   string
	source, gitDir os.FileInfo
}

func cleanAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && strings.TrimSpace(path) == path && !strings.ContainsAny(path, "\x00\r\n")
}

func containsPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func checkedSource(ctx context.Context, binding string, allowed []string) (Pin, error) {
	if !cleanAbsolute(binding) || len(allowed) == 0 {
		return Pin{}, errors.New("managed workspace requires a clean absolute local binding and repository allowlist")
	}
	var repo string
	for _, root := range allowed {
		if !cleanAbsolute(root) || !containsPath(root, binding) {
			continue
		}
		a, aErr := filepath.EvalSymlinks(root)
		b, bErr := filepath.EvalSymlinks(binding)
		if aErr == nil && bErr == nil && containsPath(a, b) {
			repo = b
			break
		}
	}
	if repo == "" {
		return Pin{}, errors.New("managed workspace source is outside the repository allowlist or unavailable")
	}
	source, err := os.Stat(repo)
	if err != nil || !source.IsDir() {
		return Pin{}, errors.New("managed workspace source is not a directory")
	}
	gitEntry, err := os.Lstat(filepath.Join(repo, ".git"))
	if err != nil || (!gitEntry.IsDir() && !gitEntry.Mode().IsRegular()) {
		return Pin{}, errors.New("managed workspace source has no regular Git entry")
	}
	root, err := localGit(ctx, repo, "rev-parse", "--show-toplevel")
	if err != nil || root != repo {
		return Pin{}, errors.New("managed workspace source is not a Git checkout root")
	}
	dir, err := localGit(ctx, repo, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return Pin{}, err
	}
	gitDir, err := os.Stat(dir)
	if err != nil || !gitDir.IsDir() {
		return Pin{}, errors.New("managed workspace source Git directory is unavailable")
	}
	return Pin{repo: repo, source: source, gitDir: gitDir}, nil
}

func ResolvePin(ctx context.Context, binding string, allowed []string, requested string) (Pin, error) {
	pin, err := checkedSource(ctx, binding, allowed)
	if err != nil {
		return Pin{}, err
	}
	// Compare strings, never probe a caller-supplied filesystem path.
	if requested != "" && (!cleanAbsolute(requested) || (requested != binding && requested != pin.repo)) {
		return Pin{}, errors.New("managed dispatch repository does not match the local worker binding")
	}
	pin.commit, err = localGit(ctx, pin.repo, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || !validCommit(pin.commit) {
		return Pin{}, errors.New("managed workspace could not pin source HEAD to a full commit")
	}
	return pin, nil
}

func validCommit(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil && (len(value) == 40 || len(value) == 64)
}

func outsideSource(dir string, source os.FileInfo) bool {
	for {
		info, err := os.Stat(dir)
		if err != nil || os.SameFile(info, source) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
}

func (p Pin) Prepare(ctx context.Context, binding string, allowed []string, serverDir string, runID int64) (string, error) {
	if runID <= 0 || !validCommit(p.commit) {
		return "", errors.New("managed workspace requires an execution row and valid pinned commit")
	}
	current, err := checkedSource(ctx, binding, allowed)
	if err != nil {
		return "", err
	}
	if current.repo != p.repo || !os.SameFile(p.source, current.source) || !os.SameFile(p.gitDir, current.gitDir) {
		return "", errors.New("managed workspace source changed after admission")
	}
	base, err := filepath.EvalSymlinks(serverDir)
	if err != nil || !cleanAbsolute(base) || !outsideSource(base, p.source) {
		return "", errors.New("managed workspace requires a trusted server directory outside the source")
	}
	root := filepath.Join(base, "managed-worktrees")
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", errors.New("managed workspace root creation failed")
		}
		info, err = os.Lstat(root)
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || os.SameFile(info, p.source) {
		return "", errors.New("managed workspace root must be a private directory, not a symlink")
	}
	owned, err := os.MkdirTemp(root, fmt.Sprintf("run-%d-", runID))
	if err != nil {
		return "", errors.New("managed execution directory creation failed")
	}
	record := fmt.Sprintf("run_id=%d\nbaseline=%s\n", runID, p.commit)
	if err := os.WriteFile(filepath.Join(owned, "owner"), []byte(record), 0o600); err != nil {
		return "", errors.New("managed workspace ownership record write failed")
	}
	wt := filepath.Join(owned, "checkout")
	if _, err := localGit(ctx, p.repo, "worktree", "add", "--detach", "--lock", "--", wt, p.commit); err != nil {
		return "", err
	}
	if head, err := localGit(ctx, wt, "rev-parse", "--verify", "HEAD"); err != nil || head != p.commit {
		return "", errors.New("managed checkout HEAD does not match its pinned commit")
	}
	if head, err := localGit(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD"); err != nil || head != "HEAD" {
		return "", errors.New("managed checkout is not detached")
	}
	if status, err := localGit(ctx, wt, "status", "--porcelain=v1", "--untracked-files=all", "--ignored", "--ignore-submodules=none"); err != nil || status != "" {
		return "", errors.New("managed checkout is not clean")
	}
	return wt, nil
}

func localGit(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	argv := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "core.sparseCheckout=false", "-c", "submodule.recurse=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", argv...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0"}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	// Local repository configuration is operator-trusted (e.g. checkout filters).
	// Never forward Git output or path-bearing exec errors to the caller.
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("managed workspace Git %s: %w", args[0], ctx.Err())
	}
	if err != nil {
		return "", fmt.Errorf("managed workspace Git %s failed", args[0])
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}
