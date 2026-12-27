#!/usr/bin/env bash
# Proves the whole life of an install against a local registry and release page:
# install, second setup, sign in, update, backup, restore, failed update, uninstall.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
registry_port=${REGISTRY_PORT:-5055} release_port=${RELEASE_PORT:-5056}

export COMPOSE_PROJECT_NAME=heliolytics-selftest
export HELIOLYTICS_IMAGE="localhost:$registry_port/heliolytics-api"
export HELIOLYTICS_RELEASES="http://127.0.0.1:$release_port"
export HELIOLYTICS_DIR="$work/heliolytics"
export HELIOLYTICS_PASSWORD='a long test password'

step() { printf '\n##### %s\n' "$1"; }
fail() { printf 'FAILED: %s\n' "$1" >&2; exit 1; }

cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ] && [ -f "$HELIOLYTICS_DIR/.env" ]; then
    (cd "$HELIOLYTICS_DIR" && docker compose ps --all && docker compose logs --tail 40) || true
  fi
  if [ -f "$HELIOLYTICS_DIR/.env" ]; then (cd "$HELIOLYTICS_DIR" && docker compose down --volumes >/dev/null 2>&1) || true; fi
  docker rm -f -v heliolytics-selftest-registry >/dev/null 2>&1 || true
  if [ -n "${releases_pid:-}" ]; then kill "$releases_pid" 2>/dev/null || true; fi
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT

