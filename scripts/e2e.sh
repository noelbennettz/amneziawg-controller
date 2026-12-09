#!/usr/bin/env bash
# e2e.sh - the conformance run against the real image.
#
# What it proves is the part no unit test can: that the container starts, that
# the routes answer over TCP, and that the wire in CONTRACT.md is what this build
# speaks. The negative cases come from that file's table, so a change in the
# contract that is not a change here fails loudly.
#
#   scripts/e2e.sh            build the image, run the suite, clean up
#   SKIP_BUILD=1 IMAGE=... scripts/e2e.sh   use an image that is already built
#
# No outside network: the installation here is a scripted client, and a real box
# is not what is under test - the wire is.
set -euo pipefail

repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$repo_root"

IMAGE=${IMAGE:-amneziawg-controller:e2e}
NAME=${NAME:-awgc-e2e}
VOLUME=${VOLUME:-awgc-e2e-data}
PORT=${PORT:-18443}
BASE="http://127.0.0.1:${PORT}"
PASSWORD=${PASSWORD:-e2e-correct-horse-battery}
INSTANCE_ID=${INSTANCE_ID:-e2e-instance-0001}

work=$(mktemp -d)
cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker volume rm -f "$VOLUME" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() { printf '\n::error::%s\n' "$*" >&2; exit 1; }
ok()   { printf '  ok   %s\n' "$*"; }

# check <name> <expected status> <curl args...>
check() {
  local name=$1 want=$2; shift 2
  local status
  status=$(curl -sS -o "$work/body" -w '%{http_code}' "$@" || true)
  if [ "$status" != "$want" ]; then
    printf '\n::error::%s: got HTTP %s, want %s\n' "$name" "$status" "$want" >&2
    sed -n '1,20p' "$work/body" >&2
    exit 1
  fi
  ok "$name → $want"
}

