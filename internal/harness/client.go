// Package harness is the console-side client for the shared fusion-harness
// service (v1.6 spec 5.4): newline-delimited JSON-RPC 2.0 over a unix domain
// socket. The console spawns no sidecar — the shared service owns the harness
// kernel and the authoritative usage ledger. Read-only usage.query /
// gates.query back the dashboard; tool_admit is the managed tool admission
// check (fail-closed: timeout, transport error, or an explicit deny all read
// as a denial). Socket absence is ErrUnavailable so read paths can degrade to
// an offline envelope while admission paths still deny.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// protocolVersion pins the harness JSON-RPC protocol version the console
// understands. There is no hello handshake: the read-only queries carry no
// state, and a foreign server simply fails the call (fail-closed).
const protocolVersion = 1

// ErrUnavailable means the shared harness service socket is missing or
// refused the connection. Callers decide: read paths degrade to an offline
// envelope, admission paths treat it as a denial.
var ErrUnavailable = errors.New("harness service unavailable")

// RPCError is a typed error object returned by the harness service.
type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("harness rpc %s: %s", e.Code, e.Message)
}

// UsageRow is one raw usage record from usage.query (provisional contract —
// fusion-harness does not implement usage.query yet; the shape is what the
// console aggregates in internal/server/usageview.go).
type UsageRow struct {
	TS        int64   `json:"ts"`
	SessionID string  `json:"session_id"`
	TraceID   string  `json:"trace_id"`
	Source    string  `json:"source"`
	Model     string  `json:"model"`
	TokensIn  int64   `json:"tokens_in"`
	TokensOut int64   `json:"tokens_out"`
	CostUSD   float64 `json:"cost_usd"`
	Measured  bool    `json:"measured"`
}

// UnmarshalJSON accepts ts as either int64 epoch seconds or the float epoch
// seconds the live harness service emits (time.time()); fractional seconds
// are truncated, which is below the daily-aggregation resolution.
func (r *UsageRow) UnmarshalJSON(b []byte) error {
	type alias UsageRow
	raw := struct {
		TS json.Number `json:"ts"`
		*alias
	}{alias: (*alias)(r)}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw.TS != "" {
		ts, err := raw.TS.Float64()
		if err != nil {
			return fmt.Errorf("harness: ts %q is not a number: %w", raw.TS, err)
		}
		r.TS = int64(ts)
	}
	return nil
}

// GateState is one guard gate snapshot from gates.query (provisional).
// GateState is one gate snapshot from gates.query, matching the live
// fusion-harness service wire shape (contract.md §51). CreatedAt truncates
// float epoch seconds, same as UsageRow.TS.
type GateState struct {
	GateID    string `json:"gate_id"`
	Kind      string `json:"kind"`
	Tool      string `json:"tool"`
	Status    string `json:"status"`
	SessionID string `json:"session_id"`
	User      string `json:"user"`
	CreatedAt int64  `json:"created_at"`
}

func (g *GateState) UnmarshalJSON(b []byte) error {
	type alias GateState
	raw := struct {
		CreatedAt json.Number `json:"created_at"`
		*alias
	}{alias: (*alias)(g)}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw.CreatedAt != "" {
		ts, err := raw.CreatedAt.Float64()
		if err != nil {
			return fmt.Errorf("harness: created_at %q is not a number: %w", raw.CreatedAt, err)
		}
		g.CreatedAt = int64(ts)
	}
	return nil
}

// UsageQuery bounds a usage.query read. Zero fields mean unbounded; the
// console passes a rolling window and the local timezone offset so day
// bucketing matches the browser.
type UsageQuery struct {
	Since       int64 `json:"since"`
	Until       int64 `json:"until"`
	TzOffsetMin int   `json:"tz_offset_min"`
}

// Admit is the managed tool_admit verdict. Allowed=false always carries a
// reason; BlockedBy names the gate layer (L0/L1/L2) that denied.
type Admit struct {
	Allowed       bool   `json:"allowed"`
	Reason        string `json:"reason"`
	BlockedBy     string `json:"blocked_by"`
	NeedsApproval bool   `json:"needs_approval"`
	ApprovalID    string `json:"approval_id"`
}

// Client dials the shared harness service per call. Chat guards no longer
// route through the console (they belong to fusion-gateway in v1.6), so
// traffic is occasional dashboard reads and admission checks: a fresh
// connection per request keeps the client stateless and respawn-free.
type Client struct {
	socket  string
	timeout time.Duration
	// Hook tuning (tests + the tooladmit subcommand): pollInterval spaces
	// pending-approval retries; deadline caps the whole hook wait (0 = no
	// hook-level cap, the caller's context rules).
	PollInterval time.Duration
	Deadline     time.Duration
}

// New returns a client for the socket path ("" resolves the spec default:
// FUSION_HARNESS_SOCKET env, then $FUSION_HOME/run/harness.sock). It does
// not touch the socket — liveness is checked per call.
func New(socket string) *Client {
	if socket == "" {
		socket = ResolveSocket()
	}
	return &Client{socket: socket, timeout: 2 * time.Second, PollInterval: 2 * time.Second}
}

