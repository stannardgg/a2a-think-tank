#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"
APP_BUNDLE="$DIST_DIR/ThinkTank.app"
MACOS_DIR="$APP_BUNDLE/Contents/MacOS"
RESOURCES_DIR="$APP_BUNDLE/Contents/Resources"

# Align the app bundle version with the Go server version declared in cmd/server/main.go.
APP_VERSION="$(sed -n 's/^const appVersion = "\(.*\)"/\1/p' "$ROOT_DIR/backend/cmd/server/main.go" | head -1)"
APP_VERSION="${APP_VERSION:-1.0.0}"
BUILD_NUMBER="$(date -u +%Y%m%d%H%M)"

echo "==> Building Go Sidecar (thinktank-server with FTS5, version $APP_VERSION)..."
mkdir -p "$ROOT_DIR/backend/bin"
(
  cd "$ROOT_DIR/backend"
  CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -tags "sqlite_fts5" \
    -o "$ROOT_DIR/backend/bin/thinktank-server" ./cmd/server
)

echo "==> Building SwiftUI macOS App (ThinkTankApp)..."
(
  cd "$ROOT_DIR/macos-app"
  CLANG_MODULE_CACHE_PATH="${CLANG_MODULE_CACHE_PATH:-/tmp/thinktank-clang-cache}" \
    swift build --disable-sandbox -c release
)

SWIFT_BIN="$ROOT_DIR/macos-app/.build/release/ThinkTankApp"

echo "==> Assembling $APP_BUNDLE..."
rm -rf "$APP_BUNDLE"
mkdir -p "$MACOS_DIR" "$RESOURCES_DIR"

cp "$SWIFT_BIN" "$MACOS_DIR/ThinkTankApp"
cp "$ROOT_DIR/backend/bin/thinktank-server" "$MACOS_DIR/thinktank-server"
chmod +x "$MACOS_DIR/ThinkTankApp" "$MACOS_DIR/thinktank-server"

if [ -f "$ROOT_DIR/macos-app/Resources/AppIcon.icns" ]; then
  cp "$ROOT_DIR/macos-app/Resources/AppIcon.icns" "$RESOURCES_DIR/AppIcon.icns"
fi

cat > "$APP_BUNDLE/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleDevelopmentRegion</key>
    <string>zh_CN</string>
    <key>CFBundleExecutable</key>
    <string>ThinkTankApp</string>
    <key>CFBundleIconFile</key>
    <string>AppIcon</string>
    <key>CFBundleIdentifier</key>
    <string>com.a2athinktank.app</string>
    <key>CFBundleInfoDictionaryVersion</key>
    <string>6.0</string>
    <key>CFBundleName</key>
    <string>ThinkTank</string>
    <key>CFBundleDisplayName</key>
    <string>A2A Agents 智囊团</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleShortVersionString</key>
    <string>${APP_VERSION}</string>
    <key>CFBundleVersion</key>
    <string>${BUILD_NUMBER}</string>
    <key>LSMinimumSystemVersion</key>
    <string>14.0</string>
    <key>NSHighResolutionCapable</key>
    <true/>
    <key>NSAppleEventsUsageDescription</key>
    <string>A2A Agents 智囊团需要自动化权限，以便通过 AppleScript 帮你操作 Finder、浏览器、备忘录等本机应用。</string>
</dict>
</plist>
PLIST

if command -v codesign >/dev/null 2>&1; then
  echo "==> Ad-hoc signing $APP_BUNDLE..."
  # Ad-hoc signing keeps Gatekeeper / TCC identity stable across rebuilds.
  codesign --force --deep --sign - "$APP_BUNDLE" >/dev/null 2>&1 || true
fi

echo "==> Done! Bundle ready at: $APP_BUNDLE"
echo "    Launch with: open \"$APP_BUNDLE\""
