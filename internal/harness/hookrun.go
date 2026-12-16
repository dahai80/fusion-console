// PreToolUse hook executable logic (v1.6 spec 5.3): claude-family CLIs run
// this as a synchronous blocking hook before every tool call. stdin carries
// the hook JSON ({tool_name, tool_input, session_id, ...}); the exit code is
// the verdict — 0 allow, 2 deny with the reason on stderr. Fail-closed:
// malformed stdin, transport errors and timeouts all deny. A pending
// approval long-polls tool_admit until the deadline, then denies (timeout
// default deny).
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Hook exit codes per the claude hooks contract.
const (
	HookAllow = 0
	HookDeny  = 2
)

// RunToolAdmitHook reads one hook request from in and writes the denial
// reason to errOut. sessionID overrides the stdin session_id when non-empty.
// It returns the process exit code.
func RunToolAdmitHook(ctx context.Context, c *Client, sessionID, user string, in io.Reader, errOut io.Writer) int {
	var req struct {
		SessionID string         `json:"session_id"`
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
	}
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		fmt.Fprintf(errOut, "fusion-console tooladmit: malformed hook stdin: %v\n", err)
		return HookDeny
	}
	if sessionID == "" {
		sessionID = req.SessionID
	}
	deadline := time.Time{}
	if c.Deadline > 0 {
		deadline = time.Now().Add(c.Deadline)
	}
	for {
		admit, err := c.ToolAdmit(ctx, sessionID, user, req.ToolName, req.ToolInput)
		if err != nil {
			fmt.Fprintf(errOut, "fusion-console tooladmit: denied (fail-closed): %v\n", err)
			return HookDeny
		}
		if admit.Allowed {
			return HookAllow
		}
		if !admit.NeedsApproval {
			fmt.Fprintf(errOut, "fusion-console tooladmit: denied by %s: %s\n", admit.BlockedBy, admit.Reason)
			return HookDeny
		}
		// Pending approval: long-poll until the verdict changes or the
		// deadline passes (timeout default deny).
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			fmt.Fprintf(errOut, "fusion-console tooladmit: approval timed out — denied\n")
			return HookDeny
		}
		select {
		case <-ctx.Done():
			fmt.Fprintf(errOut, "fusion-console tooladmit: cancelled — denied\n")
			return HookDeny
		case <-time.After(c.PollInterval):
		}
	}
}
