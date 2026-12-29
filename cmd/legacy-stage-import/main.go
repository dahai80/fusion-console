// Command legacy-stage-import migrates the console's legacy per-lead stage
// files (business-team analysis/quotes/rejected + projects/*/project.json)
// into the domain-factory store via the stage.put RPC over its UDS socket.
//
// One-shot migration tool for the boundary cutover: after a verified run the
// console projection reads stage state from lead.export rows and the legacy
// stage files become dead data. Run with -dry-run first.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type legacyState struct {
	CanonicalID string
	Stage       string
	Analysis    string
	Quote       string
	Reject      string
	UpdatedAt   string
}

var businessStages = map[string]bool{
	"scouted": true, "analyzed": true, "quote_drafted": true,
	"bid_submitted": true, "awarded": true, "building": true, "builder_done": true,
	"accepted": true, "delivery_verification": true, "delivered": true,
	"closed": true, "rejected": true,
}

func main() {
	dataDir := flag.String("data-dir", defaultConsoleDir(), "console data dir holding business-team/ and projects/")
	socket := flag.String("socket", defaultSocket(), "domain-factory UDS socket")
	dryRun := flag.Bool("dry-run", false, "collect and report without calling stage.put")
	flag.Parse()

	states := collectLegacyStates(*dataDir)
	log.Printf("collected %d legacy lead states from %s", len(states), *dataDir)
	if *dryRun {
		for _, id := range sortedKeys(states) {
			s := states[id]
			log.Printf("dry-run %s stage=%s analysis=%t quote=%t reject=%t", id, s.Stage, s.Analysis != "", s.Quote != "", s.Reject != "")
		}
		return
	}
	client, err := newSocketClient(*socket)
	if err != nil {
		log.Fatalf("dial %s: %v", *socket, err)
	}
	defer client.close()

	if err := importSnapshotLeads(client, *dataDir); err != nil {
		log.Fatalf("snapshot lead import: %v", err)
	}

	var ok, failed int
	for _, id := range sortedKeys(states) {
		s := states[id]
		if err := client.stagePut(s); err != nil {
			log.Printf("FAIL %s: %v", id, err)
			failed++
			continue
		}
		ok++
	}
	log.Printf("migrated %d leads, %d failures", ok, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

func sortedKeys(states map[string]legacyState) []string {
	ids := make([]string, 0, len(states))
	for id := range states {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// collectLegacyStates walks the legacy stage-file layout and merges every
// artifact it can attribute to a canonical_id. Tombstones win over
// project.json stage, which wins over artifact-derived pre-bid stages.
func collectLegacyStates(dataDir string) map[string]legacyState {
	states := map[string]legacyState{}
	base := filepath.Join(dataDir, "business-team")

	mergeDocs(filepath.Join(base, "analysis"), "analysis", states)
	mergeDocs(filepath.Join(base, "quotes"), "quote", states)
	mergeDocs(filepath.Join(base, "rejected"), "reject", states)

	// Tombstone sets the stage; project.json overrides only pre-bid
	// artifact-derived stages (post-bid stages live only there).
	for id, s := range states {
		if s.Reject != "" {
			s.Stage = "rejected"
		}
		states[id] = s
	}
	mergeProjectStates(filepath.Join(dataDir, "projects"), states)
	for id, s := range states {
		if s.Stage == "" {
			switch {
			case s.Quote != "":
				s.Stage = "quote_drafted"
			case s.Analysis != "":
				s.Stage = "analyzed"
			default:
				s.Stage = "scouted"
			}
			states[id] = s
		}
	}
	return states
}

// mergeDocs merges every JSON file in dir into states under the doc slot
// (analysis/quote/reject). Files whose JSON carries no canonical_id and
// whose filename does not map to one are skipped and logged.
func mergeDocs(dir, slot string, states map[string]legacyState) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("read %s: %v", dir, err)
		}
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("skip %s: %v", path, err)
			continue
		}
		var probe struct {
			CanonicalID string `json:"canonical_id"`
		}
		if err := json.Unmarshal(data, &probe); err != nil {
			log.Printf("skip %s: not JSON object", path)
			continue
		}
		id := probe.CanonicalID
		if id == "" {
			id = canonicalFromBasename(strings.TrimSuffix(e.Name(), ".json"))
			if id == "" {
				log.Printf("skip %s: no canonical identity", path)
				continue
			}
		}
		s := states[id]
		if s.CanonicalID == "" {
			s.CanonicalID = id
		}
		switch slot {
		case "analysis":
			s.Analysis = string(data)
		case "quote":
			s.Quote = string(data)
		case "reject":
			s.Reject = string(data)
		}
		states[id] = s
	}
}

