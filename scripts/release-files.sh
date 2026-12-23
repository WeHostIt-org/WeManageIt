#!/bin/sh
# Makes the files of a release that are not images: the installer and the
# agent's .deb and .rpm packages, with SHA256SUMS over all of them. The
# release job runs it after the images' digests are checked and before
# scripts/release-sign.sh, which signs the result. They stay job artifacts:
# nothing is uploaded here (docs/DISTRIBUTION.md).
#
#   VERSION=1.4.0 SERVER_IMAGE=... AGENT_IMAGE=... RUNNER_IMAGE=... \
#   SERVER_DIGEST=sha256:... AGENT_DIGEST=sha256:... RUNNER_DIGEST=sha256:... \
#   sh scripts/release-files.sh release
set -eu
dir=${1:-release}
here=$(cd "$(dirname "$0")/.." && pwd)
: "${VERSION:?must be set}" "${SERVER_IMAGE:?must be set}" "${AGENT_IMAGE:?must be set}" "${RUNNER_IMAGE:?must be set}"
: "${SERVER_DIGEST:?must be set}" "${AGENT_DIGEST:?must be set}" "${RUNNER_DIGEST:?must be set}"
files=$dir/files
registry=${SERVER_IMAGE%/*}
work=$(mktemp -d)
box=
cleanup() {
	[ -z "$box" ] || docker rm "$box" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT
[ ! -e "$files" ] || { echo "$files is already there" >&2; exit 1; }
mkdir -p "$files"

# The installer names every image under one registry path.
image() { # NAME REPOSITORY DIGEST
	[ "$2" = "$registry/$1" ] || { echo "$2 is not $registry/$1; the installer would not find it" >&2; exit 1; }
	echo "$1 $3"
}
{
	image server "$SERVER_IMAGE" "$SERVER_DIGEST"
	image agent "$AGENT_IMAGE" "$AGENT_DIGEST"
	image runner "$RUNNER_IMAGE" "$RUNNER_DIGEST"
	while read -r app repo digest; do
		[ -z "$app" ] || image "$app" "$repo" "$digest"
	done <"$dir/edition-images.txt"
} >"$work/digests"
sh "$here/scripts/package-installer.sh" "$VERSION" "$registry" "$work/digests" "$files"

# The packages hold the agent binaries of the published server image, which
# the signed manifest names too.
ctx=$work/context
mkdir -p "$ctx/scripts" "$ctx/deploy/packages"
docker pull -q "$SERVER_IMAGE@$SERVER_DIGEST" >/dev/null
box=$(docker create "$SERVER_IMAGE@$SERVER_DIGEST")
docker cp "$box:/app/agents" "$ctx/agents"
cp "$here/scripts/package-agent.sh" "$ctx/scripts/"
cp -R "$here/deploy/packages/agent" "$ctx/deploy/packages/"
cp "$here/deploy/wemanageit-agent.service" "$ctx/deploy/"
cp "$here/LICENSE" "$ctx/"
docker buildx build --file "$here/deploy/packages/Dockerfile" \
	--build-arg VERSION="$VERSION" \
	--build-arg SOURCE_DATE_EPOCH="$(git -C "$here" log -1 --format=%ct)" \
	--output "type=local,dest=$work/packages" "$ctx"
cp "$work"/packages/*.deb "$work"/packages/*.rpm "$files/"

(cd "$files" && sha256sum -- *.sh *.deb *.rpm >"$work/SHA256SUMS")
mv "$work/SHA256SUMS" "$files/SHA256SUMS"
cat "$files/SHA256SUMS"
