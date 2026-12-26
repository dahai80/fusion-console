// Package guard is the console's client for the fusion-guard daemon
// (dahai80/fusion-guard): newline-framed JSON-RPC 2.0 over UDS, shared
// secret riding params["secret"] (guard §12.1). The material-scope
// admission authority lives there (issue #62, settlement P2) — the
// console keeps no local duplicate of the decision logic.
package guard

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

// DefaultSocket matches the guard daemon default (fg-ipc DEFAULT_SOCK).
const DefaultSocket = "/tmp/fusion-guard.sock"

// AdmitDecision mirrors guard.admit.material's result: decision
// "admit" or "blocked_scope" with a canonical reason (restricted /
// no_llm / local_only / unknown_scope).
type AdmitDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// Client holds a plain dial-per-call UDS connection (the console calls
// the gate rarely — per acquisition lead — so connection reuse buys
// nothing; guard reconnects are cheap).
type Client struct {
	socket string
	secret string
	tenant string
}

func New(socket, secret, tenant string) *Client {
	if socket == "" {
		socket = DefaultSocket
	}
	if tenant == "" {
		// The guard daemon bootstraps only the "default" tenant binding
		// (fg-ipc P0-1); an unset console tenant must resolve to it —
		// an empty tenant_id reads as a cross-tenant denial on the wire.
		tenant = "default"
	}
	return &Client{socket: socket, secret: secret, tenant: tenant}
}

// AdmitMaterial asks the guard daemon for the contract-01 admission
// decision. Transport or RPC errors surface to the caller — admission
// consumers must fail closed on error, never treat it as admit.
func (c *Client) AdmitMaterial(source, kind string, facts map[string]any) (AdmitDecision, error) {
	params := map[string]any{
		"tenant_id": c.tenant,
		"source":    source,
		"facts":     facts,
	}
	if kind != "" {
		params["kind"] = kind
	}
	if c.secret != "" {
		params["secret"] = c.secret
	}
	result, err := c.call("guard.admit.material", params)
	if err != nil {
		return AdmitDecision{}, err
	}
	var d AdmitDecision
	if err := json.Unmarshal(result, &d); err != nil {
		return AdmitDecision{}, fmt.Errorf("guard admit result decode: %w", err)
	}
	return d, nil
}

func (c *Client) call(method string, params map[string]any) (json.RawMessage, error) {
	conn, err := net.DialTimeout("unix", c.socket, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("guard daemon connect %s: %w", c.socket, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	}
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, fmt.Errorf("guard daemon write: %w", err)
	}
	respLine, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("guard daemon read: %w", err)
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return nil, fmt.Errorf("guard daemon response decode: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("guard daemon error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	return resp.Result, nil
}
