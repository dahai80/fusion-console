package server

import (
	"net/http"
	"path/filepath"
	"testing"
)

// A lead with a project workdir that is later rejected must be terminal:
// the bid route must refuse even though project.json still says quote_drafted.
func TestRejectTerminalBlocksBidDespiteProjectDir(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877696")
	dir, err := s.ensureBusinessProject("freelancer:40877696", "AI bot", "quote_drafted")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	w := postBusinessJSON(t, s, cookie, "/api/team/business/reject",
		`{"team":"freelancer-business","lead_ids":["freelancer:40877696"],"reason":"no budget","rejected_by":"dahai"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reject code=%d body=%s", w.Code, w.Body.String())
	}
	stage, found, err := s.readBusinessProjectStage("freelancer:40877696")
	if err != nil {
		t.Fatalf("project stage read: %v", err)
	}
	if !found || stage != "rejected" {
		t.Fatalf("project.json stage after reject: found=%v stage=%q", found, stage)
	}
	w2 := postBusinessJSON(t, s, cookie, "/api/team/business/bid",
		`{"canonical_id":"freelancer:40877696","approved":true,"approved_by":"dahai","amount":100,"duration_days":5,"pitch":"p"}`)
	if w2.Code != http.StatusConflict {
		t.Fatalf("bid on rejected lead: code=%d body=%s", w2.Code, w2.Body.String())
	}
	if _, err := filepath.Rel(dir, dir); err != nil {
		t.Fatal(err)
	}
}

// Rework on a lead with a project workdir must move the project stage back
// to analyzed, not leave it bidable at quote_drafted.
func TestReworkMovesProjectStageBackToAnalyzed(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	seedQuoteDraftedLead(t, s, "freelancer:40877697")
	if _, err := s.ensureBusinessProject("freelancer:40877697", "AI bot", "quote_drafted"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	w := postBusinessJSON(t, s, cookie, "/api/team/business/rework",
		`{"team":"freelancer-business","lead_id":"freelancer:40877697","reason":"redo analysis","reworked_by":"dahai"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rework code=%d body=%s", w.Code, w.Body.String())
	}
	stage, found, err := s.readBusinessProjectStage("freelancer:40877697")
	if err != nil {
		t.Fatalf("project stage read: %v", err)
	}
	if !found || stage != "analyzed" {
		t.Fatalf("project.json stage after rework: found=%v stage=%q", found, stage)
	}
}
