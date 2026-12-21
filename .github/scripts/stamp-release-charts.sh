#!/usr/bin/env bash
# Stamp both charts to the release version and pin every kora chart image to a
# digest. Resolves digests on a working copy and fails on any empty result, so a
# partial or empty pin never reaches the packaged chart. Writes images.txt: the
# chart's images plus every image docker-bake.hcl publishes, so a new bake
# target is listed and signed without touching this script.
#
# Env: TAG, VERSION, REGISTRY, IMAGE_NAMESPACE.
set -euo pipefail

: "${TAG:?}" "${VERSION:?}" "${REGISTRY:?}" "${IMAGE_NAMESPACE:?}"

.github/scripts/build-chart-deps.sh

for chart in kora kora-crds; do
  yq -i ".version = \"${VERSION}\" | .appVersion = \"${TAG}\"" "charts/${chart}/Chart.yaml"
done

work=$(mktemp)
cp charts/kora/values.yaml "${work}"
: > images.txt

components=$(yq -o=json '.' "${work}" \
  | jq -r 'paths(objects | select((.image.repository? // "") != "")) | join(".")')

digest_of() {
  local digest
  digest=$(docker buildx imagetools inspect "$1" --format '{{println .Manifest.Digest}}' | head -1)
  [ -n "${digest}" ] || { echo "::error::no digest resolved for $1" >&2; exit 1; }
  echo "${digest}"
}

for key in ${components}; do
  registry=$(yq -r ".${key}.image.registry // \"\"" "${work}")
  repo=$(yq -r ".${key}.image.repository" "${work}")
  reg="${registry:-${REGISTRY}/${IMAGE_NAMESPACE}}"
  digest=$(yq -r ".${key}.image.digest // \"\"" "${work}")
  tag=$(yq -r ".${key}.image.tag // \"\"" "${work}")
  if [ -z "${digest}" ]; then
    digest=$(digest_of "${reg}/${repo}:${tag:-${TAG}}")
    yq -i ".${key}.image.digest = \"${digest}\"" "${work}"
  elif [ -n "${tag}" ] && [ "${digest}" != "$(digest_of "${reg}/${repo}:${tag}")" ]; then
    echo "::error::${key}.image.digest does not match ${repo}:${tag}" >&2
    exit 1
  fi
  echo "${reg}/${repo}@${digest}" >> images.txt
done

# kora-agents runs the session-manager image in tenant namespaces, so the chart
# references it through agents.config rather than a component image block.
digest=$(digest_of "${REGISTRY}/${IMAGE_NAMESPACE}/kora-session-manager:${TAG}")
yq -i ".agents.config.sessionManagerDigest = \"${digest}\"" "${work}"

published=$(IMAGE_TAG="${TAG}" docker buildx bake --print -f docker-bake.hcl \
  | jq -r '.target[].tags[]' | sort -u)
for ref in ${published}; do
  digest=$(digest_of "${ref}")
  echo "${ref%:*}@${digest}" >> images.txt
done

sort -u images.txt -o images.txt
[ -s images.txt ] || { echo "::error::no chart images resolved from values.yaml" >&2; exit 1; }
mv "${work}" charts/kora/values.yaml

# The committed READMEs carry the placeholder 0.0.0 badges and undigested
# values. Regenerate them last so the packaged charts (and Artifact Hub) show
# the release version and the pinned digests the chart actually ships.
helm_docs_version=$(sed -n 's/^HELM_DOCS_VERSION := //p' Makefile)
go run "github.com/norwoodj/helm-docs/cmd/helm-docs@${helm_docs_version}" --chart-search-root=charts
