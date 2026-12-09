// FactoryAI pipeline proxy handlers: thin HTTP adapters over the factory-ai UDS
// daemon (pipelineclient.go) that reshape RPC results into the prototype
// PipelineConfig JSON (web/src/pipeline/config.ts) so PipelinePage renders
// unchanged. Offline rule (plan Ruling 2): a transport failure on the state
// endpoint degrades to {"source":"offline"} HTTP 200; every mutation fails
// visible with 502. Wire notes: config.get keys are PascalCase Go field
// names (no json tags on the daemon side), approval.decide takes the int64
// rowid returned by approval.request, and a project.transition failure after
// a successful approval must surface (the run is blocked, recoverable).
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// GATE VOCABULARY

// gateSpec maps a factory-ai gate id to the console-side approval leg: the
// approval action plus the artifact name/glob backing subject_hash (Ruling 5).
// Vocabulary from factory-ai internal/gates/eval.go; stages whose gates are not
// listed here simply run without a console approval leg (factory-ai still
// evaluates them and fails the transition with its own reason).
type gateSpec struct {
	action  string
	pattern string
}

var pipelineGateSpecs = map[string]gateSpec{
	"G0":  {action: "screen-accept"},
	"G1":  {action: "quote-approve", pattern: "quote-*.md"},
	"G1b": {action: "award", pattern: "quote-*.md"},
	"G2":  {},
	"G3":  {},
	"G4":  {},
	"G5a": {action: "delivery-approve", pattern: "delivery-package.md"},
	"G5b": {},
}

// OUTPUT SHAPES (json tags match web/src/pipeline/config.ts)

type pipelineStateOut struct {
	Source string             `json:"source"`
	Config *pipelineConfigOut `json:"config,omitempty"`
}

type pipelineConfigOut struct {
	Name    string                    `json:"name"`
	Setup   []pipelineSetupOut        `json:"setup"`
	Sources []pipelineSourceOut       `json:"sources,omitempty"`
	Stages  []pipelineStageOut        `json:"stages"`
	Tasks   []pipelineTaskOut         `json:"tasks"`
	Leads   []pipelineLeadOut         `json:"leads,omitempty"`
	Runs    map[string]pipelineRunOut `json:"runs,omitempty"`
}

type pipelineSetupProbe struct {
	Status string `json:"status"`
	At     string `json:"at"`
	Detail string `json:"detail,omitempty"`
}

type pipelineSetupOut struct {
	ID     string              `json:"id"`
	Name   string              `json:"name"`
	Status string              `json:"status"`
	Probe  *pipelineSetupProbe `json:"probe,omitempty"`
}

type pipelineSourceOut struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	// M4: the raw factory-ai source kind (email|platform|upload|manual) kept
	// beside the mapped prototype kind — the S0 browse tabs label tabs with
	// the factory-ai vocabulary (邮箱/平台/上传/录入), which the chat/upload
	// mapping collapses.
	KindRaw string `json:"kind_raw,omitempty"`
}

type pipelineGateOut struct {
	Artifact string `json:"artifact"`
	Verdict  string `json:"verdict"`
	Human    bool   `json:"human,omitempty"`
}

type pipelineStageOut struct {
	ID   string           `json:"id"`
	Name string           `json:"name"`
	Role string           `json:"role"`
	Docs []string         `json:"docs"`
	Gate *pipelineGateOut `json:"gate,omitempty"`
	Desc string           `json:"desc,omitempty"`
}

type pipelineTaskOut struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	StageID   string            `json:"stageId"`
	Worker    string            `json:"worker"`
	State     string            `json:"state"`
	Detail    string            `json:"detail,omitempty"`
	Docs      map[string]string `json:"docs"`
	ProjectID string            `json:"project_id,omitempty"`
	// FinishedAt is when a terminal project ended (archived_at for done,
	// newest audit event for rejected) so the done bar can surface the most
	// recent deliveries without the user expanding it.
	FinishedAt string `json:"finished_at,omitempty"`
	// M3a per-task budget pause: true while the project's open stage run
	// overlay is paused (stage.paused with no resume after it) — the resume
	// button wires on this field alone.
	Paused bool `json:"paused,omitempty"`
	// M2 task 4: the actionable delivery row for the transmit button —
	// delivery_id is set only while the latest delivery is still pending
	// (not accepted, no transmit receipt yet); delivery_approved reports the
	// G5a binding against the current on-disk artifact hash.
	DeliveryID       string `json:"delivery_id,omitempty"`
	DeliveryApproved bool   `json:"delivery_approved,omitempty"`
	// M2 task 10: per-project runs attribution — the latest run per stage for
	// THIS project (the global runs map above is aggregated across projects).
	Runs map[string]pipelineRunOut `json:"runs,omitempty"`
}

// pipelineRunOut is the latest-per-stage run summary surfaced in the state
// snapshot (from run.list, M1).
type pipelineRunOut struct {
	Status      string `json:"status"`
	TokensSpent int64  `json:"tokens_spent"`
	Error       string `json:"error,omitempty"`
	Summary     string `json:"summary,omitempty"`
}