cli() { "$HELIOLYTICS_DIR/heliolytics" "$@"; }
api() { # api METHOD PATH [BODY]: prints the status, the body goes to $work/body
  local args=(-sS -o "$work/body" -w '%{http_code}' -X "$1" -H "Authorization: Bearer ${token:-}")
  if [ $# -gt 2 ]; then args+=(-H 'Content-Type: application/json' -d "$3"); fi
  curl "${args[@]}" "http://127.0.0.1:$port$2"
}
sign_in() {
  local body="{\"password\":\"$1\",\"deviceName\":\"test phone\",\"client\":\"app\"}" # Bash 3.2 on macOS splits a brace list inside "$()".
  [ "$(token='' api POST /api/auth/login "$body")" = "$2" ] ||
    fail "sign-in with '$1' did not answer $2: $(cat "$work/body")"
}
read_body() { python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$work/body" "$1"; }
set_name() {
  local body="{\"name\":\"$1\",\"birthDate\":null,\"sex\":null,\"heightCm\":null,\"weightKg\":null}"
  [ "$(api PUT /api/profile "$body")" = 204 ] || fail "profile write: $(cat "$work/body")"
}
expect_name() {
  [ "$(api GET /api/profile)" = 200 ] || fail "profile read: $(cat "$work/body")"
  [ "$(read_body name)" = "$1" ] || fail "profile name is $(read_body name), want $1"
}
expect_version() {
  [ "$(api GET /version)" = 200 ] || fail "version read: $(cat "$work/body")"
  [ "$(read_body version)" = "$1" ] || fail "version is $(read_body version), want $1"
}

step 'build two releases and a broken one'
docker run -d --name heliolytics-selftest-registry -p "127.0.0.1:$registry_port:5000" registry:2 >/dev/null
for version in 0.1.0 0.2.0; do
  docker build -q --build-arg "VERSION=$version" -t "$HELIOLYTICS_IMAGE:$version" "$root" >/dev/null
  docker push -q "$HELIOLYTICS_IMAGE:$version"
done
# Its server never starts.
docker build -q -t "$HELIOLYTICS_IMAGE:0.3.0" - >/dev/null <<EOF
FROM $HELIOLYTICS_IMAGE:0.2.0
ENV ADDR=broken
EOF
docker push -q "$HELIOLYTICS_IMAGE:0.3.0"
for version in 0.1.0 0.2.0 0.3.0; do
  bash "$root/selfhost/package.sh" "$version" "$work/releases/download/v$version"
done
echo 0.1.0 >"$work/latest"
python3 - "$work" "$release_port" <<'PY' &
import functools, http.server, sys

work, port = sys.argv[1], int(sys.argv[2])

class Handler(http.server.SimpleHTTPRequestHandler):
    def send_head(self):
        if self.path == "/latest":
            self.send_response(302)
            self.send_header("Location", "/tag/v" + open(work + "/latest").read().strip())
            self.end_headers()
            return None
        if self.path.startswith("/tag/"):
            self.send_response(200)
            self.end_headers()
            return None
        return super().send_head()

    def log_message(self, *args):
        pass

http.server.ThreadingHTTPServer(("127.0.0.1", port), functools.partial(Handler, directory=work + "/releases")).serve_forever()
PY
releases_pid=$!
until curl -fsS -o /dev/null "$HELIOLYTICS_RELEASES/tag/ready" 2>/dev/null; do sleep 0.2; done

step 'install with the published command'
curl -fsSL "$HELIOLYTICS_RELEASES/download/v0.1.0/setup.sh" | bash
port=$(sed -n 's/^API_PORT=//p' "$HELIOLYTICS_DIR/.env")
expect_version 0.1.0
[ -n "$(find "$HELIOLYTICS_DIR/.env" -perm 600)" ] || fail '.env is readable by others'

step 'sign in'
sign_in 'the wrong password' 401
sign_in "$HELIOLYTICS_PASSWORD" 200
token=$(read_body token) server=$(read_body serverId)
set_name first
expect_name first

step 'run setup again: nothing is lost'
before=$(grep _PASSWORD= "$HELIOLYTICS_DIR/.env")
curl -fsSL "$HELIOLYTICS_RELEASES/download/v0.1.0/setup.sh" | bash
[ "$(grep _PASSWORD= "$HELIOLYTICS_DIR/.env")" = "$before" ] || fail 'the secrets changed'
expect_name first

step 'update'
cli update | grep 'latest version'
echo 0.2.0 >"$work/latest"
cli update
expect_version 0.2.0
expect_name first
[ "$(cli version)" = 0.2.0 ] || fail 'the command was not updated'

step 'daily backup'
for _ in $(seq 60); do
  if ls "$HELIOLYTICS_DIR"/backups/*.dump >/dev/null 2>&1; then break; fi
  sleep 1
done
(cd "$HELIOLYTICS_DIR" && docker compose logs backup | grep 'saved heliolytics-') || fail 'the backup service saved nothing'

step 'backup and restore'
file=$(cli backup | grep -o 'backups/.*')
[ "$(cli backup | grep -o 'backups/.*')" != "$file" ] || fail 'a second backup replaced the first'
set_name second
cli restore "$file"
expect_name first
echo garbage >"$work/garbage.dump"
if cli restore "$work/garbage.dump"; then fail 'a broken file was restored'; fi
expect_name first

step 'a broken release goes back by itself'
echo 0.3.0 >"$work/latest"
if cli update; then fail 'the broken release was accepted'; fi
expect_version 0.2.0
expect_name first
sign_in "$HELIOLYTICS_PASSWORD" 200
[ "$(read_body serverId)" = "$server" ] || fail 'the server ID changed'

step 'devices and password'
cli devices | grep 'test phone'
cli connect 'test assistant' | grep '/mcp --header "Authorization: Bearer hlt_'
cli devices | grep 'test assistant'
HELIOLYTICS_PASSWORD='another long password' cli password
[ "$(api GET /api/profile)" = 401 ] || fail 'the old sign-in still works'
sign_in 'another long password' 200

step 'status and uninstall'
cli status | grep 'The server answers on this machine'
cli uninstall
if docker volume inspect "${COMPOSE_PROJECT_NAME}_pgdata" >/dev/null 2>&1; then fail 'the data volume is still here'; fi

printf '\nself-host test passed\n'
