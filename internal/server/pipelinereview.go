package server

// Pipeline review leg + stage trace.
//
// domain-factory's review gates take a verdict from an independent reviewer
// (review.submit enforces a different model family than the producer) but
// do not run the reviewer themselves — the caller does. The console used to
// file every review as a hardcoded "pass" under the picked reviewer's name,
// so a stage whose artifact was "i have nothing to add" or "cannot read the
// input file" sailed through its review gate. runStageReview makes the
// review real: the reviewer worker's model reads the stage inputs and the
// artifact and returns pass/fail with the concrete problems, and that verdict
// is what gets filed. The record is kept so the drawer can show why.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/chat"
	"github.com/dahai80/fusion-console/internal/config"
)

// stageReview is one reviewer-model verdict on one stage artifact version.
type stageReview struct {
	Stage    string   `json:"stage"`
	Artifact string   `json:"artifact"`
	Verdict  string   `json:"verdict"` // pass | fail
	Summary  string   `json:"summary"`
	Issues   []string `json:"issues,omitempty"`
	Reviewer string   `json:"reviewer"`
	Model    string   `json:"model"`
	Hash     string   `json:"hash"`
	At       string   `json:"at"`
}

const (
	reviewArtifactCap = 24 << 10
	reviewInputCap    = 12 << 10
	reviewTimeout     = 5 * time.Minute
)

// pipelineReviewChat sends one system+user exchange to model through the
// enabled gateway provider and returns the reply text. A var so tests can
// stand in for the model.
var pipelineReviewChat = func(s *Server, ctx context.Context, model, system, user string) (string, error) {
	prov, ok := s.reviewProvider(model)
	if !ok {
		return "", fmt.Errorf("没有能调用评审模型 %s 的模型来源：在 Models 页启用一个提供它的网关", model)
	}
	provider, err := buildProvider(prov)
	if err != nil {
		return "", err
	}
	apiKey, err := s.resolveProviderKey(ctx, prov)
	if err != nil {
		return "", fmt.Errorf("resolve api key: %v", err)
	}
	if model == "" {
		model = prov.DefaultModel()
	}
	ch, err := provider.ChatStream(ctx, model, apiKey, []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	})
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range ch {
		switch ev.Type {
		case chat.EventDelta:
			out.WriteString(ev.Text)
		case chat.EventError:
			return "", fmt.Errorf("评审模型 %s 出错：%s", model, ev.Text)
		}
	}
	return out.String(), nil
}

// reviewProvider picks the enabled provider that serves model — preferring
// the local fusion-gateway, the same route the pipeline members use — then
// any gateway-type provider, then the console brain provider. An empty model
// takes the first of those that exists.
func (s *Server) reviewProvider(model string) (*config.Provider, bool) {
	var offers *config.Provider
	for i := range s.cfg.Provider {
		p := &s.cfg.Provider[i]
		if !p.Enabled || (model != "" && p.Model != model && !containsStr(p.Models, model)) {
			continue
		}
		if p.Type == config.ProviderGateway || strings.HasPrefix(strings.TrimRight(p.BaseURL, "/"), defaultGatewayBase()) {
			return p, true
		}
		if offers == nil {
			offers = p
		}
	}
	if offers != nil {
		return offers, true
	}
	if model != "" {
		return nil, false
	}
	if p, ok := s.firstGatewayProvider(); ok {
		return p, true
	}
	if p, _, err := s.feedbackBrainProvider(); err == nil {
		return p, true
	}
	return nil, false
}