type pipelineLeadOut struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Source      string `json:"source"`
	State       string `json:"state"`
	ReceivedAt  string `json:"receivedAt"`
	ExternalRef string `json:"external_ref,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// CONFIG.GET DECODE (PascalCase wire keys)

type bpWorker struct {
	Name        string
	CLI         string
	ModelFamily string
	Model       string
}

type bpGate struct {
	ID   string
	Type string
}

type bpStage struct {
	ID      string
	Role    string
	Gates   []string
	Inputs  []string
	Outputs []string
	Reviews []string
}

type bpConfig struct {
	Workers []bpWorker
	Gates   []bpGate
	Stages  []bpStage
	Sources []pipelineSourceOut
}

func bpMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func bpSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func bpStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func bpStrSlice(m map[string]any, key string) []string {
	var out []string
	for _, item := range bpSlice(m[key]) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// parseBPConfig decodes the config.get payload. The daemon marshals its Go
// config struct without json tags, so keys are PascalCase Go field names
// (ModelFamily, CLI, Gates[].ID) — never the yaml snake_case names.
func parseBPConfig(raw map[string]any) *bpConfig {
	bp := &bpConfig{}
	team := bpMap(raw["Team"])
	for _, w := range bpSlice(team["Workers"]) {
		m := bpMap(w)
		bp.Workers = append(bp.Workers, bpWorker{
			Name: bpStr(m, "Name"), CLI: bpStr(m, "CLI"), ModelFamily: bpStr(m, "ModelFamily"),
			Model: bpStr(m, "Model"),
		})
	}
	pipeline := bpMap(raw["Pipeline"])
	for _, g := range bpSlice(pipeline["Gates"]) {
		m := bpMap(g)
		bp.Gates = append(bp.Gates, bpGate{ID: bpStr(m, "ID"), Type: bpStr(m, "Type")})
	}
	for _, st := range bpSlice(pipeline["Stages"]) {
		m := bpMap(st)
		bp.Stages = append(bp.Stages, bpStage{
			ID: bpStr(m, "ID"), Role: bpStr(m, "Role"),
			Gates:   bpStrSlice(m, "Gates"),
			Inputs:  bpStrSlice(m, "Inputs"),
			Outputs: bpStrSlice(m, "Outputs"),
			Reviews: bpStrSlice(m, "Reviews"),
		})
	}
	sources := bpMap(raw["Sources"])
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rawKind := bpStr(bpMap(sources[name]), "Kind")
		kind := factoryAISourceKind(rawKind)
		bp.Sources = append(bp.Sources, pipelineSourceOut{
			ID: name, Kind: kind, Name: name, Status: "ok", KindRaw: rawKind,
			Detail: "registered in factory-ai config (read-only until M2 runtime registration)",
		})
	}
	return bp
}

// factoryAISourceKind maps a factory-ai source kind (email|platform|upload|
// manual, rpc-sheet §4) onto the prototype SourceKind union in
// web/src/pipeline/config.ts (chat|upload|email|folder) so the adapter never
// emits a kind outside the frontend vocabulary. Controller ruling: platform
// -> chat, manual -> upload; unknown kinds fall back to upload.
func factoryAISourceKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "email":
		return "email"
	case "platform":
		return "chat"
	case "upload", "manual":
		return "upload"
	default:
		return "upload"
	}
}

func (bp *bpConfig) gateType(id string) string {
	for _, g := range bp.Gates {
		if g.ID == id {
			return g.Type
		}
	}
	return ""
}

func (bp *bpConfig) stageByID(id string) (bpStage, bool) {
	for _, st := range bp.Stages {
		if st.ID == id {
			return st, true
		}
	}
	return bpStage{}, false
}

// GATE / ARTIFACT HELPERS

// stageGate builds the prototype gate object from the stage's gate bindings:
// human when any binding carries a human leg; artifact from the first
// hash-bound approval pattern or the stage's review/output artifact.
func stageGate(bp *bpConfig, stage bpStage) *pipelineGateOut {
	human, review := false, false
	for _, id := range stage.Gates {
		t := bp.gateType(id)
		if strings.Contains(t, "human") {
			human = true
		}
		if strings.Contains(t, "review") {
			review = true
		}
	}
	if !human && !review {
		return nil
	}
	artifact := ""
	for _, id := range stage.Gates {
		if spec := pipelineGateSpecs[id]; spec.pattern != "" {
			artifact = spec.pattern
			break
		}
	}
	if artifact == "" && len(stage.Reviews) > 0 {
		artifact = stage.Reviews[0]
	}
	if artifact == "" && len(stage.Outputs) > 0 {
		artifact = stage.Outputs[0]
	}
	return &pipelineGateOut{Artifact: artifact, Verdict: "pass", Human: human}
}

// approvalLegForStage returns the first hash-bound approval leg declared by
// the stage (G0/G1/G1b/G5a bindings).
func approvalLegForStage(stage bpStage) (gateSpec, string, bool) {
	legs := approvalLegsForStage(stage)
	if len(legs) == 0 {
		return gateSpec{}, "", false
	}
	return legs[0].spec, legs[0].id, true
}

// approvalLegForStageEntry is one action-bearing gate binding: spec carries
// the approval action/pattern, id the gate id (G1/G1b/...).
type approvalLegForStageEntry struct {
	spec gateSpec
	id   string
}

// approvalLegsForStage returns EVERY action-bearing gate the stage binds, in
// declared order (drill finding BP-10: a stage may bind more than one, e.g.
// S1 binds G1 quote-approve + G1b award; filing only the first left the
// transition blocked after partial success).
func approvalLegsForStage(stage bpStage) []approvalLegForStageEntry {
	var legs []approvalLegForStageEntry
	for _, id := range stage.Gates {
		if spec := pipelineGateSpecs[id]; spec.action != "" {
			legs = append(legs, approvalLegForStageEntry{spec: spec, id: id})
		}
	}
	return legs
}

// firstActionGateID returns the first action-bearing gate id of the stage
// ("" when none) — the leg that carries the operator-entered price.
func firstActionGateID(stage bpStage) string {
	for _, id := range stage.Gates {
		if spec := pipelineGateSpecs[id]; spec.action != "" {
			return id
		}
	}
	return ""
}

func stageHasHumanGate(bp *bpConfig, stage bpStage) bool {
	for _, id := range stage.Gates {
		if strings.Contains(bp.gateType(id), "human") {
			return true
		}
	}
	return false
}

func stageHasReviewGate(bp *bpConfig, stage bpStage) bool {
	for _, id := range stage.Gates {
		if strings.Contains(bp.gateType(id), "review") {
			return true
		}
	}
	return false
}

// stageHasAnyGate reports whether the stage binds any gate at all (human,
// review, or human+review). Ruling 10: any bound gate makes the open task an
// approval task (buttons render); the pending-hash match is only a
// refinement signal.
func stageHasAnyGate(bp *bpConfig, stage bpStage) bool {
	return stageHasHumanGate(bp, stage) || stageHasReviewGate(bp, stage)
}

// factoryAIConfigRoot resolves the pipeline.yaml / project tree root
// (Ruling 5): FUSION_FACTORY_AI_CONFIG_ROOT / FUSION_BUSINESS_CONFIG_ROOT,
// then <factory-ai data dir>/config (the daemon's own default).
func factoryAIConfigRoot() string {
	for _, k := range []string{"FUSION_FACTORY_AI_CONFIG_ROOT", "FUSION_BUSINESS_CONFIG_ROOT"} {
		if p := strings.TrimSpace(os.Getenv(k)); p != "" {
			return p
		}
	}
	// The daemon's default config root is <data dir>/config.
	return filepath.Join(factoryAIHome(), "config")
}

// factoryAIDataDir resolves the lead tree root (Ruling 5):
// FUSION_BUSINESS_DIR, then ~/.fusion/business.
func factoryAIDataDir() string {
	return factoryAIHome()
}

// resolveGateArtifact locates the artifact file backing a gate decision.
// Project-scope gates read <config-root>/<code>/docs; the screen-accept leg
// reads the lead tree <data-dir>/leads/<lead-id> (Ruling 5). A user-supplied
// explicit name is validated before any join and is always treated as a
// literal filename inside dir — never a glob pattern. Only the hardcoded
// spec.pattern may be globbed, and globs must resolve to exactly one file.
func resolveGateArtifact(spec gateSpec, code, leadID, explicit string) (string, error) {
	var dir string
	switch spec.action {
	case "screen-accept":
		if leadID == "" {
			return "", fmt.Errorf("screen-accept requires the lead id (from the project.created event)")
		}
		dir = filepath.Join(factoryAIDataDir(), "leads", leadID)
	default:
		if code == "" {
			return "", fmt.Errorf("project code unknown")
		}
		dir = filepath.Join(factoryAIConfigRoot(), code, "docs")
	}
	if explicit != "" {
		if strings.ContainsAny(explicit, "/\\*") || explicit == ".." || strings.HasPrefix(explicit, ".") {
			return "", &pipelineBadInputError{fmt.Errorf("unsafe artifact name %q", explicit)}
		}
		path := filepath.Join(dir, explicit)
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("gate artifact %s missing in %s", explicit, dir)
		}
		return path, nil
	}
	name := spec.pattern
	if name == "" {
		return "", fmt.Errorf("gate has no artifact binding and none was provided")
	}
	if !strings.Contains(name, "*") {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("gate artifact %s missing in %s", name, dir)
		}
		return path, nil
	}
	matches, err := filepath.Glob(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("glob %s: %w", name, err)
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("gate artifact %s: %d matches in %s, want exactly 1", name, len(matches), dir)
	}
	return matches[0], nil
}

// stageReviewArtifactPath finds the stage's first declared review artifact
// (falling back to its outputs) under <config-root>/<code>/docs, with or
// without a .md suffix.
func stageReviewArtifactPath(code string, stage bpStage) (string, bool) {
	if code == "" {
		return "", false
	}
	dir := filepath.Join(factoryAIConfigRoot(), code, "docs")
	for _, names := range [][]string{stage.Reviews, stage.Outputs} {
		for _, n := range names {
			if n == "" || strings.ContainsAny(n, "/\\*") || strings.HasPrefix(n, ".") {
				continue
			}
			for _, cand := range []string{n, n + ".md"} {
				if st, err := os.Stat(filepath.Join(dir, cand)); err == nil && !st.IsDir() {
					return filepath.Join(dir, cand), true
				}
			}
		}
	}
	return "", false
}

// fileSHA256 returns the lowercase hex sha256 of a file's bytes — the
// subject_hash bound into hash-bound approvals (Ruling 5).
func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// reviewArtifactName picks the artifact named in review.submit: explicit
// request field first, then a concrete match of the stage's gate pattern,
// then the declared review/output artifact.
func reviewArtifactName(bp *bpConfig, stage bpStage, code, explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	for _, id := range stage.Gates {
		spec, ok := pipelineGateSpecs[id]
		if !ok || spec.pattern == "" {
			continue
		}
		if path, err := resolveGateArtifact(spec, code, "", ""); err == nil {
			return filepath.Base(path), nil
		}
		if !strings.Contains(spec.pattern, "*") {
			return spec.pattern, nil
		}
	}
	if len(stage.Reviews) > 0 {
		return stage.Reviews[0], nil
	}
	if len(stage.Outputs) > 0 {
		return stage.Outputs[0], nil
	}
	return "", fmt.Errorf("stage %s declares no review artifact and none was provided", stage.ID)
}

// pickReviewer implements Ruling 3: the first team worker whose model family
// differs from the stage role's worker family (review independence). No
// differing family -> error, fail visible.
func pickReviewer(workers []bpWorker, role string) (string, error) {
	producerFamily := ""
	bound := false
	for _, w := range workers {
		if w.Name == role {
			producerFamily = w.ModelFamily
			bound = true
			break
		}
	}
	if !bound {
		return "", fmt.Errorf("no worker bound to role %q in team config (review independence unresolved)", role)
	}
	for _, w := range workers {
		if w.ModelFamily != producerFamily {
			return w.Name, nil
		}
	}
	return "", fmt.Errorf("no worker with a model family different from %q (%s) — add an independent worker to team.yaml", role, producerFamily)
}

// EVENT TRAIL DERIVATION

// openStageFromEvents derives the open stage run from the project event
// trail: the last stage.started whose stage has no matching stage.completed,
// plus whether a gate.failed is still active on it and its reason. A later
// artifact.recorded on the same stage clears the gate-failed overlay because
// a redo run produced a fresh artifact ready for review/approval.
func openStageFromEvents(events []auditEvent) (stage string, gateFailed bool, gateReason string) {
	for _, ev := range events {
		sid := bpStr(ev.Payload, "stage_id")
		switch ev.Type {
		case "stage.started":
			stage = sid
			gateFailed = false
			gateReason = ""
		case "stage.completed":
			if sid == stage {
				stage = ""
				gateFailed = false
				gateReason = ""
			}
		case "gate.failed":
			if sid == stage || stage == "" {
				gateFailed = true
				gateReason = bpStr(ev.Payload, "reason")
			}
		case "artifact.recorded":
			artStage := bpStr(ev.Payload, "stage")
			if artStage == "" {
				artStage = sid
			}
			if artStage != "" && artStage == stage {
				gateFailed = false
				gateReason = ""
			}
		}
	}
	return stage, gateFailed, gateReason
}

// stagePausedFromEvents reports whether the project's open stage overlay is
// paused: the newest pause/resume event in the trail is a stage.paused with
// no stage.resumed after it (M3a per-task budget pause). Only meaningful for
// active projects with an open stage — the caller gates on that.
func stagePausedFromEvents(events []auditEvent) bool {
	paused := false
	for _, ev := range events {
		switch ev.Type {
		case "stage.paused":
			paused = true
		case "stage.resumed":
			paused = false
		}
	}
	return paused
}

// lastEventStage is the most recent stage id mentioned in the trail (used
// for archived/terminal projects whose runs are closed).
func lastEventStage(events []auditEvent) string {
	stage := ""
	for _, ev := range events {
		if sid := bpStr(ev.Payload, "stage_id"); sid != "" {
			stage = sid
		}
	}
	return stage
}

func lastEventTs(events []auditEvent) string {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Ts != "" {
			return events[i].Ts
		}
	}
	return ""
}

func terminalDetail(events []auditEvent, status string) string {
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.Type == "project.rejected" || ev.Type == "project.lost_bid" {
			if reason := bpStr(ev.Payload, "reason"); reason != "" {
				return status + " · " + reason
			}
		}
	}
	return status
}

func projectLeadID(events []auditEvent) string {
	for _, ev := range events {
		if ev.Type == "project.created" {
			if id := bpStr(ev.Payload, "lead_id"); id != "" {
				return id
			}
		}
	}
	return ""
}

// APPROVAL.LIST (only consumer lives here)

type approvalRow struct {
	ID          int64  `json:"id"`
	Ref         string `json:"ref"`
	SubjectType string `json:"subject_type"`
	SubjectHash string `json:"subject_hash"`
	Action      string `json:"action"`
	Status      string `json:"status"`
	RequestedAt string `json:"requested_at"`
	DecidedAt   string `json:"decided_at"`
}

type approvalListResult struct {
	Approvals []approvalRow `json:"approvals"`
	Count     int           `json:"count"`
}

func (c *factoryAIClient) approvalList() (approvalListResult, error) {
	var res approvalListResult
	err := c.call("approval.list", nil, &res)
	return res, err
}

// STATE ADAPTER

// mergeDeclaredDocs merges a stage's declared inputs and outputs (Ruling 6:
// declared-only docs, no artifact listing exists in M0).
func mergeDeclaredDocs(stage bpStage) []string {
	seen := map[string]bool{}
	docs := []string{}
	for _, name := range append(append([]string{}, stage.Inputs...), stage.Outputs...) {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		docs = append(docs, name)
	}
	return docs
}

// pipelineApprovalPending reports whether a pending approval is bound to the
// current hash of the project's gate artifact. Ruling 10: this is a
// refinement signal only (surfaced in the task detail) — the "approval"
// task state itself derives from any gate binding on the open stage.
// Unresolvable artifacts simply report false.
func pipelineApprovalPending(stage bpStage, code string, approvals approvalListResult) bool {
	spec, _, ok := approvalLegForStage(stage)
	if !ok {
		return false
	}
	path, err := resolveGateArtifact(spec, code, "", "")
	if err != nil {
		return false
	}
	hash, err := fileSHA256(path)
	if err != nil {
		return false
	}
	for _, a := range approvals.Approvals {
		if a.Status == "pending" && a.SubjectHash == hash && (a.Action == spec.action || a.Action == "") {
			return true
		}
	}
	return false
}

func buildPipelineConfig(bp *bpConfig, readiness readinessStatusResult, leads []leadRow, projects []projectRow, eventsByProject map[string][]auditEvent, approvals approvalListResult, deliveries []outboundListRow, runs []runRow) *pipelineConfigOut {
	setup := make([]pipelineSetupOut, 0, len(readiness.Items))
	for _, item := range readiness.Items {
		out := pipelineSetupOut{ID: item.ID, Name: item.Name, Status: "pending"}
		probe := &pipelineSetupProbe{At: item.CheckedAt, Detail: item.Detail}
		if item.Status == "pass" {
			out.Status = "done"
			probe.Status = "ok"
		} else {
			probe.Status = "fail"
		}
		out.Probe = probe
		setup = append(setup, out)
	}

	stages := make([]pipelineStageOut, 0, len(bp.Stages))
	for _, st := range bp.Stages {
		stages = append(stages, pipelineStageOut{
			ID: st.ID, Name: pipelineStageName(st.ID), Role: st.Role,
			Docs: mergeDeclaredDocs(st), Gate: stageGate(bp, st),
		})
	}

	// Latest delivery per project (outbound.list rows are newest first on
	// the wire): factory-ai outbound.transmit always resolves the project's
	// LATEST delivery row, so the transmit button wires only when that
	// latest row is still pending (not accepted, no transmit receipt). An
	// older pending row under a newer accepted/sent row is unreachable for
	// transmit — the daemon would refuse it — and must not surface a button.
	pendingDelivery := map[string]outboundListRow{}
	latestSeen := map[string]bool{}
	for _, d := range deliveries {
		if latestSeen[d.ProjectID] {
			continue
		}
		latestSeen[d.ProjectID] = true
		if !d.Accepted && !d.Sent {
			pendingDelivery[d.ProjectID] = d
		}
	}

	// Latest run per (project, stage) for per-project attribution (M2 task
	// 10): run.list rows are newest first on the wire, so the first row seen
	// for a project+stage pair wins.
	runsByProject := map[string]map[string]pipelineRunOut{}
	for _, row := range runs {
		if row.ProjectID == "" || row.Stage == "" {
			continue
		}
		perProject := runsByProject[row.ProjectID]
		if perProject == nil {
			perProject = map[string]pipelineRunOut{}
			runsByProject[row.ProjectID] = perProject
		}
		if _, seen := perProject[row.Stage]; seen {
			continue
		}
		perProject[row.Stage] = pipelineRunOut{
			Status: row.Status, TokensSpent: row.TokensSpent,
			Error: row.Error, Summary: row.Summary,
		}
	}

	tasks := make([]pipelineTaskOut, 0, len(projects))
	leadTitle := map[string]string{}
	for _, l := range leads {
		if t := strings.TrimSpace(l.Title); t != "" {
			leadTitle[l.ID] = t
		}
	}
	for _, proj := range projects {
		evs := eventsByProject[proj.ID]
		title := proj.Code
		if t, ok := leadTitle[proj.LeadID]; ok {
			title = t
		}
		task := pipelineTaskOut{ID: proj.Code, Title: title, Docs: map[string]string{}, ProjectID: proj.ID}
		if d, ok := pendingDelivery[proj.ID]; ok {
			task.DeliveryID = d.DeliveryID
			task.DeliveryApproved = d.Approved
		}
		if perProject := runsByProject[proj.ID]; len(perProject) > 0 {
			task.Runs = perProject
		}
		switch proj.Status {
		case "archived":
			task.State = "done"
			task.StageID = lastEventStage(evs)
			task.FinishedAt = proj.ArchivedAt
			if task.FinishedAt == "" {
				task.FinishedAt = lastEventTs(evs)
			}
		case "rejected", "lost_bid":
			task.State = "rejected"
			task.StageID = lastEventStage(evs)
			task.Detail = terminalDetail(evs, proj.Status)
			task.FinishedAt = lastEventTs(evs)
		default:
			open, gateFailed, gateReason := openStageFromEvents(evs)
			task.StageID = open
			// M3a: the budget pause overlay is the resume button's only
			// trigger — an open stage whose newest pause/resume event is a
			// pause (gate-blocked runs are a different overlay the daemon
			// refuses to resume).
			if !gateFailed && open != "" && stagePausedFromEvents(evs) {
				task.Paused = true
			}
			switch {
			case gateFailed:
				task.State = "gated"
				if gateReason != "" {
					task.Detail = gateReason
				} else {
					task.Detail = "gate blocked"
				}
			default:
				task.State = "running"
				// Ruling 10: an open stage with any gate binding is an
				// approval task (buttons render); a pending approval bound
				// to the current artifact hash is a refinement signal that
				// passes through in the detail field.
				if stage, ok := bp.stageByID(open); ok && stageHasAnyGate(bp, stage) {
					task.State = "approval"
					if pipelineApprovalPending(stage, proj.Code, approvals) {
						task.Detail = "pending approval bound to current artifact hash"
					}
				}
			}
		}
		if stage, ok := bp.stageByID(task.StageID); ok {
			task.Worker = stage.Role
			for _, out := range stage.Outputs {
				task.Docs[out] = "pending"
			}
		}
		tasks = append(tasks, task)
	}

	leadOuts := make([]pipelineLeadOut, 0, len(leads))
	for _, l := range leads {
		leadOuts = append(leadOuts, pipelineLeadOut{
			ID: l.ID, Title: l.Title, Source: l.Source, State: l.Status,
			ReceivedAt: l.CreatedAt, ExternalRef: l.ExternalRef, CreatedAt: l.CreatedAt,
		})
	}

	return &pipelineConfigOut{
		Name: "biz-delivery", Setup: setup, Sources: bp.Sources,
		Stages: stages, Tasks: tasks, Leads: leadOuts,
	}
}

// latestRunPerStage collapses run.list rows (newest first on the wire) into
// one summary per stage — the first row seen for a stage wins.
func latestRunPerStage(rows []runRow) map[string]pipelineRunOut {
	runs := map[string]pipelineRunOut{}
	for _, row := range rows {
		if row.Stage == "" {
			continue
		}
		if _, seen := runs[row.Stage]; seen {
			continue
		}
		runs[row.Stage] = pipelineRunOut{
			Status: row.Status, TokensSpent: row.TokensSpent,
			Error: row.Error, Summary: row.Summary,
		}
	}
	return runs
}

// ERROR SHAPES

// pipelineStateFailure: the daemon answered with an RPC error -> fail visible
// 502; a transport failure means the daemon is down -> offline envelope 200
// (Ruling 2, the badge must never show API data for demo data).
func pipelineStateFailure(w http.ResponseWriter, err error) {
	var rpcErr *pipelineRPCError
	if errors.As(err, &rpcErr) {
		log.Printf("server: factory-ai state rpc failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": rpcErr.Message})
		return
	}
	log.Printf("server: factory-ai unreachable, serving offline pipeline state: %v", err)
	writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
}

// pipelineBadInputError marks a request-supplied value rejected locally
// (e.g. an unsafe artifact name) — a client error, surfaced as 400.
type pipelineBadInputError struct {
	err error
}

func (e *pipelineBadInputError) Error() string { return e.err.Error() }

// pipelineMutationError: mutations never get an offline fallback — 502 with
// the factory-ai message (fail visible); locally rejected input is 400.
func pipelineMutationError(w http.ResponseWriter, err error) {
	var badInput *pipelineBadInputError
	if errors.As(err, &badInput) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var rpcErr *pipelineRPCError
	if errors.As(err, &rpcErr) {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": rpcErr.Message})
		return
	}
	serverError(w, err, http.StatusBadGateway)
}

func (s *Server) factoryAIEnabled() bool {
	return s.factoryAI != nil && s.cfg != nil && s.cfg.FactoryAI.Enabled
}

// HANDLERS

// handlePipelineState aggregates config.get + readiness.status + lead.list +
// project.list + audit.query + approval.list into one PipelineConfig-shaped
// snapshot.
func (s *Server) handlePipelineState(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	cfgRaw, err := s.factoryAI.configGet()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	readiness, err := s.factoryAI.readinessStatus()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	leads, err := s.factoryAI.leadList()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	projects, err := s.factoryAI.projectList()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	eventsRes, err := s.factoryAI.auditQuery("project", "", 0, 1000)
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	approvals, err := s.factoryAI.approvalList()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	runsRes, err := s.factoryAI.runList("")
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	deliveries, err := s.factoryAI.outboundList("")
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	eventsByProject := map[string][]auditEvent{}
	for _, ev := range eventsRes.Events {
		eventsByProject[ev.EntityID] = append(eventsByProject[ev.EntityID], ev)
	}
	cfg := buildPipelineConfig(parseBPConfig(cfgRaw), readiness, leads, projects, eventsByProject, approvals, deliveries.Deliveries, runsRes.Runs)
	if runs := latestRunPerStage(runsRes.Runs); len(runs) > 0 {
		cfg.Runs = runs
	}
	writeJSON(w, http.StatusOK, pipelineStateOut{Source: "api", Config: cfg})
}

// handlePipelineLeadSubmit proxies lead.create (idempotent on
// source+external_ref) and returns the factory-ai result verbatim.
func (s *Server) handlePipelineLeadSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Source      string            `json:"source"`
		ExternalRef string            `json:"external_ref"`
		Title       string            `json:"title"`
		Raw         string            `json:"raw"`
		Attachments map[string]string `json:"attachments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if strings.TrimSpace(req.Source) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source is required"})
		return
	}
	res, err := s.factoryAI.leadCreate(req.Source, req.ExternalRef, req.Title, req.Raw, req.Attachments)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline lead created id=%s source=%s", res.ID, req.Source)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineLeadOp proxies the lead card actions. Bare leads support
