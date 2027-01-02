#!/bin/sh
# Signs a release's images in the release job, after they are pushed:
#   - signs the server, agent and runner image indexes, and those of the
#     standalone apps listed in DIR/edition-images.txt, in the registry with cosign
#     (cosign verify --key cosign.pub --insecure-ignore-tlog=true IMAGE@DIGEST);
#   - writes a manifest naming each image's digest and the digest of each
#     agent binary the server image serves, signs it, and appends the
#     digests, the manifest and its signature to the release notes. In-app
#     upgrades only install an image or agent binary whose digest a manifest
#     signed with this key names (internal/releasekey). WeManageIt
#     Desktop's section, written by scripts/release-desktop.sh, is signed
#     with it.
#
#   VERSION=1.4.0 SERVER_IMAGE=... AGENT_IMAGE=... \
#   RUNNER_IMAGE=... SERVER_DIGEST=sha256:... AGENT_DIGEST=sha256:... \
#   RUNNER_DIGEST=sha256:... sh scripts/release-sign.sh release
#
# SERVER_DIGEST, AGENT_DIGEST and RUNNER_DIGEST are the index digests that
# scripts/release-check-index.sh printed after checking each index against
# the digests the build reported. What a tag points to is never signed.
# DIR/edition-images.txt, when present, has one line per standalone app
# (docs/EDITIONS.md): its manifest key (the image name, such as
# wemonitorit), repository and checked index digest; the release job
# writes it. Each app's Core upgrades to the image under its own key.
#
# COSIGN_PRIVATE_KEY (the key's contents, or a file variable's path) and
# COSIGN_PASSWORD come from the protected release environment. Its public
# half must be internal/releasekey/release-signing.pub. See
# docs/security/04-release-integrity.md.
set -eu

dir=${1:-release}
# Before anything is downloaded: under set -u a missing one would otherwise
# only fail once the images are being signed.
: "${VERSION:?must be exported (the release job exports it from release/release.env)}"
: "${SERVER_IMAGE:?must be exported}"
: "${AGENT_IMAGE:?must be exported}"
: "${RUNNER_IMAGE:?must be exported}"
: "${SERVER_DIGEST:?must be exported (the release job sets it from scripts/release-check-index.sh)}"
: "${AGENT_DIGEST:?must be exported (the release job sets it from scripts/release-check-index.sh)}"
: "${RUNNER_DIGEST:?must be exported (the release job sets it from scripts/release-check-index.sh)}"
COSIGN_VERSION=2.6.5
pub=internal/releasekey/release-signing.pub

if [ -z "${COSIGN_PRIVATE_KEY:-}" ]; then
	echo "COSIGN_PRIVATE_KEY is not set: releases are signed with the key in the release environment. See docs/security/04-release-integrity.md." >&2
	exit 1
fi
key=env://COSIGN_PRIVATE_KEY
[ -f "$COSIGN_PRIVATE_KEY" ] && key=$COSIGN_PRIVATE_KEY

case "$(uname -m)" in
x86_64) arch=amd64 sum=c3b4f5410e608af03a5eb0aaac84a4313d8da131248e08ff1759ac70c79d1644 ;;
aarch64) arch=arm64 sum=426193b4c5da4d4d643e822f48fe0cc8a476ca1782a272704831f5a0cef716d7 ;;
*) echo "no cosign build for $(uname -m)" >&2; exit 1 ;;
esac
bin=$(mktemp -d)
wget -qO "$bin/cosign" "https://github.com/sigstore/cosign/releases/download/v$COSIGN_VERSION/cosign-linux-$arch"
echo "$sum  $bin/cosign" | sha256sum -c -
chmod 0755 "$bin/cosign"
cosign() { "$bin/cosign" "$@"; }
export COSIGN_YES=true

# The key must be the one Core checks releases with.
cosign public-key --key "$key" >"$bin/cosign.pub"
if ! grep -q 'BEGIN PUBLIC KEY' "$pub" || [ "$(grep -v '^$' "$bin/cosign.pub")" != "$(sed -n '/BEGIN PUBLIC KEY/,/END PUBLIC KEY/p' "$pub")" ]; then
	echo "COSIGN_PRIVATE_KEY does not match $pub; commit its public half (cosign public-key) there." >&2
	exit 1
fi

# The checked index digests. Each must still name an index (with
# "manifests") in the registry, so a platform manifest's digest is never
# signed.
indexed() {
	if ! echo "$2" | grep -qx 'sha256:[0-9a-f]\{64\}'; then
		echo "$2 is not a sha256 digest for $1." >&2
		exit 1
	fi
	if ! docker buildx imagetools inspect --raw "$1@$2" | grep -q '"manifests"'; then
		echo "$1@$2 is not a multi-platform index." >&2
		exit 1
	fi
	echo "$2"
}
server=$(indexed "$SERVER_IMAGE" "$SERVER_DIGEST")
agent=$(indexed "$AGENT_IMAGE" "$AGENT_DIGEST")
runner=$(indexed "$RUNNER_IMAGE" "$RUNNER_DIGEST")

# The standalone apps' images: key repository digest, one per line.
apps=
apps_json=
apps_notes=
if [ -f "$dir/edition-images.txt" ]; then
	# The fields are not read into $key: that is the signing key.
	while read -r app repo digest; do
		[ -n "$app" ] || continue
		case $app in
		server | agent | runner | *[!a-z0-9]*)
			echo "$app is not a standalone app's image name." >&2
			exit 1
			;;
		esac
		digest=$(indexed "$repo" "$digest")
		apps="$apps $repo@$digest"
		apps_json="$apps_json$(printf ',"%s":{"repository":"%s","digest":"%s"}' "$app" "$repo" "$digest")"
		apps_notes="$apps_notes$(printf '\n- `%s@%s`' "$repo" "$digest")"
	done <"$dir/edition-images.txt"
