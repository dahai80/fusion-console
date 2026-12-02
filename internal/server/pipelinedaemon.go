package server

// Pipeline daemon lifecycle control: a browser cannot spawn processes, so
// the console server runs the bizplane lifecycle script on behalf of the
// authenticated user. The script (scripts/start.sh in the bizplane
// checkout) owns pid/log conventions and is already the daemon's own
// lifecycle authority (bizplane spec 14.1 — no supervisor); the console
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

// DefaultBizplaneStartScriptPath resolves through expandSocketPath (leading
// ~ against the user home): the bizplane checkout's lifecycle script. Note
// the distinction — the daemon's data dir is ~/.fusion/business, but the
// checkout (and its scripts/) lives under ~/fusion/business. Override via
// the bizplane.start_script config key when the checkout lives elsewhere.
const DefaultBizplaneStartScriptPath = "~/fusion/business/bizplane/scripts/start.sh"

// bizplaneStartScript resolves the lifecycle script path: config override
// first, then the default checkout location.
func (s *Server) bizplaneStartScript() string {
	if s.cfg != nil {
		if p := strings.TrimSpace(s.cfg.Bizplane.StartScript); p != "" {
			return expandSocketPath(p)
		}
	}
	return expandSocketPath(DefaultBizplaneStartScriptPath)
}

// bizplaneDaemonRunning probes the daemon UDS socket with a short dial
// timeout. Socket-answering is the single liveness truth — no pid files.
func (s *Server) bizplaneDaemonRunning() bool {
	if !s.bizplaneEnabled() {
		return false
	}
	conn, err := net.DialTimeout("unix", bizplaneSocketPath(s.cfg), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// bizplaneRunLifecycle runs one start|stop|status operation of the lifecycle
// script and returns its combined output. The script itself is the authority;
// a non-zero exit is surfaced verbatim, never retried or second-guessed.
func bizplaneRunLifecycle(script, op string) (string, error) {
	out, err := exec.Command("bash", script, op).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// bizplaneScriptMissing reports a lifecycle script that is not on disk.
// Without the bizplane checkout this is the normal first-run state, so it
// gets its own actionable error instead of bash's exit status 127.
func bizplaneScriptMissing(w http.ResponseWriter, script string) bool {
	if _, err := os.Stat(script); err == nil {
		return false
	}
	writeJSON(w, http.StatusPreconditionFailed, map[string]string{
		"error": fmt.Sprintf("bizplane lifecycle script not found at %s: install the bizplane checkout there or set bizplane.start_script in config.json", script),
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
		"enabled": s.bizplaneEnabled(),
		"running": s.bizplaneDaemonRunning(),
	})
}

// handlePipelineDaemonStart starts the daemon when down. Already-running is
// an idempotent success (the button may race an external start). After the
// script reports success the socket must actually answer — a script that
// exits 0 without a listening daemon is a 502, not an OK.
func (s *Server) handlePipelineDaemonStart(w http.ResponseWriter, r *http.Request) {
	if !s.bizplaneEnabled() {
		pipelineMutationError(w, errors.New("bizplane integration is not enabled"))
		return
	}
	if s.bizplaneDaemonRunning() {
		writeJSON(w, http.StatusOK, map[string]any{"started": false, "running": true, "already": true})
		return
	}
	script := s.bizplaneStartScript()
	if bizplaneScriptMissing(w, script) {
		return
	}
	out, err := bizplaneRunLifecycle(script, "start")
	if err != nil {
		log.Printf("server: pipeline daemon start failed: %v: %s", err, out)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": lifecycleFailure("start", err, out), "output": out})
		return
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s.bizplaneDaemonRunning() {
			log.Printf("server: pipeline daemon started via %s", script)
			writeJSON(w, http.StatusOK, map[string]any{"started": true, "running": true})
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	log.Printf("server: pipeline daemon start script exited 0 but socket never answered: %s", out)
	writeJSON(w, http.StatusBadGateway, map[string]string{
		"error":  "start script exited 0 but the daemon socket never answered",
		"output": out,
	})
}

// handlePipelineDaemonStop stops the daemon when running. Already-stopped is
// an idempotent success; a script that exits 0 while the socket still
// answers is a 502 (fail visible, same rule as start).
func (s *Server) handlePipelineDaemonStop(w http.ResponseWriter, r *http.Request) {
	if !s.bizplaneEnabled() {
		pipelineMutationError(w, errors.New("bizplane integration is not enabled"))
		return
	}
	if !s.bizplaneDaemonRunning() {
		writeJSON(w, http.StatusOK, map[string]any{"stopped": false, "running": false, "already": true})
		return
	}
	script := s.bizplaneStartScript()
	if bizplaneScriptMissing(w, script) {
		return
	}
	out, err := bizplaneRunLifecycle(script, "stop")
	if err != nil {
		log.Printf("server: pipeline daemon stop failed: %v: %s", err, out)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": lifecycleFailure("stop", err, out), "output": out})
		return
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !s.bizplaneDaemonRunning() {
			log.Printf("server: pipeline daemon stopped via %s", script)
			writeJSON(w, http.StatusOK, map[string]any{"stopped": true, "running": false})
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	log.Printf("server: pipeline daemon stop script exited 0 but socket still answers: %s", out)
	writeJSON(w, http.StatusBadGateway, map[string]string{
		"error":  "stop script exited 0 but the daemon socket still answers",
		"output": out,
	})
}
