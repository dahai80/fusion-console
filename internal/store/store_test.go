package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func seedLegacyCost(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(fmt.Sprintf(legacyCostTableDDL, "cost_legacy_ro")); err != nil {
		t.Fatal(err)
	}
}

func seedLegacyCostRow(t *testing.T, s *Store, user, source string, cost float64, in, out int) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO cost_legacy_ro (conv_id,user,source,cost_usd,tokens_in,tokens_out,created_at) VALUES (0,?,?,?,?,?,?)`,
		user, source, cost, in, out, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestConversationAndMessages(t *testing.T) {
	s := openTestStore(t)
	id, err := s.CreateConversation("admin", "first", "chat", "", "")
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	if _, err := s.AppendMessage(id, "user", "hi", "{}"); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if _, err := s.AppendMessage(id, "assistant", "hello", `{"model":"glm-5"}`); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	msgs, err := s.ListMessages(id)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Content != "hello" {
		t.Fatalf("messages wrong: %+v", msgs)
	}
	convs, err := s.ListConversations("admin")
	if err != nil || len(convs) != 1 || convs[0].Title != "first" {
		t.Fatalf("conversations wrong: %+v err=%v", convs, err)
	}
	if _, err := s.ListConversations("other"); err != nil || len(convs) == 0 {
		t.Fatalf("user isolation broken")
	}
}

func TestDeleteAndRenameConversation(t *testing.T) {
	s := openTestStore(t)
	id, _ := s.CreateConversation("admin", "old", "chat", "", "")
	if _, err := s.AppendMessage(id, "user", "hi", "{}"); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := s.RenameConversation("admin", id, "new"); err != nil {
		t.Fatalf("RenameConversation: %v", err)
	}
	convs, _ := s.ListConversations("admin")
	if convs[0].Title != "new" {
		t.Errorf("title = %s", convs[0].Title)
	}
	if err := s.RenameConversation("other", id, "x"); err == nil {
		t.Error("cross-user rename allowed")
	}
	if err := s.DeleteConversation("admin", id); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	if msgs, _ := s.ListMessages(id); len(msgs) != 0 {
		t.Error("messages not cascade-deleted")
	}
	if err := s.DeleteConversation("other", id); err == nil {
		t.Error("cross-user delete allowed")
	}
}

func TestConversationModelColumnsAndRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Fresh DB: columns exist (created with them); idempotent re-open must
	// not fail on ALTER of an existing column.
	s2, err := Open(filepath.Join(t.TempDir(), "t2.db"))
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()

	id, err := s.CreateConversation("u", "t", "chat", "", "")
	if err != nil {
		t.Fatal(err)
	}
	pid, model := "", ""
	if pid, model, err = s.ConversationModel(id); err != nil || pid != "" || model != "" {
		t.Fatalf("fresh conversation model = %q/%q err=%v", pid, model, err)
	}
	// User-scoped binding (upstream hardening): wrong user must not match.
	if err := s.SetConversationModel("other", id, "iff-local", "fabric-small"); err == nil {
		t.Fatal("cross-user model set allowed")
	}
	if err := s.SetConversationModel("u", id, "iff-local", "fabric-small"); err != nil {
		t.Fatal(err)
	}
	if pid, model, err = s.ConversationModel(id); err != nil || pid != "iff-local" || model != "fabric-small" {
		t.Fatalf("after set = %q/%q err=%v", pid, model, err)
	}
	users, err := s.ConversationProviderUsers("iff-local")
	if err != nil || len(users) != 1 || users[0] != id {
		t.Fatalf("provider users = %v err=%v", users, err)
	}
}

func TestDispatchRunPersistence(t *testing.T) {
	s := openTestStore(t)
	row := &DispatchRunRow{ConvID: 1, User: "admin", Worker: "fusion-site", Agent: "claude",
		Task: "fix issue", Status: "queued", RequiresRepo: true, Repo: "/work/project", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	id, err := s.CreateDispatchRun(row)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	row.ID = id
	row.Status, row.Result, row.Read, row.ElapsedS = "done", "all good", true, 42
	if err := s.SaveDispatchRun(row); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := s.ListDispatchRuns(10)
	if err != nil || len(got) != 1 {
		t.Fatalf("list: %v %d", err, len(got))
	}
	if got[0].Status != "done" || got[0].Result != "all good" || !got[0].Read || got[0].ElapsedS != 42 ||
		!got[0].RequiresRepo || got[0].Repo != row.Repo {
		t.Fatalf("round trip mismatch: %+v", got[0])
	}
	if err := s.AckDispatchRuns(1); err != nil {
		t.Fatalf("ack: %v", err)
	}
}

func TestDispatchLegacyRowMigration(t *testing.T) {
	s := openTestStore(t)
	for _, q := range []string{
		"ALTER TABLE dispatch_runs DROP COLUMN requires_repo",
		"ALTER TABLE dispatch_runs DROP COLUMN repo",
		"INSERT INTO dispatch_runs(task, status, result) VALUES('old task', 'done', 'blocked by an earlier step')",
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListDispatchRuns(1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("load legacy dispatch: %v, %v", rows, err)
	}
	if row := rows[0]; row.RequiresRepo || row.Repo != "" || row.Status != "done" || row.Result != "blocked by an earlier step" {
		t.Fatalf("legacy dispatch changed: %+v", row)
	}
}

func TestConversationModelMigrationIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	id, err := s.CreateConversation("admin", "bound", "chat", "", "")
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	if err := s.SetConversationModel("admin", id, "p-direct", "glm-5"); err != nil {
		t.Fatalf("SetConversationModel: %v", err)
	}
	if err := s.SetConversationModel("admin", id, "p-direct", "glm-5"); err != nil {
		t.Fatalf("SetConversationModel repeat: %v", err)
	}
	s.Close()

	// Restart on the same file: migration must be a no-op, binding survives.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	conv, err := s2.Conversation("admin", id)
	if err != nil {
		t.Fatalf("Conversation: %v", err)
	}
	if conv.ProviderID != "p-direct" || conv.Model != "glm-5" {
		t.Fatalf("binding not persisted: %+v", conv)
	}
	convs, err := s2.ListConversations("admin")
	if err != nil || len(convs) != 1 || convs[0].ProviderID != "p-direct" || convs[0].Model != "glm-5" {
		t.Fatalf("list missing binding: %+v err=%v", convs, err)
	}
}

func TestConversationModelOwnership(t *testing.T) {
	s := openTestStore(t)
	id, _ := s.CreateConversation("admin", "mine", "chat", "", "")
	if err := s.SetConversationModel("other", id, "p", "m"); err == nil {
		t.Fatal("other user may set binding")
	}
	if err := s.SetConversationModel("admin", 99999, "p", "m"); err == nil {
		t.Fatal("unknown conversation accepted")
	}
	if err := s.SetConversationModel("admin", id, "", ""); err != nil {
		t.Fatalf("clearing binding failed: %v", err)
	}
	conv, err := s.Conversation("admin", id)
	if err != nil || conv.ProviderID != "" || conv.Model != "" {
		t.Fatalf("binding not cleared: %+v err=%v", conv, err)
	}
}
