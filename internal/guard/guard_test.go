package guard

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeGuardServer serves one newline-framed JSON-RPC request per conn and
// records the raw request for assertion.
type fakeGuardServer struct {
	listener net.Listener
	respond  func(req map[string]any) map[string]any
}

func startFakeGuard(t *testing.T, respond func(req map[string]any) map[string]any) *fakeGuardServer {
	t.Helper()
	// macOS sun_path is 104 bytes; t.TempDir paths overflow it.
	dir, err := os.MkdirTemp("", "fcg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "guard.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeGuardServer{listener: ln, respond: respond}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeGuardServer) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return
	}
	var req map[string]any
	if err := json.Unmarshal(line, &req); err != nil {
		return
	}
	resp := s.respond(req)
	out, _ := json.Marshal(resp)
	_, _ = conn.Write(append(out, '\n'))
}

func okResponse(req map[string]any) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      req["id"],
		"result":  map[string]any{"decision": "blocked_scope", "reason": "restricted"},
	}
}

func TestAdmitMaterialSendsGuardMethodAndParsesDecision(t *testing.T) {
	s := startFakeGuard(t, okResponse)
	c := New(s.listener.Addr().String(), "s3cret", "tenant-a")
	d, err := c.AdmitMaterial("api", "acquisition", map[string]any{"restricted": true})
	if err != nil {
		t.Fatal(err)
	}
	if d.Decision != "blocked_scope" || d.Reason != "restricted" {
		t.Fatalf("unexpected decision: %+v", d)
	}
}

func TestAdmitMaterialRequestShape(t *testing.T) {
	var got map[string]any
	s := startFakeGuard(t, func(req map[string]any) map[string]any {
		got = req
		return okResponse(req)
	})
	c := New(s.listener.Addr().String(), "s3cret", "tenant-a")
	_, err := c.AdmitMaterial("api", "acquisition", map[string]any{"model_scope": "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if got["method"] != "guard.admit.material" {
		t.Fatalf("method=%v", got["method"])
	}
	params, _ := got["params"].(map[string]any)
	if params == nil {
		t.Fatal("missing params")
	}
	if params["tenant_id"] != "tenant-a" || params["source"] != "api" || params["kind"] != "acquisition" {
		t.Fatalf("params=%v", params)
	}
	if params["secret"] != "s3cret" {
		t.Fatalf("shared secret must ride params: %v", params["secret"])
	}
	facts, _ := params["facts"].(map[string]any)
	if facts["model_scope"] != "auto" {
		t.Fatalf("facts=%v", facts)
	}
}

func TestAdmitMaterialErrorSurface(t *testing.T) {
	s := startFakeGuard(t, func(req map[string]any) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      req["id"],
			"error":   map[string]any{"code": -32012, "message": "compliance denied"},
		}
	})
	c := New(s.listener.Addr().String(), "", "tenant-a")
	if _, err := c.AdmitMaterial("api", "acquisition", map[string]any{}); err == nil {
		t.Fatal("RPC error must surface")
	}
}

func TestAdmitMaterialTransportError(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "absent.sock"), "", "tenant-a")
	if _, err := c.AdmitMaterial("api", "acquisition", map[string]any{}); err == nil {
		t.Fatal("unreachable daemon must surface")
	}
}

func TestAdmitMaterialEmptyTenantDefaultsToDefault(t *testing.T) {
	var got map[string]any
	s := startFakeGuard(t, func(req map[string]any) map[string]any {
		got = req
		return okResponse(req)
	})
	c := New(s.listener.Addr().String(), "", "")
	if _, err := c.AdmitMaterial("api", "acquisition", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	params, _ := got["params"].(map[string]any)
	// The daemon bootstraps only the "default" tenant binding (fg-ipc P0-1);
	// an unset console tenant must resolve to it, not to an empty string
	// (empty tenant_id is a wire error / cross-tenant denial on the daemon).
	if params["tenant_id"] != "default" {
		t.Fatalf("tenant_id=%v, want default", params["tenant_id"])
	}
}
