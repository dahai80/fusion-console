package harness

// The PreToolUse hook executable's decision logic: stdin hook JSON in,
// exit 0 (allow) / 2 (deny) out. Fail-closed everywhere: transport errors,
// timeouts and malformed stdin all deny. Pending approval long-polls until
// the admit deadline, then denies (spec 5.3: timeout default deny).

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func hookFake(t *testing.T, delay time.Duration, handler func(method string, params map[string]any) (any, *RPCError)) (string, func()) {
	return startFakeHarness(t, delay, handler)
}

func TestHookAllows(t *testing.T) {
	sock, stop := hookFake(t, 0, func(string, map[string]any) (any, *RPCError) {
		return map[string]any{"allowed": true}, nil
	})
	defer stop()
	code := RunToolAdmitHook(context.Background(), New(sock), "sess-1", "admin",
		strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"ls"},"session_id":"s"}`), io.Discard)
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
}

func TestHookDenies(t *testing.T) {
	sock, stop := hookFake(t, 0, func(string, map[string]any) (any, *RPCError) {
		return map[string]any{"allowed": false, "reason": "L2 write fence"}, nil
	})
	defer stop()
	var errOut strings.Builder
	code := RunToolAdmitHook(context.Background(), New(sock), "s", "admin",
		strings.NewReader(`{"tool_name":"Write","tool_input":{}}`), &errOut)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "L2 write fence") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestHookTransportErrorDenies(t *testing.T) {
	// No socket at all: fail closed.
	c := New("/tmp/definitely-absent-harness.sock")
	code := RunToolAdmitHook(context.Background(), c, "s", "admin",
		strings.NewReader(`{"tool_name":"Bash","tool_input":{}}`), io.Discard)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func TestHookMalformedStdinDenies(t *testing.T) {
	sock, stop := hookFake(t, 0, func(string, map[string]any) (any, *RPCError) {
		return map[string]any{"allowed": true}, nil
	})
	defer stop()
	code := RunToolAdmitHook(context.Background(), New(sock), "s", "admin",
		strings.NewReader("not json"), io.Discard)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func TestHookTimeoutDenies(t *testing.T) {
	sock, stop := hookFake(t, 500*time.Millisecond, func(string, map[string]any) (any, *RPCError) {
		return map[string]any{"allowed": true}, nil
	})
	defer stop()
	c := New(sock)
	c.timeout = 80 * time.Millisecond
	start := time.Now()
	code := RunToolAdmitHook(context.Background(), c, "s", "admin",
		strings.NewReader(`{"tool_name":"Bash","tool_input":{}}`), io.Discard)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("hook did not honor the admit deadline")
	}
}

func TestHookPendingApprovalPollsThenHonorsVerdict(t *testing.T) {
	calls := 0
	sock, stop := hookFake(t, 0, func(string, map[string]any) (any, *RPCError) {
		calls++
		if calls < 3 {
			return map[string]any{"allowed": false, "needs_approval": true, "approval_id": "ap-1"}, nil
		}
		return map[string]any{"allowed": true}, nil
	})
	defer stop()
	c := New(sock)
	c.PollInterval = 10 * time.Millisecond
	code := RunToolAdmitHook(context.Background(), c, "s", "admin",
		strings.NewReader(`{"tool_name":"Bash","tool_input":{}}`), io.Discard)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 after approval", code)
	}
	if calls < 3 {
		t.Fatalf("calls = %d, want long-poll retries", calls)
	}
}

func TestHookPendingApprovalDeadlineDenies(t *testing.T) {
	sock, stop := hookFake(t, 0, func(string, map[string]any) (any, *RPCError) {
		return map[string]any{"allowed": false, "needs_approval": true, "approval_id": "ap-1"}, nil
	})
	defer stop()
	c := New(sock)
	c.PollInterval = 10 * time.Millisecond
	c.Deadline = 60 * time.Millisecond
	var errOut strings.Builder
	code := RunToolAdmitHook(context.Background(), c, "s", "admin",
		strings.NewReader(`{"tool_name":"Bash","tool_input":{}}`), &errOut)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "timed out") && !strings.Contains(errOut.String(), "denied") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}
