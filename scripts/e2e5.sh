#!/usr/bin/env bash
# Five-core end-to-end integration test.
#
# Covers the five core services from the v1.6 spec through a real console
# instance. By default the LLM path runs against a local mock
# OpenAI-compatible SSE server, the cowork path runs file-only
# workflows, teams CRUD never starts a lead loop, and the harness core is
# exercised through its documented degrade paths.
#
# Provider acceptance override:
#   E2E5_PROVIDER_BASE_URL, E2E5_PROVIDER_API_KEY, E2E5_PROVIDER_MODEL
# When all three are set, C1 chat exercises the real provider (e.g.
# fusion-gateway with fusion-mlx, or a remote OpenAI-compatible provider).
#
#   core 1 fusion-mlx/gateway  — LLM entry protocol via mock SSE upstream
#   core 2 fusion-gateway      — provider surface the console dials
#   core 3 fusion-cowork       — dispatch / SSE / status / cancel / artifacts
#   core 4 fusion-agent-studio — teams list / create / send / disband
#   core 5 fusion-harness      — offline degrade (dashboard 200) + tooladmit fail-closed
#
# Usage: scripts/e2e5.sh          (starts everything on ephemeral ports)
#        scripts/e2e5.sh --keep   (keep the work dir for debugging)
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d /tmp/fc-e2e5.XXXXXX)"
LOG="$WORK/e2e5.log"
CONSOLE_PORT=11485
MOCK_PORT=11499
PASS=0
FAIL=0
KEEP=0
[ "${1:-}" = "--keep" ] && KEEP=1

say()  { echo "[e2e5] $*"; }
ok()   { PASS=$((PASS+1)); say "PASS: $1"; }
bad()  { FAIL=$((FAIL+1)); say "FAIL: $1"; }
cleanup() {
    [ -n "${CONSOLE_PID:-}" ] && kill "$CONSOLE_PID" 2>/dev/null
    [ -n "${MOCK_PID:-}" ] && kill "$MOCK_PID" 2>/dev/null
    [ -n "${STUDIO_PID:-}" ] && kill "$STUDIO_PID" 2>/dev/null
    [ -n "${MOCK_PID:-}" ] && kill "$MOCK_PID" 2>/dev/null
    [ -n "${COWORK_PID:-}" ] && kill "$COWORK_PID" 2>/dev/null
    if [ "$KEEP" = "1" ] || [ "$FAIL" -gt 0 ]; then
        say "work dir kept: $WORK"
        return
    fi
    rm -rf "$WORK"
}
trap cleanup EXIT

wait_for() { # url, name, tries
    for _ in $(seq 1 "${3:-30}"); do
        curl -s -m 2 -o /dev/null "$1" && return 0
        sleep 1
    done
    bad "$2 did not come up"
    return 1
}

say "work dir: $WORK"

# ── core 3/4 prerequisites: live cowork + studio daemons ──────────────
# Boot an ISOLATED cowork web plane from origin/main (the operator's live
# daemon may predate the #827 dispatch surface — 405s prove the gap). Clone
# an explicit remote revision; the user's checkout is never touched.
COWORK_SRC="$HOME/fusion/fusion-cowork"
COWORK_BASE="http://127.0.0.1:11471"
COWORK_REVISION="${E2E5_COWORK_REVISION:-origin/main}"
git -C "$COWORK_SRC" fetch -q origin main >>"$LOG" 2>&1 || { bad "cowork fetch origin/main"; exit 1; }
COWORK_COMMIT="$(git -C "$COWORK_SRC" rev-parse "$COWORK_REVISION^{commit}")"
# The e2e owns these ports — a stale daemon from a killed earlier run would
# answer the health probe while its data home is gone (templates 404 later).
for port in 11471 11485 11499; do
    lsof -tiTCP:"$port" -sTCP:LISTEN 2>/dev/null | xargs kill -9 2>/dev/null
done
sleep 1
git clone -q --no-checkout "$COWORK_SRC" "$WORK/cowork" 2>>"$LOG" || { bad "cowork clone"; exit 1; }
git -C "$WORK/cowork" checkout -q --detach "$COWORK_COMMIT" 2>>"$LOG" || { bad "cowork checkout $COWORK_COMMIT"; exit 1; }
say "cowork revision: $COWORK_COMMIT"
FUSION_COWORK_WEB_DIR="$WORK/cowork-home/web" \
  PYTHONPATH="$WORK/cowork" HOME="$WORK/cowork-home" \
  nohup /Users/dahai/fusion/.venv/bin/python -m fusion_cowork.cli web serve     --port 11471 > "$WORK/cowork.log" 2>&1 &
