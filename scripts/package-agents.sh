#!/bin/sh
# Builds the WeManageIt agent for every supported platform and packs each
# with the matching restic and rclone, downloaded at pinned versions and
# verified against their published SHA-256 checksums.
#
#   VERSION=1.4.0 sh scripts/package-agents.sh   # into dist/agents
#
# Each platform gets the bare agent binary (wemanageit-agent-<os>-<arch>)
# and an archive with the agent, restic, rclone where rclone builds exist,
# and README.txt (wemanageit-agent-<os>-<arch>.tar.gz), listed in
# SHA256SUMS.
set -eu

VERSION=${VERSION:-dev}
RESTIC_VERSION=${RESTIC_VERSION:-0.18.0}
RCLONE_VERSION=${RCLONE_VERSION:-1.69.1}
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
verify() { # sums-file name
	expected=$(grep "  $2\$\|  \*$2\$\| $2\$" "$CACHE/$1" | head -1 | cut -d' ' -f1)
	actual=$(sha256sum "$CACHE/$2" | cut -d' ' -f1)
	if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
		echo "Checksum mismatch for $2" >&2
		exit 1
	fi
}
fetch "https://github.com/restic/restic/releases/download/v$RESTIC_VERSION/SHA256SUMS" "restic-$RESTIC_VERSION.sums"
fetch "https://downloads.rclone.org/v$RCLONE_VERSION/SHA256SUMS" "rclone-$RCLONE_VERSION.sums"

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
	# A lean agent is about 13 MB; the heavy checkers bring it to about 48.
	size=$(wc -c <"$stage/wemanageit-agent$ext")
	if [ -n "$AGENT_TAGS" ] && [ "$size" -gt 20000000 ]; then
		echo "$name is $size bytes: the heavy uptime checkers are in it (AGENT_TAGS=$AGENT_TAGS)" >&2
		exit 1
	fi
	cp "$stage/wemanageit-agent$ext" "$OUT/$name$ext"

	file="restic_${RESTIC_VERSION}_$resticAsset"
	fetch "https://github.com/restic/restic/releases/download/v$RESTIC_VERSION/$file" "$file"
	verify "restic-$RESTIC_VERSION.sums" "$file"
	case "$file" in
	*.bz2) bunzip2 -c "$CACHE/$file" >"$stage/restic$ext" ;;
	*.zip) unzip -p "$CACHE/$file" "*.exe" >"$stage/restic$ext" ;;
	esac
	chmod +x "$stage/restic$ext"
	tools="restic $RESTIC_VERSION"
	if [ "$rcloneAsset" != "-" ]; then
		file="rclone-v$RCLONE_VERSION-$rcloneAsset.zip"
		fetch "https://downloads.rclone.org/v$RCLONE_VERSION/$file" "$file"
		verify "rclone-$RCLONE_VERSION.sums" "$file"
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
