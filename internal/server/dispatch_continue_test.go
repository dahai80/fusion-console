package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/store"
)

// fakeChatBrain answers every chat completion with one streamed reply and
// records the request bodies.
func fakeChatBrain(t *testing.T, reply string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", reply)
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), bodies...) }
}

func chatBrainServer(t *testing.T, baseURL string) *Server {
	t.Helper()
	t.Setenv("FUSION_CONSOLE_APIKEY_FAKEBRAIN", "k")
	cfg := &config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}}
	cfg.Provider = []config.Provider{{ID: "fake", Type: config.ProviderOpenAICompat, BaseURL: baseURL + "/v1",
		Model: "brain-m", Enabled: true, APIKeyID: "FAKEBRAIN"}}
	cfg.Orchestrator = config.DefaultOrchestrator()
	cfg.Orchestrator.Mode = "auto"
	cfg.Orchestrator.BrainMode = "chat"
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(cfg, t.TempDir(), st)
}

// TestChatBrainContinueReportsBlockedRun: in chat-brain mode a blocked
// background run wakes the planner, which posts its own report after the
// receipt — the chat no longer ends on the raw worker card.
func TestChatBrainContinueReportsBlockedRun(t *testing.T) {
	srv, bodies := fakeChatBrain(t, "调研结论：……")
	s := chatBrainServer(t, srv.URL)
	conv, err := s.store.CreateConversation("admin", "t", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetConversationModel("admin", conv, "fake", "brain-m"); err != nil {
		t.Fatal(err)
	}
	_, _ = s.store.AppendMessage(conv, "user", "查 pipeline", "{}")
	_, _ = s.store.AppendMessage(conv, "assistant", "> ⏸ background run #32 blocked — **ASTRA**", "{}")
	s.maybeAutoContinue(&bgRun{ID: 32, ConversationID: conv, User: "admin", Status: "blocked"})
	msgs, _ := s.store.ListMessages(conv)
	if last := msgs[len(msgs)-1]; last.Role != "assistant" || last.Content != "调研结论：……" {
		t.Fatalf("last message = %+v, want the brain report", last)
	}
	got := bodies()
	if len(got) != 1 || !strings.Contains(got[0], "[auto-continue]") || !strings.Contains(got[0], "background run #32 blocked") {
		t.Fatalf("brain request bodies = %v", got)
	}
	if turn := s.turns.snapshot(conv, "admin"); turn == nil || turn.Running {
		t.Fatalf("wake turn = %+v, want a finished turn", turn)
	}
}

// TestChatBrainContinueWaitsForSiblings: parallel runs report once — only the
// last one to finish wakes the brain.
func TestChatBrainContinueWaitsForSiblings(t *testing.T) {
	srv, bodies := fakeChatBrain(t, "ok")
	s := chatBrainServer(t, srv.URL)
	conv, _ := s.store.CreateConversation("admin", "t", "", "", "")
	s.cfg.Chat.DefaultProviderID = "fake" // no conversation binding: chat default applies
	_, _ = s.store.AppendMessage(conv, "assistant", "receipt", "{}")
	s.bg.runs = append(s.bg.runs, &bgRun{ID: 2, ConversationID: conv, Status: "running"})
	s.maybeAutoContinue(&bgRun{ID: 1, ConversationID: conv, User: "admin", Status: "done"})
	if n := len(bodies()); n != 0 {
		t.Fatalf("brain woke %d times while a sibling still runs", n)
	}
	s.bg.runs[0].Status = "done"
	s.maybeAutoContinue(&bgRun{ID: 2, ConversationID: conv, User: "admin", Status: "done"})
	if n := len(bodies()); n != 1 {
		t.Fatalf("brain woke %d times after the last run, want 1", n)
	}
}

// TestBlockedKeepsPartialOutput: findings streamed before the blocked
// envelope survive on the error for the receipt.
func TestBlockedKeepsPartialOutput(t *testing.T) {
	b := blockedResult(`{"status":"blocked","reason":"need PR waiver"}`)
	if b == nil || b.Partial != "" {
		t.Fatalf("blocked = %+v", b)
	}
	if strings.Contains(b.Error(), "Partial") {
		t.Fatalf("Error() leaks Partial: %s", b.Error())
	}
}