fi

# Signatures in the registry, next to the images. They are not uploaded to
# the public transparency log, which would publish the registry's names.
for ref in "$SERVER_IMAGE@$server" "$AGENT_IMAGE@$agent" "$RUNNER_IMAGE@$runner" $apps; do
	cosign sign --key "$key" --tlog-upload=false "$ref"
	cosign verify --key "$bin/cosign.pub" --insecure-ignore-tlog=true "$ref" >/dev/null
done

# The agent binaries Core serves from its image (AGENT_DIR), which agents
# that run as a system service upgrade to: read their checksums from the
# published server image. The Dockerfile builds them once for every
# platform (--platform=$BUILDPLATFORM, -trimpath), so each platform's image
# carries the same files. Agents check the binary against this manifest
# with the release key they carry (docs/UPGRADES.md).
docker pull -q "$SERVER_IMAGE@$server" >/dev/null
box=$(docker create "$SERVER_IMAGE@$server")
docker cp "$box:/app/agents/SHA256SUMS" "$bin/SHA256SUMS"
docker rm "$box" >/dev/null
binaries=
for platform in linux-amd64 linux-arm64 linux-arm windows-amd64 windows-arm64; do
	case $platform in windows-*) ext=.exe ;; *) ext= ;; esac
	bsum=$(awk -v f="wemanageit-agent-$platform$ext" '$2 == f || $2 == "*"f {print $1}' "$bin/SHA256SUMS")
	if ! echo "$bsum" | grep -qx '[0-9a-f]\{64\}'; then
		echo "The server image has no checksum for the $platform agent." >&2
		exit 1
	fi
	binaries="$binaries${binaries:+,}\"$platform\":\"sha256:$bsum\""
done

# WeManageIt Desktop's section, when scripts/release-desktop.sh published
# installers with this release: one JSON object on one line.
desktop=
if [ -f "$dir/desktop.json" ]; then
	if [ "$(wc -l <"$dir/desktop.json")" -ne 0 ] || ! grep -q '^{"version":"[0-9.]*","files":{.*}}$' "$dir/desktop.json"; then
		echo "$dir/desktop.json is not the desktop section scripts/release-desktop.sh writes." >&2
		exit 1
	fi
	desktop=,\"desktop\":$(cat "$dir/desktop.json")
fi

printf '{"version":"%s","images":{"server":{"repository":"%s","digest":"%s"},"agent":{"repository":"%s","digest":"%s"},"runner":{"repository":"%s","digest":"%s"}%s},"binaries":{%s}%s}' \
	"$VERSION" "$SERVER_IMAGE" "$server" "$AGENT_IMAGE" "$agent" "$RUNNER_IMAGE" "$runner" "$apps_json" "$binaries" "$desktop" >"$dir/manifest.json"
cosign sign-blob --key "$key" --tlog-upload=false --output-signature "$dir/manifest.sig" "$dir/manifest.json" >/dev/null
cosign verify-blob --key "$bin/cosign.pub" --insecure-ignore-tlog=true --signature "$dir/manifest.sig" "$dir/manifest.json"
# The installer and the packages (scripts/release-files.sh): the installer
# has a signature of its own, because it is what people download first, and
# SHA256SUMS has one for everything.
files_notes=
if [ -d "$dir/files" ]; then
	(cd "$dir/files" && sha256sum -c SHA256SUMS >/dev/null)
	for f in wemanageit-install.sh SHA256SUMS; do
		cosign sign-blob --key "$key" --tlog-upload=false --output-signature "$dir/files/$f.sig" "$dir/files/$f" >/dev/null
		cosign verify-blob --key "$bin/cosign.pub" --insecure-ignore-tlog=true --signature "$dir/files/$f.sig" "$dir/files/$f"
	done
	files_notes=$(printf '\n### Installer and packages\n\nSHA-256 of the files in this release (docs/RELEASES.md says how to check them):\n\n```\n%s\n```\n' "$(cat "$dir/files/SHA256SUMS")")
fi
manifest=$(base64 <"$dir/manifest.json" | tr -d '\n')
signature=$(tr -d '\n' <"$dir/manifest.sig")

cat >>"$dir/RELEASE_NOTES.md" <<EOF

### Image digests

The images are signed with the WeManageIt release key (\`internal/releasekey/release-signing.pub\`):

- \`$SERVER_IMAGE@$server\`
- \`$AGENT_IMAGE@$agent\`
- \`$RUNNER_IMAGE@$runner\` (the bundled runner)$apps_notes

\`\`\`
cosign verify --key release-signing.pub --insecure-ignore-tlog=true $SERVER_IMAGE@$server
\`\`\`

The signed manifest also names the agent binaries Core serves, which agents that run as a system service upgrade to:

\`\`\`
$(sed -n 's/^\([0-9a-f]\{64\}\)  *\*\{0,1\}\(wemanageit-agent-[a-z0-9.-]*\)$/\1  \2/p' "$bin/SHA256SUMS")
\`\`\`

$files_notes

<!-- wemanageit-release-manifest:$manifest -->
<!-- wemanageit-release-signature:$signature -->
EOF
echo "Signed $SERVER_IMAGE@$server, $AGENT_IMAGE@$agent and $RUNNER_IMAGE@$runner${apps:+, and$apps}."
