package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func benchRecords(n int) []map[string]any {
	records := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		raw := fmt.Sprintf(`{"canonical_id":"freelancer:%d","project_id":%d,"title":"Demo lead %d","description":"%s","budget":{"minimum":100,"maximum":500},"currency":{"code":"USD"},"sources":{"api":[{"observed_at":"2026-12-30T00:00:00Z","raw_file":"api-page.json"}]}}`, 1000+i, 1000+i, i, "x800placeholder")
		var rec map[string]any
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			panic(err)
		}
		records = append(records, rec)
	}
	return records
}

func benchProjectRoot(t testing.TB, n int) string {
	root := t.TempDir()
	for i := 0; i < n; i++ {
		dir := filepath.Join(root, fmt.Sprintf("freelancer_%d_demo", 1000+i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"canonical_id":"freelancer:%d","stage":"scouted","dir_name":"freelancer_%d_demo"}`, 1000+i, 1000+i)
		if err := os.WriteFile(filepath.Join(dir, "project.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func BenchmarkReadTeamBusinessProjection(b *testing.B) {
	root := benchProjectRoot(b, 1117)
	records := benchRecords(1117)
	source := func() ([]map[string]any, string, []string, int) {
		return records, "daemon", nil, 0
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = readTeamBusinessProjection(root, source, 0, 100, "", nil)
	}
}
