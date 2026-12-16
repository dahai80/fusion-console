package server

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dahai80/fusion-console/internal/chat"
)

func runAgentCall(task string) chat.ToolCall {
	args, _ := json.Marshal(map[string]string{"agent": "worker", "task": task})
	return chat.ToolCall{ID: "t1", Name: "run_agent", Arguments: string(args)}
}

// Regression (2026-11-23 log corruption): byte-slicing a Chinese task string
// at 120 split a multi-byte character and wrote invalid UTF-8 into the log.
func TestToolDetailTruncatesRunesNotBytes(t *testing.T) {
	task := strings.Repeat("修复验收容器问题", 40) // 24 bytes per rep, far over 120B
	detail := toolDetail(runAgentCall(task))
	if !utf8.ValidString(detail) {
		t.Fatalf("toolDetail produced invalid UTF-8: %q", detail)
	}
}

func TestToolDetailShortTaskUnchanged(t *testing.T) {
	detail := toolDetail(runAgentCall("fix issue #6"))
	if detail != "worker: fix issue #6" {
		t.Fatalf("unexpected detail: %q", detail)
	}
}
