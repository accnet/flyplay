#!/bin/sh
# Builds the image with Docker Compose, starts it on a throwaway project and
# checks that it is healthy, hardened and keeps data across a restart.
#   sh scripts/docker-smoke.sh            build and check
#   NO_BUILD=1 sh scripts/docker-smoke.sh check an image that is already built
# Uses its own project name and volume and removes both at the end; a running
# FlyPlay on the default ports must be stopped first.
set -eu
cd "$(dirname "$0")/.."
P=flyplay-smoke
dc() { docker compose -p "$P" "$@"; }
cleanup() { dc down -v >/dev/null 2>&1 || true; }
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; dc logs 2>&1 | tail -30 >&2; exit 1; }

cleanup
if [ "${NO_BUILD:-}" = 1 ]; then dc up -d --no-build; else dc up -d --build; fi
cid=$(dc ps -q flyplay)

wait_healthy() {
  i=0
  while [ "$(docker inspect -f '{{.State.Health.Status}}' "$cid")" != healthy ]; do
    i=$((i + 1)); [ "$i" -le 60 ] || fail "container did not become healthy"
    sleep 1
  done
}
wait_healthy
echo "ok   container is healthy"

for port in 8484 8485; do
  curl -fsS --noproxy '*' "http://127.0.0.1:$port/healthz" | grep -q '"status":"ok"' || fail "healthz on $port"
done
echo "ok   launcher (8484) and game origin (8485) answer"

[ "$(docker inspect -f '{{.Config.User}}' "$cid")" = "65532:65532" ] || fail "container must not run as root"
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$cid")" = true ] || fail "root filesystem must be read-only"
echo "ok   non-root user, read-only root filesystem"

code=$(curl -s --noproxy '*' -o /dev/null -w '%{http_code} %{redirect_url}' http://127.0.0.1:8484/)
[ "$code" = "303 http://127.0.0.1:8484/setup" ] || fail "first run should redirect to /setup, got: $code"
dc logs 2>&1 | grep -q "Setup code" || fail "setup code not printed in the logs"
echo "ok   first run asks for setup; setup code is in the logs"

docker exec "$cid" /flyplay -healthcheck || fail "built-in health check"
dc restart >/dev/null 2>&1
wait_healthy
dc logs 2>&1 | grep -c "applied migration" | grep -qx 2 || fail "migrations must run once, not again after a restart"
echo "ok   restart keeps the data volume (no migration re-run)"
echo "DOCKER SMOKE TEST PASSED"
