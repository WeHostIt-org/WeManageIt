#!/bin/sh
# Makes the agent's .deb and .rpm packages from agent binaries that are
# already built (scripts/package-agents.sh, or the ones in a release's
# server image). Nothing is uploaded.
#
#   sh scripts/package-agent.sh VERSION BINARIES OUT [deb|rpm]
#
# BINARIES holds wemanageit-agent-linux-amd64, -arm64 and -arm, with their
# SHA256SUMS. Needs dpkg-deb for .deb and rpmbuild for .rpm.
# SOURCE_DATE_EPOCH, when set, makes the packages reproducible.
set -eu
[ $# -ge 3 ] || { echo "usage: $0 VERSION BINARIES OUT [deb|rpm]" >&2; exit 2; }
version=$1 kinds=${4:-deb rpm}
binaries=$(cd "$2" && pwd)
mkdir -p "$3"
out=$(cd "$3" && pwd)
here=$(cd "$(dirname "$0")/.." && pwd)
case $version in
*[!0-9.]* | '' | .* | *.) echo "VERSION must be a release's version such as 1.4.2" >&2; exit 2 ;;
esac
umask 022
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git -C "$here" log -1 --format=%ct 2>/dev/null || date +%s)}"

tree() { # ARCH DIR
	bin=$binaries/wemanageit-agent-linux-$1
	[ -f "$bin" ] || { echo "$bin is missing" >&2; exit 1; }
	(cd "$binaries" && grep -E " [ *]?wemanageit-agent-linux-$1\$" SHA256SUMS | sha256sum -c - >/dev/null 2>&1) || {
		echo "$bin does not match its checksum" >&2
		exit 1
	}
	install -d "$2/usr/lib/wemanageit-agent" "$2/usr/lib/systemd/system" "$2/usr/sbin" "$2/usr/share/doc/wemanageit-agent"
	install -m 0755 "$bin" "$2/usr/lib/wemanageit-agent/wemanageit-agent"
	install -m 0755 "$here/deploy/packages/agent/agent-files.sh" "$2/usr/lib/wemanageit-agent/agent-files.sh"
	install -m 0755 "$here/deploy/packages/agent/wemanageit-agent-setup" "$2/usr/sbin/wemanageit-agent-setup"
	install -m 0644 "$here/deploy/wemanageit-agent.service" "$2/usr/lib/systemd/system/wemanageit-agent.service"
	install -m 0644 "$here/LICENSE" "$2/usr/share/doc/wemanageit-agent/copyright"
}

deb() { # ARCH DEBARCH
	d=$work/deb-$2
	tree "$1" "$d"
	mkdir "$d/DEBIAN"
	cat >"$d/DEBIAN/control" <<EOF
Package: wemanageit-agent
Version: $version
Architecture: $2
Maintainer: The WeManageIt project <noreply@example.com>
Installed-Size: $(du -sk "$d/usr" | cut -f1)
Depends: systemd
Recommends: openssl
Section: admin
Priority: optional
Description: WeManageIt outbound server agent
 Connects this server to a WeManageIt Core over outbound HTTPS. After
 installing it, run wemanageit-agent-setup.
EOF
	(cd "$d" && find usr -type f -exec md5sum {} + | LC_ALL=C sort -k 2 >DEBIAN/md5sums)
	cat >"$d/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
[ "$1" != configure ] || /usr/lib/wemanageit-agent/agent-files.sh install
EOF
	cat >"$d/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
[ "$1" != remove ] || /usr/lib/wemanageit-agent/agent-files.sh stop
EOF
	# postrm runs without the package's files, so it carries its own copy.
	{
		echo '#!/bin/sh'
		echo 'case $1 in remove | purge) ;; *) exit 0 ;; esac'
		sed 1d "$here/deploy/packages/agent/agent-files.sh"
	} >"$d/DEBIAN/postrm"
	chmod 0755 "$d/DEBIAN/postinst" "$d/DEBIAN/prerm" "$d/DEBIAN/postrm"
	dpkg-deb --root-owner-group -Zxz --build "$d" "$out/wemanageit-agent_${version}_$2.deb" >/dev/null
	echo "wemanageit-agent_${version}_$2.deb"
}

rpm_package() { # ARCH RPMARCH
	t=$work/rpm-$2
	tree "$1" "$t/tree"
	rpmbuild -bb --quiet --target "$2" \
		--define "_topdir $t/build" --define "_rpmdir $out" --define '_rpmfilename %%{NAME}-%%{VERSION}-%%{RELEASE}.%%{ARCH}.rpm' \
		--define "agent_version $version" --define "agent_tree $t/tree" \
		--define 'use_source_date_epoch_as_buildtime 1' --define 'clamp_mtime_to_source_date_epoch 1' --define '_buildhost localhost' \
		"$here/deploy/packages/agent/wemanageit-agent.spec"
	echo "wemanageit-agent-$version-1.$2.rpm"
}

for kind in $kinds; do
	case $kind in
	deb)
		deb amd64 amd64
		deb arm64 arm64
		deb arm armhf
		;;
	rpm)
		rpm_package amd64 x86_64
		rpm_package arm64 aarch64
		rpm_package arm armv7hl
		;;
	*) echo "unknown package kind $kind" >&2; exit 2 ;;
	esac
done
