package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAggregateScoutSummary(t *testing.T) {
	t.Run("canonical counts", func(t *testing.T) {
		raw := []byte(`{"api":{"collected":2,"new":1,"total":8},"email":{"accepted":2,"new":1,"total":3}}`)
		got, err := aggregateScoutSummary(raw, 8)
		if err != nil {
			t.Fatal(err)
		}
		want := businessScoutSummary{Collected: 4, New: 1, Total: 8}
		if got != want {
			t.Fatalf("summary = %+v, want %+v", got, want)
		}
	})
	t.Run("api null", func(t *testing.T) {
		_, err := aggregateScoutSummary([]byte(`{"api":null,"email":{"accepted":1,"new":1,"total":1}}`), 1)
		if err == nil {
			t.Fatal("expected API null error")
		}
	})
	for name, raw := range map[string]string{
		"malformed nested":        `{"api":{"collected":"2"},"email":{"accepted":1,"new":1,"total":1}}`,
		"missing API total":       `{"api":{"collected":2},"email":{"accepted":1,"new":1,"total":1}}`,
		"negative API total":      `{"api":{"collected":2,"total":-1},"email":{"accepted":1,"new":1,"total":1}}`,
		"negative email total":    `{"api":{"collected":2,"total":1},"email":{"accepted":1,"new":1,"total":-1}}`,
		"missing canonical total": `{"api":{"collected":2,"total":1},"email":{"accepted":1,"new":1,"total":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			canonicalTotal := 1
			if name == "missing canonical total" {
				canonicalTotal = -1
			}
			if _, err := aggregateScoutSummary([]byte(raw), canonicalTotal); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestCountCanonicalScoutIDs(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "unified_leads.jsonl")
	data := []byte("{\"canonical_id\":\"freelancer:42\"}\n" +
		"{\"canonical_id\":\"freelancer_email:one@example\"}\n" +
		"{\"canonical_id\":\"freelancer:42\"}\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := businessScoutCanonicalTotal(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != 2 {
		t.Fatalf("count = %d, want 2", got)
	}
}

func TestCountCanonicalScoutIDsAcceptsLargeObservation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "unified_leads.jsonl")
	data := []byte(`{"canonical_id":"freelancer:42","description":"` +
		strings.Repeat("x", 128*1024) + "\"}\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := businessScoutCanonicalTotal(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("count = %d, want 1", got)
	}
}
