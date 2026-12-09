#!/usr/bin/env bash
# =============================================================================
# setup-tls.sh — Generate a TLS certificate for $KORA_LOCAL_DOMAIN and *.$KORA_LOCAL_DOMAIN
#
# macOS, and Linux with mkcert on PATH:
#   Uses mkcert to generate a browser-trusted wildcard certificate and installs
#   the mkcert local CA into the system trust store. On Linux the install step
#   can need sudo; if it fails the script continues and says what to run.
#
# Linux without mkcert:
#   Falls back to a throwaway openssl CA, name-constrained to $KORA_LOCAL_DOMAIN,
#   that signs the server certificate. Dex and the rest of the stack will work,
#   but browsers will show a certificate warning until it is accepted once.
#
# Windows / unsupported:
#   No-op with a warning. Run setup-tls manually in WSL.
#
# Output:
#   secrets/tls.crt       — certificate
#   secrets/tls.key       — private key (mode 600)
#   secrets/mkcert-ca.pem — root CA the identity pods trust to verify Dex
#
# Idempotent — safe to run multiple times.
# =============================================================================
set -euo pipefail

GREEN="\033[32m"
YELLOW="\033[33m"
BLUE="\033[36m"
RED="\033[31m"
RESET="\033[0m"

info()  { echo -e "${BLUE}▶ $*${RESET}"; }
ok()    { echo -e "${GREEN}✓ $*${RESET}"; }
warn()  { echo -e "${YELLOW}⚠ $*${RESET}"; }
die()   { echo -e "${RED}✗ $*${RESET}" >&2; exit 1; }

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
SECRETS_DIR="${REPO_ROOT}/secrets"
CERT_FILE="${SECRETS_DIR}/tls.crt"
KEY_FILE="${SECRETS_DIR}/tls.key"
# The Makefile sets KORA_LOCAL_DOMAIN. The fallback serves a direct run.
DOMAIN="${KORA_LOCAL_DOMAIN:-local.runkora.io}"

OS="$(uname -s)"

# ── Platform gate ─────────────────────────────────────────────────────────
# Windows (MINGW/MSYS/CYGWIN) — no-op. Use WSL instead.
case "${OS}" in
  MINGW*|MSYS*|CYGWIN*)
    warn "setup-tls.sh is not supported on Windows natively."
    warn "Run this script inside WSL, or run 'make setup-tls' from your WSL checkout."
    exit 0
    ;;
esac

# ── Existing certs — skip unless FORCE=1 ──────────────────────────────────
# A certificate issued for another domain, one with no CA file beside it, or one
# that expires within 30 days is replaced rather than reused.
if [[ -f "${CERT_FILE}" && -f "${KEY_FILE}" && -f "${SECRETS_DIR}/mkcert-ca.pem" && "${FORCE:-}" != "1" ]] \
  && openssl x509 -in "${CERT_FILE}" -noout -text 2>/dev/null | grep -qF "DNS:*.${DOMAIN}" \
  && openssl x509 -in "${CERT_FILE}" -noout -checkend 2592000 >/dev/null 2>&1; then
  ok "TLS certificate for *.${DOMAIN} already exists (secrets/tls.crt). Skipping."
  ok "To regenerate, run: FORCE=1 make setup-tls (then restart a running Dex: docker compose restart dex)"
  exit 0
fi

mkdir -p "${SECRETS_DIR}"

