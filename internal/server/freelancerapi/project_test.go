package freelancerapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProjectPreflightRejectsINRUnknownDeletedAndClosed(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		status     string
		currency   string
		deleted    bool
		readError  bool
		allowError bool
	}{
		{name: "open USD", body: `{"result":{"id":42,"status":"open","currency":{"code":"USD"},"deleted":false}}`, status: "open", currency: "USD"},
		{name: "INR", body: `{"result":{"id":42,"status":"open","currency":{"code":"INR"}}}`, status: "open", currency: "INR", allowError: true},
		{name: "missing currency", body: `{"result":{"id":42,"status":"open"}}`, status: "open", readError: true, allowError: true},
		{name: "unknown currency", body: `{"result":{"id":42,"status":"open","currency":{"code":"ZZZ"}}}`, status: "open", currency: "ZZZ", allowError: true},
		{name: "deleted", body: `{"result":{"id":42,"status":"open","currency":{"code":"USD"},"deleted":true}}`, status: "open", currency: "USD", deleted: true, allowError: true},
		{name: "closed", body: `{"result":{"id":42,"status":"closed","currency":{"code":"USD"}}}`, status: "closed", currency: "USD", allowError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/projects/0.1/projects/42/" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if r.URL.RawQuery != "" {
					t.Errorf("preflight added undocumented query parameters: %s", r.URL.RawQuery)
				}
				w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			client := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "test-token"}
			got, err := client.ProjectPreflight(context.Background(), 42)
			if tt.readError {
				if err == nil {
					t.Fatal("missing currency must fail the read")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tt.status || got.CurrencyCode != tt.currency || got.Deleted != tt.deleted {
				t.Fatalf("preflight = %+v", got)
			}
			err = got.ValidateForBid()
			if tt.allowError && err == nil {
				t.Fatalf("preflight must reject bid: %+v", got)
			}
			if !tt.allowError && err != nil {
				t.Fatalf("valid preflight rejected: %v", err)
			}
		})
	}
}

func TestProjectPreflightReadFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		body string
		code int
	}{
		{name: "malformed response", body: `{`, code: http.StatusOK},
		{name: "missing result", body: `{}`, code: http.StatusOK},
		{name: "missing currency", body: `{"result":{"id":42,"status":"open"}}`, code: http.StatusOK},
		{name: "read error", body: `upstream unavailable`, code: http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
				w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			client := &Client{HTTP: srv.Client(), BaseURL: srv.URL, Token: "test-token"}
			got, err := client.ProjectPreflight(context.Background(), 42)
			if err == nil {
				t.Fatalf("read must fail closed, got %+v", got)
			}
			if got.Status != "" || got.CurrencyCode != "" || got.Deleted {
				t.Fatalf("failed read returned project truth: %+v", got)
			}
		})
	}
}
