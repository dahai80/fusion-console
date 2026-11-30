package server

import (
	"log"
	"os"
	"testing"
)

// TestMain disables the background tokeneconomizer plugin install for the
// whole test binary: every Server built by New() would otherwise spawn real
// `claude` / `opencode` plugin CLIs in a goroutine — against the developer's
// real HOME in most tests, and (via t.Setenv(HOME, ...) in tests that isolate
// home) racing t.TempDir cleanup with the CLI's startup config backups
// ("directory not empty"). Unit tests must not touch host plugin state.
func TestMain(m *testing.M) {
	if err := os.Setenv("FUSION_CONSOLE_TOKENECONOMIZER_DISABLE", "1"); err != nil {
		log.Printf("test main: could not disable tokeneconomizer background install: %v", err)
	}
	os.Exit(m.Run())
}