COWORK_PID=$!
for _ in $(seq 1 30); do curl -s -m 2 "$COWORK_BASE/health" | grep -q '"ok"' && break; sleep 1; done
curl -s -m 2 "$COWORK_BASE/health" | grep -q '"ok"' && kill -0 "$COWORK_PID" 2>/dev/null \
    || { bad "isolated cowork did not come up"; tail -5 "$WORK/cowork.log"; exit 1; }
ok "isolated cowork web plane :11471 ($COWORK_REVISION)"
# Boot an ISOLATED agent-studio instance (own socket + data home) — the
# operator's live daemon is never touched and team CRUD cannot leak into it.
# Use a trunk worktree (never the user's research checkout). The
# worktree is created on demand and refreshed from origin/main.
STUDIO_SRC="${E2E5_STUDIO_SRC:-/tmp/fas-trunk}"
if [ ! -d "$STUDIO_SRC/agent_runtime" ]; then
    git -C "$HOME/fusion/fusion-agent-studio" worktree add "$STUDIO_SRC" origin/main >>"$LOG" 2>&1         || { bad "agent-studio trunk worktree"; exit 1; }
else
    git -C "$STUDIO_SRC" fetch -q origin main
    git -C "$STUDIO_SRC" reset --hard -q origin/main
fi
[ -d "$STUDIO_SRC/agent_runtime" ] || { bad "agent-studio trunk not found at $STUDIO_SRC"; exit 1; }
# The daemon resolves its socket via FUSION_SOCKET_DIR (FUSION_STUDIO_SOCKET
# is a console-side variable only) — file an upstream issue if that drifts.
FUSION_SOCKET_DIR="$WORK/studio-sock"
FUSION_STUDIO_SOCKET="$FUSION_SOCKET_DIR/fusion-studio.sock"
FUSION_AGENT_STUDIO_HOME="$WORK/studio-home"
mkdir -p "$FUSION_SOCKET_DIR" "$FUSION_AGENT_STUDIO_HOME"
( cd "$STUDIO_SRC" && FUSION_AGENT_STUDIO_HOME="$FUSION_AGENT_STUDIO_HOME" FUSION_SOCKET_DIR="$FUSION_SOCKET_DIR" nohup /Users/dahai/fusion/.venv/bin/python -m agent_runtime.daemon_server > "$WORK/studio.log" 2>&1 & echo $! > "$WORK/studio.pid" )
STUDIO_PID="$(cat "$WORK/studio.pid")"
studio_ready() {
    python3 - "$FUSION_STUDIO_SOCKET" <<'EOF'
import json, socket, sys
try:
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(2)
    s.connect(sys.argv[1])
    s.sendall((json.dumps({"jsonrpc": "2.0", "id": 1, "method": "ping", "params": {}}) + "\n").encode())
    buf = b""
    while not buf.endswith(b"\n"):
        chunk = s.recv(65536)
        if not chunk:
            sys.exit(1)
        buf += chunk
    sys.exit(0 if "pong" in buf.decode() else 1)
except Exception:
    sys.exit(1)
EOF
}
for _ in $(seq 1 30); do studio_ready && break; sleep 1; done
if ! studio_ready; then
    bad "isolated agent-studio did not come up"
    tail -10 "$WORK/studio.log"
    exit 1
fi
ok "isolated agent-studio up ($FUSION_STUDIO_SOCKET)"
# Isolated daemon runs without a web API key (localhost bind only) — the
# console must send no Authorization header in that mode.
unset FUSION_COWORK_WEB_API_KEY

# Mint the studio key BEFORE the console's first login: a failed login makes
# the daemon create a root bootstrap index, and its legacy migration then
# strips key_hash from every stored key (dahai80/fusion-agent-studio#935),
# 401-ing even fresh loopback keys. A pre-minted key via env keeps every
# console auth.login on the happy path, so the migration never runs.
STUDIO_KEY=$(python3 - "$FUSION_STUDIO_SOCKET" <<'EOF'
import json, socket, sys
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.settimeout(5)
s.connect(sys.argv[1])
req = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "apikey.loopback_create",
                  "params": {"name": "fusion-console"}}) + "\n"
