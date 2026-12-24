#!/usr/bin/env bash
# Smoke test for a running console instance. Verifies auth, conversation CRUD
# and the dashboard API end-to-end against a throwaway data dir.
# Usage: scripts/smoke.sh [port]   (default 11481; requires curl + sqlite3)
set -euo pipefail

PORT="${1:-11481}"
BASE="http://127.0.0.1:${PORT}"
DIR="$(mktemp -d /tmp/fc-smoke.XXXXXX)"
PASS_PWD="smoke-$(date +%s)"

cleanup() {
    [[ -n "${SVR_PID:-}" ]] && kill "$SVR_PID" 2>/dev/null || true
    rm -rf "$DIR"
}
trap cleanup EXIT

BIN="$(cd "$(dirname "$0")/.." && pwd)/bin/fusion-console"
[[ -x "$BIN" ]] || { echo "FAIL: $BIN missing (run make build)"; exit 1; }

echo "== start console on :${PORT} (dir ${DIR})"
printf '{"server": {"host": "127.0.0.1", "port": %s}, "provider": [], "agent": []}\n' "$PORT" > "$DIR/config.json"
FUSION_CONSOLE_DIR="$DIR" FUSION_CONSOLE_ADMIN_PASSWORD="$PASS_PWD" "$BIN" &
SVR_PID=$!
for i in $(seq 1 30); do
    curl -sf "${BASE}/api/health" >/dev/null 2>&1 && break
    sleep 0.5
done

echo "== login"
CJ="$DIR/cookies.txt"
curl -sf -c "$CJ" -X POST "${BASE}/api/login" \
    -H 'Content-Type: application/json' \
    -d "{\"user\":\"admin\",\"password\":\"${PASS_PWD}\"}" >/dev/null

echo "== create + rename + list + delete conversation"
CID=$(curl -sf -b "$CJ" -X POST "${BASE}/api/conversations" \
    -H 'Content-Type: application/json' -d '{"title":"smoke","kind":"chat"}' | python3 -c 'import json,sys;print(json.load(sys.stdin)["id"])')
curl -sf -b "$CJ" -X PATCH "${BASE}/api/conversations/${CID}" \
    -H 'Content-Type: application/json' -d '{"title":"smoke-renamed"}' >/dev/null
curl -sf -b "$CJ" "${BASE}/api/conversations" | grep -q "smoke-renamed"
curl -sf -b "$CJ" -X DELETE "${BASE}/api/conversations/${CID}" >/dev/null
curl -sf -b "$CJ" "${BASE}/api/conversations" | grep -q "smoke-renamed" && { echo "FAIL: delete did not remove"; exit 1; } || true

echo "== dashboard offline envelope + bad range (no harness service in smoke)"
# A live local harness service legitimately answers source=harness with zero
# rows; the honest contract is only that the API shape is never demo data.
curl -sf -b "$CJ" "${BASE}/api/dashboard?range=week" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["source"] in ("offline","harness"), d'
curl -sf -b "$CJ" "${BASE}/api/costs" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["source"] in ("offline","harness"), d'
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b "$CJ" "${BASE}/api/dashboard?range=bogus")
[[ "$CODE" == "400" ]] || { echo "FAIL: bad range gave $CODE"; exit 1; }

echo "== cowork approvals: unknown id = 404"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b "$CJ" -X POST "${BASE}/api/cowork/approvals/appr-none" -H 'Content-Type: application/json' -d '{"decision":"approve","expected_version":1}')
[[ "$CODE" == "404" ]] || { echo "FAIL: unknown approval gave $CODE"; exit 1; }

echo "== business workbench: auth gate, honest offline read, mutation fail visible"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/business/policy?policy_key=k&tenant_id=default")
[[ "$CODE" == "401" ]] || { echo "FAIL: unauthenticated business read gave $CODE"; exit 1; }
curl -sf -b "$CJ" "${BASE}/api/business/policy?policy_key=k&tenant_id=default" \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["source"]=="offline", d'
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b "$CJ" -X POST "${BASE}/api/business/intent" \
    -H 'Content-Type: application/json' -d '{"kind":"bid","tenant_id":"default","platform":"freelancer"}')
[[ "$CODE" == "502" ]] || { echo "FAIL: mutation without daemon gave $CODE"; exit 1; }
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b "$CJ" -X POST "${BASE}/api/business/intent" \
    -H 'Content-Type: application/json' -d '{"kind":"bid","tenant_id":"other","platform":"freelancer"}')
[[ "$CODE" == "403" ]] || { echo "FAIL: cross-tenant gave $CODE"; exit 1; }
CODE=$(curl -s -o /dev/null -w '%{http_code}' -b "$CJ" -X POST "${BASE}/api/business/intent" \
    -H 'Content-Type: application/json' -d '{"kind":"bid","tenant_id":"default","platform":"upwork"}')
[[ "$CODE" == "400" ]] || { echo "FAIL: upwork gave $CODE"; exit 1; }

echo "SMOKE PASS (port ${PORT})"
