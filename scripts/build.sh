#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $(uname -s) != Darwin ]]; then echo 'Run on macOS with Xcode.' >&2; exit 1; fi
if [[ -d /Applications/Xcode_16.4.app ]]; then
  export DEVELOPER_DIR=/Applications/Xcode_16.4.app/Contents/Developer
fi
xcodebuild -version
go version
out="$PWD/build"
app="$out/Payload/PadBrowser.app"
rm -rf "$out/Payload"
mkdir -p "$app"
(cd engine && go mod verify && go test -mod=readonly -timeout=60s ./...)
export SDKROOT="$(xcrun --sdk iphoneos --show-sdk-path)"
export IPHONEOS_DEPLOYMENT_TARGET=12.0
cc="$(xcrun --sdk iphoneos --find clang)"
flags="-target arm64-apple-ios12.0 -isysroot $SDKROOT"
(
  cd engine
  CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="$cc" CGO_CFLAGS="$flags" CGO_LDFLAGS="$flags" \
    go build -mod=readonly -trimpath -buildmode=c-archive -ldflags='-s -w' -o "$out/PadCore.a" .
)
"$cc" -target arm64-apple-ios12.0 -isysroot "$SDKROOT" -fobjc-arc -fblocks -Os \
  -Wall -Wno-deprecated-declarations -I"$out" ios/*.m "$out/PadCore.a" \
  -framework UIKit -framework Foundation -framework Security -framework CoreFoundation \
  -framework AVFoundation -framework AVKit -framework CoreMedia -framework QuartzCore -lresolv -o "$app/PadBrowser"
plutil -convert binary1 -o "$app/Info.plist" ios/Info.plist
xcrun ibtool --compile "$app/Launch.storyboardc" ios/Launch.storyboard \
    --target-device ipad --minimum-deployment-target 12.0 --sdk "$SDKROOT"
cp ios/find.js ios/watch.js engine/youtube.js engine/webmedia.js "$app/"
python3 scripts/icons.py "$app"
xcrun vtool -show-build "$app/PadBrowser" | tee "$out/version.txt"
grep -Eq '(minos|version) 12\.0([. ]|$)' "$out/version.txt"
xcrun lipo "$app/PadBrowser" -verify_arch arm64
# Sideloadly supplies the provisioning profile and signature on Windows.
(cd "$out" && rm -f PadBrowser.ipa && /usr/bin/zip -qry PadBrowser.ipa Payload && unzip -tq PadBrowser.ipa)
