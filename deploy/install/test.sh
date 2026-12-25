#!/bin/sh
# Tests of install.sh with a stand-in for Docker: no engine, no network and
# nothing outside a temporary directory. Run it on Linux:
#   sh deploy/install/test.sh
set -eu
here=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0 passed=0
ok() { passed=$((passed + 1)); }
bad() { failed=$((failed + 1)); printf 'FAIL %s\n' "$*"; [ ! -f "$work/out" ] || sed 's/^/     | /' "$work/out"; }

digest() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
for i in server runner agent wemonitorit weobserveit wesecureit werecoverit; do
	echo "$i sha256:$(digest "$i")"
done >"$work/digests"
sh "$here/scripts/package-installer.sh" 1.2.3 registry.example.com/wemanageit "$work/digests" "$work/r1" >/dev/null
sh "$here/scripts/package-installer.sh" 1.3.0 registry.example.com/wemanageit "$work/digests" "$work/r2" >/dev/null
(cd "$work/r1" && sha256sum -c wemanageit-install.sh.sha256 >/dev/null)
# The shipped file takes nothing from the environment, so the tests run a copy
# with other fixed values: this user for root, and a /proc of their own.
patched() {
	sed -e "s#^ROOT=''\$#ROOT='$work/root'#" -e "s#^OWNER=0\$#OWNER=$(id -u)#" -e 's#^READY_TRIES=60$#READY_TRIES=1#' "$1" >"$1.test"
	[ "$(cmp -l "$1" "$1.test" 2>/dev/null | wc -l)" -gt 0 ] && mv "$1.test" "$1"
}
patched "$work/r1/wemanageit-install.sh"
patched "$work/r2/wemanageit-install.sh"

# The stand-in: records what it is asked, and answers as told by files.
mkdir -p "$work/bin" "$work/state" "$work/root/proc/net"
cat >"$work/bin/docker" <<'STUB'
#!/bin/sh
state=${STUB_STATE:?}
echo "$*" >>"$state/calls"
case "$*" in
"version --format"*) cat "$state/engine" 2>/dev/null || echo 28.0.1 ;;
"info --format"*) echo / ;;
"compose version --short") cat "$state/compose" 2>/dev/null || echo v2.40.0 ;;
*" exec -T app wmi admin database backup --out -") [ ! -f "$state/no-backup" ] && echo snapshot || exit 1 ;;
*" exec -T app sh -c "*) [ ! -f "$state/not-ready" ] ;;
*" logs --no-color app") echo 'app-1  | level=WARN msg="First-run setup token (required only once): 0123456789abcdef0123456789abcdef0123456789abcdef"' ;;
*" app check-upgrade")
	[ ! -f "$state/interrupt" ] || { kill -TERM "$PPID"; sleep 1; }
	[ ! -f "$state/no-trial" ] ;;
esac
STUB
printf '#!/bin/sh\necho yes\n' >"$work/bin/timedatectl"
printf '#!/bin/sh\n[ "$2" != missing.example.com ]\n' >"$work/bin/getent"
cat >"$work/bin/df" <<'STUB'
#!/bin/sh
echo "Filesystem 1024-blocks Used Available Capacity Mounted"
echo "x 1 1 $(cat "$STUB_STATE/free" 2>/dev/null || echo 90000000) 1% /"
STUB
chmod +x "$work/bin/"*
export STUB_STATE="$work/state"
PATH=$work/bin:$PATH
echo 'MemTotal: 8000000 kB' >"$work/root/proc/meminfo"
printf 'header\n' >"$work/root/proc/net/tcp"

# In a session of its own there is no terminal, as in a cron job or a pipeline.
r1() { setsid -w sh "$work/r1/wemanageit-install.sh" "$@" >"$work/out" 2>&1 </dev/null; }
r2() { setsid -w sh "$work/r2/wemanageit-install.sh" "$@" >"$work/out" 2>&1 </dev/null; }
says() { grep -qF -- "$1" "$work/out"; }
# expect WHAT COMMAND...: the command must succeed.
expect() {
	what=$1
	shift
	if "$@"; then ok; else bad "$what"; fi
}
mode() { [ "$(stat -c %a "$1")" = "$2" ]; }
dir=$work/target/wmi
mkdir -p "$work/target"

