package server

// Pipeline daemon lifecycle control: a browser cannot spawn processes, so
// the console server runs the domain-factory lifecycle script on behalf of the
// authenticated user. The script (scripts/start.sh in the domain-factory
// checkout) owns pid/log conventions and is already the daemon's own
// lifecycle authority (domain-factory spec 14.1 — no supervisor); the console
// only shells out to it with fixed arguments (no user input reaches the
// command line) and verifies the UDS socket answers afterward. Every
// outcome is fail-visible: start failure returns the script output.

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultDomainFactoryStartScriptPath resolves through expandSocketPath (leading
// ~ against the user home): the domain-factory checkout's lifecycle script. Note
// the distinction — the daemon's data dir is ~/.fusion/business, but the
// checkout (and its scripts/) lives under ~/fusion/business. Override via
// the domain_factory.start_script config key when the checkout lives elsewhere.
const DefaultDomainFactoryStartScriptPath = "~/fusion/domain-factory/scripts/start.sh"

// domainFactoryStartScript resolves the lifecycle script path: config override
// first, then the default checkout location.
func (s *Server) domainFactoryStartScript() string {
	if s.cfg != nil {
		if p := strings.TrimSpace(s.cfg.DomainFactory.StartScript); p != "" {
			return expandSocketPath(p)
		}
	}
	return expandSocketPath(DefaultDomainFactoryStartScriptPath)
}

// domainFactoryDaemonRunning probes the daemon UDS socket with a short dial
// timeout. Socket-answering is the single liveness truth — no pid files.
func (s *Server) domainFactoryDaemonRunning() bool {
	if !s.domainFactoryEnabled() {
		return false
	}
	conn, err := net.DialTimeout("unix", domainFactorySocketPath(s.cfg), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// domainFactoryRunLifecycle runs one start|stop|status operation of the lifecycle
// script and returns its combined output. The script itself is the authority;
// a non-zero exit is surfaced verbatim, never retried or second-guessed.
func domainFactoryRunLifecycle(script, op string) (string, error) {
	out, err := exec.Command("bash", script, op).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// domainFactoryScriptMissing reports a lifecycle script that is not on disk.
// Without the domain-factory checkout this is the normal first-run state, so it
// gets its own actionable error instead of bash's exit status 127.
func domainFactoryScriptMissing(w http.ResponseWriter, script string) bool {
	if _, err := os.Stat(script); err == nil {
		return false
	}
	writeJSON(w, http.StatusPreconditionFailed, map[string]string{
		"error": fmt.Sprintf("domain-factory lifecycle script not found at %s: install the domain-factory checkout there or set domain_factory.start_script in config.json", script),
	})
	return true
}

// lifecycleFailure folds the last line of the script output into the error
// text: clients that only render "error" still see why the script failed.
func lifecycleFailure(op string, err error, out string) string {
	msg := fmt.Sprintf("%s script failed: %v", op, err)
	lines := strings.Split(out, "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		if len(last) > 200 {
			last = last[:200] + "..."
		}
		msg += ": " + last
	}
	return msg
}

// handlePipelineDaemonStatus reports integration + liveness so the frontend
// can distinguish "integration off" (no controls) from "daemon down"
// (start button).
func (s *Server) handlePipelineDaemonStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"enabled": s.domainFactoryEnabled(),
		"running": s.domainFactoryDaemonRunning(),
	})
}

// handlePipelineDaemonStart starts the daemon when down. Already-running is
// an idempotent success (the button may race an external start). The start
// goes through startDomainFactoryDaemon: the console-managed binary first, the
// legacy checkout lifecycle script second; the socket must answer before
// this reports OK (fail visible otherwise).
func (s *Server) handlePipelineDaemonStart(w http.ResponseWriter, r *http.Request) {
	if !s.domainFactoryEnabled() {
		pipelineMutationError(w, errors.New("domain-factory integration is not enabled"))
		return
	}
	s.pipeSetup.mu.Lock()
	s.pipeSetup.userStopped = false
	s.pipeSetup.mu.Unlock()
	if s.domainFactoryDaemonRunning() {
		writeJSON(w, http.StatusOK, map[string]any{"started": false, "running": true, "already": true})
		return
	}
	if err := s.startDomainFactoryDaemon(); err != nil {
		if errors.Is(err, errEngineMissing) {
			writeJSON(w, http.StatusPreconditionFailed, map[string]string{
				"error": fmt.Sprintf("domain-factory engine not installed: run the Pipeline setup, or point domain_factory.start_script at a checkout lifecycle script (looked for %s)", s.domainFactoryStartScript()),
			})
			return
		}
		log.Printf("server: pipeline daemon start failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("server: pipeline daemon started")
	writeJSON(w, http.StatusOK, map[string]any{"started": true, "running": true})
}

// handlePipelineDaemonStop stops the daemon when running and tells the
// supervisor to leave it down until the user starts it again.
func (s *Server) handlePipelineDaemonStop(w http.ResponseWriter, r *http.Request) {
	if !s.domainFactoryEnabled() {
		pipelineMutationError(w, errors.New("domain-factory integration is not enabled"))
		return
	}
	s.pipeSetup.mu.Lock()
	s.pipeSetup.userStopped = true
	s.pipeSetup.mu.Unlock()
	if !s.domainFactoryDaemonRunning() {
		writeJSON(w, http.StatusOK, map[string]any{"stopped": false, "running": false, "already": true})
		return
	}
	if err := s.stopDomainFactoryDaemon(); err != nil {
		log.Printf("server: pipeline daemon stop failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("server: pipeline daemon stopped")
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true, "running": false})
}
