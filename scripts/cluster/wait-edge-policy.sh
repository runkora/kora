#!/usr/bin/env bash
# OPA serves its active policy on pod loopback. Check each running gateway
# directly before the first authenticated calls to the tenant.
# Usage: wait-edge-policy.sh <tenant id> [timeout seconds]
set -euo pipefail

TENANT="${1:?usage: wait-edge-policy.sh <tenant id> [timeout seconds]}"
TIMEOUT="${2:-120}"
NS=kora-system
WHY=""

has_tenant() (
  local log pid port
  log=$(mktemp) || return 1
  kubectl -n "$NS" port-forward "$1" --address=127.0.0.1 :8181 >"$log" 2>&1 &
  pid=$!
  trap 'kill "$pid" 2>/dev/null || true; rm -f "$log"' EXIT
  for _ in {1..50}; do
    port=$(sed -n 's/^Forwarding from 127.0.0.1:\([0-9]*\) .*/\1/p' "$log")
    if [[ -n "$port" ]]; then
      curl --noproxy '*' -fsS -m 5 "http://127.0.0.1:$port/v1/data/tenants/$TENANT/grants" \
        | jq -e '.result != null and .result.denied != true' >/dev/null
      return $?
    fi
    kill -0 "$pid" 2>/dev/null || return 1
    sleep 0.1
  done
  return 1
)

ready() {
  local pods pod
  pods=$(kubectl -n "$NS" get pods -l app=kora-opa-gateway --field-selector=status.phase=Running -o name)
  [[ -n "$pods" ]] || { WHY="no running kora-opa-gateway pod"; return 1; }
  for pod in $pods; do
    has_tenant "$pod" || { WHY="$pod has no active policy for $TENANT"; return 1; }
  done
}

deadline=$((SECONDS + TIMEOUT))
until ready 2>/dev/null; do
  if (( SECONDS >= deadline )); then
    echo "✗ The edge OPA gateway has not loaded tenant ${TENANT}'s policy after ${TIMEOUT}s: ${WHY}."
    echo "  Authenticated calls get 403 until it does. Check: kubectl -n ${NS} logs deploy/kora-opa-gateway -c opa | grep -i bundle"
    exit 1
  fi
  sleep 2
done
echo "  The edge OPA gateway enforces tenant ${TENANT}'s policy"
