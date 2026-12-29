#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"
APP_BUNDLE="$DIST_DIR/ThinkTank.app"
MACOS_DIR="$APP_BUNDLE/Contents/MacOS"
RESOURCES_DIR="$APP_BUNDLE/Contents/Resources"

echo "==> Building Go Sidecar (thinktank-server with FTS5)..."
mkdir -p "$ROOT_DIR/backend/bin"
(
  cd "$ROOT_DIR/backend"
  CGO_ENABLED=1 go build -tags "sqlite_fts5" -o "$ROOT_DIR/backend/bin/thinktank-server" ./cmd/server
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

cat > "$APP_BUNDLE/Contents/Info.plist" <<'PLIST'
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
    <string>0.1.0</string>
    <key>CFBundleVersion</key>
    <string>1</string>
    <key>LSMinimumSystemVersion</key>
    <string>14.0</string>
    <key>NSHighResolutionCapable</key>
    <true/>
    <key>NSAppleEventsUsageDescription</key>
    <string>A2A Agents 智囊团需要自动化权限，以便通过 AppleScript 帮你操作 Finder、浏览器、备忘录等本机应用。</string>
</dict>
</plist>
PLIST

echo "==> Done! Bundle ready at: $APP_BUNDLE"
echo "    Launch with: open \"$APP_BUNDLE\""