s.sendall(req.encode())
buf = b""
while not buf.endswith(b"\n"):
    chunk = s.recv(65536)
    if not chunk:
        sys.exit(3)
    buf += chunk
print(json.loads(buf)["result"]["key_secret"])
EOF
)
[ -n "$STUDIO_KEY" ] && ok "studio apikey pre-minted" || { bad "studio apikey mint"; exit 1; }

# ── cowork smoke templates (file-only, GPU-free; removed on exit) ─────
TPL_DIR="$WORK/cowork-home/.fusion-cowork/templates"
mkdir -p "$TPL_DIR"
TPL_FILE="$TPL_DIR/console_e2e5_smoke.json"
cat > "$TPL_FILE" <<'EOF'
{
  "id": "console_e2e5_smoke",
  "name": "console e2e5 smoke",
  "description": "file-only smoke workflow for the console five-core e2e",
  "category": "e2e5", "tags": ["e2e5"], "needs_ai": false,
  "workflow": {
    "name": "console e2e5 smoke",
    "nodes": [
      {"id": "n1", "name": "file_input", "config": {"params": {"path": "/tmp", "recursive": false, "file_patterns": "*", "include_hidden": false, "sort_by": "name"}}}
    ],
    "edges": []
  }
}
EOF
TPL_WAIT="$TPL_DIR/console_e2e5_wait.json"
cat > "$TPL_WAIT" <<'EOF'
{
  "id": "console_e2e5_wait",
  "name": "console e2e5 wait",
  "description": "event-wait workflow for the console five-core e2e cancel check",
  "category": "e2e5", "tags": ["e2e5"], "needs_ai": false,
  "workflow": {
    "name": "console e2e5 wait",
    "nodes": [
      {"id": "n1", "name": "wait_for_event", "config": {"params": {"event": "console_e2e5_never", "timeout": 300}}}
    ],
    "edges": []
  }
}
EOF
ok "cowork smoke templates registered"

