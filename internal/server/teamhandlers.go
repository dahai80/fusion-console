// Team view HTTP surface: the snapshot read side plus the operations the
// daemon exposes — task cancel/rerun, team.set_limits, and the lifecycle ops
// teams.pause / teams.resume / teams.disband plus the lead loop
// teams.lead_start / lead_stop / lead_status (issue #17; upstream RPCs landed
// in fusion-agent-studio). The playbook panel (issue #14) rides the same
// proxy via teams.playbook_render / teams.playbook_trace.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// teamOpReq is the POST /api/team/op body.
type teamOpReq struct {
	Op             string         `json:"op"`
	TaskID         string         `json:"task_id"`
	EntryID        string         `json:"entry_id"`
	MaxConcurrent  *int           `json:"max_concurrent"`
	MaxDepth       *int           `json:"max_depth"`
	AgentID        string         `json:"agent_id"`
	Name           string         `json:"name"`
	Wakeup         map[string]any `json:"wakeup"`
	Team           string         `json:"team"`
	Status         string         `json:"status"`
	Text           string         `json:"text"`
	Capabilities   []string       `json:"capabilities"`
	Goal           string         `json:"goal"`
	MaxRounds      int            `json:"max_rounds"`
	TeamBudget     any            `json:"team_budget"`
	CleanupInboxes *bool          `json:"cleanup_inboxes"`
	Confirm        *bool          `json:"confirm"`
	MessageID      string         `json:"message_id"`
	Decision       string         `json:"decision"`
	Answered       *bool          `json:"answered"`
}

// errDisbandConfirmRequired marks a disband op that reached the daemon gate
// without confirm:true; the handler turns it into a 409 with member and
// open-task counts so the operator sees the blast radius before confirming.
var errDisbandConfirmRequired = errors.New("disband requires confirm")

// openTeamTaskStatuses are the task statuses that count as open work in the
// disband confirmation payload; anything else (done/completed/cancelled/
// failed) is settled.
func openTeamTaskCount(tasks []any) int {
	open := 0
	for _, t := range tasks {
		m, ok := t.(map[string]any)
		if !ok {
			open++
			continue
		}
		switch strings.ToLower(fmt.Sprint(m["status"])) {
		case "done", "completed", "cancelled", "canceled", "failed":
		default:
			open++
		}
	}
	return open
}

// openTeamTaskMap counts non-terminal tasks in the daemon's id->task map
// shape (teams.status on 0.19.x). Non-map entries count as open — fail loud.
func openTeamTaskMap(tasks map[string]any) int {
	open := 0
	for _, t := range tasks {
		m, ok := t.(map[string]any)
		if !ok {
			open++
			continue
		}
		switch strings.ToLower(fmt.Sprint(m["status"])) {
		case "done", "completed", "cancelled", "canceled", "failed":
		default:
			open++
		}
	}
	return open
}

