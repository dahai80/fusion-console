package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

func dashboardProjectServer(t *testing.T, f *fakeDomainFactory) (*Server, *http.Cookie) {
	t.Helper()
	cfg := &config.Config{Server: config.ServerConfig{DataDir: t.TempDir()}, DomainFactory: config.DomainFactoryConfig{Enabled: true, URL: f.url}}
	s := New(cfg, t.TempDir(), nil)
	return s, loginCookie(t, s)
}

func dashboardFixture(method string) string {
	switch method {
	case "config.get":
		stages := make([]string, 0, 6)
		for i := 1; i <= 6; i++ {
			stages = append(stages, fmt.Sprintf(`{"ID":"S%d","Role":"builder"}`, i))
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"Pipeline":{"Stages":[` + strings.Join(stages, ",") + `],"Gates":[]},"Team":{"Workers":[]},"Rates":{"Currency":"USD"}}}`
	case "readiness.status":
		return `{"jsonrpc":"2.0","id":1,"result":{"items":[]}}`
	case "lead.list":
		return `{"jsonrpc":"2.0","id":1,"result":[{"id":"lead-1","title":"Open order","status":"converted"}]}`
	case "project.list":
		return `{"jsonrpc":"2.0","id":1,"result":[{"id":"p-open","lead_id":"lead-1","code":"OPEN-1","status":"active","created_at":"2026-12-01T00:00:00Z"},{"id":"p-no-quote","code":"OPEN-2","status":"active","created_at":"2026-12-02T00:00:00Z"},{"id":"p-closed","code":"CLOSED","status":"archived"},{"id":"p-rejected","code":"REJECTED","status":"rejected"},{"id":"p-lost","code":"LOST","status":"lost_bid"},{"id":"p-unknown","code":"UNKNOWN","status":"mystery"}]}`
	case "audit.query":
		return `{"jsonrpc":"2.0","id":1,"result":{"events":[{"entity_id":"p-open","type":"stage.started","payload":{"stage_id":"S3"},"ts":"2026-12-03T00:00:00Z"}]}}`
	case "approval.list":
		return `{"jsonrpc":"2.0","id":1,"result":{"approvals":[]}}`
	case "run.list":
		return `{"jsonrpc":"2.0","id":1,"result":{"runs":[]}}`
	case "outbound.list":
		return `{"jsonrpc":"2.0","id":1,"result":{"deliveries":[{"project_id":"p-open","accepted":true,"sent":true}]}}`
	case "costs.report":
		return `{"jsonrpc":"2.0","id":1,"result":{"rows":[{"project_id":"p-no-quote","tokens_in":20,"tokens_out":5,"est_cost":4.5},{"project_id":"p-closed","tokens_in":999,"tokens_out":999,"est_cost":999}]}}`
	case "retro.get":
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"retro not found"}}`
	default:
		return `{"jsonrpc":"2.0","id":1,"result":{}}`
	}
}

func TestDashboardProjectsOpenOnlyAndHonestFinance(t *testing.T) {
	f := startFakeDomainFactory(t, dashboardFixture)
	s, cookie := dashboardProjectServer(t, f)
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/projects", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out dashboardProjectsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Projects) != 2 {
		t.Fatalf("open projects=%+v", out.Projects)
	}
	if out.Projects[0].ProjectID != "p-open" || out.Projects[0].TotalStages != 6 || out.Projects[0].CompletedStages != 2 {
		t.Fatalf("first project=%+v", out.Projects[0])
	}
	if out.Finance.OrderCount != 0 || out.Finance.QuotedProjectCount != 0 || out.Finance.OrderAmount != nil || out.Finance.Status != "partial" || out.Finance.Currency != "USD" {
		t.Fatalf("finance=%+v", out.Finance)
	}
	if out.Finance.OtherCosts != nil || out.Finance.Profit != nil || out.Finance.ProfitMargin != nil {
		t.Fatalf("unavailable finance must remain null: %+v", out.Finance)
	}
	if out.Finance.ModelCost == nil || *out.Finance.ModelCost != 4.5 || out.Finance.Revenue != nil || out.Finance.Profit != nil {
		t.Fatalf("accepted delivery is not revenue, excluded cost must not leak: %+v", out.Finance)
	}
	if !out.Projects[1].CostRecorded || out.Projects[1].ModelCost != 4.5 || out.Projects[1].QuotePrice != nil {
		t.Fatalf("missing quote must preserve cost: %+v", out.Projects[1])
	}
}

