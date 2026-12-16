// Package store persists conversations, messages and cost accounting in a
// local SQLite database. Data stays on the office host; no cloud sync.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Message is one row in the messages table. Meta carries provider usage or
// agent cost/event payloads as JSON.
type Message struct {
	ID          int64
	ConvID      int64
	Role        string
	Content     string
	Meta        string
	JobID       string   `json:"job_id"`
	ArtifactIDs []string `json:"artifact_ids"`
	CreatedAt   time.Time
}

// Conversation is one chat or agent session.
type Conversation struct {
	ID         int64
	User       string
	Title      string
	Kind       string // "chat" or "agent"
	AgentName  string
	Workdir    string
	ProviderID string // per-conversation provider binding; empty = default
	Model      string // per-conversation model; empty = provider default
	CreatedAt  time.Time
}

// Store wraps the SQLite handle.
type Store struct {
	db *sql.DB
}

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	log.Printf("store: opened %s", path)
	return s, nil
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS conversations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'chat',
			agent_name TEXT NOT NULL DEFAULT '',
			workdir TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conv_id INTEGER NOT NULL REFERENCES conversations(id),
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			meta TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conv ON messages(conv_id, id)`,
		`CREATE TABLE IF NOT EXISTS failure_tags (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conv_id INTEGER NOT NULL DEFAULT 0,
			user TEXT NOT NULL,
			agent TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_failure_tags_user ON failure_tags(user, id)`,
		`CREATE TABLE IF NOT EXISTS schema_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS dispatch_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conv_id INTEGER NOT NULL DEFAULT 0,
			user TEXT NOT NULL DEFAULT '',
			worker TEXT NOT NULL DEFAULT '',
			agent TEXT NOT NULL DEFAULT '',
			task TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'queued',
			started_at TEXT NOT NULL DEFAULT '',
			finished_at TEXT NOT NULL DEFAULT '',
			elapsed_s INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			tokens_in INTEGER NOT NULL DEFAULT 0,
			tokens_out INTEGER NOT NULL DEFAULT 0,
			detail TEXT NOT NULL DEFAULT '',
			result TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			read INTEGER NOT NULL DEFAULT 0
		)`,
		// cost_log removed in v1.6: new installs never create it.
		// Existing installs migrate to cost_legacy_ro via migrateCostLedgerRetirement.
		// memory_outbox buffers worker-result memory events while the
		// (optional) fusion-memory service is unreachable. FIFO, capped by
		// the writer; replayed in order once the probe reports healthy.
		`CREATE TABLE IF NOT EXISTS memory_outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			worker TEXT NOT NULL DEFAULT '',
			conv_id INTEGER NOT NULL DEFAULT 0,
			kind TEXT NOT NULL DEFAULT 'worker_result',
			content TEXT NOT NULL,
			tags TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL
		)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("store: migrate: %w", err)
		}
	}
	if err := addColumn(s.db, "dispatch_runs", "requires_repo", "ALTER TABLE dispatch_runs ADD COLUMN requires_repo INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := addColumn(s.db, "dispatch_runs", "repo", "ALTER TABLE dispatch_runs ADD COLUMN repo TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumn(s.db, "messages", "job_id", "ALTER TABLE messages ADD COLUMN job_id TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumn(s.db, "messages", "artifact_ids", "ALTER TABLE messages ADD COLUMN artifact_ids TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	// Dismissing a card hides the run from the task rail; the row stays so
	// the weekly report still counts the work.
	if err := addColumn(s.db, "dispatch_runs", "dismissed", "ALTER TABLE dispatch_runs ADD COLUMN dismissed INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	// Task-efficiency P1 (issue #163): retries/redispatches of the same
	// request share one work_item_id and get distinct attempt numbers, so
	// the bill view can show every attempt and sum to the item total.
	if err := addColumn(s.db, "dispatch_runs", "work_item_id", "ALTER TABLE dispatch_runs ADD COLUMN work_item_id TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumn(s.db, "dispatch_runs", "attempt", "ALTER TABLE dispatch_runs ADD COLUMN attempt INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	// v1.6 spec 5.4 P0: retire console-side cost ledger. Rename cost_log to
	// cost_legacy_ro (read-only, dropped after 30 days). New installs never
	// create cost_log; existing installs migrate on first boot.
	if err := s.migrateCostLedgerRetirement(); err != nil {
		return err
	}
	return s.migrateConversationModelColumns()
}

const costLegacyRetention = 30 * 24 * time.Hour

func (s *Store) hasTable(name string) (bool, error) {
	var got string
	err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&got)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) migrateCostLedgerRetirement() error {
	exists, err := s.hasTable("cost_log")
	if err != nil {
		return fmt.Errorf("store: probe cost_log: %w", err)
	}
	legacyExists, err := s.hasTable("cost_legacy_ro")
	if err != nil {
		return fmt.Errorf("store: probe cost_legacy_ro: %w", err)
	}
	if exists {
		if legacyExists {
			return fmt.Errorf("store: both cost_log and cost_legacy_ro exist; manual migration required")
		}
		if _, err := s.db.Exec(`ALTER TABLE cost_log RENAME TO cost_legacy_ro`); err != nil {
			return fmt.Errorf("store: migrate cost_log rename: %w", err)
		}
		legacyExists = true
		log.Printf("store: renamed cost_log to cost_legacy_ro for 30-day read-only retention")
	}
	if !legacyExists {
		return nil
	}
	var stamp string
	err = s.db.QueryRow(`SELECT value FROM schema_meta WHERE key='cost_legacy_retired_at'`).Scan(&stamp)
	if err == sql.ErrNoRows {
		stamp = time.Now().UTC().Format(time.RFC3339)
		if _, err := s.db.Exec(`INSERT INTO schema_meta (key,value) VALUES ('cost_legacy_retired_at',?)`, stamp); err != nil {
			return fmt.Errorf("store: record cost ledger retirement: %w", err)
		}
		log.Printf("store: cost_legacy_ro retained read-only until %s", time.Now().UTC().Add(costLegacyRetention).Format(time.RFC3339))
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: read cost ledger retirement: %w", err)
	}
	retiredAt, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return fmt.Errorf("store: invalid cost ledger retirement timestamp %q: %w", stamp, err)
	}
	if time.Since(retiredAt) < costLegacyRetention {
		return nil
	}
	if _, err := s.db.Exec(`DROP TABLE cost_legacy_ro`); err != nil {
		return fmt.Errorf("store: drop expired cost ledger: %w", err)
	}
	if _, err := s.db.Exec(`DELETE FROM schema_meta WHERE key='cost_legacy_retired_at'`); err != nil {
		return fmt.Errorf("store: clear cost ledger retirement: %w", err)
	}
	log.Printf("store: dropped cost_legacy_ro after 30-day retention")
	return nil
}

// migrateConversationModelColumns adds the per-conversation provider/model
// columns to an existing database. Check-then-alter against PRAGMA
// table_info, so rerunning on every startup is a no-op — safe on restart
// and on databases created before the columns existed.
func (s *Store) migrateConversationModelColumns() error {
	rows, err := s.db.Query(`PRAGMA table_info(conversations)`)
	if err != nil {
		return fmt.Errorf("store: migrate: table_info conversations: %w", err)
	}
	defer rows.Close()
	existing := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return fmt.Errorf("store: migrate: scan table_info: %w", err)
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: migrate: table_info: %w", err)
	}
	for _, col := range []struct {
		name string
		ddl  string
	}{
		{"provider_id", `ALTER TABLE conversations ADD COLUMN provider_id TEXT NOT NULL DEFAULT ''`},
		{"model", `ALTER TABLE conversations ADD COLUMN model TEXT NOT NULL DEFAULT ''`},
	} {
		if existing[col.name] {
			continue
		}
		if _, err := s.db.Exec(col.ddl); err != nil {
			return fmt.Errorf("store: migrate: add conversations.%s: %w", col.name, err)
		}
		log.Printf("store: migrated conversations.%s column", col.name)
	}
	return nil
}