// teamOpMethod maps a console team op to the daemon JSON-RPC method and
// params. defTeam is the configured default team (used when the request does
// not name one). Returns an error for unknown ops or missing required fields.
func teamOpMethod(req teamOpReq, defTeam string) (string, map[string]any, error) {
	team := req.Team
	if team == "" {
		team = defTeam
	}
	switch req.Op {
	case "cancel", "rerun":
		if req.TaskID == "" {
			return "", nil, errTeamOp("task_id required")
		}
		if req.Op == "cancel" {
			return "task.cancel", map[string]any{"task_id": req.TaskID}, nil
		}
		return "task.rerun", map[string]any{"task_id": req.TaskID}, nil
	case "set_limits":
		p := map[string]any{}
		if req.MaxConcurrent != nil {
			p["max_concurrent"] = *req.MaxConcurrent
		}
		if req.MaxDepth != nil {
			p["max_depth"] = *req.MaxDepth
		}
		return "team.set_limits", p, nil
	case "pause":
		return "teams.pause", map[string]any{"team": team}, nil
	case "resume":
		return "teams.resume", map[string]any{"team": team}, nil
	case "disband":
		if req.Confirm == nil || !*req.Confirm {
			return "", nil, errDisbandConfirmRequired
		}
		cleanup := true
		if req.CleanupInboxes != nil {
			cleanup = *req.CleanupInboxes
		}
		return "teams.disband", map[string]any{"team": team, "cleanup_inboxes": cleanup}, nil
	case "lead_start":
		if req.Goal == "" {
			return "", nil, errTeamOp("goal required")
		}
		p := map[string]any{"team": team, "goal": req.Goal}
		if req.MaxRounds > 0 {
			p["max_rounds"] = req.MaxRounds
		}
		if req.TeamBudget != nil {
			p["team_budget"] = req.TeamBudget
		}
		return "teams.lead_start", p, nil
	case "lead_stop":
		return "teams.lead_stop", map[string]any{"team": team}, nil
	case "lead_status":
		return "teams.lead_status", map[string]any{"team": team}, nil
	case "supplement":
		// Mid-run steering (#748, issue #45 F3): the console always sends
		// origin=operator — member-originated supplements are rejected by the
		// daemon. Cap errors arrive as reason_code supplement_cap_reached.
		if req.TaskID == "" {
			return "", nil, errTeamOp("task_id required")
		}
		if strings.TrimSpace(req.Text) == "" {
			return "", nil, errTeamOp("content required")
		}
		return "teams.supplement", map[string]any{
			"team": team, "task_id": req.TaskID, "content": req.Text, "origin": "operator",
		}, nil
	case "wakeup_create":
		// Task wakeups (#749, issue #45 F4): the rule rides the daemon's
		// nested shape; cap errors arrive as wakeup_cap_reached (not in the
		// #747 v1 enum — passes through verbatim for the UI to classify).
		if req.TaskID == "" {
			return "", nil, errTeamOp("task_id required")
		}
		if len(req.Wakeup) == 0 {
			return "", nil, errTeamOp("wakeup rule required")
		}
		return "teams.wakeup_create", map[string]any{
			"team": team, "task_id": req.TaskID, "rule": req.Wakeup,
		}, nil
	case "wakeup_now":
		// [Wake now] (issue #45 F4 card): an at-rule expiring immediately —
		// the daemon's evaluation loop fires it on the next background tick.
		if req.TaskID == "" {
			return "", nil, errTeamOp("task_id required")
		}
		return "teams.wakeup_create", map[string]any{
			"team": team, "task_id": req.TaskID,
			"rule": map[string]any{"kind": "at", "at": float64(time.Now().Unix())},
		}, nil
	case "playbook_render":
		// Read-only playbook surface (issue #14, upstream agent-studio#733).
		// The daemon reports "playbook disabled" / "no playbook store" via the
		// {"status":"error"} shape — surfaced as 502 by handleTeamOp.
		return "teams.playbook_render", map[string]any{"team": team}, nil
	case "playbook_trace":
		if req.EntryID == "" {
			return "", nil, errTeamOp("entry_id required")
		}
		return "teams.playbook_trace", map[string]any{"team": team, "entry_id": req.EntryID}, nil
	case "spec_read":
		// Team SPEC.md view (issue #41) — the group-chat SPEC entry point
		// reads through here; a missing file surfaces as the daemon's error.
		return "teams.spec_read", map[string]any{"team": team}, nil
	case "spec_write":
		// Human/console SPEC edit (v1 write path): text is the full new
		// SPEC.md body; the daemon refuses writes on non-ACTIVE teams.
		if strings.TrimSpace(req.Text) == "" {
			return "", nil, errTeamOp("text required")
		}
		return "teams.spec_write", map[string]any{"team": team, "text": req.Text}, nil
	case "inbox_typed":
		// console#79 R4: kernel-typed inbox cards (plan_approval /
		// shutdown_request) for the operator member — the daemon's #781
		// projection, answered cards excluded unless explicitly requested.
		answered := false
		if req.Answered != nil {
			answered = *req.Answered
		}
		return "teams.inbox_typed", map[string]any{
			"team": team, "member": chatOperatorMember, "answered": answered,
		}, nil
	case "inbox_respond":
		// console#79 R4: operator decision on a typed card — the daemon maps
		// shutdown_request to the typed shutdown_response reply and anchors
		// plan_approval decisions with reply_to.
		if req.MessageID == "" {
			return "", nil, errTeamOp("message_id required")
		}
		if req.Decision != "approve" && req.Decision != "reject" {
			return "", nil, errTeamOp("decision must be approve or reject")
		}
		return "teams.inbox_respond", map[string]any{
			"team": team, "member": chatOperatorMember,
			"message_id": req.MessageID, "decision": req.Decision,
		}, nil
	default:
		return "", nil, errTeamOp("unknown op: " + req.Op)
	}
}

