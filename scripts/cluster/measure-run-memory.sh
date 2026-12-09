#!/usr/bin/env bash
# Measures the session-manager working-set growth a run causes, per harness, on
# the local cluster. Each harness's result sets its key of
# agents.scheduling.startingRunAllowance (docs/adr/2026-11-09-demand-driven-agent-scaling.md).
#
# For each framework it creates a throwaway agent, starts RUNS one-turn runs one
# after another, and reads the working set (memory.current minus inactive_file)
# of the run's pod before the run, every second until its turn ends, and
# SETTLE_SECS after. Runs stay idle with their process alive, so a run that lands
# on a pod already holding one measures a further run (before_mi above idle).
# The agents and runs are deleted at the end.
#
# Usage: scripts/cluster/measure-run-memory.sh [framework=model ...]
#   default: claude-code=anthropic/claude-haiku-4-5 codex=openai/gpt-5-5 opencode=anthropic/claude-haiku-4-5
# Needs make auth (/tmp/kora_credentials.json). KORA_KUBE_CONTEXT defaults to k3d-kora-local.
set -euo pipefail

API=${KORA_API:-https://api.${KORA_LOCAL_DOMAIN:-local.runkora.io}}
NS=${TENANT_NAMESPACE:-kora-tenant-example}
CONTEXT=${KORA_KUBE_CONTEXT:-k3d-kora-local}
RUNS=${RUNS:-3}
SETTLE_SECS=${SETTLE_SECS:-20}
TURN_TIMEOUT_SECS=${TURN_TIMEOUT_SECS:-240}
PROMPT='Reply with the single word ok. Do not use any tools.'
[[ $# -gt 0 ]] || set -- claude-code=anthropic/claude-haiku-4-5 codex=openai/gpt-5-5 opencode=anthropic/claude-haiku-4-5

api() {
  local method=$1 path=$2
  shift 2
  curl -sfk -X "$method" -H "Authorization: Bearer $(jq -r .access_token /tmp/kora_credentials.json)" \
    -H 'Content-Type: application/json' "$API$path" "$@"
}

# working_set prints a pod's working set in bytes, as the kubelet measures it.
working_set() {
  kubectl --context "$CONTEXT" -n "$NS" exec "$1" -c session-manager -- sh -c \
    'echo $(( $(cat /sys/fs/cgroup/memory.current) - $(awk "/^inactive_file /{print \$2}" /sys/fs/cgroup/memory.stat) ))'
}

mi() { echo $(( $1 / 1048576 )); }

agents=()
runs=()
cleanup() {
  for run in ${runs[@]+"${runs[@]}"}; do api DELETE "/api/v1/runs/$run" >/dev/null || true; done
  for agent in ${agents[@]+"${agents[@]}"}; do api DELETE "/api/v1/agent-types/$agent" >/dev/null || true; done
}
trap cleanup EXIT

echo "framework,model,run,pod,before_mi,peak_mi,settled_mi,peak_growth_mi,settled_growth_mi"
for spec in "$@"; do
  framework=${spec%%=*} model=${spec#*=}
  # A fresh slug each time: a deleted agent's cleanup can still be removing resources under its old name.
  slug="mem-${framework}-$(date +%s)"
  provider=${model%%/*} name=${model#*/}
  agent=$(api POST /api/v1/agent-types -d "$(jq -n --arg slug "$slug" --arg fw "$framework" --arg model "$model" \
    --arg scope "inference:${provider}:${name}:use" \
    '{name: $slug, slug: $slug, framework: $fw, model_id: $model, system_prompt: "Answer in one word.",
      identity_mode: "autonomous", grant_scopes: ["inference:invoke", $scope], connectivity: {mode: "none"}}')" | jq -r .id)
  agents+=("$agent")
  # The scaler binds the agent's first pool pod once the agent is active.
  kubectl --context "$CONTEXT" -n "$NS" wait --for=create pod -l "app=$slug" --timeout=180s >/dev/null
  kubectl --context "$CONTEXT" -n "$NS" wait --for=condition=Ready pod -l "app=$slug" --timeout=300s >/dev/null

  for i in $(seq 1 "$RUNS"); do
    # before holds "pod working-set" for each of the agent's pods.
    before=""
    for pod in $(kubectl --context "$CONTEXT" -n "$NS" get pods -l "app=$slug" -o name 2>/dev/null || true); do
      before+="${pod#pod/} $(working_set "${pod#pod/}")"$'\n'
    done
    run=$(api POST /api/v1/runs -d "$(jq -n --arg a "$agent" --arg m "$PROMPT" '{agent_type_id: $a, initial_message: $m}')" | jq -r .id)
    runs+=("$run")
    peak=0 pod="" state=""
    for _ in $(seq 1 "$TURN_TIMEOUT_SECS"); do
      read -r state pod < <(api GET "/api/v1/runs/$run" | jq -r '"\(.state) \(.pod_name)"')
      if [[ -n $pod ]]; then
        ws=$(working_set "$pod")
        (( ws > peak )) && peak=$ws
      fi
      [[ $state =~ ^(idle|completed|failed|budget_exhausted|terminated)$ ]] && break
      sleep 1
    done
    if [[ $state != idle ]]; then
      echo "run $run of $framework ended $state; is $model configured?" >&2
      exit 1
    fi
    sleep "$SETTLE_SECS"
    settled=$(working_set "$pod")
    (( settled > peak )) && peak=$settled
    base=$(awk -v p="$pod" '$1 == p {print $2}' <<<"$before")
    if [[ -z $base ]]; then
      echo "no baseline for $pod" >&2
      exit 1
    fi
    echo "$framework,$model,$i,$pod,$(mi "$base"),$(mi "$peak"),$(mi "$settled"),$(mi $((peak - base))),$(mi $((settled - base)))"
  done
done
