#!/usr/bin/env bash
# Signs every file in the release asset directory given as $1 with keyless
# cosign, and writes each Sigstore bundle next to it as <file>.sigstore.json:
# the name `cosign verify-blob --bundle` takes and OpenSSF Scorecard looks for.
set -euo pipefail
# shellcheck source=.github/scripts/cosign-retry.sh
source "$(dirname "$0")/cosign-retry.sh"
signing_config="$(cosign_signing_config)"
cd "${1:?asset directory}"

for f in *; do
  cosign_retry sign-blob --yes --signing-config "${signing_config}" --bundle "${f}.sigstore.json" "${f}" > /dev/null
done
