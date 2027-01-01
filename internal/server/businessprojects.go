package server

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// businessStages is the full stage vocabulary of the freelancer business
// pipeline. Pre-bid stages (scouted/analyzed/quote_drafted) stay derivable
// from legacy artifacts; post-bid stages live only in project.json.
var businessStages = []string{
	"scouted", "analyzed", "quote_drafted",
	"bid_submitted", "awarded", "building", "builder_done",
	"accepted", "delivery_verification", "delivered", "closed", "rejected",
}

func businessStageValid(stage string) bool {
	for _, s := range businessStages {
		if s == stage {
			return true
		}
	}
	return false
}

// businessProjectState is the per-project stage record stored as
// project.json inside the project work directory.
type businessProjectState struct {
	CanonicalID string `json:"canonical_id"`
	Stage       string `json:"stage"`
	DirName     string `json:"dir_name"`
	UpdatedAt   string `json:"updated_at"`
}

// businessSecretKeyRe matches payload keys that must never reach the audit
// trail (tokens, auth codes, keys, passwords, cookies).
// businessSecretKeyRe matches payload keys that must never reach the audit
// log. "token"/"key" match only as standalone or secret-style keys
// (api_token, auth_token) so usage accounting keys like tokens_in survive.
var businessSecretKeyRe = regexp.MustCompile(`(?i)auth|key|password|cookie|api_token|access_token|refresh_token|(^|_)token($|_)`)

// projectRoot returns the base directory holding all freelancer project
// work directories. Living under the ~/fusion/business repo root keeps
// project outputs alongside the operator's other business projects.
func projectRoot(baseDir string) string {
	return filepath.Join(baseDir, "projects")
}

func slugifyTitle(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = true
		} else if dash {
			b.WriteByte('-')
			dash = false
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	return slug
}

// projectDirName builds the human-readable work directory name:
// freelancer_<id>_<slug>. Identity truth stays in project.json; the name
// is a convenience label only.
func projectDirName(canonicalID, title string) string {
	safe := businessCanonicalSafe(canonicalID)
	if safe == "" {
		return ""
	}
	name := safe
	if slug := slugifyTitle(title); slug != "" {
		name += "_" + slug
	}
	return name
}

var businessProjectSubdirs = []string{
	"scout", "analyst", "bidder", "bid", "award", "builder", "acceptor", "delivery",
}

// ensureBusinessProject creates (idempotently) the per-project work
// directory with role subdirs and project.json, returning the dir path.
// initialStage seeds a NEW project.json only; existing projects keep their
// recorded stage so a mid-flight directory creation can never reset stage
// truth. Callers pass the lead's currently verified stage.
func (s *Server) ensureBusinessProject(canonicalID, title, initialStage string) (string, error) {
	if !businessStageValid(initialStage) {
		return "", fmt.Errorf("invalid initial stage %q", initialStage)
	}
	name := projectDirName(canonicalID, title)
	if name == "" {
		return "", fmt.Errorf("invalid canonical id %q", canonicalID)
	}
	root := projectRoot(s.cfg.Server.DataDir)
	dir := filepath.Join(root, name)
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing symlinked project dir %s", dir)
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("project path is not a directory: %s", dir)
		}
		if _, err := os.Stat(filepath.Join(dir, "project.json")); err != nil {
			return "", fmt.Errorf("existing directory %s is not a project dir (missing project.json)", dir)
		}
	} else {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create project dir: %w", err)
		}
	}
	for _, sub := range businessProjectSubdirs {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return "", fmt.Errorf("create subdir %s: %w", sub, err)
		}
	}
	pj := filepath.Join(dir, "project.json")
	if _, err := os.Stat(pj); err != nil {
		st := businessProjectState{
			CanonicalID: canonicalID,
			Stage:       initialStage,
			DirName:     name,
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		if err := writeBusinessProjectStateAtomic(pj, st); err != nil {
			return "", fmt.Errorf("write project.json: %w", err)
		}
		if err := s.appendBusinessEvent(dir, "project_created", map[string]any{
			"canonical_id": canonicalID,
			"dir_name":     name,
		}); err != nil {
			log.Printf("server: business event append failed dir=%s err=%v", dir, err)
		}
	}
	// First access migrates legacy console-data artifacts into the work
	// directory (idempotent via the migrated_from marker).
	if _, err := s.migrateBusinessLegacy(canonicalID); err != nil {
		log.Printf("server: business legacy migration failed canonical=%s err=%v", canonicalID, err)
	}
	return dir, nil
}

