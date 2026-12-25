#!/bin/sh
# Tests of wemanageit-lxc.sh with stand-ins for Proxmox VE's commands:
#   sh deploy/proxmox/test.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0 passed=0
ok() { passed=$((passed + 1)); }
bad() { failed=$((failed + 1)); printf 'FAIL %s\n' "$*"; sed 's/^/     | /' "$work/out"; }
expect() { what=$1; shift; if "$@"; then ok; else bad "$what"; fi; }
says() { grep -qF -- "$1" "$work/out"; }
called() { grep -qF -- "$1" "$work/calls"; }

mkdir "$work/bin"
cat >"$work/bin/pct" <<'STUB'
#!/bin/sh
echo "pct $*" >>"$STUB/calls"
case "$1 $2" in
"status 100") exit 0 ;;
status*) exit 2 ;;
esac
STUB
cat >"$work/bin/pveam" <<'STUB'
#!/bin/sh
echo "pveam $*" >>"$STUB/calls"
case $1 in available) echo "system debian-13-standard_13.1-2_amd64.tar.zst" ;; esac
STUB
printf '#!/bin/sh\necho 123\n' >"$work/bin/pvesh"
printf '#!/bin/sh\n[ "$3" != missing ]\n' >"$work/bin/pvesm"
chmod +x "$work/bin/"*
printf '#!/bin/sh\necho 0\n' >"$work/bin/id"
chmod +x "$work/bin/id"
export STUB="$work"
PATH=$work/bin:$PATH
echo 'echo hello' >"$work/wemanageit-install.sh"
(cd "$work" && sha256sum wemanageit-install.sh >wemanageit-install.sh.sha256)
lxc() { : >"$work/calls"; sh "$here/wemanageit-lxc.sh" --installer "$work/wemanageit-install.sh" "$@" >"$work/out" 2>&1 </dev/null; }
refused() {
	message=$1
	shift
	if lxc "$@"; then bad "accepted $*"; elif says "$message" && ! grep -Eq 'pct (create|start)|pveam download' "$work/calls"; then ok; else bad "$* (wanted: $message)"; fi
}

refused "run again with --yes"
refused "exists already" --yes --id 100
refused "no storage called missing" --yes --storage missing
refused "must be a number" --yes --memory lots
refused "at least 2048" --yes --memory 512
refused "not allowed" --yes --name 'a;b'
refused "needs its network" --yes --ip 192.0.2.10
refused "not allowed" --yes --hostnames 'a b'
refused "--listen is not an address" --yes --listen 'a;b'
expect "a dry run" lxc --dry-run
if grep -Eq 'pct (create|start|exec|push)' "$work/calls"; then bad "a dry run changed something"; else ok; fi
expect "install" lxc --yes --ip 192.0.2.10/24 --gateway 192.0.2.1 --edition status --hostnames status.example.com
expect "the template" called "pveam download local debian-13-standard_13.1-2_amd64.tar.zst"
expect "unprivileged" called "--unprivileged 1"
expect "the address" called "ip=192.0.2.10/24,gw=192.0.2.1"
expect "the installer" called "sh /root/wemanageit-install.sh install --yes --edition status --listen 0.0.0.0 --hostnames status.example.com"
echo changed >>"$work/wemanageit-install.sh"
refused "does not match its checksum" --yes
echo "$passed passed, $failed failed"
[ "$failed" = 0 ]
