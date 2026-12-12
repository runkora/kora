#!/usr/bin/env bash
# Prints the make check groups (backend, docs, frontend, uncached) that the change since the merge base with main needs,
# gotest=<packages> for the backend group, and vitest-changed=<base> when vitest can run only the tests the change reaches.
# A path outside the known groups, no merge base, or no changes selects every group.

set -euo pipefail
# Not git rev-parse: a hook in a linked worktree exports GIT_DIR, and git then takes the current directory as the top.
CDPATH='' cd -- "$(dirname "$0")/.."

all() {
  echo "check scope: all ($1)" >&2
  echo " backend docs frontend"
  exit 0
}

# The Go package folder of a changed backend file: the file's folder for Go code, else the nearest folder above it
# with Go files. testdata and embedded files belong to the package that reads them.
package_dir() {
  local d=${1%/*}
  case "$1" in
    */testdata/*) d=${1%%/testdata/*} ;;
    *.go) echo ".${d#backend}"; return ;;
  esac
  while [ "$d" != backend ] && ! compgen -G "$d/*.go" > /dev/null; do d=${d%/*}; done
  echo ".${d#backend}"
}

# Given both refs, merge-base picks the newer base. A stale origin/main cannot hide a reverted main change.
base=$(git merge-base HEAD origin/main main 2>/dev/null || git merge-base HEAD origin/main 2>/dev/null \
  || git merge-base HEAD main 2>/dev/null) || all "no merge base with main"

changed=$({
  git diff --name-only --no-renames "$base"
  git ls-files --others --exclude-standard
} | sort -u)
deleted=$(git diff --name-only --no-renames --diff-filter=D "$base")

[ -z "$changed" ] && all "no changed files"

backend="" docs="" frontend="" uncached="" every="" allvitest="" alltests="" packages=""
while IFS= read -r path; do
  case "$path" in
    # A backend test reads this guide. The go test cache ignores files outside backend/: uncached marks the tests to rerun.
    docs/guides/declarative-resources.md) backend=$path; uncached=$path ;;
    # docs-check compares the binary table with backend/cmd.
    backend/cmd/*) backend=$path; docs=$path ;;
    backend/* | rules/* | .golangci.yml) backend=$path ;;
    # hades-check compares this chart file with the Hades manifest.
    charts/kora/files/hades-product-name.json) backend=$path; frontend=$path; uncached=$path ;;
    # Backend tests read the CRDs and charts, render the chart and load the declarative examples.
    charts/* | deploy/*) backend=$path; uncached=$path ;;
    frontend/*) frontend=$path ;;
    # The check machinery: the Makefile, the tool pins and the scripts make check runs.
    Makefile | versions.hcl | .githooks/* | .gitignore | scripts/check-* | scripts/docs/*) every=$path ;;
    # docs-check reads every shell script for the make targets it names.
    docs/* | tools/diagrams/* | scripts/* | *.md) docs=$path ;;
    # Only the always-run checks (check-versions, secrets) read these.
    .github/* | .claude/* | config/* | infrastructure/* | tools/* | docker-bake*.hcl | docker-compose.yml \
      | Dockerfile.* | .dockerignore | .env.example | .gitleaks.toml | .gitleaksignore | .mcp.json | LICENSE) ;;
    *) every=$path ;;
  esac
  case "$path" in
    *.md) docs=$path ;;
  esac
  # The Go tests run for the packages that hold a changed file, not for the packages that import them.
  # go.mod, go.sum and the Dockerfiles that tests read sit at the module root: a change there runs every package's tests.
  case "$path" in
    backend/*/*) packages="$packages $(package_dir "$path")" ;;
    backend/*) alltests=$path ;;
  esac
  # Architecture tests parse production sources across feature packages.
  case "$path" in
    backend/internal/*_test.go) ;;
    backend/internal/*.go) packages="$packages ./tests/architecture" ;;
  esac
  # The bundle test parses the scope declarations in every backend source file.
  case "$path" in
    backend/*_test.go) ;;
    backend/cmd/*.go | backend/internal/*.go) packages="$packages ./internal/policyservice/bundle" ;;
  esac
  # vitest --changed finds the tests that import a changed module. Setup files, config, the lockfile and files
  # that tests read from disk (tokens.css, manifest.json) are outside that graph: a change to one runs every test.
  case "$path" in
    frontend/src/test-utils/* | frontend/src/packages/hades/src/test-setup.ts | frontend/*.config.*) allvitest=$path ;;
    frontend/*.md) ;;
    frontend/src/*.ts | frontend/src/*.tsx | frontend/eslint/*.mjs | frontend/scripts/*.ts) ;;
    frontend/*) allvitest=$path ;;
  esac
done <<< "$changed"

# vitest cannot map a deleted module to the tests that imported it.
deleted_frontend=$(grep '^frontend/' <<< "$deleted" || true)
[ -n "$deleted_frontend" ] && allvitest=$deleted_frontend

# A deleted file can break a link in any doc.
[ -n "$deleted" ] && docs=${deleted%%$'\n'*}

if [ -n "$every" ]; then
  echo "check scope: all ($every)" >&2
  backend=$every docs=$every frontend=$every allvitest=$every
fi

# A change to the module root, the check machinery or a file outside backend/ that tests read runs every package's tests.
if [ -n "$every$uncached$alltests" ]; then
  gotest="gotest=./..."
else
  gotest="gotest=$(tr ' ' '\n' <<< "$packages" | sort -u | paste -sd, - | sed 's/^,//')"
fi
[ -n "$backend" ] && echo "check scope: Go tests in ${gotest#gotest=}" >&2 || gotest=""

if [ -n "$frontend" ] && [ -z "$allvitest" ]; then
  echo "check scope: vitest runs the tests the change reaches (since ${base:0:12})" >&2
  vitest="vitest-changed=$base"
else
  vitest=""
fi

groups=""
for g in backend docs frontend uncached; do
  path=${!g}
  if [ -n "$path" ]; then
    echo "check scope: $g (e.g. $path)" >&2
    groups="$groups $g"
  else
    echo "check scope: skip $g (no changes)" >&2
  fi
done
echo "$groups $gotest $vitest"
