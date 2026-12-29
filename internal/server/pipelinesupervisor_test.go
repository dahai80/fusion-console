package server

import (
	"strings"
	"testing"
	"time"
)

func TestEngineReinstallDue(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		prev string
		last time.Time
		want bool
	}{
		{"never set up", "", time.Time{}, false},
		{"set up, first attempt", "/x/v0.1.4/bin/domain-factory", time.Time{}, true},
		{"throttled", "/x/v0.1.4/bin/domain-factory", now.Add(-10 * time.Minute), false},
		{"throttle elapsed", "/x/v0.1.4/bin/domain-factory", now.Add(-engineAutoReinstallEvery), true},
	}
	for _, c := range cases {
		if got := engineReinstallDue(c.prev, c.last, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEngineOlderThanPin(t *testing.T) {
	cases := map[string]bool{
		"":      false,
		"0.1.4": true,
		"0.1.9": true,
		strings.TrimPrefix(domainFactoryPinnedVersion, "v"): false,
		"9.9.9": false,
	}
	for v, want := range cases {
		if got := engineOlderThanPin(v); got != want {
			t.Errorf("engineOlderThanPin(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestRunsIdle(t *testing.T) {
	if !runsIdle(nil) {
		t.Error("no runs should be idle")
	}
	if !runsIdle([]runRow{{Status: "ok"}, {Status: "error"}}) {
		t.Error("finished runs should be idle")
	}
	if runsIdle([]runRow{{Status: "ok"}, {Status: "running"}}) {
		t.Error("a running stage must block the engine swap")
	}
}
