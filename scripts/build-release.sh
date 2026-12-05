#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
VERSION="${VERSION#v}"
APP_NAME="Agent Runtime"
BUNDLE_ID="app.duinch.agent-runtime-manager"
OUT_DIR="${ROOT}/dist"
BIN_DIR="${OUT_DIR}/bin"
REL_DIR="${OUT_DIR}/release"
SDK_DIR="${OUT_DIR}/sdk"
STAGE_DIR="${OUT_DIR}/stage"

rm -rf "${OUT_DIR}"
mkdir -p "${BIN_DIR}" "${REL_DIR}" "${SDK_DIR}" "${STAGE_DIR}"

TARGETS=(
  "darwin/arm64"
  "darwin/amd64"
  "windows/amd64"
  "windows/arm64"
  "linux/amd64"
  "linux/arm64"
)

echo "==> Building binaries for v${VERSION}..."
for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  EXT=""
  LDFLAGS="-s -w -X main.Version=${VERSION}"
  if [[ "${GOOS}" == "windows" ]]; then
    EXT=".exe"
  fi

  SDK_BIN="${BIN_DIR}/agent-runtime-sdk-${GOOS}-${GOARCH}${EXT}"
  WEB_BIN="${BIN_DIR}/agent-runtime-web-${GOOS}-${GOARCH}${EXT}"
  TRAY_BIN="${BIN_DIR}/agent-runtime-tray-${GOOS}-${GOARCH}${EXT}"

  echo "  -> ${GOOS}/${GOARCH}"
  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath -ldflags "${LDFLAGS}" \
    -o "${SDK_BIN}" "${ROOT}/cmd/agent-runtime-sdk"

  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath -ldflags "${LDFLAGS}" \
    -o "${WEB_BIN}" "${ROOT}/cmd/web-ui"

  TRAY_CGO=0
  TRAY_LDFLAGS="${LDFLAGS}"
  if [[ "${GOOS}" == "darwin" && "$(uname -s)" == "Darwin" ]]; then
    TRAY_CGO=1
  fi
  if [[ "${GOOS}" == "windows" ]]; then
    TRAY_LDFLAGS="${LDFLAGS} -H=windowsgui"
  fi
  CGO_ENABLED="${TRAY_CGO}" GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath -ldflags "${TRAY_LDFLAGS}" \
    -o "${TRAY_BIN}" "${ROOT}/cmd/tray"
done

# Copy standalone JS/TS Web SDK artifacts & Go lib archive
cp "${ROOT}/pkg/webui/static/sdk/agent-runtime.js" "${SDK_DIR}/"
cp "${ROOT}/pkg/webui/static/sdk/model-picker.js" "${SDK_DIR}/"
cp "${ROOT}/pkg/webui/static/sdk/agent-runtime.d.ts" "${SDK_DIR}/"
(cd "${SDK_DIR}" && zip -q -r "${REL_DIR}/agent-runtime-web-sdk-${VERSION}.zip" .)

echo "==> Packaging Go library archive (core + ui)..."
tar -czf "${REL_DIR}/agent-runtime-go-lib-${VERSION}.tar.gz" \
  -C "${ROOT}" go.mod go.sum README.md core ui pkg

echo "==> Packaging headless Web UI archives..."
for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  EXT=""
  if [[ "${GOOS}" == "windows" ]]; then
    EXT=".exe"
  fi
  hl_stage="${STAGE_DIR}/headless-${GOOS}-${GOARCH}"
  mkdir -p "${hl_stage}"
  cp "${BIN_DIR}/agent-runtime-web-${GOOS}-${GOARCH}${EXT}" "${hl_stage}/agent-runtime-web${EXT}"
  if [[ "${GOOS}" == "windows" ]]; then
    (cd "${hl_stage}" && zip -q -r "${REL_DIR}/agent-runtime-headless-${VERSION}-${GOOS}-${GOARCH}.zip" .)
  else
    chmod +x "${hl_stage}/agent-runtime-web"
    tar -czf "${REL_DIR}/agent-runtime-headless-${VERSION}-${GOOS}-${GOARCH}.tar.gz" -C "${hl_stage}" .
  fi
done

