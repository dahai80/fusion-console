package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const fusionCodeAssistantLine = `{"type":"assistant","message":{"content":[{"type":"text","text":"fixture answer"}]}}`
const fusionCodeFixtureWatchdog = time.Minute

func runFusionCodeFixture(t *testing.T, ctx context.Context, name, protocol, stdout, ending string) <-chan Event {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "stream-fixture")
	script := "#!/bin/sh\nwhile IFS= read -r line; do printf '%s\\n' \"$line\"; done <<'FIXTURE_OUTPUT'\n" + stdout + "\nFIXTURE_OUTPUT\n" + ending + "\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	stream, err := NewFor(name, protocol, path).Run(ctx, RunOpts{Task: "fixture", Workdir: dir, Timeout: 2 * fusionCodeFixtureWatchdog})
	if err != nil {
		t.Fatal(err)
	}
	return stream
}

const fusionCodeSuccessLine = `{"type":"result","subtype":"success","is_error":false,"result":"fixture final","session_id":"fixture-session","total_cost_usd":0.25,"usage":{"input_tokens":7,"output_tokens":3}}`

func TestFusionCodeCleanExitWithoutResult(t *testing.T) {
	stream := runFusionCodeFixture(t, context.Background(), "fusion-code", "claude-stream-json", fusionCodeAssistantLine, "exit 0")
	var sawText, sawError, sawDone bool
	for event := range stream {
		switch event.Type {
		case EventText:
			sawText = event.Text == "fixture answer"
		case EventError:
			sawError = strings.Contains(event.Text, "result")
		case EventDone:
			sawDone = true
			if !sawError {
				t.Error("clean exit after assistant text signaled done without a terminal-result error")
			}
		}
	}
	if !sawText || !sawDone {
		t.Fatalf("expected the fixture assistant text and done; saw text=%t done=%t", sawText, sawDone)
	}
}

func TestFusionCodeRejectsInvalidTerminalResults(t *testing.T) {
	const sensitive = "untrusted-fixture-payload"
	const failed = `{"type":"result","subtype":"error_during_execution","is_error":false,"result":"` + sensitive + `","session_id":"failure-session","usage":{"input_tokens":2}}`
	for _, tc := range []struct{ name, stdout, ending string }{
		{"missing subtype", `{"type":"result","is_error":false}`, "exit 0"},
		{"missing error flag", `{"type":"result","subtype":"success"}`, "exit 0"},
		{"null error flag", `{"type":"result","subtype":"success","is_error":null}`, "exit 0"},
		{"string error flag", `{"type":"result","subtype":"success","is_error":"false"}`, "exit 0"},
		{"missing result text", `{"type":"result","subtype":"success","is_error":false}`, "exit 0"},
		{"null result text", `{"type":"result","subtype":"success","is_error":false,"result":null}`, "exit 0"},
		{"nonstring result text", `{"type":"result","subtype":"success","is_error":false,"result":{}}`, "exit 0"},
		{"failed subtype", failed, "exit 0"},
		{"success with error flag", `{"type":"result","subtype":"success","is_error":true,"result":"` + sensitive + `"}`, "exit 0"},
		{"malformed output", `{"type":"result","subtype":"` + sensitive, "exit 0"},
		{"invalid UTF-8 in result", strings.Replace(fusionCodeSuccessLine, "fixture final", sensitive+"\xff", 1), "exit 0"},
		{"non-JSON whitespace before result", "\u00a0" + fusionCodeSuccessLine, "exit 0"},
		{"non-JSON whitespace after result", fusionCodeSuccessLine + "\u2003", "exit 0"},
		{"non-JSON whitespace on its own line", fusionCodeSuccessLine + "\n\v", "exit 0"},
		{"plain text before success", sensitive + "\n" + fusionCodeSuccessLine, "exit 0"},
		{"array before success", `["` + sensitive + `"]` + "\n" + fusionCodeSuccessLine, "exit 0"},
		{"null before success", "null\n" + fusionCodeSuccessLine, "exit 0"},
		{"malformed line after success", fusionCodeSuccessLine + "\n" + sensitive, "exit 0"},
		{"trailing junk", fusionCodeSuccessLine + sensitive, "exit 0"},
		{"ambiguous error flag", strings.Replace(fusionCodeSuccessLine, `"is_error":false`, `"is_error":true,"is_error":false`, 1), "exit 0"},
		{"duplicate success results", fusionCodeSuccessLine + "\n" + fusionCodeSuccessLine, "exit 0"},
		{"success then failure", fusionCodeSuccessLine + "\n" + failed, "exit 0"},
		{"failure then success", failed + "\n" + fusionCodeSuccessLine, "exit 0"},
		{"nonzero exit after success", fusionCodeSuccessLine, "printf '" + sensitive + "\\n' >&2; exit 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := runFusionCodeFixture(t, t.Context(), "fusion-code", "claude-stream-json", fusionCodeAssistantLine+"\n"+tc.stdout, tc.ending)
			var errors, done int
			var usage Event
			for event := range stream {
				if strings.Contains(event.Text, sensitive) || event.Type == EventResult {
					t.Errorf("invalid stream exposed terminal payload: event type %s", event.Type)
				}
				switch event.Type {
				case EventUsage:
					usage = event
				case EventError:
					errors++
				case EventDone:
					done++
					if errors == 0 {
						t.Error("done preceded the required error event")
					}
				}
			}
			if done != 1 {
				t.Fatalf("want exactly one done; got %d", done)
			}
			if tc.name == "failed subtype" && (usage.TokensIn != 2 || usage.SessionID != "failure-session") {
				t.Errorf("failed result lost accounting/session metadata: %+v", usage)
			}
		})
	}
}

