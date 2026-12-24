package store

import (
	"fmt"
	"log"
	"strings"
	"time"
)

func (s *Store) SetTeamDisplayName(team, member, alias string) error {
	alias = strings.TrimSpace(alias)
	var err error
	if alias == "" {
		_, err = s.db.Exec(`DELETE FROM team_display_names WHERE team = ? AND member = ?`, team, member)
	} else {
		_, err = s.db.Exec(`INSERT INTO team_display_names (team, member, alias, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(team, member) DO UPDATE SET alias = excluded.alias, updated_at = excluded.updated_at`,
			team, member, alias, time.Now().UTC().Format(time.RFC3339))
	}
	if err != nil {
		log.Printf("store: save team display name failed: %v", err)
		return fmt.Errorf("save team display name: %w", err)
	}
	return nil
}

func (s *Store) TeamDisplayNames(team string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT member, alias FROM team_display_names WHERE team = ?`, team)
	if err != nil {
		return nil, fmt.Errorf("list team display names: %w", err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var member, alias string
		if err := rows.Scan(&member, &alias); err != nil {
			return nil, fmt.Errorf("scan team display name: %w", err)
		}
		result[member] = alias
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list team display names: %w", err)
	}
	return result, nil
}