// project creation only (Ruling 7): reject/lose on a lead without a project
// is an honest 400 pointing at project ops.
func (s *Server) handlePipelineLeadOp(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Op string `json:"op"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	id := r.PathValue("id")
	switch req.Op {
	case "project":
		res, err := s.factoryAI.projectCreate(id)
		if err != nil {
			pipelineMutationError(w, err)
			return
		}
		log.Printf("server: pipeline project created lead=%s code=%s", id, res.Code)
		writeJSON(w, http.StatusOK, res)
	case "reject", "lose":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("op %q is not available on a bare lead: factory-ai M0 leads stay in intake — create the project first, then transition the project (reject/lose)", req.Op)})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("unknown op %q (supported: project)", req.Op)})
	}
}

// ensureOpenStage implements Ruling 9: project.create opens no stage run, so
// an active project with no open run is first transitioned to the first
// declared stage (factory-ai accepts a first-stage to_state as the first
// transition on a fresh project) before any gate leg runs. ok=false means
// the project still has no open stage (terminal status or an empty stage
// list) and the caller fails visible; a transition error is returned as-is.
func (s *Server) ensureOpenStage(bp *bpConfig, proj *projectRow, code string) (string, bpStage, bool, error) {
	if proj.Status != "active" || len(bp.Stages) == 0 {
		return "", bpStage{}, false, nil
	}
	first := bp.Stages[0].ID
	if _, err := s.factoryAI.projectTransition(proj.ID, first, "auto-start first stage via console"); err != nil {
		return "", bpStage{}, false, err
	}
	log.Printf("server: pipeline project auto-started code=%s -> %s", code, first)
	stage, ok := bp.stageByID(first)
	return first, stage, ok, nil
}

// handlePipelineGate runs the gate card actions (Ruling 3/4): approve =
// review leg (auto reviewer) + approval.request -> approval.decide(approve)
// -> project.transition(next), strictly sequential; a transition failure
// after a successful approval surfaces as 502 (the run is blocked and
// recoverable, never swallowed). approve/review auto-start a runless active
// project at the first declared stage first (Ruling 9). reject = terminal
// project.transition. review = review.submit only.
func (s *Server) handlePipelineGate(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Action   string `json:"action"`
		Artifact string `json:"artifact"`
		Verdict  string `json:"verdict"`
		// M3a quote price capture at G1: optional operator-entered price
		// from the quote approval card; blank means decide without price.
		Price string `json:"price"`
		// AutoRun dispatches the next stage's role right after an approve
		// moved the project (the workbench's "AI keeps going" behaviour).
		AutoRun bool `json:"auto_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	code := r.PathValue("id")
	cfgRaw, err := s.factoryAI.configGet()
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	bp := parseBPConfig(cfgRaw)
	projects, err := s.factoryAI.projectList()
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	var proj *projectRow
	for i := range projects {
		if projects[i].Code == code {
			proj = &projects[i]
			break
		}
	}
	if proj == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("project %q not found in factory-ai", code)})
		return
	}
	eventsRes, err := s.factoryAI.auditQuery("project", proj.ID, 0, 1000)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	openStage, _, _ := openStageFromEvents(eventsRes.Events)
	stage, hasStage := bp.stageByID(openStage)

	switch req.Action {
	case "approve":
		if !hasStage {
			var err error
			if openStage, stage, hasStage, err = s.ensureOpenStage(bp, proj, code); err != nil {
				pipelineMutationError(w, err)
				return
			}
		}
		if !hasStage {
			pipelineMutationError(w, fmt.Errorf("project %s has no open stage run to approve", code))
			return
		}
		// Review leg first (human+review / review bindings): the review
		// verdict must exist before the approval and transition legs. A
		// failed review stops here — no approval is filed for an artifact
		// the independent reviewer rejected.
		if stageHasReviewGate(bp, stage) {
			rv, err := s.submitGateReview(r.Context(), bp, stage, proj, req.Artifact, req.Verdict)
			if err != nil {
				pipelineMutationError(w, err)
				return
			}
			if rv != nil && rv.Verdict != "pass" {
				writeJSON(w, http.StatusConflict, map[string]any{"error": reviewFailMessage(*rv), "code": "review_failed", "review": rv})
				return
			}
		}
		// Approval leg(s): every hash-bound approval the stage binds is
		// requested and immediately approved (one atomic handler call,
		// Ruling 4). A stage may bind MORE than one action-bearing gate
		// (S1 binds G1 quote-approve + G1b award) — approving only the
		// first left the second unbound and the transition 502'd after
		// partial success (drill finding BP-10), so file every leg.
		bound := make([]string, 0, len(approvalLegsForStage(stage)))
		for _, leg := range approvalLegsForStage(stage) {
			leadID := projectLeadID(eventsRes.Events)
			path, err := resolveGateArtifact(leg.spec, proj.Code, leadID, req.Artifact)
			// Unpatterned legs (G0 screen-accept) bind to the stage's review
			// artifact — the file factory-ai hashes for the gate — which
			// the daemon writes under the project docs.
			if err != nil && req.Artifact == "" && leg.spec.pattern == "" {
				if p, ok := stageReviewArtifactPath(proj.Code, stage); ok {
					path, err = p, nil
				}
			}
			if err != nil {
				pipelineMutationError(w, err)
				return
			}
			hash, err := fileSHA256(path)
			if err != nil {
				pipelineMutationError(w, err)
				return
			}
			// BP-14: the operator must see WHICH output each approval binds
			// (drill finding: G5a binds delivery-package.md, not the
			// launch-checklist the same stage also outputs; a binding
			// mismatch on the wrong output was a bare "binding mismatch"
			// with no pointer).
			bound = append(bound, fmt.Sprintf("%s -> %s", leg.spec.action, filepath.Base(path)))
			approvalID, err := s.factoryAI.approvalRequest(leg.spec.action, hash, leg.spec.action, proj.ID)
			if err != nil {
				pipelineMutationError(w, err)
				return
			}
			// M3a: operator-entered price on the quote approval card —
			// blank stays the legacy no-price decide (fail-open on blank,
			// the commercial call is the operator's). Only the first leg
			// (the quote approval, G1) carries the operator-entered price.
			var priceOverride *string
			if trimmed := strings.TrimSpace(req.Price); trimmed != "" && leg.id == firstActionGateID(stage) {
				priceOverride = &trimmed
			}
			if _, err := s.factoryAI.approvalDecide(approvalID, "approve", priceOverride); err != nil {
				pipelineMutationError(w, err)
				return
			}
		}
		next := nextStageID(bp.Stages, openStage)
		tr, err := s.factoryAI.projectTransition(proj.ID, next, "gate approved via console")
		if err != nil && strings.Contains(err.Error(), "G5b") {
			// "确认交付" is the operator recording that the customer took
			// the delivery: fill in the draft + acceptance rows G5b wants
			// instead of dead-ending on a gate the inbox can't satisfy.
			if strings.Contains(err.Error(), "no delivery row") {
				if _, derr := s.factoryAI.outboundSend(proj.ID, "email", "delivery-package.md"); derr != nil {
					pipelineMutationError(w, derr)
					return
				}
			}
			if _, aerr := s.factoryAI.outboundAccept(proj.ID); aerr != nil {
				pipelineMutationError(w, aerr)
				return
			}
			tr, err = s.factoryAI.projectTransition(proj.ID, next, "gate approved via console")
		}
		if err != nil {
			// The approval is already committed; the run is now blocked and
			// recoverable by re-approval. Surface, never swallow.
			pipelineMutationError(w, err)
			return
		}
		log.Printf("server: pipeline gate approved project=%s stage=%s -> %s", code, openStage, tr.CurrentStage)
		notice := fmt.Sprintf("gate approved: %s -> %s", openStage, tr.CurrentStage)
		if len(bound) > 0 {
			notice += fmt.Sprintf(" (approval bound to: %s)", strings.Join(bound, ", "))
		}
		out := map[string]any{"ok": true, "notice": notice, "stage": tr.CurrentStage}
		if req.AutoRun {
			if _, ok := bp.stageByID(tr.CurrentStage); ok {
				if _, err := s.factoryAI.runDispatch(proj.ID, tr.CurrentStage); err != nil {
					out["dispatch"] = err.Error()
				} else {
					out["dispatch"] = "dispatched"
				}
			}
		}
		writeJSON(w, http.StatusOK, out)
	case "reject":
		if _, err := s.factoryAI.projectTransition(proj.ID, "reject", "rejected via console gate"); err != nil {
			pipelineMutationError(w, err)
			return
		}
		log.Printf("server: pipeline project rejected code=%s", code)
		// Terminal rejection is irreversible in factory-ai M0 (no requote
		// transition) — the notice must say so (review-wave Important fix).
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"notice": "已打回（项目终止 rejected，不可恢复）",
		})
	case "review":
		if !hasStage {
			var err error
			if openStage, stage, hasStage, err = s.ensureOpenStage(bp, proj, code); err != nil {
				pipelineMutationError(w, err)
				return
			}
		}
		if !hasStage {
			pipelineMutationError(w, fmt.Errorf("project %s has no open stage run to review", code))
			return
		}
		rv, err := s.submitGateReview(r.Context(), bp, stage, proj, req.Artifact, req.Verdict)
		if err != nil {
			pipelineMutationError(w, err)
			return
		}
		out := map[string]any{
			"ok":     true,
			"notice": fmt.Sprintf("review submitted for %s stage %s", code, openStage),
		}
		if rv != nil {
			out["review"] = rv
			if rv.Verdict != "pass" {
				out["notice"] = reviewFailMessage(*rv)
			}
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("unknown action %q (supported: approve, reject, review)", req.Action)})
	}
}

