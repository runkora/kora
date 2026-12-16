#!/usr/bin/env bash
# Run isolated, synthetic CLI turns against the local cluster.
set -euo pipefail
: "${CLIENT:?Use claude, codex or opencode}"
: "${CA_FILE:?Set CA_FILE to the local ingress certificate}"
(( $# > 0 )) || exit 2
if [[ "$CLIENT" == opencode ]]; then command -v "${OPENCODE_BIN:-opencode}" >/dev/null; else command -v "$CLIENT" >/dev/null; fi
SSL_CERT_FILE="$(realpath "$CA_FILE")"
export SSL_CERT_FILE
export NODE_EXTRA_CA_CERTS="$SSL_CERT_FILE" CODEX_CA_CERTIFICATE="$SSL_CERT_FILE"
failed=0
d=$(mktemp -d /tmp/ig-cli.XXXXXXXX)
trap 'rm -rf -- "$d"' EXIT
cd "$d"
export HOME="$d" XDG_CONFIG_HOME=$d/config XDG_DATA_HOME=$d/data XDG_CACHE_HOME=$d/cache CLAUDE_CONFIG_DIR=$d/claude CODEX_HOME=$d/codex
mkdir -p "$CODEX_HOME" "$CLAUDE_CONFIG_DIR"

token=$(jq -er .access_token /tmp/kora_credentials.json)
url=https://api.local.runkora.io
if [[ "$CLIENT" == codex && "${CODEX_LOOPBACK_PORT:-}" =~ ^[0-9]{1,5}$ ]]; then
    url="http://127.0.0.1:$CODEX_LOOPBACK_PORT"
    echo "codex using local HTTP relay"
fi
prompt="Reply with exactly GATEWAY_OK. No tools, no commands."
cat >"$CODEX_HOME/config.toml" <<CONFIG
model_provider="localgw"
sandbox_mode="read-only"
approval_policy="never"
check_for_update_on_startup=false
web_search="disabled"
[analytics]
enabled=false
[model_providers.localgw]
name="Local"
base_url="$url/v1"
env_key="KORA_INFERENCE_KEY"
wire_api="responses"
request_max_retries=0
stream_max_retries=0
CONFIG
for model in "$@"; do
    echo "testing $model"
    case "$CLIENT" in
        codex) KORA_INFERENCE_KEY=$token timeout -k 3 50 codex exec --ephemeral --skip-git-repo-check --disable shell_tool -m "$model" "$prompt" >client.log 2>&1 || failed=1 ;;
        claude) ANTHROPIC_AUTH_TOKEN=$token ANTHROPIC_BASE_URL=$url CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1 timeout 65 claude -p --no-session-persistence --tools "" --model "$model" "$prompt" >client.log 2>&1 || failed=1 ;;
        opencode) OPENCODE_DISABLE_MODELS_FETCH=true OPENCODE_DISABLE_AUTOUPDATE=true OPENCODE_CONFIG_CONTENT=$(jq -nc --arg m "$model" --arg u "$url/v1" '{enabled_providers:["localgw"],model:("localgw/"+$m),small_model:("localgw/"+$m),share:"disabled",autoupdate:false,permission:{"*":"deny"},provider:{localgw:{name:"localgw",npm:"@ai-sdk/openai-compatible",options:{baseURL:$u,apiKey:"{env:KORA_INFERENCE_KEY}"},models:{($m):{}}}}}') KORA_INFERENCE_KEY=$token timeout 65 "${OPENCODE_BIN:-opencode}" run "$prompt" >client.log 2>&1 || failed=1 ;;
        *) exit 2 ;;
    esac
    if grep -Eq '^[[:space:]]*GATEWAY_OK[[:space:]]*$' client.log; then
        echo "$CLIENT marker received"
    else
        echo "$CLIENT marker missing"
        failed=1
    fi
done
exit "$failed"
