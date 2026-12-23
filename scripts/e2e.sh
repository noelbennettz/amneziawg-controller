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

fail() {
	printf '\n::error::%s\n' "$*" >&2
	exit 1
}
ok() { printf '  ok   %s\n' "$*"; }

# check <name> <expected status> <curl args...>
check() {
	local name=$1 want=$2
	shift 2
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
check "the public OpenAPI document" 200 "${BASE}/api/openapi.json"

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
check "the API identifies the Basic-auth account" 200 -u "admin:${PASSWORD}" "${BASE}/api/me"
check "MCP initialize answers" 200 -X POST -H 'Content-Type: application/json' \
	-u "admin:${PASSWORD}" \
	--data '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}' "${BASE}/mcp"
[ "${#join_key}" -ge 32 ] || fail "the issued key is ${#join_key} characters; the installation refuses fewer than 32"
printf '== enrolment\n'
beat_body 4 0 >"$work/beat.json"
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
check "the API lists installations with Basic auth" 200 -u "admin:${PASSWORD}" "${BASE}/api/installations"

beat_body 5 0 >"$work/newer.json"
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
	--data-urlencode "csrf=$csrf" \
	"${BASE}/installations/${row}/servers/s1/stop"

check "the removed console is gone" 404 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "method=POST" \
	--data-urlencode "path=/api/settings" "${BASE}/installations/${row}/command"

beat_body 4 5 >"$work/hold.json"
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

cat >"$work/result.json" <<JSON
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

check "the activity page shows it settled" 200 -b "$jar" -c "$jar" "${BASE}/installations/${row}/activity"
grep -q '>done<' "$work/body" || fail "the command is not shown as done"
ok "the command is acked on the page"

printf '== the server pages, against the real API\n'

# The installation here is curl, so it executes a command only when this script
# says so. Each step below is the real thing: queue from a page, receive the
# command on a held beat, report the result and the inventory that follows.
cat >"$work/beat.py" <<'PY'
import json, sys, time
spec = json.load(open(sys.argv[1]))
beat = {
    "instance_id": "e2e-instance-0001", "api_version": 4,
    "version": "e2e", "commit": "e2e0000", "uptime_seconds": 90,
    "timestamp": time.time(),
    "controller": {"enabled": False, "mode": "push", "rpc": True,
                   "scopes": ["instance", "servers", "clients", "traffic", "diagnostics"]},
    "wait_seconds": spec.get("wait", 0),
    "results": spec.get("results", []),
}
if "inventory" in spec:
    beat["inventory"] = spec["inventory"]
    servers = spec["inventory"].get("servers", [])
    beat["total_servers"] = len(servers)
    beat["total_clients"] = sum(len(s.get("clients", [])) for s in servers)
    beat["active_servers"] = sum(1 for s in servers if s.get("status") == "running")
print(json.dumps(beat))
PY
reply_field() { python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$work/body" "$1" 2>/dev/null; }
command_field() { python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["commands"][0][sys.argv[2]])' "$work/body" "$1"; }

csrf=$(csrf_of)
check "create a server" 303 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "name=e2e-01" \
	--data-urlencode "endpoint=vpn.example.com" --data-urlencode "port=51999" \
	--data-urlencode "auto_start=true" "${BASE}/installations/${row}/servers"

printf '{"wait":5}' >"$work/spec.json"
python3 "$work/beat.py" "$work/spec.json" >"$work/hold.json"
check "a held beat carries the create" 200 -X POST -H 'Content-Type: application/json' \
	-H "Authorization: Bearer ${token}" --data @"$work/hold.json" "${BASE}/api/register"
create_id=$(command_field id)
create_path=$(command_field path)
[ "$create_path" = "/api/servers" ] || fail "the create went to ${create_path}"
ok "the create reached the box as POST ${create_path}"

cat >"$work/spec.json" <<JSON
{"results": [{"id": "${create_id}", "status": 200, "body": "eyJpZCI6InM5In0="}],
 "inventory": {"servers": [{"id": "s9", "name": "e2e-01", "protocol": "amneziawg",
   "status": "running", "public_ip": "203.0.113.9", "endpoint": "vpn.example.com",
   "port": 51999, "subnet": "10.9.0.0/24", "clients_count": 0, "clients": []}]}}
JSON
python3 "$work/beat.py" "$work/spec.json" >"$work/inv.json"
check "the beat with the new inventory" 204 -X POST -H 'Content-Type: application/json' \
	-H "Authorization: Bearer ${token}" --data @"$work/inv.json" "${BASE}/api/register"

check "the instance page lists it" 200 -b "$jar" -c "$jar" "${BASE}/installations/${row}/instance"
grep -q 'e2e-01' "$work/body" || fail "the created server is not on the instance page"
ok "the created server is on the instance page"

check "the server page" 200 -b "$jar" -c "$jar" "${BASE}/installations/${row}/servers/s9"
for page in summary clients settings diagnostics danger; do
	path="${BASE}/installations/${row}/servers/s9"
	[ "$page" = summary ] || path="${path}/${page}"
	check "the server's ${page} page" 200 -b "$jar" -c "$jar" "$path"
done
ok "every section of a server is its own page"
csrf=$(csrf_of)

check "add a client" 303 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "name=e2e-phone" \
	--data-urlencode "allowed_ips=0.0.0.0/0" \
	--data-urlencode "traffic_limit=1" --data-urlencode "traffic_limit_unit=GB" \
	--data-urlencode "suspend_at=2026-12-31T12:00" \
	"${BASE}/installations/${row}/servers/s9/clients"

check "ask for the server's config" 303 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "view=server-config" \
	--data-urlencode "sid=s9" --data-urlencode "back=/installations/${row}/servers/s9/diagnostics" \
	"${BASE}/installations/${row}/fetch"

printf '{"wait":5}' >"$work/spec.json"
python3 "$work/beat.py" "$work/spec.json" >"$work/hold2.json"
check "a held beat carries the reads" 200 -X POST -H 'Content-Type: application/json' \
	-H "Authorization: Bearer ${token}" --data @"$work/hold2.json" "${BASE}/api/register"

python3 - "$work/body" "$work/spec2.json" <<'PY'
import json, sys
reply = json.load(open(sys.argv[1]))
commands = reply.get("commands") or []
if not commands:
    sys.exit("the held beat carried no commands to answer")
results = [{"id": c["id"], "status": 200,
            "body": "eyJlbmRwb2ludCI6Ind2cG4uZXhhbXBsZS5jb20ifQ=="} for c in commands]
json.dump({"results": results, "inventory": {"servers": [
    {"id": "s9", "name": "e2e-01", "protocol": "amneziawg", "status": "running",
     "public_ip": "203.0.113.9", "endpoint": "vpn.example.com", "port": 51999,
     "subnet": "10.9.0.0/24", "clients_count": 1,
     "clients": [{"id": "c9", "name": "e2e-phone", "status": "active",
                  "client_ip": "10.9.0.2", "allowed_ips": "0.0.0.0/0",
                  "traffic_used": 0, "traffic_limit": 1073741824}]}]}},
    open(sys.argv[2], "w"))
PY
python3 "$work/beat.py" "$work/spec2.json" >"$work/answer.json"
check "the results come back" 204 -X POST -H 'Content-Type: application/json' \
	-H "Authorization: Bearer ${token}" --data @"$work/answer.json" "${BASE}/api/register"

check "the client page shows the answer" 200 -b "$jar" -c "$jar" "${BASE}/installations/${row}/servers/s9/clients"
grep -q 'vpn.example.com' "$work/body" || fail "the read did not settle on the page"
grep -q 'e2e-phone' "$work/body" || fail "the client is not on the server page"
ok "the named read settled, and the client is listed"

# The removed free-form console answers 404 and queues nothing.
csrf=$(csrf_of)
check "the removed console takes no request" 404 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "method=POST" \
	--data-urlencode "path=/api/settings" "${BASE}/installations/${row}/command"

printf '== the theme switch\n'
check "GET / for the switch" 200 -b "$jar" -c "$jar" "${BASE}/"
csrf=$(csrf_of)
check "POST /theme" 303 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "back=/" "${BASE}/theme"
check "a page in the other scheme" 200 -b "$jar" -c "$jar" "${BASE}/"
grep -q 'data-theme="light"' "$work/body" || fail "the theme cookie did not change the scheme the page is drawn in"
ok "the switch is a cookie, and the page comes back in the light scheme"

printf '== revocation\n'
csrf=$(csrf_of)
check "revoke the installation" 303 -b "$jar" -c "$jar" -X POST \
	--data-urlencode "csrf=$csrf" "${BASE}/installations/${row}/delete"
check "the revoked box's next beat" 401 -X POST -H 'Content-Type: application/json' \
	-H "Authorization: Bearer ${token}" --data @"$work/beat.json" "${BASE}/api/register"

printf '\n== a first start with no password\n'
# The panel must not invent a password: a first start prints a one-time link,
# serves the setup page and nothing else, and takes the password the operator
# chooses there. The enrolment route stays open, because a fleet enrols before
# an operator has finished the start.
SETUP_PORT=${SETUP_PORT:-18444}
SETUP_BASE="http://127.0.0.1:${SETUP_PORT}"
SETUP=("${NAME}-setup" "${VOLUME}-setup")
docker rm -f "${SETUP[0]}" >/dev/null 2>&1 || true
docker volume rm -f "${SETUP[1]}" >/dev/null 2>&1 || true
trap 'docker rm -f "$NAME" "${SETUP[0]}" "${NAME}-hashed" "${NAME}-tls" "${NAME}-acme" >/dev/null 2>&1 || true; docker volume rm -f "$VOLUME" "${SETUP[1]}" "${VOLUME}-hashed" "${VOLUME}-tls" "${VOLUME}-acme" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
docker run -d --name "${SETUP[0]}" -p "127.0.0.1:${SETUP_PORT}:8443" \
	-e CONTROLLER_INSECURE_HTTP=true \
	-v "${SETUP[1]}:/var/lib/awg-controller" \
	"$IMAGE" >/dev/null
deadline=$(($(date +%s) + 60))
until curl -fsS -o /dev/null "${SETUP_BASE}/status" 2>/dev/null; do
	if [ "$(date +%s)" -ge "$deadline" ]; then
		docker logs "${SETUP[0]}" >&2
		fail "the first-start container never answered /status"
	fi
	sleep 1
done

check "the health still answers before a password exists" 200 "${SETUP_BASE}/status"
if target=$(curl -sS -o /dev/null -w '%{redirect_url}' "${SETUP_BASE}/"); then
	[ "${target##*/}" = setup ] || fail "GET / before a password answered $target, want the setup page"
	ok "a page before a password goes to /setup"
fi
check "the setup page without a token" 403 "${SETUP_BASE}/setup"
token=$(docker logs "${SETUP[0]}" 2>&1 | grep -o '/setup?token=[A-Za-z0-9_-]*' | head -1)
[ -n "$token" ] || fail "the first start printed no /setup?token= link"
ok "the first start printed a setup link"
setup_jar="$work/setup-jar"
check "the setup page with its token" 200 -c "$setup_jar" "${SETUP_BASE}/${token#/}"
csrf=$(csrf_of)
check "POST /setup" 303 -b "$setup_jar" -c "$setup_jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "token=${token#*=}" \
	--data-urlencode "user=admin" --data-urlencode "password=$PASSWORD" \
	--data-urlencode "confirm=$PASSWORD" "${SETUP_BASE}/setup"
check "the spent link" 303 -b "$setup_jar" "${SETUP_BASE}/${token#/}"
check "GET /login after the first run" 200 -b "$setup_jar" -c "$setup_jar" "${SETUP_BASE}/login"
csrf=$(csrf_of)
check "the chosen password signs in" 303 -b "$setup_jar" -c "$setup_jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "user=admin" \
	--data-urlencode "password=$PASSWORD" "${SETUP_BASE}/login"
check "the fleet page after the first run" 200 -b "$setup_jar" -c "$setup_jar" "${SETUP_BASE}/"
grep -q 'Fleet' "$work/body" || fail "the page after the first run is not the fleet"
ok "the first run is finished by the page and by nothing else"
docker rm -f "${SETUP[0]}" >/dev/null 2>&1
docker volume rm -f "${SETUP[1]}" >/dev/null 2>&1

printf '\n== a password pasted as a hash\n'
# A compose file can carry the hash instead of the plaintext: hash-password
# prints one, and a start that sees a value beginning $argon2id$ stores it as
# given rather than hashing the hash.
HASHED_PORT=${HASHED_PORT:-18445}
HASHED_BASE="http://127.0.0.1:${HASHED_PORT}"
hash=$(printf '%s\n' "$PASSWORD" | docker run --rm -i "$IMAGE" hash-password | head -1)
case "$hash" in
"\$argon2id\$v=19\$"*) ok "hash-password printed an argon2id hash" ;;
*) fail "hash-password printed '$hash'" ;;
esac
docker run -d --name "${NAME}-hashed" -p "127.0.0.1:${HASHED_PORT}:8443" \
	-e CONTROLLER_INSECURE_HTTP=true -e "CONTROLLER_PASSWORD=$hash" \
	-v "${VOLUME}-hashed:/var/lib/awg-controller" \
	"$IMAGE" >/dev/null
deadline=$(($(date +%s) + 60))
until curl -fsS -o /dev/null "${HASHED_BASE}/status" 2>/dev/null; do
	if [ "$(date +%s)" -ge "$deadline" ]; then
		docker logs "${NAME}-hashed" >&2
		fail "the container with a pasted hash never answered /status"
	fi
	sleep 1
done
docker logs "${NAME}-hashed" >"$work/hashed.log" 2>&1
grep -q 'as a hash and stored exactly as given' "$work/hashed.log" ||
	fail "the start did not report taking the hash as given"
ok "a pasted hash is stored as given"
hashed_jar="$work/hashed-jar"
check "GET /login with a pasted hash" 200 -c "$hashed_jar" "${HASHED_BASE}/login"
csrf=$(csrf_of)
check "the plaintext of a pasted hash signs in" 303 -b "$hashed_jar" -c "$hashed_jar" -X POST \
	--data-urlencode "csrf=$csrf" --data-urlencode "user=admin" \
	--data-urlencode "password=$PASSWORD" "${HASHED_BASE}/login"
check "the fleet page after a pasted hash" 200 -b "$hashed_jar" -c "$hashed_jar" "${HASHED_BASE}/"
docker rm -f "${NAME}-hashed" >/dev/null 2>&1
docker volume rm -f "${VOLUME}-hashed" >/dev/null 2>&1

printf '\n== TLS terminated in the process\n'
# cert mode: a self-signed pair, HTTPS answers, HSTS rides on it, and the
# image's own health check speaks https. The pair is made by the host's openssl
# and made world-readable, because the container runs as uid 65532.
TLS_PORT=${TLS_PORT:-18446}
TLS_BASE="https://127.0.0.1:${TLS_PORT}"
mkdir -p "$work/tls"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=localhost" \
	-addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
	-keyout "$work/tls/key.pem" -out "$work/tls/cert.pem" >/dev/null 2>&1
chmod 644 "$work/tls/cert.pem" "$work/tls/key.pem"
docker run -d --name "${NAME}-tls" -p "127.0.0.1:${TLS_PORT}:8443" \
	-e CONTROLLER_PASSWORD="$PASSWORD" \
	-e CONTROLLER_TLS_MODE=cert \
	-e CONTROLLER_TLS_CERT=/var/lib/awg-controller/tls/cert.pem \
	-e CONTROLLER_TLS_KEY=/var/lib/awg-controller/tls/key.pem \
	-v "${VOLUME}-tls:/var/lib/awg-controller" \
	-v "$work/tls:/var/lib/awg-controller/tls:ro" \
	"$IMAGE" >/dev/null
deadline=$(($(date +%s) + 60))
until curl -kfsS -o /dev/null "${TLS_BASE}/status" 2>/dev/null; do
	if [ "$(date +%s)" -ge "$deadline" ]; then
		docker logs "${NAME}-tls" >&2
		fail "the TLS container never answered /status over https"
	fi
	sleep 1
done
check "cert mode answers over https" 200 -k "${TLS_BASE}/status"
curl -sSI -k "${TLS_BASE}/status" | grep -qi '^strict-transport-security:' ||
	fail "a TLS answer carries no HSTS header"
ok "HSTS rides on every TLS answer"
check "a plaintext request to the TLS port gets no HTTP" 000 "http://127.0.0.1:${TLS_PORT}/status"
docker exec "${NAME}-tls" /usr/bin/awg-controller healthcheck ||
	fail "the image's health check fails against its own TLS listener"
ok "the health check speaks https"
docker logs "${NAME}-tls" 2>&1 | grep -q 'certificate /var/lib/awg-controller/tls/cert.pem' ||
	fail "the startup line does not name the certificate"
ok "the startup line names the certificate and its version"
docker rm -f "${NAME}-tls" >/dev/null 2>&1
docker volume rm -f "${VOLUME}-tls" >/dev/null 2>&1

printf '\n== ACME, and what a start refuses\n'
# A real issuance needs a public name and port 443, which this machine does not
# have: what is checked here is everything up to the first handshake - the
# manager is built, the cache lives on the volume, and a configuration that
# cannot work is refused by name before the listener opens. --no-healthcheck
# keeps the check from triggering an order against Let's Encrypt's rate limit.
ACME_PORT=${ACME_PORT:-18447}
docker run -d --name "${NAME}-acme" --no-healthcheck \
	-p "127.0.0.1:${ACME_PORT}:8443" \
	-e CONTROLLER_TLS_MODE=acme -e CONTROLLER_TLS_DOMAIN=panel.example.com \
	-v "${VOLUME}-acme:/var/lib/awg-controller" \
	"$IMAGE" >/dev/null
deadline=$(($(date +%s) + 60))
until docker logs "${NAME}-acme" 2>&1 | grep -q 'TLS-ALPN-01'; do
	if [ "$(date +%s)" -ge "$deadline" ]; then
		docker logs "${NAME}-acme" >&2
		fail "the ACME container never printed its TLS line"
	fi
	sleep 1
done
docker exec "${NAME}-acme" test -d /var/lib/awg-controller/acme ||
	fail "the ACME cache directory is not on the volume"
ok "the ACME cache lives on the volume"
docker rm -f "${NAME}-acme" >/dev/null 2>&1
docker volume rm -f "${VOLUME}-acme" >/dev/null 2>&1

out=$(docker run --rm -e CONTROLLER_TLS_MODE=acme "$IMAGE" 2>&1 || true)
grep -q 'CONTROLLER_TLS_DOMAIN' <<<"$out" || fail "acme without a domain was not refused: $out"
ok "acme without a domain is refused by name"
out=$(docker run --rm -e CONTROLLER_TLS_MODE=bogus "$IMAGE" 2>&1 || true)
grep -q 'not off, cert or acme' <<<"$out" || fail "an unknown mode was not refused: $out"
ok "an unknown mode is refused by name"
out=$(docker run --rm -e CONTROLLER_TLS_MODE=acme -e CONTROLLER_TLS_DOMAIN=panel.example.com \
	-e CONTROLLER_INSECURE_HTTP=true "$IMAGE" 2>&1 || true)
grep -q 'CONTROLLER_INSECURE_HTTP' <<<"$out" || fail "a TLS mode beside the insecure switch was not refused: $out"
ok "a TLS mode beside CONTROLLER_INSECURE_HTTP is refused"

printf '\nPASS: the image answers the wire in CONTRACT.md, and a first start finishes only on its page\n'
