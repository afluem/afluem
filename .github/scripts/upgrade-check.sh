#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'EOF2'
Usage: upgrade-check.sh OLD_BINARY NEW_BINARY DATABASE_URL

Checks that a running instance of the previous release keeps serving
while the new release migrates the database under it, as during a
rolling upgrade, and that the new release then starts on that database:

1. OLD migrates the empty database at DATABASE_URL and starts with the
   default roles.
2. NEW runs afluem migrate while OLD keeps running.
3. OLD must stay ready, answer /v1/health and log no error.
4. OLD stops; NEW starts on the migrated database and must become ready.

Exits 0 when every step passes and 1 with the failing step otherwise.
UPGRADE_CHECK_HTTP_PORT (18080) and UPGRADE_CHECK_ADMIN_PORT (19090)
move the listeners; UPGRADE_CHECK_SETTLE (15) is the seconds OLD runs
on the new schema before the checks.
EOF2
}

if [ $# -ne 3 ]; then
  usage
  exit 2
fi

old=$1
new=$2
db=$3
http=127.0.0.1:${UPGRADE_CHECK_HTTP_PORT:-18080}
admin=127.0.0.1:${UPGRADE_CHECK_ADMIN_PORT:-19090}
logs=$(mktemp -d)
pid=

stop() {
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill -TERM "$pid"
    wait "$pid" 2>/dev/null || true
  fi
  pid=
}

fail() {
  echo "upgrade-check: $*" >&2
  for f in "$logs"/*.log; do
    [ -s "$f" ] || continue
    echo "--- $(basename "$f")" >&2
    tail -n 40 "$f" >&2
  done
  stop
  exit 1
}

trap 'stop; rm -rf "$logs"' EXIT

vars=(AFLUEM_DATABASE_URL="$db" AFLUEM_LOG_FORMAT=json AFLUEM_HTTP_ADDR="$http" AFLUEM_ADMIN_ADDR="$admin"
  AFLUEM_PUBLIC_URL="http://$http" AFLUEM_MIGRATE=false)

ready() {
  for _ in $(seq 1 60); do
    if curl -fs -o /dev/null "http://$admin/readyz"; then
      return 0
    fi
    kill -0 "$pid" 2>/dev/null || return 1
    sleep 1
  done
  return 1
}

echo "upgrade-check: $("$old" version) migrates and serves"
env "${vars[@]}" "$old" migrate > "$logs/old-migrate.log" 2>&1 || fail "the previous release could not migrate an empty database"
env "${vars[@]}" "$old" serve > "$logs/old-serve.log" 2>&1 &
pid=$!
ready || fail "the previous release did not become ready on its own schema"

echo "upgrade-check: $("$new" version) migrates under it"
env "${vars[@]}" "$new" migrate > "$logs/new-migrate.log" 2>&1 || fail "the new release could not migrate the previous release's database"

sleep "${UPGRADE_CHECK_SETTLE:-15}"
curl -fsS -o /dev/null "http://$admin/readyz" || fail "the previous release stopped being ready on the new schema"
curl -fsS -o /dev/null "http://$http/v1/health" || fail "the previous release stopped answering /v1/health on the new schema"
if grep -q '"level":"ERROR"' "$logs/old-serve.log"; then
  fail "the previous release logged errors on the new schema"
fi
stop

echo "upgrade-check: the new release starts on the migrated database"
env "${vars[@]}" "$new" serve > "$logs/new-serve.log" 2>&1 &
pid=$!
ready || fail "the new release did not become ready on the migrated database"
curl -fsS -o /dev/null "http://$http/v1/health" || fail "the new release did not answer /v1/health"
stop
echo "upgrade-check: ok"
