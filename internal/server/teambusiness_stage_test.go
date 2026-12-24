package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBusinessLeadStagePrefersProjectJSON(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40899999","project_id":40899999,"title":"Payout Fix","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n")
	dir, err := s.ensureBusinessProject("freelancer:40899999", "Payout Fix", "scouted")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := s.setBusinessProjectStage("freelancer:40899999", dir, "bid_submitted"); err != nil {
		t.Fatalf("set stage: %v", err)
	}
	code, out, _ := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != 200 {
		t.Fatalf("status=%d", code)
	}
	var lead *businessTestLead
	for i := range out.Leads {
		if out.Leads[i].CanonicalID == "freelancer:40899999" {
			lead = &out.Leads[i]
		}
	}
	if lead == nil {
		t.Fatal("lead missing from response")
	}
	if lead.Stage != "bid_submitted" {
		t.Errorf("stage = %q, want bid_submitted", lead.Stage)
	}
	if lead.ProjectDir == "" {
		t.Error("project_dir empty in payload")
	}
}

// project_dir must come from project.json DirName (the real on-disk name),
// not be recomputed from the lead's current title: a renamed lead would
// otherwise point at a directory that does not exist.
func TestBusinessLeadProjectDirUsesProjectJSONDirName(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40777777","project_id":40777777,"title":"Payout Fix","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n")
	dir, err := s.ensureBusinessProject("freelancer:40777777", "Renamed Original Title", "awarded")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	want := filepath.Base(dir)
	code, out, _ := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != 200 {
		t.Fatalf("status=%d", code)
	}
	var lead *businessTestLead
	for i := range out.Leads {
		if out.Leads[i].CanonicalID == "freelancer:40777777" {
			lead = &out.Leads[i]
		}
	}
	if lead == nil {
		t.Fatal("lead missing from response")
	}
	if lead.ProjectDir != want {
		t.Errorf("project_dir = %q, want %q", lead.ProjectDir, want)
	}
	if _, err := os.Stat(filepath.Join(projectRoot(s.cfg.Server.DataDir), lead.ProjectDir)); err != nil {
		t.Errorf("project_dir does not exist on disk: %v", err)
	}
}

func TestBusinessLeadStageFallsBackToLegacyDerivation(t *testing.T) {
	s, cookie := newTeamOperationsServer(t, "")
	writeBusinessEvidence(t, s, `{"canonical_id":"freelancer:40888888","project_id":40888888,"title":"No Project Dir","sources":{"api":[{"observed_at":"2026-12-23T00:00:00Z","collected_at":"2026-12-23T00:00:00Z"}]}}`+"\n")
	code, out, _ := getBusiness(t, s, cookie, "/api/team/business?team=freelancer-business")
	if code != 200 {
		t.Fatalf("status=%d", code)
	}
	for i := range out.Leads {
		if out.Leads[i].CanonicalID == "freelancer:40888888" {
			if out.Leads[i].Stage != "scouted" {
				t.Errorf("stage = %q, want scouted", out.Leads[i].Stage)
			}
			if out.Leads[i].ProjectDir != "" {
				t.Errorf("project_dir = %q, want empty", out.Leads[i].ProjectDir)
			}
			return
		}
	}
	t.Fatal("lead missing")
}

func TestBusinessCardsCountPostBidStages(t *testing.T) {
	leads := []businessLead{
		{CanonicalID: "a", Stage: "bid_submitted"},
		{CanonicalID: "b", Stage: "awarded"},
		{CanonicalID: "c", Stage: "builder_done"},
		{CanonicalID: "d", Stage: "delivered"},
		{CanonicalID: "e", Stage: "closed"},
		{CanonicalID: "f", Stage: "delivery_verification"},
	}
	cards := businessCards(leads)
	byRole := map[string]int{}
	for _, c := range cards {
		byRole[c.Role] = c.Count
	}
	if byRole["builder"] != 1 {
		t.Errorf("builder=%d, want 1 (builder_done)", byRole["builder"])
	}
	if byRole["bid"] != 2 {
		t.Errorf("bid=%d, want 2 (bid_submitted + awarded)", byRole["bid"])
	}
	if byRole["acceptor"] != 1 {
		t.Errorf("acceptor=%d, want 1 (delivery_verification)", byRole["acceptor"])
	}
	if byRole["delivery"] != 1 || byRole["closed"] != 1 {
		t.Errorf("delivery=%d closed=%d, want 1/1", byRole["delivery"], byRole["closed"])
	}
}