var writeBusinessProjectStateAtomicForTest = writeBusinessProjectStateAtomic

func writeBusinessProjectStateAtomic(path string, st businessProjectState) error {
	data, err := json.MarshalIndent(st, "", "    ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readBusinessProjectStage reads the stage recorded for canonicalID from its
// project.json. found=false when no project dir exists for the id yet.
func (s *Server) readBusinessProjectStage(canonicalID string) (string, bool, error) {
	stage, _, found, err := s.readBusinessProjectRecord(canonicalID)
	return stage, found, err
}

// readBusinessProjectRecord returns the stage and on-disk directory name
// recorded for canonicalID in its project.json.
func (s *Server) readBusinessProjectRecord(canonicalID string) (stage, dirName string, found bool, err error) {
	return readBusinessProjectRecordIn(projectRoot(s.cfg.Server.DataDir), canonicalID)
}

// readBusinessProjectRecordIn scans every project work directory under root
// for the project.json matching canonicalID.
func readBusinessProjectRecordIn(root, canonicalID string) (stage, dirName string, found bool, err error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, e.Name(), "project.json"))
		if err != nil {
			continue
		}
		var st businessProjectState
		if err := json.Unmarshal(data, &st); err != nil {
			log.Printf("server: business project.json unreadable dir=%s err=%v", e.Name(), err)
			continue
		}
		if st.CanonicalID == canonicalID {
			return st.Stage, st.DirName, true, nil
		}
	}
	return "", "", false, nil
}

// loadBusinessProjectStages reads every project.json under root once into a
// canonical-id keyed map, so the lead projection can annotate 1117 leads with
// in-memory lookups instead of 1117 directory scans.
func loadBusinessProjectStages(root string) map[string]businessProjectState {
	stages := map[string]businessProjectState{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return stages
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, e.Name(), "project.json"))
		if err != nil {
			continue
		}
		var st businessProjectState
		if err := json.Unmarshal(data, &st); err != nil {
			log.Printf("server: business project.json unreadable dir=%s err=%v", e.Name(), err)
			continue
		}
		if st.CanonicalID != "" {
			stages[st.CanonicalID] = st
		}
	}
	return stages
}

// setBusinessProjectStage atomically records the new stage and appends an
// audit event. Callers own stage-transition rules; this only persists.
func (s *Server) setBusinessProjectStage(canonicalID, dir, stage string) error {
	if !businessStageValid(stage) {
		return fmt.Errorf("invalid stage %q", stage)
	}
	pj := filepath.Join(dir, "project.json")
	var st businessProjectState
	if data, err := os.ReadFile(pj); err == nil {
		if err := json.Unmarshal(data, &st); err != nil {
			return fmt.Errorf("project.json unreadable: %w", err)
		}
	}
	from := st.Stage
	st.CanonicalID = canonicalID
	st.Stage = stage
	st.DirName = filepath.Base(dir)
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := writeBusinessProjectStateAtomicForTest(pj, st); err != nil {
		return err
	}
	// Daemon mode: the lead_stage_state table is the stage authority, and
	// the builder/acceptor stage guards read it daemon-first. Mirror the
	// builder-side advances or every real run stalls on a stale stage
	// (quote_drafted/rejected already mirror at their call sites).
	if s.domainFactory != nil && s.domainFactory.cfg.DomainFactory.Enabled {
		switch stage {
		case "building", "builder_done", "accepted":
			if err := s.domainFactory.stagePut(canonicalID, stage, nil, nil, nil); err != nil {
				return fmt.Errorf("daemon stage mirror: %w", err)
			}
		}
	}
	return s.appendBusinessEvent(dir, "stage", map[string]any{
		"canonical_id": canonicalID,
		"from":         from,
		"to":           stage,
		"actor":        "console",
	})
}

// redactBusinessValue recursively drops map keys that look like secrets at
// any depth, so nested payloads cannot leak into the audit trail.
func redactBusinessValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if businessSecretKeyRe.MatchString(k) {
				continue
			}
			out[k] = redactBusinessValue(val)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, val := range typed {
			out[i] = redactBusinessValue(val)
		}
		return out
	default:
		return v
	}
}

