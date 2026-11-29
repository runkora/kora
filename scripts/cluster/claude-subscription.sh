#!/usr/bin/env bash
# =============================================================================
# claude-subscription.sh: let local Claude Code agents use your Claude
# subscription. LOCAL DEVELOPMENT ONLY.
#
# Usage:
#   make cluster-claude-subscription   # loads CLAUDE_CODE_OAUTH_TOKEN from .env
#
# Create the token with `claude setup-token` (a Pro, Max, Team or Enterprise
# plan) and put it in .env as CLAUDE_CODE_OAUTH_TOKEN.
#
# What it does:
#   1. Writes the token into Secret kora-claude-subscription in every tenant
#      namespace. The chart's agents.claudeSubscription (on in kora.local.yaml)
#      mounts it into agent pods.
#   2. Restarts the agent pods of a namespace whose Secret changed, since a pod
#      reads the token when it starts.
#   3. Applies deploy/local/claude-subscription.yaml: the catalog models
#      claude/opus, claude/sonnet and claude/haiku for the agent builder.
#
# Claude Code runs then reach Anthropic through the kora-claude-egress gateway,
# which relays their TLS without decrypting it, and bypass the inference
# gateway: no budgets, usage records, model policy or run summaries. Codex and
# OpenCode keep using the gateway.
# See docs/adr/2026-11-12-local-claude-subscription.md.
# =============================================================================
set -euo pipefail

GREEN="\033[32m"
YELLOW="\033[33m"
RED="\033[31m"
RESET="\033[0m"

step() { echo -e "\n${YELLOW}▶ $*${RESET}"; }
ok()   { echo -e "${GREEN}✓ $*${RESET}"; }
fail() { echo -e "${RED}✗ $*${RESET}"; exit 1; }

SECRET=kora-claude-subscription
TOKEN="${CLAUDE_CODE_OAUTH_TOKEN:-}"
TOKEN="${TOKEN//[[:space:]]/}"

[[ -n "${TOKEN}" ]] || fail "CLAUDE_CODE_OAUTH_TOKEN is not set; run 'claude setup-token' and add CLAUDE_CODE_OAUTH_TOKEN=<token> to .env"
case "${TOKEN}" in
  sk-ant-api*) fail "CLAUDE_CODE_OAUTH_TOKEN holds an API key, not a subscription token. Register an API key as an InferenceProvider instead: docs/guides/register-inference-provider.md" ;;
  sk-ant-oat*) ;;
  *) echo -e "${YELLOW}  CLAUDE_CODE_OAUTH_TOKEN does not look like a 'claude setup-token' token (sk-ant-oat...); using it anyway${RESET}" ;;
esac

NAMESPACES=$(kubectl get namespaces -l runkora.io/tenant -o jsonpath='{.items[*].metadata.name}')
[[ -n "${NAMESPACES}" ]] || fail "no tenant namespaces yet; run 'make up' first"

for NS in ${NAMESPACES}; do
  step "Writing Secret ${SECRET} in ${NS}"
  # The token goes through stdin, not argv, so it stays out of the process list.
  RESULT=$(printf '%s' "${TOKEN}" \
    | kubectl create secret generic "${SECRET}" -n "${NS}" --from-file=token=/dev/stdin --dry-run=client -o yaml \
    | kubectl apply -f -)
  echo "  ${RESULT}"
  if [[ "${RESULT}" != *unchanged* ]]; then
    echo "  Restarting agent pods so they read the token"
    kubectl delete pod -n "${NS}" -l runkora.io/managed-agent=true --wait=false >/dev/null
  fi
done

step "Registering the Claude models in the catalog"
# A placeholder provider with no key and the virtual models claude/opus,
# claude/sonnet and claude/haiku, so the agent builder has models to pick.
kubectl apply -f "$(dirname "$0")/../../deploy/local/claude-subscription.yaml"

ok "Claude Code agents use your Claude subscription through kora-claude-egress. They bypass the inference gateway: no budgets, usage records or model policy."
