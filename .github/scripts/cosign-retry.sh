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
