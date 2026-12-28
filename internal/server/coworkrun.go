package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const coworkHTTPBodyLimit = 1 << 20

// Console-side run-state vocabulary (upstream cowork reports lowercase
// statuses; mapCoworkUpstreamState translates).
var coworkRunStates = map[string]struct{}{
	"QUEUED": {}, "RUNNING": {}, "WAITING_HUMAN_APPROVAL": {},
	"SUCCEEDED": {}, "SUCCEEDED_DEGRADED": {}, "FAILED": {},
	"CANCELLED": {}, "APPROVAL_EXPIRED": {}, "REJECTED": {},
}

// mapCoworkUpstreamState translates the cowork web-plane run status into the
// console vocabulary. Unknown statuses fail visible (invalid run_state).
func mapCoworkUpstreamState(status string) (string, error) {
	switch status {
	case "queued":
		return "QUEUED", nil
	case "running":
		return "RUNNING", nil
	case "paused":
		return "WAITING_HUMAN_APPROVAL", nil
	case "success":
		return "SUCCEEDED", nil
	case "failed":
		return "FAILED", nil
	case "cancelled":
		return "CANCELLED", nil
	default:
		return "", fmt.Errorf("cowork run invalid run_state %q", status)
	}
}

type coworkHTTPError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *coworkHTTPError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("cowork http %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("cowork http %d: %s", e.StatusCode, e.Message)
}

type coworkArtifact struct {
	ArtifactID string `json:"artifact_id"`
	Name       string `json:"name,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	Size       int64  `json:"size,omitempty"`
}

type coworkGateVerdict struct {
	Gate     string `json:"gate"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

type coworkApproval struct {
	ApprovalID string         `json:"approval_id"`
	JobID      string         `json:"job_id,omitempty"`
	Version    int64          `json:"version"`
	ToolName   string         `json:"tool_name,omitempty"`
	ToolInput  map[string]any `json:"tool_input,omitempty"`
	CreatedAt  string         `json:"created_at,omitempty"`
	// Upstream HITL extras (GET /api/permissions/pending). Version stays 0:
	// the upstream confirm endpoint is once-only, no CAS version.
	Workflow string `json:"workflow,omitempty"`
	NodeID   string `json:"node_id,omitempty"`
	Restored bool   `json:"restored,omitempty"`
}

type coworkRun struct {
	JobID            string              `json:"job_id"`
	RunState         string              `json:"run_state"`
	Phase            string              `json:"phase,omitempty"`
	Progress         float64             `json:"progress,omitempty"`
	EventSeq         int64               `json:"event_seq,omitempty"`
	AgentID          string              `json:"agent_id,omitempty"`
	SubagentID       string              `json:"subagent_id,omitempty"`
	Artifacts        []coworkArtifact    `json:"artifacts,omitempty"`
	GateVerdicts     []coworkGateVerdict `json:"gate_verdicts,omitempty"`
	PendingApprovals []coworkApproval    `json:"pending_approvals,omitempty"`
	FinalArtifactID  string              `json:"final_artifact_id,omitempty"`
	DegradationFlags []string            `json:"degradation_flags,omitempty"`
	Error            *coworkRunError     `json:"error,omitempty"`

	// steps are the upstream node summaries, in order; they feed the text
	// stream (upstream has no text-delta events). Not serialized.
	steps []coworkRunStep
}

// Steps reports how many node steps the upstream record carried.
func (r *coworkRun) Steps() int { return len(r.steps) }

// Step returns the summary of step i ("" when out of range or empty).
func (r *coworkRun) Step(i int) string {
	if i < 0 || i >= len(r.steps) {
		return ""
	}
	return r.steps[i].Summary
}

type coworkRunError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (r *coworkRun) validate() error {
	if strings.TrimSpace(r.JobID) == "" {
		return errors.New("cowork run missing job_id")
	}
	if _, ok := coworkRunStates[r.RunState]; !ok {
		return fmt.Errorf("cowork run invalid run_state %q", r.RunState)
	}
	return nil
}

type coworkCancelResult struct {
	CascadedTo []string `json:"cascaded_to"`
}

type coworkApprovalDecision struct {
	Decision        string `json:"decision"`
	Comment         string `json:"comment"`
	ExpectedVersion int64  `json:"expected_version"`
}

// coworkRunStep is one node step of an upstream run record. Summaries feed
// the console text stream (upstream has no text-delta events).
type coworkRunStep struct {
	NodeID  string `json:"node_id"`
	Name    string `json:"node_name"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// mapCoworkRecord decodes an upstream web-plane run record ({run_id, status,
// steps[], artifacts[], error} — cowork _public shape) into the console
// coworkRun envelope.
func mapCoworkRecord(data []byte) (coworkRun, error) {
	var rec struct {
		RunID     string           `json:"run_id"`
		Status    string           `json:"status"`
		Steps     []coworkRunStep  `json:"steps"`
		Artifacts []coworkArtifact `json:"artifacts"`
		Error     any              `json:"error"`
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return coworkRun{}, fmt.Errorf("decode cowork run record: %w", err)
	}
	state, err := mapCoworkUpstreamState(rec.Status)
	if err != nil {
		return coworkRun{}, err
	}
	run := coworkRun{JobID: rec.RunID, RunState: state, steps: rec.Steps}
	if len(rec.Artifacts) > 0 {
		run.Artifacts = rec.Artifacts
	}
	switch v := rec.Error.(type) {
	case string:
		if v != "" {
			run.Error = &coworkRunError{Message: v}
		}
	case map[string]any:
		msg, _ := v["message"].(string)
		code, _ := v["code"].(string)
		if msg != "" || code != "" {
			run.Error = &coworkRunError{Code: code, Message: msg}
		}
	}
	if err := run.validate(); err != nil {
		return coworkRun{}, err
	}
	return run, nil
}

func (c *coworkClient) httpClient() *http.Client {
	return &http.Client{}
}

func (c *coworkClient) newHTTPRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	if c.baseURL == "" {
		c.baseURL = coworkWebURL(c.cfg)
	}
	if !strings.HasPrefix(path, "/api/") {
		return nil, fmt.Errorf("invalid cowork path %q", path)
	}
	var reader io.Reader
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode cowork request: %w", err)
		}
		payload = encoded
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, fmt.Errorf("create cowork request: %w", err)
	}
	req.GetBody = func() (io.ReadCloser, error) {
		return signedRequestBody(payload), nil
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPost {
		req.Header.Set("Idempotency-Key", randomHex(16))
	}
	if key := coworkAPIKey(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	signer, err := newHMACRequestSigner()
	if err != nil {
		return nil, err
	}
	if err := signer.sign(req, serviceIdentityFromContext(ctx)); err != nil {
		return nil, err
	}
	return req, nil
}

func decodeCoworkHTTPError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, coworkHTTPBodyLimit))
	var payload struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Detail *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"detail"`
	}
	_ = json.Unmarshal(body, &payload)
	if payload.Error != nil {
		payload.Code = payload.Error.Code
		payload.Message = payload.Error.Message
	}
	if payload.Detail != nil && payload.Code == "" {
		payload.Code = payload.Detail.Code
		payload.Message = payload.Detail.Message
	}
	if payload.Message == "" {
		payload.Message = strings.TrimSpace(string(body))
	}
	if payload.Message == "" {
		payload.Message = resp.Status
	}
	return &coworkHTTPError{StatusCode: resp.StatusCode, Code: payload.Code, Message: payload.Message}
}

