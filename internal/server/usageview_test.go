package server

// v1.6 spec 5.4: the cost dashboard reads the shared fusion-harness ledger
// over UDS usage.query — the console keeps no private cost store. Reads
// degrade to an offline envelope (HTTP 200, source "offline") when the
// shared service is down; they are reads, not mutations.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/harness"
)

// startFakeUsageSrv serves usage.query rows on a short temp unix socket.
func startFakeUsageSrv(t *testing.T, rows []harness.UsageRow) (string, func()) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "usageview")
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
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(conn).Decode(&req); err != nil {
			return
		}
		var resp map[string]any
		if req.Method == "usage.query" {
			resp = map[string]any{"id": req.ID, "result": map[string]any{"rows": rows}}
		} else {
			resp = map[string]any{"id": req.ID, "error": map[string]string{"code": "internal", "message": "unexpected method " + req.Method}}
		}
		_ = json.NewEncoder(conn).Encode(resp)
	}()
	return sock, func() { ln.Close(); <-done }
}

func usageTestRows(now time.Time) []harness.UsageRow {
	day := now.Add(-24 * time.Hour).Unix()
	return []harness.UsageRow{
		{TS: day, SessionID: "c1", Source: "chat:gateway", Model: "glm-5", TokensIn: 100, TokensOut: 10, CostUSD: 0.25, Measured: true},
		{TS: day, SessionID: "c2", Source: "agent:coder", Model: "glm-5", TokensIn: 200, TokensOut: 20, CostUSD: 0.75, Measured: true},
		{TS: day, SessionID: "c2", Source: "agent:coder", Model: "glm-5", TokensIn: 1, TokensOut: 1, CostUSD: 0, Measured: false},
	}
}

func TestUsageDashboardAggregation(t *testing.T) {
	tz := 480
	rows := usageTestRows(time.Now())
	view := usageDashboardView(rows, tz, "week", []string{"coder"})
	totals, ok := view["totals"].(map[string]any)
	if !ok {
		t.Fatalf("totals type %T", view["totals"])
	}
	if totals["records"] != int64(3) {
		t.Fatalf("records = %v", totals["records"])
	}
	if totals["brain_tokens"] != int64(110) && totals["brain_tokens"] != float64(110) {
		t.Fatalf("brain_tokens = %v", totals["brain_tokens"])
	}
	if totals["worker_tokens"] != int64(222) && totals["worker_tokens"] != float64(222) {
		t.Fatalf("worker_tokens = %v", totals["worker_tokens"])
	}
	if view["source"] != "harness" {
		t.Fatalf("source = %v", view["source"])
	}
}

func TestCostReportRows(t *testing.T) {
	rows := usageTestRows(time.Now())
	rep := usageCostReport(rows, 480)
	found := false
	for _, r := range rep {
		if r["source"] == "agent:coder" {
			found = true
			if r["calls"] != int64(2) {
				t.Fatalf("coder calls = %v", r["calls"])
			}
			if r["cost_usd"] != 0.75 {
				t.Fatalf("coder cost = %v", r["cost_usd"])
			}
		}
	}
	if !found {
		t.Fatalf("no coder row in %v", rep)
	}
}

func TestDashboardOfflineEnvelope(t *testing.T) {
	s := &Server{cfg: &config.Config{}}
	s.harness = harness.New(filepath.Join(t.TempDir(), "absent.sock"))
	rec := httptest.NewRecorder()
	s.handleDashboard(rec, httptest.NewRequest("GET", "/api/dashboard?range=week&tz=480", nil))
	if rec.Code != 200 {
		t.Fatalf("code = %d", rec.Code)
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["source"] != "offline" {
		t.Fatalf("body = %v", body)
	}
}

func TestDashboardServedFromHarness(t *testing.T) {
	sock, stop := startFakeUsageSrv(t, usageTestRows(time.Now()))
	defer stop()
	s := &Server{cfg: &config.Config{}}
	s.harness = harness.New(sock)
	rec := httptest.NewRecorder()
	s.handleDashboard(rec, httptest.NewRequest("GET", "/api/dashboard?range=week&tz=480", nil))
	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["source"] != "harness" {
		t.Fatalf("body = %v", body)
	}
}

func TestCostsOfflineEnvelope(t *testing.T) {
	s := &Server{cfg: &config.Config{}}
	s.harness = harness.New(filepath.Join(t.TempDir(), "absent.sock"))
	rec := httptest.NewRecorder()
	s.handleCosts(rec, httptest.NewRequest("GET", "/api/costs", nil))
	if rec.Code != 200 {
		t.Fatalf("code = %d", rec.Code)
	}
	var body map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&body)
	if body["source"] != "offline" {
		t.Fatalf("body = %v", body)
	}
}

func TestUsageQueryRPCErrFailsVisible(t *testing.T) {
	// A harness-side rpc error is NOT an offline degrade: fail visible (502).
	c := harness.New(filepath.Join(t.TempDir(), "absent.sock"))
	_, err := c.UsageQuery(context.Background(), harness.UsageQuery{})
	if !errors.Is(err, harness.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestDashboardRejectsUnknownRange(t *testing.T) {
	s := &Server{cfg: &config.Config{}}
	s.harness = harness.New(filepath.Join(t.TempDir(), "absent.sock"))
	rec := httptest.NewRecorder()
	s.handleDashboard(rec, httptest.NewRequest("GET", "/api/dashboard?range=bogus&tz=480", nil))
	if rec.Code != 400 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
}
