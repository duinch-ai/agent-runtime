#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
OUT_DIR="${ROOT}/dist"

rm -rf "${OUT_DIR}"
mkdir -p "${OUT_DIR}/bin" "${OUT_DIR}/sdk"

TARGETS=(
  "darwin/arm64"
  "darwin/amd64"
  "linux/amd64"
  "linux/arm64"
  "windows/amd64"
)

echo "Building agent-runtime-sdk v${VERSION}..."
for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  EXT=""
  if [[ "${GOOS}" == "windows" ]]; then
    EXT=".exe"
  fi
  OUT="${OUT_DIR}/bin/agent-runtime-sdk-${GOOS}-${GOARCH}${EXT}"
  echo "  -> ${GOOS}/${GOARCH}: ${OUT}"
  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" \
    -o "${OUT}" "${ROOT}/cmd/agent-runtime-sdk"
done

# Copy standalone JS/TS Web SDK artifacts
cp "${ROOT}/pkg/webui/static/sdk/agent-runtime.js" "${OUT_DIR}/sdk/"
cp "${ROOT}/pkg/webui/static/sdk/model-picker.js" "${OUT_DIR}/sdk/"
cp "${ROOT}/pkg/webui/static/sdk/agent-runtime.d.ts" "${OUT_DIR}/sdk/"

echo ""
echo "SDK artifacts ready in ${OUT_DIR}:"
ls -lh "${OUT_DIR}/bin" "${OUT_DIR}/sdk"