// addColumn runs ddl when column is missing from table. CREATE-IF-NOT-EXISTS
// cannot express this, and a bare ALTER fails on every startup after the
// first — hence the PRAGMA probe.
func addColumn(db *sql.DB, table, column, ddl string) error {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil // already migrated
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(ddl)
	return err
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// CreateConversation inserts a conversation and returns its ID.
func (s *Store) CreateConversation(user, title, kind, agentName, workdir string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO conversations (user, title, kind, agent_name, workdir, created_at) VALUES (?,?,?,?,?,?)`,
		user, title, kind, agentName, workdir, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("store: create conversation: %w", err)
	}
	return res.LastInsertId()
}

// ConversationModel returns the conversation's chosen model source.
func (s *Store) ConversationModel(convID int64) (providerID, model string, err error) {
	err = s.db.QueryRow(`SELECT provider_id, model FROM conversations WHERE id = ?`, convID).
		Scan(&providerID, &model)
	if err != nil {
		return "", "", fmt.Errorf("store: conversation model: %w", err)
	}
	return providerID, model, nil
}

// ConversationProviderUsers returns the IDs of conversations bound to a
// provider — the delete-confirmation consumer list (design v2 §4.1A).
func (s *Store) ConversationProviderUsers(providerID string) ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM conversations WHERE provider_id = ? LIMIT 50`, providerID)
	if err != nil {
		return nil, fmt.Errorf("store: conversation provider users: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListConversations returns conversations for a user, newest first.
func (s *Store) ListConversations(user string) ([]Conversation, error) {
	rows, err := s.db.Query(
		`SELECT id, user, title, kind, agent_name, workdir, provider_id, model, created_at
		 FROM conversations WHERE user = ? ORDER BY id DESC LIMIT 200`, user)
	if err != nil {
		return nil, fmt.Errorf("store: list conversations: %w", err)
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var c Conversation
		var created string
		if err := rows.Scan(&c.ID, &c.User, &c.Title, &c.Kind, &c.AgentName, &c.Workdir, &c.ProviderID, &c.Model, &created); err != nil {
			return nil, fmt.Errorf("store: scan conversation: %w", err)
		}
		c.CreatedAt, _ = time.Parse(time.RFC3339, created)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Conversation returns one conversation owned by user.
func (s *Store) Conversation(user string, id int64) (*Conversation, error) {
	var c Conversation
	var created string
	err := s.db.QueryRow(
		`SELECT id, user, title, kind, agent_name, workdir, provider_id, model, created_at
		 FROM conversations WHERE id = ? AND user = ?`, id, user).
		Scan(&c.ID, &c.User, &c.Title, &c.Kind, &c.AgentName, &c.Workdir, &c.ProviderID, &c.Model, &created)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("conversation %d not found for user", id)
	}
	if err != nil {
		return nil, fmt.Errorf("store: get conversation: %w", err)
	}
	c.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return &c, nil
}

// SetConversationModel persists the per-conversation provider/model binding.
// Empty values clear the binding (fall back to the provider default).
func (s *Store) SetConversationModel(user string, id int64, providerID, model string) error {
	res, err := s.db.Exec(
		`UPDATE conversations SET provider_id = ?, model = ? WHERE id = ? AND user = ?`,
		providerID, model, id, user)
	if err != nil {
		return fmt.Errorf("store: set conversation model: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("conversation %d not found for user", id)
	}
	return nil
}

const insertMessage = `INSERT INTO messages (conv_id, role, content, meta, created_at) VALUES (?,?,?,?,?)`

// AppendMessage inserts a message row.
func (s *Store) AppendMessage(convID int64, role, content, meta string) (int64, error) {
	res, err := s.db.Exec(insertMessage,
		convID, role, content, meta, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("store: append message: %w", err)
	}
	return res.LastInsertId()
}

// ListMessages returns all messages of a conversation in order.
func (s *Store) ListMessages(convID int64) ([]Message, error) {
	rows, err := s.db.Query(
		`SELECT id, conv_id, role, content, meta, job_id, artifact_ids, created_at FROM messages WHERE conv_id = ? ORDER BY id`, convID)
	if err != nil {
		return nil, fmt.Errorf("store: list messages: %w", err)
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var created, artifacts string
		if err := rows.Scan(&m.ID, &m.ConvID, &m.Role, &m.Content, &m.Meta, &m.JobID, &artifacts, &created); err != nil {
			return nil, fmt.Errorf("store: scan message: %w", err)
		}
		if err := json.Unmarshal([]byte(artifacts), &m.ArtifactIDs); err != nil {
			return nil, fmt.Errorf("store: decode message %d artifacts: %w", m.ID, err)
		}
		if m.ArtifactIDs == nil {
			m.ArtifactIDs = []string{}
		}
		m.CreatedAt, _ = time.Parse(time.RFC3339, created)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) queryLegacyCost(query string, args ...any) (*sql.Rows, error) {
	exists, err := s.hasTable("cost_legacy_ro")
	if err != nil || !exists {
		return nil, err
	}
	return s.db.Query(query, args...)
}

// UsageParticipant is one brain or named worker in the selected reporting window.
type UsageParticipant struct {
	Role     string `json:"role"`
	Name     string `json:"name"`
	Input    int64  `json:"tokens_in"`
	Output   int64  `json:"tokens_out"`
	Records  int64  `json:"records"`
	Measured int64  `json:"measured"`
}

type usageBucket struct {
	BrainMeasured  int64   `json:"brain_measured"`
	WorkerMeasured int64   `json:"worker_measured"`
	Bucket         string  `json:"bucket"`
	BrainIn        int64   `json:"brain_tokens_in"`
	BrainOut       int64   `json:"brain_tokens_out"`
	WorkIn         int64   `json:"worker_tokens_in"`
	WorkOut        int64   `json:"worker_tokens_out"`
	BrainUSD       float64 `json:"brain_cost_usd"`
	WorkUSD        float64 `json:"worker_cost_usd"`
}

// UsageDashboard derives the timeline, daily activity and per-worker sums from
// one user-scoped SQLite result. Legacy MCP rows keep their original attribution.
// tzOffsetMin is the viewer's UTC offset in minutes (Taipei = 480): "today",
// day buckets and the hour axis follow the viewer's wall clock, so usage at
// 00:00–08:00 Taipei lands on that day instead of the previous UTC day.
func (s *Store) UsageDashboard(user, rangeID string, tzOffsetMin int, workers ...string) (map[string]any, error) {
	return s.usageDashboardAt(time.Now(), user, rangeID, tzOffsetMin, workers...)
}

func (s *Store) usageDashboardAt(now time.Time, user, rangeID string, tzOffsetMin int, workers ...string) (map[string]any, error) {
	if tzOffsetMin < -14*60 || tzOffsetMin > 14*60 {
		return nil, fmt.Errorf("store: tz offset %d out of range", tzOffsetMin)
	}
	loc := time.FixedZone("viewer", tzOffsetMin*60)
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	end := today.Format(time.DateOnly)
	start, unit, timestampLen := "", "day", 10
	var from time.Time
	switch rangeID {
	case "today":
		from, unit, timestampLen = today, "hour", 13
	case "week":
		from = today.AddDate(0, 0, -6)
	case "month":
		from = today.AddDate(0, 0, -29)
	case "all":
		unit = "month"
	default:
		return nil, fmt.Errorf("store: unknown range %q", rangeID)
	}
	fromQ := ""
	if !from.IsZero() {
		start, fromQ = from.Format(time.DateOnly), from.UTC().Format(time.RFC3339)
	}
	rows, err := s.queryLegacyCost(`SELECT substr(COALESCE(strftime('%Y-%m-%d %H', created_at, ?), ''),1,?), source, COUNT(*),
          SUM(CASE WHEN tokens_in > 0 OR tokens_out > 0 THEN 1 ELSE 0 END),
          SUM(tokens_in), SUM(tokens_out), SUM(cost_usd)
        FROM cost_legacy_ro WHERE (user = ? OR user = 'mcp-brain')
          AND created_at >= ? AND created_at < ?
        GROUP BY 1,2 ORDER BY 1,2`, fmt.Sprintf("%+d minutes", tzOffsetMin), timestampLen, user, fromQ,
		today.AddDate(0, 0, 1).UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	if rows != nil {
		defer rows.Close()
	}
	brain := UsageParticipant{Role: "brain", Name: "Brain"}
	named := map[string]*UsageParticipant{}
	worker := func(name string) *UsageParticipant {
		if named[name] == nil {
			named[name] = &UsageParticipant{Role: "worker", Name: name}
		}
		return named[name]
	}
	for _, name := range workers {
		if name != "" {
			worker(name)
		}
	}
	type activity struct {
		Day      string `json:"day"`
		Tokens   int64  `json:"tokens"`
		Measured int64  `json:"measured"`
	}
	daily := []activity{}
	buckets := []usageBucket{}
	var records, measured int64
	var brainUSD, workerUSD float64
	for rows != nil && rows.Next() {
		var stamp, source string
		var n, m, in, out int64
		var cost float64
		if err := rows.Scan(&stamp, &source, &n, &m, &in, &out, &cost); err != nil {
			return nil, err
		}
		if len(stamp) < timestampLen {
			return nil, fmt.Errorf("store: invalid usage timestamp %q", stamp)
		}
		day, bucket := stamp[:10], stamp
		switch unit {
		case "month":
			bucket = stamp[:7]
		case "hour":
			bucket = stamp[11:13]
		}
		if len(buckets) == 0 || buckets[len(buckets)-1].Bucket != bucket {
			buckets = append(buckets, usageBucket{Bucket: bucket})
		}
		if len(daily) == 0 || daily[len(daily)-1].Day != day {
			daily = append(daily, activity{Day: day})
		}
		d := &daily[len(daily)-1]
		d.Tokens += in + out
		d.Measured += m
		b := &buckets[len(buckets)-1]
		who := &brain
		if name, ok := strings.CutPrefix(source, "agent:"); ok {
			who = worker(name)
			b.WorkerMeasured += m
			b.WorkIn += in
			b.WorkOut += out
			b.WorkUSD += cost
			workerUSD += cost
		} else {
			b.BrainMeasured += m
			b.BrainIn += in
			b.BrainOut += out
			b.BrainUSD += cost
			brainUSD += cost
		}
		who.Input += in
		who.Output += out
		who.Records += n
		who.Measured += m
		records += n
		measured += m
	}
	if rows != nil {
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	participants := []UsageParticipant{brain}
	var workerTokens int64
	for _, w := range named {
		participants = append(participants, *w)
		workerTokens += w.Input + w.Output
	}
	sorted := participants[1:]
	sort.Slice(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Input+a.Output == b.Input+b.Output {
			return a.Name < b.Name
		}
		return a.Input+a.Output > b.Input+b.Output
	})
	if start == "" && len(daily) > 0 {
		start = daily[0].Day
	}
	round4 := func(v float64) float64 { return math.Round(v*10000) / 10000 }
	for i := range buckets {
		buckets[i].BrainUSD = round4(buckets[i].BrainUSD)
		buckets[i].WorkUSD = round4(buckets[i].WorkUSD)
	}
	return map[string]any{"range": rangeID, "bucket_unit": unit, "start": start, "end": end, "buckets": buckets, "daily": daily, "participants": participants,
		"totals": map[string]any{"brain_tokens": brain.Input + brain.Output, "worker_tokens": workerTokens, "brain_cost_usd": round4(brainUSD), "worker_cost_usd": round4(workerUSD), "records": records, "measured": measured}}, nil
}

// UsageSeriesDays is how far back UsageSeries reaches: 53 full weeks, enough
// for a year-long activity calendar that starts on a Monday.
const UsageSeriesDays = 371

// UsageSeries buckets the user's token log by local day and participant for
// the last UsageSeriesDays days, plus hourly totals for today and yesterday.
// tzOffsetMin is the viewer's UTC offset in minutes (Taipei = 480), so "today"
// and the hour axis match the viewer's wall clock instead of UTC.
func (s *Store) UsageSeries(user string, tzOffsetMin int, workers ...string) (map[string]any, error) {
	return s.usageSeriesAt(time.Now(), user, tzOffsetMin, workers...)
}

func (s *Store) usageSeriesAt(now time.Time, user string, tzOffsetMin int, workers ...string) (map[string]any, error) {
	if tzOffsetMin < -14*60 || tzOffsetMin > 14*60 {
		return nil, fmt.Errorf("store: tz offset %d out of range", tzOffsetMin)
	}
	loc := time.FixedZone("viewer", tzOffsetMin*60)
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1).Format(time.DateOnly)
	todayID := today.Format(time.DateOnly)
	since := today.AddDate(0, 0, -(UsageSeriesDays - 1))
	modifier := fmt.Sprintf("%+d minutes", tzOffsetMin)
	rows, err := s.queryLegacyCost(`SELECT strftime('%Y-%m-%d %H', created_at, ?) AS h, source,
          SUM(tokens_in) + SUM(tokens_out), COUNT(*),
          SUM(CASE WHEN tokens_in > 0 OR tokens_out > 0 THEN 1 ELSE 0 END)
        FROM cost_legacy_ro WHERE (user = ? OR user = 'mcp-brain') AND created_at >= ?
        GROUP BY 1, 2 ORDER BY 1`, modifier, user, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, fmt.Errorf("store: usage series: %w", err)
	}
	if rows != nil {
		defer rows.Close()
	}
	type series struct {
		Name  string `json:"name"`
		Role  string `json:"role"`
		Total int64  `json:"total"`
		index int
	}
	type day struct {
		Day      string  `json:"day"`
		Total    int64   `json:"total"`
		Records  int64   `json:"records"`
		Measured int64   `json:"measured"`
		Values   []int64 `json:"values"`
	}
	keys := map[string]*series{"brain": {Name: "Brain", Role: "brain"}}
	order := []*series{keys["brain"]}
	pick := func(source string) *series {
		name, ok := strings.CutPrefix(source, "agent:")
		if !ok {
			return keys["brain"]
		}
		if keys["w:"+name] == nil {
			keys["w:"+name] = &series{Name: name, Role: "worker", index: len(order)}
			order = append(order, keys["w:"+name])
		}
		return keys["w:"+name]
	}
	for _, name := range workers {
		if name != "" {
			pick("agent:" + name)
		}
	}
	type cell struct {
		day     string
		who     *series
		tokens  int64
		records int64
		measure int64
	}
	var cells []cell
	hours := map[string][]int64{todayID: make([]int64, 24), yesterday: make([]int64, 24)}
	for rows != nil && rows.Next() {
		var stamp sql.NullString
		var source string
		var tokens, n, m int64
		if err := rows.Scan(&stamp, &source, &tokens, &n, &m); err != nil {
			return nil, err
		}
		if !stamp.Valid || len(stamp.String) < 13 {
			continue // unparsable legacy timestamp
		}
		d, h := stamp.String[:10], stamp.String[11:13]
		if hh, ok := hours[d]; ok {
			var hour int
			fmt.Sscanf(h, "%d", &hour)
			if hour >= 0 && hour < 24 {
				hh[hour] += tokens
			}
		}
		who := pick(source)
		who.Total += tokens
		cells = append(cells, cell{d, who, tokens, n, m})
	}
	if rows != nil {
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	// Brain stays first; workers by total so the biggest stack sits next to it.
	workersOnly := order[1:]
	sort.SliceStable(workersOnly, func(i, j int) bool {
		if workersOnly[i].Total == workersOnly[j].Total {
			return workersOnly[i].Name < workersOnly[j].Name
		}
		return workersOnly[i].Total > workersOnly[j].Total
	})
	for i, sr := range order {
		sr.index = i
	}
	days := []day{}
	byDay := map[string]int{}
	for _, c := range cells {
		i, ok := byDay[c.day]
		if !ok {
			i = len(days)
			byDay[c.day] = i
			days = append(days, day{Day: c.day, Values: make([]int64, len(order))})
		}
		d := &days[i]
		d.Total += c.tokens
		d.Records += c.records
		d.Measured += c.measure
		d.Values[c.who.index] += c.tokens
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Day < days[j].Day })
	firstDay := ""
	var first sql.NullString
	if rows != nil {
		if err := s.db.QueryRow(`SELECT MIN(created_at) FROM cost_legacy_ro WHERE user = ? OR user = 'mcp-brain'`, user).Scan(&first); err == nil && first.Valid {
			if t, err := time.Parse(time.RFC3339, first.String); err == nil {
				firstDay = t.In(loc).Format(time.DateOnly)
			}
		}
	}
	out := make([]series, len(order))
	for i, sr := range order {
		out[i] = *sr
	}
	return map[string]any{
		"tz_offset_min": tzOffsetMin, "today": todayID, "start": since.Format(time.DateOnly), "first_day": firstDay,
		"series": out, "days": days,
		"hours": map[string]any{"today": hours[todayID], "yesterday": hours[yesterday]},
	}, nil
}

// CostReport aggregates cost per day for a user.
func (s *Store) CostReport(user string) ([]map[string]any, error) {
	rows, err := s.queryLegacyCost(
		`SELECT substr(created_at, 1, 10) AS day, source, COUNT(*) AS calls,
		        ROUND(SUM(cost_usd), 4) AS cost_usd, SUM(tokens_in) AS tokens_in, SUM(tokens_out) AS tokens_out
		 FROM cost_legacy_ro WHERE user = ? GROUP BY day, source ORDER BY day DESC LIMIT 60`, user)
	if err != nil {
		return nil, fmt.Errorf("store: cost report: %w", err)
	}
	out := []map[string]any{}
	if rows != nil {
		defer rows.Close()
	}
	for rows != nil && rows.Next() {
		var day, source string
		var calls int
		var cost float64
		var tin, tout sql.NullInt64
		if err := rows.Scan(&day, &source, &calls, &cost, &tin, &tout); err != nil {
			return nil, fmt.Errorf("store: scan cost report: %w", err)
		}
		out = append(out, map[string]any{
			"day": day, "source": source, "calls": calls, "cost_usd": cost,
			"tokens_in": tin.Int64, "tokens_out": tout.Int64,
		})
	}
	if rows != nil {
		return out, rows.Err()
	}
	return out, nil
}

// WorkerSpend aggregates per-worker cost rows (source "agent:<name>") over
// all time, keyed by source, for the dashboard Workers tab.
func (s *Store) WorkerSpend(user string) (map[string]map[string]any, error) {
	// Legacy rows dispatched by the brain's MCP sidecar carry user
	// "mcp-brain" (no auth context there); count them for the requesting
	// user so historical worker spend is not invisible.
	rows, err := s.queryLegacyCost(
		`SELECT source, COUNT(*) AS calls, ROUND(SUM(cost_usd), 4) AS cost_usd,
		        SUM(tokens_in) AS tokens_in, SUM(tokens_out) AS tokens_out,
		        MAX(created_at) AS last_run
		 FROM cost_legacy_ro
		 WHERE source LIKE 'agent:%' AND (user = ? OR user = 'mcp-brain')
		 GROUP BY source`, user)
	if err != nil {
		return nil, fmt.Errorf("store: worker spend: %w", err)
	}
	out := map[string]map[string]any{}
	if rows != nil {
		defer rows.Close()
	}
	for rows != nil && rows.Next() {
		var source, last string
		var calls int
		var cost float64
		var tin, tout sql.NullInt64
		if err := rows.Scan(&source, &calls, &cost, &tin, &tout, &last); err != nil {
			return nil, fmt.Errorf("store: scan worker spend: %w", err)
		}
		out[source] = map[string]any{
			"calls": calls, "cost_usd": cost,
			"tokens_in": tin.Int64, "tokens_out": tout.Int64, "last_run": last,
		}
	}
	if rows != nil {
		return out, rows.Err()
	}
	return out, nil
}

// LogFailure records one failure-tag row (MAST taxonomy, issue #4):
// category is fc1_brief | fc2_handoff | fc3_tool | other.
func (s *Store) LogFailure(convID int64, user, agentName, category, note string) error {
	if _, err := s.db.Exec(
		`INSERT INTO failure_tags (conv_id, user, agent, category, note, created_at) VALUES (?,?,?,?,?,?)`,
		convID, user, agentName, category, note, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("store: log failure: %w", err)
	}
	return nil
}

// ListFailures returns recent failure tags for a user, newest first.
func (s *Store) ListFailures(user string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(
		`SELECT id, conv_id, agent, category, note, created_at
		 FROM failure_tags WHERE user = ? ORDER BY id DESC LIMIT ?`, user, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list failures: %w", err)
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, convID int64
		var agentName, category, note, created string
		if err := rows.Scan(&id, &convID, &agentName, &category, &note, &created); err != nil {
			return nil, fmt.Errorf("store: scan failures: %w", err)
		}
		out = append(out, map[string]any{
			"id": id, "conv_id": convID, "agent": agentName,
			"category": category, "note": note, "created_at": created,
		})
	}
	return out, rows.Err()
}

// FailuresForExport returns every failure tag for a user in chronological
// order (JSONL export feed).
func (s *Store) FailuresForExport(user string) ([]map[string]any, error) {
	rows, err := s.db.Query(
		`SELECT id, conv_id, agent, category, note, created_at
		 FROM failure_tags WHERE user = ? ORDER BY id ASC`, user)
	if err != nil {
		return nil, fmt.Errorf("store: export failures: %w", err)
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, convID int64
		var agentName, category, note, created string
		if err := rows.Scan(&id, &convID, &agentName, &category, &note, &created); err != nil {
			return nil, fmt.Errorf("store: scan export failures: %w", err)
		}
		out = append(out, map[string]any{
			"id": id, "conv_id": convID, "agent": agentName,
			"category": category, "note": note, "created_at": created,
		})
	}
	return out, rows.Err()
}

// DeleteConversation removes a conversation and its messages.
func (s *Store) DeleteConversation(user string, id int64) error {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE conv_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete messages: %w", err)
	}
	res, err := s.db.Exec(`DELETE FROM conversations WHERE id = ? AND user = ?`, id, user)
	if err != nil {
		return fmt.Errorf("store: delete conversation: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: conversation %d not found for user", id)
	}
	return nil
}

// RenameConversation sets a new title on a conversation owned by user.
func (s *Store) RenameConversation(user string, id int64, title string) error {
	res, err := s.db.Exec(`UPDATE conversations SET title = ? WHERE id = ? AND user = ?`, title, id, user)
	if err != nil {
		return fmt.Errorf("store: rename conversation: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: conversation %d not found for user", id)
	}
	return nil
}

// DispatchRunRow is one background dispatch, persisted so the run history
// and unread state survive console restarts.
type DispatchRunRow struct {
	ID           int64
	ConvID       int64
	User         string
	Worker       string
	Agent        string
	Task         string
	RequiresRepo bool
	Repo         string
	Status       string
	StartedAt    string
	FinishedAt   string
	ElapsedS     int
	CostUSD      float64
	TokensIn     int
	TokensOut    int
	Detail       string
	Result       string
	Error        string
	Read         bool
	WorkItemID   string
	Attempt      int
}

// CreateDispatchRun inserts a row and returns its ID. Rows are bound to a
// work item on insert (issue #163): a prior run with the same conversation,
// worker and task text keeps its work_item_id and this run becomes the next
// attempt; otherwise the run starts a new work item keyed by its own row id.
func (s *Store) CreateDispatchRun(r *DispatchRunRow) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO dispatch_runs (conv_id, user, worker, agent, task, status, started_at, finished_at,
		  elapsed_s, cost_usd, tokens_in, tokens_out, detail, result, error, read, requires_repo, repo)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ConvID, r.User, r.Worker, r.Agent, r.Task, r.Status, r.StartedAt, r.FinishedAt,
		r.ElapsedS, r.CostUSD, r.TokensIn, r.TokensOut, r.Detail, r.Result, r.Error, r.Read, r.RequiresRepo, r.Repo)
	if err != nil {
		return 0, fmt.Errorf("store: create dispatch run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: create dispatch run: last insert id: %w", err)
	}
	if r.ConvID > 0 && r.Worker != "" {
		var wi string
		var maxAttempt int
		scanErr := s.db.QueryRow(
			`SELECT COALESCE(MAX(work_item_id),''), COALESCE(MAX(attempt),0) FROM dispatch_runs
			 WHERE conv_id=? AND worker=? AND task=? AND work_item_id<>'' AND id<>?`,
			r.ConvID, r.Worker, r.Task, id).Scan(&wi, &maxAttempt)
		switch {
		case scanErr == nil && wi != "":
			r.WorkItemID, r.Attempt = wi, maxAttempt+1
		default:
			if scanErr != nil && scanErr != sql.ErrNoRows {
				return id, fmt.Errorf("store: work item lookup run %d: %w", id, scanErr)
			}
			r.WorkItemID, r.Attempt = fmt.Sprintf("WI-%d", id), 1
		}
		if _, err := s.db.Exec(`UPDATE dispatch_runs SET work_item_id=?, attempt=? WHERE id=?`, r.WorkItemID, r.Attempt, id); err != nil {
			return id, fmt.Errorf("store: bind work item run %d: %w", id, err)
		}
	}
	return id, nil
}

// SaveDispatchRun writes the full row back (status transitions and final
// accounting are the only writers).
func (s *Store) SaveDispatchRun(r *DispatchRunRow) error {
	return saveDispatchRun(s.db.Exec, r)
}

// FinishDispatchWithReceipt makes a chat receipt visible in the same commit
// as its terminal card, including after a console restart.
func (s *Store) FinishDispatchWithReceipt(r *DispatchRunRow, content, meta string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveDispatchRun(tx.Exec, r); err != nil {
		return err
	}
	if _, err := tx.Exec(insertMessage, r.ConvID, "assistant", content, meta, r.FinishedAt); err != nil {
		return err
	}
	return tx.Commit()
}

func saveDispatchRun(exec func(string, ...any) (sql.Result, error), r *DispatchRunRow) error {
	_, err := exec(
		`UPDATE dispatch_runs SET status=?, started_at=?, finished_at=?, elapsed_s=?, cost_usd=?,
		  tokens_in=?, tokens_out=?, detail=?, result=?, error=?, read=? WHERE id=?`,
		r.Status, r.StartedAt, r.FinishedAt, r.ElapsedS, r.CostUSD,
		r.TokensIn, r.TokensOut, r.Detail, r.Result, r.Error, r.Read, r.ID)
	if err != nil {
		return fmt.Errorf("store: save dispatch run %d: %w", r.ID, err)
	}
	return nil
}

// AckDispatchRuns marks every finished run of one conversation as seen.
func (s *Store) AckDispatchRuns(convID int64) error {
	_, err := s.db.Exec(`UPDATE dispatch_runs SET read=1 WHERE conv_id=? AND status IN ('done','blocked')`, convID)
	if err != nil {
		return fmt.Errorf("store: ack dispatch runs: %w", err)
	}
	return nil
}

// ListDispatchRuns returns the most recent runs still on the task rail (not
// dismissed), oldest first (list order is the caller's concern; the registry
// wants append order).
func (s *Store) ListDispatchRuns(limit int) ([]*DispatchRunRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := s.db.Query(
		`SELECT id, conv_id, user, worker, agent, task, status, started_at, finished_at,
		  elapsed_s, cost_usd, tokens_in, tokens_out, detail, result, error, read, requires_repo, repo,
		  work_item_id, attempt
		 FROM dispatch_runs WHERE dismissed=0 ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list dispatch runs: %w", err)
	}
	defer rows.Close()
	var out []*DispatchRunRow
	for rows.Next() {
		var r DispatchRunRow
		if err := rows.Scan(&r.ID, &r.ConvID, &r.User, &r.Worker, &r.Agent, &r.Task, &r.Status,
			&r.StartedAt, &r.FinishedAt, &r.ElapsedS, &r.CostUSD, &r.TokensIn, &r.TokensOut,
			&r.Detail, &r.Result, &r.Error, &r.Read, &r.RequiresRepo, &r.Repo,
			&r.WorkItemID, &r.Attempt); err != nil {
			return nil, fmt.Errorf("store: scan dispatch run: %w", err)
		}
		out = append(out, &r)
	}
	// reverse into ascending id order
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// GetDispatchRun reads one run row by id; a missing id returns (nil, nil).
func (s *Store) GetDispatchRun(id int64) (*DispatchRunRow, error) {
	row := s.db.QueryRow(
		`SELECT id, conv_id, user, worker, agent, task, status, started_at, finished_at,
		  elapsed_s, cost_usd, tokens_in, tokens_out, detail, result, error, read, requires_repo, repo,
		  work_item_id, attempt
		 FROM dispatch_runs WHERE id=?`, id)
	var r DispatchRunRow
	err := row.Scan(&r.ID, &r.ConvID, &r.User, &r.Worker, &r.Agent, &r.Task, &r.Status,
		&r.StartedAt, &r.FinishedAt, &r.ElapsedS, &r.CostUSD, &r.TokensIn, &r.TokensOut,
		&r.Detail, &r.Result, &r.Error, &r.Read, &r.RequiresRepo, &r.Repo,
		&r.WorkItemID, &r.Attempt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: get dispatch run %d: %w", id, err)
	}
	return &r, nil
}

// ListDispatchRunsByWorkItem returns every run bound to one work item,
// attempt order, dismissed rows included — superseded failed attempts are
// part of the item's bill and must stay visible (issue #163).
func (s *Store) ListDispatchRunsByWorkItem(workItemID string) ([]*DispatchRunRow, error) {
	if workItemID == "" {
		return nil, fmt.Errorf("store: list dispatch runs by work item: empty id")
	}
	rows, err := s.db.Query(
		`SELECT id, conv_id, user, worker, agent, task, status, started_at, finished_at,
		  elapsed_s, cost_usd, tokens_in, tokens_out, detail, result, error, read, requires_repo, repo,
		  work_item_id, attempt
		 FROM dispatch_runs WHERE work_item_id=? ORDER BY attempt ASC, id ASC`, workItemID)
	if err != nil {
		return nil, fmt.Errorf("store: list dispatch runs by work item: %w", err)
	}
	defer rows.Close()
	var out []*DispatchRunRow
	for rows.Next() {
		var r DispatchRunRow
		if err := rows.Scan(&r.ID, &r.ConvID, &r.User, &r.Worker, &r.Agent, &r.Task, &r.Status,
			&r.StartedAt, &r.FinishedAt, &r.ElapsedS, &r.CostUSD, &r.TokensIn, &r.TokensOut,
			&r.Detail, &r.Result, &r.Error, &r.Read, &r.RequiresRepo, &r.Repo,
			&r.WorkItemID, &r.Attempt); err != nil {
			return nil, fmt.Errorf("store: scan dispatch run by work item: %w", err)
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// ConversationDispatchTotals aggregates every dispatch run of one
// conversation — the "stage" row of the bill view (the multi-step plan
// chain), independent of cost_log and never summed with it.
type ConversationDispatchTotals struct {
	Runs    int
	Tokens  int
	CostUSD float64
}

func (s *Store) ConversationDispatchTotals(convID int64) (ConversationDispatchTotals, error) {
	var t ConversationDispatchTotals
	err := s.db.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(tokens_in+tokens_out),0), COALESCE(SUM(cost_usd),0)
		 FROM dispatch_runs WHERE conv_id=?`, convID).
		Scan(&t.Runs, &t.Tokens, &t.CostUSD)
	if err != nil {
		return t, fmt.Errorf("store: conversation dispatch totals: %w", err)
	}
	return t, nil
}
func (s *Store) DismissDispatchRun(id int64) error {
	_, err := s.db.Exec(`UPDATE dispatch_runs SET dismissed=1 WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("store: dismiss dispatch run %d: %w", id, err)
	}
	return nil
}

// ClearFinishedDispatchRuns takes every terminal run off the task rail; the
// rows are kept for the weekly report (see DismissDispatchRun).
func (s *Store) ClearFinishedDispatchRuns() error {
	_, err := s.db.Exec(`UPDATE dispatch_runs SET dismissed=1 WHERE dismissed=0 AND status IN ('done','blocked','error')`)
	if err != nil {
		return fmt.Errorf("store: clear finished dispatch runs: %w", err)
	}
	return nil
}

// MemoryEvent is one worker-result lesson queued for the (optional)
// fusion-memory service. Buffered in memory_outbox while the service is
// unreachable, replayed FIFO once it is healthy again.
type MemoryEvent struct {
	ID        int64
	Worker    string
	ConvID    int64
	Kind      string
	Content   string
	Tags      string
	CreatedAt string
}

const memoryOutboxCap = 1000

// EnqueueMemoryEvent buffers an event for later delivery. The cap keeps a
// long offline stretch from growing the table without bound — oldest rows
// are trimmed first (FIFO loss is acceptable for observability-grade data).
func (s *Store) EnqueueMemoryEvent(e *MemoryEvent) error {
	if _, err := s.db.Exec(
		`INSERT INTO memory_outbox (worker, conv_id, kind, content, tags, created_at)
		 VALUES (?,?,?,?,?,?)`,
		e.Worker, e.ConvID, e.Kind, e.Content, e.Tags, e.CreatedAt); err != nil {
		return fmt.Errorf("store: enqueue memory event: %w", err)
	}
	if _, err := s.db.Exec(
		`DELETE FROM memory_outbox WHERE id <= (
			SELECT id FROM memory_outbox ORDER BY id DESC LIMIT 1 OFFSET ?)`,
		memoryOutboxCap); err != nil {
		return fmt.Errorf("store: trim memory outbox: %w", err)
	}
	return nil
}

// PendingMemoryEvents returns buffered events in FIFO order.
func (s *Store) PendingMemoryEvents(limit int) ([]MemoryEvent, error) {
	rows, err := s.db.Query(
		`SELECT id, worker, conv_id, kind, content, tags, created_at
		 FROM memory_outbox ORDER BY id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: pending memory events: %w", err)
	}
	defer rows.Close()
	var out []MemoryEvent
	for rows.Next() {
		var e MemoryEvent
		if err := rows.Scan(&e.ID, &e.Worker, &e.ConvID, &e.Kind, &e.Content, &e.Tags, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: scan memory event: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteMemoryEvents removes replayed rows.
func (s *Store) DeleteMemoryEvents(ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	q := `DELETE FROM memory_outbox WHERE id IN (` +
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	if _, err := s.db.Exec(q, args...); err != nil {
		return fmt.Errorf("store: delete memory events: %w", err)
	}
	return nil
}