type teamOpError string

func (e teamOpError) Error() string { return string(e) }

func errTeamOp(msg string) error { return teamOpError(msg) }

// handleTeamView serves GET /api/team/view — the latest observer snapshot.
// An optional ?team=<name> observes a different team on demand (synchronous
// poll, no caching) — the wizard's success deep-link lands here filtered to
// the newly created team (issue #16).
func (s *Server) handleTeamView(w http.ResponseWriter, r *http.Request) {
	team := strings.TrimSpace(r.URL.Query().Get("team"))
	if team != "" && team != s.cfg.AgentStudio.Team {
		writeJSON(w, http.StatusOK, s.pollTeam(team))
		return
	}
	writeJSON(w, http.StatusOK, s.teamView())
}

// handleTeamAgents serves GET /api/team/agents — the daemon's registered
// agents for the add-member pick-list (real workers only).
func (s *Server) handleTeamAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.teamListAgents()
	if err != nil {
		log.Printf("server: team agents list: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

// handleTeamOp serves POST /api/team/op — pass-through operations to the
// daemon. Body: {"op": "cancel"|"rerun", "task_id": "..."},
// {"op": "set_limits", "max_concurrent": N, "max_depth": N},
// {"op": "pause"|"resume"|"disband"|"lead_stop"|"lead_status", "team": "..."},
// {"op": "lead_start", "team": "...", "goal": "..."} or
// {"op": "spec_read"|"spec_write", "team": "...", "text": "..."} (issue #41).
func (s *Server) handleTeamOp(w http.ResponseWriter, r *http.Request) {
	var in teamOpReq
	// 256KB: spec_write carries the full SPEC.md body (issue #41) — the old
	// 8KB op budget would truncate legit specs. Ops other than spec_write
	// never come close; the daemon still bounds what it accepts.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	if _, err := s.teamEnsureJWT(); err != nil {
		log.Printf("server: team op auth: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// register_member = the console-side team-creation entry: passes
	// team.roster_register through to the daemon verbatim.
	if in.Op == "register_member" {
		if in.AgentID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "agent_id required"})
			return
		}
		status := in.Status
		if status == "" {
			status = "idle"
		}
		res, err := s.teamRegisterMember(in.AgentID, in.Name, in.Team, status, in.Capabilities)
		if err != nil {
			log.Printf("server: team register_member: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		log.Printf("server: team register_member agent=%s team=%s", in.AgentID, in.Team)
		writeJSON(w, http.StatusOK, res)
		return
	}
	// dedupe = board convergence (#947 console-side mitigation): the lead's
	// verdict loop re-creates plan steps as new tasks each round; keep the
	// canonical copy (lowest task id) per title and cancel the rest. Fully
	// deterministic — no model involvement.
	if in.Op == "dedupe" {
		s.handleTeamDedupe(w, in.Team)
		return
	}
	method, params, err := teamOpMethod(in, s.cfg.AgentStudio.Team)
	// The operator roster identity is registered lazily by the chat flow;
	// operator-addressed inbox ops must ensure it exists first or the daemon
	// rejects the op with member_unknown on teams where no chat turn ran.
	if err == nil && (in.Op == "inbox_typed" || in.Op == "inbox_respond") {
		s.ensureOperatorMember(in.Team)
	}
	if errors.Is(err, errDisbandConfirmRequired) {
		// Confirmation boundary: report the blast radius, mutate nothing.
		counts := map[string]any{"error": err.Error(), "reason_code": "confirm_required"}
		if view, viewErr := s.teamCall("teams.status", map[string]any{"team": in.Team}); viewErr == nil {
			// Live daemon shape: members is a top-level array, tasks is an
			// id->task map (teams.view does not exist on 0.19.x daemons).
			if members, ok := view["members"].([]any); ok {
				counts["members"] = len(members)
			}
			if tasks, ok := view["tasks"].(map[string]any); ok {
				counts["open_tasks"] = openTeamTaskMap(tasks)
			} else if tasks, ok := view["tasks"].([]any); ok {
				counts["open_tasks"] = openTeamTaskCount(tasks)
			}
		}
		writeJSON(w, http.StatusConflict, counts)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.teamCall(method, params)
	if err != nil {
		log.Printf("server: team op %s: %v", in.Op, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// The daemon's teams.* dispatchers return {"status":"error", ...} with a
	// structured reason_code payload (issue #747) as a successful RPC result
	// — surface it as a failure with the code intact, never silent.
	res, err = teamResult(res)
	if err != nil {
		te := err.(*teamRPCError)
		log.Printf("server: team op %s rejected (%s): %s", in.Op, te.Code, te.Message)
		body := map[string]any{"error": te.Message}
		if te.Code != "" {
			body["reason_code"] = te.Code
		}
		if te.Hint != "" {
			body["hint"] = te.Hint
		}
		writeJSON(w, http.StatusBadGateway, body)
		return
	}
	log.Printf("server: team op %s executed (team=%s task=%s)", in.Op, in.Team, in.TaskID)
	writeJSON(w, http.StatusOK, res)
}

// teamRunsReadProxy is the shared core of the run-replay GET endpoints
// (issue #45 F2): it forwards the query params verbatim to the named daemon
// RPC and writes the result (or the reason-coded failure) as JSON.
func (s *Server) teamRunsReadProxy(w http.ResponseWriter, r *http.Request, method string, allowTeam bool) {
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "task_id required"})
		return
	}
	params := map[string]any{"task_id": taskID}
	if allowTeam {
		if team := strings.TrimSpace(r.URL.Query().Get("team")); team != "" {
			params["team"] = team
		}
	}
	if attempt := strings.TrimSpace(r.URL.Query().Get("attempt")); attempt != "" {
		n, err := strconv.Atoi(attempt)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "attempt must be a positive integer"})
			return
		}
		params["attempt"] = n
	}
	res, err := s.teamCall(method, params)
	if err == nil {
		res, err = teamResult(res)
	}
	if err != nil {
		te := &teamRPCError{Message: err.Error()}
		if typed, ok := err.(*teamRPCError); ok {
			te = typed
		}
		log.Printf("server: %s task=%s rejected (%s): %s", method, taskID, te.Code, te.Message)
		body := map[string]any{"error": te.Message}
		if te.Code != "" {
			body["reason_code"] = te.Code
		}
		if te.Hint != "" {
			body["hint"] = te.Hint
		}
		writeJSON(w, http.StatusBadGateway, body)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleTeamRuns serves GET /api/team/runs — teams.runs_list (attempt list
// with per-run status/usage) for the run drawer's entry point.
func (s *Server) handleTeamRuns(w http.ResponseWriter, r *http.Request) {
	s.teamRunsReadProxy(w, r, "teams.runs_list", true)
}

// handleTeamRunMessages serves GET /api/team/run_messages — the timestamped
// event stream for one attempt.
func (s *Server) handleTeamRunMessages(w http.ResponseWriter, r *http.Request) {
	s.teamRunsReadProxy(w, r, "teams.run_messages", true)
}

// handleTeamRunUsage serves GET /api/team/run_usage — per-run token usage
// rows aggregated from the run_finished events.
func (s *Server) handleTeamRunUsage(w http.ResponseWriter, r *http.Request) {
	s.teamRunsReadProxy(w, r, "teams.run_usage", true)
}

// handleTeamSpend serves GET /api/team/spend — teams.spend (agent-studio
// #872): per-member cumulative token spend from the #859 ledger, read-only.
// Failures pass through with reason_code so the frontend hides the bar
// (daemon without the RPC yet) instead of showing zeros.
func (s *Server) handleTeamSpend(w http.ResponseWriter, r *http.Request) {
	team := strings.TrimSpace(r.URL.Query().Get("team"))
	if team == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "team required"})
		return
	}
	res, err := s.teamCall("teams.spend", map[string]any{"team": team})
	if err == nil {
		res, err = teamResult(res)
	}
	if err != nil {
		te := &teamRPCError{Message: err.Error()}
		if typed, ok := err.(*teamRPCError); ok {
			te = typed
		}
		log.Printf("server: teams.spend team=%s rejected (%s): %s", team, te.Code, te.Message)
		body := map[string]any{"error": te.Message}
		if te.Code != "" {
			body["reason_code"] = te.Code
		}
		if te.Hint != "" {
			body["hint"] = te.Hint
		}
		writeJSON(w, http.StatusBadGateway, body)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// teamSend proxies teams.send for the chat-side brain tool: one TeamMessage
// into the team mailbox. Sender and recipient must be existing team members
// (kernel-validated) — register one with create_team_member first if needed.
// Non-draining: this only delivers; read replies back with teamInbox.
func (s *Server) teamSend(team, from, to, body, msgType, replyTo string, mentions []string) (string, string, error) {
	if from == "" || to == "" {
		return "", "", fmt.Errorf("team send needs both from and to (existing member names)")
	}
	if body == "" {
		return "", "", fmt.Errorf("team send body is required")
	}
	if msgType == "" {
		msgType = "text"
	}
	params := map[string]any{"team": team, "type": msgType, "from": from, "to": to, "body": body}
	if replyTo != "" {
		params["reply_to"] = replyTo
	}
	if len(mentions) > 0 {
		params["mentions"] = mentions
	}
	res, err := s.teamCall("teams.send", params)
	if err != nil {
		return "", "", err
	}
	res, err = teamResult(res)
	if err != nil {
		return "", "", err
	}
	msgID, _ := res["msg_id"].(string)
	return msgID, to, nil
}

// teamInbox proxies teams.inbox — the non-draining message list for one
// member (messages stay until the kernel-side consumer claims them).
// handleTeamDedupe serves op=dedupe: group the team's tasks by title, keep
// the canonical copy (lowest task id), and cancel duplicates. The daemon's
// transition table has no todo->cancelled edge, so todo duplicates go
// blocked (blocked_by = the canonical id, keeping the ledger auditable)
// then cancelled; blocked duplicates cancel directly; any other status is
// reported as skipped and never touched.
func (s *Server) handleTeamDedupe(w http.ResponseWriter, team string) {
	if strings.TrimSpace(team) == "" {
		team = s.cfg.AgentStudio.Team
	}
	view, err := s.teamCall("teams.status", map[string]any{"team": team})
	if err != nil {
		log.Printf("server: team dedupe status: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	raw, ok := view["tasks"].(map[string]any)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "kept": 0, "cancelled": []string{}, "skipped": []any{}})
		return
	}
	type row struct {
		id, title, status string
	}
	var rows []row
	for id, v := range raw {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, row{id: id, title: fmt.Sprint(m["title"]), status: strings.ToLower(fmt.Sprint(m["status"]))})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	// Lowest task id per title wins (t23 beats t45 beats t67).
	canonical := map[string]string{}
	for _, r := range rows {
		if c, ok := canonical[r.title]; !ok || r.id < c {
			canonical[r.title] = r.id
		}
	}
	cancelled := []string{}
	skipped := []any{}
	failed := []any{}
	for _, r := range rows {
		keep := canonical[r.title]
		if r.id == keep || dedupeTerminal(r.status) {
			continue
		}
		if r.status != "todo" && r.status != "blocked" {
			skipped = append(skipped, map[string]string{"task_id": r.id, "status": r.status})
			continue
		}
		if r.status == "todo" {
			// No todo->cancelled edge: park on blocked (anchored to the
			// canonical task) first.
			if _, err := s.teamCall("teams.transition", map[string]any{
				"team": team, "task_id": r.id, "to": "blocked", "blocked_by": []any{keep},
			}); err != nil {
				log.Printf("server: team dedupe park %s: %v", r.id, err)
				failed = append(failed, map[string]string{"task_id": r.id, "error": err.Error()})
				continue
			}
		}
		if _, err := s.teamCall("teams.transition", map[string]any{
			"team": team, "task_id": r.id, "to": "cancelled",
		}); err != nil {
			log.Printf("server: team dedupe cancel %s: %v", r.id, err)
			failed = append(failed, map[string]string{"task_id": r.id, "error": err.Error()})
			continue
		}
		cancelled = append(cancelled, r.id)
	}
	log.Printf("server: team dedupe team=%s cancelled=%d skipped=%d failed=%d", team, len(cancelled), len(skipped), len(failed))
	out := map[string]any{"status": "ok", "kept": len(canonical), "cancelled": cancelled, "skipped": skipped}
	if len(failed) > 0 {
		out["failed"] = failed
	}
	writeJSON(w, http.StatusOK, out)
}

func dedupeTerminal(status string) bool {
	switch status {
	case "done", "cancelled", "canceled":
		return true
	}
	return false
}

func (s *Server) teamInbox(team, member string) ([]map[string]any, error) {
	if member == "" {
		return nil, fmt.Errorf("team inbox needs a member name")
	}
	res, err := s.teamCall("teams.inbox", map[string]any{"team": team, "member": member})
	if err != nil {
		return nil, err
	}
	res, err = teamResult(res)
	if err != nil {
		return nil, err
	}
	raw, ok := res["messages"].([]any)
	if !ok {
		return []map[string]any{}, nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, m := range raw {
		if mm, ok := m.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out, nil
}

// handleTeamSend serves POST /api/team/send (form-triggered manual RPC, not
// an LLM tool): one TeamMessage into the team mailbox via agent-studio
// (teams.send), then — when features.cowork_dispatch is on and
// cowork.team_session_workflow_id is explicitly configured — an execution
// dispatch to cowork's team_session workflow. Delivery and execution are
// separate failures: a dispatch error rides the response body and never
// undoes the mailbox delivery.
func (s *Server) handleTeamSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Team     string   `json:"team"`
		From     string   `json:"from"`
		To       string   `json:"to"`
		Body     string   `json:"body"`
		Type     string   `json:"type"`
		ReplyTo  string   `json:"reply_to"`
		Mentions []string `json:"mentions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	msgID, to, err := s.teamSend(req.Team, req.From, req.To, req.Body, req.Type, req.ReplyTo, req.Mentions)
	if err != nil {
		log.Printf("server: team send failed team=%s from=%s to=%s: %v", req.Team, req.From, req.To, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	out := map[string]any{"msg_id": msgID, "to": to, "dispatched": false}
	if s.cfg.Features.CoworkDispatch && s.cfg.Cowork.TeamSessionWorkflowID != "" {
		res, derr := s.cowork.dispatch(s.cfg.Cowork.TeamSessionWorkflowID, map[string]any{
			"team": req.Team, "msg_id": msgID, "from": req.From, "to": to, "body": req.Body,
		}, nil)
		if derr != nil {
			log.Printf("server: team_session dispatch failed team=%s msg=%s: %v", req.Team, msgID, derr)
			out["dispatch_error"] = derr.Error()
		} else {
			out["dispatched"] = true
			out["run_id"] = res.JobID
			out["run_state"] = res.RunState
		}
	}
	writeJSON(w, http.StatusOK, out)
}
