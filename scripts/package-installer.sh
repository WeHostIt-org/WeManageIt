#!/bin/sh
# Makes a release's installer: one file with the version, the registry, the
# images' digests and the Compose files inside, and its checksum. Nothing is
# uploaded.
#
#   sh scripts/package-installer.sh VERSION REGISTRY DIGESTS OUT
#
# DIGESTS is a file with a line "<image> sha256:<digest>" for each of server,
# runner, agent, wemonitorit, weobserveit, wesecureit and werecoverit.
set -eu
[ $# = 4 ] || { echo "usage: $0 VERSION REGISTRY DIGESTS OUT" >&2; exit 2; }
version=$1 registry=${2%/} digests=$3 out=$4
here=$(cd "$(dirname "$0")/.." && pwd)
case $version in
[0-9]*.[0-9]*.[0-9]*) ;;
*) echo "VERSION must be a full version such as 1.4.2" >&2; exit 2 ;;
esac
case $version$registry in
*[!A-Za-z0-9.:/_-]*) echo "VERSION or REGISTRY has a character that is not allowed" >&2; exit 2 ;;
esac
for i in server runner agent wemonitorit weobserveit wesecureit werecoverit; do
	grep -Eq "^$i sha256:[0-9a-f]{64}\$" "$digests" || { echo "$digests has no digest for $i" >&2; exit 1; }
done
if grep -Evq '^[a-z]+ sha256:[0-9a-f]{64}$' "$digests"; then
	echo "$digests has a line that is not an image and its digest" >&2
	exit 1
fi
mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
{
	echo "compose_yaml() {"
	echo '	case $1 in'
	for e in full status observe vulnerabilities backup; do
		file=$here/compose.yaml
		[ "$e" = full ] || file=$here/compose.$e.yaml
		sh "$here/scripts/installer-compose.sh" "$file" >"$work/$e"
		if grep -q '^WMI_COMPOSE_END$' "$work/$e"; then
			echo "$file has the line that ends it in the installer" >&2
			exit 1
		fi
		echo "	$e)"
		echo "		cat <<'WMI_COMPOSE_END'"
		cat "$work/$e"
		echo "WMI_COMPOSE_END"
		echo '		;;'
	done
	echo '	esac'
	echo '}'
} >"$work/compose"
target=$out/wemanageit-install.sh
awk -v version="$version" -v registry="$registry" -v digests="$digests" -v compose="$work/compose" '
/^RELEASE_VERSION=/ { printf "RELEASE_VERSION=\047%s\047\n", version; next }
/^RELEASE_REGISTRY=/ { printf "RELEASE_REGISTRY=\047%s\047\n", registry; next }
/^RELEASE_DIGESTS=/ {
	printf "RELEASE_DIGESTS=\047"
	while ((getline line < digests) > 0) printf "%s\n", line
	printf "\047\n"
	next
}
/^# @embedded-compose@$/ { while ((getline line < compose) > 0) print line; skip = 1; next }
/^# @end-embedded-compose@$/ { skip = 0; next }
!skip { print }
' "$here/deploy/install/install.sh" >"$target"
sh -n "$target"
if grep -q '^# @embedded-compose@' "$target" || ! grep -q "^RELEASE_VERSION='$version'\$" "$target"; then
	echo "the installer was not filled in" >&2
	exit 1
fi
chmod 0755 "$target"
(cd "$out" && sha256sum wemanageit-install.sh >wemanageit-install.sh.sha256)
echo "$target"
