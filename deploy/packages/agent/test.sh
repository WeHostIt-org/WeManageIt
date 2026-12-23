#!/bin/sh
# Tests of the agent packages' scripts under a temporary directory, with
# stand-ins for systemctl and the agent. With dpkg-deb (and rpmbuild), it
# also builds the packages and checks what is in them. Run it on Linux:
#   sh deploy/packages/agent/test.sh
set -eu
here=$(cd "$(dirname "$0")/../../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0 passed=0
ok() { passed=$((passed + 1)); }
bad() { failed=$((failed + 1)); printf 'FAIL %s\n' "$*"; [ ! -f "$work/out" ] || sed 's/^/     | /' "$work/out"; }
expect() { what=$1; shift; if "$@"; then ok; else bad "$what"; fi; }
says() { grep -qF -- "$1" "$work/out"; }
mode() { [ "$(stat -c %a "$1")" = "$2" ]; }

root=$work/root
export STUB_ROOT="$root" STUB_STATE="$work/state"
# The shipped scripts take no paths from the environment: the tests run copies.
for f in agent-files.sh wemanageit-agent-setup; do
	sed -e "s#^root=''\$#root='$root'#" -e 's#^settle=5$#settle=0#' -e 's#^tries=60$#tries=1#' -e "s#^admin=0\$#admin=$(id -u)#" "$here/deploy/packages/agent/$f" >"$work/$f"
	grep -qx "root='$root'" "$work/$f" || { echo "$f has no root to replace" >&2; exit 1; }
done
mkdir -p "$work/bin" "$work/state" "$root/usr/lib/wemanageit-agent" "$root/var/lib/wemanageit-agent"
cat >"$work/bin/systemctl" <<'STUB'
#!/bin/sh
echo "$*" >>"$STUB_STATE/calls"
case $1 in
is-active) [ -f "$STUB_STATE/active" ] && ! grep -q broken "$STUB_ROOT/usr/local/bin/wemanageit-agent" ;;
restart) [ ! -f "$STUB_STATE/enrols" ] || echo '{}' >"$STUB_ROOT/var/lib/wemanageit-agent/identity.json" ;;
esac
STUB
chmod +x "$work/bin/systemctl"
PATH=$work/bin:$PATH
agent() { printf '#!/bin/sh\n# %s\necho %s\n' "${3:-}" "$2" >"$1"; chmod +x "$1"; }
files() { sh "$work/agent-files.sh" "$@" >"$work/out" 2>&1; }
setup() { sh "$work/wemanageit-agent-setup" "$@" >"$work/out" 2>&1; }
runs() { [ "$("$root/usr/local/bin/wemanageit-agent" -version)" = "$1" ]; }
package=$root/usr/lib/wemanageit-agent/wemanageit-agent

agent "$package" 1.9.0
expect "first install" files install
expect "says what is next" says wemanageit-agent-setup
expect "1.9.0 is installed" runs 1.9.0

# Setup.
two='x
X=1'
if echo k | setup --core http://core.example.com; then bad "plain HTTP"; else ok; fi
if echo k | setup --core "https://core.example.com$two"; then bad "a second line in --core"; else ok; fi
if echo k | setup --core https://core.example.com --name "$two"; then bad "a second line in --name"; else ok; fi
if echo k | setup --core https://core.example.com --ca-fingerprint abc; then bad "a short fingerprint"; else ok; fi
if setup --core https://core.example.com </dev/null; then bad "no key"; else expect "no key" says "onboarding key is missing"; fi
if echo secret-key | setup --core https://core.example.com --name 'web "1"'; then bad "not connected"; else expect "not connected" says "has not connected yet"; fi
expect "the key's mode" mode "$root/etc/wemanageit/enrollment.key" 600
expect "agent.env's mode" mode "$root/etc/wemanageit/agent.env" 600
expect "the name is quoted" grep -qxF 'WMI_NAME="web \"1\""' "$root/etc/wemanageit/agent.env"
expect "Docker is restricted" grep -qx WMI_DOCKER_RESTRICTED=true "$root/etc/wemanageit/agent.env"
if says secret-key || grep -q secret-key "$work/state/calls"; then bad "the key was shown"; else ok; fi
: >"$work/state/enrols"
echo secret-key >"$work/key"
expect "connect" setup --core https://core.example.com/ <"$work/key"
[ ! -e "$root/etc/wemanageit/enrollment.key" ] || bad "the key stays after enrolment"
if echo k | setup --core https://core.example.com; then bad "connected twice"; else expect "connected twice" says "already connected"; fi

