#!/bin/sh
# Builds the WeManageIt agent for every supported platform and packs each
# with the matching restic and rclone, downloaded at pinned versions and
# verified against the SHA-256 checksums below. The checksums are committed
# here, not read from the download site, so a changed file on that site
# fails the build. To move to another version, update the version and its
# checksums together (from the project's signed SHA256SUMS).
#
#   VERSION=1.4.0 sh scripts/package-agents.sh   # into dist/agents
#
# Each platform gets the bare agent binary (wemanageit-agent-<os>-<arch>)
# and an archive with the agent, restic, rclone where rclone builds exist,
# and README.txt (wemanageit-agent-<os>-<arch>.tar.gz), listed in
# SHA256SUMS.
set -eu

VERSION=${VERSION:-dev}
RESTIC_VERSION=0.18.0
RCLONE_VERSION=1.69.1
SUMS="
98f6dd8bf5b59058d04bfd8dab58e196cc2a680666ccee90275a3b722374438e  restic_0.18.0_linux_amd64.bz2
ce18179c25dc5f2e33e3c233ba1e580f9de1a4566d2977e8d9600210363ec209  restic_0.18.0_linux_arm64.bz2
a202b58cb23c7b40e2562d9b0804492f77278bd0d0bf043f5e02951f89c83eb5  restic_0.18.0_linux_arm.bz2
5255c343b9eaeae4b41414bfbceaf6c33d110efd3220fc921e1ff6cd32081a13  restic_0.18.0_linux_mips.bz2
fc98872d58863a660da4bbc0a6456fc4314ba9f537dc2e1a09cd0065da00c346  restic_0.18.0_linux_mipsle.bz2
ca36a1ab775a37b08e26847e459e1dff6cdcd5c45d142fe0ac5568dfd3834752  restic_0.18.0_linux_mips64.bz2
b4b266c353da4d3676fef52dfef5dfe66627c5310994a2eef4aa67ae8b1f0db5  restic_0.18.0_linux_mips64le.bz2
10796285a653c51fe63419009423ebeb0c2d8c1ee4b6fdb2dd0d6fe1cc5a229e  restic_0.18.0_darwin_amd64.bz2
dd7d64a9bc0c1f8342e8f9693d5b198e9f04022f78b07f15d17ef9b801d4489d  restic_0.18.0_darwin_arm64.bz2
c90cfcd577fe3d60d2529021e76bd5637bdcd19d7fa84840a40fcbbf995902de  restic_0.18.0_windows_amd64.zip
231841f8d8029ae6cfca932b601b3b50d0e2c3c2cb9da3166293f1c3eae7d79c  rclone-v1.69.1-linux-amd64.zip
a03de8f700fcda7a1aef6b568f88d44218b698fb4e1637596c024d341bb24124  rclone-v1.69.1-linux-arm64.zip
0fcea9dfaecd7373e90d8a69d50ca1e43a5e9908e91b6ce5bd46b0b843c1596c  rclone-v1.69.1-linux-arm-v7.zip
43061b2c0526955a3621ac28231054ea7548747d91edede0bdc67da020eec6e4  rclone-v1.69.1-linux-mips.zip
f54faf207104b3726facb7b9753eb2770572159866b4613e4af76691f5e18ceb  rclone-v1.69.1-linux-mipsle.zip
ebe1d5e13b0255605becfafbfa7c1809bc985272bcea0b342675c7e29c57629b  rclone-v1.69.1-osx-amd64.zip
09b42295c30ba6b41a0d9c6741e4b5769de9ddecf5069f93c33f01bb46caa228  rclone-v1.69.1-osx-arm64.zip
0803f06d721e5399e48794538294099b195d51cc84b27bdb67e131096ad93ee4  rclone-v1.69.1-windows-amd64.zip
0f8a786c1eae54594bd067e05c1d22b3b346c5a8fb02392c446f63bab52be5aa  rclone-v1.69.1-windows-arm64.zip
"
GO=${GO:-go}
# probe_lean leaves the uptime checkers with heavy drivers (databases,
# Kafka, MQTT, JSON query, GameDig) out of the agent; Core runs those.
# AGENT_TAGS="" builds the full agent.
AGENT_TAGS=${AGENT_TAGS-probe_lean}
OUT=${OUT:-dist/agents}
CACHE=${CACHE:-${TMPDIR:-/tmp}/wemanageit-agent-tools}

