package server

// Pipeline team editor + one-step intake.
//
// Team: a thin proxy over factory-ai team.get / team.update (v0.1.1+). The
// console adds what only it knows: which executor CLIs are installed on this
// machine and whether the local model endpoint answers — so the page can
// pre-fill a team that will actually run here instead of one that fails on
// its first dispatch.
//
// Intake: one text box replaces lead -> screen -> project. The console
// derives the title, creates the lead (idempotent on a content hash, so a
// double submit or a re-paste merges instead of duplicating), opens the
// project, starts the first stage and dispatches its role.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

// pipelineStageNames are the display names of the factory-ai seeded stages.
var pipelineStageNames = map[string]string{
	"S0": "需求筛选", "S1": "评估报价", "S2": "交付计划", "S3": "开发", "S4": "验收", "S5": "交付",
}

func pipelineStageName(id string) string {
	if n, ok := pipelineStageNames[id]; ok {
		return n
	}
	return id
}

type pipelineExecutor struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
}

// pipelineExecutors lists the agent CLIs the console knows, marking which
// resolve on PATH. Unknown CLIs typed by the user stay allowed (team.yaml
// accepts any cli string); this list only drives the picker and defaults.
func (s *Server) pipelineExecutors() []pipelineExecutor {
	seen := map[string]bool{}
	out := []pipelineExecutor{}
	add := func(name, command string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		if command == "" {
			command = name
		}
		_, err := exec.LookPath(command)
		out = append(out, pipelineExecutor{Name: name, Installed: err == nil})
	}
	if s.cfg != nil {
		for _, a := range s.cfg.Agent {
			add(a.Name, strings.Fields(a.Command + " ")[0])
		}
	}
	for _, n := range []string{"claude", "fusion-code", "codex", "opencode"} {
		add(n, n)
	}
	return out
}

// localModelEndpointUp probes the loopback endpoint factory-ai checks before
// every local-only run (default http://127.0.0.1:11432/v1/models).
func localModelEndpointUp() bool {
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := c.Get("http://127.0.0.1:11432/v1/models")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true // factory-ai's probe accepts any HTTP answer (auth is the runner's concern)
}

func (s *Server) handlePipelineTeamGet(w http.ResponseWriter, r *http.Request) {
	var team map[string]any
	if err := s.factoryAI.call("team.get", nil, &team); err != nil {
		var re *pipelineRPCError
		if errors.As(err, &re) && re.Code == -32601 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "Pipeline 引擎版本过旧，不支持团队编辑：请在系统状态里点“修复”升级", "code": "engine_outdated"})
			return
		}
		pipelineMutationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"team":              team,
		"executors":         s.pipelineExecutors(),
		"local_endpoint_up": localModelEndpointUp(),
		"stage_names":       pipelineStageNames,
	})
}

// handlePipelineTeamUpdate forwards the edited roles verbatim (factory-ai
// validates and rejects unknown fields; its message is surfaced as-is).
func (s *Server) handlePipelineTeamUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Workers    []map[string]any  `json:"workers"`
		StageRoles map[string]string `json:"stage_roles"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if len(req.Workers) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "至少需要一个角色"})
		return
	}
	params := map[string]any{"workers": req.Workers}
	if len(req.StageRoles) > 0 {
		params["stage_roles"] = req.StageRoles
	}
	var out map[string]any
	if err := s.factoryAI.call("team.update", params, &out); err != nil {
		var re *pipelineRPCError
		if errors.As(err, &re) && (re.Code == -32602 || re.Code == -32000) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": re.Message})
			return
		}
		pipelineMutationError(w, err)
		return
	}
	log.Printf("server: pipeline team updated (%d roles)", len(req.Workers))
	writeJSON(w, http.StatusOK, map[string]any{"team": out})
}

// deriveLeadTitle picks a short title from free text: the first non-empty
// line, cut at the first sentence end, capped at 30 runes.
func deriveLeadTitle(text string) string {
	line := ""
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#>*-• \t"))
		if l != "" {
			line = l
			break
		}
	}
	if line == "" {
		return "未命名需求"
	}
	// Cut at the earliest sentence/heading boundary that leaves a usable
	// title ("会员小程序：需要积分…" -> "会员小程序").
	cut := -1
	for _, sep := range []string{"。", "！", "？", "；", "：", ". ", "! ", "? ", ": ", "; "} {
		if i := strings.Index(line, sep); i > 0 && utf8.RuneCountInString(line[:i]) >= 2 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut > 0 {
		line = line[:cut]
	}
	line = strings.TrimRight(line, "，,：:。.")
	if utf8.RuneCountInString(line) > 30 {
		r := []rune(line)
		line = string(r[:30]) + "…"
	}
	return line
}

type pipelineIntakeOut struct {
	LeadID    string `json:"lead_id"`
	ProjectID string `json:"project_id,omitempty"`
	Code      string `json:"code,omitempty"`
	Title     string `json:"title"`
	Duplicate bool   `json:"duplicate"`
	Stage     string `json:"stage,omitempty"`
	StageName string `json:"stage_name,omitempty"`
	Dispatch  string `json:"dispatch,omitempty"` // dispatched | skipped | error text
}

func (s *Server) handlePipelineIntake(w http.ResponseWriter, r *http.Request) {
	if !s.factoryAIEnabled() {
		pipelineMutationError(w, errors.New("factory-ai integration is not enabled"))
		return
	}
	var req struct {
		Text   string `json:"text"`
		Title  string `json:"title"`
		Source string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "需求内容不能为空"})
		return
	}
	source := req.Source
	switch source {
	case "manual", "upload", "email", "platform":
	default:
		source = "manual"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = deriveLeadTitle(text)
	}
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(text), " ")))
	ref := "console:" + hex.EncodeToString(sum[:8])
	lead, err := s.factoryAI.leadCreate(source, ref, title, text, nil)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	out := pipelineIntakeOut{LeadID: lead.ID, Title: title, Duplicate: !lead.Created}
	// A lead that already has a project is a duplicate submission: point at
	// the existing project instead of failing project.create.
	if projects, err := s.factoryAI.projectList(); err == nil {
		for _, p := range projects {
			if p.LeadID == lead.ID {
				out.ProjectID, out.Code, out.Duplicate = p.ID, p.Code, true
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
	}
	proj, err := s.factoryAI.projectCreate(lead.ID)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	out.ProjectID, out.Code = proj.ID, proj.Code
	first := "S0"
	if raw, err := s.factoryAI.configGet(); err == nil {
		if bp := parseBPConfig(raw); bp != nil && len(bp.Stages) > 0 {
			first = bp.Stages[0].ID
		}
	}
	if _, err := s.factoryAI.projectTransition(proj.ID, first, "intake: start first stage"); err != nil {
		out.Dispatch = "立项成功，但启动第一阶段失败：" + err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Stage, out.StageName = first, pipelineStageName(first)
	if _, err := s.factoryAI.runDispatch(proj.ID, first); err != nil {
		out.Dispatch = "AI 派工失败：" + err.Error()
	} else {
		out.Dispatch = "dispatched"
	}
	log.Printf("server: pipeline intake lead=%s project=%s code=%s dispatch=%s", lead.ID, proj.ID, proj.Code, out.Dispatch)
	writeJSON(w, http.StatusOK, out)
}
