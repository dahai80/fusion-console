package agent

import (
	"bytes"
	"encoding/json"
	"testing"
)

func decodeLine(t *testing.T, line string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(line)))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func countFails(evs []Event) int {
	n := 0
	for _, ev := range evs {
		if ev.Type == EventToolFail {
			n++
		}
	}
	return n
}

func TestClaudeToolResultFailure(t *testing.T) {
	failed := decodeLine(t, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"exit 1"}]}}`)
	if n := countFails(parseClaudeJSON(failed, &parseState{})); n != 1 {
		t.Fatalf("is_error tool_result: %d fail events, want 1", n)
	}
	ok := decodeLine(t, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"fine"}]}}`)
	if evs := parseClaudeJSON(ok, &parseState{}); len(evs) != 0 {
		t.Fatalf("successful tool_result should emit nothing, got %+v", evs)
	}
}

func TestCodexNonZeroExitFailure(t *testing.T) {
	bad := decodeLine(t, `{"type":"item.completed","item":{"type":"command_execution","command":"go test","exit_code":1}}`)
	if n := countFails(parseCodexJSON(bad, &parseState{})); n != 1 {
		t.Fatalf("exit 1: %d fail events, want 1", n)
	}
	good := decodeLine(t, `{"type":"item.completed","item":{"type":"command_execution","command":"ls","exit_code":0}}`)
	if n := countFails(parseCodexJSON(good, &parseState{})); n != 0 {
		t.Fatalf("exit 0: %d fail events, want 0", n)
	}
}