# Pre-flight failures say what is wrong and what to do, and change nothing.
preflight() {
	what=$1 message=$2
	if r1 install --dir "$dir" --yes; then
		bad "$what: went on"
	elif says "$message" && says "Nothing was changed"; then
		ok
	else
		bad "$what: no \"$message\""
	fi
	[ ! -e "$dir" ] || bad "$what: made $dir"
}
echo 20.10.7 >"$work/state/engine"
preflight "old engine" "Docker Engine 20.10.7 is too old"
rm "$work/state/engine"
echo 2.3.0 >"$work/state/compose"
preflight "old compose" "Docker Compose 2.3.0 is too old"
rm "$work/state/compose"
echo 1000000 >"$work/state/free"
preflight "no disk" "at least 5 GB is needed"
rm "$work/state/free"
echo 'MemTotal: 900000 kB' >"$work/root/proc/meminfo"
preflight "no memory" "at least 2 GB is needed"
echo 'MemTotal: 8000000 kB' >"$work/root/proc/meminfo"
# 9387 is 24AB.
printf 'header\n   0: 00000000:24AB 00000000:0000 0A\n' >"$work/root/proc/net/tcp"
preflight "port in use" "Port 9387 is already in use"
expect "another port" r1 check --port 9443
# 2222 is 08AE.
printf 'header\n   0: 00000000:08AE 00000000:0000 0A\n' >"$work/root/proc/net/tcp"
preflight "SFTP port in use" "Port 2222, for File Sharing over SFTP, is already in use"
expect "another SFTP port" r1 check --sftp-port 2223
expect "no SFTP in the apps" r1 check --edition status
printf 'header\n' >"$work/root/proc/net/tcp"
mv "$work/bin/docker" "$work/docker.off"
if ! command -v docker >/dev/null 2>&1; then preflight "no docker" "Docker is not installed"; fi
mv "$work/docker.off" "$work/bin/docker"
expect "check with an unknown name" r1 check --hostnames missing.example.com
expect "unresolved name" says "missing.example.com does not resolve"

# Bad options are refused before anything runs.
refused() {
	if r1 install --yes --dir "$dir" "$@"; then bad "accepted $*"; else ok; fi
	[ ! -e "$dir" ] || bad "$*: made $dir"
}
refused --dir relative
refused --dir /etc
refused --dir "/srv/a/.""./b"
refused --port 70000
refused --port x
refused --sftp-port 0
refused --edition other
refused --hostnames 'a;b'
refused --hostnames 'a$(id)'
refused --version latest
refused --listen everywhere
refused --listen 192.0.2
refused --listen '1.2.3.4:80'
refused --listen '[::1;x]'
refused --keep-backups 0
refused --keep-backups x

# A directory somebody else can change is refused, for every command.
mkdir "$work/shared" "$work/real"
chmod 0777 "$work/shared"
untrusted() {
	what=$1 message=$2
	shift 2
	if r1 install --yes "$@"; then bad "$what: went on"; elif says "$message"; then ok; else bad "$what: no \"$message\""; fi
}
untrusted "a shared directory" "everyone can write to" --dir "$work/shared"
untrusted "a directory in a shared one" "everyone can write to" --dir "$work/shared/wmi"
ln -s "$work/real" "$work/link"
untrusted "a link" "is a link" --dir "$work/link"
[ -z "$(ls -A "$work/shared")$(ls -A "$work/real")" ] || bad "an untrusted directory was written to"
if [ "$(id -u)" = 0 ]; then
	chown 12345 "$work/real"
	untrusted "somebody's directory" "belongs to another user" --dir "$work/real"
fi
if r1 install --dir "$dir"; then bad "installed without asking"; else expect "word about --yes" says "--yes"; fi

