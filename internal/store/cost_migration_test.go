package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func costTableExists(t *testing.T, s *Store, name string) bool {
	t.Helper()
	var got string
	err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&got)
	if err == sql.ErrNoRows {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

const legacyCostTableDDL = `CREATE TABLE %s (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	conv_id INTEGER NOT NULL,
	user TEXT NOT NULL,
	source TEXT NOT NULL,
	cost_usd REAL NOT NULL DEFAULT 0,
	tokens_in INTEGER NOT NULL DEFAULT 0,
	tokens_out INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
)`

func TestFreshInstallHasNoCostTables(t *testing.T) {
	s := openTestStore(t)
	for _, name := range []string{"cost_log", "cost_legacy_ro"} {
		if costTableExists(t, s, name) {
			t.Fatalf("fresh install created %s", name)
		}
	}
	if _, err := s.UsageDashboard("admin", "all", 0); err != nil {
		t.Fatalf("UsageDashboard without legacy table: %v", err)
	}
	if _, err := s.UsageSeries("admin", 0); err != nil {
		t.Fatalf("UsageSeries without legacy table: %v", err)
	}
	if got, err := s.CostReport("admin"); err != nil || len(got) != 0 {
		t.Fatalf("CostReport without legacy table: %+v %v", got, err)
	}
	if got, err := s.WorkerSpend("admin"); err != nil || len(got) != 0 {
		t.Fatalf("WorkerSpend without legacy table: %+v %v", got, err)
	}
	if got, err := s.WeeklyReport("admin", time.Now().Add(-time.Hour), time.Now().Add(time.Hour), nil); err != nil || len(got) != 0 {
		t.Fatalf("WeeklyReport without legacy table: %+v %v", got, err)
	}
}

func TestCostLedgerUpgradeRetiresAfterThirtyDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE cost_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		conv_id INTEGER NOT NULL,
		user TEXT NOT NULL,
		source TEXT NOT NULL,
		cost_usd REAL NOT NULL DEFAULT 0,
		tokens_in INTEGER NOT NULL DEFAULT 0,
		tokens_out INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO cost_log (conv_id,user,source,cost_usd,tokens_in,tokens_out,created_at) VALUES (0,'admin','agent:claude',1.25,100,50,'2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if costTableExists(t, s, "cost_log") || !costTableExists(t, s, "cost_legacy_ro") {
		t.Fatal("upgrade did not rename cost_log to cost_legacy_ro")
	}
	rows, err := s.CostReport("admin")
	if err != nil || len(rows) != 1 || rows[0]["tokens_in"].(int64) != 100 {
		t.Fatalf("upgraded ledger unreadable: %+v %v", rows, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE schema_meta SET value=? WHERE key='cost_legacy_retired_at'`, time.Now().UTC().AddDate(0, 0, -30).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if costTableExists(t, s, "cost_legacy_ro") {
		t.Fatal("legacy ledger survived its 30-day retirement")
	}
	if got, err := s.CostReport("admin"); err != nil || len(got) != 0 {
		t.Fatalf("expired CostReport: %+v %v", got, err)
	}
}

func TestCostLedgerRetirementClockSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TABLE cost_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		conv_id INTEGER NOT NULL,
		user TEXT NOT NULL,
		source TEXT NOT NULL,
		cost_usd REAL NOT NULL DEFAULT 0,
		tokens_in INTEGER NOT NULL DEFAULT 0,
		tokens_out INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var want string
	for i := 0; i < 2; i++ {
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if err := s.db.QueryRow(`SELECT value FROM schema_meta WHERE key='cost_legacy_retired_at'`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if want != "" && got != want {
			t.Fatalf("retirement timestamp changed on restart: %s != %s", got, want)
		}
		want = got
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
