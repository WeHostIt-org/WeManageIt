#!/bin/sh
# Publishes WeManageIt Desktop's installers with a release, before signing:
#   - uploads each platform's installer from the desktop jobs' dist/ folder
#     to the project's generic package registry, under the release version;
#   - writes the manifest's desktop section (the app's own version and, per
#     platform key, the file's name, address and SHA-256) to
#     <release dir>/desktop.json, which scripts/release-sign.sh signs with
#     the rest of the manifest;
#   - lists the files in the release notes. `release publish` then links
#     them under the release's Assets, reading desktop.json.
#
#   VERSION=1.4.0 sh scripts/release-desktop.sh release dist
#
# The app only installs a file this signed section names, and checks its
# SHA-256 itself (desktop/crates/platform/src/updater.rs). Core passes the
# section and the file on to signed-in apps (GET /api/desktop/release), so
# the registry can stay private. With no installers in dist/ (the desktop
# jobs did not run) the release goes out without a desktop section.
set -eu

dir=${1:-release}
dist=${2:-dist}
: "${VERSION:?must be exported (the release job exports it from release/release.env)}"

app=$(sed -n 's/^version *= *"\([^"]*\)".*/\1/p' desktop/Cargo.toml | head -1)
if ! echo "$app" | grep -qx '[0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*'; then
	echo "Cannot read WeManageIt Desktop's version from desktop/Cargo.toml." >&2
	exit 1
fi

# Platform key (as the app names its own platform) and the file the desktop
# jobs build for it. macOS is left out until the Mac runner exists.
pick() {
	set -- $(ls "$dist"/$1 2>/dev/null || true)
	if [ $# -gt 1 ]; then
		echo "More than one file matches $dist/$1: $*" >&2
		exit 1
	fi
	echo "${1:-}"
}
files=
notes=
for entry in \
	"windows-x86_64-msi windows-x64/WeManageIt-Desktop-$app-x64.msi" \
	"linux-x86_64-appimage linux-x86_64/WeManageIt-Desktop-$app-x86_64.AppImage" \
	"linux-aarch64-appimage linux-aarch64/WeManageIt-Desktop-$app-aarch64.AppImage"; do
	key=${entry%% *}
	path=$(pick "${entry#* }")
	if [ -z "$path" ]; then
		echo "No $key installer in $dist/ (${entry#* })."
		continue
	fi
	name=$(basename "$path")
	sum=$(sha256sum "$path" | cut -d' ' -f1)
	: "${CI_API_V4_URL:?must be set (the release job runs in GitLab CI)}"
	: "${CI_PROJECT_ID:?must be set}"
	: "${CI_JOB_TOKEN:?must be set}"
	url="${CI_API_V4_URL%/}/projects/$CI_PROJECT_ID/packages/generic/wemanageit-desktop/$VERSION/$name"
	# The token goes in a header file so it never shows in the job log or in
	# the process list.
	header=$(mktemp)
	printf 'JOB-TOKEN: %s\n' "$CI_JOB_TOKEN" >"$header"
	if ! curl --fail --silent --show-error --retry 3 --header @"$header" --upload-file "$path" "$url" >/dev/null; then
		rm -f "$header"
		echo "Uploading $name failed." >&2
		exit 1
	fi
	rm -f "$header"
	echo "Uploaded $name ($sum)."
	files="$files${files:+,}\"$key\":{\"name\":\"$name\",\"url\":\"$url\",\"sha256\":\"$sum\"}"
	notes="$notes$sum  $name
"
done

rm -f "$dir/desktop.json"
if [ -z "$files" ]; then
	echo "No WeManageIt Desktop installers to publish; the release has no desktop section."
	exit 0
fi
printf '{"version":"%s","files":{%s}}' "$app" "$files" >"$dir/desktop.json"

cat >>"$dir/RELEASE_NOTES.md" <<EOF

### WeManageIt Desktop $app

Download an installer under **Assets** below (sign in to GitLab first). Signed-in apps update themselves through Core. The installers, named in the signed manifest:

\`\`\`
$notes\`\`\`
EOF
