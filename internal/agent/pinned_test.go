package agent

import (
	"os"
	"testing"
)

func TestPinnedChildEnvironment(t *testing.T) {
	if os.Getenv("PINNED_CHILD_TEST") != "enabled" {
		return
	}
	mode := os.Args[len(os.Args)-1]
	_, gitDir := os.LookupEnv("GIT_DIR")
	_, gitConfig := os.LookupEnv("GIT_CONFIG_COUNT")
	provider := os.Getenv("PINNED_CHILD_PROVIDER") == "fixture"
	if gitDir != (mode == "personal") || gitConfig || provider != (mode == "overlay") {
		t.Fatal("unexpected Git or provider environment at child boundary")
	}
}

func TestPinnedLaunchFiltersGitEnvironment(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PINNED_CHILD_TEST", "enabled")
	t.Setenv("GIT_DIR", "fixture-inherited")
	for _, mode := range []string{"nil env", "overlay", "personal"} {
		t.Run(mode, func(t *testing.T) {
			opts := RunOpts{Workdir: t.TempDir(), PinnedWorkspace: mode != "personal"}
			if mode == "overlay" {
				opts.Env = map[string]string{"GIT_CONFIG_COUNT": "1", "PINNED_CHILD_PROVIDER": "fixture"}
			}
			_, events, err := launch(t.Context(), opts, binary, []string{"-test.run=^TestPinnedChildEnvironment$", "--", mode}, false, parseClaudeJSON)
			if err != nil {
				t.Fatal(err)
			}
			for event := range events {
				if event.Type == EventError {
					t.Fatal("synthetic child did not observe the requested environment")
				}
			}
		})
	}
}
