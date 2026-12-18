package server

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

// fakeStudio serves newline-delimited JSON-RPC over a UDS socket, mirroring
// the agent-studio daemon wire format (auth.login + one echo method).
func fakeStudio(t *testing.T, requireAuth bool) string {
	t.Helper()
	dir, _ := os.MkdirTemp("", "fc-studio-*")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "studio.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				sc.Buffer(make([]byte, 64*1024), 1024*1024)
				for sc.Scan() {
					var req struct {
						ID     int64          `json:"id"`
						Method string         `json:"method"`
						Params map[string]any `json:"params"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						continue
					}
					if req.Method == "auth.login" {
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"jwt": "jwt-test"},
						})
						continue
					}
					authObj, _ := req.Params["_auth"].(map[string]any)
					jwtStr, _ := authObj["jwt"].(string)
					if requireAuth && jwtStr != "jwt-test" {
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "error": map[string]any{"code": 401, "message": "no _auth"},
						})
						continue
					}
					_ = json.NewEncoder(c).Encode(map[string]any{
						"id": req.ID, "result": map[string]any{"ok": true, "method": req.Method},
					})
				}
			}(conn)
		}
	}()
	return sock
}

// TestTeamEnsureJWTFallsBackToLoopbackOnRejectedKeychainKey verifies the
// isolated-daemon failure mode: the keychain holds a key the daemon does not
// know (fresh install, different FUSION_AGENT_STUDIO_HOME). auth.login must
// not be the last word — the client re-bootstraps via apikey.loopback_create
// and re-logs in instead of surfacing the 401.
func TestTeamEnsureJWTFallsBackToLoopbackOnRejectedKeychainKey(t *testing.T) {
	dir, _ := os.MkdirTemp("", "fc-studio-auth-*")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "studio.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var minted atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					var req struct {
						ID     int64          `json:"id"`
						Method string         `json:"method"`
						Params map[string]any `json:"params"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						continue
					}
					switch req.Method {
					case "apikey.loopback_create":
						minted.Add(1)
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"key_id": "k1", "key_secret": "fk-loopback-secret"},
						})
					case "auth.login":
						if req.Params["apikey"] != "fk-loopback-secret" {
							_ = json.NewEncoder(c).Encode(map[string]any{
								"id": req.ID, "error": map[string]any{"code": 401, "message": "invalid apikey: key_not_found"},
							})
							continue
						}
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"jwt": "jwt-loopback"},
						})
					default:
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"ok": true},
						})
					}
				}
			}(conn)
		}
	}()

	t.Setenv("FUSION_STUDIO_SOCKET", sock)
	// Keychain source: the env path of config.GetAPIKey supplies a stale key.
	t.Setenv("FUSION_CONSOLE_APIKEY_TEST_STUDIO_KEY", "fk-stale-keychain-key")
	cfg := &config.Config{
		Server:      config.ServerConfig{DataDir: t.TempDir()},
		AgentStudio: config.AgentStudioConfig{APIKeyID: "test-studio-key", Team: "default"},
	}
	s := New(cfg, t.TempDir(), nil)
	res, err := s.teamCall("teams.list", map[string]any{})
	if err != nil {
		t.Fatalf("teamCall with rejected keychain key: %v", err)
	}
	if res["ok"] != true {
		t.Fatalf("unexpected res: %v", res)
	}
	if minted.Load() != 1 {
		t.Fatalf("loopback_create calls = %d, want 1 (fallback bootstrap)", minted.Load())
	}
}

// TestTeamRPCUDSRoundTrip verifies the UDS wire format: newline-delimited
// JSON-RPC, _auth injection, result decoding.
func TestTeamRPCUDSRoundTrip(t *testing.T) {
	sock := fakeStudio(t, true)
	res, err := teamRPC(sock, "jwt-test", "task.list", nil)
	if err != nil {
		t.Fatalf("teamRPC: %v", err)
	}
	if res["method"] != "task.list" {
		t.Errorf("unexpected result: %v", res)
	}
}

