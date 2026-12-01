#!/usr/bin/env bash
#
# Issue #8 end-to-end tests against `make local-run`.
#
# Each scenario is independent:
#   1. clean   -> delete today's Redis key
#   2. request -> one curl call with the scenario headers
#   3. wait    -> the collector flushes to Redis every 5s
#   4. verify  -> HTTP status, PFCOUNT, and which IP was counted
#
# Usage:
#   ./scripts/trust_test.sh A   # app started with TRUSTED_PROXIES= (empty)
#   ./scripts/trust_test.sh B   # app started with TRUSTED_PROXIES=127.0.0.1
#
# Local development only: it deletes today's "client requests<date>" key.

set -uo pipefail

URL="http://127.0.0.1:8081"
KEY="client requests$(date +%F)"
FLUSH_WAIT="${FLUSH_WAIT:-6}"
failures=0

redis() { docker exec redis-local redis-cli "$@"; }

# scenario NAME WANT_STATUS WANT_IP [curl args...]
# WANT_IP is the IP that must be counted, or "none" when nothing must be stored.
scenario() {
  local name="$1" want_status="$2" want_ip="$3"
  shift 3

  redis DEL "$KEY" >/dev/null                                  # 1. clean

  local status
  status=$(curl -s -o /dev/null -w '%{http_code}' "$@" "$URL")  # 2. request

  sleep "$FLUSH_WAIT"                                          # 3. wait

  local count want_count=1 counted=yes                         # 4. verify
  count=$(redis PFCOUNT "$KEY")
  if [ "$want_ip" = none ]; then
    want_count=0
  elif [ "$(redis PFADD "$KEY" "$want_ip")" != 0 ]; then
    counted=no # PFADD returns 0 only if the IP was already in the set
  fi

  if [ "$status" = "$want_status" ] && [ "$count" = "$want_count" ] && [ "$counted" = yes ]; then
    printf 'ok    %-34s status=%s count=%s ip=%s\n' "$name" "$status" "$count" "$want_ip"
  else
    printf 'FAIL  %-34s status=%s/%s count=%s/%s %s counted=%s\n' \
      "$name" "$status" "$want_status" "$count" "$want_count" "$want_ip" "$counted"
    failures=$((failures + 1))
  fi
}

case "${1:-}" in
  A)
    scenario "spoofed XFF ignored"            200 127.0.0.1    -H 'X-Forwarded-For: 1.2.3.4'
    scenario "spoofed X-Real-IP ignored"      200 127.0.0.1    -H 'X-Real-IP: 1.2.3.4'
    ;;
  B)
    scenario "proxy forwards client"          200 198.51.100.9 -H 'X-Forwarded-For: 198.51.100.9'
    scenario "client-prepended value skipped" 200 198.51.100.9 -H 'X-Forwarded-For: 1.2.3.4, 198.51.100.9'
    scenario "two XFF lines, proxy wins"      200 198.51.100.9 -H 'X-Forwarded-For: 6.6.6.6' -H 'X-Forwarded-For: 198.51.100.9'
    scenario "X-Real-IP ignored with XFF"     200 127.0.0.1    -H 'X-Forwarded-For: 127.0.0.1' -H 'X-Real-IP: 6.6.6.6'
    scenario "X-Real-IP used without XFF"     200 198.51.100.9 -H 'X-Real-IP: 198.51.100.9'
    scenario "malformed XFF rejected"         400 none         -H 'X-Forwarded-For: not-an-ip'
    ;;
  *)
    echo "usage: $0 A|B" >&2
    exit 2
    ;;
esac

[ "$failures" -eq 0 ]
