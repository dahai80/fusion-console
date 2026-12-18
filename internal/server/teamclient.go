// Team view client (T4b, issue #6): a pure-observer poller over the
// agent-studio daemon's UDS JSON-RPC socket (newline-delimited JSON-RPC 2.0,
// _auth JWT enforced). The console stores no team state — every field in the
// snapshot comes from the daemon, refreshed on a fixed interval and cached in
// memory for the /api/team/view handler.
package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
)

// teamSnapshot is the last successful poll (or the connection failure).
type teamSnapshot struct {
	FetchedAt time.Time                 `json:"fetched_at"`
	Connected bool                      `json:"connected"`
	Team      string                    `json:"team,omitempty"`
	Error     string                    `json:"error,omitempty"`
	Tasks     []map[string]any          `json:"tasks"`
	Roster    []map[string]any          `json:"roster"`
	Health    map[string]any            `json:"health"`
	Limits    map[string]any            `json:"limits"`
	Brief     map[string][]briefWarning `json:"brief_warnings"` // task_id -> warnings
	Alerts    []string                  `json:"alerts"`
	Lifecycle string                    `json:"lifecycle,omitempty"` // ACTIVE / PAUSED / ... from teams.status
}

// teamDialer holds the mutable client state (JWT cache + snapshot).
type teamDialer struct {
	mu          sync.Mutex
	jwt         string
	jwtExp      time.Time
	loopbackKey string
	snap        *teamSnapshot
}

// storeStudioAPIKey persists a loopback-bootstrapped key; swappable in tests.
var storeStudioAPIKey = config.StoreAPIKey

const teamPollInterval = 5 * time.Second

// studioSocketPath resolves the daemon's UDS socket: env override first, then
// the default /tmp/fusion-studio.sock written by agent-studio's start.sh.
func studioSocketPath() string {
	if p := os.Getenv("FUSION_STUDIO_SOCKET"); p != "" {
		return p
	}
	return "/tmp/fusion-studio.sock"
}

// teamRPC opens a UDS connection, returns one JSON-RPC result, closes it.
// Per-call connections keep the client stateless — the poll is a handful of
// requests every 5s, cheap at team-observability scale.
func teamRPC(socketPath, jwt, method string, params map[string]any) (map[string]any, error) {
	conn, err := net.DialTimeout("unix", socketPath, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %v", socketPath, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if params == nil {
		params = map[string]any{}
	}
	if jwt != "" {
		// daemon expects _auth as {"jwt": <token>} (rpc_auth.authenticate_rpc)
		params["_auth"] = map[string]any{"jwt": jwt}
	}
	reqID := time.Now().UnixNano()
	req, err := jsonMarshal(map[string]any{
		"jsonrpc": "2.0", "id": reqID, "method": method, "params": params,
	})
	if err != nil {
		return nil, fmt.Errorf("encode %s: %v", method, err)
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, fmt.Errorf("write %s: %v", method, err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("read %s: %v", method, err)
	}
	var resp struct {
		ID     any            `json:"id"`
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := jsonUnmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("decode %s: %v", method, err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("%s: rpc error %d: %s", method, resp.Error.Code, resp.Error.Message)
	}
	return resp.Result, nil
}

// teamRPCError carries the daemon's structured error payload (issue #747):
// a stable reason_code, the internal message, and the operator-facing hint.
// Code is empty for legacy daemons that only return {"status":"error"}.
type teamRPCError struct {
	Code    string
	Message string
	Hint    string
}

func (e *teamRPCError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Message
}

// teamResult inspects a daemon result map: the teams.* dispatchers return
// {"status":"error", ...} as a *successful* RPC result, so every caller must
// route results through here to have failures surfaced as *teamRPCError.
func teamResult(res map[string]any) (map[string]any, error) {
	if res == nil || res["status"] != "error" {
		return res, nil
	}
	msg, _ := res["message"].(string)
	code, _ := res["reason_code"].(string)
	hint, _ := res["hint"].(string)
	return res, &teamRPCError{Code: code, Message: msg, Hint: hint}
}

func isTeamAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "rpc error 401") || strings.Contains(msg, "jwt expired") || strings.Contains(msg, "malformed jwt")
}

func (s *Server) teamInvalidateJWT() {
	s.team.mu.Lock()
	s.team.jwt = ""
	s.team.jwtExp = time.Time{}
	s.team.mu.Unlock()
}

