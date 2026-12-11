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
# It runs inside $(...), where set -e does not apply, so each step returns non-zero itself.
cosign_signing_config() {
  local generated config
  generated="$(mktemp)" || return 1
  config="$(mktemp)" || return 1
  cosign_retry signing-config create --with-default-rekor-v2 --out "${generated}" >&2 || return 1
  jq '.rekorTlogUrls |= map(select(.majorApiVersion == 2))' "${generated}" > "${config}" || return 1
  if ! jq -e '.rekorTlogUrls | length > 0' "${config}" > /dev/null; then
    echo "::error::the signing config has no Rekor v2 log" >&2
    return 1
  fi
  echo "${config}"
}
