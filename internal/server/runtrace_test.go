package server

import "testing"

func TestToolKind(t *testing.T) {
	cases := map[string]string{
		"Read": "look", "Grep": "look", "Glob": "look", "Bash": "run", "shell": "run",
		"Edit": "edit", "MultiEdit": "edit", "Write": "edit", "file_change": "edit", "patch_apply": "edit",
		"WebFetch": "web", "WebSearch": "web", "Task": "agent", "mcp__computer__run_command": "run", "": "tool", "TodoWrite": "tool",
	}
	for name, want := range cases {
		if got := toolKind(name); got != want {
			t.Errorf("toolKind(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestRunTraceFailAndCap(t *testing.T) {
	var nilTrace *runTrace
	nilTrace.add("Bash", "ls")
	nilTrace.fail()
	if s, c := nilTrace.snapshot(); s != nil || c != nil {
		t.Fatal("nil trace must stay empty")
	}

	tr := &runTrace{}
	tr.add("Read", "a.go")
	tr.add("Bash", "go test")
	tr.fail()
	steps, counts := tr.snapshot()
	if steps[0].At == 0 || steps[1].At < steps[0].At {
		t.Fatalf("steps need call times: %+v", steps)
	}
	if len(steps) != 2 || !steps[1].Fail || steps[0].Fail {
		t.Fatalf("fail should mark the last call: %+v", steps)
	}
	if counts["look"] != 1 || counts["run"] != 1 || counts["fail"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	for i := 0; i < runTraceKeep+10; i++ {
		tr.add("Edit", "x")
	}
	steps, counts = tr.snapshot()
	if len(steps) != runTraceKeep || counts["edit"] != runTraceKeep+10 {
		t.Fatalf("cap: %d steps, counts %v", len(steps), counts)
	}
	steps[0].K = "mutated"
	if again, _ := tr.snapshot(); again[0].K == "mutated" {
		t.Fatal("snapshot must copy")
	}
}
