#!/bin/sh
# Builds the AppImage from a release build: ci/appimage.sh x86_64|aarch64
# Runs from desktop/. The binary must already be built for that target.
set -eu
arch="${1:-x86_64}"
case "$arch" in
  x86_64) bin=target/release/wemanageit-desktop ;;
  aarch64) bin=target/aarch64-unknown-linux-gnu/release/wemanageit-desktop ;;
  *) echo "unknown arch: $arch" >&2; exit 2 ;;
esac
version="$(grep -m1 '^version' Cargo.toml | cut -d'"' -f2)"
appdir="target/AppDir-$arch"
rm -rf "$appdir"
mkdir -p "$appdir/usr/bin" "$appdir/usr/share/applications"
cp "$bin" "$appdir/usr/bin/"
cp packaging/linux/wemanageit-desktop.desktop "$appdir/"
cp packaging/linux/wemanageit-desktop.desktop "$appdir/usr/share/applications/"
cp packaging/icons/256.png "$appdir/wemanageit-desktop.png"
for size in 16 24 32 48 64 128 256 512; do
  mkdir -p "$appdir/usr/share/icons/hicolor/${size}x$size/apps"
  cp "packaging/icons/$size.png" "$appdir/usr/share/icons/hicolor/${size}x$size/apps/wemanageit-desktop.png"
done
printf '#!/bin/sh\nexec "$(dirname "$(readlink -f "$0")")/usr/bin/wemanageit-desktop" "$@"\n' > "$appdir/AppRun"
chmod +x "$appdir/AppRun"
# appimagetool runs on the build machine (x86_64) for either target.
tool=target/appimagetool
if [ ! -x "$tool" ]; then
  curl -fsSL -o "$tool" https://github.com/AppImage/appimagetool/releases/download/1.9.0/appimagetool-x86_64.AppImage
  chmod +x "$tool"
fi
runtime=target/runtime-$arch
if [ ! -f "$runtime" ]; then
  curl -fsSL -o "$runtime" "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-$arch"
fi
ARCH="$arch" "$tool" --appimage-extract-and-run --runtime-file "$runtime" "$appdir" "target/WeManageIt-Desktop-$version-$arch.AppImage"