// submitGateReview files the review leg with an auto-picked independent
// reviewer (Ruling 3). Without an explicit verdict from the caller the
// reviewer worker's model actually reviews the artifact (runStageReview) and
// its verdict is filed; the returned record carries the reasons. A reviewer
// that cannot run is an error, never an implicit pass.
func (s *Server) submitGateReview(ctx context.Context, bp *bpConfig, stage bpStage, proj *projectRow, artifact, verdict string) (*stageReview, error) {
	reviewer, err := pickReviewer(bp.Workers, stage.Role)
	if err != nil {
		return nil, err
	}
	name, err := reviewArtifactName(bp, stage, proj.Code, artifact)
	if err != nil {
		return nil, err
	}
	var rv *stageReview
	if verdict == "" {
		// factory-ai evaluates review gates fail-closed across every row for
		// the current artifact hash: once a hash has a fail verdict, it can
		// never pass without producing a new version. Return the recorded
		// failure immediately instead of burning tokens or tripping gate.failed.
		if prev, ok := failedReviewForCurrentArtifact(proj.Code, stage, name); ok {
			return &prev, nil
		}
		got, err := s.runStageReview(ctx, bp, stage, proj, reviewer, name)
		if err != nil {
			return nil, err
		}
		rv, verdict = &got, got.Verdict
	}
	res, err := s.factoryAI.reviewSubmit(proj.ID, stage.ID, name, verdict, reviewer)
	if err != nil {
		return nil, err
	}
	log.Printf("server: pipeline review submitted project=%s stage=%s reviewer=%s family=%s verdict=%s", proj.Code, stage.ID, reviewer, res.ReviewerModelFamily, verdict)
	return rv, nil
}