# Upgrades.
: >"$work/state/active"
agent "$package" 1.10.0
expect "upgrade" files install
expect "1.10.0 is installed" runs 1.10.0
agent "$package" 1.9.5
expect "an older package" files install
expect "the newer agent stays" runs 1.10.0
agent "$package" 1.11.0 broken
if files install; then bad "a broken agent"; else expect "a broken agent" says "1.10.0 is back"; fi
expect "1.10.0 is back" runs 1.10.0

# Removal.
expect "remove" files remove
[ ! -e "$root/usr/local/bin/wemanageit-agent" ] || bad "the agent is left"
expect "the identity stays" test -s "$root/var/lib/wemanageit-agent/identity.json"
mkdir -p "$root/var/lib/wemanageit-agent/projects/shop"
expect "purge" files purge
[ ! -e "$root/etc/wemanageit" ] && [ ! -e "$root/var/lib/wemanageit-agent/identity.json" ] || bad "purge left a secret"
expect "Stacks' files stay" test -d "$root/var/lib/wemanageit-agent/projects/shop"

mkdir "$work/binaries"
for a in amd64 arm64 arm; do agent "$work/binaries/wemanageit-agent-linux-$a" 1.4.2 "$a"; done
(cd "$work/binaries" && sha256sum wemanageit-agent-* >SHA256SUMS)
build() { sh "$here/scripts/package-agent.sh" 1.4.2 "$work/binaries" "$@" >"$work/out" 2>&1; }
if command -v dpkg-deb >/dev/null 2>&1; then
	expect "build the .deb packages" build "$work/packages" deb
	for a in amd64 arm64 armhf; do
		p=$work/packages/wemanageit-agent_1.4.2_$a.deb
		expect "$a: its version" test "$(dpkg-deb -f "$p" Version)$(dpkg-deb -f "$p" Architecture)" = "1.4.2$a"
		dpkg-deb -c "$p" >"$work/out"
		if awk '$2 != "root/root" || $1 ~ /^.....w/ || $1 ~ /^........w/ || $1 ~ /s/ { bad = 1 } END { exit !bad }' "$work/out"; then bad "$a: an owner or a mode"; else ok; fi
		expect "$a: the unit" says ./usr/lib/systemd/system/wemanageit-agent.service
	done
	mkdir "$work/control"
	dpkg-deb -e "$work/packages/wemanageit-agent_1.4.2_amd64.deb" "$work/control"
	for f in postinst prerm postrm; do expect "$f" sh -n "$work/control/$f"; done
	expect "postrm on an upgrade" sh "$work/control/postrm" upgrade
	echo changed >>"$work/binaries/wemanageit-agent-linux-arm64"
	if build "$work/other" deb; then bad "a changed binary"; else expect "a changed binary" says "does not match its checksum"; fi
	(cd "$work/binaries" && sha256sum wemanageit-agent-* >SHA256SUMS)
else
	echo "dpkg-deb is not installed: the .deb packages were not built"
fi
if command -v rpmbuild >/dev/null 2>&1; then
	expect "build the .rpm packages" build "$work/packages" rpm
	for a in x86_64 aarch64 armv7hl; do
		p=$work/packages/wemanageit-agent-1.4.2-1.$a.rpm
		expect "$a: its version" test "$(rpm -qp --qf '%{VERSION}%{ARCH}' "$p" 2>/dev/null)" = "1.4.2$a"
	done
else
	echo "rpmbuild is not installed: the .rpm packages were not built"
fi
echo "$passed passed, $failed failed"
[ "$failed" = 0 ]
