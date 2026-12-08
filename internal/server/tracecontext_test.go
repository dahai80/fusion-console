package server

import (
	"strings"
	"testing"
)

func TestTraceContextCorrelationIDDeterministic(t *testing.T) {
	w := traceContext{WorkItem: "WI-7", Attempt: 2, Role: "worker"}
	b := traceContext{WorkItem: "WI-7", Role: "brain"}
	if got := w.correlationID(); got != "fcon-WI-7-a2-worker" {
		t.Fatalf("worker corr id = %q", got)
	}
	if got := w.correlationID(); got != w.correlationID() {
		t.Fatal("worker correlation id not deterministic")
	}
	if got := b.correlationID(); got != "fcon-WI-7-brain" {
		t.Fatalf("brain corr id = %q", got)
	}
	if b.correlationID() == w.correlationID() {
		t.Fatal("brain and worker ids must differ")
	}
}

func TestTraceContextHeaders(t *testing.T) {
	w := traceContext{WorkItem: "WI-7", Attempt: 3, Role: "worker"}
	got := map[string]string{}
	for _, h := range w.headers() {
		got[h[0]] = h[1]
	}
	if got["X-Fusion-Work-Item"] != "WI-7" || got["X-Fusion-Attempt-Id"] != "a3" {
		t.Fatalf("worker headers = %v", got)
	}
	if _, ok := got["X-Fusion-Attempt-Id"]; !ok {
		t.Fatal("attempt header missing")
	}
	b := traceContext{WorkItem: "WI-7", Role: "brain"}
	for _, h := range b.headers() {
		if h[0] == "X-Fusion-Attempt-Id" {
			t.Fatal("brain turns must not carry an attempt header")
		}
	}
}

func TestAttributionEnvPerCLI(t *testing.T) {
	tc := &traceContext{WorkItem: "WI-9", Attempt: 1, Role: "worker"}

	fc := attributionEnv("fusion-code", tc)
	if fc == nil {
		t.Fatal("fusion-code must get attribution env")
	}
	v, ok := fc["FUSION_CUSTOM_HEADERS"]
	if !ok {
		t.Fatalf("fusion-code env keys = %v", fc)
	}
	for _, want := range []string{"X-Fusion-Work-Item: WI-9", "X-Fusion-Attempt-Id: a1", "X-Fusion-Correlation-Id: fcon-WI-9-a1-worker"} {
		if !strings.Contains(v, want) {
			t.Fatalf("fusion-code headers missing %q in %q", want, v)
		}
	}

	cl := attributionEnv("claude", tc)
	if _, ok := cl["ANTHROPIC_CUSTOM_HEADERS"]; !ok {
		t.Fatalf("claude env keys = %v", cl)
	}

	if got := attributionEnv("codex", tc); got != nil {
		t.Fatalf("codex has no header env, got %v", got)
	}
	if got := attributionEnv("claude", nil); got != nil {
		t.Fatalf("nil tc must give nil env, got %v", got)
	}
	empty := &traceContext{Role: "worker"}
	if got := attributionEnv("claude", empty); got != nil {
		t.Fatalf("empty work item must give nil env, got %v", got)
	}
}

func TestAttributionEnvNewlineSeparated(t *testing.T) {
	tc := &traceContext{WorkItem: "WI-2", Attempt: 1, Role: "worker"}
	v := attributionEnv("fusion-code", tc)["FUSION_CUSTOM_HEADERS"]
	lines := strings.Split(v, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 header lines, got %q", v)
	}
	for _, l := range lines {
		if !strings.Contains(l, ": ") {
			t.Fatalf("header line %q is not curl-style", l)
		}
	}
}
