package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
	"github.com/dahai80/fusion-console/internal/auth"
	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/harness"
	"github.com/dahai80/fusion-console/internal/store"
)

const deliveryPartial = `{"type":"assistant","message":{"content":[{"type":"text","text":"partial output"}]}}`
const deliverySuccess = `{"type":"result","subtype":"success","is_error":false,"result":"confirmed output"}`
const deliveryEmpty = `{"type":"result","subtype":"success","is_error":false,"result":""}`
const deliveryFailure = `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"failed output","total_cost_usd":0.25,"usage":{"input_tokens":7,"output_tokens":3}}`

func setupFusionCodeDelivery(t *testing.T, name, memory, script string) (*Server, config.AgentSettings) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "stream-fixture")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n[ \"$1\" = --version ] && exit 0\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "console.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	t.Setenv("FUSION_CONSOLE_DIR", dir)
	// Invalid URL: exercise the real memory outbox without a network or keychain call.
	t.Setenv("FUSION_MEMORY_URL", ":")
	settings := config.AgentSettings{Name: name, Command: cli, WorkDir: dir, Enabled: true}
	s := &Server{
		cfg: &config.Config{
			Agent: []config.AgentSettings{settings},
			Orchestrator: config.OrchestratorConfig{
				WorkerMemory: memory, DispatchTimeoutMinutes: 1,
			},
		},
		cfgDir: dir, store: st, auth: auth.NewManager(), mux: http.NewServeMux(),
		agents:    map[string]agent.Adapter{name: agent.NewFor(name, settings.Protocol, cli)},
		agentSema: make(chan struct{}, 1),
	}
	return s, settings
}

func deliveryPrint(lines ...string) string {
	return "printf '%s\\n' '" + strings.Join(lines, "' '") + "'"
}

func TestFusionCodeInteractiveMemoryRequiresSuccessfulResult(t *testing.T) {
	for _, tc := range []struct{ name, line, transcript, memory string }{
		{"failed retains partial transcript", deliveryFailure, "partial output", ""},
		{"empty does not promote partial", deliveryEmpty, "", ""},
		{"whitespace result is not remembered", strings.Replace(deliveryEmpty, `"result":""`, `"result":"   "`, 1), "   ", ""},
		{"success remembers confirmed result", deliverySuccess, "confirmed output", "confirmed output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := setupFusionCodeDelivery(t, "fusion-code", "fusion-memory", deliveryPrint(deliveryPartial, tc.line))
			s.routes()
			id, err := s.store.CreateConversation("admin", tc.name, "chat", "", "")
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"conversation_id":%d,"agent":"fusion-code","task":"fixture"}`, id)
			r := httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(body))
			r.AddCookie(loginCookie(t, s))
			w := httptest.NewRecorder()
			s.mux.ServeHTTP(w, r)
			stream := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(stream, `"text":"partial output","type":"text"`) || !strings.Contains(stream, `"type":"done"`) {
				t.Fatalf("interactive stream lost visible partial output or completion, status=%d", w.Code)
			}
			if strings.Contains(stream, `"type":"error"`) != (tc.line == deliveryFailure) {
				t.Error("interactive error event did not match result status")
			}
			if tc.line == deliveryEmpty && !strings.Contains(stream, `"text":"","type":"result"`) {
				t.Error("interactive stream omitted the verified empty result")
			}
			messages, err := s.store.ListMessages(id)
			if err != nil {
				t.Fatal(err)
			}
			if len(messages) != 2 || messages[1].Role != "assistant" || messages[1].Content != tc.transcript {
				t.Error("interactive transcript did not preserve result semantics")
			}
			pending, err := s.store.PendingMemoryEvents(10)
			if err != nil {
				t.Fatal(err)
			}
			if tc.memory == "" && len(pending) != 0 || tc.memory != "" && (len(pending) != 1 || pending[0].Content != "fixture\n=> "+tc.memory) {
				t.Errorf("unexpected successful memory entries: count=%d", len(pending))
			}
		})
	}
}

const deliveryReceipt = `{"type":"result","subtype":"success","is_error":false,"result":"","session_id":"receipt-fixture","total_cost_usd":0.125,"usage":{"input_tokens":17,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`

func TestFusionCodeInteractiveReceiptReadback(t *testing.T) {
	s, settings := setupFusionCodeDelivery(t, "fusion-code", "fusion-memory", "printf 'run\\n' >> launches\n"+deliveryPrint(deliveryPartial, deliveryReceipt))
	s.routes()
	id, err := s.store.CreateConversation("admin", "receipt", "chat", "", "")
	if err != nil {
		t.Fatal(err)
	}
	owner := loginCookie(t, s)
	get := func(server *Server, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		server.mux.ServeHTTP(w, r)
		return w
	}
	loginAs := func(server *Server, user string) *http.Cookie {
		t.Helper()
		w := httptest.NewRecorder()
		if err := server.auth.LoginHash(w, httptest.NewRequest(http.MethodPost, "/api/login", nil), user); err != nil {
			t.Fatal(err)
		}
		return w.Result().Cookies()[0]
	}
	turnPath := fmt.Sprintf("/api/conversations/%d/turn", id)
	messagesPath := fmt.Sprintf("/api/conversations/%d/messages", id)
	assertPrivate := func(server *Server) {
		t.Helper()
		for _, path := range []string{turnPath, messagesPath} {
			if w := get(server, path, nil); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "receipt-fixture") {
				t.Errorf("unauthenticated read %s did not reject without revealing the receipt: %d", path, w.Code)
			}
		}
		foreign := loginAs(server, "other-user")
		if w := get(server, turnPath, foreign); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"turn":null}` {
			t.Errorf("foreign turn read should return no turn: %d", w.Code)
		}
		if w := get(server, messagesPath, foreign); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "receipt-fixture") {
			t.Errorf("foreign history read did not reject without revealing the receipt: %d", w.Code)
		}
	}

	body := fmt.Sprintf(`{"conversation_id":%d,"agent":"fusion-code","task":"fixture","turn_id":"receipt-turn"}`, id)
	r := httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(body))
	r.AddCookie(owner)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("interactive run status=%d", w.Code)
	}
	var events []map[string]any
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var ev map[string]any
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				t.Fatalf("decode stream event: %v", err)
			}
			events = append(events, ev)
		}
	}
	wantMeta := map[string]any{"session_id": "receipt-fixture", "cost_usd": 0.125, "tokens_in": float64(17), "tokens_out": float64(5), "tokens_cache_read": float64(3), "tokens_cache_write": float64(2)}
	wantUsage := maps.Clone(wantMeta)
	wantUsage["type"] = "usage"
	assertEvents := func(source string, events []map[string]any) {
		t.Helper()
		got := make(map[string][]map[string]any)
		for _, ev := range events {
			if typ, ok := ev["type"].(string); ok {
				got[typ] = append(got[typ], ev)
			}
		}
		for typ, want := range map[string]map[string]any{
			"text": {"type": "text", "text": "partial output"}, "usage": wantUsage,
			"result": {"type": "result", "text": "", "authoritative": true}, "done": {"type": "done"},
		} {
			if len(got[typ]) != 1 || !maps.Equal(got[typ][0], want) {
				t.Errorf("%s %s event = %v; want %v", source, typ, got[typ], want)
			}
		}
		if len(got["error"]) != 0 || len(got["blocked"]) != 0 {
			t.Errorf("%s blank result was reported as failed or blocked", source)
		}
	}
	assertEvents("stream", events)
	for range 2 {
		w := get(s, turnPath, owner)
		var reply struct{ Turn *chatTurn }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Turn == nil || reply.Turn.Running || reply.Turn.ID != "receipt-turn" {
			t.Fatalf("owner turn read did not yield the completed turn: status=%d", w.Code)
		}
		assertEvents("turn", reply.Turn.Events)
	}
	assertPrivate(s)

	if err := s.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(filepath.Join(settings.WorkDir, "console.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	fresh := &Server{cfg: s.cfg, cfgDir: s.cfgDir, store: reopened, auth: auth.NewManager(), mux: http.NewServeMux(), agents: s.agents}
	fresh.routes()
	owner = loginAs(fresh, "admin")
	if w := get(fresh, turnPath, owner); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"turn":null}` {
		t.Fatalf("fresh registry should have no turn: %d", w.Code)
	}
	assertPrivate(fresh)
	wantMeta["agent"] = "fusion-code"
	wantMeta["workdir"] = settings.WorkDir
	for range 2 {
		w := get(fresh, messagesPath, owner)
		var reply struct{ Messages []store.Message }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || len(reply.Messages) != 2 {
			t.Errorf("owner history should have the user task and assistant receipt: status=%d messages=%d", w.Code, len(reply.Messages))
			continue
		}
		user, assistant := reply.Messages[0], reply.Messages[1]
		var meta map[string]any
		if user.Role != "user" || user.Content != "fixture" || assistant.Role != "assistant" || assistant.Content != "" {
			t.Error("history promoted progress or did not preserve the empty assistant result")
		}
		if err := json.Unmarshal([]byte(assistant.Meta), &meta); err != nil || !maps.Equal(meta, wantMeta) {
			t.Errorf("saved receipt metadata = %v; want %v; decode error=%v", meta, wantMeta, err)
		}
	}
	pending, err := reopened.PendingMemoryEvents(10)
	if err != nil || len(pending) != 0 {
		t.Errorf("blank result entered worker memory: count=%d err=%v", len(pending), err)
	}
	launches, err := os.ReadFile(filepath.Join(settings.WorkDir, "launches"))
	if err != nil || string(launches) != "run\n" {
		t.Errorf("expected one fixture launch and no rerun on readback: launches=%q err=%v", launches, err)
	}
}

func TestFusionCodeAgentRunRequiresConversationOwner(t *testing.T) {
	s, settings := setupFusionCodeDelivery(t, "fusion-code", "off", "printf 'run\\n' >> launches\n"+deliveryPrint(deliveryReceipt))
	s.routes()
	id, err := s.store.CreateConversation("fixture-owner", "receipt", "chat", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// Keep the negative control safe even against a handler without the check.
	// Any attempted write aborts before it can create a message or start a worker.
	db, err := sql.Open("sqlite", filepath.Join(settings.WorkDir, "console.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TRIGGER no_submission BEFORE INSERT ON messages
		BEGIN SELECT RAISE(ABORT, 'test write barrier'); END`); err != nil {
		t.Fatal(err)
	}
	cookie := loginCookie(t, s)
	const notFound = `{"error":"conversation not found"}`
	for _, background := range []bool{false, true} {
		for _, target := range []int64{id, id + 1} {
			body := fmt.Sprintf(`{"conversation_id":%d,"agent":"fusion-code","task":"fixture","background":%t}`, target, background)
			r := httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(body))
			r.AddCookie(cookie)
			w := httptest.NewRecorder()
			s.mux.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound || strings.TrimSpace(w.Body.String()) != notFound {
				t.Errorf("rejected target %d (background=%t): status=%d, want 404 with generic response", target, background, w.Code)
			}
			messages, err := s.store.ListMessages(target)
			if err != nil || len(messages) != 0 {
				t.Errorf("rejected target %d changed its messages: count=%d err=%v", target, len(messages), err)
			}
			if s.turns.snapshot(target, "admin") != nil || s.turns.snapshot(target, "fixture-owner") != nil {
				t.Errorf("rejected target %d created a turn", target)
			}
		}
	}
	queued, err := s.store.ListDispatchRuns(10)
	if err != nil || len(queued) != 0 || len(s.bg.list(0)) != 0 {
		t.Errorf("rejected submissions changed dispatch state: stored=%d err=%v", len(queued), err)
	}
	if _, err := os.Stat(filepath.Join(settings.WorkDir, "launches")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("rejected submission reached worker launch, marker status=%v", err)
	}
}