# A fresh install.
expect "install" r1 install --dir "$dir" --yes --hostnames wmi.example.com,192.0.2.5 --port 9443
if says 0123456789abcdef; then bad "the setup token is in the log"; else expect "how to read the setup token" says "docker compose logs app"; fi
expect "this host only" grep -qx 'WMI_BIND=127.0.0.1' "$dir/.env"
if grep -v '^ *#' "$dir/compose.yaml" | grep -q docker.sock; then bad "the Docker socket without being asked"; else ok; fi
if grep -E '^ *- "?[^ ]*:[0-9]+"?$' "$dir/compose.yaml" | grep -vq 'WMI_BIND'; then bad "a port is published everywhere"; else ok; fi
expect "the address" says "https://wmi.example.com:9443"
expect "db_password's mode" mode "$dir/.secrets/db_password" 600
expect ".secrets' mode" mode "$dir/.secrets" 700
expect ".env's mode" mode "$dir/.env" 600
[ "$(wc -c <"$dir/.secrets/db_password")" -eq 64 ] || bad "the password's length"
if cmp -s "$dir/.secrets/db_password" "$dir/.secrets/valkey_password"; then bad "the passwords are the same"; else ok; fi
if grep -qF "$(cat "$dir/.secrets/db_password")" "$work/out" "$work/state/calls" "$dir/.env"; then bad "a password was shown"; else ok; fi
expect "the image is pinned by digest" grep -q "^WMI_SERVER_IMAGE=registry.example.com/wemanageit/server:1.2.3@sha256:$(digest server)\$" "$dir/.env"

# On a terminal the token is shown there, once, and not on standard output.
if command -v script >/dev/null 2>&1; then
	t=$work/target/terminal
	script -qec "sh '$work/r1/wemanageit-install.sh' install --dir '$t' --yes --listen 192.0.2.5 --docker-socket >'$work/out'" "$work/terminal" >/dev/null 2>&1 </dev/null || bad "install on a terminal"
	expect "the setup token on the terminal" grep -q 0123456789abcdef "$work/terminal"
	if says 0123456789abcdef; then bad "the setup token on standard output"; else ok; fi
	expect "the warning about the socket" says "as much as root on this host"
	expect "the address" grep -qx 'WMI_BIND=192.0.2.5' "$t/.env"
	expect "Core's Docker socket" grep -q '^ *- /var/run/docker.sock:/var/run/docker.sock$' "$t/compose.yaml"
	expect "taking the socket away" r1 install --dir "$t" --yes --no-docker-socket
	if grep -v '^ *#' "$t/compose.yaml" | grep -q docker.sock; then bad "the Docker socket stays"; else ok; fi
	expect "the address stays" grep -qx 'WMI_BIND=192.0.2.5' "$t/.env"
else
	echo "script is not installed: the token on a terminal was not tried"
fi

# Again: nothing changes.
cp "$dir/.secrets/db_password" "$work/password"
cp "$dir/.env" "$work/env"
expect "install again" r1 install --dir "$dir" --yes
expect "the same password" cmp -s "$work/password" "$dir/.secrets/db_password"
expect "the same settings" cmp -s "$work/env" "$dir/.env"
if r2 install --dir "$dir" --yes; then bad "install upgraded"; else expect "install over another version" says "use the upgrade command"; fi