func containsStr(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

const stageReviewPrompt = `你是外包交付流水线的独立评审员。判断一个阶段写出的文件是不是这个阶段真正的交付物。
通过（pass）：文件实际完成了该阶段要求的产出，内容以给出的输入材料为依据。
不通过（fail）：拒答或敷衍（如“nothing to add”）；索要材料、声称读不到文件或没有权限；占位文字、空泛套话或只复述任务；缺少要求的产出；与输入矛盾，或凭空编造输入里没有的关键事实（价格、工期、需求）。
只回复一个 JSON 对象，不要代码块：{"verdict":"pass|fail","summary":"一句话结论","issues":["具体问题，每条一句"]}
通过时 issues 可以为空。用中文。`

// runStageReview has the reviewer worker's model judge the stage artifact
// against the stage inputs. An unreachable model or an unparseable reply is
// an error — never a pass.
func (s *Server) runStageReview(ctx context.Context, bp *bpConfig, stage bpStage, proj *projectRow, reviewer, artifact string) (stageReview, error) {
	docs := filepath.Join(domainFactoryConfigRoot(), proj.Code, "docs")
	path, ok := docFilePath(docs, artifact)
	if !ok {
		if p, found := stageReviewArtifactPath(proj.Code, stage); found {
			path, ok = p, true
		}
	}
	if !ok {
		return stageReview{}, fmt.Errorf("评审对象 %s 还没写出（%s）", artifact, docs)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return stageReview{}, err
	}
	hash, err := fileSHA256(path)
	if err != nil {
		return stageReview{}, err
	}
	var user strings.Builder
	fmt.Fprintf(&user, "阶段 %s，要求的产出：%s\n\n", stage.ID, strings.Join(stage.Outputs, "、"))
	for _, in := range stage.Inputs {
		if p, ok := docFilePath(docs, in); ok {
			if data, err := os.ReadFile(p); err == nil {
				fmt.Fprintf(&user, "=== 输入 %s ===\n%s\n\n", in, clip(string(data), reviewInputCap))
				continue
			}
		}
		fmt.Fprintf(&user, "=== 输入 %s ===\n（不存在）\n\n", in)
	}
	fmt.Fprintf(&user, "=== 待评审的产出 %s ===\n%s\n", filepath.Base(path), clip(string(body), reviewArtifactCap))

	model := workerModel(bp.Workers, reviewer)
	cctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	reply, err := pipelineReviewChat(s, cctx, model, stageReviewPrompt, user.String())
	if err != nil {
		return stageReview{}, fmt.Errorf("评审没跑成：%w", err)
	}
	rv, err := parseStageReview(reply)
	if err != nil {
		return stageReview{}, err
	}
	rv.Stage, rv.Artifact, rv.Reviewer, rv.Model, rv.Hash = stage.ID, filepath.Base(path), reviewer, model, hash
	rv.At = time.Now().UTC().Format(time.RFC3339)
	if err := saveStageReview(proj.Code, rv); err != nil {
		return stageReview{}, err
	}
	return rv, nil
}

// parseStageReview extracts the verdict object; anything but an explicit
// pass/fail is an error.
func parseStageReview(reply string) (stageReview, error) {
	lo, hi := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	var rv stageReview
	if lo < 0 || hi <= lo || json.Unmarshal([]byte(reply[lo:hi+1]), &rv) != nil {
		return stageReview{}, fmt.Errorf("评审模型没有给出结论：%s", clip(strings.TrimSpace(reply), 200))
	}
	rv.Verdict = strings.ToLower(strings.TrimSpace(rv.Verdict))
	if rv.Verdict != "pass" && rv.Verdict != "fail" {
		return stageReview{}, fmt.Errorf("评审结论 %q 不是 pass/fail", rv.Verdict)
	}
	rv.Summary = strings.TrimSpace(rv.Summary)
	return rv, nil
}

// failedReviewForCurrentArtifact reports whether the stage's current on-disk
// review artifact already has a recorded fail verdict for the exact same hash.
func failedReviewForCurrentArtifact(code string, stage bpStage, artifact string) (stageReview, bool) {
	prev, ok := loadStageReviews(code)[stage.ID]
	if !ok || prev.Verdict != "fail" || prev.Hash == "" {
		return stageReview{}, false
	}
	docs := filepath.Join(domainFactoryConfigRoot(), code, "docs")
	path, ok := docFilePath(docs, artifact)
	if !ok {
		path, ok = stageReviewArtifactPath(code, stage)
	}
	if !ok {
		return stageReview{}, false
	}
	hash, err := fileSHA256(path)
	if err != nil || hash != prev.Hash {
		return stageReview{}, false
	}
	return prev, true
}

// reviewFailMessage is the one-line reason a failed review blocks the gate.
func reviewFailMessage(rv stageReview) string {
	msg := "评审没通过：" + rv.Summary
	if len(rv.Issues) > 0 {
		msg += "（" + strings.Join(rv.Issues, "；") + "）"
	}
	return msg
}

func workerModel(workers []bpWorker, name string) string {
	for _, w := range workers {
		if w.Name == name {
			return w.Model
		}
	}
	return ""
}

// docFilePath resolves a declared artifact name inside the project docs dir,
// with or without the .md suffix. Unsafe names never resolve.
func docFilePath(docs, name string) (string, bool) {
	if name == "" || strings.ContainsAny(name, "/\\*") || strings.HasPrefix(name, ".") {
		return "", false
	}
	for _, cand := range []string{name, name + ".md"} {
		p := filepath.Join(docs, cand)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 { // keep UTF-8 whole
		cut--
	}
	return s[:cut] + "\n…（已截断）"
}

func stageReviewDir(code string) string {
	return filepath.Join(config.DefaultDir(), "pipeline-reviews", code)
}

func saveStageReview(code string, rv stageReview) error {
	if !safeSegment(code) || !safeSegment(rv.Stage) {
		return fmt.Errorf("unsafe review key %s/%s", code, rv.Stage)
	}
	dir := stageReviewDir(code)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(rv, "", "  ")
	tmp := filepath.Join(dir, rv.Stage+".json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, rv.Stage+".json"))
}

func loadStageReviews(code string) map[string]stageReview {
	out := map[string]stageReview{}
	if !safeSegment(code) {
		return out
	}
	entries, _ := os.ReadDir(stageReviewDir(code))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(stageReviewDir(code), e.Name()))
		if err != nil {
			continue
		}
		var rv stageReview
		if json.Unmarshal(data, &rv) == nil && rv.Stage != "" {
			out[rv.Stage] = rv
		}
	}
	return out
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func safeSegment(s string) bool {
	return s != "" && !strings.ContainsAny(s, "/\\") && !strings.HasPrefix(s, ".")
}

// STAGE TRACE — what each stage's member actually read.

type stageRead struct {
	Tool string `json:"tool"`
	Path string `json:"path"`
	OK   bool   `json:"ok"`
}

type stageTrace struct {
	Inputs  []string     `json:"inputs"`
	Outputs []string     `json:"outputs"`
	Review  *stageReview `json:"review,omitempty"`
	Reads   []stageRead  `json:"reads"`
	// Current is false when the review judged an earlier version of the
	// artifact (the stage was redone since).
	Current bool `json:"current"`
}

// studioHome and trajectoryDir are vars so tests can point at temp trees.
var (
	studioHome    = func() string { return filepath.Join(os.Getenv("HOME"), ".fusion-agent-studio") }
	trajectoryDir = func() string { return filepath.Join(os.Getenv("HOME"), ".fusion", "trajectories", "agent-studio") }
)

const maxStageReads = 40

// stageReads returns the file tool calls of the latest member run for
// task <projectID>-<stage>: the run stream gives the member and the run
// window, the studio trajectory recorded in that window holds the calls.
// nil = no trajectory found (unknown); an empty non-nil slice = the member
// ran and opened no file.
func stageReads(projectID, stage string) []stageRead {
	runDir := filepath.Join(studioHome(), "teams", "domain-factory", "runs", projectID+"-"+stage)
	member, start, end, ok := latestRunWindow(runDir)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(trajectoryDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		ms, err := strconv.ParseInt(strings.SplitN(e.Name(), "_", 2)[0], 10, 64)
		if err == nil && ms >= start-2000 && ms <= end {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		if reads, mine := trajectoryReads(filepath.Join(trajectoryDir(), n), member); mine {
			if reads == nil {
				reads = []stageRead{}
			}
			return reads
		}
	}
	return nil
}

// latestRunWindow reads the highest-numbered attempt stream and returns its
// member plus start/end in unix milliseconds.
func latestRunWindow(dir string) (string, int64, int64, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, 0, false
	}
	best, bestN := "", -1
	for _, e := range entries {
		n, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".jsonl"))
		if err == nil && strings.HasSuffix(e.Name(), ".jsonl") && n > bestN {
			best, bestN = e.Name(), n
		}
	}
	if best == "" {
		return "", 0, 0, false
	}
	f, err := os.Open(filepath.Join(dir, best))
	if err != nil {
		return "", 0, 0, false
	}
	defer f.Close()
	var member string
	var start, end float64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var ev struct {
			TS      float64        `json:"ts"`
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "run_started":
			start, member = ev.TS, bpStr(ev.Payload, "member")
		case "run_finished":
			end = ev.TS
		}
	}
	if start == 0 || member == "" {
		return "", 0, 0, false
	}
	if end == 0 {
		end = float64(time.Now().Unix())
	}
	return member, int64(start * 1000), int64(end * 1000), true
}

