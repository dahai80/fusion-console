package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/agent"
)

// builderAdapterFor is the injection seam for tests; production resolves
// the fusion-code adapter from the server's agent registry.
var builderAdapterFor = func(s *Server) (agent.Adapter, error) {
	adapter, ok := s.agents["fusion-code"]
	if !ok || adapter == nil {
		return nil, fmt.Errorf("fusion-code agent adapter unavailable")
	}
	return adapter, nil
}

type businessBuilderRequest struct {
	CanonicalID string `json:"canonical_id"`
}

type businessBuilderReworkRequest struct {
	CanonicalID string `json:"canonical_id"`
	Reason      string `json:"reason"`
}

// businessLeadDescription resolves the requirement text for the builder
// task. Daemon mode reads the authoritative intake payload via lead.raw
// (unified_leads.jsonl is a retired authority); any daemon failure falls
// back to the legacy scout file so the requirement never silently empties.
func (s *Server) businessLeadDescription(canonicalID string) string {
	if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
		if desc := s.daemonLeadDescription(canonicalID); desc != "" {
			return desc
		}
		log.Printf("server: business builder daemon description unavailable canonical=%s (legacy scout-file fallback)", canonicalID)
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.Server.DataDir, "business-team", "scout", "unified_leads.jsonl"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			continue
		}
		if id, _ := record["canonical_id"].(string); id == canonicalID {
			return strings.TrimSpace(businessText(record["description"], 8000))
		}
	}
	return ""
}

// daemonLeadDescription resolves one lead's intake description through the
// daemon: lead.export (read-through cached) maps canonical id to the daemon
// lead id, lead.raw returns the verbatim intake payload.
func (s *Server) daemonLeadDescription(canonicalID string) string {
	export, err := s.domainFactory.leadExport()
	if err != nil {
		log.Printf("server: business builder lead.export unavailable canonical=%s err=%v", canonicalID, err)
		return ""
	}
	leadID := ""
	for _, row := range export.Rows {
		if row.CanonicalID == canonicalID {
			leadID = row.ID
			break
		}
	}
	if leadID == "" {
		return ""
	}
	raw, err := s.domainFactory.leadRaw(leadID)
	if err != nil {
		log.Printf("server: business builder lead.raw unavailable lead=%s err=%v", leadID, err)
		return ""
	}
	var payload struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(raw.Raw), &payload); err != nil {
		log.Printf("server: business builder lead.raw payload unreadable lead=%s err=%v", leadID, err)
		return ""
	}
	return strings.TrimSpace(businessText(payload.Description, 8000))
}

// nextBusinessVersion picks the next vNNN directory number inside roleDir.
func nextBusinessVersion(projectDir, roleDir string) string {
	entries, err := os.ReadDir(filepath.Join(projectDir, roleDir))
	if err != nil {
		return "v001"
	}
	max := 0
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "v%d", &n); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("v%03d", max+1)
}

// builderTaskText assembles the Builder prompt: requirement, analysis
// summary, quote scope, and the bilingual output contract.
func (s *Server) builderTaskText(canonicalID string) string {
	var b strings.Builder
	b.WriteString("You are the Builder for an awarded Freelancer project.\n\n")
	b.WriteString("## Requirement\n" + s.businessLeadDescription(canonicalID) + "\n\n")
	if analysis := readBusinessAnalysis(s.cfg.Server.DataDir, canonicalID); analysis != nil {
		data, _ := json.Marshal(analysis)
		b.WriteString("## Analysis summary\n" + string(data) + "\n\n")
	}
	if quote := readBusinessQuote(s.cfg.Server.DataDir, canonicalID); quote != nil {
		data, _ := json.Marshal(quote)
		b.WriteString("## Quote scope (deliver exactly this, nothing more)\n" + string(data) + "\n\n")
	}
	b.WriteString(`## Output contract (mandatory)
1. Produce every deliverable inside the current directory.
2. Write deliverables.json listing the produced files: {"files": ["<relative paths>"], "summary_en": "...", "summary_zh": "..."}.
3. Write summary.en.md (English narrative) and summary.zh.md (Chinese narrative).
Both language copies are required; a missing copy fails acceptance.
4. Write acceptance.json: an array of {"criterion": "...", "evidence": "<relative path>"} entries — one per quoted deliverable or acceptance criterion. The evidence value must be the bare relative path of an actually produced file — no prose after the path. The deterministic acceptor verifies every evidence file exists and is non-empty; a missing or empty entry fails acceptance.
`)
	return b.String()
}

// builderProviderEnv resolves the fusion-code provider env (gateway base +
// key) so the Builder subprocess speaks to the gateway, never upstreams.
func (s *Server) builderProviderEnv() map[string]string {
	env := map[string]string{}
	key, err := s.gatewayKey()
	if err != nil {
		key = ""
	}
	fusionCodeEnv(env, s.gatewayBase(), key)
	return env
}

