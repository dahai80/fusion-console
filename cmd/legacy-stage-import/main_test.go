package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func writeJSON(t *testing.T, path string, v map[string]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCollectLegacyStatesPrefersTombstoneStage(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "business-team", "analysis", "freelancer_40861660.json"),
		map[string]any{"canonical_id": "freelancer:40861660", "fit_tier": "strong"})
	writeJSON(t, filepath.Join(dir, "business-team", "quotes", "freelancer_40861660.json"),
		map[string]any{"canonical_id": "freelancer:40861660", "amount": 140.0})
	writeJSON(t, filepath.Join(dir, "business-team", "rejected", "freelancer_40861660.json"),
		map[string]any{"canonical_id": "freelancer:40861660", "reason": "skip", "last_stage": "analyzed"})

	states := collectLegacyStates(dir)
	if len(states) != 1 {
		t.Fatalf("want 1 state, got %d", len(states))
	}
	s := states["freelancer:40861660"]
	if s.Stage != "rejected" {
		t.Errorf("stage = %q, want rejected (tombstone wins)", s.Stage)
	}
	if s.Analysis == "" || s.Quote == "" || s.Reject == "" {
		t.Errorf("expected all three docs attached, got analysis=%q quote=%q reject=%q", s.Analysis, s.Quote, s.Reject)
	}
}

func TestCollectLegacyStatesDerivesStageFromArtifactsAndProject(t *testing.T) {
	dir := t.TempDir()
	// artifacts only: analysis + quote = quote_drafted
	writeJSON(t, filepath.Join(dir, "business-team", "analysis", "freelancer_40861984.json"),
		map[string]any{"canonical_id": "freelancer:40861984", "fit_tier": "medium"})
	writeJSON(t, filepath.Join(dir, "business-team", "quotes", "freelancer_40861984.json"),
		map[string]any{"canonical_id": "freelancer:40861984", "amount": 90.0})
	// post-bid stage lives in project.json
	writeJSON(t, filepath.Join(dir, "projects", "freelancer_40879244_video", "project.json"),
		map[string]any{"canonical_id": "freelancer:40879244", "stage": "bid_submitted", "dir_name": "freelancer_40879244_video"})

	states := collectLegacyStates(dir)
	if got := states["freelancer:40861984"].Stage; got != "quote_drafted" {
		t.Errorf("quote_drafted lead stage = %q", got)
	}
	if got := states["freelancer:40879244"].Stage; got != "bid_submitted" {
		t.Errorf("project.json stage = %q, want bid_submitted", got)
	}
}

func TestCollectLegacyStatesAnalysisOnlyIsAnalyzed(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "business-team", "analysis", "freelancer_40862092.json"),
		map[string]any{"canonical_id": "freelancer:40862092", "fit_tier": "weak"})

	states := collectLegacyStates(dir)
	if got := states["freelancer:40862092"].Stage; got != "analyzed" {
		t.Errorf("analysis-only stage = %q, want analyzed", got)
	}
}

func TestCollectLegacyStatesSkipsUnidentifiableFiles(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "business-team", "analysis", "garbage.json"),
		map[string]any{"fit_tier": "weak"})

	states := collectLegacyStates(dir)
	if len(states) != 0 {
		t.Errorf("expected empty result, got %v", states)
	}
}

func TestStagePutSendsCanonicalID(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	type received struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	reqCh := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 65536)
		n, _ := c.Read(buf)
		c.Write([]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n"))
		reqCh <- string(buf[:n])
	}()

	client, err := newSocketClient(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.close()
	if err := client.stagePut(legacyState{
		CanonicalID: "freelancer:40861660",
		Stage:       "analyzed",
		Analysis:    `{"fit_tier":"strong"}`,
	}); err != nil {
		t.Fatalf("stagePut: %v", err)
	}
	var req received
	if err := json.Unmarshal([]byte(<-reqCh), &req); err != nil {
		t.Fatalf("request not JSON: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal(req.Params, &params); err != nil {
		t.Fatalf("params: %v", err)
	}
	if params["canonical_id"] != "freelancer:40861660" {
		t.Errorf("canonical_id = %v", params["canonical_id"])
	}
	if params["stage"] != "analyzed" {
		t.Errorf("stage = %v", params["stage"])
	}
}

func TestImportSendsLeadCreateBeforeStagePut(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "business-team", "analysis", "freelancer_40861660.json"),
		map[string]any{"canonical_id": "freelancer:40861660", "fit_tier": "strong"})
	snap := filepath.Join(dir, "business-team", "scout", "unified_leads.jsonl")
	if err := os.MkdirAll(filepath.Dir(snap), 0o755); err != nil {
		t.Fatal(err)
	}
	snapshot := `{"canonical_id": "freelancer:40861660", "description": "desc", "first_seen_at": "t", "project_id": 40861660, "sources": ["platform"], "title": "Build an app"}` + "\n"
	if err := os.WriteFile(snap, []byte(snapshot), 0o644); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(os.TempDir(), "t5-import.sock")
	_ = os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(sock)
	var methods []string
	var createReq, stageParams map[string]any
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		for i := 0; i < 2; i++ {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			var req struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if json.Unmarshal([]byte(line), &req) != nil {
				continue
			}
			methods = append(methods, req.Method)
			if req.Method == "lead.create" {
				json.Unmarshal(req.Params, &createReq)
			} else {
				json.Unmarshal(req.Params, &stageParams)
			}
			c.Write([]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"id\":\"L1\",\"created\":true}}\n"))
		}
	}()

	client, err := newSocketClient(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.close()
	states := collectLegacyStates(dir)
	if err := importSnapshotLeads(client, dir); err != nil {
		t.Fatalf("importSnapshotLeads: %v", err)
	}
	for _, id := range sortedKeys(states) {
		if err := client.stagePut(states[id]); err != nil {
			t.Fatalf("stagePut: %v", err)
		}
	}
	<-done
	if len(methods) != 2 || methods[0] != "lead.create" || methods[1] != "stage.put" {
		t.Fatalf("methods = %v, want [lead.create stage.put]", methods)
	}
	if createReq["external_ref"] != "freelancer:40861660" || createReq["source"] != "platform" {
		t.Errorf("lead.create = %v", createReq)
	}
	if stageParams["canonical_id"] != "freelancer:40861660" {
		t.Errorf("stage.put canonical = %v", stageParams["canonical_id"])
	}
}
