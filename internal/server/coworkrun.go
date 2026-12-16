package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const coworkHTTPBodyLimit = 1 << 20

var coworkRunStates = map[string]struct{}{
	"QUEUED": {}, "RUNNING": {}, "WAITING_HUMAN_APPROVAL": {},
	"SUCCEEDED": {}, "SUCCEEDED_DEGRADED": {}, "FAILED": {},
	"CANCELLED": {}, "APPROVAL_EXPIRED": {}, "REJECTED": {},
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

func (c *coworkClient) httpClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: coworkDialTimeout}
			return dialer.DialContext(ctx, "unix", coworkSocketPath(c.cfg))
		},
	}}
}

func (c *coworkClient) newHTTPRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	if c.baseURL == "" {
		c.baseURL = "http://cowork.local"
	}
	if !strings.HasPrefix(path, "/api/cowork/") {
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
	}
	_ = json.Unmarshal(body, &payload)
	if payload.Error != nil {
		payload.Code = payload.Error.Code
		payload.Message = payload.Error.Message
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
	err := c.doHTTP(ctx, http.MethodGet, "/api/cowork/run/"+url.PathEscape(jobID), nil, &run)
	if err == nil {
		err = run.validate()
	}
	return run, err
}

func (c *coworkClient) cancelRun(ctx context.Context, jobID string) (coworkCancelResult, error) {
	var result coworkCancelResult
	if strings.TrimSpace(jobID) == "" || strings.Contains(jobID, "/") {
		return result, errors.New("invalid cowork job_id")
	}
	err := c.doHTTP(ctx, http.MethodPost, "/api/cowork/run/"+url.PathEscape(jobID)+"/cancel", map[string]any{}, &result)
	return result, err
}

func (c *coworkClient) pendingApprovals(ctx context.Context) ([]coworkApproval, error) {
	var result struct {
		Approvals []coworkApproval `json:"approvals"`
	}
	if err := c.doHTTP(ctx, http.MethodGet, "/api/cowork/approvals/pending", nil, &result); err != nil {
		return nil, err
	}
	return result.Approvals, nil
}

func (c *coworkClient) decideApproval(ctx context.Context, approvalID string, decision coworkApprovalDecision) error {
	if strings.TrimSpace(approvalID) == "" || strings.Contains(approvalID, "/") {
		return errors.New("invalid cowork approval_id")
	}
	if decision.Decision != "approve" && decision.Decision != "reject" {
		return fmt.Errorf("invalid approval decision %q", decision.Decision)
	}
	if decision.ExpectedVersion < 1 {
		return errors.New("expected_version must be positive")
	}
	req, err := c.newHTTPRequest(ctx, http.MethodPost, "/api/cowork/approvals/"+url.PathEscape(approvalID), decision)
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", fmt.Sprintf("console-%d", time.Now().UnixNano()))
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("cowork approval decision: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeCoworkHTTPError(resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, coworkHTTPBodyLimit))
	return nil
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
	client      *coworkClient
	jobID       string
	body        io.ReadCloser
	reader      *bufio.Reader
	lastEventID string
	mu          sync.Mutex
	closed      bool
}

func (c *coworkClient) openEventStream(ctx context.Context, jobID, lastEventID string) (*http.Response, error) {
	path := "/api/cowork/run/" + url.PathEscape(jobID) + "/events"
	req, err := c.newHTTPRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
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

func (s *coworkEventStream) Next() (coworkEvent, error) {
	for {
		frame, err := readSSEFrame(s.reader)
		if err != nil {
			if err == io.EOF && s.lastEventID != "" {
				return coworkEvent{}, fmt.Errorf("cowork event stream ended after event %s: %w", s.lastEventID, io.ErrUnexpectedEOF)
			}
			return coworkEvent{}, err
		}
		if frame.name == "" || len(frame.data) == 0 {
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
		event := coworkEvent{ID: frame.id, Event: frame.name}
		if err := json.Unmarshal(frame.data, &event); err != nil {
			return coworkEvent{}, fmt.Errorf("decode cowork %s event: %w", frame.name, err)
		}
		if event.Event == "" {
			event.Event = frame.name
		}
		if event.Event == "job_state" || event.Event == "snapshot" || event.RunState != "" {
			var run coworkRun
			if err := json.Unmarshal(frame.data, &run); err != nil {
				return coworkEvent{}, fmt.Errorf("decode cowork job_state: %w", err)
			}
			if err := run.validate(); err != nil {
				return coworkEvent{}, err
			}
			event.Run = &run
		}
		return s.acceptEvent(event)
	}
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

func (s *coworkEventStream) acceptEvent(event coworkEvent) (coworkEvent, error) {
	if event.EventSeq > 0 {
		expectedID := strconv.FormatInt(event.EventSeq, 10)
		if event.ID != "" && event.ID != expectedID {
			return coworkEvent{}, fmt.Errorf("cowork event id %q does not match event_seq %d", event.ID, event.EventSeq)
		}
		event.ID = expectedID
	}
	if event.ID != "" {
		s.setLastEventID(event.ID)
	}
	return event, nil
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