// handleTeamBusinessBuilderRun executes one Builder run for an awarded
// project through the fusion-code adapter, cwd = the new builder version
// directory. deliverables.json in the version dir is the completion gate.
func (s *Server) handleTeamBusinessBuilderRun(w http.ResponseWriter, r *http.Request) {
	var req businessBuilderRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	lease, accountUnlock, err := s.acquireBusinessAccountLockWithLease("freelancer:authenticated-user")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	defer accountUnlock()
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "awarded" && stage != "building" && stage != "builder_done" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "builder run requires awarded/building/builder_done, current stage: " + stage})
		return
	}
	title := s.businessLeadTitle(req.CanonicalID)
	dir, err := s.ensureBusinessProject(req.CanonicalID, title, stage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	version := nextBusinessVersion(dir, "builder")
	vdir := filepath.Join(dir, "builder", version)
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "create builder version dir: " + err.Error()})
		return
	}
	// Resolve the adapter before flipping the stage: a missing fusion-code
	// adapter must not strand the project at building with no run.
	adapter, err := builderAdapterFor(s)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "building"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	opts := agent.RunOpts{
		Task:    s.builderTaskText(req.CanonicalID),
		Workdir: vdir,
		Timeout: s.businessBuilderTimeout(),
		Env:     s.builderProviderEnv(),
		// Headless run: nobody can approve the child's tool prompts, so
		// request workdir-scoped edit auto-approval plus the tool allowlist
		// the build needs (write deliverables, run build/verify commands).
		// Never bypass.
		PermissionMode:   "acceptEdits",
		PermissionsAllow: []string{"Read", "Edit", "Write", "Glob", "Grep", "Bash"},
		MaxBudgetUSD:     s.agentSettings("fusion-code").MaxBudgetUSD,
	}
	finalStatus := s.runBuilderAdapter(r.Context(), adapter, opts, vdir, req.CanonicalID, version, dir, lease)
	if strings.HasPrefix(finalStatus.Status, "ownership_") {
		writeJSON(w, http.StatusConflict, map[string]string{"error": finalStatus.Status, "stage": finalStatus.Stage, "version": version})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id": req.CanonicalID,
		"stage":        finalStatus.Stage,
		"status":       finalStatus.Status,
		"version":      version,
	})
}

type builderRunOutcome struct {
	Status string
	Stage  string
}

