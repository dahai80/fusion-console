package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/chat"
	"github.com/dahai80/fusion-console/internal/config"
)

// chatContinueWaitMax bounds how long a finished run waits for the user's own
// turn in the same conversation to end before the brain reports back.
var chatContinueWaitMax = 10 * time.Minute

// chatContinuePoll paces that wait.
var chatContinuePoll = 3 * time.Second

// chatBrainContinue is the chat-brain counterpart of the agent-brain wake-up:
// once the last background run of a conversation settles (done, blocked or
// failed), the planner gets one more turn over the chat history — which
// already holds the run receipts — so it reports the outcome to the user or
// takes the next step. Without it a chat ends on the raw worker receipt and
// the brain never says the work is finished.
func (s *Server) chatBrainContinue(run *bgRun) {
	conv := run.ConversationID
	if s.bg.hasActiveInConv(conv, run.ID) {
		log.Printf("orchestrator: background run #%d: chat auto-continue deferred — other runs still active conv=%d", run.ID, conv)
		return
	}
	s.autoMu.Lock()
	s.autoDepth[conv]++
	depth := s.autoDepth[conv]
	s.autoMu.Unlock()
	if depth > autoContinueMax {
		log.Printf("orchestrator: background run #%d: auto-continue cap %d reached conv=%d — waiting for human", run.ID, autoContinueMax, conv)
		return
	}
	user := run.User
	tp, opts, apiKey, provID, err := s.chatBrainProvider(conv, user)
	if err != nil {
		log.Printf("orchestrator: background run #%d: chat auto-continue skipped: %v", run.ID, err)
		return
	}
	request := fmt.Sprintf("[auto-continue] background run #%d %s", run.ID, run.Status)
	deadline := time.Now().Add(chatContinueWaitMax)
	var turn *chatTurn
	for {
		turn, err = s.turns.begin(conv, user, "", "chat", request)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			log.Printf("orchestrator: background run #%d: chat auto-continue gave up waiting for conv=%d", run.ID, conv)
			return
		}
		time.Sleep(chatContinuePoll)
	}
	defer s.turns.finish(turn)
	// The user may have spoken while this run waited; that turn already saw
	// the receipt (and may have dispatched more work).
	if s.bg.hasActiveInConv(conv, run.ID) {
		return
	}
	msgs, err := s.store.ListMessages(conv)
	if err != nil {
		log.Printf("orchestrator: chat auto-continue conv=%d: list messages: %v", conv, err)
		return
	}
	s.autoMu.Lock()
	humanSpoke := s.autoDepth[conv] < depth // a human turn resets the chain
	s.autoMu.Unlock()
	if humanSpoke {
		return
	}
	chatMsgs := make([]chat.Message, 0, len(msgs)+1)
	for _, m := range msgs {
		chatMsgs = append(chatMsgs, chat.Message{Role: m.Role, Content: m.Content})
	}
	chatMsgs = append(chatMsgs, chat.Message{Role: "user", Content: chatContinuePrompt})
	if s.cfg.Harness.Enabled {
		pre, err := s.harness.PreLLM(conv, s.cfg.Harness.BudgetTokens, opts.model, chatMsgs)
		if err != nil || !pre.Proceed {
			log.Printf("orchestrator: chat auto-continue conv=%d denied by harness (err=%v)", conv, err)
			return
		}
		if len(pre.Messages) > 0 {
			chatMsgs = pre.Messages
		}
	}
	log.Printf("orchestrator: auto-continue conv=%d depth=%d after run #%d (%s) chat brain provider=%s model=%s", conv, depth, run.ID, run.Status, provID, opts.model)
	ctx, cancel := context.WithTimeout(context.Background(), s.dispatchTimeout())
	defer cancel()
	send := func(ev map[string]any) { s.turns.record(turn, ev) }
	full, total := s.runPlannerLoop(ctx, tp, opts, apiKey, chatMsgs, send)
	if strings.TrimSpace(full) != "" {
		meta, _ := json.Marshal(map[string]any{
			"provider": provID, "model": opts.model, "orchestrated": true, "auto_continue": run.ID,
			"tokens_in": total.TokensIn, "tokens_out": total.TokensOut,
		})
		_, _ = s.store.AppendMessage(conv, "assistant", full, string(meta))
		if total.TokensIn > 0 || total.TokensOut > 0 {
			_ = s.store.LogCost(conv, user, "chat:"+provID, total.CostUSD, total.TokensIn, total.TokensOut)
		}
	}
	if s.cfg.Harness.Enabled {
		if _, _, err := s.harness.PostLLM(conv, s.cfg.Harness.BudgetTokens, total.TokensIn+total.TokensOut); err != nil {
			log.Printf("orchestrator: chat auto-continue harness post_llm unavailable: %v", err)
		}
	}
	send(map[string]any{"type": "done"})
}

