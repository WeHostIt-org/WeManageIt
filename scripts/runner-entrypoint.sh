#!/bin/sh
# The runner image's entrypoint (/usr/local/bin/runner-entrypoint, under
# tini). The runner works as the unprivileged runner user (uid 10002).
# Started as root (the Compose file), this:
#   1. waits for the token file, which Core writes into the shared
#      runner-trust volume on its first start, and gives runner its own copy
#      when it cannot read it (Core's file belongs to Core's user, mode
#      0600), on a tmpfs;
#   2. hands its state directory (the worker's own secret, run directories)
#      to runner;
#   3. drops to runner.
# Started as another user, it runs the worker directly.
set -eu
if [ "$(id -u)" != 0 ]; then
	exec "$@"
fi
state=${WMI_WORKER_DIR:-/var/lib/wmi-runner/runs}
home=${HOME:-/var/lib/wmi-runner}
mkdir -p "$state" "$home"
chown -R 10002:10002 "$home" "$state"
chmod 0700 "$home"
file=${WMI_WORKER_TOKEN_FILE:-}
if [ -n "$file" ] && [ ! -s "$file" ]; then
	echo "Waiting for Core to write the runner's token to $file" >&2
	while [ ! -s "$file" ]; do
		sleep 2
	done
fi
if [ -n "$file" ] && [ -f "$file" ] && ! su-exec runner test -r "$file"; then
	dir=/run/wmi-runner
	if awk '$2 == "/dev/shm" && $3 == "tmpfs" { found = 1 } END { exit !found }' /proc/mounts 2>/dev/null; then
		dir=/dev/shm/wmi-runner
	fi
	mkdir -p "$dir" && chmod 0700 "$dir" && chown 10002:10002 "$dir"
	copy=$dir/token
	rm -f "$copy"
	(umask 077 && cp "$file" "$copy") && chmod 0400 "$copy" && chown 10002:10002 "$copy"
	export WMI_WORKER_TOKEN_FILE="$copy"
fi
exec su-exec runner "$@"
