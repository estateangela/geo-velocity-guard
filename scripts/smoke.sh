#!/usr/bin/env bash
# Post-deploy smoke test. Requires the target to run with DEMO_SIMULATE_IP=true.
# Usage: scripts/smoke.sh https://example.onrender.com [expected-version]
#
# Free hosting tiers sleep when idle and deploys finish asynchronously, so the
# script first waits for the service to wake up and, if a version is given,
# for that version to be the one serving traffic.
set -euo pipefail
BASE="${1:?base URL}"
EXPECT_VERSION="${2:-}"
TIMEOUT="${SMOKE_TIMEOUT:-600}" # seconds
USER_ID="smoke-$(date +%s)-$RANDOM"

fail() { echo "FAIL: $*" >&2; exit 1; }
deadline=$(( $(date +%s) + TIMEOUT ))
wait_for() { # wait_for <description> <command...>
  local what="$1"; shift
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -ge "$deadline" ] && fail "timed out after ${TIMEOUT}s waiting for $what"
    sleep 5
  done
}

version() { curl -fsS --max-time 30 "$BASE/version" | sed -E 's/.*"version":"([^"]*)".*/\1/'; }

wait_for "healthz" curl -fsS --max-time 30 "$BASE/healthz"
if [ -n "$EXPECT_VERSION" ]; then
  wait_for "version $EXPECT_VERSION" bash -c "[ \"\$(curl -fsS --max-time 30 '$BASE/version' | sed -E 's/.*\"version\":\"([^\"]*)\".*/\1/')\" = '$EXPECT_VERSION' ]"
fi
wait_for "readyz" curl -fsS --max-time 30 "$BASE/readyz"
echo "serving version $(version)"

post() {
  curl -fsS --max-time 30 -X POST "$BASE/v1/activities" -H 'Content-Type: application/json' \
    -d "{\"user_id\":\"$USER_ID\",\"kind\":\"LOGIN\",\"simulate_ip\":\"$1\"}"
}
post 168.95.1.1   | grep -q '"graylisted_now":false' || fail "1st activity"
post 202.12.27.33 | grep -q '"graylisted_now":false' || fail "2nd activity"
post 8.8.8.8      | grep -q '"graylisted_now":true'  || fail "3rd country should graylist"
curl -fsS "$BASE/v1/users/$USER_ID/status" | grep -q '"list":"GRAY"' || fail "status not GRAY"
curl -fsS "$BASE/metrics" | grep -q '^gvg_graylisted_total' || fail "metrics"
curl -fsS "$BASE/" | grep -q '<title>geo-velocity-guard</title>' || fail "demo page"
curl -fsS "$BASE/v1/whoami" | grep -q '"simulate_ip":true' || fail "whoami"
echo "smoke OK ($BASE, user $USER_ID)"
