package server

// Pipeline team editor + one-step intake.
//
// Team: a thin proxy over domain-factory team.get / team.update (v0.1.1+). The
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
	"context"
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

	"github.com/dahai80/fusion-console/internal/config"
)

// pipelineStageNames are the display names of the domain-factory seeded stages
// (ledger vocabulary since the 2026-12-29 Option B cut).
var pipelineStageNames = map[string]string{
	"analyzed": "需求筛选", "quote_drafted": "评估报价", "building": "开发",
	"builder_done": "开发完成", "delivery_verification": "验收", "delivered": "交付",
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

type pipelineUserWorker struct {
	Name           string `json:"name"`
	Agent          string `json:"agent"`
	Model          string `json:"model"`
	ProviderID     string `json:"provider_id,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	WorkDir        string `json:"work_dir,omitempty"`
	Installed      bool   `json:"installed"`
}

type pipelineAvailableModel struct {
	ID           string `json:"id"`
	ProviderID   string `json:"provider_id,omitempty"`
	ProviderName string `json:"provider_name,omitempty"`
	IsDefault    bool   `json:"is_default,omitempty"`
	OnStudioGW   bool   `json:"on_studio_gateway"`
}

func (s *Server) executorInstalled(name string) bool {
	cmd := name
	if s.cfg != nil {
		for _, a := range s.cfg.Agent {
			if a.Name == name && strings.TrimSpace(a.Command) != "" {
				cmd = strings.Fields(a.Command)[0]
				break
			}
		}
	}
	if cmd == "" {
		return false
	}
	_, err := exec.LookPath(cmd)
	return err == nil
}

// pipelineMyWorkers returns the user's enabled console workers with resolved
// model, permission mode, work dir and CLI install status so Pipeline team
// roles can pick them directly in the setup wizard and Settings > 团队.
func (s *Server) pipelineMyWorkers() []pipelineUserWorker {
	out := []pipelineUserWorker{}
	if s.cfg == nil {
		return out
	}
	gw := s.studioGatewayProvider()
	for _, wk := range s.cfg.Orchestrator.Workers {
		name := strings.TrimSpace(wk.Name)
		if name == "" || !wk.Enabled {
			continue
		}
		agentName := strings.TrimSpace(wk.Agent)
		st := s.agentSettings(agentName)
		model := strings.TrimSpace(wk.Model)
		if model == "" {
			model = strings.TrimSpace(st.Model)
		}
		provID := strings.TrimSpace(wk.ProviderID)
		if provID == "" {
			provID = strings.TrimSpace(st.ProviderID)
		}
		if model == "" {
			if p, ok := s.providerByID(provID); ok {
				model = strings.TrimSpace(p.DefaultModel())
			} else if gw != nil {
				model = strings.TrimSpace(gw.DefaultModel())
			}
		}
		perm := strings.TrimSpace(wk.PermissionMode)
		if perm == "" {
			perm = strings.TrimSpace(st.PermissionMode)
		}
		out = append(out, pipelineUserWorker{
			Name:           name,
			Agent:          agentName,
			Model:          model,
			ProviderID:     provID,
			PermissionMode: perm,
			WorkDir:        strings.TrimSpace(wk.WorkDir),
			Installed:      s.executorInstalled(agentName),
		})
	}
	return out
}

// pipelineAvailableModels collects models selectable for Pipeline roles. When
// the console has a loopback gateway provider (what agent-studio calls), it
// serves that gateway's configured pool plus any live /v1/models entries;
// otherwise it falls back to all enabled providers so the picker stays useful.
func (s *Server) pipelineAvailableModels(ctx context.Context) []pipelineAvailableModel {
	out := []pipelineAvailableModel{}
	if s.cfg == nil {
		return out
	}
	seen := map[string]bool{}
	add := func(id string, p *config.Provider, isDefault, onStudio bool) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		item := pipelineAvailableModel{ID: id, IsDefault: isDefault, OnStudioGW: onStudio}
		if p != nil {
			item.ProviderID = p.ID
			item.ProviderName = p.Name
		}
		out = append(out, item)
	}
	addProvider := func(p *config.Provider, onStudio bool) {
		def := strings.TrimSpace(p.DefaultModel())
		if def != "" {
			add(def, p, onStudio, onStudio)
		}
		for _, m := range p.Models {
			add(m, p, onStudio && strings.TrimSpace(m) == def, onStudio)
		}
		if s.models != nil {
			if key, err := config.GetAPIKey(providerKeyID(p)); err == nil && strings.TrimSpace(key) != "" {
				fctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				live, ferr := s.models.Fetch(fctx, modelBaseURL(p), key)
				cancel()
				if ferr == nil {
					for _, m := range live {
						add(m, p, onStudio && strings.TrimSpace(m) == def, onStudio)
					}
				}
			}
		}
	}
	if gw := s.studioGatewayProvider(); gw != nil {
		addProvider(gw, true)
		return out
	}
	for i := range s.cfg.Provider {
		p := &s.cfg.Provider[i]
		if !p.Enabled {
			continue
		}
		addProvider(p, false)
	}
	return out
}

// teamWorkersSupportModel reports whether the running domain-factory daemon knows
// the worker.model field (v0.1.4+, which always emits the "model" key).
func teamWorkersSupportModel(team map[string]any) bool {
	raw, ok := team["workers"].([]any)
	if !ok || len(raw) == 0 {
		return true
	}
	first, ok := raw[0].(map[string]any)
	if !ok {
		return true
	}
	_, has := first["model"]
	return has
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
			cmd := ""
			if fields := strings.Fields(a.Command); len(fields) > 0 {
				cmd = fields[0]
			}
			add(a.Name, cmd)
		}
	}
	for _, n := range []string{"claude", "fusion-code", "codex", "opencode"} {
		add(n, n)
	}
	return out
}

// localModelEndpointUp probes the loopback endpoint domain-factory checks before
// every local-only run (default http://127.0.0.1:11432/v1/models).
func localModelEndpointUp() bool {
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := c.Get("http://127.0.0.1:11432/v1/models")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true // domain-factory's probe accepts any HTTP answer (auth is the runner's concern)
}

func (s *Server) handlePipelineTeamGet(w http.ResponseWriter, r *http.Request) {
	var team map[string]any
	if err := s.domainFactory.call("team.get", nil, &team); err != nil {
		var re *pipelineRPCError
		if errors.As(err, &re) && re.Code == -32601 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "Pipeline 引擎版本过旧，不支持团队编辑：请在系统状态里点“修复”升级", "code": "engine_outdated"})
			return
		}
		pipelineMutationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"team":                  team,
		"executors":             s.pipelineExecutors(),
		"my_workers":            s.pipelineMyWorkers(),
		"available_models":      s.pipelineAvailableModels(r.Context()),
		"local_endpoint_up":     localModelEndpointUp(),
		"stage_names":           pipelineStageNames,
		"engine_supports_model": teamWorkersSupportModel(team),
		"studio_supports_model": s.studioSupportsMemberModel(),
	})
}

// handlePipelineTeamUpdate forwards the edited roles verbatim (domain-factory
// validates and rejects unknown fields; its message is surfaced as-is). If an
// older domain-factory daemon rejects the "model" field, empty pins are stripped
// and retried transparently while non-empty pins return a clear upgrade prompt.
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
	if !s.domainFactoryMapsPermModes() {
		normalizePipelinePermissionModes(req.Workers)
	}
	params := map[string]any{"workers": req.Workers}
	if len(req.StageRoles) > 0 {
		params["stage_roles"] = req.StageRoles
	}
	var out map[string]any
	if err := s.domainFactory.call("team.update", params, &out); err != nil {
		var re *pipelineRPCError
		if errors.As(err, &re) && re.Code == -32602 && strings.Contains(re.Message, `unknown field "model"`) {
			hasModel := false
			stripped := make([]map[string]any, 0, len(req.Workers))
			for _, wk := range req.Workers {
				if m, _ := wk["model"].(string); strings.TrimSpace(m) != "" {
					hasModel = true
				}
				cp := make(map[string]any, len(wk))
				for k, v := range wk {
					if k != "model" {
						cp[k] = v
					}
				}
				stripped = append(stripped, cp)
			}
			if hasModel {
				writeJSON(w, http.StatusConflict, map[string]string{
					"error": "Pipeline 引擎版本过旧，暂不支持保存所选模型：请到 设置 › 系统 点「检查并修复」升级引擎后重试",
					"code":  "engine_outdated",
				})
				return
			}
			params["workers"] = stripped
			if err = s.domainFactory.call("team.update", params, &out); err == nil {
				log.Printf("server: pipeline team updated (%d roles, stripped empty model for older engine)", len(req.Workers))
				writeJSON(w, http.StatusOK, map[string]any{"team": out})
				return
			}
		}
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

// pipelineUnsupportedPermModes are Claude-CLI permission names that engines
// before domainFactoryPermMapVersion forward to agent-studio unmapped, where
// teams.register rejects them ("unknown permission mode") and every run
// breaks. Those engines also reject agent-studio's own names, so on an old
// engine the modes are dropped and the role falls back to the default mode.
var pipelineUnsupportedPermModes = map[string]bool{"bypassPermissions": true, "acceptEdits": true}

// domainFactoryMapsPermModes reports whether the configured engine binary (the
// one the daemon is started from) maps those modes itself; unknown = no.
func (s *Server) domainFactoryMapsPermModes() bool {
	if s.cfg == nil {
		return false
	}
	bin := expandSocketPath(strings.TrimSpace(s.cfg.DomainFactory.Binary))
	if bin == "" || !isExecutable(bin) {
		return false
	}
	v := domainFactoryVersionOf(bin)
	return v != "" && versionAtLeast(v, domainFactoryPermMapVersion)
}

func normalizePipelinePermissionModes(workers []map[string]any) {
	for _, wk := range workers {
		if m, _ := wk["permission_mode"].(string); pipelineUnsupportedPermModes[strings.TrimSpace(m)] {
			log.Printf("server: pipeline role %v permission_mode %q unsupported by agent-studio, using default", wk["name"], m)
			delete(wk, "permission_mode")
		}
	}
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
	Dispatch  string `json:"dispatch,omitempty"` // set only when the first-stage transition fails (error text)
}

func (s *Server) handlePipelineIntake(w http.ResponseWriter, r *http.Request) {
	if !s.domainFactoryEnabled() {
		pipelineMutationError(w, errors.New("domain-factory integration is not enabled"))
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
	lead, err := s.domainFactory.leadCreate(source, ref, title, text, nil)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	out := pipelineIntakeOut{LeadID: lead.ID, Title: title, Duplicate: !lead.Created}
	// A lead that already has a project is a duplicate submission: point at
	// the existing project instead of failing project.create.
	if projects, err := s.domainFactory.projectList(); err == nil {
		for _, p := range projects {
			if p.LeadID == lead.ID {
				out.ProjectID, out.Code, out.Duplicate = p.ID, p.Code, true
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
	}
	proj, err := s.domainFactory.projectCreate(lead.ID)
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	out.ProjectID, out.Code = proj.ID, proj.Code
	first := "analyzed"
	if raw, err := s.domainFactory.configGet(); err == nil {
		if bp := parseBPConfig(raw); bp != nil && len(bp.Stages) > 0 {
			first = bp.Stages[0].ID
		}
	}
	if _, err := s.domainFactory.projectTransition(proj.ID, first, "intake: start first stage"); err != nil {
		out.Dispatch = "立项成功，但启动第一阶段失败：" + err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Stage, out.StageName = first, pipelineStageName(first)
	// Run dispatch retired (2026-12-29): the cowork factory_ring triggers
	// stage execution against agent-studio; the console intake only opens
	// the ledger project and starts its first stage.
	log.Printf("server: pipeline intake lead=%s project=%s code=%s stage=%s", lead.ID, proj.ID, proj.Code, first)
	writeJSON(w, http.StatusOK, out)
}