func (c *coworkClient) doHTTP(ctx context.Context, method, path string, body, result any) error {
	req, err := c.newHTTPRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("cowork %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeCoworkHTTPError(resp)
	}
	if result == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, coworkHTTPBodyLimit))
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, coworkHTTPBodyLimit))
	if err := decoder.Decode(result); err != nil {
		return fmt.Errorf("decode cowork %s response: %w", path, err)
	}
	return nil
}

func (c *coworkClient) runStatus(ctx context.Context, jobID string) (coworkRun, error) {
	var run coworkRun
	if strings.TrimSpace(jobID) == "" || strings.Contains(jobID, "/") {
		return run, errors.New("invalid cowork job_id")
	}
	req, err := c.newHTTPRequest(ctx, http.MethodGet, "/api/runs/"+url.PathEscape(jobID), nil)
	if err != nil {
		return run, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return run, fmt.Errorf("cowork GET /api/runs/%s: %w", jobID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return run, decodeCoworkHTTPError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, coworkHTTPBodyLimit))
	if err != nil {
		return run, fmt.Errorf("read cowork run record: %w", err)
	}
	return mapCoworkRecord(body)
}

func (c *coworkClient) cancelRun(ctx context.Context, jobID string) (coworkCancelResult, error) {
	var result coworkCancelResult
	if strings.TrimSpace(jobID) == "" || strings.Contains(jobID, "/") {
		return result, errors.New("invalid cowork job_id")
	}
	// Upstream returns {"status":"cancelling","run_id":...}; the console
	// envelope keeps cascaded_to empty (no cascade concept upstream).
	err := c.doHTTP(ctx, http.MethodPost, "/api/runs/"+url.PathEscape(jobID)+"/cancel", map[string]any{}, &result)
	return result, err
}

