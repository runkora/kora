#!/usr/bin/env bash
# Runs a check unless it already passed on this machine with the same inputs, then records the pass.
# Usage: check-cache.sh <name> <key> <content pathspecs> <name-only pathspecs> -- <command...>
# The key holds inputs outside the tree (tool versions, refs). Markers live in ~/.cache/kora-check and are
# shared by every clone. CHECK_CACHE=off runs the command without reading or writing a marker.

set -euo pipefail -f
name=$1 key=$2 content=$3 names=$4
[ "${5:-}" = -- ] || { echo "usage: check-cache.sh <name> <key> <content> <names> -- <command...>" >&2; exit 2; }
shift 5
[ "${CHECK_CACHE:-}" = off ] && exec "$@"
CDPATH='' cd -- "$(dirname "$0")/.."

# Tracked and untracked files in the working tree; a tracked file deleted from the tree is left out.
files() {
  [ -n "$1" ] || return 0
  git -c core.quotePath=false ls-files -co --exclude-standard --deduplicate -- $1 | while IFS= read -r f; do if [ -f "$f" ]; then echo "$f"; fi; done
}

# The hash covers the key, the path and content of every content input, and the path of every name-only input.
inputs() {
  local list
  list=$(files "$content")
  {
    echo "$key"
    [ -z "$list" ] || paste <(echo "$list") <(echo "$list" | git hash-object --stdin-paths)
    files "$names"
  } | shasum | cut -c1-40
}

hash=$(inputs)
marker=${XDG_CACHE_HOME:-$HOME/.cache}/kora-check/$name/$hash
if [ -f "$marker" ]; then
  echo "✓ $name: inputs unchanged since it passed (${hash:0:12})"
  exit 0
fi
"$@"
# Inputs that differ after the check from before it leave no marker. The rename makes a marker appear whole.
if [ "$(inputs)" = "$hash" ]; then
  mkdir -p "$(dirname "$marker")"
  tmp=$(mktemp "$marker.XXXXXX") && mv -f "$tmp" "$marker"
fi