func TestFusionCodeValidTerminalResult(t *testing.T) {
	const text = "你好\u00a0café"
	resultLine := strings.Replace(fusionCodeSuccessLine, "fixture final", text, 1)
	stdout := fusionCodeAssistantLine + "\n \t\r\n\t " + resultLine + " \t\r\n" + `{"type":"system","subtype":"hook_response"}`
	stream := runFusionCodeFixture(t, t.Context(), "fusion-code", "claude-stream-json", stdout, "exit 0")
	var got []Event
	for event := range stream {
		got = append(got, event)
	}
	if len(got) != 4 || got[0].Type != EventText || got[0].Text != "fixture answer" || got[3].Type != EventDone {
		t.Fatalf("unexpected success stream: %+v", got)
	}
	var usage, result Event
	for _, event := range got {
		switch event.Type {
		case EventUsage:
			usage = event
		case EventResult:
			result = event
		}
	}
	if usage.SessionID != "fixture-session" || usage.CostUSD != 0.25 || usage.TokensIn != 7 || usage.TokensOut != 3 || result.Text != text {
		t.Fatalf("lost success result or accounting: %+v", got)
	}
}

func TestFusionCodeAcceptsEmptyResultText(t *testing.T) {
	const result = `{"type":"result","subtype":"success","is_error":false,"result":"","session_id":"empty-session"}`
	stream := runFusionCodeFixture(t, t.Context(), "fusion-code", "claude-stream-json", fusionCodeAssistantLine+"\n"+result, "exit 0")
	var usage, done bool
	var results int
	for event := range stream {
		switch event.Type {
		case EventError:
			t.Errorf("empty result text is valid: %s", event.Text)
		case EventUsage:
			usage = event.SessionID == "empty-session"
		case EventResult:
			results++
			if event.Text != "" || done {
				t.Error("expected an explicit empty result before done")
			}
		case EventDone:
			done = true
		}
	}
	if !usage || !done || results != 1 {
		t.Fatalf("expected usage, done and one explicit result; got usage=%t done=%t results=%d", usage, done, results)
	}
}

func TestFusionCodeStopsOversizedStdoutWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const overflow = `block=untrusted-fixture-payload
for i in 1 2 3 4 5 6 7 8 9 10 11 12; do block="$block$block"; done
i=0
while [ "$i" -lt 128 ]; do printf '%s' "$block" || exit 4; i=$((i+1)); done`
	stream := runFusionCodeFixture(t, ctx, "fusion-code", "claude-stream-json", fusionCodeAssistantLine+"\n"+fusionCodeSuccessLine, overflow)
	if _, ok := drainUntil(stream, func(event Event) bool { return event.Type == EventUsage }, fusionCodeFixtureWatchdog); !ok {
		t.Fatal("fixture did not reach result usage before writing oversized stdout")
	}
	watchdog := time.After(12 * time.Second)
	var stopped, reported, done bool
	for stream != nil {
		select {
		case <-watchdog:
			t.Error("oversized stdout required external cancellation")
			cancel()
			watchdog = nil
		case event, ok := <-stream:
			if !ok {
				stream = nil
				continue
			}
			switch event.Type {
			case EventStopEvidence:
				s := event.Stop
				stopped = s != nil && s.Request.Reason == "stdout_read_failed" && !s.Request.RequestedAt.IsZero() && s.Receipt == "process_group_kill" && s.Terminal == "killed" && s.FinalCost == 0.25
			case EventError:
				if !strings.Contains(event.Text, "stdout read failed") || strings.Contains(event.Text, "untrusted-fixture-payload") {
					t.Error("expected a sanitized stdout read error, not a subprocess-exit error")
				} else {
					reported = true
				}
			case EventResult:
				t.Error("oversized stdout allowed an unverified result")
			case EventDone:
				done = true
				if !stopped || !reported {
					t.Errorf("done before stdout stop evidence and error: evidence=%t error=%t", stopped, reported)
				}
			}
		}
	}
	if !done {
		t.Error("oversized stdout stream omitted done")
	}
}

func TestFusionCodeCancellationPreservesStopEvidence(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := runFusionCodeFixture(t, ctx, "fusion-code", "claude-stream-json", fusionCodeAssistantLine, "exec /bin/sleep 120")
	if _, ok := drainUntil(stream, func(event Event) bool { return event.Type == EventText }, fusionCodeFixtureWatchdog); !ok {
		t.Fatal("fixture did not reach assistant output")
	}
	cancel()
	var stopped, done bool
	for event := range stream {
		switch event.Type {
		case EventStopEvidence:
			stopped = event.Stop != nil && event.Stop.Request.Reason == "cancel_or_timeout" && !event.Stop.Request.RequestedAt.IsZero() && strings.Contains(event.Stop.Receipt, "process_group_kill") && event.Stop.Terminal != ""
		case EventError:
			if strings.Contains(event.Text, "terminal result") {
				t.Error("reported a missing result after cancellation")
			}
		case EventDone:
			done = true
			if !stopped {
				t.Error("done preceded complete stop evidence")
			}
		}
	}
	if !done {
		t.Error("cancelled stream omitted done")
	}
}

func TestFusionCodeTerminalContractIsProtocolScoped(t *testing.T) {
	for _, tc := range []struct{ name, protocol, stdout string }{
		{"claude", "claude-stream-json", fusionCodeAssistantLine},
		{"atlascode", "claude-stream-json", fusionCodeAssistantLine + "\n" + `{"type":"result","result":"legacy final"}`},
		{"fusion-code", "opencode-jsonl", "plain legacy text"},
		{"fusion-code", "unknown-fixture-protocol", fusionCodeAssistantLine},
	} {
		t.Run(tc.name+"/"+tc.protocol, func(t *testing.T) {
			stream := runFusionCodeFixture(t, t.Context(), tc.name, tc.protocol, tc.stdout, "exit 0")
			var done bool
			var result string
			for event := range stream {
				if event.Type == EventError {
					t.Errorf("legacy stream got a terminal-contract error: %s", event.Text)
				}
				if event.Type == EventResult {
					result = event.Text
				}
				done = done || event.Type == EventDone
			}
			if !done {
				t.Error("legacy stream omitted done")
			}
			if tc.name == "atlascode" && result != "legacy final" {
				t.Errorf("legacy stream result = %q, want legacy final", result)
			}
		})
	}
}
