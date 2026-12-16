package server

// v1.6 boundary regression (spec 5.1/5.2/5.5): the console is a thin shell.
// No private planner loop, no LLM tool registrations (all twelve former
// chat-brain tools are either deleted or demoted to UI manual RPC), and no
// direct fusion-mlx :11434 chat fallback in production builds. Dev-only
// direct-mlx code must live behind the dev_direct_mlx build tag.
//
// This test walks the package source and fails on any prohibited symbol or
// tool-name literal, so reintroducing a private brain fails CI even when no
// unit test covers the path.

import (
	"os"
	"strings"
	"testing"
)

var prohibitedBrainSymbols = []string{
	"maxOrchestratorTurns",
	"runPlannerLoop",
	"runRAGChatLoop",
	"runAgentBrainTurn",
	"chatBrainContinue",
	"chatBrainProvider",
	"orchestratorTools",
	"executeToolCall",
	"ragToolDecls",
	"ragToolCall",
	"mlxProvider",
	"mlxUsable",
}

var prohibitedToolNames = []string{
	"list_agents",
	"run_agent",
	"read_artifact",
	"read_attachment",
	"weekly_report",
	"list_feedback_issues",
	"suggest_feedback",
	"create_team",
	"team_send",
	"team_inbox",
	"kb_search",
	"kb_ask",
}

func TestServerPackageHasNoPrivateBrainOrDirectMLX(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var hits []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		head := raw
		if len(head) > 512 {
			head = head[:512]
		}
		if strings.Contains(string(head), "dev_direct_mlx") {
			continue // dev-only direct-mlx file, excluded from production builds
		}
		lines := strings.Split(string(raw), "\n")
		for i, line := range lines {
			for _, sym := range prohibitedBrainSymbols {
				if strings.Contains(line, sym) {
					hits = append(hits, name+":"+itoa1(i+1)+": prohibited symbol "+sym)
				}
			}
			for _, tool := range prohibitedToolNames {
				if strings.Contains(line, `"`+tool+`"`) {
					hits = append(hits, name+":"+itoa1(i+1)+": deleted tool "+tool)
				}
			}
			if strings.Contains(line, "11434") {
				hits = append(hits, name+":"+itoa1(i+1)+": direct mlx port literal")
			}
		}
	}
	if len(hits) > 0 {
		t.Fatalf("private brain / direct-mlx residue in internal/server:\n%s", strings.Join(hits, "\n"))
	}
}

func itoa1(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}
