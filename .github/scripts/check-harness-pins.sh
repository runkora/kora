#!/usr/bin/env bash
# Compare the harness pins in backend/Dockerfile.session-manager with upstream
# and keep one open issue listing the pins that are behind. Dependabot cannot
# read a Dockerfile ARG, so these pins have no other update signal. codex is
# compared with the version codex-acp's latest release locks, since the adapter
# is generated against that CLI. With DRY_RUN=1 the script prints the issue body.
set -euo pipefail

dockerfile=backend/Dockerfile.session-manager
title="Harness pins behind upstream"

pin() { sed -n "s/^ARG $1=//p" "$dockerfile"; }
latest_tag() { gh release view --repo "$1" --json tagName --jq '.tagName | ltrimstr("v")'; }
# newer reports whether $2 is a higher version than $1.
newer() { [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n1)" = "$2" ]; }

codex_acp_latest=$(latest_tag agentclientprotocol/codex-acp)
codex_latest=$(gh api "repos/agentclientprotocol/codex-acp/contents/package-lock.json?ref=v${codex_acp_latest}" \
  --jq '.content' | base64 -d | jq -r '.packages["node_modules/@openai/codex"].version')

rows=""
check() {
  local name=$1 pinned=$2 upstream=$3 url=$4
  if newer "$pinned" "$upstream"; then
    rows+="| ${name} | ${pinned} | [${upstream}](${url}) |"$'\n'
  fi
}
check claude-agent-acp "$(pin CLAUDE_AGENT_ACP_VERSION)" "$(latest_tag agentclientprotocol/claude-agent-acp)" \
  https://github.com/agentclientprotocol/claude-agent-acp/releases
check codex-acp "$(pin CODEX_ACP_VERSION)" "$codex_acp_latest" https://github.com/agentclientprotocol/codex-acp/releases
check codex "$(pin CODEX_VERSION)" "$codex_latest" "https://github.com/agentclientprotocol/codex-acp/blob/v${codex_acp_latest}/package-lock.json"

existing=$(gh issue list --state open --search "\"${title}\" in:title" --json number,title \
  --jq ".[] | select(.title == \"${title}\") | .number" | head -n1)

if [ -z "$rows" ]; then
  echo "All harness pins match upstream."
  if [ -n "$existing" ] && [ "${DRY_RUN:-}" != 1 ]; then
    gh issue close "$existing" --comment "All harness pins match upstream."
  fi
  exit 0
fi

body="The harness pins in \`${dockerfile}\` are behind upstream. Bump each ARG with its commit or digests, and move codex-acp and codex together.

| Component | Pinned | Upstream |
| --- | --- | --- |
${rows}"

if [ "${DRY_RUN:-}" = 1 ]; then
  printf '%s\n' "$body"
elif [ -n "$existing" ]; then
  gh issue edit "$existing" --body "$body"
else
  gh issue create --title "$title" --body "$body"
fi
