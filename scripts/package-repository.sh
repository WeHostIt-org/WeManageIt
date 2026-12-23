#!/bin/sh
# Makes your own signed apt and yum repository from the agent's packages,
# as plain files for any web server. Nothing is uploaded.
#
#   sh scripts/package-repository.sh PACKAGES OUT GPG-KEY-ID [CHANNEL]
#
# PACKAGES holds wemanageit-agent_*.deb and/or wemanageit-agent-*.rpm whose
# SHA256SUMS you have checked. CHANNEL is stable (the default) or testing.
# Running it again adds the packages to the ones already in OUT.
# Needs gpg with the secret key, and dpkg-dev (dpkg-scanpackages) for apt or
# createrepo_c and rpmsign for yum. See docs/DISTRIBUTION.md.
set -eu
[ $# -ge 3 ] || { echo "usage: $0 PACKAGES OUT GPG-KEY-ID [CHANNEL]" >&2; exit 2; }
packages=$(cd "$1" && pwd) key=$3 channel=${4:-stable}
case $channel in
stable | testing) ;;
*) echo "CHANNEL is stable or testing" >&2; exit 2 ;;
esac
umask 022
mkdir -p "$2"
out=$(cd "$2" && pwd)
gpg --batch --list-secret-keys "$key" >/dev/null 2>&1 || { echo "gpg has no secret key $key" >&2; exit 1; }
(cd "$packages" && sha256sum --ignore-missing --quiet -c SHA256SUMS) || {
	echo "The packages do not match $packages/SHA256SUMS" >&2
	exit 1
}
gpg --batch --yes --armor --output "$out/wemanageit-agent.asc" --export "$key"
gpg --batch --yes --output "$out/wemanageit-agent.gpg" --export "$key"
made=

if ls "$packages"/*.deb >/dev/null 2>&1; then
	command -v dpkg-scanpackages >/dev/null || { echo "dpkg-scanpackages is missing: install dpkg-dev" >&2; exit 1; }
	mkdir -p "$out/apt/pool/$channel"
	cp "$packages"/*.deb "$out/apt/pool/$channel/"
	cd "$out/apt"
	for arch in amd64 arm64 armhf; do
		d=dists/$channel/main/binary-$arch
		mkdir -p "$d"
		dpkg-scanpackages --multiversion --arch "$arch" "pool/$channel" >"$d/Packages" 2>/dev/null
		gzip -9nk -f "$d/Packages"
	done
	cd "dists/$channel"
	rm -f Release Release.gpg InRelease
	{
		echo "Origin: WeManageIt"
		echo "Label: WeManageIt Agent"
		echo "Suite: $channel"
		echo "Codename: $channel"
		echo "Date: $(LC_ALL=C date -Ru)"
		echo "Architectures: amd64 arm64 armhf"
		echo "Components: main"
		echo "SHA256:"
		find main -type f | LC_ALL=C sort | while read -r f; do
			printf ' %s %s %s\n' "$(sha256sum "$f" | cut -d' ' -f1)" "$(wc -c <"$f" | tr -d ' ')" "$f"
		done
	} >"$out/.Release"
	mv "$out/.Release" Release
	gpg --batch --yes --local-user "$key" --armor --detach-sign --output Release.gpg Release
	gpg --batch --yes --local-user "$key" --clearsign --output InRelease Release
	cd "$out"
	made="$made apt"
fi

if ls "$packages"/*.rpm >/dev/null 2>&1; then
	for tool in createrepo_c rpmsign; do
		command -v "$tool" >/dev/null || { echo "$tool is missing" >&2; exit 1; }
	done
	mkdir -p "$out/yum/$channel"
	cp "$packages"/*.rpm "$out/yum/$channel/"
	rpmsign --define "_gpg_name $key" --addsign "$out/yum/$channel"/*.rpm >/dev/null
	createrepo_c --quiet --update "$out/yum/$channel"
	gpg --batch --yes --local-user "$key" --armor --detach-sign --output "$out/yum/$channel/repodata/repomd.xml.asc" "$out/yum/$channel/repodata/repomd.xml"
	made="$made yum"
fi
[ -n "$made" ] || { echo "There are no packages in $packages" >&2; exit 1; }
echo "Made$made in $out ($channel)."