func TestDashboardProjectsDoNotReadArchiveOnlyRetrosForOpenProjects(t *testing.T) {
	var mu sync.Mutex
	retroCalls := 0
	f := startFakeDomainFactory(t, func(method string) string {
		if method == "retro.get" {
			mu.Lock()
			retroCalls++
			mu.Unlock()
			return `{"jsonrpc":"2.0","id":1,"result":{"retro":{"quote_price":"12000"}}}`
		}
		return dashboardFixture(method)
	})
	s, cookie := dashboardProjectServer(t, f)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/projects", nil)
	req.AddCookie(cookie)
	s.Handler().ServeHTTP(w, req)
	var out dashboardProjectsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if retroCalls != 0 || out.Finance.OrderCount != 0 || out.Finance.OrderAmount != nil || out.Finance.Status != "partial" || !strings.Contains(strings.Join(out.Warnings, " "), "domain-factory#19") {
		t.Fatalf("open quote limitation must be explicit: calls=%d body=%s", retroCalls, w.Body.String())
	}
}

func TestDashboardProjectsCostFailureRemainsVisible(t *testing.T) {
	f := startFakeDomainFactory(t, func(method string) string {
		if method == "costs.report" {
			return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"cost ledger failed"}}`
		}
		return dashboardFixture(method)
	})
	s, cookie := dashboardProjectServer(t, f)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/projects", nil)
	req.AddCookie(cookie)
	s.Handler().ServeHTTP(w, req)
	var out dashboardProjectsResponse
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Finance.ModelCost != nil || out.Finance.Status != "partial" {
		t.Fatalf("cost failure=%+v body=%s", out.Finance, w.Body.String())
	}
}

func TestDashboardProjectsUnknownStageAndInvalidQuoteStayUnknown(t *testing.T) {
	t.Run("unknown stage does not complete every stage", func(t *testing.T) {
		f := startFakeDomainFactory(t, func(method string) string {
			if method == "audit.query" {
				return `{"jsonrpc":"2.0","id":1,"result":{"events":[]}}`
			}
			if method == "project.list" {
				return `{"jsonrpc":"2.0","id":1,"result":[{"id":"p-open","lead_id":"lead-1","code":"OPEN-1","status":"active"}]}`
			}
			return dashboardFixture(method)
		})
		s, cookie := dashboardProjectServer(t, f)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/dashboard/projects", nil)
		req.AddCookie(cookie)
		s.Handler().ServeHTTP(w, req)
		var out dashboardProjectsResponse
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Projects) != 1 || out.Projects[0].StageID != "" || out.Projects[0].CompletedStages != 0 {
			t.Fatalf("unknown stage progress=%s", w.Body.String())
		}
		if len(out.Projects[0].Warnings) == 0 || len(out.Warnings) == 0 || out.Finance.Status != "partial" {
			t.Fatalf("unknown stage warning missing=%s", w.Body.String())
		}
	})
}

func TestDashboardProjectsUnreachableDaemonUsesOfflineEnvelope(t *testing.T) {
	f := startFakeDomainFactory(t, func(method string) string {
		if method == "config.get" {
			return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"config failed"}}`
		}
		return dashboardFixture(method)
	})
	s, cookie := dashboardProjectServer(t, f)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/projects", nil)
	req.AddCookie(cookie)
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"source":"offline"`) || strings.Contains(w.Body.String(), "finance") {
		t.Fatalf("dashboard read failures must not look like live data: status=%d body=%s", w.Code, w.Body.String())
	}
}