// teamCall runs one authenticated UDS RPC against agent-studio, transparently
// refreshing the cached JWT once when the daemon rejects an expired or
// invalidated token with 401.
func (s *Server) teamCall(method string, params map[string]any) (map[string]any, error) {
	jwt, err := s.teamEnsureJWT()
	if err != nil {
		return nil, err
	}
	res, err := teamRPC(studioSocketPath(), jwt, method, params)
	if err != nil && isTeamAuthError(err) {
		s.teamInvalidateJWT()
		if jwt2, err2 := s.teamEnsureJWT(); err2 == nil {
			res, err = teamRPC(studioSocketPath(), jwt2, method, params)
		}
	}
	return res, err
}

// teamEnsureJWT exchanges the configured apikey for a daemon JWT (cached until
// shortly before expiry). When no API key is configured yet, it attempts a
// local peer-uid-verified apikey.loopback_create bootstrap over the UDS socket
// so a fresh Console+Studio install works out of the box.
func (s *Server) teamEnsureJWT() (string, error) {
	s.team.mu.Lock()
	jwt := s.team.jwt
	exp := s.team.jwtExp
	cachedKey := s.team.loopbackKey
	s.team.mu.Unlock()
	if jwt != "" && (exp.IsZero() || time.Now().Before(exp.Add(-time.Minute))) {
		return jwt, nil
	}
	keyID := strings.TrimSpace(s.cfg.AgentStudio.APIKeyID)
	if keyID == "" {
		keyID = "agent-studio"
	}
	apikey, err := config.GetAPIKey(keyID)
	if (err != nil || apikey == "") && cachedKey != "" {
		apikey = cachedKey
	}
	if apikey == "" {
		bootRes, bootErr := teamRPC(studioSocketPath(), "", "apikey.loopback_create", map[string]any{"name": "fusion-console"})
		if bootErr == nil {
			if sec, _ := bootRes["key_secret"].(string); sec != "" {
				apikey = sec
				s.team.mu.Lock()
				s.team.loopbackKey = sec
				s.team.mu.Unlock()
				if err := storeStudioAPIKey(keyID, sec); err != nil {
					log.Printf("server: studio loopback key cached in memory (keychain unavailable): %v", err)
				}
			}
		} else if strings.Contains(bootErr.Error(), "connect:") {
			return "", fmt.Errorf("agent-studio daemon is not running (socket %s) — start or install it from the Team page", studioSocketPath())
		}
	}
	if apikey == "" {
		return "", fmt.Errorf("no agent-studio apikey (set FUSION_CONSOLE_APIKEY_%s or store it in the keychain)", keyID)
	}
	// loginWith tracks whether the key came from the keychain (a stale key
	// against an isolated/re-initialized daemon must fall back to loopback
	// bootstrap below) or from a previous loopback bootstrap (retrying would
	// loop on the same rejected secret).
	loginWith := func(key string) (map[string]any, string, error) {
		res, err := teamRPC(studioSocketPath(), "", "auth.login", map[string]any{"apikey": key})
		if err != nil {
			// A dead daemon dial surfaces as a raw unix-socket error otherwise;
			// point the user at the Team-page bootstrap instead.
			if strings.Contains(err.Error(), "connect:") {
				return nil, "", fmt.Errorf("agent-studio daemon is not running (socket %s) — start or install it from the Team page", studioSocketPath())
			}
			return nil, "", fmt.Errorf("auth.login: %v", err)
		}
		return res, key, nil
	}
	res, _, err := loginWith(apikey)
	if err != nil && strings.Contains(err.Error(), "rpc error 401") {
		bootRes, bootErr := teamRPC(studioSocketPath(), "", "apikey.loopback_create", map[string]any{"name": "fusion-console"})
		if bootErr == nil {
			if sec, _ := bootRes["key_secret"].(string); sec != "" && sec != apikey {
				log.Printf("server: studio rejected stored apikey, re-bootstrapping loopback key")
				var retryErr error
				res, _, retryErr = loginWith(sec)
				if retryErr == nil {
					apikey = sec
					s.team.mu.Lock()
					s.team.loopbackKey = sec
					s.team.mu.Unlock()
					if err := storeStudioAPIKey(keyID, sec); err != nil {
						log.Printf("server: studio loopback key cached in memory (keychain unavailable): %v", err)
					}
					err = nil
				}
			}
		}
	}
	if err != nil {
		return "", err
	}
	jwt, _ = res["jwt"].(string)
	if jwt == "" {
		return "", fmt.Errorf("auth.login returned no jwt")
	}
	var jwtExp time.Time
	if rawExp, ok := res["expires_at"].(float64); ok && rawExp > 0 {
		jwtExp = time.Unix(int64(rawExp), 0)
	}
	s.team.mu.Lock()
	s.team.jwt = jwt
	s.team.jwtExp = jwtExp
	s.team.mu.Unlock()
	return jwt, nil
}