// mergeProjectStates reads every projects/*/project.json and applies its
// stage when valid. Artifacts stay attached to the same canonical lead.
func mergeProjectStates(projectsDir string, states map[string]legacyState) {
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("read %s: %v", projectsDir, err)
		}
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(projectsDir, e.Name(), "project.json")
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var p struct {
			CanonicalID string `json:"canonical_id"`
			Stage       string `json:"stage"`
			UpdatedAt   string `json:"updated_at"`
		}
		if err := json.Unmarshal(data, &p); err != nil || p.CanonicalID == "" {
			log.Printf("skip %s: unreadable project state", path)
			continue
		}
		if !businessStages[p.Stage] {
			log.Printf("skip %s: unknown stage %q", path, p.Stage)
			continue
		}
		s := states[p.CanonicalID]
		if s.CanonicalID == "" {
			s.CanonicalID = p.CanonicalID
		}
		if s.Reject == "" {
			s.Stage = p.Stage
			s.UpdatedAt = p.UpdatedAt
		}
		states[p.CanonicalID] = s
	}
}

// canonicalFromBasename reverses the console artifact basename mapping
// (freelancer_40861660 -> freelancer:40861660); email basenames cannot be
// reversed losslessly and yield a underscore-joined identity only when the
// file itself lacks canonical_id.
func canonicalFromBasename(base string) string {
	switch {
	case strings.HasPrefix(base, "freelancer_"):
		rest := strings.TrimPrefix(base, "freelancer_")
		if rest == "" || strings.ContainsFunc(rest, func(r rune) bool { return r < '0' || r > '9' }) {
			return ""
		}
		return "freelancer:" + rest
	case strings.HasPrefix(base, "freelancer_email_"):
		return "freelancer_email:" + strings.TrimPrefix(base, "freelancer_email_")
	}
	return ""
}

func defaultConsoleDir() string {
	if v := os.Getenv("FUSION_CONSOLE_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".fusion", "fusion-console")
}

func defaultSocket() string {
	if v := os.Getenv("FUSION_DOMAIN_FACTORY_SOCKET"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".fusion", "domain-factory", "domain-factory.sock")
}

// importSnapshotLeads pushes every legacy scout snapshot record into the
// daemon as a lead (source platform/email derived from the canonical
// namespace). Daemon-side dedup on (source, external_ref) makes reruns
// no-ops for leads the daemon already holds.
func importSnapshotLeads(client *socketClient, dataDir string) error {
	path := filepath.Join(dataDir, "business-team", "scout", "unified_leads.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("no legacy snapshot at %s, skipping lead import", path)
			return nil
		}
		return fmt.Errorf("read snapshot: %w", err)
	}
	var created, skipped int
	for i, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec struct {
			CanonicalID string `json:"canonical_id"`
			Title       string `json:"title"`
		}
		if json.Unmarshal([]byte(line), &rec) != nil || rec.CanonicalID == "" {
			log.Printf("skip snapshot line %d: no canonical identity", i+1)
			skipped++
			continue
		}
		source, ref, ok := leadSourceRef(rec.CanonicalID)
		if !ok {
			log.Printf("skip snapshot line %d: unmapped canonical %q", i+1, rec.CanonicalID)
			skipped++
			continue
		}
		if err := client.leadCreate(source, ref, rec.Title, line); err != nil {
			return fmt.Errorf("lead.create %s: %w", rec.CanonicalID, err)
		}
		created++
	}
	log.Printf("snapshot leads: %d pushed (duplicates are daemon-side no-ops), %d skipped", created, skipped)
	return nil
}

// leadSourceRef maps a legacy canonical identity onto the daemon lead
// create vocabulary. Platform leads keep the full "freelancer:N" ref so
// lead.export reproduces the same canonical_id.
func leadSourceRef(canonical string) (source, ref string, ok bool) {
	switch {
	case strings.HasPrefix(canonical, "freelancer:"):
		return "platform", canonical, true
	case strings.HasPrefix(canonical, "freelancer_email:"):
		return "email", strings.TrimPrefix(canonical, "freelancer_email:"), true
	}
	return "", "", false
}