// runBuilderAdapter drains the adapter event stream into run.log and
// applies the completion gate (deliverables.json present).
func (s *Server) runBuilderAdapter(ctx context.Context, adapter agent.Adapter, opts agent.RunOpts, vdir, canonicalID, version, dir string, lease BusinessLease) builderRunOutcome {
	logPath := filepath.Join(vdir, "run.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return builderRunOutcome{Status: "builder_log_failed", Stage: "building"}
	}
	defer logFile.Close()
	startedAt := time.Now()
	fmt.Fprintf(logFile, "builder run version=%s started\n", version)
	// Actual spend accounting: the calibration loop (quote-vs-actual retro)
	// reads these off the terminal event, so every builder run carries them.
	var runCostUSD float64
	var runTokensIn, runTokensOut int

	// Builder runs spawn a real CLI subprocess: consume a worker slot from
	// the same bounded pool dispatch uses, instead of bypassing the cap.
	select {
	case s.agentSema <- struct{}{}:
		defer func() { <-s.agentSema }()
	case <-ctx.Done():
		fmt.Fprintf(logFile, "run cancelled: %v\n", ctx.Err())
		log.Printf("server: business builder cancelled before worker slot canonical=%s version=%s", canonicalID, version)
		_ = s.appendBusinessEvent(dir, "builder_cancelled", map[string]any{"canonical_id": canonicalID, "version": version})
		_ = s.setBusinessProjectStage(canonicalID, dir, "awarded")
		return builderRunOutcome{Status: "builder_cancelled", Stage: "awarded"}
	}
	if err := s.guardBusinessExecutionSnapshot(ctx, lease, "builder.adapter"); err != nil {
		fmt.Fprintf(logFile, "ownership check failed: %v\n", err)
		log.Printf("server: business builder ownership rejected canonical=%s version=%s err=%v", canonicalID, version, err)
		_ = s.appendBusinessEvent(dir, "builder_ownership_rejected", map[string]any{"canonical_id": canonicalID, "version": version, "error": err.Error()})
		_ = s.setBusinessProjectStage(canonicalID, dir, "awarded")
		return builderRunOutcome{Status: err.Error(), Stage: "awarded"}
	}
	run, err := s.workerHost.Start(ctx, "business:builder:"+vdir, adapter, opts)
	if err != nil {
		fmt.Fprintf(logFile, "adapter error: %v\n", err)
		log.Printf("server: business builder adapter error canonical=%s err=%v", canonicalID, err)
		_ = s.appendBusinessEvent(dir, "builder_failed", map[string]any{"canonical_id": canonicalID, "version": version, "error": err.Error()})
		_ = s.setBusinessProjectStage(canonicalID, dir, "awarded")
		return builderRunOutcome{Status: "builder_failed", Stage: "awarded"}
	}
	defer run.Finish()
	fatal := false
	for ev := range run.Events {
		switch ev.Type {
		case agent.EventText:
			fmt.Fprintf(logFile, "%s\n", ev.Text)
		case agent.EventError:
			fatal = true
			fmt.Fprintf(logFile, "error: %s\n", ev.Text)
		case agent.EventUsage:
			runCostUSD += ev.CostUSD
			runTokensIn += ev.TokensIn
			runTokensOut += ev.TokensOut
		case agent.EventDone:
			fmt.Fprintf(logFile, "done\n")
		}
	}
	// A disconnected browser cancels the request context mid-run: record a
	// distinguishable builder_cancelled outcome instead of misreading the
	// run as incomplete.
	if ctxErr := ctx.Err(); ctxErr != nil {
		fmt.Fprintf(logFile, "run cancelled: %v\n", ctxErr)
		log.Printf("server: business builder cancelled canonical=%s version=%s err=%v", canonicalID, version, ctxErr)
		_ = s.appendBusinessEvent(dir, "builder_cancelled", map[string]any{"canonical_id": canonicalID, "version": version})
		_ = s.setBusinessProjectStage(canonicalID, dir, "awarded")
		return builderRunOutcome{Status: "builder_cancelled", Stage: "awarded"}
	}
	if _, err := os.Stat(filepath.Join(vdir, "deliverables.json")); err != nil {
		fmt.Fprintf(logFile, "completion gate failed: deliverables.json missing\n")
		log.Printf("server: business builder incomplete canonical=%s version=%s", canonicalID, version)
		_ = s.appendBusinessEvent(dir, "builder_incomplete", map[string]any{"canonical_id": canonicalID, "version": version})
		_ = s.setBusinessProjectStage(canonicalID, dir, "awarded")
		return builderRunOutcome{Status: "builder_incomplete", Stage: "awarded"}
	}
	if fatal {
		_ = s.appendBusinessEvent(dir, "builder_failed", map[string]any{"canonical_id": canonicalID, "version": version, "error": "adapter reported error events"})
		_ = s.setBusinessProjectStage(canonicalID, dir, "awarded")
		return builderRunOutcome{Status: "builder_failed", Stage: "awarded"}
	}
	_ = s.appendBusinessEvent(dir, "builder_done", map[string]any{
		"canonical_id":     canonicalID,
		"version":          version,
		"cost_usd":         runCostUSD,
		"tokens_in":        runTokensIn,
		"tokens_out":       runTokensOut,
		"duration_seconds": int(time.Since(startedAt).Seconds()),
	})
	_ = s.setBusinessProjectStage(canonicalID, dir, "builder_done")
	return builderRunOutcome{Status: "builder_done", Stage: "builder_done"}
}

// businessBuilderTimeout bounds a synchronous builder run. The dispatch
// default (48h) suits fire-and-forget dispatch; a builder run holds the
// per-lead mutex in-request, so it is capped at 30 minutes.
func (s *Server) businessBuilderTimeout() time.Duration {
	const cap = 30 * time.Minute
	if t := s.dispatchTimeout(); t > 0 && t < cap {
		return t
	}
	return cap
}

// handleTeamBusinessBuilderRework moves a builder_done project back to
// building with a recorded reason; the next run creates a new version.
func (s *Server) handleTeamBusinessBuilderRework(w http.ResponseWriter, r *http.Request) {
	var req businessBuilderReworkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reason required"})
		return
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "builder.rework")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	lock := s.businessLeadLock(req.CanonicalID)
	lock.Lock()
	defer lock.Unlock()

	stage, err := s.businessLeadStageFor(req.CanonicalID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stage != "builder_done" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "builder rework requires builder_done, current stage: " + stage})
		return
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project dir missing"})
		return
	}
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "builder.rework"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err := s.setBusinessProjectStage(req.CanonicalID, dir, "building"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.appendBusinessEvent(dir, "builder_rework", map[string]any{
		"canonical_id": req.CanonicalID,
		"reason":       req.Reason,
	}); err != nil {
		log.Printf("server: business event append failed dir=%s err=%v", dir, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"canonical_id": req.CanonicalID, "stage": "building"})
}
