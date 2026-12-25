package harness

// Tests for the shared fusion-harness UDS client (v1.6 spec 5.4): the
// console dials the shared service socket read-only for usage.query /
// gates.query and managed tool_admit. A fake newline-delimited JSON-RPC
// server on a temp unix socket stands in for the real daemon.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// startFakeHarness serves one client connection at a time. handler returns
// the result object (or an error map); a nil result sends {"result":null}.
func startFakeHarness(t *testing.T, delay time.Duration, handler func(method string, params map[string]any) (any, *RPCError)) (string, func()) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "fhsock")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "harness.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConn(conn, t, delay, handler)
		}
	}()
	return sock, func() { ln.Close(); <-done }
}

// serveConn handles one JSON-RPC request on one connection.
func serveConn(conn net.Conn, t *testing.T, delay time.Duration, handler func(string, map[string]any) (any, *RPCError)) {
	defer conn.Close()
	var req struct {
		ID     int            `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		return
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	resp := map[string]any{"id": req.ID}
	if req.Method == "hello" {
		resp["result"] = map[string]any{"protocol_version": protocolVersion, "kernel_version": "test"}
	} else if res, rpcErr := handler(req.Method, req.Params); rpcErr != nil {
		resp["error"] = map[string]string{"code": rpcErr.Code, "message": rpcErr.Message}
	} else {
		resp["result"] = res
	}
	_ = json.NewEncoder(conn).Encode(resp)
}

func TestUsageQueryReturnsRows(t *testing.T) {
	sock, stop := startFakeHarness(t, 0, func(method string, params map[string]any) (any, *RPCError) {
		if method != "usage.query" {
			t.Errorf("method = %q", method)
		}
		if params["group_by"] != "raw" {
			t.Errorf("group_by = %v", params["group_by"])
		}
		return map[string]any{"rows": []map[string]any{
			{"ts": 1765000000, "session_id": "conv-1", "trace_id": "run-9", "source": "agent:coder",
				"model": "glm-5", "tokens_in": 100, "tokens_out": 20, "cost_usd": 0.5, "measured": true},
		}}, nil
	})
	defer stop()
	c := New(sock)
	rows, err := c.UsageQuery(context.Background(), UsageQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	r := rows[0]
	if r.Source != "agent:coder" || r.TokensIn != 100 || r.TokensOut != 20 || r.CostUSD != 0.5 || !r.Measured {
		t.Fatalf("wrong row: %+v", r)
	}
}

// The live harness emits ts as float epoch seconds (time.time()); the row
// struct keeps int64 for the aggregators, so fractional seconds must decode
// instead of failing the whole usage.query result.
func TestUsageQueryDecodesFloatTimestamp(t *testing.T) {
	sock, stop := startFakeHarness(t, 0, func(method string, params map[string]any) (any, *RPCError) {
		return map[string]any{"rows": []map[string]any{
			{"ts": 1797731182.357253, "session_id": "sess-e2e", "model": "qwen3"},
		}}, nil
	})
	defer stop()
	c := New(sock)
	rows, err := c.UsageQuery(context.Background(), UsageQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TS != 1797731182 {
		t.Fatalf("rows = %+v, want ts truncated to 1797731182", rows)
	}
}

func TestGatesQueryReturnsStates(t *testing.T) {
	sock, stop := startFakeHarness(t, 0, func(method string, params map[string]any) (any, *RPCError) {
		if method != "gates.query" {
			t.Errorf("method = %q", method)
		}
		// Wire shape of the live fusion-harness service (contract.md §51):
		// gate_id/kind/tool/status/session_id/created_at.
		return map[string]any{"gates": []map[string]any{
			{"gate_id": "g-1", "kind": "tool_approval", "tool": "bash", "status": "pending",
				"session_id": "sess-e2e", "user": "admin", "created_at": 1765000000.5},
			{"gate_id": "g-2", "kind": "tool_approval", "tool": "read_file", "status": "resolved",
				"session_id": "sess-e2e", "user": "admin", "created_at": 1765000100},
		}}, nil
	})
	defer stop()
	c := New(sock)
	gates, err := c.GatesQuery(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(gates) != 2 || gates[0].GateID != "g-1" || gates[0].Kind != "tool_approval" ||
		gates[0].Tool != "bash" || gates[0].Status != "pending" || gates[0].SessionID != "sess-e2e" ||
		gates[1].Status != "resolved" {
		t.Fatalf("wrong gates: %+v", gates)
	}
	if gates[0].CreatedAt != 1765000000 {
		t.Fatalf("created_at not truncated: %d", gates[0].CreatedAt)
	}
}

func TestToolAdmitVerdict(t *testing.T) {
	sock, stop := startFakeHarness(t, 0, func(method string, params map[string]any) (any, *RPCError) {
		if method != "tool_admit" {
			t.Errorf("method = %q", method)
		}
		return map[string]any{"allowed": false, "reason": "write outside sandbox", "blocked_by": "L2"}, nil
	})
	defer stop()
	c := New(sock)
	admit, err := c.ToolAdmit(context.Background(), "sess-1", "admin", "write_file", map[string]any{"path": "/etc/hosts"})
	if err != nil {
		t.Fatal(err)
	}
	if admit.Allowed || admit.Reason != "write outside sandbox" || admit.BlockedBy != "L2" {
		t.Fatalf("wrong admit: %+v", admit)
	}
}

func TestToolAdmitTimeoutDenies(t *testing.T) {
	sock, stop := startFakeHarness(t, 300*time.Millisecond, func(string, map[string]any) (any, *RPCError) {
		return map[string]any{"allowed": true}, nil
	})
	defer stop()
	c := New(sock)
	c.timeout = 50 * time.Millisecond
	admit, err := c.ToolAdmit(context.Background(), "sess-1", "admin", "shell", nil)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	// Fail-closed: a timed-out admission must never read as allowed.
	if admit.Allowed {
		t.Fatalf("timeout must deny, got %+v", admit)
	}
}

func TestSocketMissingFailsClosed(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "absent.sock"))
	if _, err := c.UsageQuery(context.Background(), UsageQuery{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if _, err := c.ToolAdmit(context.Background(), "s", "u", "shell", nil); err == nil {
		t.Fatal("admit must fail closed when the socket is absent")
	}
}

func TestErrorEnvelopeSurfacesTyped(t *testing.T) {
	sock, stop := startFakeHarness(t, 0, func(string, map[string]any) (any, *RPCError) {
		return nil, &RPCError{Code: "internal", Message: "usage db locked"}
	})
	defer stop()
	c := New(sock)
	_, err := c.GatesQuery(context.Background())
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "internal" {
		t.Fatalf("err = %v, want typed RPCError", err)
	}
}

func TestReportStopEvidenceMapsReasonAndParsesResult(t *testing.T) {
	var gotMethod string
	var gotParams map[string]any
	sock, cleanup := startFakeHarness(t, 0, func(method string, params map[string]any) (any, *RPCError) {
		gotMethod = method
		gotParams = params
		return map[string]any{"ok": true, "emitted": true}, nil
	})
	defer cleanup()
	c := New(sock)
	got, err := c.ReportStopEvidence(context.Background(), StopEvidenceReport{
		Reason: "cancel", Receipt: "process-group kill", Terminal: "killed", FinalCost: 0.42, SessionID: "run-7",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != "stop_evidence.report" {
		t.Fatalf("method=%s", gotMethod)
	}
	if gotParams["reason"] != "cancel_or_timeout" {
		t.Fatalf("cancel must map to harness vocabulary: %v", gotParams["reason"])
	}
	if gotParams["session_id"] != "run-7" || gotParams["receipt"] != "process-group kill" || gotParams["terminal"] != "killed" {
		t.Fatalf("params=%v", gotParams)
	}
	if !got.Emitted {
		t.Fatalf("expected emitted=true: %+v", got)
	}
}

func TestReportStopEvidenceBudgetAndTimeoutMap(t *testing.T) {
	cases := map[string]string{"timeout": "cancel_or_timeout", "budget_cap": "budget_cap"}
	for in, want := range cases {
		var gotParams map[string]any
		sock, cleanup := startFakeHarness(t, 0, func(method string, params map[string]any) (any, *RPCError) {
			gotParams = params
			return map[string]any{"ok": true, "emitted": true}, nil
		})
		_, err := New(sock).ReportStopEvidence(context.Background(), StopEvidenceReport{
			Reason: in, Receipt: "r", Terminal: "exited_error", FinalCost: 0, SessionID: "s",
		})
		cleanup()
		if err != nil {
			t.Fatal(err)
		}
		if gotParams["reason"] != want {
			t.Fatalf("reason %q mapped to %v, want %s", in, gotParams["reason"], want)
		}
	}
}

func TestReportStopEvidenceUnavailableSurfaces(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "absent.sock"))
	if _, err := c.ReportStopEvidence(context.Background(), StopEvidenceReport{
		Reason: "cancel", Receipt: "r", Terminal: "killed", FinalCost: 0, SessionID: "s",
	}); err == nil {
		t.Fatal("unreachable harness must surface")
	}
}