// appendBusinessEvent adds one redacted JSON line to the project audit
// trail. Secret-looking keys are dropped entirely at any depth, never
// written.
func (s *Server) appendBusinessEvent(dir, action string, payload map[string]any) error {
	event := map[string]any{
		"ts":     time.Now().UTC().Format(time.RFC3339),
		"action": action,
	}
	for k, v := range payload {
		if businessSecretKeyRe.MatchString(k) {
			continue
		}
		event[k] = redactBusinessValue(v)
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

// migrateBusinessLegacy copies (never moves) the legacy console-data
// artifacts for a lead into its project work directory: live analysis into
// analyst/v001, live quote into bidder/v001, and each history version tree
// into the next analyst/bidder version slots. Idempotent via a
// migrated_from marker recorded in project.json. Legacy files stay in place
// during the grace period. Returns "" when there is nothing to migrate.
func (s *Server) migrateBusinessLegacy(canonicalID string) (string, error) {
	dir, ok := findBusinessProjectDir(s.cfg.Server.DataDir, canonicalID)
	if !ok {
		return "", nil
	}
	pj := filepath.Join(dir, "project.json")
	if data, err := os.ReadFile(pj); err == nil && strings.Contains(string(data), "migrated_from") {
		return dir, nil // already migrated
	}
	base, ok := businessArtifactBasename(canonicalID)
	if !ok {
		base = businessCanonicalSafe(canonicalID)
	}
	legacyRoot := filepath.Join(s.cfg.Server.DataDir, "business-team")
	migrated := []string{}

	analysisPath, quotePath := businessLiveArtifactPaths(s.cfg.Server.DataDir, canonicalID)
	{
		if _, err := os.Stat(analysisPath); err == nil {
			if err := copyFileLegacy(analysisPath, filepath.Join(dir, "analyst", "v001", "analysis.json")); err != nil {
				return "", err
			}
			migrated = append(migrated, "analysis")
		}
		if _, err := os.Stat(quotePath); err == nil {
			if err := copyFileLegacy(quotePath, filepath.Join(dir, "bidder", "v001", "quote.json")); err != nil {
				return "", err
			}
			migrated = append(migrated, "quote")
		}
	}
	historyRoot := filepath.Join(legacyRoot, "history", base)
	if entries, err := os.ReadDir(historyRoot); err == nil {
		// History versions land after the live artifact slots: analyst v002+.
		next := 2
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			for _, artifact := range []string{"analysis.json", "quote.json"} {
				src := filepath.Join(historyRoot, e.Name(), artifact)
				if _, err := os.Stat(src); err != nil {
					continue
				}
				role := "analyst"
				name := "analysis.json"
				if artifact == "quote.json" {
					role = "bidder"
					name = "quote.json"
				}
				target := filepath.Join(dir, role, fmt.Sprintf("v%03d", next), name)
				if err := copyFileLegacy(src, target); err != nil {
					return "", err
				}
				migrated = append(migrated, "history/"+e.Name()+"/"+artifact)
			}
			next++
		}
	}
	// Record the migration marker in project.json.
	var st businessProjectState
	if data, err := os.ReadFile(pj); err == nil {
		if err := json.Unmarshal(data, &st); err != nil {
			return "", fmt.Errorf("project.json unreadable: %w", err)
		}
	}
	if len(migrated) == 0 {
		return dir, nil
	}
	marker, _ := json.Marshal(map[string]any{"legacy_root": legacyRoot, "items": migrated, "migrated_at": time.Now().UTC().Format(time.RFC3339)})
	raw, err := json.Marshal(map[string]json.RawMessage{
		"canonical_id":  mustJSONString(st.CanonicalID),
		"stage":         mustJSONString(st.Stage),
		"dir_name":      mustJSONString(st.DirName),
		"updated_at":    mustJSONString(st.UpdatedAt),
		"migrated_from": marker,
	})
	if err != nil {
		return "", err
	}
	tmp := pj + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, pj); err != nil {
		return "", err
	}
	if err := s.appendBusinessEvent(dir, "legacy_migrated", map[string]any{
		"canonical_id": canonicalID,
		"items":        migrated,
	}); err != nil {
		log.Printf("server: business event append failed dir=%s err=%v", dir, err)
	}
	log.Printf("server: business legacy migrated canonical=%s items=%d", canonicalID, len(migrated))
	return dir, nil
}

func mustJSONString(v string) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

func copyFileLegacy(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return err
	}
	return nil
}
