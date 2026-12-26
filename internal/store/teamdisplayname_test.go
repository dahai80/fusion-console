package store

import "testing"

func TestTeamDisplayNameRoundTrip(t *testing.T) {
	s := openTestStore(t)
	if err := s.SetTeamDisplayName("team-alpha", "member_1", "实现工程师"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTeamDisplayName("team-alpha", "member_1", "构建工程师"); err != nil {
		t.Fatal(err)
	}
	got, err := s.TeamDisplayNames("team-alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["member_1"] != "构建工程师" {
		t.Fatalf("unexpected aliases: %#v", got)
	}
	if err := s.SetTeamDisplayName("team-alpha", "member_1", ""); err != nil {
		t.Fatal(err)
	}
	got, err = s.TeamDisplayNames("team-alpha")
	if err != nil || len(got) != 0 {
		t.Fatalf("delete failed: %#v %v", got, err)
	}
}

func TestTeamDisplayNamesIsolatedByTeamAndMember(t *testing.T) {
	s := openTestStore(t)
	for _, row := range []struct{ team, member, alias string }{
		{"team-alpha", "member_1", "Alpha"},
		{"team-beta", "member_1", "Beta"},
		{"team-alpha", "member_2", "Second"},
	} {
		if err := s.SetTeamDisplayName(row.team, row.member, row.alias); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.TeamDisplayNames("team-alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["member_1"] != "Alpha" || got["member_2"] != "Second" {
		t.Fatalf("unexpected aliases: %#v", got)
	}
}
