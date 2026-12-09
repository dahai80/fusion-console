package agent

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
)

// AgyAdapter runs Google's agy CLI headless on the user's own Google login:
// `agy -p <task> --output-format stream-json`. Quota and model access stay
// inside the official CLI; the console passes no credentials.
type AgyAdapter struct {
	AgentName string
	Command   string
}

// Name implements Adapter.
func (a AgyAdapter) Name() string { return a.AgentName }

// Detect implements Adapter.
func (a AgyAdapter) Detect() bool { return detect(a.Command) }

// Run implements Adapter.
func (a AgyAdapter) Run(ctx context.Context, opts RunOpts) (<-chan Event, error) {
	command := orCommand(opts.Command, a.Command)
	_, stream, err := launch(ctx, opts, command, agyArgs(opts), false, parseAgyJSON)
	return stream, err
}

// agyArgs builds the headless argument list. Split from Run so permission
// mapping is unit-testable without spawning a process.
func agyArgs(opts RunOpts) []string {
	args := []string{"-p", opts.Task, "--output-format", "stream-json"}
	if opts.ResumeSessionID != "" {
		args = append(args, "--conversation", opts.ResumeSessionID)
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	return append(args, agyPermissionArgs(opts.PermissionMode)...)
}

// agyPermissionArgs maps console permission modes onto agy flags. Print mode
// cannot prompt: any tool call outside the mode's allowance is auto-denied
// (surfaced as a notice from the result's denied_actions), so only
// bypassPermissions lets a worker run shell commands.
func agyPermissionArgs(mode string) []string {
	switch mode {
	case "bypassPermissions":
		return []string{"--dangerously-skip-permissions"}
	case "acceptEdits":
		return []string{"--mode", "accept-edits"}
	case "plan":
		return []string{"--mode", "plan"}
	case "auto":
		return []string{"--mode", "auto"}
	default: // "", "default", "dontAsk": agy default mode, unapproved tools denied
		return nil
	}
}

var agyExitCodeRe = regexp.MustCompile(`^Command exited with code (-?\d+)`)

// parseAgyJSON parses agy stream-json NDJSON events (agy 1.5.x):
// {"event":"init","conversation_id":...},
// {"event":"step_update","step_update":{step_index,state,step_type,...}},
// {"event":"result","result":{status,response,usage,denied_actions}}.
// agent_response steps stream text_delta chunks and report usage on DONE;
// tool steps arrive ACTIVE then DONE/ERROR.
func parseAgyJSON(raw map[string]any, st *parseState) []Event {
	typ, _ := raw["event"].(string)
	switch typ {
	case "init":
		return []Event{{Type: EventText, SessionID: str(raw["conversation_id"])}}
	case "step_update":
		step, _ := raw["step_update"].(map[string]any)
		return parseAgyStep(step, st)
	case "result":
		res, _ := raw["result"].(map[string]any)
		return parseAgyResult(res, st)
	case "error":
		msg := str(raw["message"])
		if e, ok := raw["error"].(map[string]any); ok {
			msg = orDefaultStr(str(e["message"]), msg)
		}
		return []Event{{Type: EventError, Text: orDefaultStr(msg, "agy run failed")}}
	default:
		log.Printf("agent: agy: ignoring event type=%s", typ)
		return nil
	}
}

func parseAgyStep(step map[string]any, st *parseState) []Event {
	state := str(step["state"])
	switch str(step["step_type"]) {
	case "agent_response":
		st.agyText.WriteString(str(step["text_delta"]))
		if state == "ACTIVE" {
			return nil
		}
		var events []Event
		if text := st.agyText.String(); strings.TrimSpace(text) != "" {
			events = append(events, Event{Type: EventText, Text: text})
		}
		st.agyText.Reset()
		if u, ok := step["usage"].(map[string]any); ok {
			st.addUsage(intNum(u["input_tokens"]), intNum(u["output_tokens"]), intNum(u["cache_read_tokens"]), 0)
		}
		return events
	case "tool":
		idx := intNum(step["step_index"])
		info, _ := step["tool_info"].(map[string]any)
		var events []Event
		if st.agyTools == nil {
			st.agyTools = map[int]bool{}
		}
		if !st.agyTools[idx] {
			st.agyTools[idx] = true
			name := strOr(str(step["tool_name"]), strOr(str(info["name"]), "tool"))
			events = append(events, Event{Type: EventTool, ToolName: name, ToolDetail: agyToolDetail(info)})
		}
		if state != "ACTIVE" && agyToolFailed(state, info) {
			events = append(events, Event{Type: EventToolFail})
		}
		return events
	case "user_input", "system_message":
		return nil
	default:
		log.Printf("agent: agy: ignoring step type=%s state=%s", str(step["step_type"]), state)
		return nil
	}
}

// agyToolDetail picks the most telling parameter for the one-line summary.
func agyToolDetail(info map[string]any) string {
	params, _ := info["parameters"].(map[string]any)
	for _, k := range []string{"CommandLine", "AbsolutePath", "Path", "TargetFile", "Query", "Url", "SearchPath"} {
		if v := str(params[k]); v != "" {
			return truncateString(v, 200)
		}
	}
	if len(params) == 0 {
		return ""
	}
	return truncateString(mustJSON(params), 200)
}

// agyToolFailed reports a failed tool step: an ERROR/CANCELED state, an
// error object, or a run_command output carrying a non-zero exit code.
func agyToolFailed(state string, info map[string]any) bool {
	if state != "DONE" {
		return true
	}
	if info["error"] != nil {
		return true
	}
	if m := agyExitCodeRe.FindStringSubmatch(str(info["output"])); m != nil {
		code, _ := strconv.Atoi(m[1])
		return code != 0
	}
	return false
}

func parseAgyResult(res map[string]any, st *parseState) []Event {
	var events []Event
	// Flush a trailing partial text block the stream never closed.
	if text := st.agyText.String(); strings.TrimSpace(text) != "" {
		events = append(events, Event{Type: EventText, Text: text})
	}
	st.agyText.Reset()
	if resp := str(res["response"]); resp != "" {
		events = append(events, Event{Type: EventResult, Text: resp})
	}
	u, _ := res["usage"].(map[string]any)
	in, out, cacheRead := intNum(u["input_tokens"]), intNum(u["output_tokens"]), intNum(u["cache_read_tokens"])
	if in == 0 && out == 0 {
		in, out, cacheRead = st.tokensIn, st.tokensOut, st.cacheRead
	}
	events = append(events, Event{
		Type:            EventUsage,
		TokensIn:        in,
		TokensOut:       out,
		TokensCacheRead: cacheRead,
		SessionID:       str(res["conversation_id"]),
	})
	if denied, _ := res["denied_actions"].([]any); len(denied) > 0 {
		names := make([]string, 0, len(denied))
		for _, d := range denied {
			if m, ok := d.(map[string]any); ok {
				names = append(names, strOr(str(m["display_name"]), str(m["action"])))
			}
		}
		events = append(events, Event{Type: EventNotice, Text: fmt.Sprintf(
			"agy auto-denied %d tool call(s) (%s): headless mode cannot prompt — set the worker permission mode to bypassPermissions to allow them",
			len(denied), strings.Join(names, ", "))})
	}
	if status := str(res["status"]); status != "" && status != "SUCCESS" {
		msg := str(res["error"])
		if e, ok := res["error"].(map[string]any); ok {
			msg = str(e["message"])
		}
		events = append(events, Event{Type: EventError, Text: orDefaultStr(msg, "agy run ended with status "+status)})
	}
	return events
}