// startTeamPoller launches the background observer loop when the
// agent-studio integration is enabled. Failure to poll never crashes the
// console — the snapshot carries the error for the UI to render.
func (s *Server) startTeamPoller() {
	if !s.cfg.AgentStudio.Enabled {
		return
	}
	// Pin the socket this poller was started for. Tests run in one process
	// and repoint FUSION_STUDIO_SOCKET per test; a leaked poller goroutine
	// from an earlier test must never fire RPCs at the next test's fake.
	sock := studioSocketPath()
	log.Printf("server: team observer started (socket=%s team=%s)", sock, s.cfg.AgentStudio.Team)
	go func() {
		for {
			if studioSocketPath() != sock {
				return
			}
			snap := s.pollTeam(s.cfg.AgentStudio.Team)
			s.team.mu.Lock()
			s.team.snap = snap
			s.team.mu.Unlock()
			time.Sleep(teamPollInterval)
		}
	}()
}

// pollTeam runs one full observation cycle: auth, then task board + roster +
// health + limits. Failed/illegal transitions and brief rejections land in
// Alerts so the UI can surface them instead of going silent. team is the
// observed team name — the wizard deep-link passes a non-default team here
// (issue #16).
func (s *Server) pollTeam(team string) *teamSnapshot {
	snap := &teamSnapshot{
		FetchedAt: time.Now().UTC(),
		Team:      team,
		Tasks:     []map[string]any{},
		Roster:    []map[string]any{},
		Brief:     map[string][]briefWarning{},
		Alerts:    []string{},
	}
	if res, err := s.teamCall("task.list", map[string]any{"team": team, "limit": 100}); err != nil {
		snap.Error = err.Error()
	} else if raw, ok := res["tasks"].([]any); ok {
		for _, t := range raw {
			if m, ok := t.(map[string]any); ok {
				snap.Tasks = append(snap.Tasks, m)
			}
		}
	}
	if snap.Error != "" {
		return snap
	}
	snap.Connected = true

	if res, err := s.teamCall("team.roster_list", map[string]any{"team": team}); err == nil {
		if raw, ok := res["agents"].([]any); ok {
			for _, m := range raw {
				if mm, ok := m.(map[string]any); ok {
					snap.Roster = append(snap.Roster, mm)
				}
			}
		}
	}
	if res, err := s.teamCall("team.health", map[string]any{"team": team}); err == nil {
		snap.Health = res
	}
	if res, err := s.teamCall("team.get_limits", map[string]any{}); err == nil {
		snap.Limits = res
	}
	// Team lifecycle (ACTIVE/PAUSED/...) drives the pause/resume/disband
	// controls. The daemon answers {"status":"error"} for an unregistered
	// team — that just means no lifecycle yet, not an observer failure.
	// Wizard-created teams own their tasks/members in the kernel team
	// registry (teams.status), NOT the infra task store (task.list) — when
	// the team is registered, its tasks and members replace the store view.
	if res, err := s.teamCall("teams.status", map[string]any{"team": team}); err == nil && res["status"] == "ok" {
		snap.Lifecycle, _ = res["lifecycle"].(string)
		if tm, ok := res["tasks"].(map[string]any); ok && len(tm) > 0 {
			tasks := make([]map[string]any, 0, len(tm))
			for tid, t := range tm {
				m, _ := t.(map[string]any)
				if m == nil {
					m = map[string]any{}
				}
				m["task_id"] = tid
				tasks = append(tasks, m)
			}
			snap.Tasks = tasks
		}
		if mm, ok := res["members"].([]any); ok && len(mm) > 0 {
			roster := make([]map[string]any, 0, len(mm))
			for _, m := range mm {
				if entry, ok := m.(map[string]any); ok {
					roster = append(roster, entry)
				}
			}
			snap.Roster = roster
		}
	}

	// Brief quality panel: reuse the #4 checker on every task's description —
	// spawn briefs that fail the contract show up as warnings next to the task
	// (board badge). Brief-quality noise deliberately does NOT go into
	// alerts: it duplicated the board badge and buried real failures.
	// Failed tasks alert only for the last 2 hours; older failures stay
	// visible on the board without flooding the alert strip.
	now := time.Now().Unix()
	for _, t := range snap.Tasks {
		id, _ := t["task_id"].(string)
		if id == "" {
			id, _ = t["id"].(string)
		}
		desc, _ := t["description"].(string)
		if desc == "" {
			desc, _ = t["title"].(string)
		}
		if w := checkBrief(desc); len(w) > 0 {
			snap.Brief[id] = w
		}
		status, _ := t["status"].(string)
		if status == "failed" {
			updated, _ := t["updated_at"].(float64)
			errMsg, _ := t["error"].(string)
			if errMsg == "" {
				errMsg = "no error recorded"
			}
			if updated == 0 || now-int64(updated) <= 7200 {
				snap.Alerts = append(snap.Alerts, fmt.Sprintf("task %s failed: %s", id, errMsg))
			}
		}
	}
	// Alert strip cap: 10 newest items; the rest collapse into one counter
	// line so a stale backlog cannot flood the panel.
	if len(snap.Alerts) > 10 {
		hidden := len(snap.Alerts) - 10
		snap.Alerts = append(snap.Alerts[:10:10], fmt.Sprintf("+%d older alerts hidden — see the task board", hidden))
	}
	// Presence stuck state (issue #45 F5): offline/paused members with open
	// work are listed as alerts so "offline + queued" is never silent.
	snap.Alerts = append(snap.Alerts, presenceStuckAlerts(snap.Tasks, snap.Roster)...)
	return snap
}

