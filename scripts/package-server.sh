#!/bin/sh
# Packs WeManageIt Core for native installation on Linux, macOS and Windows:
# the server, the wmi CLI, the built web app, the platform's service files
# and the example settings, in one archive per platform.
#
#   (cd web && npm ci && npm run build)
#   VERSION=1.4.0 sh scripts/package-server.sh   # into dist/server
#
# Linux and macOS get wemanageit-server-<os>-<arch>.tar.gz, Windows a .zip,
# all listed in SHA256SUMS. See docs/NATIVE.md.
set -eu

VERSION=${VERSION:-dev}
GO=${GO:-go}
OUT=${OUT:-dist/server}
WEB=${WEB:-web/dist}
TARGETS=${TARGETS:-"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"}

if [ ! -f "$WEB/index.html" ]; then
	echo "Build the web app first: (cd web && npm ci && npm run build)" >&2
	exit 1
fi
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
# WMI_ORIGIN: where this build comes from (internal/origin, docs/RELEASES.md).
flags="-s -w -X wemanageit/internal/version.Version=$VERSION -X wemanageit/internal/origin.Settings=${WMI_ORIGIN:-}"

for target in $TARGETS; do
	os=${target%/*}
	arch=${target#*/}
	ext=""
	[ "$os" = windows ] && ext=.exe
	name="wemanageit-server-$os-$arch"
	stage=$(mktemp -d)
	dir="$stage/$name"
	mkdir -p "$dir"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch "$GO" build -trimpath -ldflags="$flags" -o "$dir/wemanageit$ext" ./cmd/server
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch "$GO" build -trimpath -ldflags="$flags" -o "$dir/wmi$ext" ./cmd/wmi
	cp -R "$WEB" "$dir/web"
	cp deploy/native/core.env.example "$dir/"
	case "$os" in
	linux) cp deploy/native/linux/wemanageit.service "$dir/" ;;
	darwin) cp deploy/native/macos/org.wehostit.wemanageit.plist "$dir/" ;;
	windows) cp deploy/native/windows/install.ps1 "$dir/" ;;
	esac
	cat >"$dir/README.txt" <<EOF
WeManageIt Core $VERSION for $os/$arch.

wemanageit$ext is the server, wmi$ext the command-line client, and web/ the
web app (found next to the server). Copy core.env.example to the settings
file, set DATABASE_URL (PostgreSQL 18) and DATA_DIR, and install the
service file for this platform. Step by step: docs/NATIVE.md in the
source, also in the Wiki of a running WeManageIt.
EOF
	if [ "$os" = windows ]; then
		(cd "$stage" && zip -qr9 "$OUT/$name.zip" "$name")
	else
		tar -C "$stage" -czf "$OUT/$name.tar.gz" "$name"
	fi
	rm -rf "$stage"
	echo "Packed $name"
done
cd "$OUT" && sha256sum wemanageit-server-* >SHA256SUMS
cat SHA256SUMS
