#!/bin/sh
set -eu

REPO="castor-eda/castor"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${VERSION:-}"

uname_s=$(uname -s)
case "$uname_s" in
  Linux)  OS="linux" ;;
  Darwin) OS="darwin" ;;
  *)
    echo "Unsupported OS: $uname_s (supported: Linux, Darwin)" >&2
    exit 1
    ;;
esac

uname_m=$(uname -m)
case "$uname_m" in
  x86_64|amd64)  ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $uname_m (supported: amd64, arm64)" >&2
    exit 1
    ;;
esac

if [ "$OS" = "darwin" ] && [ "$ARCH" = "amd64" ]; then
  echo "Prebuilt darwin/amd64 binaries are not published; build from source with 'make build'." >&2
  exit 1
fi

if [ -z "$VERSION" ]; then
  VERSION=$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    | head -n 1)
  if [ -z "$VERSION" ]; then
    VERSION="1.0.0"
  fi
fi

BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
TMPDIR=$(mktemp -d)
trap 'rm -rf "$TMPDIR"' EXIT

CASTOR_BIN="castor-${OS}-${ARCH}"
CASTORD_BIN="castord-${OS}-${ARCH}"

echo "Downloading Castor ${VERSION} (${OS}/${ARCH})..."
curl -fsSL -o "${TMPDIR}/${CASTOR_BIN}" "${BASE_URL}/${CASTOR_BIN}"
curl -fsSL -o "${TMPDIR}/${CASTORD_BIN}" "${BASE_URL}/${CASTORD_BIN}"
curl -fsSL -o "${TMPDIR}/SHA256SUMS.txt" "${BASE_URL}/SHA256SUMS.txt"

verify_sha256() {
  file="$1"
  expected=$(awk -v f="$file" '$2 == f { print $1 }' "${TMPDIR}/SHA256SUMS.txt")
  if [ -z "$expected" ]; then
    echo "Checksum entry not found for $file" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "${TMPDIR}/${file}" | awk '{ print $1 }')
  elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "${TMPDIR}/${file}" | awk '{ print $1 }')
  else
    echo "Neither sha256sum nor shasum found; cannot verify checksum." >&2
    exit 1
  fi
  if [ "$actual" != "$expected" ]; then
    echo "SHA-256 mismatch for ${file}: expected ${expected}, got ${actual}" >&2
    exit 1
  fi
}

verify_sha256 "$CASTOR_BIN"
verify_sha256 "$CASTORD_BIN"

mkdir -p "$INSTALL_DIR"
install -m 0755 "${TMPDIR}/${CASTOR_BIN}" "${INSTALL_DIR}/castor"
install -m 0755 "${TMPDIR}/${CASTORD_BIN}" "${INSTALL_DIR}/castord"

echo "Installed castor and castord ${VERSION} to ${INSTALL_DIR}"
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo "Add ${INSTALL_DIR} to your PATH:"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac
