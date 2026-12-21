package server

import (
	"strings"
	"testing"
)

func TestWorkerHeadersIncludeAgentName(t *testing.T) {
	tc := traceContext{WorkItem: "WI-1", Attempt: 2, Role: "worker", WorkerName: "fusion-web-shell"}
	hs := tc.headers()
	found := false
	for _, h := range hs {
		if h[0] == "X-Fusion-Agent" && h[1] == "fusion-web-shell" {
			found = true
		}
	}
	if !found {
		t.Fatalf("X-Fusion-Agent missing from worker headers: %v", hs)
	}
}

func TestBrainHeadersOmitAgentName(t *testing.T) {
	tc := traceContext{WorkItem: "WI-1", Role: "brain"}
	for _, h := range tc.headers() {
		if h[0] == "X-Fusion-Agent" {
			t.Fatalf("brain turn must not emit X-Fusion-Agent: %v", h)
		}
	}
}

func TestWorkerWithEmptyNameOmitsAgentHeader(t *testing.T) {
	tc := traceContext{WorkItem: "WI-1", Attempt: 1, Role: "worker", WorkerName: ""}
	for _, h := range tc.headers() {
		if h[0] == "X-Fusion-Agent" {
			t.Fatalf("empty worker name must not emit X-Fusion-Agent: %v", h)
		}
	}
}

func TestAttributionEnvCarriesAgentHeader(t *testing.T) {
	tc := &traceContext{WorkItem: "WI-1", Attempt: 1, Role: "worker", WorkerName: "wk-x"}
	env := attributionEnv("claude", tc)
	got := env["ANTHROPIC_CUSTOM_HEADERS"]
	if !strings.Contains(got, "X-Fusion-Agent: wk-x") {
		t.Fatalf("attributionEnv missing agent header: %q", got)
	}
}
