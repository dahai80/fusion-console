package server

import (
	"strings"
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

func TestManagedOptsFailsVisibleWhenBinaryUnresolved(t *testing.T) {
	cfg := &config.Config{Features: config.FeaturesConfig{ManagedAgent: true}, Harness: config.HarnessConfig{SocketPath: "/tmp/h.sock"}}
	if _, err := managedOptsFor("", cfg); err == nil {
		t.Fatal("managed gating must fail visible when the console binary cannot be resolved")
	}
}

func TestManagedOptsDisabledReturnsNil(t *testing.T) {
	cfg := &config.Config{Harness: config.HarnessConfig{SocketPath: "/tmp/h.sock"}}
	opts, err := managedOptsFor("/x/console", cfg)
	if err != nil || opts != nil {
		t.Fatalf("off flag must stay unmanaged: opts=%+v err=%v", opts, err)
	}
}

func TestManagedOptsHookCommandShape(t *testing.T) {
	cfg := &config.Config{Features: config.FeaturesConfig{ManagedAgent: true}, Harness: config.HarnessConfig{SocketPath: "/tmp/h.sock"}}
	opts, err := managedOptsFor("/x/console", cfg)
	if err != nil {
		t.Fatalf("managedOptsFor: %v", err)
	}
	if opts == nil || opts.AdmitSocket != "/tmp/h.sock" || opts.AdmitTimeout != managedAdmitWait || !strings.Contains(opts.HookCommand, "/x/console tooladmit") {
		t.Fatalf("opts = %+v", opts)
	}
}
