package server

import (
	"strings"
	"sync"
	"time"
)

// runStep is one tool call of a background run, as the dispatch card draws
// it: K is the kind (look | run | edit | web | agent | tool), S the one-line
// summary, At the call time (unix ms) for the card's step timings, Fail set
// once the call reported an error.
type runStep struct {
	K    string `json:"k"`
	S    string `json:"s,omitempty"`
	At   int64  `json:"at"`
	Fail bool   `json:"fail,omitempty"`
}

// runTraceKeep bounds the steps kept per run; counts cover every call.
const runTraceKeep = 40

// runTrace records the tool calls of one background run. All methods are
// nil-safe so foreground dispatches (no trace) pass through untouched.
type runTrace struct {
	mu     sync.Mutex
	steps  []runStep
	counts map[string]int
}

// toolKind folds the agent CLIs' tool names into the card's few kinds.
func toolKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case n == "", strings.Contains(n, "todo"):
		return "tool"
	case strings.Contains(n, "edit"), strings.Contains(n, "write"), strings.Contains(n, "patch"), strings.Contains(n, "file_change"):
		return "edit"
	case strings.Contains(n, "bash"), strings.Contains(n, "shell"), strings.Contains(n, "command"), strings.Contains(n, "exec"):
		return "run"
	case strings.Contains(n, "web"), strings.Contains(n, "fetch"), strings.Contains(n, "browser"):
		return "web"
	case n == "task", n == "agent", strings.Contains(n, "subagent"):
		return "agent"
	case strings.Contains(n, "read"), strings.Contains(n, "grep"), strings.Contains(n, "glob"), strings.Contains(n, "search"),
		n == "ls", strings.Contains(n, "list"), strings.Contains(n, "view"):
		return "look"
	}
	return "tool"
}

func (t *runTrace) add(name, detail string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	k := toolKind(name)
	t.counts[k]++
	t.steps = append(t.steps, runStep{K: k, S: truncateRunes(strings.TrimSpace(detail), 160), At: time.Now().UnixMilli()})
	if len(t.steps) > runTraceKeep {
		t.steps = append(t.steps[:0:0], t.steps[len(t.steps)-runTraceKeep:]...)
	}
}

// fail marks the most recent call that has not failed yet; a stray failure
// with no call recorded still counts.
func (t *runTrace) fail() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	t.counts["fail"]++
	for i := len(t.steps) - 1; i >= 0; i-- {
		if !t.steps[i].Fail {
			t.steps[i].Fail = true
			return
		}
	}
}

// snapshot copies the trace for JSON output.
func (t *runTrace) snapshot() ([]runStep, map[string]int) {
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.steps) == 0 {
		return nil, nil
	}
	steps := append([]runStep(nil), t.steps...)
	counts := make(map[string]int, len(t.counts))
	for k, v := range t.counts {
		counts[k] = v
	}
	return steps, counts
}