// pendingApprovalPayload is one entry of the upstream GET
// /api/permissions/pending response ({"approvals": [...]}).
type pendingApprovalPayload struct {
	ActionID    string         `json:"action_id"`
	Source      string         `json:"source"`
	ToolName    string         `json:"tool_name"`
	Params      map[string]any `json:"params"`
	Ts          float64        `json:"ts"`
	Workflow    string         `json:"workflow"`
	NodeID      string         `json:"node_id"`
	ExecutionID string         `json:"execution_id"`
	Restored    bool           `json:"restored"`
}

// pendingApprovals proxies the upstream HITL approval list. Entries include
// journal-restored items from old runs and non-factory tools (shell_exec,
// approval_gate); the caller decides what to surface.
func (c *coworkClient) pendingApprovals(ctx context.Context) ([]coworkApproval, error) {
	var payload struct {
		Approvals []pendingApprovalPayload `json:"approvals"`
	}
	if err := c.doHTTP(ctx, http.MethodGet, "/api/permissions/pending", nil, &payload); err != nil {
		return nil, err
	}
	approvals := make([]coworkApproval, 0, len(payload.Approvals))
	for _, item := range payload.Approvals {
		created := ""
		if item.Ts > 0 {
			created = time.Unix(int64(item.Ts), 0).UTC().Format(time.RFC3339)
		}
		approvals = append(approvals, coworkApproval{
			ApprovalID: item.ActionID,
			JobID:      item.ExecutionID,
			ToolName:   item.ToolName,
			ToolInput:  item.Params,
			CreatedAt:  created,
			Workflow:   item.Workflow,
			NodeID:     item.NodeID,
			Restored:   item.Restored,
		})
	}
	return approvals, nil
}

// decideApproval proxies the upstream once-only HITL confirm. Only
// "approve" maps to approved=true; everything else is a deny. Mutations
// fail visible — upstream errors carry the daemon message.
func (c *coworkClient) decideApproval(ctx context.Context, approvalID string, decision coworkApprovalDecision) error {
	if strings.TrimSpace(approvalID) == "" || strings.Contains(approvalID, "/") {
		return errors.New("invalid cowork approval_id")
	}
	body := map[string]any{
		"approved": decision.Decision == "approve",
		"comments": decision.Comment,
	}
	return c.doHTTP(ctx, http.MethodPost, "/api/permissions/pending/"+url.PathEscape(approvalID)+"/confirm", body, nil)
}

type coworkEvent struct {
	ID         string     `json:"id,omitempty"`
	Event      string     `json:"event"`
	JobID      string     `json:"job_id"`
	RunState   string     `json:"run_state,omitempty"`
	EventSeq   int64      `json:"event_seq,omitempty"`
	AgentID    string     `json:"agent_id,omitempty"`
	SubagentID string     `json:"subagent_id,omitempty"`
	Text       string     `json:"text,omitempty"`
	Run        *coworkRun `json:"run,omitempty"`
}

type coworkEventStream struct {
	client *coworkClient
	jobID  string
	body   io.ReadCloser
	reader *bufio.Reader
	// textEmitted counts step summaries already streamed as text events;
	// pendingRun holds the state event owed after the next text flush.
	textEmitted int
	pendingRun  *coworkRun
	lastEventID string
	mu          sync.Mutex
	closed      bool
}

func (c *coworkClient) openEventStream(ctx context.Context, jobID, lastEventID string) (*http.Response, error) {
	// Upstream ignores Last-Event-ID and always opens with a fresh snapshot,
	// so reconnects self-heal without a replay cursor.
	path := "/api/runs/" + url.PathEscape(jobID) + "/events"
	req, err := c.newHTTPRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("cowork event stream: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, decodeCoworkHTTPError(resp)
	}
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		resp.Body.Close()
		return nil, fmt.Errorf("cowork event stream content type %q", resp.Header.Get("Content-Type"))
	}
	return resp, nil
}

func (c *coworkClient) streamRunEvents(ctx context.Context, jobID, lastEventID string) (*coworkEventStream, error) {
	if strings.TrimSpace(jobID) == "" || strings.Contains(jobID, "/") {
		return nil, errors.New("invalid cowork job_id")
	}
	resp, err := c.openEventStream(ctx, jobID, lastEventID)
	if err != nil {
		var httpErr *coworkHTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusConflict && lastEventID != "" {
			run, snapshotErr := c.runStatus(ctx, jobID)
			if snapshotErr != nil {
				return nil, fmt.Errorf("cowork replay lost: %w; snapshot: %v", err, snapshotErr)
			}
			return newCoworkSnapshotStream(jobID, lastEventID, run), nil
		}
		return nil, err
	}
	return &coworkEventStream{
		client: c, jobID: jobID, body: resp.Body,
		reader: bufio.NewReader(resp.Body), lastEventID: lastEventID,
	}, nil
}

