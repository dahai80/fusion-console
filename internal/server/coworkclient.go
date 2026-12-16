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
	"os"
	"strings"
	"sync"
	"time"
)

const (
	coworkDialTimeout   = 3 * time.Second
	coworkCallTimeout   = 30 * time.Second
	defaultCoworkSocket = "/tmp/fusion-cowork.sock"
)

// coworkClient issues per-call RPCs at the cowork orchestrator. Calls are
// serialized: the daemon handles one connection at a time.
type coworkClient struct {
	mu      sync.Mutex
	cfg     interface{ CoworkSocket() string }
	baseURL string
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

// coworkSocketPath resolves the daemon socket: FUSION_COWORK_SOCKET env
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

// coworkDispatchParams follows the sealed async dispatch contract. The
// workflow id and params are supplied by the handler; trace context carries
// the correlation metadata rather than ad-hoc top-level fields.
type coworkDispatchParams struct {
	WorkflowID   string         `json:"workflow_id"`
	Params       map[string]any `json:"params"`
	TraceContext map[string]any `json:"trace_context"`
}

// coworkDispatchResult is the accepted async job envelope from the sealed
// contract. Event streaming is a separate connection, not this RPC response.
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
	return c.doHTTP(ctx, http.MethodPost, "/api/cowork/dispatch", coworkDispatchParams{
		WorkflowID: workflowID, Params: params, TraceContext: traceContext,
	}, result)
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
