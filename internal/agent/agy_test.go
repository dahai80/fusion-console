package agent

import (
	"bufio"
	"os"
	"reflect"
	"strings"
	"testing"
)

// replayAgy feeds a recorded agy stream-json fixture through the parser.
func replayAgy(t *testing.T, path string) []Event {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()
	st := &parseState{}
	var evs []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			evs = append(evs, parseAgyJSON(mustRaw(t, line), st)...)
		}
	}
	return evs
}

func TestParseAgyFixture(t *testing.T) {
	// agy 1.5.27: failing `ls`, write_file, then a streamed "done" reply.
	evs := replayAgy(t, "testdata/agy-1527.jsonl")
	if evs[0].Type != EventText || evs[0].SessionID != "46e955c1-030c-4180-914e-d45c39e53f2d" {
		t.Fatalf("init should carry the conversation id: %+v", evs[0])
	}
	var kinds []EventType
	var tools []string
	var text, result string
	var usage Event
	for _, ev := range evs[1:] {
		kinds = append(kinds, ev.Type)
		switch ev.Type {
		case EventTool:
			tools = append(tools, ev.ToolName+":"+ev.ToolDetail)
		case EventText:
			text += ev.Text
		case EventResult:
			result = ev.Text
		case EventUsage:
			usage = ev
		}
	}
	wantKinds := []EventType{EventTool, EventToolFail, EventTool, EventText, EventResult, EventUsage}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Fatalf("event kinds = %v, want %v", kinds, wantKinds)
	}
	wantTools := []string{"run_command:ls /nonexistent-dir-xyz", "write_file:/tmp/agy-probe/hello.txt"}
	if !reflect.DeepEqual(tools, wantTools) {
		t.Errorf("tools = %v, want %v", tools, wantTools)
	}
	if text != "done\n" || result != "done\n" {
		t.Errorf("text=%q result=%q", text, result)
	}
	if usage.TokensIn != 13934 || usage.TokensOut != 275 || usage.TokensCacheRead != 14659 ||
		usage.SessionID != "46e955c1-030c-4180-914e-d45c39e53f2d" || usage.CostUSD != 0 {
		t.Errorf("usage wrong: %+v", usage)
	}
}

func TestParseAgyDeniedFixture(t *testing.T) {
	// accept-edits in print mode: the shell command is auto-denied.
	evs := replayAgy(t, "testdata/agy-1527-denied.jsonl")
	var failed, notice bool
	for _, ev := range evs {
		failed = failed || ev.Type == EventToolFail
		if ev.Type == EventNotice && strings.Contains(ev.Text, "bypassPermissions") && strings.Contains(ev.Text, "Bash") {
			notice = true
		}
		if ev.Type == EventError {
			t.Errorf("denial must not fail the run: %+v", ev)
		}
	}
	if !failed || !notice {
		t.Errorf("want tool_fail + denial notice, got %+v", evs)
	}
}

func TestParseAgyFailedStatus(t *testing.T) {
	evs := parseAgyJSON(mustRaw(t, `{"event":"result","result":{"conversation_id":"c1","status":"ERROR","response":"","error":{"message":"quota exhausted"}}}`), &parseState{})
	last := evs[len(evs)-1]
	if last.Type != EventError || last.Text != "quota exhausted" {
		t.Errorf("want error event, got %+v", evs)
	}
}

func TestParseAgyUsageFallback(t *testing.T) {
	st := &parseState{}
	parseAgyJSON(mustRaw(t, `{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"hi","usage":{"input_tokens":40,"output_tokens":7,"cache_read_tokens":3}}}`), st)
	evs := parseAgyJSON(mustRaw(t, `{"event":"result","result":{"status":"SUCCESS","response":"hi"}}`), st)
	u := evs[len(evs)-1]
	if u.Type != EventUsage || u.TokensIn != 40 || u.TokensOut != 7 || u.TokensCacheRead != 3 {
		t.Errorf("usage fallback wrong: %+v", evs)
	}
}

func TestAgyArgs(t *testing.T) {
	cases := map[string][]string{
		"bypassPermissions": {"--dangerously-skip-permissions"},
		"acceptEdits":       {"--mode", "accept-edits"},
		"plan":              {"--mode", "plan"},
		"dontAsk":           nil,
		"":                  nil,
	}
	for mode, want := range cases {
		if got := agyPermissionArgs(mode); !reflect.DeepEqual(got, want) {
			t.Errorf("agyPermissionArgs(%q) = %v, want %v", mode, got, want)
		}
	}
	got := agyArgs(RunOpts{Task: "do it", Model: "gemini-4-neon-high", ResumeSessionID: "c9", PermissionMode: "bypassPermissions"})
	want := []string{"-p", "do it", "--output-format", "stream-json", "--conversation", "c9", "--model", "gemini-4-neon-high", "--dangerously-skip-permissions"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("agyArgs = %v, want %v", got, want)
	}
}

func TestAgyRegistered(t *testing.T) {
	if p := ProtocolFor("agy", ""); p != ProtocolAgyStreamJSON {
		t.Errorf("ProtocolFor(agy) = %q", p)
	}
	if a, ok := NewFor("agy", "", "").(AgyAdapter); !ok || a.Command != "agy" {
		t.Errorf("NewFor agy wrong: %+v", a)
	}
}