// nextStageID returns the stage after current in declared order, or
// "archived" when the open run is the last declared stage (factory-ai's
// archive transition).
func nextStageID(stages []bpStage, current string) string {
	for i, st := range stages {
		if st.ID == current {
			if i+1 < len(stages) {
				return stages[i+1].ID
			}
			return "archived"
		}
	}
	return "archived"
}

// handlePipelineProjectAudit passes the project event trail through for the
// task detail pane.
func (s *Server) handlePipelineProjectAudit(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.auditQuery("project", id, 0, 0)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// M1 DISPATCH / OUTBOUND HANDLERS

// resolveProjectByCode maps a project code (ai-XXXX, the console-side task
// id) onto its factory-ai project row; 404 when unknown.
func (s *Server) resolveProjectByCode(code string) (*projectRow, error) {
	projects, err := s.factoryAI.projectList()
	if err != nil {
		return nil, err
	}
	for i := range projects {
		if projects[i].Code == code {
			return &projects[i], nil
		}
	}
	return nil, nil
}

// handlePipelineTaskRun proxies run.dispatch (M1): body {stage}, the route id
// is the project code resolved to the factory-ai project id. The role is
// derived server-side by factory-ai — never sent by the console. Async on the
// daemon: the result is a running run row, completion shows up in run.list.
func (s *Server) handlePipelineTaskRun(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Stage string `json:"stage"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if strings.TrimSpace(req.Stage) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stage is required"})
		return
	}
	code := r.PathValue("id")
	proj, err := s.resolveProjectByCode(code)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	if proj == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("project %q not found in factory-ai", code)})
		return
	}
	res, err := s.factoryAI.runDispatch(proj.ID, req.Stage)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline run dispatched project=%s stage=%s run=%s", code, req.Stage, res.RunID)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineProjectOutbound proxies outbound.send (M1): body {artifact},
// route id is the factory-ai project id (same convention as the audit route).
// Channel defaults to email — the only transport factory-ai M1 renders drafts
// for. Nothing is ever sent: the daemon writes an .eml draft (sent=false).
func (s *Server) handlePipelineProjectOutbound(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Artifact string `json:"artifact"`
		Channel  string `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if strings.TrimSpace(req.Artifact) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "artifact is required"})
		return
	}
	channel := req.Channel
	if channel == "" {
		channel = "email"
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.outboundSend(id, channel, req.Artifact)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline outbound drafted project=%s channel=%s artifact=%s", id, channel, req.Artifact)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineProjectAccept proxies outbound.accept (M1): records customer
// acceptance on the project's latest delivery row. Route id is the factory-ai
// project id; the acceptance record passes through verbatim.
func (s *Server) handlePipelineProjectAccept(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.outboundAccept(id)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline delivery accepted project=%s", id)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineProjectTransmit proxies outbound.transmit (M2): performs the
// real send for the project's latest pending delivery. Route id is the
// factory-ai project id; body is empty. A sent=false/draft_mode=true result is
// the normal sidecar-unavailable fallback and passes through as 200 — the
// browser notice says so; refusal (approval missing, hash drift, duplicate)
// is a daemon RPC error surfaced as 502, fail visible.
func (s *Server) handlePipelineProjectTransmit(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.outboundTransmit(id)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline delivery transmitted project=%s delivery=%s sent=%t draft_mode=%t", id, res.DeliveryID, res.Sent, res.DraftMode)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineProjectResume proxies project.resume (M3a): clears the
// paused overlay of the project's open stage run after a budget cap trip
// (overlay only — projects.status untouched, no auto re-dispatch). Route id
// is the factory-ai project id; body is empty. Refusals (unknown project, run
// not paused, inactive project) are daemon RPC errors surfaced as 502, fail
// visible.
func (s *Server) handlePipelineProjectResume(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.projectResume(id)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline project resumed project=%s stage=%s state=%s", id, res.Stage, res.State)
	writeJSON(w, http.StatusOK, res)
}

// M2 TASK 10: WEEKLY REPORT HANDLERS

// handlePipelineReports proxies report.list — the report ledger rows (id,
// generated_at, sent_at; sent_at empty until the daemon's self-send actually
// completed). Read endpoint: same failure shape as the state snapshot
// (daemon RPC error -> 502, transport failure -> offline envelope 200).
func (s *Server) handlePipelineReports(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	res, err := s.factoryAI.reportList()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineReportGet proxies report.get — one report row plus its
// stored markdown. Treated like a mutation on the failure path (fail
// visible): an unknown id or a drifting stored path is a daemon error
// surfaced as 502, never silently degraded to empty content.
func (s *Server) handlePipelineReportGet(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.reportGet(id)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// M3a TASK 6: PROJECT RETRO

// handlePipelineProjectRetro proxies retro.get — one archived project's
// quote-vs-actual retro. Route id is the factory-ai project id (same
// convention as the audit/outbound routes). Read leg shaped like the reports
// read leg, with one difference: the -32000 business code means "no retro
// for this project" (only archived projects record one) — a clean 404-style
// response for the frontend's "no retro yet" state, never a scary 502.
// Other daemon RPC errors are 502 fail visible; a transport failure is the
// offline envelope 200 (the panel must never show API data for demo data).
func (s *Server) handlePipelineProjectRetro(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.retroGet(id)
	if err != nil {
		var rpcErr *pipelineRPCError
		if !errors.As(err, &rpcErr) {
			log.Printf("server: factory-ai unreachable, serving offline pipeline retro: %v", err)
			writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
			return
		}
		if rpcErr.Code == -32000 {
			log.Printf("server: pipeline retro unavailable project=%s: %v", id, err)
			writeJSON(w, http.StatusNotFound, map[string]string{"error": rpcErr.Message})
			return
		}
		log.Printf("server: factory-ai retro rpc failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": rpcErr.Message})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// M4 TASK 3: PER-SOURCE BROWSE (S0)

// pipelineBrowseLimitDefault / Max bound the operator-facing row cap: absent
// query param = 20, anything above the cap clamps to it, garbage is a 400.
const (
	pipelineBrowseLimitDefault = 20
	pipelineBrowseLimitMax     = 200
)

// handlePipelineSourceBrowse proxies source.browse — one configured source's
// rows (email tab = mailbox messages, other kinds = queue rows). Route id is
// the config source NAME (rpc-sheet §4; the same string the state snapshot
// emits as sources[].id — factory-ai keys its Sources map by name). Read leg
// shaped like the state snapshot: daemon RPC error -> 502 with the daemon
// message, transport failure -> offline envelope 200 (never demo data as API).
func (s *Server) handlePipelineSourceBrowse(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	limit := pipelineBrowseLimitDefault
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be a positive integer"})
			return
		}
		limit = n
	}
	if limit > pipelineBrowseLimitMax {
		limit = pipelineBrowseLimitMax
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.sourceBrowse(id, limit)
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineSourceIngest proxies source.ingest (M4) — promote one mailbox
// message ({uid}) into a lead. Mutation: never degrades — disabled integration,
// bad body and daemon RPC errors all fail visible (400/502), transport failure
// included, so the 录取 button can never look like a silent success.
func (s *Server) handlePipelineSourceIngest(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		UID int64 `json:"uid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.sourceIngest(id, req.UID)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline source ingested source=%s uid=%d lead=%s created=%t", id, req.UID, res.LeadID, res.Created)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineSourceFeedback proxies source.feedback (M4b) — one operator
// markup decision (accept/reject) on a browsed message. Mutation: never
// degrades, same fail-visible contract as ingest.
func (s *Server) handlePipelineSourceFeedback(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		ExternalRef string `json:"external_ref"`
		Decision    string `json:"decision"`
		Snapshot    struct {
			Subject  string `json:"subject"`
			FromAddr string `json:"from_addr"`
			Excerpt  string `json:"excerpt"`
		} `json:"snapshot"`
		Ingest bool `json:"ingest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if req.ExternalRef == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "external_ref must not be empty"})
		return
	}
	if req.Decision != "accept" && req.Decision != "reject" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "decision must be accept or reject"})
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.sourceFeedback(id, req.ExternalRef, req.Decision, sourceFeedbackSnapshot{
		Subject: req.Snapshot.Subject, FromAddr: req.Snapshot.FromAddr, Excerpt: req.Snapshot.Excerpt,
	}, req.Ingest)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline source feedback source=%s ref=%s decision=%s ingest=%t", id, req.ExternalRef, req.Decision, req.Ingest)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineSourceRulesPropose proxies source.rules.propose (M4b read
// leg) — the induced rule proposal for one source. Daemon RPC error -> 502,
// transport failure -> offline envelope 200 (proposal card simply does not
// render).
func (s *Server) handlePipelineSourceRulesPropose(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.sourceRulesPropose(id)
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineSourceRulesApply proxies source.rules.apply (M4b) — write
// the operator-approved rules into the source yaml. Mutation: never
// degrades.
func (s *Server) handlePipelineSourceRulesApply(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Rules []struct {
			Field   string `json:"field"`
			Matches string `json:"matches"`
		} `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if len(req.Rules) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rules must not be empty"})
		return
	}
	id := r.PathValue("id")
	res, err := s.factoryAI.sourceRulesApply(id, req.Rules)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline source rules applied source=%s rules=%d", id, res.Applied)
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineOutboundConfigGet proxies outbound.config.get (Task 9 read
// leg) — the P4 editor payload. Read leg: transport failure -> offline
// envelope 200, daemon error -> 502 via pipelineStateFailure.
func (s *Server) handlePipelineOutboundConfigGet(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	res, err := s.factoryAI.outboundConfigGet()
	if err != nil {
		pipelineStateFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handlePipelineOutboundConfigUpdate proxies outbound.config.update (Task 9
// mutation) — the P4 editor save. Validation lives daemon-side; anything
// that fails surfaces as 400/502, never degraded.
func (s *Server) handlePipelineOutboundConfigUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req outboundConfigResult
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	res, err := s.factoryAI.outboundConfigUpdate(req)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline outbound config updated host=%s port=%d transmit=%v",
		res.SMTPHost, res.SMTPPort, res.Transmit.Enabled)
	writeJSON(w, http.StatusOK, res)
}
