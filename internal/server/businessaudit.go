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

// Independent audit leg: after the deterministic acceptor passes, a second
// agent from a DIFFERENT adapter family than the builder reviews the produced
// code against the requirement and the acceptance evidence. Self-approval is
// structurally impossible (the builder is always fusion-code; the auditor is
// never fusion-code). The audit verdict is a delivery hard gate.

// auditAdapterFor is the injection seam for tests; production prefers claude,
// then codex, then opencode — anything but the builder's fusion-code adapter.
var auditAdapterFor = func(s *Server) (agent.Adapter, error) {
	for _, name := range []string{"claude", "codex", "opencode"} {
		if ad, ok := s.agents[name]; ok && ad != nil && ad.Name() != "fusion-code" {
			return ad, nil
		}
	}
	return nil, fmt.Errorf("no independent auditor adapter available (need claude, codex, or opencode enabled; the builder's own family cannot audit itself)")
}

type businessAuditRequest struct {
	CanonicalID string `json:"canonical_id"`
}

type businessAuditOutcome struct {
	Verdict  string   `json:"verdict"`
	Findings []string `json:"findings,omitempty"`
	Adapter  string   `json:"adapter"`
	Version  string   `json:"version,omitempty"`
}

// auditTaskText builds the reviewer brief: requirement, analysis, quote
// scope, the acceptance evidence, and the builder version dir to review.
func (s *Server) auditTaskText(canonicalID, builderDir, auditDir string) string {
	var b strings.Builder
	b.WriteString("You are the independent Quality Auditor for an awarded Freelancer project.\n")
	b.WriteString("The Builder already produced the deliverables; the deterministic acceptor passed the structural checks. Your job is the semantic review they cannot do.\n\n")
	b.WriteString("## Requirement\n" + s.businessLeadDescription(canonicalID) + "\n\n")
	if analysis := readBusinessAnalysis(s.cfg.Server.DataDir, canonicalID); analysis != nil {
		data, _ := json.Marshal(analysis)
		b.WriteString("## Analysis summary\n" + string(data) + "\n\n")
	}
	if quote := readBusinessQuote(s.cfg.Server.DataDir, canonicalID); quote != nil {
		data, _ := json.Marshal(quote)
		b.WriteString("## Quote scope (did the Builder deliver exactly this, nothing more?)\n" + string(data) + "\n\n")
	}
	if data, err := os.ReadFile(filepath.Join(builderDir, "acceptance.json")); err == nil {
		b.WriteString("## Acceptance evidence map\n" + string(data) + "\n\n")
	}
	b.WriteString("## Builder output (read-only for you)\n" + builderDir + "\n\n")
	b.WriteString(`## Review contract (mandatory)
1. READ the produced files. Verify the implementation actually satisfies the requirement and the quote scope — not just that files exist.
2. Check correctness of the core logic, obvious bugs, security issues (injection, secrets, path traversal), and scope creep beyond the quote.
3. Do NOT modify any file in the builder output. You are read-only there.
4. Write audit.json in the current directory: {"verdict": "pass" or "fail", "findings": ["<one line per issue, empty array if none>"]}.
5. Write audit.md (English narrative: what you reviewed, what you ran or traced, why the verdict).
A verdict of fail must list concrete findings; a pass with real doubts is a fail.
`)
	_ = auditDir
	return b.String()
}

// latestAuditVersion picks the newest auditor/vNNN directory.
func latestAuditVersion(projectDir string) (string, bool) {
	return latestAuditVersionDir(projectDir, "auditor")
}

