package server

import (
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
		{"set up, first attempt", "/x/v0.1.4/bin/factory-ai", time.Time{}, true},
		{"throttled", "/x/v0.1.4/bin/factory-ai", now.Add(-10 * time.Minute), false},
		{"throttle elapsed", "/x/v0.1.4/bin/factory-ai", now.Add(-engineAutoReinstallEvery), true},
	}
	for _, c := range cases {
		if got := engineReinstallDue(c.prev, c.last, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