func TestFusionCodeAgentRunUnavailableStore(t *testing.T) {
	s, _ := setupFusionCodeDelivery(t, "fusion-code", "off", deliveryPrint(deliveryReceipt))
	s.store = nil
	s.routes()
	r := httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(`{"conversation_id":1,"agent":"fusion-code","task":"fixture"}`))
	r.AddCookie(loginCookie(t, s))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusInternalServerError || strings.TrimSpace(w.Body.String()) != `{"error":"conversation store unavailable"}` {
		t.Errorf("missing store did not fail closed: status=%d", w.Code)
	}
	if s.turns.snapshot(1, "admin") != nil {
		t.Error("missing store left a turn")
	}
}

func TestChatTurnRegistryRetainsLatestReceiptUsage(t *testing.T) {
	for _, overCap := range []bool{false, true} {
		t.Run(fmt.Sprintf("over_cap=%t", overCap), func(t *testing.T) {
			var g chatTurnRegistry
			turn, err := g.beginWithReceiptUsage(1, "owner", "fixture", "agent", "fixture", true)
			if err != nil {
				t.Fatal(err)
			}
			for i := range turnMaxEvents {
				g.record(turn, map[string]any{"type": "tool", "detail": i})
			}
			if overCap {
				g.record(turn, map[string]any{"type": "error", "text": "fixture"})
			}
			before := g.snapshot(1, "owner")
			g.record(turn, map[string]any{"type": "usage", "session_id": "initial", "tokens_in": 1})
			first := g.snapshot(1, "owner")
			for i := 2; i <= 20; i++ {
				g.record(turn, map[string]any{"type": "usage", "session_id": "latest", "tokens_in": i})
			}
			g.record(turn, map[string]any{"type": "result", "text": ""})
			g.record(turn, map[string]any{"type": "done"})
			g.finish(turn)
			got := g.snapshot(1, "owner")
			wantLen := turnMaxEvents + 2
			if overCap {
				wantLen++
			}
			if !got.Truncated || len(got.Events) != wantLen {
				t.Fatalf("snapshot bound: count=%d want=%d truncated=%t", len(got.Events), wantLen, got.Truncated)
			}
			last := got.Events[len(got.Events)-3:]
			if !maps.Equal(last[0], map[string]any{"type": "usage", "session_id": "latest", "tokens_in": 20}) || last[1]["type"] != "result" || last[2]["type"] != "done" {
				t.Errorf("terminal receipt missing or out of order: %v", last)
			}
			if want, found := overCap, got.Events[len(got.Events)-4]["type"] == "error"; found != want {
				t.Error("recording receipt did not preserve earlier terminal event")
			}
			if before.Truncated || before.Events[turnMaxEvents-1]["detail"] != turnMaxEvents-1 || first.Events[len(first.Events)-1]["session_id"] != "initial" {
				t.Error("recording receipt mutated a prior snapshot or dropped the initial receipt")
			}
		})
	}
}