# Package macOS .app and .dmg (when running on macOS with hdiutil)
package_macos_dmg() {
  local arch_label="$1"
  local app_bin="$2"
  local sdk_bin="$3"

  local dmg_stage="${STAGE_DIR}/dmg-${arch_label}"
  local app_bundle="${dmg_stage}/${APP_NAME}.app"
  rm -rf "${dmg_stage}"
  mkdir -p "${app_bundle}/Contents/MacOS" "${app_bundle}/Contents/Resources"

  cp "${app_bin}" "${app_bundle}/Contents/MacOS/AgentRuntimeManager"
  cp "${sdk_bin}" "${app_bundle}/Contents/MacOS/agent-runtime-sdk"
  chmod +x "${app_bundle}/Contents/MacOS/AgentRuntimeManager" "${app_bundle}/Contents/MacOS/agent-runtime-sdk"
  if [[ -f "${ROOT}/assets/AppIcon.icns" ]]; then
    cp "${ROOT}/assets/AppIcon.icns" "${app_bundle}/Contents/Resources/AppIcon.icns"
  fi

  cat > "${app_bundle}/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>${APP_NAME}</string>
  <key>CFBundleDisplayName</key>
  <string>${APP_NAME}</string>
  <key>CFBundleIdentifier</key>
  <string>${BUNDLE_ID}</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundleExecutable</key>
  <string>AgentRuntimeManager</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>LSUIElement</key>
  <true/>
</dict>
</plist>
EOF

  # Ad-hoc sign so macOS doesn't complain about broken bundle structure locally
  if command -v codesign >/dev/null 2>&1; then
    codesign --force --deep --sign - "${app_bundle}" >/dev/null 2>&1 || true
  fi

  ln -s /Applications "${dmg_stage}/Applications"

  local dmg_out="${REL_DIR}/Agent-Runtime-Manager-${VERSION}-macos-${arch_label}.dmg"
  echo "  -> Creating ${dmg_out}"
  hdiutil create \
    -volname "${APP_NAME} ${VERSION}" \
    -srcfolder "${dmg_stage}" \
    -ov -format UDZO \
    "${dmg_out}" >/dev/null
}

if [[ "$(uname -s)" == "Darwin" ]] && command -v hdiutil >/dev/null 2>&1; then
  echo "==> Packaging macOS .dmg installers (System Tray + Native WebView)..."
  package_macos_dmg "arm64" \
    "${BIN_DIR}/agent-runtime-tray-darwin-arm64" \
    "${BIN_DIR}/agent-runtime-sdk-darwin-arm64"
  package_macos_dmg "amd64" \
    "${BIN_DIR}/agent-runtime-tray-darwin-amd64" \
    "${BIN_DIR}/agent-runtime-sdk-darwin-amd64"

  if command -v lipo >/dev/null 2>&1; then
    lipo -create \
      "${BIN_DIR}/agent-runtime-tray-darwin-arm64" \
      "${BIN_DIR}/agent-runtime-tray-darwin-amd64" \
      -output "${STAGE_DIR}/agent-runtime-tray-darwin-universal"
    lipo -create \
      "${BIN_DIR}/agent-runtime-sdk-darwin-arm64" \
      "${BIN_DIR}/agent-runtime-sdk-darwin-amd64" \
      -output "${STAGE_DIR}/agent-runtime-sdk-darwin-universal"
    package_macos_dmg "universal" \
      "${STAGE_DIR}/agent-runtime-tray-darwin-universal" \
      "${STAGE_DIR}/agent-runtime-sdk-darwin-universal"
  fi
else
  echo "==> Skipping .dmg packaging (requires macOS hdiutil); creating macOS .tar.gz archives instead..."
  for arch in arm64 amd64; do
    tar -czf "${REL_DIR}/Agent-Runtime-Tray-${VERSION}-darwin-${arch}.tar.gz" \
      -C "${BIN_DIR}" \
      "agent-runtime-tray-darwin-${arch}" \
      "agent-runtime-sdk-darwin-${arch}"
  done
fi

echo "==> Packaging Windows System Tray .exe & .zip..."
for arch in amd64 arm64; do
  cp "${BIN_DIR}/agent-runtime-tray-windows-${arch}.exe" \
    "${REL_DIR}/Agent-Runtime-Tray-${VERSION}-windows-${arch}.exe"
  win_stage="${STAGE_DIR}/win-${arch}"
  mkdir -p "${win_stage}"
  cp "${BIN_DIR}/agent-runtime-tray-windows-${arch}.exe" "${win_stage}/AgentRuntimeTray.exe"
  cp "${BIN_DIR}/agent-runtime-sdk-windows-${arch}.exe" "${win_stage}/agent-runtime-sdk.exe"
  (cd "${win_stage}" && zip -q -r "${REL_DIR}/Agent-Runtime-Tray-${VERSION}-windows-${arch}.zip" .)
done

echo "==> Packaging Linux System Tray .tar.gz..."
for arch in amd64 arm64; do
  lin_stage="${STAGE_DIR}/linux-${arch}"
  mkdir -p "${lin_stage}"
  cp "${BIN_DIR}/agent-runtime-tray-linux-${arch}" "${lin_stage}/agent-runtime-tray"
  cp "${BIN_DIR}/agent-runtime-sdk-linux-${arch}" "${lin_stage}/agent-runtime-sdk"
  chmod +x "${lin_stage}/agent-runtime-tray" "${lin_stage}/agent-runtime-sdk"
  cat > "${lin_stage}/agent-runtime-tray.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=${APP_NAME}
Exec=agent-runtime-tray
Terminal=false
Categories=Development;Utility;
EOF
  tar -czf "${REL_DIR}/Agent-Runtime-Tray-${VERSION}-linux-${arch}.tar.gz" -C "${lin_stage}" .
done

echo "==> Generating SHA-256 checksums..."
(
  cd "${REL_DIR}"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 * > checksums.txt
  else
    sha256sum * > checksums.txt
  fi
)

rm -rf "${STAGE_DIR}"

echo ""
echo "Release artifacts ready in ${REL_DIR}:"
ls -lh "${REL_DIR}"
