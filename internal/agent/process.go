package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const defaultTimeout = 30 * time.Minute

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\r`)

// parseState carries per-run accounting across stdout lines. Parsers stay
// line-local; anything cumulative (usage accumulation for CLIs that only
// report tokens per assistant message, drift sentinels) lives here. Owned by
// the stdout pump goroutine — no locking required.
type parseState struct {
	tokensIn   int
	tokensOut  int
	cacheRead  int
	cacheWrite int
	costSeen   bool // a positive CostUSD event arrived (cost cap authoritative)
	usageSeen  bool // at least one usage event arrived (sentinel input)
	meaningful int  // text/tool/result events seen (sentinel input)
	// agy stream-json: text arrives as per-step deltas (flushed when the
	// step closes) and tool steps report ACTIVE then DONE (emit once).
	agyText  strings.Builder
	agyTools map[int]bool

	fusionCodeResult *fusionCodeResult
}

type fusionCodeResult struct {
	seen    bool
	text    string
	problem string
}

// addUsage accumulates one assistant-message usage report into the run tally.
func (st *parseState) addUsage(in, out, cacheRead, cacheWrite int) {
	st.tokensIn += in
	st.tokensOut += out
	st.cacheRead += cacheRead
	st.cacheWrite += cacheWrite
}

// startProcess spawns cmd in its own process group, wires stdout through
// lineFn, merges stderr into error text, and enforces timeout + budget caps.
// It returns the pump goroutine already running; caller consumes events until
// the channel closes.
type processHandle struct {
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	cancel      context.CancelFunc
	mu          sync.Mutex
	budget      float64
	tokenBudget int
	killed      bool
	stderr      strings.Builder
	parser      func(map[string]any, *parseState) []Event
	state       parseState
	stop        *StopEvidence
	lastCost    float64
}

// launch builds and starts the subprocess for an adapter. parser maps one
// stdout JSON object to events; non-JSON lines fall back to plain text.
func launch(ctx context.Context, opts RunOpts, command string, args []string, feedTask bool, parser func(map[string]any, *parseState) []Event) (*processHandle, <-chan Event, error) {
	timeout := defaultTimeout
	if opts.Timeout > 0 {
		timeout = opts.Timeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	cmd := exec.CommandContext(runCtx, command, args...)
	cmd.Dir = opts.Workdir
	if opts.PinnedWorkspace || len(opts.Env) > 0 {
		env := os.Environ()
		for k, v := range opts.Env {
			env = append(env, k+"="+v)
		}
		if opts.PinnedWorkspace {
			kept := env[:0]
			for _, entry := range env {
				if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
					kept = append(kept, entry)
				}
			}
			env = kept
		}
		cmd.Env = env
	}
	setProcessGroup(cmd)
	out := make(chan Event, 128)
	h := &processHandle{cmd: cmd, cancel: cancel, budget: opts.MaxBudgetUSD, tokenBudget: opts.MaxBudgetTokens, parser: parser}
	if opts.strictFusionCodeResult {
		h.state.fusionCodeResult = &fusionCodeResult{}
	}
	// CommandContext's default Cancel kills only the direct child; route the
	// timeout/cancel path through the group kill so spawned shells die too
	// (spec 5.3). WaitDelay bounds the wait when an orphan holds the pipes.
	cmd.Cancel = func() error {
		h.mu.Lock()
		killed := h.killed
		h.mu.Unlock()
		if killed {
			return nil // A forced stop already signaled this group; keep WaitDelay armed.
		}
		// Contract 03 ST-04: a context cancel or timeout is a stop request —
		// record it with the group-kill receipt before the tree dies.
		h.recordStop("cancel_or_timeout", "process_group_kill")
		killTree(cmd)
		return nil
	}
	cmd.WaitDelay = 5 * time.Second

	var err error
	if feedTask {
		h.stdin, err = cmd.StdinPipe()
		if err != nil {
			cancel()
			return nil, nil, fmt.Errorf("agent: stdin pipe: %w", err)
		}
	}

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("agent: stderr pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("agent: stdout pipe: %w", err)
	}

	log.Printf("agent: start cmd=%s workdir=%s", command, opts.Workdir)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, nil, fmt.Errorf("agent: start %s: %w", command, err)
	}

	go func() {
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			h.mu.Lock()
			if h.stderr.Len() < 16*1024 {
				h.stderr.WriteString(sc.Text() + "\n")
			}
			h.mu.Unlock()
		}
	}()

	go func() {
		defer close(out)
		sc := bufio.NewScanner(stdoutPipe)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		terminal := h.state.fusionCodeResult
		for sc.Scan() {
			line := sc.Text()
			if terminal != nil {
				line = strings.Trim(line, " \t\r\n")
			} else {
				line = strings.TrimSpace(line)
			}
			if line == "" {
				continue
			}
			for _, ev := range h.handleLine(line) {
				out <- ev
			}
		}
		stdoutErr := sc.Err()
		strictReadFailed := stdoutErr != nil && terminal != nil
		if strictReadFailed {
			// No scanner remains to drain the pipe. Stop the owned group before
			// Wait, arm WaitDelay, and unblock writers that still hold the pipe.
			h.stopGroup("stdout_read_failed")
			cancel()
			_ = stdoutPipe.Close()
		} else if stdoutErr != nil {
			out <- Event{Type: EventError, Text: fmt.Sprintf("stdout read failed: %v", stdoutErr)}
		}
		err := cmd.Wait()
		h.mu.Lock()
		stderrText := h.stderr.String()
		killed := h.killed
		stop := h.stop
		lastCost := h.lastCost
		h.mu.Unlock()
		if stop != nil {
			// Contract 03 ST-04: fill the actual terminal state and final
			// cost, then surface the four-item record before done.
			terminal := "killed"
			if err == nil {
				terminal = "exited_clean_after_kill"
			} else if !killed {
				terminal = "exited_error"
			}
			stop.Terminal = terminal
			stop.FinalCost = lastCost
			out <- Event{Type: EventStopEvidence, Stop: stop}
		}
		if strictReadFailed {
			out <- fusionCodeResultError("stdout read failed before terminal result could be verified")
		} else if err != nil && !killed {
			if terminal != nil {
				out <- fusionCodeResultError("subprocess exited unsuccessfully: " + err.Error())
			} else {
				detail := strings.TrimSpace(stderrText)
				if detail == "" {
					detail = err.Error()
				}
				out <- Event{Type: EventError, Text: truncateString(fmt.Sprintf("%s exited: %s", command, detail), 2000)}
			}
		}
		// Only a verified, natural completion may publish Fusion Code's result.
		// Usage has already streamed so budgeting and stop evidence still work.
		if err == nil && !killed && terminal != nil && stop == nil {
			switch {
			case terminal.problem != "":
				out <- fusionCodeResultError(terminal.problem)
			case !terminal.seen:
				out <- fusionCodeResultError("missing terminal result after clean exit")
			default:
				out <- Event{Type: EventResult, Text: terminal.text}
			}
		}
		// Legacy protocol-drift sentinels are unchanged for other adapters.
		if err == nil && !killed && terminal == nil {
			switch {
			case h.state.meaningful == 0:
				out <- Event{Type: EventError, Text: fmt.Sprintf("%s exited cleanly but produced 0 parseable stream events — suspected protocol drift, check CLI version/output format", command)}
			case !h.state.usageSeen:
				out <- Event{Type: EventNotice, Text: fmt.Sprintf("%s stream contained no usage data — token/cost accounting unavailable for this run", command)}
			}
		}
		out <- Event{Type: EventDone}
		cancel()
	}()
	return h, out, nil
}

// handleLine parses one stdout line into zero or more events, enforcing the
// budget caps by killing the process when exceeded. The cost cap fires on any
// event carrying a positive CostUSD (claude reports it on the result event).
// The token cap is the fallback for CLIs that never report cost: it arms only
// while no positive cost has been observed during this run.
func (h *processHandle) handleLine(line string) []Event {
	events := h.parseLine(line)
	for _, ev := range events {
		if ev.Type == EventUsage {
			h.state.usageSeen = true
		}
		if ev.CostUSD > 0 {
			h.state.costSeen = true
			h.noteCost(ev.CostUSD)
		}
		switch ev.Type {
		case EventTool, EventResult:
			h.state.meaningful++
		case EventText:
			if strings.TrimSpace(ev.Text) != "" {
				h.state.meaningful++
			}
		}
		if h.budget > 0 && ev.CostUSD > h.budget {
			h.kill()
			budgetError := Event{
				Type: EventError,
				Text: fmt.Sprintf("budget cap $%.2f exceeded (spend $%.2f), process killed", h.budget, ev.CostUSD),
			}
			if h.state.fusionCodeResult != nil && ev.Type == EventUsage {
				return []Event{ev, budgetError}
			}
			return []Event{budgetError}
		}
	}
	if h.tokenBudget > 0 && !h.state.costSeen && h.state.tokensIn+h.state.tokensOut > h.tokenBudget {
		h.kill()
		return []Event{{
			Type: EventError,
			Text: fmt.Sprintf("cost data unavailable; token budget cap %d exceeded (used %d in + %d out), process killed", h.tokenBudget, h.state.tokensIn, h.state.tokensOut),
		}}
	}
	return events
}

func (h *processHandle) kill() {
	h.stopGroup("budget_cap")
}

func (h *processHandle) stopGroup(reason string) {
	h.mu.Lock()
	h.killed = true
	started := h.cmd != nil && h.cmd.Process != nil
	pid := 0
	if started {
		pid = h.cmd.Process.Pid
	}
	h.mu.Unlock()
	h.recordStop(reason, "process_group_kill")
	if !started {
		return
	}
	log.Printf("agent: killing process tree pid=%d", pid)
	killTree(h.cmd)
}

// parseLine decodes one stdout line. Only legacy streams fall back to plain text.
func (h *processHandle) parseLine(line string) []Event {
	terminal := h.state.fusionCodeResult
	if terminal == nil && !strings.HasPrefix(line, "{") {
		return []Event{{Type: EventText, Text: ansiRe.ReplaceAllString(line, "") + "\n"}}
	}
	var raw map[string]any
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	if terminal != nil {
		// encoding/json otherwise replaces invalid UTF-8 inside strings.
		if utf8.ValidString(line) {
			raw = decodeFusionCodeObject(dec)
		}
		if raw == nil {
			terminal.problem = "malformed stream JSON; terminal result not verified"
			return nil
		}
	} else if err := dec.Decode(&raw); err != nil {
		return []Event{{Type: EventError, Text: fmt.Sprintf("unparsable agent output line: %v: %.200s", err, line)}}
	}
	return h.parser(raw, &h.state)
}

func decodeFusionCodeObject(dec *json.Decoder) map[string]any {
	// The normal map decoder would silently accept duplicate keys or another
	// value after the object. Neither can establish an unambiguous result.
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	raw := make(map[string]any)
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil
		}
		if _, duplicate := raw[key]; duplicate {
			return nil
		}
		var value any
		if err := dec.Decode(&value); err != nil {
			return nil
		}
		raw[key] = value
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	return raw
}

func fusionCodeResultError(reason string) Event {
	text := "fusion-code: " + reason
	log.Printf("agent: %s", text)
	return Event{Type: EventError, Text: text}
}

func truncateString(s string, n int) string {
	if len(s) > n {
		return s[:n] + "...(truncated)"
	}
	return s
}