// teamView returns the cached snapshot for the UI.
func (s *Server) teamView() *teamSnapshot {
	s.team.mu.Lock()
	defer s.team.mu.Unlock()
	if s.team.snap == nil {
		return &teamSnapshot{Tasks: []map[string]any{}, Roster: []map[string]any{}, Brief: map[string][]briefWarning{}, Alerts: []string{}}
	}
	return s.team.snap
}

// presenceStuckAlerts derives the dual-axis stuck state (issue #45 F5):
// a member whose presence is not "available" while open (queued/running)
// tasks are assigned to them is stuck — the work will never be picked up,
// so it surfaces as an alert instead of silently rendering as idle.
func presenceStuckAlerts(tasks, roster []map[string]any) []string {
	open := map[string]int{}
	for _, t := range tasks {
		status, _ := t["status"].(string)
		switch strings.ToLower(status) {
		case "queued", "running", "blocked":
			assignee, _ := t["assignee"].(string)
			if assignee != "" {
				open[assignee]++
			}
		}
	}
	alerts := []string{}
	for _, m := range roster {
		name, _ := m["name"].(string)
		if name == "" {
			name, _ = m["member_id"].(string)
		}
		if name == "" || open[name] == 0 {
			continue
		}
		presence, _ := m["presence"].(string)
		if presence == "available" {
			continue
		}
		if presence == "" {
			// Legacy daemon without presence: only flag the explicit paused
			// lifecycle status the roster does carry.
			if status, _ := m["status"].(string); status != "paused" {
				continue
			}
		}
		if presence == "" {
			presence = "paused"
		}
		alerts = append(alerts, fmt.Sprintf("member %s stuck: presence %s, %d queued/running task(s)", name, presence, open[name]))
	}
	return alerts
}

// teamRegisterMember passes a team.roster_register call through to the
// daemon — the console-side "create team member" entry (user-facing team
// setup without leaving the console). Returns the daemon result verbatim.
func (s *Server) teamRegisterMember(agentID, name, team, status string, capabilities []string) (map[string]any, error) {
	if strings.TrimSpace(team) == "" {
		team = s.cfg.AgentStudio.Team
	}
	return s.teamCall("team.roster_register", map[string]any{
		"agent_id": agentID, "name": name, "team": team,
		"capabilities": capabilities, "status": status,
	})
}

// teamListAgents returns the daemon's registered agents (agent.list) so the
// UI can offer a pick-list of real workers instead of free-text member ids —
// tasks dispatched to a roster id that is not a real agent fail with
// "agent not found".
func (s *Server) teamListAgents() ([]map[string]any, error) {
	res, err := s.teamCall("agent.list", map[string]any{})
	if err != nil {
		return nil, err
	}
	raw, ok := res["agents"].([]any)
	if !ok {
		return []map[string]any{}, nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, a := range raw {
		if m, ok := a.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// jsonMarshal / jsonUnmarshal thin wrappers keep encoding/json usage in one
// place for the UDS client.
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func jsonUnmarshal(data string, v any) error { return json.Unmarshal([]byte(data), v) }
