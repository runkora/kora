#!/usr/bin/env bash
# Delete the refs/heads/main cache entries of a key prefix that are older than the entry a main run just saved.
# Entries on other refs, the saved entry and anything newer stay. DRY_RUN=1 lists the deletions without making them.
# Usage: .github/scripts/prune-main-caches.sh <prefix> <saved-key> [<prefix> <saved-key> ...]
set -euo pipefail

if [ $# -eq 0 ] || [ $(($# % 2)) -ne 0 ]; then
  echo "usage: $0 <prefix> <saved-key> [<prefix> <saved-key> ...]" >&2
  exit 2
fi

repo="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is unset}"
ref=refs/heads/main

while [ $# -gt 0 ]; do
  prefix=$1
  key=$2
  shift 2

  entries=$(gh cache list -R "${repo}" --ref "${ref}" --key "${prefix}" --limit 100 --json id,key,ref,createdAt)
  saved=$(jq -r --arg key "${key}" 'map(select(.key == $key)) | .[0].createdAt // empty' <<<"${entries}")
  # The list can lag a save. Without the saved entry there is no cut-off, and nothing is deleted.
  if [ -z "${saved}" ]; then
    echo "${key}: not listed yet, nothing pruned"
    continue
  fi

  # Fractional seconds vary in length and do not compare as strings; whole seconds do as numbers.
  jq -r --arg ref "${ref}" --arg key "${key}" --arg saved "${saved}" '
    def secs: sub("\\.[0-9]+Z$"; "Z") | fromdate;
    .[]
    | select(.ref == $ref and .key != $key and (.createdAt | secs) < ($saved | secs))
    | "\(.id) \(.key)"
  ' <<<"${entries}" | while read -r id old; do
    echo "delete ${id} ${old}"
    if [ -z "${DRY_RUN:-}" ]; then
      # A concurrent main run may have deleted it first. Any other failure, such as a missing permission, fails the job.
      if ! err=$(gh cache delete -R "${repo}" "${id}" 2>&1); then
        grep -q "Could not find a cache" <<<"${err}" || { echo "${err}" >&2; exit 1; }
        echo "${id}: already gone"
      fi
    fi
  done
done
