package server

import (
	"fmt"
	"strings"
)

// traceContext carries the RFC-012 stage 1b attribution (issue #176) for one
// dispatched worker run or brain turn: the parent work item id, the attempt
// number (worker runs only) and the executor role. It rides to the gateway
// as request headers the CLI subprocess cannot see but its LLM traffic does:
// X-Fusion-Work-Item / X-Fusion-Attempt-Id / X-Fusion-Correlation-Id.
//
// The gateway honors the task headers only from trusted keys
// (correlation.trusted_task_keys or the master key) and records one
// metadata row per unique request — the parent-task total is the sum of
// those unique rows, never a console-side aggregate added on top. Traffic
// that cannot be correlated stays unattributed (never estimated).
type traceContext struct {
	WorkItem   string
	Attempt    int    // 0 for brain turns
	Role       string // "brain" | "worker"
	WorkerName string // dispatched worker/agent name; empty for brain turns
}

// correlationID returns the deterministic client-supplied correlation id for
// this context. Deterministic (not random) so the bill leg can query the
// gateway by id without persisting it: one worker attempt = one id, all
// brain turns of one work item share one brain id.
func (tc traceContext) correlationID() string {
	if tc.Role == "brain" {
		return fmt.Sprintf("fcon-%s-brain", tc.WorkItem)
	}
	return fmt.Sprintf("fcon-%s-a%d-worker", tc.WorkItem, tc.Attempt)
}

// headers returns the wire headers in stable order.
func (tc traceContext) headers() [][2]string {
	h := [][2]string{
		{"X-Fusion-Correlation-Id", tc.correlationID()},
		{"X-Fusion-Work-Item", tc.WorkItem},
	}
	if tc.Attempt > 0 {
		h = append(h, [2]string{"X-Fusion-Attempt-Id", fmt.Sprintf("a%d", tc.Attempt)})
	}
	if tc.Role == "worker" && tc.WorkerName != "" {
		h = append(h, [2]string{"X-Fusion-Agent", tc.WorkerName})
	}
	return h
}

// attributionEnv returns the env vars that make the CLI subprocess send the
// attribution headers on every LLM request. claude-family CLIs differ in the
// env var they read: fusion-code (claude fork) reads FUSION_CUSTOM_HEADERS,
// plain claude reads ANTHROPIC_CUSTOM_HEADERS — both parse curl-style
// "Name: Value" lines, newline separated. Other CLIs (codex/opencode) have
// no header env: their usage stays unattributed by design, and the caller
// logs that once. Returns nil when tc is nil/empty.
func attributionEnv(cmdBase string, tc *traceContext) map[string]string {
	if tc == nil || strings.TrimSpace(tc.WorkItem) == "" {
		return nil
	}
	var envKey string
	switch {
	case strings.HasPrefix(cmdBase, "fusion-code"):
		envKey = "FUSION_CUSTOM_HEADERS"
	case strings.HasPrefix(cmdBase, "claude"):
		envKey = "ANTHROPIC_CUSTOM_HEADERS"
	default:
		return nil
	}
	lines := make([]string, 0, 3)
	for _, h := range tc.headers() {
		lines = append(lines, h[0]+": "+h[1])
	}
	return map[string]string{envKey: strings.Join(lines, "\n")}
}
