#!/usr/bin/env bash
# Builds Actilo.app (one universal binary for Apple silicon and Intel) and
# packs it in a disk image. Runs on macOS (the release workflow uses it).
#   packaging/macos/make-dmg.sh 0.1.0
set -euo pipefail

VERSION="${1:?usage: make-dmg.sh VERSION}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="$ROOT/build/macos"
APP="$WORK/Actilo.app"
OUT="$ROOT/installers"
LDFLAGS="-s -w -X main.version=$VERSION"

rm -rf "$WORK" && mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" "$OUT"

for arch in arm64 amd64; do
  CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/actilo-$arch" "$ROOT/cmd/actilo"
done
lipo -create -output "$APP/Contents/MacOS/actilo" "$WORK/actilo-arm64" "$WORK/actilo-amd64"

# App icon: every size macOS asks for, from the 1024 px master.
ICONSET="$WORK/actilo.iconset"
mkdir -p "$ICONSET"
for s in 16 32 128 256 512; do
  sips -z $s $s "$ROOT/packaging/icons/actilo-1024.png" --out "$ICONSET/icon_${s}x${s}.png" >/dev/null
  sips -z $((s * 2)) $((s * 2)) "$ROOT/packaging/icons/actilo-1024.png" --out "$ICONSET/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/actilo.icns"

sed "s/__VERSION__/$VERSION/g" "$ROOT/packaging/macos/Info.plist" > "$APP/Contents/Info.plist"
cp "$ROOT/LICENSE" "$APP/Contents/Resources/LICENSE.txt"

# Ad-hoc signature: the app is not notarized yet, but a signed bundle keeps
# macOS from reporting it as damaged and keeps permissions tied to the app.
codesign --force --deep --sign - --identifier io.github.actilo "$APP"
codesign --verify --deep --strict "$APP"

STAGE="$WORK/dmg"
mkdir -p "$STAGE"
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
hdiutil create -volname "Actilo $VERSION" -srcfolder "$STAGE" -ov -format UDZO -fs HFS+ \
  "$OUT/Actilo-$VERSION-macOS-universal.dmg" >/dev/null
echo "$OUT/Actilo-$VERSION-macOS-universal.dmg"
