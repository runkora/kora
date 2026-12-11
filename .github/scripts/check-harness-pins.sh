#!/usr/bin/env bash
# Compare the harness pins in backend/Dockerfile.session-manager with upstream
# and keep one open issue listing the pins that are behind. Dependabot cannot
# read a Dockerfile ARG, so these pins have no other update signal. codex must
# equal the version codex-acp's latest release locks, since the adapter is
# generated against that CLI. Claude Code, pinned in the agent-clis package.json,
# must be 2.1.N for the claude-agent-sdk 0.3.N that the pinned claude-agent-acp
# locks, and Dependabot leaves it alone. Every lookup must return a value: a
# failed one stops the run, so an outage never closes the issue. With DRY_RUN=1
# the script prints the issue body.
set -euo pipefail

dockerfile=backend/Dockerfile.session-manager
agent_clis=backend/cmd/session-manager/agent-clis/package.json
title="Harness pins behind upstream"

# pin prints the default of the one ARG named $1.
pin() {
  local values
  values=$(sed -n "s/^ARG $1=//p" "$dockerfile")
  [ "$(printf '%s\n' "$values" | grep -c .)" = 1 ] || { echo "expected one ARG $1 in $dockerfile" >&2; exit 1; }
  printf '%s\n' "$values"
}
latest_tag() { gh release view --repo "$1" --json tagName --jq .tagName; }
# newer reports whether $2 is a higher version than $1.
newer() { [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n1)" = "$2" ]; }
need() { [ -n "$2" ] || { echo "no value for $1" >&2; exit 1; }; }

claude_acp_pin=$(pin CLAUDE_AGENT_ACP_VERSION)
codex_acp_pin=$(pin CODEX_ACP_VERSION)
codex_pin=$(pin CODEX_VERSION)
claude_acp_tag=$(latest_tag agentclientprotocol/claude-agent-acp)
codex_acp_tag=$(latest_tag agentclientprotocol/codex-acp)
codex_locked=$(gh api -H 'Accept: application/vnd.github.raw' \
  "repos/agentclientprotocol/codex-acp/contents/package-lock.json?ref=${codex_acp_tag}" |
  jq -er '.packages["node_modules/@openai/codex"].version')
claude_code_pin=$(jq -er '.dependencies["@anthropic-ai/claude-code"]' "$agent_clis")
claude_sdk_locked=$(gh api -H 'Accept: application/vnd.github.raw' \
  "repos/agentclientprotocol/claude-agent-acp/contents/package-lock.json?ref=v${claude_acp_pin}" |
  jq -er '.packages["node_modules/@anthropic-ai/claude-agent-sdk"].version')
case "$claude_sdk_locked" in
  0.3.*) claude_code_want="2.1.${claude_sdk_locked#0.3.}" ;;
  *) echo "unsupported claude-agent-sdk ${claude_sdk_locked}: update the 0.3.N to 2.1.N mapping" >&2; exit 1 ;;
esac
for v in claude_acp_tag codex_acp_tag codex_locked claude_sdk_locked; do
  need "$v" "${!v}"
done

rows=""
if newer "$claude_acp_pin" "${claude_acp_tag#v}"; then
  rows+="| claude-agent-acp | ${claude_acp_pin} | [${claude_acp_tag#v}](https://github.com/agentclientprotocol/claude-agent-acp/releases) |"$'\n'
fi
if newer "$codex_acp_pin" "${codex_acp_tag#v}"; then
  rows+="| codex-acp | ${codex_acp_pin} | [${codex_acp_tag#v}](https://github.com/agentclientprotocol/codex-acp/releases) |"$'\n'
fi
if [ "$claude_code_pin" != "$claude_code_want" ]; then
  rows+="| Claude Code | ${claude_code_pin} | [${claude_code_want}](https://github.com/agentclientprotocol/claude-agent-acp/blob/v${claude_acp_pin}/package-lock.json) |"$'\n'
fi
if [ "$codex_pin" != "$codex_locked" ]; then
  rows+="| codex | ${codex_pin} | [${codex_locked}](https://github.com/agentclientprotocol/codex-acp/blob/${codex_acp_tag}/package-lock.json) |"$'\n'
fi

# A plain list, not a search: the search index can lag an issue created moments ago.
existing=$(gh issue list --state open --author app/github-actions --limit 200 --json number,title \
  --jq ".[] | select(.title == \"${title}\") | .number" | head -n1)

if [ -z "$rows" ]; then
  echo "All harness pins match upstream."
  if [ -n "$existing" ] && [ "${DRY_RUN:-}" != 1 ]; then
    gh issue close "$existing" --comment "All harness pins match upstream."
  fi
  exit 0
fi

body="The harness pins in \`${dockerfile}\` and the Claude Code pin in \`${agent_clis}\` are behind upstream. Bump each ARG with its commit or digests, and Claude Code in the package.json and its lockfile. Move codex-acp with codex, and claude-agent-acp with Claude Code.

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