# os arch goarm/gomips restic-asset rclone-asset ("-" when none exists)
TARGETS="
linux amd64 - linux_amd64.bz2 linux-amd64
linux arm64 - linux_arm64.bz2 linux-arm64
linux arm 7 linux_arm.bz2 linux-arm-v7
linux mips softfloat linux_mips.bz2 linux-mips
linux mipsle softfloat linux_mipsle.bz2 linux-mipsle
linux mips64 softfloat linux_mips64.bz2 -
linux mips64le softfloat linux_mips64le.bz2 -
darwin amd64 - darwin_amd64.bz2 osx-amd64
darwin arm64 - darwin_arm64.bz2 osx-arm64
windows amd64 - windows_amd64.zip windows-amd64
windows arm64 - windows_amd64.zip windows-arm64
"

mkdir -p "$OUT" "$CACHE"
fetch() { # url file
	[ -s "$CACHE/$2" ] || curl -fsSL --retry 3 -o "$CACHE/$2" "$1"
}
verify() { # name
	expected=$(echo "$SUMS" | awk -v f="$1" '$2 == f { print $1; exit }')
	actual=$(sha256sum "$CACHE/$1" | cut -d' ' -f1)
	if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
		echo "Checksum mismatch for $1" >&2
		rm -f "$CACHE/$1"
		exit 1
	fi
}

echo "$TARGETS" | while read -r os arch variant resticAsset rcloneAsset; do
	[ -n "$os" ] || continue
	ext=""
	[ "$os" = windows ] && ext=".exe"
	name="wemanageit-agent-$os-$arch"
	stage=$(mktemp -d)
	GOARM="" GOMIPS=""
	[ "$arch" = arm ] && GOARM=$variant
	case "$arch" in mips*) GOMIPS=$variant ;; esac
	if [ "$arch" = mips64 ] || [ "$arch" = mips64le ]; then
		GOMIPS64=$variant
	else
		GOMIPS64=""
	fi
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOARM=$GOARM GOMIPS=$GOMIPS GOMIPS64=$GOMIPS64 \
		$GO build -trimpath -tags="$AGENT_TAGS" -ldflags="-s -w -X wemanageit/internal/version.Version=$VERSION" -o "$stage/wemanageit-agent$ext" ./cmd/agent
	# A lean agent is 17 to 21 MB, depending on the architecture; the heavy
	# checkers bring it to about 48.
	size=$(wc -c <"$stage/wemanageit-agent$ext")
	if [ -n "$AGENT_TAGS" ] && [ "$size" -gt 30000000 ]; then
		echo "$name is $size bytes: the heavy uptime checkers are in it (AGENT_TAGS=$AGENT_TAGS)" >&2
		exit 1
	fi
	cp "$stage/wemanageit-agent$ext" "$OUT/$name$ext"

	file="restic_${RESTIC_VERSION}_$resticAsset"
	fetch "https://github.com/restic/restic/releases/download/v$RESTIC_VERSION/$file" "$file"
	verify "$file"
	case "$file" in
	*.bz2) bunzip2 -c "$CACHE/$file" >"$stage/restic$ext" ;;
	*.zip) unzip -p "$CACHE/$file" "*.exe" >"$stage/restic$ext" ;;
	esac
	chmod +x "$stage/restic$ext"
	tools="restic $RESTIC_VERSION"
	if [ "$rcloneAsset" != "-" ]; then
		file="rclone-v$RCLONE_VERSION-$rcloneAsset.zip"
		fetch "https://downloads.rclone.org/v$RCLONE_VERSION/$file" "$file"
		verify "$file"
		unzip -p "$CACHE/$file" "*/rclone$ext" >"$stage/rclone$ext"
		chmod +x "$stage/rclone$ext"
		tools="$tools, rclone $RCLONE_VERSION"
	fi
	cat >"$stage/README.txt" <<EOF
WeManageIt agent $VERSION for $os/$arch, with $tools.

The agent uses the restic and rclone next to it. Enrol it with an
onboarding key from Core (Servers > Add server), for backups:

  wemanageit-agent$ext -core https://core.example.org -key-file enrollment.key -backups

See docs/AGENT-SETUP.md#platforms for what each platform supports.
EOF
	[ "$rcloneAsset" = "-" ] && echo "rclone has no build for $os/$arch: rclone and SFTP repositories are unavailable here." >>"$stage/README.txt"
	tar -czf "$OUT/$name.tar.gz" -C "$stage" .
	rm -rf "$stage"
	echo "$name: $tools"
done

cd "$OUT" && sha256sum wemanageit-agent-* >SHA256SUMS
