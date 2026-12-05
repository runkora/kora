#!/usr/bin/env bash
# Prints the make check groups (backend, go, docs, frontend) that the change since the merge base with main needs.
# A path outside the known groups, no merge base, or no changes selects every group.

set -euo pipefail
cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"

all() {
  echo "check scope: all ($1)" >&2
  echo "backend go docs frontend"
  exit 0
}

# With both refs, merge-base picks the newer base, so a stale origin/main cannot hide a reverted main change.
base=$(git merge-base HEAD origin/main main 2>/dev/null || git merge-base HEAD origin/main 2>/dev/null \
  || git merge-base HEAD main 2>/dev/null) || all "no merge base with main"

changed=$({
  git diff --name-only --no-renames "$base"
  git ls-files --others --exclude-standard
} | sort -u)
deleted=$(git diff --name-only --no-renames --diff-filter=D "$base")

[ -z "$changed" ] && all "no changed files"

backend="" go="" docs="" frontend=""
while IFS= read -r path; do
  case "$path" in
    # A backend test reads this guide.
    docs/guides/declarative-resources.md) backend=$path ;;
    # docs-check compares the binary table with backend/cmd.
    backend/cmd/*) backend=$path; docs=$path ;;
    backend/* | rules/* | .golangci.yml) backend=$path ;;
    # hades-check compares this chart file with the Hades manifest.
    charts/kora/files/hades-product-name.json) backend=$path; frontend=$path ;;
    # Backend tests read the CRDs and charts, render the chart and load the declarative examples.
    charts/* | deploy/*) backend=$path ;;
    frontend/*) frontend=$path ;;
    # The check machinery: the Makefile, the tool pins and the scripts make check runs.
    Makefile | versions.hcl | .githooks/* | .gitignore | scripts/check-* | scripts/docs/*) all "$path" ;;
    # docs-check reads every shell script for the make targets it names.
    docs/* | tools/diagrams/* | scripts/* | *.md) docs=$path ;;
    # Only the always-run checks (check-versions, secrets) read these.
    .github/* | .claude/* | config/* | infrastructure/* | tools/* | docker-bake*.hcl | docker-compose.yml \
      | Dockerfile.* | .dockerignore | .env.example | .gitleaks.toml | .mcp.json | LICENSE) ;;
    *) all "$path" ;;
  esac
  case "$path" in
    *.md) docs=$path ;;
  esac
  case "$path" in
    *.go | */go.mod | */go.sum) go=$path ;;
  esac
done <<< "$changed"

# A deleted file can break a link in any doc.
[ -n "$deleted" ] && docs=$(echo "$deleted" | head -1)

groups=""
for g in backend go docs frontend; do
  path=${!g}
  if [ -n "$path" ]; then
    echo "check scope: $g (e.g. $path)" >&2
    groups="$groups $g"
  else
    echo "check scope: skip $g (no changes)" >&2
  fi
done
echo "$groups"
