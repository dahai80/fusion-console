package server

import (
	"testing"

	"github.com/dahai80/fusion-console/internal/config"
)

func TestMemoryOutboxLoopRejectsNilStore(t *testing.T) {
	s := New(&config.Config{Orchestrator: config.OrchestratorConfig{WorkerMemory: "on"}}, t.TempDir(), nil)
	if s.memoryOutboxEnabled() {
		t.Fatal("memory outbox enabled with nil store")
	}
	s.startMemoryOutboxLoop()
}