// chatContinuePrompt is the transient nudge for the wake turn; it is not
// stored, so the saved chat reads as the brain reporting on its own.
const chatContinuePrompt = "[auto-continue] The background run(s) above have finished — this message comes from the console, not the user. " +
	"Report the outcome to the user now: what was found or done, with the concrete facts from the receipts. " +
	"If a run was blocked or failed, say why in plain words and either fix the dispatch yourself (for example re-run a read-only task with requires_repo=false) or ask the user only for what is truly missing. " +
	"If the original request has further steps, continue them. Do not repeat a dispatch that already succeeded."

// chatBrainProvider resolves the provider and model a background wake turn
// uses, mirroring handleChat without a request override: brain config >
// the conversation's stored binding (handleChat persists the resolved
// choice every turn) > chat default > first gateway provider.
func (s *Server) chatBrainProvider(conv int64, user string) (chat.ToolProvider, *providerOpts, string, string, error) {
	var prov *config.Provider
	model := ""
	if bp := strings.TrimSpace(s.cfg.Orchestrator.BrainProviderID); bp != "" {
		if p, ok := s.providerByID(bp); ok {
			prov, model = p, strings.TrimSpace(s.cfg.Orchestrator.BrainModel)
		}
	}
	if prov == nil {
		if c, err := s.store.Conversation(user, conv); err == nil && c.ProviderID != "" {
			if p, ok := s.providerByID(c.ProviderID); ok {
				prov, model = p, strings.TrimSpace(c.Model)
			}
		}
	}
	if prov == nil {
		if p, ok := s.providerByID(strings.TrimSpace(s.cfg.Chat.DefaultProviderID)); ok {
			prov, model = p, strings.TrimSpace(s.cfg.Chat.DefaultModel)
		}
	}
	if prov == nil {
		if gp, ok := s.firstGatewayProvider(); ok {
			prov = gp
		}
	}
	if prov == nil {
		return nil, nil, "", "", fmt.Errorf("no usable chat provider")
	}
	if model == "" {
		model = prov.DefaultModel()
	}
	if model == "" {
		return nil, nil, "", "", fmt.Errorf("provider %s has no model", prov.ID)
	}
	p, err := buildProvider(prov)
	if err != nil {
		return nil, nil, "", "", err
	}
	tp, ok := p.(chat.ToolProvider)
	if !ok {
		return nil, nil, "", "", fmt.Errorf("provider %s does not support tool calls", prov.ID)
	}
	apiKey := "mlx-local"
	if prov.ID != "fusion-mlx" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if apiKey, err = s.resolveProviderKey(ctx, prov); err != nil {
			return nil, nil, "", "", fmt.Errorf("api key unavailable for provider %s: %v", prov.ID, err)
		}
	}
	return tp, &providerOpts{convID: conv, budget: s.cfg.Harness.BudgetTokens, model: model, user: user}, apiKey, prov.ID, nil
}

// hasActiveInConv reports whether any run of the conversation other than
// excludeID is still queued or running.
func (r *dispatchRegistry) hasActiveInConv(convID, excludeID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		if run.ID != excludeID && run.ConversationID == convID &&
			(run.Status == "queued" || run.Status == "running") {
			return true
		}
	}
	return false
}
