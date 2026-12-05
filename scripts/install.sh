#!/usr/bin/env bash
set -euo pipefail

REPO="duinch-ai/agent-runtime"
VERSION="${VERSION:-1.0.0}"
MODE="${1:-headless}" # headless | tray
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

mkdir -p "$INSTALL_DIR"

if [[ "$MODE" == "tray" ]]; then
  BIN_NAME="agent-runtime-tray"
  if [[ "$OS" == "linux" ]]; then
    URL="https://github.com/${REPO}/releases/download/v${VERSION}/Agent-Runtime-Tray-${VERSION}-linux-${ARCH}.tar.gz"
    curl -fsSL "$URL" | tar -xz -C "$INSTALL_DIR"
    chmod +x "${INSTALL_DIR}/agent-runtime-tray"
  else
    echo "For macOS/Windows desktop tray, download the .dmg or .exe from:"
    echo "  https://github.com/${REPO}/releases/tag/v${VERSION}"
    exit 0
  fi
else
  BIN_NAME="agent-runtime-web"
  URL="https://github.com/${REPO}/releases/download/v${VERSION}/agent-runtime-headless-${VERSION}-${OS}-${ARCH}.tar.gz"
  curl -fsSL "$URL" | tar -xz -C "$INSTALL_DIR"
  chmod +x "${INSTALL_DIR}/${BIN_NAME}"
fi

echo "Installed ${BIN_NAME} to ${INSTALL_DIR}/${BIN_NAME}"
echo "Run headless: ${INSTALL_DIR}/${BIN_NAME} --headless --addr 0.0.0.0:4317"
echo "Run with remote tunnel: ${INSTALL_DIR}/${BIN_NAME} --headless --tunnel"
