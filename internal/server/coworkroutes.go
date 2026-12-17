package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/store"
)

type coworkMessage struct {
	store.Message
	Run *coworkRun `json:",omitempty"`
}

type coworkChatRequest struct {
	ConversationID int64  `json:"conversation_id"`
	ProviderID     string `json:"provider_id"`
	Model          string `json:"model"`
	Content        string `json:"content"`
	Orchestrate    bool   `json:"orchestrate"`
	TurnID         string `json:"turn_id"`
}

func (s *Server) requireCowork(w http.ResponseWriter) bool {
	if s.cfg.Features.CoworkDispatch {
		return true
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "cowork dispatch is disabled", "code": "cowork_disabled"})
	return false
}

func (s *Server) coworkContext(r *http.Request) context.Context {
	return withServiceIdentity(r.Context(), serviceIdentityForRequest(r, s.auth.User(r)))
}

func writeCoworkError(w http.ResponseWriter, err error) {
	var httpErr *coworkHTTPError
	if errors.As(err, &httpErr) {
		writeJSON(w, httpErr.StatusCode, map[string]string{"error": httpErr.Message, "code": httpErr.Code})
		return
	}
	serverError(w, err, http.StatusBadGateway)
}

func (s *Server) handleCoworkRun(w http.ResponseWriter, r *http.Request) {
	if !s.requireCowork(w) {
		return
	}
	run, err := s.cowork.runStatus(s.coworkContext(r), r.PathValue("job_id"))
	if err != nil {
		writeCoworkError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleCoworkRunCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireCowork(w) {
		return
	}
	result, err := s.cowork.cancelRun(s.coworkContext(r), r.PathValue("job_id"))
	if err != nil {
		writeCoworkError(w, err)
		return
	}
	log.Printf("server: cowork run %s cancel requested by %s", r.PathValue("job_id"), s.auth.User(r))
	writeJSON(w, http.StatusAccepted, result)
}

func (s *Server) handleCoworkPendingApprovals(w http.ResponseWriter, r *http.Request) {
	if !s.requireCowork(w) {
		return
	}
	approvals, err := s.cowork.pendingApprovals(s.coworkContext(r))
	if err != nil {
		writeCoworkError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": approvals})
}

func (s *Server) handleCoworkApproval(w http.ResponseWriter, r *http.Request) {
	if !s.requireCowork(w) {
		return
	}
	var decision coworkApprovalDecision
	if err := json.NewDecoder(io.LimitReader(r.Body, coworkHTTPBodyLimit)).Decode(&decision); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid approval body"})
		return
	}
	if err := s.cowork.decideApproval(s.coworkContext(r), r.PathValue("approval_id"), decision); err != nil {
		writeCoworkError(w, err)
		return
	}
	log.Printf("server: cowork approval %s decision=%s user=%s", r.PathValue("approval_id"), decision.Decision, s.auth.User(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCoworkRunEvents(w http.ResponseWriter, r *http.Request) {
	if !s.requireCowork(w) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		serverError(w, errors.New("cowork SSE requires response flushing"), http.StatusInternalServerError)
		return
	}
	stream, err := s.cowork.streamRunEvents(s.coworkContext(r), r.PathValue("job_id"), r.Header.Get("Last-Event-ID"))
	if err != nil {
		writeCoworkError(w, err)
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	ticker := time.NewTicker(turnHeartbeat)
	defer ticker.Stop()
	events := make(chan struct {
		event coworkEvent
		err   error
	}, 1)
	go func() {
		for {
			event, err := stream.Next()
			select {
			case events <- struct {
				event coworkEvent
				err   error
			}{event, err}:
			case <-r.Context().Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case item := <-events:
			if item.err != nil {
				if !errors.Is(item.err, io.EOF) && r.Context().Err() == nil {
					log.Printf("server: cowork run %s event stream failed: %v", r.PathValue("job_id"), item.err)
				}
				return
			}
			if err := writeCoworkEvent(w, flusher, item.event); err != nil {
				return
			}
			if item.event.Run != nil && coworkTerminal(item.event.Run.RunState) {
				return
			}
		}
	}
}

func writeCoworkEvent(w http.ResponseWriter, flusher http.Flusher, event coworkEvent) error {
	if event.ID != "" {
		if _, err := io.WriteString(w, "id: "+strings.ReplaceAll(event.ID, "\n", "")+"\n"); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, "event: "+strings.ReplaceAll(event.Event, "\n", "")+"\n"); err != nil {
		return err
	}
	payload := event.Run
	if payload == nil {
		encoded, err := json.Marshal(event)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(encoded), "\n") {
			if _, err := io.WriteString(w, "data: "+line+"\n"); err != nil {
				return err
			}
		}
		_, err = io.WriteString(w, "\n")
		flusher.Flush()
		return err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, "data: "+string(encoded)+"\n\n"); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func coworkTerminal(runState string) bool {
	switch runState {
	case "SUCCEEDED", "SUCCEEDED_DEGRADED", "FAILED", "CANCELLED", "APPROVAL_EXPIRED", "REJECTED":
		return true
	default:
		return false
	}
}

func coworkArtifactIDs(run *coworkRun) []string {
	if run == nil {
		return nil
	}
	ids := make([]string, 0, len(run.Artifacts)+1)
	for _, artifact := range run.Artifacts {
		ids = append(ids, artifact.ArtifactID)
	}
	if run.FinalArtifactID != "" {
		ids = append(ids, run.FinalArtifactID)
	}
	return ids
}

func (s *Server) runCoworkChatTurn(ctx context.Context, req coworkChatRequest, user, model string, userMsgID int64, send func(map[string]any)) {
	traceID := serviceIdentityFromContext(ctx).TraceID
	var result coworkDispatchResult
	err := s.cowork.dispatchContext(ctx, strings.TrimSpace(s.cfg.Cowork.ChatWorkflowID), map[string]any{
		"message": req.Content, "model": model, "session_id": "conv-" + strconv.FormatInt(req.ConversationID, 10),
	}, map[string]any{
		"work_item_id": "conv-" + strconv.FormatInt(req.ConversationID, 10), "dispatch_id": traceID,
		"brain_mode": "cowork", "user": user, "conv_id": req.ConversationID, "trace_id": traceID,
	}, &result)
	if err != nil {
		log.Printf("server: cowork dispatch failed conv=%d: %v", req.ConversationID, err)
		send(map[string]any{"type": "error", "text": "cowork dispatch: " + err.Error()})
		return
	}
	log.Printf("server: cowork dispatch accepted conv=%d job=%s state=%s", req.ConversationID, result.JobID, result.RunState)
	// Bind the job to the user message row immediately: a console restart
	// mid-run must still find the in-flight run on hydration.
	if userMsgID != 0 {
		if err := s.store.UpdateMessageRun(userMsgID, result.JobID, nil); err != nil {
			log.Printf("server: persist cowork job binding failed conv=%d msg=%d job=%s: %v", req.ConversationID, userMsgID, result.JobID, err)
		}
	}
	send(map[string]any{"type": "cowork_job", "job_id": result.JobID, "run_state": result.RunState, "events_url": result.EventsURL, "status_url": result.StatusURL, "cancel_url": result.CancelURL})
	stream, err := s.cowork.streamRunEvents(ctx, result.JobID, "")
	if err != nil {
		log.Printf("server: cowork event stream open failed job=%s: %v", result.JobID, err)
		send(map[string]any{"type": "error", "text": "cowork events: " + err.Error()})
	}
	if stream != nil {
		defer stream.Close()
	}
	var full strings.Builder
	var terminal *coworkRun
	for stream != nil {
		event, err := stream.Next()
		if err != nil {
			if ctx.Err() != nil {
				send(map[string]any{"type": "error", "text": "cowork run timed out: " + ctx.Err().Error()})
			} else {
				send(map[string]any{"type": "error", "text": "cowork events: " + err.Error()})
			}
			break
		}
		if event.Text != "" {
			full.WriteString(event.Text)
			send(map[string]any{"type": "delta", "text": event.Text, "job_id": result.JobID, "event_seq": event.EventSeq, "agent_id": event.AgentID, "subagent_id": event.SubagentID})
		}
		if event.Run != nil {
			run := *event.Run
			send(map[string]any{"type": "cowork_run", "job_id": run.JobID, "run_state": run.RunState, "phase": run.Phase, "progress": run.Progress, "event_seq": run.EventSeq, "run": run})
			if coworkTerminal(run.RunState) {
				terminal = &run
				break
			}
		}
	}
	if terminal == nil {
		recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		run, statusErr := s.cowork.runStatus(recoveryCtx, result.JobID)
		if statusErr != nil {
			log.Printf("server: cowork terminal recovery failed job=%s: %v", result.JobID, statusErr)
			return
		}
		terminal = &run
		send(map[string]any{"type": "cowork_run", "job_id": run.JobID, "run_state": run.RunState, "phase": run.Phase, "event_seq": run.EventSeq, "run": run})
	}
	if !coworkTerminal(terminal.RunState) {
		log.Printf("server: cowork run %s still active after stream interruption state=%s", result.JobID, terminal.RunState)
		return
	}
	meta, _ := json.Marshal(map[string]any{"provider": "cowork", "model": model, "run_state": terminal.RunState})
	if _, err := s.store.AppendRunMessage(req.ConversationID, "assistant", full.String(), string(meta), result.JobID, coworkArtifactIDs(terminal)); err != nil {
		log.Printf("server: persist cowork run message failed job=%s: %v", result.JobID, err)
		send(map[string]any{"type": "error", "text": "persist cowork result: " + err.Error()})
		return
	}
	if terminal.Error != nil {
		send(map[string]any{"type": "error", "text": terminal.Error.Message, "code": terminal.Error.Code, "job_id": terminal.JobID})
	}
}

func (s *Server) handleCoworkChat(w http.ResponseWriter, r *http.Request, req coworkChatRequest) {
	user := s.auth.User(r)
	workflowID := strings.TrimSpace(s.cfg.Cowork.ChatWorkflowID)
	if workflowID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "features.cowork_dispatch requires cowork.chat_workflow_id (registered by fusion-cowork)"})
		return
	}
	if s.cfg.Orchestrator.Mode == "off" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "orchestration is off in settings"})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message content is required"})
		return
	}
	conv, err := s.store.Conversation(user, req.ConversationID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(conv.Model)
	}
	if model == "" {
		model = strings.TrimSpace(s.cfg.Orchestrator.BrainModel)
	}
	if model == "" {
		model = strings.TrimSpace(s.cfg.Chat.DefaultModel)
	}
	if model == "" && req.ProviderID != "" {
		if provider, ok := s.providerByID(req.ProviderID); ok {
			model = provider.DefaultModel()
		}
	}
	turn, err := s.turns.begin(req.ConversationID, user, req.TurnID, "chat", req.Content)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	defer s.turns.finish(turn)
	userMsgID, err := s.store.AppendMessage(req.ConversationID, "user", req.Content, "{}")
	if err != nil {
		serverError(w, err, http.StatusInternalServerError)
		return
	}
	ctx, cancel := s.turnContext(r.WithContext(s.coworkContext(r)))
	defer cancel()
	send, stopStream := s.turnStream(w, turn)
	defer stopStream()
	log.Printf("server: cowork chat conv=%d user=%s model=%s", req.ConversationID, user, model)
	s.runCoworkChatTurn(ctx, req, user, model, userMsgID, send)
	send(map[string]any{"type": "done"})
}
