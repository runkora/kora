#!/usr/bin/env bash
# Waits until every kora-opa-gateway pod enforces the gateway bundle that
# policy-service serves now, and that bundle holds the tenant. Until then the
# edge refuses the tenant's first calls with 403.
#
# Both checks run on pod loopback through the istio-proxy container: the OPA
# API listens on 127.0.0.1:8181, and policy-service serves the gateway bundle
# without authentication. Local runs one policy-service replica, so its ETag is
# the revision every gateway pod should load.
#
# Usage: wait-edge-policy.sh <tenant id> [timeout seconds]
set -euo pipefail

TENANT="${1:?usage: wait-edge-policy.sh <tenant id> [timeout seconds]}"
TIMEOUT="${2:-120}"
NS=kora-system
WHY=""

loopback() { kubectl -n "${NS}" exec "$1" -c istio-proxy -- curl -s -m 5 "${@:2}"; }

# Evicted pods stay listed and cannot be exec'd into, so only Running pods count.
running() { kubectl -n "${NS}" get pods -l "app=$1" --field-selector=status.phase=Running -o name; }

ready() {
  local svc want pods pod
  svc="$(running kora-policy-service | head -1)" && [[ -n "${svc}" ]] || { WHY="no running policy-service pod"; return 1; }
  want="$(loopback "${svc}" -o /dev/null -D - localhost:8083/api/v1/policy/bundles/gateway \
    | tr -d '\r' | awk -F'"' 'tolower($1) == "etag: " {print $2}')"
  [[ -n "${want}" ]] || { WHY="policy-service served no gateway bundle"; return 1; }
  pods="$(running kora-opa-gateway)" && [[ -n "${pods}" ]] || { WHY="no running kora-opa-gateway pod"; return 1; }
  for pod in ${pods}; do
    [[ "$(loopback "${pod}" localhost:8181/v1/data/system/bundles/gateway/manifest/revision | jq -r '.result // empty')" == "${want}" ]] \
      || { WHY="${pod} has not loaded ${want}"; return 1; }
    [[ "$(loopback "${pod}" "localhost:8181/v1/data/tenants/${TENANT}" | jq -r '.result != null')" == "true" ]] \
      || { WHY="${want} does not hold tenant ${TENANT}"; return 1; }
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
