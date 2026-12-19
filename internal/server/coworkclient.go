// Cowork dispatch client: per-call UDS JSON-RPC 2.0 proxy to the local
// fusion-cowork orchestrator (newline-delimited framing). Connection shape
// mirrors pipelineclient.go (Pattern A): stateless dial-read-close per call.
// cowork uses the standard numeric JSON-RPC error codes (unlike the harness
// sidecar's string taxonomy), so coworkRPCError decodes code as int.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

const (
	coworkDialTimeout   = 3 * time.Second
	coworkCallTimeout   = 30 * time.Second
	defaultCoworkSocket = "/tmp/fusion-cowork.sock"
)

// coworkClient issues per-call RPCs at the cowork orchestrator (desk UDS
// JSON-RPC) and HTTP calls at its web plane (REST dispatch/runs/SSE).
type coworkClient struct {
	mu  sync.Mutex
	cfg interface {
		CoworkSocket() string
		CoworkWebURL() string
	}
	baseURL string
}

// coworkWebURL resolves the web-plane base URL: FUSION_COWORK_WEB_URL env
// first, then config, then the port-registry default.
func coworkWebURL(cfg interface{ CoworkWebURL() string }) string {
	if u := strings.TrimSpace(os.Getenv("FUSION_COWORK_WEB_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	if cfg != nil {
		if u := strings.TrimSpace(cfg.CoworkWebURL()); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	return config.DefaultCoworkWebURL
}

// coworkAPIKey resolves the cowork web-plane API key. The upstream daemon
// rejects every /api and /v1 request when it runs with
// FUSION_COWORK_WEB_API_KEY set, so the console carries the same credential:
// env override first (same variable name as upstream), then the OS keychain
// under id "cowork-web-key". An explicitly set empty env disables auth;
// otherwise a missing env falls back to the keychain.
func coworkAPIKey() string {
	if value, present := os.LookupEnv("FUSION_COWORK_WEB_API_KEY"); present {
		return strings.TrimSpace(value)
	}
	if k, err := config.GetAPIKey("cowork-web-key"); err == nil {
		return strings.TrimSpace(k)
	}
	return ""
}

// coworkRPCError is a cowork JSON-RPC error response. Code carries the
// numeric error.code from the wire; method is filled by call() for the
// Error() line.
type coworkRPCError struct {
	Code    int
	Message string
	method  string
}

func (e *coworkRPCError) Error() string {
	return fmt.Sprintf("cowork rpc %s: code %d: %s", e.method, e.Code, e.Message)
}

// coworkSocketPath resolves the desk RPC socket: FUSION_COWORK_SOCKET env
// first, then the config value, then the daemon's default layout.
func coworkSocketPath(cfg interface{ CoworkSocket() string }) string {
	if p := strings.TrimSpace(os.Getenv("FUSION_COWORK_SOCKET")); p != "" {
		return expandSocketPath(p)
	}
	if cfg != nil {
		if s := strings.TrimSpace(cfg.CoworkSocket()); s != "" {
			return expandSocketPath(s)
		}
	}
	return defaultCoworkSocket
}

// call performs one newline-delimited JSON-RPC 2.0 round trip.
func (c *coworkClient) call(method string, params any, result any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := coworkSocketPath(c.cfg)
	conn, err := net.DialTimeout("unix", path, coworkDialTimeout)
	if err != nil {
		return fmt.Errorf("dial cowork %s: %w", path, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(coworkCallTimeout))
	if params == nil {
		params = map[string]any{}
	}
	req, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": time.Now().UnixNano(), "method": method, "params": params,
	})
	if err != nil {
		return fmt.Errorf("encode %s: %w", method, err)
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return fmt.Errorf("write %s: %w", method, err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("read %s: %w", method, err)
	}
	var resp struct {
		ID     any             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return fmt.Errorf("decode %s: %w", method, err)
	}
	if resp.Error != nil {
		return &coworkRPCError{Code: resp.Error.Code, Message: resp.Error.Message, method: method}
	}
	if result != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, result); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

// coworkDispatchParams is the upstream POST /api/dispatch body (issue #827:
// registry workflow_id + params + trace_context, bounded to 8KB upstream).
type coworkDispatchParams struct {
	WorkflowID   string         `json:"workflow_id"`
	Params       map[string]any `json:"params"`
	TraceContext map[string]any `json:"trace_context"`
}

// coworkDispatchResult is the console dispatch envelope, mapped from the
// upstream run record ({run_id, status, events_url, ...}).
type coworkDispatchResult struct {
	JobID     string `json:"job_id"`
	RunState  string `json:"run_state"`
	EventsURL string `json:"events_url"`
	StatusURL string `json:"status_url"`
	CancelURL string `json:"cancel_url"`
	CreatedAt string `json:"created_at"`
}

// dispatch submits one async workflow to cowork.
func (c *coworkClient) dispatch(workflowID string, params, traceContext map[string]any) (coworkDispatchResult, error) {
	var res coworkDispatchResult
	err := c.dispatchContext(context.Background(), workflowID, params, traceContext, &res)
	return res, err
}

func (c *coworkClient) dispatchContext(ctx context.Context, workflowID string, params, traceContext map[string]any, result *coworkDispatchResult) error {
	if strings.TrimSpace(workflowID) == "" {
		return fmt.Errorf("cowork workflow_id is required")
	}
	var record struct {
		RunID     string `json:"run_id"`
		Status    string `json:"status"`
		EventsURL string `json:"events_url"`
		CreatedAt string `json:"created_at"`
	}
	if err := c.doHTTP(ctx, http.MethodPost, "/api/dispatch", coworkDispatchParams{
		WorkflowID: workflowID, Params: params, TraceContext: traceContext,
	}, &record); err != nil {
		return err
	}
	state, err := mapCoworkUpstreamState(record.Status)
	if err != nil {
		return err
	}
	if record.RunID == "" {
		return fmt.Errorf("cowork dispatch response missing run_id")
	}
	*result = coworkDispatchResult{
		JobID:     record.RunID,
		RunState:  state,
		EventsURL: record.EventsURL,
		StatusURL: "/api/runs/" + url.PathEscape(record.RunID),
		CancelURL: "/api/runs/" + url.PathEscape(record.RunID) + "/cancel",
		CreatedAt: record.CreatedAt,
	}
	return nil
}

// coworkStatusResult is the wire shape for cowork.status reply.
type coworkStatusResult struct {
	Running bool   `json:"running"`
	Version string `json:"version"`
}

// status probes whether the cowork daemon is reachable.
func (c *coworkClient) status() (coworkStatusResult, error) {
	var res coworkStatusResult
	err := c.call("cowork.status", nil, &res)
	return res, err
}
