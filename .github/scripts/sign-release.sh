#!/usr/bin/env bash
# Chart digests come from the helm push logs in push-<chart>.txt; image refs
# from images.txt. Env: REGISTRY, IMAGE_NAMESPACE.
# Signing is keyless: cosign uses the job's GitHub OIDC token as the identity.
set -euo pipefail
: "${REGISTRY:?}" "${IMAGE_NAMESPACE:?}"
# shellcheck source=.github/scripts/cosign-retry.sh
source "$(dirname "$0")/cosign-retry.sh"
signing_config="$(cosign_signing_config)"

for chart in kora-crds kora; do
  digest=$(grep -oE 'sha256:[0-9a-f]{64}' "push-${chart}.txt" | head -1)
  [ -n "${digest}" ] || { echo "::error::no chart digest in push-${chart}.txt" >&2; exit 1; }
  cosign_retry sign --yes --signing-config "${signing_config}" "${REGISTRY}/${IMAGE_NAMESPACE}/charts/${chart}@${digest}"
done

# images.txt also lists the third-party images the chart pins, such as OPA. The
# release can sign only the images it publishes under its own namespace.
grep "^${REGISTRY}/${IMAGE_NAMESPACE}/" images.txt | while read -r ref; do
  cosign_retry sign --yes --signing-config "${signing_config}" "${ref}"
done