// Socket reports the configured socket path (test/diagnostics seam).
func (c *Client) Socket() string { return c.socket }

// ResolveSocket picks the harness service socket: FUSION_HARNESS_SOCKET
// env, then FUSION_HOME/run/harness.sock, then ~/.fusion/run/harness.sock
// (v1.6 spec line 14 default).
func ResolveSocket() string {
	if p := strings.TrimSpace(os.Getenv("FUSION_HARNESS_SOCKET")); p != "" {
		return p
	}
	home := os.Getenv("FUSION_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			log.Printf("harness: cannot resolve home dir — %v", err)
			return ""
		}
		home = h
	}
	return filepath.Join(home, ".fusion", "run", "harness.sock")
}

// call performs one JSON-RPC request over a fresh unix connection.
func (c *Client) call(ctx context.Context, method string, params, out any) error {
	if c.socket == "" {
		return fmt.Errorf("%w: no socket configured", ErrUnavailable)
	}
	dialer := net.Dialer{Timeout: c.timeout}
	conn, err := dialer.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return fmt.Errorf("%w: dial %s: %v", ErrUnavailable, c.socket, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(c.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return fmt.Errorf("%w: encode %s: %v", ErrUnavailable, method, err)
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Err    *RPCError       `json:"error"`
	}
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return fmt.Errorf("%w: decode %s: %v", ErrUnavailable, method, err)
	}
	if resp.Err != nil {
		return resp.Err
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("harness: decode %s result: %v", method, err)
		}
	}
	return nil
}

// UsageQuery reads raw usage rows from the shared harness ledger.
func (c *Client) UsageQuery(ctx context.Context, q UsageQuery) ([]UsageRow, error) {
	var res struct {
		Rows []UsageRow `json:"rows"`
	}
	params := map[string]any{
		"since":         q.Since,
		"until":         q.Until,
		"tz_offset_min": q.TzOffsetMin,
		"group_by":      "raw",
	}
	if err := c.call(ctx, "usage.query", params, &res); err != nil {
		return nil, err
	}
	log.Printf("harness: usage.query returned %d rows socket=%s", len(res.Rows), c.socket)
	return res.Rows, nil
}

// GatesQuery reads the current gate snapshots.
func (c *Client) GatesQuery(ctx context.Context) ([]GateState, error) {
	var res struct {
		Gates []GateState `json:"gates"`
	}
	if err := c.call(ctx, "gates.query", map[string]any{}, &res); err != nil {
		return nil, err
	}
	return res.Gates, nil
}

// ToolAdmit asks the harness to admit a managed tool dispatch. Any failure
// (timeout, transport, rpc error) reads as a denial — fail-closed.
func (c *Client) ToolAdmit(ctx context.Context, sessionID, user, tool string, args map[string]any) (Admit, error) {
	params := map[string]any{"session_id": sessionID, "user": user, "tool": tool, "args": args}
	var admit Admit
	if err := c.call(ctx, "tool_admit", params, &admit); err != nil {
		log.Printf("harness: tool_admit denied (fail-closed) tool=%s session=%s err=%v", tool, sessionID, err)
		return Admit{Allowed: false, Reason: "harness unavailable: " + err.Error(), BlockedBy: "transport"}, err
	}
	if !admit.Allowed && admit.Reason == "" {
		admit.Reason = "denied by harness policy"
	}
	return admit, nil
}

// StopEvidenceReport is the contract-03 ST-04 four-item record the console
// forwards to the harness authority (fusion-harness#474, #477; settlement
// P3). Reason uses the console vocabulary ("cancel" | "timeout" |
// "budget_cap"); ReportStopEvidence maps it onto the harness vocabulary.
type StopEvidenceReport struct {
	Reason      string
	Receipt     string
	Terminal    string
	FinalCost   float64
	SessionID   string
	RequestedAt time.Time
}

// mapStopReason translates the console stop vocabulary onto the harness
// contract reasons (cancel_or_timeout | budget_cap | natural).
func mapStopReason(reason string) string {
	switch reason {
	case "budget_cap":
		return "budget_cap"
	default:
		// "cancel" and "timeout" are both forced stops under the harness
		// cancel_or_timeout reason.
		return "cancel_or_timeout"
	}
}

// ReportStopEvidence forwards one stop record to the harness daemon
// (stop_evidence.report). The harness validates and journals it; the
// returned Emitted flag is false for natural completion (nothing journaled).
func (c *Client) ReportStopEvidence(ctx context.Context, r StopEvidenceReport) (struct {
	OK      bool `json:"ok"`
	Emitted bool `json:"emitted"`
}, error,
) {
	var res struct {
		OK      bool `json:"ok"`
		Emitted bool `json:"emitted"`
	}
	params := map[string]any{
		"reason":     mapStopReason(r.Reason),
		"receipt":    r.Receipt,
		"terminal":   r.Terminal,
		"final_cost": r.FinalCost,
		"session_id": r.SessionID,
	}
	if !r.RequestedAt.IsZero() {
		params["requested_at"] = r.RequestedAt.Format(time.RFC3339)
	}
	if err := c.call(ctx, "stop_evidence.report", params, &res); err != nil {
		return res, err
	}
	return res, nil
}