func TestFusionCodeInteractiveReceiptStorageFailure(t *testing.T) {
	s, settings := setupFusionCodeDelivery(t, "fusion-code", "fusion-memory", deliveryPrint(deliveryPartial, deliveryReceipt))
	s.routes()
	id, err := s.store.CreateConversation("admin", "receipt", "chat", "", "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(settings.WorkDir, "console.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TRIGGER fail_receipt BEFORE INSERT ON messages WHEN NEW.role = 'assistant'
		BEGIN SELECT RAISE(ABORT, 'synthetic-private-store-error'); END`); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(fmt.Sprintf(`{"conversation_id":%d,"agent":"fusion-code","task":"fixture"}`, id)))
	r.AddCookie(loginCookie(t, s))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	out := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(out, `"type":"error"`) || !strings.Contains(out, "could not save agent receipt") || strings.Contains(out, `"type":"done"`) || strings.Contains(out, "synthetic-private-store-error") {
		t.Errorf("assistant insert failure should yield a sanitized stream error without done: status=%d", w.Code)
	}
	messages, err := s.store.ListMessages(id)
	if err != nil || len(messages) != 1 || messages[0].Role != "user" {
		t.Errorf("failed insert did not leave just the user message: count=%d err=%v", len(messages), err)
	}
	pending, err := s.store.PendingMemoryEvents(10)
	if err != nil || len(pending) != 0 {
		t.Errorf("failed receipt entered worker memory: count=%d err=%v", len(pending), err)
	}
}

func TestFusionCodeDispatchPersistsFailedAttemptUsage(t *testing.T) {
	s, settings := setupFusionCodeDelivery(t, "fusion-code", "off", deliveryPrint(deliveryPartial, deliveryFailure))
	id, err := s.store.CreateConversation("admin", "fixture", "chat", "", "")
	if err != nil {
		t.Fatal(err)
	}
	args := dispatchArgs{Agent: settings.Name, Task: "fixture", fromMCP: true}
	if _, err := s.enqueueBackgroundDispatch(id, "admin", args, nil, settings.Name, settings, 0); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		rows, err := s.store.ListDispatchRuns(10)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 && rows[0].Status != "queued" && rows[0].Status != "running" {
			row := rows[0]
			if row.Status != "error" || !strings.Contains(row.Error, "terminal result reported failure") || row.Result != "" {
				t.Fatal("attempt did not persist a terminal-result failure")
			}
			if row.CostUSD != 0.25 || row.TokensIn != 7 || row.TokensOut != 3 {
				t.Errorf("failed attempt lost observed usage: cost=%v in=%d out=%d", row.CostUSD, row.TokensIn, row.TokensOut)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("failed attempt did not persist a terminal state")
}

func TestFusionCodeInteractiveLegacyResultIsNotAuthoritative(t *testing.T) {
	s, _ := setupFusionCodeDelivery(t, "claude", "off", deliveryPrint(deliveryPartial, deliverySuccess))
	s.routes()
	id, err := s.store.CreateConversation("admin", "legacy", "agent", "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agent/run", strings.NewReader(fmt.Sprintf(`{"conversation_id":%d,"agent":"claude","task":"fixture"}`, id)))
	r.AddCookie(loginCookie(t, s))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	out := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(out, `"text":"confirmed output","type":"result"`) || strings.Contains(out, `"authoritative"`) {
		t.Errorf("legacy result must not be marked authoritative: status=%d", w.Code)
	}
}

func TestFusionCodeDispatchBudgetRetainsObservedUsage(t *testing.T) {
	s, settings := setupFusionCodeDelivery(t, "fusion-code", "off", deliveryPrint(deliveryPartial, deliveryReceipt))
	id, err := s.store.CreateConversation("admin", "budget", "agent", "fusion-code", "")
	if err != nil {
		t.Fatal(err)
	}
	args := dispatchArgs{Agent: settings.Name, Task: "fixture", fromMCP: true}
	if _, err := s.enqueueBackgroundDispatch(id, "admin", args, nil, settings.Name, settings, 0.1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := s.store.ListDispatchRuns(10)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 && rows[0].Status != "queued" && rows[0].Status != "running" {
			row := rows[0]
			if row.Status != "error" || row.Result != "" || !strings.Contains(row.Error, "budget cap") {
				t.Error("cost cap did not stop the dispatch without delivering a result")
			}
			if row.CostUSD != 0.125 || row.TokensIn != 17 || row.TokensOut != 5 {
				t.Errorf("cap-crossing usage lost: cost=%v in=%d out=%d", row.CostUSD, row.TokensIn, row.TokensOut)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("budget-stopped dispatch did not reach a terminal state")
}

type deliveryStopAdapter struct {
	started chan struct{}
	events  chan agent.Event
}

func (*deliveryStopAdapter) Name() string { return "fixture" }
func (*deliveryStopAdapter) Detect() bool { return true }
func (a *deliveryStopAdapter) Run(context.Context, agent.RunOpts) (<-chan agent.Event, error) {
	close(a.started)
	return a.events, nil
}

func TestFusionCodeStopDrain(t *testing.T) {
	for _, reason := range []string{"error", "cancel"} {
		t.Run(reason, func(t *testing.T) {
			s, settings := setupFusionCodeDelivery(t, "fusion-code", "off", "exit 0")
			sock := filepath.Join(t.TempDir(), "stop.sock")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			type report struct {
				Method string
				Params map[string]any
			}
			calls := make(chan report, 3)
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
					var req report
					if json.NewDecoder(conn).Decode(&req) == nil {
						select {
						case calls <- req:
						default:
						}
						_, _ = fmt.Fprintln(conn, `{"jsonrpc":"2.0","id":1,"result":{"ok":true,"emitted":true}}`)
					}
					_ = conn.Close()
				}
			}()
			t.Cleanup(func() { _ = ln.Close(); <-stopped })
			s.harness = harness.New(sock)
			a := &deliveryStopAdapter{started: make(chan struct{}), events: make(chan agent.Event, 2)}
			s.agents[settings.Name] = a
			closed := false
			t.Cleanup(func() {
				if !closed {
					close(a.events)
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				wk := &config.WorkerConfig{Name: settings.Name, Agent: settings.Name, WorkDir: settings.WorkDir, Isolation: "standalone", Enabled: true}
				_, err := s.finishDispatch(ctx, 71, "admin", "fixture", dispatchArgs{Agent: settings.Name, Task: "fixture"}, wk, settings.Name, settings, 0, nil, nil)
				done <- err
			}()
			select {
			case <-a.started:
			case <-ctx.Done():
				t.Fatal("fixture did not start")
			}
			wantReason := "budget_cap"
			if reason == "cancel" {
				wantReason = "cancel_or_timeout"
				cancel()
			} else {
				a.events <- agent.Event{Type: agent.EventError, Text: "fixture stop"}
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("stopped dispatch returned success")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("dispatch blocked on an open worker stream")
			}
			if s.dispatchInFlight.Load() != 1 {
				t.Error("dispatch reservation was released before its worker stream closed")
			}
			requested := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			stop := &agent.StopEvidence{Request: agent.StopRequest{Reason: wantReason, RequestedAt: requested}, Receipt: "process_group_kill", Terminal: "killed", FinalCost: 0.125}
			a.events <- agent.Event{Type: agent.EventStopEvidence, Stop: stop}
			a.events <- agent.Event{Type: agent.EventStopEvidence, Stop: stop}
			close(a.events)
			closed = true
			deadline := time.Now().Add(3 * time.Second)
			for s.dispatchInFlight.Load() != 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if s.dispatchInFlight.Load() != 0 {
				t.Fatal("worker stream closed without releasing the dispatch reservation")
			}
			if len(calls) != 1 {
				t.Fatalf("late stop should be forwarded exactly once; reports=%d", len(calls))
			}
			call := <-calls
			want := map[string]any{"session_id": "71", "reason": wantReason, "receipt": "process_group_kill", "terminal": "killed", "final_cost": 0.125, "requested_at": requested.Format(time.RFC3339)}
			if call.Method != "stop_evidence.report" || !maps.Equal(call.Params, want) {
				t.Error("forwarded stop evidence did not match the fixture")
			}
		})
	}
}

func TestFusionCodeDispatchBlocksBlankBeforeAudit(t *testing.T) {
	for _, line := range []string{deliveryEmpty, strings.Replace(deliveryEmpty, `"result":""`, `"result":"   "`, 1)} {
		t.Run(line, func(t *testing.T) {
			s, settings := setupFusionCodeDelivery(t, "fusion-code", "off", deliveryPrint(deliveryPartial, line))
			auditMarker := filepath.Join(settings.WorkDir, "audit-called")
			t.Setenv("PATH", settings.WorkDir)
			git := "#!/bin/sh\nprintf 'audit called\\n' > audit-called\ncase \"$2\" in --is-inside-work-tree) printf 'true\\n';; --abbrev-ref) printf 'fixture-branch\\n';; --porcelain) printf ' M fixture\\n';; esac\n"
			if err := os.WriteFile(filepath.Join(settings.WorkDir, "git"), []byte(git), 0700); err != nil {
				t.Fatal(err)
			}
			out, err := runFusionCodeDispatchFixture(t, s, settings)
			var blocked *dispatchBlocked
			if out != "" || !errors.As(err, &blocked) || blocked.Status != "blocked" || !strings.Contains(blocked.Reason, "without a result") {
				t.Error("verified blank result was not blocked as missing delivery content")
			}
			if _, err := os.Stat(auditMarker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("blank result reached publication audit")
			}
		})
	}
}

func TestFusionCodeDispatchWatermarkKeepsConfirmedResult(t *testing.T) {
	const longAssistant = `block=x
for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16; do block="$block$block"; done
i=0
while [ "$i" -lt 129 ]; do
	printf '%s%s%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"' "$block" '"}]}}'
	i=$((i+1))
done`
	s, settings := setupFusionCodeDelivery(t, "fusion-code", "off", longAssistant+"\n"+deliveryPrint(deliverySuccess))
	t.Setenv("PATH", settings.WorkDir)
	out, err := runFusionCodeDispatchFixture(t, s, settings)
	if err != nil || out != "confirmed output" {
		t.Fatalf("partial stream displaced confirmed result: returned_bytes=%d err=%v", len(out), err)
	}
}

func TestFusionCodeDispatchPreservesLegacyEmptyResultFallback(t *testing.T) {
	const reasoning = `{"type":"item.completed","item":{"type":"reasoning","text":"legacy output"}}`
	const empty = `{"type":"item.completed","item":{"type":"agent_message","text":""}}`
	s, settings := setupFusionCodeDelivery(t, "codex", "off", deliveryPrint(reasoning, empty))
	t.Setenv("PATH", settings.WorkDir)
	out, err := runFusionCodeDispatchFixture(t, s, settings)
	if err != nil || out != "legacy output" {
		t.Fatalf("legacy fallback changed: returned_bytes=%d err=%v", len(out), err)
	}
}

func runFusionCodeDispatchFixture(t *testing.T, s *Server, settings config.AgentSettings) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	wk := config.WorkerConfig{Name: settings.Name, Agent: settings.Name, Isolation: "standalone", WorkDir: settings.WorkDir, Enabled: true}
	return s.finishDispatch(ctx, 0, "admin", "dispatch", dispatchArgs{Agent: settings.Name, Task: "fixture"}, &wk, settings.Name, settings, 0, nil, nil)
}
