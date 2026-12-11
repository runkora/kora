# shellcheck shell=bash
# cosign_retry runs cosign and retries it when the public Sigstore log rejects an upload.
# cosign retries each request twice within seconds, which a Rekor outage of a minute outlasts.
cosign_retry() {
  local delay
  for delay in 30 60 120; do
    cosign "$@" && return 0
    echo "::warning::cosign $1 failed; retrying in ${delay}s" >&2
    sleep "${delay}"
  done
  cosign "$@"
}

# cosign_signing_config writes a signing config that sends signatures to Rekor v2 with
# Sigstore's timestamp authority, and prints its path. Verifying them needs cosign 3 or later.
# The generated config also lists Rekor v1; it is removed so no signature goes there.
cosign_signing_config() {
  local generated config
  generated="$(mktemp)"
  config="$(mktemp)"
  cosign_retry signing-config create --with-default-rekor-v2 --out "${generated}" >&2
  jq '.rekorTlogUrls |= map(select(.majorApiVersion == 2))' "${generated}" > "${config}"
  jq -e '.rekorTlogUrls | length > 0' "${config}" > /dev/null
  echo "${config}"
}
