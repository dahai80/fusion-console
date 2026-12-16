package store

import (
	"testing"
)

func TestAppendRunMessagePersistsJobAndArtifactReferences(t *testing.T) {
	st, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	conv, err := st.CreateConversation("admin", "run", "chat", "", "")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	messageID, err := st.AppendRunMessage(conv, "assistant", "working", `{"provider":"cowork"}`, "job-1", []string{"art-1", "art-2"})
	if err != nil {
		t.Fatalf("AppendRunMessage: %v", err)
	}
	if messageID == 0 {
		t.Fatal("message ID is zero")
	}
	if err := st.UpdateMessageRun(messageID, "job-1", []string{"art-2", "art-3"}); err != nil {
		t.Fatalf("UpdateMessageRun: %v", err)
	}
	messages, err := st.ListMessagesForUser("admin", conv)
	if err != nil {
		t.Fatalf("ListMessagesForUser: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("messages = %d", len(messages))
	}
	message := messages[0]
	if message.JobID != "job-1" {
		t.Fatalf("JobID = %q", message.JobID)
	}
	if len(message.ArtifactIDs) != 3 || message.ArtifactIDs[0] != "art-1" || message.ArtifactIDs[2] != "art-3" {
		t.Fatalf("artifacts = %v", message.ArtifactIDs)
	}
}

func TestListMessagesRejectsOtherUser(t *testing.T) {
	st, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	conv, err := st.CreateConversation("admin", "private", "chat", "", "")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	if _, err := st.AppendMessage(conv, "user", "secret", "{}"); err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, err := st.ListMessagesForUser("other", conv); err == nil {
		t.Fatal("other user read private conversation")
	}
}