# csrf_of reads the token out of whatever page or error body is in $work/body.
csrf_of() { sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p' "$work/body" | head -1; }

# beat_body <api_version> <wait_seconds> prints a beat.
beat_body() {
  cat <<JSON
{
  "instance_id": "${INSTANCE_ID}",
  "api_version": $1,
  "version": "e2e",
  "commit": "e2e0000",
  "total_servers": 1,
  "total_clients": 2,
  "active_servers": 1,
  "uptime_seconds": 42,
  "timestamp": $(date +%s),
  "capabilities": ["servers", "clients", "traffic", "settings", "diagnostics", "backup"],
  "controller": {
    "enabled": false,
    "mode": "push",
    "token_auth": false,
    "heartbeat": true,
    "rpc": true,
    "scopes": ["instance", "servers", "clients", "traffic", "diagnostics"]
  },
  "wait_seconds": $2,
  "results": []
}
JSON
}

printf '== image\n'
if [ "${SKIP_BUILD:-0}" != 1 ]; then
  docker buildx build --load -t "$IMAGE" . >/dev/null
fi
docker rm -f "$NAME" >/dev/null 2>&1 || true
docker volume rm -f "$VOLUME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" -p "127.0.0.1:${PORT}:8443" \
  -e CONTROLLER_PASSWORD="$PASSWORD" \
  -e CONTROLLER_INSECURE_HTTP=true \
  -v "$VOLUME:/var/lib/awg-controller" \
  "$IMAGE" >/dev/null
ok "container started"

printf '== the service answers\n'
deadline=$(($(date +%s) + 60))
until curl -fsS -o /dev/null "${BASE}/status" 2>/dev/null; do
  if [ "$(date +%s)" -ge "$deadline" ]; then
    docker logs "$NAME" >&2
    fail "the service never answered /status"
  fi
  sleep 1
done
ok "/status answers"
check "an anonymous page is redirected" 303 "${BASE}/"
check "the JSON API refuses an anonymous caller" 401 "${BASE}/api/installations"

printf '== operator login\n'
jar="$work/jar"
check "GET /login" 200 -c "$jar" "${BASE}/login"
csrf=$(csrf_of)
[ -n "$csrf" ] || fail "the login page carries no CSRF token"
check "POST /login without the token" 403 -X POST \
  --data-urlencode "user=admin" --data-urlencode "password=$PASSWORD" "${BASE}/login"
check "POST /login" 303 -b "$jar" -c "$jar" -X POST \
  --data-urlencode "csrf=$csrf" --data-urlencode "user=admin" \
  --data-urlencode "password=$PASSWORD" "${BASE}/login"

printf '== a join key is issued\n'
check "GET /keys" 200 -b "$jar" -c "$jar" "${BASE}/keys"
csrf=$(csrf_of)
check "POST /keys/new" 200 -b "$jar" -c "$jar" -X POST \
  --data-urlencode "csrf=$csrf" --data-urlencode "count=1" \
  --data-urlencode "label=e2e" --data-urlencode "uses=1" \
  --data-urlencode "hours=1" "${BASE}/keys/new"
join_key=$(grep -o 'awgj_[A-Za-z0-9_-]*' "$work/body" | head -1)
[ -n "$join_key" ] || fail "the issued key is not in the answer"
[ "${#join_key}" -ge 32 ] || fail "the issued key is ${#join_key} characters; the installation refuses fewer than 32"
printf '== enrolment\n'
beat_body 4 0 > "$work/beat.json"
check "the enrolling beat" 200 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${join_key}" --data @"$work/beat.json" "${BASE}/api/register"
token=$(sed -n 's/.*"token":"\([^"]*\)".*/\1/p' "$work/body")
[ -n "$token" ] || fail "the enrolling reply carried no credential"
retry=$(sed -n 's/.*"retry_after_seconds":\([0-9]*\).*/\1/p' "$work/body")
[ -n "$retry" ] || fail "the enrolling reply asked for no retry, so the box would wait a whole interval before its first real beat"
ok "a credential of ${#token} characters, retry after ${retry}s"

printf '== the beat pipeline\n'
check "a beat with the issued credential" 204 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${token}" --data @"$work/beat.json" "${BASE}/api/register"

beat_body 5 0 > "$work/newer.json"
check "a beat from a newer contract" 426 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${token}" --data @"$work/newer.json" "${BASE}/api/register"

check "a credential nobody issued" 401 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer awgn_0123456789012345678901234567890123" \
  --data @"$work/beat.json" "${BASE}/api/register"

check "a body that is not a beat" 400 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${token}" --data 'not json' "${BASE}/api/register"

printf '== a command reaches the box and comes back\n'
check "GET / (the fleet)" 200 -b "$jar" -c "$jar" "${BASE}/"
row=$(grep -o '/installations/[A-Za-z0-9_-]*' "$work/body" | head -1 | sed 's|/installations/||')
[ -n "$row" ] || fail "the fleet page lists no installation"
check "GET the detail page" 200 -b "$jar" -c "$jar" "${BASE}/installations/${row}"
csrf=$(csrf_of)
check "queue a stop" 303 -b "$jar" -c "$jar" -X POST \
  --data-urlencode "csrf=$csrf" --data-urlencode "method=POST" \
  --data-urlencode "path=/api/servers/s1/stop" --data-urlencode "label=e2e-stop" \
  "${BASE}/installations/${row}/command"

check "a route outside the scopes is not queued" 400 -b "$jar" -c "$jar" -X POST \
  --data-urlencode "csrf=$csrf" --data-urlencode "method=POST" \
  --data-urlencode "path=/api/settings" "${BASE}/installations/${row}/command"

beat_body 4 5 > "$work/hold.json"
check "a held beat carries the work" 200 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${token}" --data @"$work/hold.json" "${BASE}/api/register"
command_id=$(sed -n 's/.*"id":"\([^"]*\)".*/\1/p' "$work/body")
expires=$(sed -n 's/.*"expires":\([0-9.]*\).*/\1/p' "$work/body")
[ -n "$command_id" ] || fail "the held beat carried no command"
[ -n "$expires" ] || fail "the command carried no expiry; the installation would run it forever"
# The request the reply carried, read with a parser rather than a regex: the
# first and the last "path" in a JSON line are not always the same one.
python3 - "$work/body" <<'PY'
import json, sys
reply = json.load(open(sys.argv[1]))
commands = reply.get("commands") or []
if len(commands) != 1:
    sys.exit(f"the reply carried {len(commands)} commands, want 1: {reply}")
command = commands[0]
if command.get("method") != "POST" or command.get("path") != "/api/servers/s1/stop":
    sys.exit(f"the reply carried {command.get('method')} {command.get('path')}")
if not command.get("expires"):
    sys.exit("the command carries no expiry")
PY
ok "command ${command_id} offered with an expiry"

cat > "$work/result.json" <<JSON
{
  "instance_id": "${INSTANCE_ID}",
  "api_version": 4,
  "version": "e2e",
  "commit": "e2e0000",
  "uptime_seconds": 60,
  "timestamp": $(date +%s),
  "controller": {"enabled": false, "mode": "push", "rpc": true,
    "scopes": ["instance", "servers", "clients", "traffic", "diagnostics"]},
  "results": [{"id": "${command_id}", "status": 200, "body": "e30="}]
}
JSON
check "the result settles the command" 204 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${token}" --data @"$work/result.json" "${BASE}/api/register"

check "the detail page shows it settled" 200 -b "$jar" -c "$jar" "${BASE}/installations/${row}"
grep -q 'acked' "$work/body" || fail "the command is not shown as acked"
ok "the command is acked on the page"

printf '== revocation\n'
csrf=$(csrf_of)
check "revoke the installation" 303 -b "$jar" -c "$jar" -X POST \
  --data-urlencode "csrf=$csrf" "${BASE}/installations/${row}/delete"
check "the revoked box's next beat" 401 -X POST -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${token}" --data @"$work/beat.json" "${BASE}/api/register"

printf '\nPASS: the image answers the wire in CONTRACT.md\n'