# ── mkcert path: macOS, or Linux with mkcert installed (browser-trusted) ──
if [[ "${OS}" == "Darwin" ]] || command -v mkcert &>/dev/null; then
  info "Checking mkcert..."
  if ! command -v mkcert &>/dev/null; then
    info "Installing mkcert via Homebrew..."
    brew install mkcert nss
    ok "mkcert installed"
  else
    ok "mkcert already installed"
  fi

  # mkcert -install is idempotent — if the CA is already trusted it's a no-op.
  # On first run it writes a root CA to the mkcert CAROOT and adds it to the
  # system trust store (sudo required). On Linux that is not fatal: the
  # certificate still works, and browsers trust it once the command is run.
  info "Installing local CA (may prompt for sudo on first run)..."
  if mkcert -install; then
    ok "Local CA trusted by system and browsers"
  elif [[ "${OS}" == "Linux" ]]; then
    warn "mkcert could not install its CA. Browsers will warn until you run: mkcert -install"
  else
    die "mkcert -install failed"
  fi

  info "Generating TLS certificate for ${DOMAIN} + *.${DOMAIN}..."
  mkcert -cert-file "${CERT_FILE}" -key-file "${KEY_FILE}" "${DOMAIN}" "*.${DOMAIN}"
  chmod 600 "${KEY_FILE}"
  ok "Certificate written:"
  echo "    cert: ${CERT_FILE}"
  echo "    key:  ${KEY_FILE}"

  # Copy mkcert root CA — needed in-cluster so identity pods can verify Dex's TLS cert.
  CA_ROOT="$(mkcert -CAROOT)/rootCA.pem"
  CA_DEST="${SECRETS_DIR}/mkcert-ca.pem"
  cp "${CA_ROOT}" "${CA_DEST}"
  ok "Root CA copied to ${CA_DEST}"

  echo ""
  echo -e "${GREEN}══════════════════════════════════════════════════${RESET}"
  echo -e "${GREEN}  TLS certificate for *.${DOMAIN} generated      ${RESET}"
  echo -e "${GREEN}══════════════════════════════════════════════════${RESET}"
  echo ""
  echo "  Browsers on this machine will trust https://${DOMAIN}:8443"
  echo "  without certificate warnings once the local CA is installed."
  echo ""
  echo "  To load into the k3d cluster:"
  echo "    make cluster-tls-secret"
  echo ""
  exit 0
fi

# ── Linux / other: openssl local CA fallback ──────────────────────────
if ! command -v openssl &>/dev/null; then
  die "Neither mkcert nor openssl found. Install openssl or mkcert to generate TLS certificates."
fi

warn "mkcert not available on ${OS} — generating a certificate with a local openssl CA."
warn "Dex and the local stack will work, but browsers will show a certificate warning."
warn "For browser-trusted certs, install mkcert: https://github.com/FiloSottile/mkcert#installation"

# A small throwaway CA signs the server certificate, so the identity image
# trusts a CA that can only issue for the local domain rather than a leaf that
# is itself a CA. The CA key is deleted after signing; running with FORCE=1
# makes a new pair.
CA_FILE="${SECRETS_DIR}/mkcert-ca.pem"
# Everything is written in a work directory and moved into place only after
# signing succeeds, so a failed run never leaves a CA that did not sign the certificate.
work="$(mktemp -d "${SECRETS_DIR}/.tls.XXXXXX")"
trap 'rm -rf -- "${work:?}"' EXIT

info "Generating a local CA and a TLS certificate for ${DOMAIN} + *.${DOMAIN}..."
openssl req -x509 -newkey rsa:2048 -nodes \
  -keyout "${work}/ca.key" -out "${work}/ca.pem" -days 365 \
  -subj "/CN=kora local CA" \
  -addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
  -addext "keyUsage=critical,keyCertSign,cRLSign" \
  -addext "nameConstraints=critical,permitted;DNS:${DOMAIN},permitted;DNS:.${DOMAIN}" \
  2>/dev/null
openssl req -newkey rsa:2048 -nodes -keyout "${work}/tls.key" -out "${work}/leaf.csr" \
  -subj "/CN=${DOMAIN}" 2>/dev/null
chmod 600 "${work}/tls.key"
cat > "${work}/leaf.ext" <<EXT
subjectAltName=DNS:${DOMAIN},DNS:*.${DOMAIN}
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
EXT
openssl x509 -req -in "${work}/leaf.csr" -CA "${work}/ca.pem" -CAkey "${work}/ca.key" \
  -CAcreateserial -CAserial "${work}/ca.srl" -out "${work}/tls.crt" -days 365 \
  -extfile "${work}/leaf.ext" 2>/dev/null
# The certificate goes last: an interrupted move leaves no certificate, and the next run regenerates.
rm -f "${CERT_FILE}"
mv "${work}/ca.pem" "${CA_FILE}"
mv "${work}/tls.key" "${KEY_FILE}"
mv "${work}/tls.crt" "${CERT_FILE}"
ok "Certificate written (signed by the local CA in secrets/mkcert-ca.pem):"
echo "    cert: ${CERT_FILE}"
echo "    key:  ${KEY_FILE}"

echo ""
echo -e "${GREEN}══════════════════════════════════════════════════${RESET}"
echo -e "${GREEN}  Local TLS certificate generated                  ${RESET}"
echo -e "${GREEN}══════════════════════════════════════════════════${RESET}"
echo ""
echo "  The local stack will work, but browsers will show a warning until you"
echo "  open https://dex.${DOMAIN}:5556/dex/.well-known/openid-configuration"
echo "  and accept the certificate once. To avoid the warning, install mkcert and"
echo "  run: FORCE=1 make setup-tls, then: docker compose restart dex"
echo ""
