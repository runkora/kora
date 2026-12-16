#!/usr/bin/env bash
# Generate the advisory Bedrock context snapshot for review. No credentials
# or tenant catalog are needed. A local file allows a reproducible offline run.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if [ "$#" -eq 0 ]; then
  curl --fail --silent --show-error --max-time 30 https://models.dev/api.json > "$tmp/models.json"
else
  : "${AS_OF:?Set AS_OF to the date of the local snapshot (YYYY-MM-DD)}"
  cp "$1" "$tmp/models.json"
fi
jq -eS --arg asOf "${AS_OF:-$(date -u +%F)}" '
  .["amazon-bedrock"].models
  | with_entries(select(.value.id == .key)
    | .value = .value.limit.context
    | select(.value | type == "number" and . > 0 and . <= 2147483647 and . == floor))
  | if length == 0 then error("no Bedrock context lengths") else {as_of:$asOf,context:.} end
' "$tmp/models.json" > "$tmp/context.json"
cp "$tmp/context.json" backend/internal/inferencegw/modeldata/bedrock-context.json
