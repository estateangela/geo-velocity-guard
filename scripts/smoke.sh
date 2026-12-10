#!/usr/bin/env bash
# Post-deploy smoke test. Requires the target to run with DEMO_SIMULATE_IP=true.
# Usage: scripts/smoke.sh https://example.fly.dev [expected-version]
set -euo pipefail
BASE="${1:?base URL}"
EXPECT_VERSION="${2:-}"
USER_ID="smoke-$(date +%s)-$RANDOM"

fail() { echo "FAIL: $*" >&2; exit 1; }

# The new release may take a moment to receive traffic.
for i in $(seq 1 30); do
  curl -fsS "$BASE/healthz" >/dev/null 2>&1 && break
  [ "$i" = 30 ] && fail "healthz never became ready"
  sleep 2
done
curl -fsS "$BASE/readyz" >/dev/null || fail "readyz"

if [ -n "$EXPECT_VERSION" ]; then
  got=$(curl -fsS "$BASE/version" | sed -E 's/.*"version":"([^"]*)".*/\1/')
  [ "$got" = "$EXPECT_VERSION" ] || fail "version is $got, expected $EXPECT_VERSION"
fi

post() {
  curl -fsS -X POST "$BASE/v1/activities" -H 'Content-Type: application/json' \
    -d "{\"user_id\":\"$USER_ID\",\"kind\":\"LOGIN\",\"simulate_ip\":\"$1\"}"
}
post 168.95.1.1   | grep -q '"graylisted_now":false' || fail "1st activity"
post 202.12.27.33 | grep -q '"graylisted_now":false' || fail "2nd activity"
post 8.8.8.8      | grep -q '"graylisted_now":true'  || fail "3rd country should graylist"
curl -fsS "$BASE/v1/users/$USER_ID/status" | grep -q '"list":"GRAY"' || fail "status not GRAY"
curl -fsS "$BASE/metrics" | grep -q '^gvg_graylisted_total' || fail "metrics"
echo "smoke OK ($BASE, user $USER_ID)"