// latestAuditVerdict reads the newest auditor audit.json verdict. A missing
// report returns ("", nil) so callers can emit a typed audit_required error.
func latestAuditVerdict(projectDir string) (verdict string, findings []string, err error) {
	version, ok := latestAuditVersion(projectDir)
	if !ok {
		return "", nil, nil
	}
	path := filepath.Join(projectDir, "auditor", version, "audit.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("read %s: %w", path, err)
	}
	var parsed struct {
		Verdict  string   `json:"verdict"`
		Findings []string `json:"findings"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return "", nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return strings.ToLower(strings.TrimSpace(parsed.Verdict)), parsed.Findings, nil
}

// runAuditLeg executes one independent audit run. The caller holds the lead
// lock and has verified the stage. Returns the parsed verdict.
func (s *Server) runAuditLeg(ctx context.Context, dir, canonicalID, builderVersion string) (businessAuditOutcome, error) {
	adapter, err := auditAdapterFor(s)
	if err != nil {
		return businessAuditOutcome{}, err
	}
	vdir := filepath.Join(dir, "auditor", nextBusinessVersion(dir, "auditor"))
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		return businessAuditOutcome{}, fmt.Errorf("create auditor version dir: %w", err)
	}
	builderDir := filepath.Join(dir, "builder", builderVersion)
	logPath := filepath.Join(vdir, "run.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return businessAuditOutcome{}, fmt.Errorf("open audit log: %w", err)
	}
	defer logFile.Close()
	startedAt := time.Now()
	fmt.Fprintf(logFile, "audit run adapter=%s started\n", adapter.Name())
	opts := agent.RunOpts{
		Task:    s.auditTaskText(canonicalID, builderDir, vdir),
		Workdir: vdir,
		Timeout: s.businessBuilderTimeout(),
		Env:     s.auditProviderEnv(adapter.Name()),
		// Headless run like the builder: the audit verdict files must be
		// writable without a human approval, and the auditor needs to run
		// verification commands. Never bypass.
		PermissionMode:   "acceptEdits",
		PermissionsAllow: []string{"Read", "Edit", "Write", "Glob", "Grep", "Bash"},
		// The auditor must read the builder output it reviews, but the
		// claude-family harness denies file access outside the session's
		// working directories. Grant the builder version dir read/write via
		// --add-dir; the audit brief still forbids modifying builder files.
		ExtraArgs:    []string{"--add-dir", builderDir},
		MaxBudgetUSD: s.agentSettings(adapter.Name()).MaxBudgetUSD,
	}
	var auditCost float64
	fatal := false
	run, err := s.workerHost.Start(ctx, "business:auditor:"+vdir, adapter, opts)
	if err != nil {
		fmt.Fprintf(logFile, "adapter error: %v\n", err)
		log.Printf("server: business audit adapter error canonical=%s err=%v", canonicalID, err)
		return businessAuditOutcome{}, fmt.Errorf("audit adapter: %w", err)
	}
	defer run.Finish()
	for ev := range run.Events {
		switch ev.Type {
		case agent.EventText:
			fmt.Fprintf(logFile, "%s\n", ev.Text)
		case agent.EventError:
			fatal = true
			fmt.Fprintf(logFile, "error: %s\n", ev.Text)
		case agent.EventUsage:
			auditCost += ev.CostUSD
		case agent.EventDone:
			fmt.Fprintf(logFile, "done\n")
		}
	}
	outcome := businessAuditOutcome{Adapter: adapter.Name(), Version: filepath.Base(vdir)}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return outcome, fmt.Errorf("audit cancelled: %v", ctxErr)
	}
	verdict, findings, verr := latestAuditVerdict(dir)
	if verr != nil || verdict == "" {
		fmt.Fprintf(logFile, "audit.json missing or unreadable\n")
		return outcome, fmt.Errorf("audit produced no readable audit.json (verdict required)")
	}
	if fatal && verdict == "pass" {
		return outcome, fmt.Errorf("audit reported error events but verdict pass; refusing to trust pass")
	}
	outcome.Verdict = verdict
	outcome.Findings = findings
	_ = s.appendBusinessEvent(dir, "auditor_"+verdict, map[string]any{
		"canonical_id":     canonicalID,
		"adapter":          adapter.Name(),
		"version":          outcome.Version,
		"findings":         findings,
		"cost_usd":         auditCost,
		"duration_seconds": int(time.Since(startedAt).Seconds()),
	})
	log.Printf("server: business audit verdict=%s canonical=%s adapter=%s version=%s", verdict, canonicalID, adapter.Name(), outcome.Version)
	return outcome, nil
}

// auditProviderEnv: the auditor speaks through its own adapter's protocol;
// only the gateway env matters for claude-family adapters via the registry.
func (s *Server) auditProviderEnv(name string) map[string]string {
	env := map[string]string{}
	if key, err := s.gatewayKey(); err == nil {
		env["FUSION_CLIENT_KEY"] = key
	}
	return env
}

// latestAcceptorVerdict reads the newest mechanical acceptor report verdict.
// Empty verdict = no report yet.
func latestAcceptorVerdict(projectDir string) (string, error) {
	version, ok := latestAuditVersionDir(projectDir, "acceptor")
	if !ok {
		return "", nil
	}
	path := filepath.Join(projectDir, "acceptor", version, "report.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	var parsed struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return "", fmt.Errorf("parse %s: %w", path, err)
	}
	return strings.ToLower(strings.TrimSpace(parsed.Status)), nil
}

// latestAuditVersionDir picks the newest vNNN directory under projectDir/role.
func latestAuditVersionDir(projectDir, role string) (string, bool) {
	root := filepath.Join(projectDir, role)
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	best := ""
	for _, e := range entries {
		if !e.IsDir() || len(e.Name()) < 2 || e.Name()[:1] != "v" {
			continue
		}
		if best == "" || e.Name() > best {
			best = e.Name()
		}
	}
	return best, best != ""
}

// requireAuditPassed is the delivery hard gate: nothing ships without a
// passing independent audit. Missing report = audit_required, failed =
// audit_failed with the first finding. Writes the 409 itself.
func (s *Server) requireAuditPassed(w http.ResponseWriter, canonicalID string) error {
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, canonicalID)
	if !ok {
		return fmt.Errorf("project dir missing")
	}
	verdict, findings, err := latestAuditVerdict(dir)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "audit_failed: latest audit report unreadable: " + err.Error()})
		return err
	}
	if verdict == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "audit_required: no independent audit report — run the audit leg before delivery"})
		return fmt.Errorf("audit_required")
	}
	if verdict != "pass" {
		first := ""
		if len(findings) > 0 {
			first = findings[0]
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": "audit_failed: independent audit verdict " + verdict, "finding": first})
		return fmt.Errorf("audit_failed")
	}
	return nil
}

// handleTeamBusinessAuditRun re-runs the independent audit leg alone. It
// requires builder_done or accepted; a pass on an accepted project updates
// the audit record, a fail moves the project back to builder_done.
func (s *Server) handleTeamBusinessAuditRun(w http.ResponseWriter, r *http.Request) {
	var req businessAuditRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	lease, err := s.requireBusinessOwnership(r.Context(), "freelancer_account", "freelancer:authenticated-user", "audit.run")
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
	if stage != "builder_done" && stage != "accepted" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "audit requires builder_done or accepted, current stage: " + stage})
		return
	}
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, req.CanonicalID)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "project dir missing"})
		return
	}
	if err := s.guardBusinessExecutionSnapshot(r.Context(), lease, "audit.run"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	version, _ := latestVersionDir(dir, "builder")
	outcome, err := s.runAuditLeg(r.Context(), dir, req.CanonicalID, version)
	if err != nil {
		log.Printf("server: business audit failed canonical=%s err=%v", req.CanonicalID, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if outcome.Verdict != "pass" && stage == "accepted" {
		// A failed re-audit on an accepted project pulls it back for rework.
		if err := s.setBusinessProjectStage(req.CanonicalID, dir, "builder_done"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	if outcome.Verdict == "pass" && stage == "builder_done" {
		// Promotion requires the mechanical acceptor to have passed too:
		// audit alone must never bypass the deterministic gate.
		acceptorVerdict, aerr := latestAcceptorVerdict(dir)
		if aerr != nil || acceptorVerdict != "pass" {
			outcome.Findings = append(outcome.Findings, "acceptor has not passed; audit pass alone does not promote")
			writeJSON(w, http.StatusOK, map[string]any{
				"canonical_id": req.CanonicalID,
				"stage":        "builder_done",
				"audit":        outcome,
				"notice":       "audit passed but the mechanical acceptor has not passed on this builder version; run the acceptor",
			})
			return
		}
		if err := s.setBusinessProjectStage(req.CanonicalID, dir, "accepted"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"canonical_id": req.CanonicalID,
		"stage":        map[bool]string{true: "accepted", false: "builder_done"}[outcome.Verdict == "pass"],
		"audit":        outcome,
	})
}
