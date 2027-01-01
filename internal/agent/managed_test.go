package agent

// v1.6 spec 5.3: managed CLI runs carry a generated PreToolUse hook
// settings file (pointing at the fusion-harness tool_admit gate), refuse
// bypass flags, and force a non-bypass permission mode. Unmanaged runs are
// unchanged (features.managed_agent off = legacy behavior).

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClaudeManagedRejectsBypassMode(t *testing.T) {
	_, err := claudeArgs("claude", RunOpts{
		Task: "t", PermissionMode: "bypassPermissions",
		Managed: &ManagedOpts{AdmitSocket: "/tmp/h.sock", HookCommand: "console tooladmit"},
	})
	if err == nil {
		t.Fatal("managed run must reject bypassPermissions")
	}
}

func TestClaudeManagedRejectsBypassExtraArg(t *testing.T) {
	_, err := claudeArgs("claude", RunOpts{
		Task:      "t",
		Managed:   &ManagedOpts{AdmitSocket: "/tmp/h.sock", HookCommand: "console tooladmit"},
		ExtraArgs: []string{"--dangerously-skip-permissions"},
	})
	if err == nil {
		t.Fatal("managed run must reject bypass extra args")
	}
}

func TestClaudeManagedForcesDefaultMode(t *testing.T) {
	args, err := claudeArgs("claude", RunOpts{
		Task: "t", PermissionMode: "acceptEdits",
		Managed: &ManagedOpts{AdmitSocket: "/tmp/h.sock", HookCommand: "console tooladmit"},
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "accept-edits") || strings.Contains(joined, "acceptEdits") {
		t.Fatalf("managed run must not carry an unmanaged permission mode: %v", args)
	}
	if !strings.Contains(joined, "--permission-mode default") {
		t.Fatalf("managed run must pin --permission-mode default: %v", args)
	}
}

func TestClaudeUnmanagedBypassStillAllowed(t *testing.T) {
	// The completed unmanaged path must not be disabled by the managed wiring.
	args, err := claudeArgs("claude", RunOpts{Task: "t", PermissionMode: "bypassPermissions"})
	if err != nil {
		t.Fatalf("unmanaged bypass must stay allowed: %v", err)
	}
	if !strings.Contains(strings.Join(args, " "), "bypassPermissions") {
		t.Fatalf("unmanaged mode lost: %v", args)
	}
}

func TestClaudeManagedSettingsCarryHook(t *testing.T) {
	path, cleanup, err := claudeRunSettings(
		map[string]string{"ANTHROPIC_BASE_URL": "http://127.0.0.1:11432/anthropic"},
		&ManagedOpts{AdmitSocket: "/tmp/h.sock", HookCommand: "/bin/console tooladmit", AdmitTimeout: 45 * time.Second},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	defer os.Remove(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	env, _ := doc["env"].(map[string]any)
	if env == nil || env["ANTHROPIC_BASE_URL"] == "" {
		t.Fatalf("managed settings must keep provider env: %s", raw)
	}
	hooks, _ := doc["hooks"].(map[string]any)
	pre, _ := hooks["PreToolUse"].([]any)
	if len(pre) != 1 {
		t.Fatalf("expected one PreToolUse matcher, got %v", hooks)
	}
	entry, _ := pre[0].(map[string]any)
	cmds, _ := entry["hooks"].([]any)
	first, _ := cmds[0].(map[string]any)
	if first["command"] != "/bin/console tooladmit" {
		t.Fatalf("hook command = %v", first["command"])
	}
	// Hook process timeout must not outlive the admission deadline by much:
	// claude kills hook processes after this many seconds.
	if int(first["timeout"].(float64)) < 45 {
		t.Fatalf("hook timeout = %v, want >= admit timeout 45s", first["timeout"])
	}
}

// The headless builder needs workdir tooling (Bash/Write/Edit) allowed in the
// per-run settings; nothing else in the doc may change shape.
func TestClaudeRunSettingsCarryPermissionsAllow(t *testing.T) {
	path, cleanup, err := claudeRunSettings(nil, nil, []string{"Bash", "Write", "Edit"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	defer os.Remove(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["env"]; ok {
		t.Fatalf("nil env must not emit env block: %s", raw)
	}
	perms, _ := doc["permissions"].(map[string]any)
	allow, _ := perms["allow"].([]any)
	if len(allow) != 3 || allow[0] != "Bash" {
		t.Fatalf("permissions.allow = %v, want [Bash Write Edit]", allow)
	}
	if _, ok := doc["hooks"]; ok {
		t.Fatalf("nil managed must not emit hooks: %s", raw)
	}
}

func TestClaudeRunSettingsNoAllowEmitsNothing(t *testing.T) {
	path, cleanup, err := claudeRunSettings(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if path != "" {
		t.Fatalf("empty settings must skip the file, got %s", path)
	}
}

func TestClaudeUnmanagedSettingsUnchanged(t *testing.T) {
	path, cleanup, err := claudeRunSettings(map[string]string{"ANTHROPIC_BASE_URL": "http://x"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	defer os.Remove(path)
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "PreToolUse") {
		t.Fatalf("unmanaged settings must not carry hooks: %s", raw)
	}
}