func newCoworkSnapshotStream(jobID, lastEventID string, run coworkRun) *coworkEventStream {
	stream := &coworkEventStream{
		jobID: jobID, body: io.NopCloser(strings.NewReader("")), lastEventID: lastEventID,
	}
	event := stream.snapshotEvent(run)
	body, _ := json.Marshal(event)
	stream.reader = bufio.NewReader(strings.NewReader("event: snapshot\ndata: " + string(body) + "\n\n"))
	stream.lastEventID = lastEventID
	return stream
}

func (s *coworkEventStream) LastEventID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastEventID
}

func (s *coworkEventStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.body != nil {
		return s.body.Close()
	}
	return nil
}

// Next returns the next console event. Upstream SSE frames carry
// {event, run: record}; step summaries surface as text events before the
// run-state event of the same frame.
func (s *coworkEventStream) Next() (coworkEvent, error) {
	if s.pendingRun != nil {
		run := *s.pendingRun
		s.pendingRun = nil
		return s.stateEvent(run), nil
	}
	for {
		frame, err := readSSEFrame(s.reader)
		if err != nil {
			if err == io.EOF && s.lastEventID != "" {
				return coworkEvent{}, fmt.Errorf("cowork event stream ended after event %s: %w", s.lastEventID, io.ErrUnexpectedEOF)
			}
			return coworkEvent{}, err
		}
		if frame.name == "" || frame.name == "ping" || len(frame.data) == 0 {
			continue
		}
		if frame.name == "replay_lost" {
			if s.lastEventID == "" {
				return coworkEvent{}, errors.New("cowork replay lost without Last-Event-ID")
			}
			run, err := s.client.runStatus(context.Background(), s.jobID)
			if err != nil {
				return coworkEvent{}, fmt.Errorf("cowork replay recovery: %w", err)
			}
			return s.snapshotEvent(run), nil
		}
		var payload struct {
			Event string          `json:"event"`
			Run   json.RawMessage `json:"run"`
		}
		if err := json.Unmarshal(frame.data, &payload); err != nil {
			return coworkEvent{}, fmt.Errorf("decode cowork %s event: %w", frame.name, err)
		}
		if len(payload.Run) == 0 {
			continue
		}
		run, err := mapCoworkRecord(payload.Run)
		if err != nil {
			return coworkEvent{}, err
		}
		if text, ok := s.nextStepText(run); ok {
			s.pendingRun = &run
			return coworkEvent{Event: "text_delta", JobID: run.JobID, Text: text}, nil
		}
		return s.stateEvent(run), nil
	}
}

// nextStepText returns the next unseen step summary, if any.
func (s *coworkEventStream) nextStepText(run coworkRun) (string, bool) {
	for i := s.textEmitted; i < run.Steps(); i++ {
		step := run.Step(i)
		if step != "" {
			s.textEmitted = i + 1
			return step, true
		}
		s.textEmitted = i + 1
	}
	return "", false
}

func (s *coworkEventStream) stateEvent(run coworkRun) coworkEvent {
	event := coworkEvent{
		Event: "job_state", JobID: run.JobID, RunState: run.RunState, Run: &run,
	}
	if run.EventSeq > 0 {
		event.ID = strconv.FormatInt(run.EventSeq, 10)
		event.EventSeq = run.EventSeq
	}
	s.setLastEventID(event.ID)
	return event
}

func (s *coworkEventStream) snapshotEvent(run coworkRun) coworkEvent {
	event := coworkEvent{
		Event: "snapshot", JobID: s.jobID, RunState: run.RunState,
		EventSeq: run.EventSeq, Run: &run,
	}
	if run.EventSeq > 0 {
		event.ID = strconv.FormatInt(run.EventSeq, 10)
	}
	s.setLastEventID(event.ID)
	return event
}

func (s *coworkEventStream) setLastEventID(id string) {
	s.mu.Lock()
	s.lastEventID = id
	s.mu.Unlock()
}

type coworkSSEFrame struct {
	id   string
	name string
	data []byte
}

func readSSEFrame(reader *bufio.Reader) (coworkSSEFrame, error) {
	var frame coworkSSEFrame
	var data []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return coworkSSEFrame{}, err
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line == "" {
			if len(data) == 0 {
				frame.name = ""
				data = nil
				continue
			}
			if frame.name == "" {
				frame.name = "message"
			}
			frame.data = []byte(strings.Join(data, "\n"))
			return frame, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if found {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			frame.name = value
		case "data":
			data = append(data, value)
		case "id":
			frame.id = value
		}
	}
}