// trajectoryReads collects the file tool calls in one trajectory file and
// whether the file belongs to member (node sub:<member>).
func trajectoryReads(path, member string) ([]stageRead, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	mine := false
	var reads []stageRead
	idx := map[string]int{} // tool_call event id -> reads index
	for sc.Scan() {
		var ev struct {
			Event   string `json:"event"`
			NodeID  string `json:"node_id"`
			Payload struct {
				Args     map[string]any `json:"args"`
				Content  string         `json:"content"`
				EventID  string         `json:"event_id"`
				Name     string         `json:"name"`
				ParentID string         `json:"parent_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.NodeID == "sub:"+member {
			mine = true
		}
		switch ev.Event {
		case "tool_call":
			if !strings.HasPrefix(ev.Payload.Name, "file_") || len(reads) >= maxStageReads {
				continue
			}
			p, _ := ev.Payload.Args["path"].(string)
			if pat, _ := ev.Payload.Args["pattern"].(string); pat != "" {
				p = strings.TrimRight(p, "/") + "/" + pat
			}
			idx[ev.Payload.EventID] = len(reads)
			reads = append(reads, stageRead{Tool: ev.Payload.Name, Path: p})
		case "tool_result":
			if i, ok := idx[ev.Payload.ParentID]; ok {
				reads[i].OK = !strings.HasPrefix(ev.Payload.Content, "Error")
			}
		}
	}
	return reads, mine
}

// handlePipelineTrace: GET /api/pipeline/task/{id}/trace — per stage, the
// reviewer verdict (with whether it judged the current artifact) and the
// files the member read.
func (s *Server) handlePipelineTrace(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("id")
	if !safeSegment(code) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad project code"})
		return
	}
	projects, err := s.domainFactory.projectList()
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
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("project %q not found", code)})
		return
	}
	cfgRaw, err := s.domainFactory.configGet()
	if err != nil {
		pipelineMutationError(w, err)
		return
	}
	bp := parseBPConfig(cfgRaw)
	reviews := loadStageReviews(code)
	docs := filepath.Join(domainFactoryConfigRoot(), code, "docs")
	out := map[string]stageTrace{}
	for _, st := range bp.Stages {
		tr := stageTrace{Inputs: nonNil(st.Inputs), Outputs: nonNil(st.Outputs), Reads: stageReads(proj.ID, st.ID)}
		if rv, ok := reviews[st.ID]; ok {
			rv := rv
			tr.Review = &rv
			if p, ok := docFilePath(docs, strings.TrimSuffix(rv.Artifact, ".md")); ok {
				if h, err := fileSHA256(p); err == nil {
					tr.Current = h == rv.Hash
				}
			}
		}
		out[st.ID] = tr
	}
	writeJSON(w, http.StatusOK, map[string]any{"stages": out})
}