# Upgrades: stopped by a failed trial or backup, with everything as it was.
echo "EXTRA=kept" >>"$dir/.env"
cp "$dir/.env" "$work/env"
: >"$work/state/no-trial"
if r2 upgrade --dir "$dir" --yes; then bad "upgraded after a failed trial"; else expect "failed trial" says "Your installation was not changed"; fi
expect "settings after a failed trial" cmp -s "$work/env" "$dir/.env"
rm "$work/state/no-trial"
# Stopped in the middle of the trial: the copy of the database goes.
: >"$work/state/interrupt"
: >"$work/state/calls"
if r2 upgrade --dir "$dir" --yes; then bad "went on after a signal"; else ok; fi
rm "$work/state/interrupt"
expect "the copy is dropped" test "$(grep -c 'dropdb --if-exists --force wemanageit_trial$' "$work/state/calls")" -ge 1
expect "sample data stays out of the copy" grep -q 'exclude-schema="\*_sample"' "$work/state/calls"
expect "settings after a signal" cmp -s "$work/env" "$dir/.env"
: >"$work/state/no-backup"
if r2 upgrade --dir "$dir" --yes; then bad "upgraded without a backup"; else expect "failed backup" says "the backup failed"; fi
expect "settings after a failed backup" cmp -s "$work/env" "$dir/.env"
rm "$work/state/no-backup"
[ -z "$(ls -A "$dir/before-upgrade")" ] || bad "a failed backup is left"
mkdir -p "$dir/before-upgrade"
for old in 20200101-000000 20200102-000000 20200103-000000; do
	for f in sql.gz env compose.yaml; do echo old >"$dir/before-upgrade/$old.$f"; done
done
expect "upgrade" r2 upgrade --dir "$dir" --yes --keep-backups 2
[ ! -e "$dir/before-upgrade/20200102-000000.sql.gz" ] && [ ! -e "$dir/before-upgrade/20200101-000000.env" ] || bad "old backups stay"
expect "the newest backups stay" test -s "$dir/before-upgrade/20200103-000000.sql.gz"
expect "the new version" grep -q '^WMI_VERSION=1.3.0$' "$dir/.env"
expect "settings added by hand" grep -q '^EXTRA=kept$' "$dir/.env"
stamp=$(cat "$dir/before-upgrade/latest")
[ "$(cat "$dir/before-upgrade/$stamp.sql.gz")" = snapshot ] || bad "the backup before the upgrade"
expect "the backup's mode" mode "$dir/before-upgrade/$stamp.sql.gz" 600
expect "upgrade to the same version" r2 upgrade --dir "$dir" --yes
expect "nothing to do" says "already installed"

# And back.
expect "rollback" r2 rollback --dir "$dir" --yes
expect "settings after going back" cmp -s "$work/env" "$dir/.env"
expect "the data goes back" grep -q 'admin database restore /restore.sql.gz --yes' "$work/state/calls"
if r2 rollback --dir "$dir" --yes; then bad "rolled back twice"; else expect "second rollback" says "no upgrade to go back from"; fi

# Uninstall keeps the data unless told, and then leaves no secret behind.
expect "uninstall" r1 uninstall --dir "$dir" --yes
expect "the passwords stay" test -s "$dir/.secrets/db_password"
echo mine >"$dir/notes.txt"
expect "uninstall --remove-data" r1 uninstall --dir "$dir" --yes --remove-data
for f in .secrets .env compose.yaml before-upgrade; do
	[ ! -e "$dir/$f" ] || bad "$f is left"
done
expect "files of others stay" grep -q mine "$dir/notes.txt"

# Every edition. Only an agent, which is not started by itself, has the socket.
for e in full status observe vulnerabilities backup; do
	d=$work/target/$e
	expect "edition $e" r1 install --dir "$d" --edition "$e" --yes
	if sed -n '/^  app:/,/^  [a-z]*:$/p' "$d/compose.yaml" | sed 1d | grep -v '^ *#' | grep -q docker.sock; then bad "edition $e has the Docker socket"; else ok; fi
	if grep -E '^ *image:' "$d/compose.yaml" | grep -Eqv 'WMI_(SERVER|RUNNER|AGENT)_IMAGE|@sha256:'; then bad "edition $e has an unpinned image"; else ok; fi
done

# From a checkout, nothing is assumed about where the images are.
cp "$here/deploy/install/install.sh" "$work/checkout.sh"
patched "$work/checkout.sh"
if sh "$work/checkout.sh" install --dir "$work/target/x" --yes >"$work/out" 2>&1 </dev/null; then
	bad "no registry"
else
	expect "no registry" says "--registry is needed"
fi

echo "$passed passed, $failed failed"
[ "$failed" = 0 ]