// TestTeamRPCErrorSurface verifies RPC errors come back as errors, not nil.
func TestTeamRPCErrorSurface(t *testing.T) {
	sock := fakeStudio(t, true)
	if _, err := teamRPC(sock, "wrong-jwt", "task.list", nil); err == nil {
		t.Fatal("expected error for rpc failure, got nil")
	}
}

// TestTeamRPCDialFailure verifies a missing socket is a visible error.
func TestTeamRPCDialFailure(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "missing.sock")
	if _, err := teamRPC(sock, "", "task.list", nil); err == nil {
		t.Fatal("expected dial error, got nil")
	}
}

// TestTeamCallBootstrapsLoopbackKeyAndRefreshesExpiredJWT verifies two real
// failure modes: (1) a fresh console without an agent-studio API key mints one
// via apikey.loopback_create over UDS, and (2) when the daemon rejects a stale
// JWT with 401, teamCall transparently re-logs in and retries once.
func TestTeamCallBootstrapsLoopbackKeyAndRefreshesExpiredJWT(t *testing.T) {
	dir, _ := os.MkdirTemp("", "fc-studio-auth-*")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "studio.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var logins atomic.Int32
	var minted atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					var req struct {
						ID     int64          `json:"id"`
						Method string         `json:"method"`
						Params map[string]any `json:"params"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						continue
					}
					switch req.Method {
					case "apikey.loopback_create":
						minted.Add(1)
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"key_id": "k1", "key_secret": "fk-loopback-secret"},
						})
					case "auth.login":
						if req.Params["apikey"] != "fk-loopback-secret" {
							_ = json.NewEncoder(c).Encode(map[string]any{
								"id": req.ID, "error": map[string]any{"code": 401, "message": "bad apikey"},
							})
							continue
						}
						n := logins.Add(1)
						tok := "jwt-v1"
						if n >= 2 {
							tok = "jwt-v2"
						}
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"jwt": tok},
						})
					default:
						authObj, _ := req.Params["_auth"].(map[string]any)
						jwtStr, _ := authObj["jwt"].(string)
						if jwtStr != "jwt-v2" {
							_ = json.NewEncoder(c).Encode(map[string]any{
								"id": req.ID, "error": map[string]any{"code": 401, "message": "jwt expired"},
							})
							continue
						}
						_ = json.NewEncoder(c).Encode(map[string]any{
							"id": req.ID, "result": map[string]any{"ok": true, "method": req.Method},
						})
					}
				}
			}(conn)
		}
	}()

	origStore := storeStudioAPIKey
	var storedID, storedSecret string
	storeStudioAPIKey = func(keyID, secret string) error {
		storedID, storedSecret = keyID, secret
		return nil
	}
	t.Cleanup(func() { storeStudioAPIKey = origStore })

	t.Setenv("FUSION_STUDIO_SOCKET", sock)
	cfg := &config.Config{
		Server:      config.ServerConfig{DataDir: t.TempDir()},
		AgentStudio: config.AgentStudioConfig{APIKeyID: "nonexistent-test-studio-key-bt1209", Team: "default"},
	}
	s := New(cfg, t.TempDir(), nil)
	res, err := s.teamCall("teams.list", map[string]any{})
	if err != nil {
		t.Fatalf("teamCall failed: %v", err)
	}
	if res["ok"] != true {
		t.Fatalf("unexpected res: %v", res)
	}
	if minted.Load() != 1 {
		t.Fatalf("loopback_create calls = %d, want 1", minted.Load())
	}
	if logins.Load() != 2 {
		t.Fatalf("auth.login calls = %d, want 2 (initial + 401 refresh)", logins.Load())
	}
	if storedID != "nonexistent-test-studio-key-bt1209" || storedSecret != "fk-loopback-secret" {
		t.Fatalf("stored key = (%q, %q)", storedID, storedSecret)
	}
}
