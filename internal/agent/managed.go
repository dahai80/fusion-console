// Managed CLI runs (v1.6 spec 5.3): when features.managed_agent is on, a
// dispatched claude-family run carries a generated per-invocation settings
// file whose PreToolUse hook routes every tool call through the shared
// fusion-harness tool_admit gate (L0-L2 fences, pending-approval long-poll,
// timeout default deny). Bypass flags are rejected — a managed run is never
// unguarded. Unmanaged runs are untouched.
package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// ManagedOpts carries the harness admission wiring for one run.
type ManagedOpts struct {
	AdmitSocket  string        // harness service UDS socket
	AdmitTimeout time.Duration // pending-approval wait cap; 0 = 60s
	HookCommand  string        // full hook command line (console binary + "tooladmit ...")
}

// managedBypassFlags are the CLI arguments a managed run must never carry.
var managedBypassFlags = []string{"--dangerously-skip-permissions", "--yolo"}

// validateManaged rejects bypass modes/args on a managed run.
func validateManaged(opts RunOpts) error {
	if opts.PermissionMode == "bypassPermissions" {
		return fmt.Errorf("managed run: bypassPermissions is not allowed (spec 5.3: bypass flags disabled)")
	}
	for _, a := range opts.ExtraArgs {
		for _, flag := range managedBypassFlags {
			if a == flag {
				return fmt.Errorf("managed run: %s is not allowed (spec 5.3)", flag)
			}
		}
	}
	return nil
}

// managedHookDoc builds the settings hooks block: one catch-all PreToolUse
// command hook. The hook timeout (seconds, claude kills the hook process
// after this) covers the admission deadline plus transport slack.
func managedHookDoc(m *ManagedOpts) map[string]any {
	wait := m.AdmitTimeout
	if wait == 0 {
		wait = 60 * time.Second
	}
	secs := int(wait/time.Second) + 5
	return map[string]any{
		"PreToolUse": []any{
			map[string]any{
				"matcher": "*",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": m.HookCommand,
						"timeout": secs,
					},
				},
			},
		},
	}
}

// claudeRunSettings writes the per-invocation --settings file: the
// ANTHROPIC_*/FUSION_* provider env block when present (provider override)
// plus the managed PreToolUse hooks when managed is set, plus the
// permissions.allow rules when allow is non-empty — merged into one
// file because the CLI takes one --settings per run. Returns the path
// ("" = nothing to write) and a cleanup func that is always safe to call.
func claudeRunSettings(env map[string]string, managed *ManagedOpts, allow []string) (string, func(), error) {
	noop := func() {}
	doc := map[string]any{}
	overrides := map[string]string{}
	for k, v := range env {
		if len(k) >= 10 && k[:10] == "ANTHROPIC_" ||
			k == "FUSION_BASE_URL" || k == "FUSION_AUTH_TOKEN" || k == "FUSION_CLIENT_KEY" {
			overrides[k] = v
		}
	}
	if len(overrides) > 0 {
		doc["env"] = overrides
	}
	if managed != nil {
		doc["hooks"] = managedHookDoc(managed)
	}
	if len(allow) > 0 {
		doc["permissions"] = map[string]any{"allow": append([]string(nil), allow...)}
	}
	if len(doc) == 0 {
		return "", noop, nil
	}
	f, err := os.CreateTemp("", "fc-claude-settings-*.json")
	if err != nil {
		return "", noop, fmt.Errorf("claude settings temp file: %w", err)
	}
	err = json.NewEncoder(f).Encode(doc)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		os.Remove(f.Name())
		return "", noop, fmt.Errorf("claude settings write: %v", err)
	}
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}
