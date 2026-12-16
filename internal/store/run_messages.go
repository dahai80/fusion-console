package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func normalizeArtifactIDs(ids []string) ([]string, error) {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || strings.ContainsAny(id, "/?#") {
			return nil, fmt.Errorf("invalid artifact_id %q", id)
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func (s *Store) AppendRunMessage(convID int64, role, content, meta, jobID string, artifactIDs []string) (int64, error) {
	artifacts, err := normalizeArtifactIDs(artifactIDs)
	if err != nil {
		return 0, err
	}
	encoded, _ := json.Marshal(artifacts)
	res, err := s.db.Exec(
		`INSERT INTO messages (conv_id, role, content, meta, job_id, artifact_ids, created_at)
		 VALUES (?,?,?,?,?,?,?)`,
		convID, role, content, meta, strings.TrimSpace(jobID), string(encoded), time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return 0, fmt.Errorf("store: append run message: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) UpdateMessageRun(messageID int64, jobID string, artifactIDs []string) error {
	artifacts, err := normalizeArtifactIDs(artifactIDs)
	if err != nil {
		return err
	}
	var existing string
	if err := s.db.QueryRow(`SELECT artifact_ids FROM messages WHERE id = ?`, messageID).Scan(&existing); err != nil {
		return fmt.Errorf("store: load message artifacts: %w", err)
	}
	var current []string
	if existing != "" {
		if err := json.Unmarshal([]byte(existing), &current); err != nil {
			return fmt.Errorf("store: decode message artifacts: %w", err)
		}
	}
	merged, err := normalizeArtifactIDs(append(current, artifacts...))
	if err != nil {
		return err
	}
	encoded, _ := json.Marshal(merged)
	res, err := s.db.Exec(`UPDATE messages SET job_id = ?, artifact_ids = ? WHERE id = ?`, strings.TrimSpace(jobID), string(encoded), messageID)
	if err != nil {
		return fmt.Errorf("store: update message run: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("message %d not found", messageID)
	}
	return nil
}

func (s *Store) ListMessagesForUser(user string, convID int64) ([]Message, error) {
	if _, err := s.Conversation(user, convID); err != nil {
		return nil, err
	}
	return s.ListMessages(convID)
}