# ── core 1/2: mock OpenAI-compatible upstream (stands in for gateway+mlx) ──
cat > "$WORK/mock_llm.py" <<'EOF'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        if self.path != "/v1/chat/completions":
            self.send_error(404); return
        n = int(self.headers.get("Content-Length", 0))
        self.rfile.read(n)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        def frame(delta, finish=None):
            chunk = {"id": "mock", "object": "chat.completion.chunk", "model": "mock-1",
                     "choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}
            self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
        frame({"role": "assistant"})
        frame({"content": "mock "}); frame({"content": "reply"})
        frame({}, "stop")
        usage = {"id": "mock", "object": "chat.completion", "model": "mock-1",
                 "choices": [], "usage": {"prompt_tokens": 7, "completion_tokens": 2, "total_tokens": 9}}
        self.wfile.write(f"data: {json.dumps(usage)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")

HTTPServer(("127.0.0.1", 11499), H).serve_forever()
EOF
python3 "$WORK/mock_llm.py" > "$WORK/mock.log" 2>&1 &
MOCK_PID=$!
wait_for "http://127.0.0.1:$MOCK_PORT" "mock LLM upstream" 10 || exit 1
ok "mock LLM upstream on :$MOCK_PORT"

# ── console test instance ─────────────────────────────────────────────
go build -o "$WORK/fusion-console" "$ROOT/cmd/console" || { bad "console build"; exit 1; }
export FUSION_CONSOLE_DIR="$WORK/data"
export FUSION_STUDIO_SOCKET
export FUSION_AGENT_STUDIO_HOME
export FUSION_CONSOLE_APIKEY_AGENT_STUDIO="$STUDIO_KEY"
# Mock provider key via the env override (no keychain in e2e).
export FUSION_CONSOLE_APIKEY_MOCK_KEY="e2e5-mock-key"
REAL_PROVIDER=0
if [ -n "${E2E5_PROVIDER_BASE_URL:-}" ] && [ -n "${E2E5_PROVIDER_API_KEY:-}" ] && [ -n "${E2E5_PROVIDER_MODEL:-}" ]; then
    REAL_PROVIDER=1
    export FUSION_CONSOLE_APIKEY_REAL_KEY="$E2E5_PROVIDER_API_KEY"
    say "real provider acceptance: $E2E5_PROVIDER_BASE_URL model=$E2E5_PROVIDER_MODEL"
fi
export FUSION_COWORK_WEB_URL="$COWORK_BASE"
export FUSION_INTERNAL_HMAC_SECRET="e2e5-secret"
# First boot only writes the default config (the live console owns :11480);
# patch it to the e2e port + providers, then boot for real.
"$WORK/fusion-console" > "$WORK/console.log" 2>&1 &
CONSOLE_PID=$!
for _ in $(seq 1 20); do [ -f "$WORK/data/config.json" ] && break; sleep 1; done
kill "$CONSOLE_PID" 2>/dev/null; wait "$CONSOLE_PID" 2>/dev/null
[ -f "$WORK/data/config.json" ] || { bad "console did not write config"; exit 1; }

python3 - "$WORK/data/config.json" <<'EOF'
import json, sys
p = sys.argv[1]
c = json.load(open(p))
c["server"]["port"] = 11485
c["features"]["cowork_dispatch"] = True
c["cowork"]["chat_workflow_id"] = "console_e2e5_smoke"
c["cowork"]["team_session_workflow_id"] = ""
c["providers"] = [{
    "id": "mock", "name": "mock", "type": "openai_compat",
    "base_url": "http://127.0.0.1:11499/v1", "model": "mock-1",
    "api_key_id": "mock-key", "enabled": True,
}]
c["chat"] = {"default_provider_id": "mock", "default_model": "mock-1"}
import os
if os.environ.get("E2E5_PROVIDER_BASE_URL"):
    c["providers"].append({
        "id": "real", "name": "real", "type": "openai_compat",
        "base_url": os.environ["E2E5_PROVIDER_BASE_URL"],
        "model": os.environ["E2E5_PROVIDER_MODEL"],
        "api_key_id": "real-key", "enabled": True,
    })
    c["chat"] = {"default_provider_id": "real", "default_model": os.environ["E2E5_PROVIDER_MODEL"]}
json.dump(c, open(p, "w"), indent=2, ensure_ascii=False)
EOF
"$WORK/fusion-console" > "$WORK/console.log" 2>&1 &
CONSOLE_PID=$!
wait_for "http://127.0.0.1:$CONSOLE_PORT/api/health" "console :$CONSOLE_PORT" 30 || exit 1
ok "console up on :$CONSOLE_PORT"

CJ="$WORK/cookies.txt"
curl -s -c "$CJ" -X POST "http://127.0.0.1:$CONSOLE_PORT/api/login" \
    -H 'Content-Type: application/json' \
    -d '{"user":"admin","password":"fusion-admin-2026"}' | grep -q '"user":"admin"' \
    && ok "login" || bad "login"

BASE="http://127.0.0.1:$CONSOLE_PORT"
CID=$(curl -s -b "$CJ" -X POST "$BASE/api/conversations" -H 'Content-Type: application/json' \
    -d '{"title":"e2e5"}' | python3 -c "import sys,json;print(json.load(sys.stdin)['id'])")

# ── core 1/2: plain chat streams through the provider surface ─────────
PROVIDER_ID="mock"
CHAT_TIMEOUT=20
if [ "$REAL_PROVIDER" = "1" ]; then
    PROVIDER_ID="real"
    CHAT_TIMEOUT=90
fi
curl -s -b "$CJ" -N -m "$CHAT_TIMEOUT" -X POST "$BASE/api/chat" -H 'Content-Type: application/json' \
    -d "{\"conversation_id\":$CID,\"provider_id\":\"$PROVIDER_ID\",\"content\":\"Reply with exactly: five-core real model ok\"}" \
    > "$WORK/chat_plain.sse"
if [ "$REAL_PROVIDER" = "1" ]; then
    grep -q '"type":"done"' "$WORK/chat_plain.sse" && ok "C1 real provider done frame" || bad "C1 real provider done frame: $(tail -c 300 "$WORK/chat_plain.sse")"
    curl -s -b "$CJ" "$BASE/api/conversations/$CID/messages" > "$WORK/messages.json"
    python3 - "$WORK/chat_plain.sse" "$WORK/messages.json" <<'EOF'
import json, sys
text = ""
for line in open(sys.argv[1]):
    if not line.startswith("data: "):
        continue
    event = json.loads(line[6:])
    if event.get("type") in ("text", "delta"):
        text += event.get("text", "")
if not text.strip():
    raise SystemExit("assistant stream contained no text")
messages = json.load(open(sys.argv[2]))
if isinstance(messages, dict):
    messages = messages.get("messages", [])
assistant = [m for m in messages if m.get("Role", m.get("role")) == "assistant"]
if not assistant or not any(text in m.get("Content", m.get("content", "")) for m in assistant):
    raise SystemExit("persisted assistant message does not match the streamed reply")
EOF
    [ $? -eq 0 ] && ok "C1 real provider assistant text delta and persistence" || bad "C1 real provider assistant delta/persistence: $(tail -c 300 "$WORK/chat_plain.sse")"
else
    grep -q '"text":"mock ' "$WORK/chat_plain.sse" && grep -q '"text":"reply"' "$WORK/chat_plain.sse" \
        && ok "C1 chat streams mock reply" || bad "C1 chat streaming"
    grep -q '"type":"done"' "$WORK/chat_plain.sse" && ok "C1 chat done frame" || bad "C1 done frame"
    curl -s -b "$CJ" "$BASE/api/conversations/$CID/messages" | grep -q '"mock reply"' \
        && ok "C1 chat persisted" || bad "C1 chat persistence"
fi

# ── core 3: cowork dispatch → stream → persist ────────────────────────
curl -s -b "$CJ" -N -m 20 -X POST "$BASE/api/chat" -H 'Content-Type: application/json' \
    -d "{\"conversation_id\":$CID,\"provider_id\":\"$PROVIDER_ID\",\"content\":\"run it\",\"orchestrate\":true}" \
    > "$WORK/chat_cowork.sse"
grep -q '"type":"cowork_job"' "$WORK/chat_cowork.sse" && ok "C3 dispatch envelope" || bad "C3 dispatch envelope"
grep -q '"type":"cowork_run"' "$WORK/chat_cowork.sse" && grep -q 'SUCCEEDED' "$WORK/chat_cowork.sse" \
    && ok "C3 run terminal SUCCEEDED" || bad "C3 run terminal"
curl -s -b "$CJ" "$BASE/api/conversations/$CID/messages" | grep -q '"job_id":"run_' \
    && ok "C3 run persisted with job_id" || bad "C3 run persistence"
JOB=$(python3 - "$WORK/chat_cowork.sse" <<'EOF'
import json, sys
for line in open(sys.argv[1]):
    if line.startswith("data: "):
        d = json.loads(line[6:])
        if d.get("type") == "cowork_job":
            print(d["job_id"]); break
EOF
)

# ── core 3: artifacts upload + segmented read ─────────────────────────
echo "e2e5 artifact payload hello" > "$WORK/note.txt"
AID=$(curl -s -b "$CJ" -X POST "$BASE/api/attachments" -F "file=@$WORK/note.txt" \
    | python3 -c "import sys,json;print(json.load(sys.stdin)['artifact_id'])")
[ -n "$AID" ] && ok "C3 artifact upload" || bad "C3 artifact upload"
SEG=$(curl -s -b "$CJ" "$BASE/api/attachments/read?artifact_id=$AID&offset=6&max_bytes=7")
echo "$SEG" | grep -q '"content":"rtifact"' && ok "C3 artifact segment read" || bad "C3 segment read: $SEG"

# ── core 3: cancel a running workflow ──────────────────────────────────
python3 - "$WORK/data/config.json" <<'EOF'
import json, sys
p = sys.argv[1]
c = json.load(open(p))
c["cowork"]["chat_workflow_id"] = "console_e2e5_wait"
json.dump(c, open(p, "w"), indent=2, ensure_ascii=False)
EOF
kill "$CONSOLE_PID" 2>/dev/null; wait "$CONSOLE_PID" 2>/dev/null
"$WORK/fusion-console" >> "$WORK/console.log" 2>&1 &
CONSOLE_PID=$!
wait_for "$BASE/api/health" "console restart (wait wf)" 30 || exit 1
curl -s -c "$CJ" -X POST "$BASE/api/login" -H 'Content-Type: application/json' \
    -d '{"user":"admin","password":"fusion-admin-2026"}' > /dev/null
curl -s -b "$CJ" -N -m 20 -X POST "$BASE/api/chat" -H 'Content-Type: application/json' \
    -d "{\"conversation_id\":$CID,\"provider_id\":\"$PROVIDER_ID\",\"content\":\"wait\",\"orchestrate\":true}" \
    > "$WORK/chat_wait.sse"
WJOB=$(python3 - "$WORK/chat_wait.sse" <<'EOF'
import json, sys
for line in open(sys.argv[1]):
    if line.startswith("data: "):
        d = json.loads(line[6:])
        if d.get("type") == "cowork_job":
            print(d["job_id"]); break
EOF
)
curl -s -b "$CJ" "$BASE/api/cowork/run/$WJOB" | grep -q 'RUNNING' && ok "C3 status RUNNING" || bad "C3 status"
curl -s -b "$CJ" -X POST "$BASE/api/cowork/run/$WJOB/cancel" | grep -q '"cascaded_to"' \
    && ok "C3 cancel accepted" || bad "C3 cancel"
sleep 1
curl -s -m 3 "$COWORK_BASE/api/runs/$WJOB" \
    | grep -q '"cancelled"' && ok "C3 upstream final cancelled" || bad "C3 upstream cancel"
python3 - "$WORK/data/config.json" <<'EOF'
import json, sys
p = sys.argv[1]
c = json.load(open(p))
c["cowork"]["chat_workflow_id"] = "console_e2e5_smoke"
json.dump(c, open(p, "w"), indent=2, ensure_ascii=False)
EOF

# ── core 4: agent-studio teams (mailbox only, no lead start) ──────────
curl -s -b "$CJ" "$BASE/api/team/teams" | grep -q '"teams"' && ok "C4 teams.list proxy" || bad "C4 teams list"
TCREATE=$(curl -s -b "$CJ" -X POST "$BASE/api/team/create" -H 'Content-Type: application/json' \
    -d '{"team":{"name":"console-e2e5-tmp","members":[{"name":"lead","role":"lead"}]},"tasks":[],"lead_start":false}')
echo "$TCREATE" | grep -qiF "error" && bad "C4 team create: $TCREATE" || ok "C4 team create"
TNAME=$(echo "$TCREATE" | python3 -c "
import sys, json
try: print(json.load(sys.stdin)['team'])
except Exception: print('')
" 2>/dev/null)
if [ -n "$TNAME" ]; then
    curl -s -b "$CJ" -X POST "$BASE/api/team/send" -H 'Content-Type: application/json' \
        -d "{\"team\":\"$TNAME\",\"from\":\"lead\",\"to\":\"lead\",\"body\":\"e2e5 hello\"}" \
        | grep -q '"msg_id"' && ok "C4 team send (mailbox)" || bad "C4 team send"
    curl -s -b "$CJ" -X POST "$BASE/api/team/op" -H 'Content-Type: application/json' \
        -d "{\"op\":\"disband\",\"team\":\"$TNAME\",\"confirm\":true}" > /dev/null
    curl -s -b "$CJ" "$BASE/api/team/teams" | grep -qF "$TNAME" \
        && bad "C4 team disband (still listed)" || ok "C4 team disband"
else
    bad "C4 team create returned no name"
fi

# ── core 5: harness offline degrade + tooladmit fail-closed ───────────
curl -s -b "$CJ" "$BASE/api/dashboard" > "$WORK/dashboard.json"
python3 - "$WORK/dashboard.json" <<'EOF'
import json, sys
d = json.load(open(sys.argv[1]))
src = d.get("usage", {}).get("source") or d.get("source")
sys.exit(0 if src in ("offline", "harness", "live") else 1)
EOF
[ $? -eq 0 ] && ok "C5 dashboard degrades gracefully (HTTP 200)" || bad "C5 dashboard shape: $(head -c 120 "$WORK/dashboard.json")"
FUSION_HARNESS_SOCKET="$WORK/absent.sock" "$WORK/fusion-console" tooladmit \
    -socket "$WORK/absent.sock" -timeout 1 < /dev/null > /dev/null 2>&1
[ $? -eq 2 ] && ok "C5 tooladmit fails closed (exit 2)" || bad "C5 tooladmit exit code"

# ── report ─────────────────────────────────────────────────────────────
say "----------------------------------------"
say "passed=$PASS failed=$FAIL"
if [ "$FAIL" -gt 0 ]; then
    say "console log tail:"
    tail -20 "$WORK/console.log"
    exit 1
fi
say "five-core e2e: ALL GREEN"
