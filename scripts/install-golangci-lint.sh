#!/usr/bin/env bash
# =============================================================================
# install-golangci-lint.sh: install a pinned golangci-lint release, verified.
#
# Usage: scripts/install-golangci-lint.sh <version, e.g. v2.14.0> <bin dir>
#
# The upstream install.sh picks the checksum line with an unanchored grep. Each
# release publishes "<archive>.sbom.json" beside "<archive>", so the grep
# matches both lines and the verification fails. This script matches the
# archive name exactly and still refuses any archive whose checksum differs.
# =============================================================================
set -euo pipefail

version="${1:?usage: $0 <version> <bin dir>}"
bin_dir="${2:?usage: $0 <version> <bin dir>}"
ver="${version#v}"
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
name="golangci-lint-${ver}-${os}-${arch}"
base="https://github.com/golangci/golangci-lint/releases/download/${version}"

work="$(mktemp -d)"
trap 'rm -rf -- "${work:?}"' EXIT

curl -sSfL --retry 3 -o "${work}/${name}.tar.gz" "${base}/${name}.tar.gz"
curl -sSfL --retry 3 -o "${work}/checksums.txt" "${base}/golangci-lint-${ver}-checksums.txt"

want="$(awk -v f="${name}.tar.gz" '$2 == f {print $1}' "${work}/checksums.txt")"
[[ -n "${want}" ]] || { echo "no checksum for ${name}.tar.gz in the release" >&2; exit 1; }
if command -v sha256sum >/dev/null; then
  got="$(sha256sum "${work}/${name}.tar.gz" | awk '{print $1}')"
else
  got="$(shasum -a 256 "${work}/${name}.tar.gz" | awk '{print $1}')"
fi
[[ "${want}" == "${got}" ]] || { echo "checksum mismatch for ${name}.tar.gz: want ${want}, got ${got}" >&2; exit 1; }

tar -xzf "${work}/${name}.tar.gz" -C "${work}"
mkdir -p "${bin_dir}"
install -m 0755 "${work}/${name}/golangci-lint" "${bin_dir}/golangci-lint"
