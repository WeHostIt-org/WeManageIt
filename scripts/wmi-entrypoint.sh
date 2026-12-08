#!/bin/sh
# The server image's entrypoint (/usr/local/bin/wmi-entrypoint, under tini).
#
# Core runs as wmi (uid and gid 10001), never as root. Started as root (the
# Compose file, in-app upgrades), this:
#   1. hands /data to wmi when it still belongs to root from an older image;
#   2. gives wmi its own copy of each secret file Core reads that wmi cannot
#      read, such as a Compose file secret owned by root with mode 0600;
#   3. adds wmi to the group of the mounted Docker socket (or DOCKER_GID);
#   4. drops to wmi.
# Started as another user (Kubernetes, `--user`), it runs Core directly.
# WMI_RUN_AS_ROOT=true keeps root, for engines whose socket a group cannot
# open. See docs/security/04-release-integrity.md.
#
# internal/platform/entrypoint_test.go runs this script with stubbed id,
# su-exec, stat, chown and addgroup.
set -eu
if [ "$(id -u)" != 0 ] || [ "${WMI_RUN_AS_ROOT:-}" = true ]; then
	exec "$@"
fi
data=${DATA_DIR:-/data}
if [ -d "$data" ] && [ "$(stat -c %u "$data")" != 10001 ]; then
	echo "Giving $data to the wmi user (uid 10001); Core no longer runs as root." >&2
	chown -R 10001:10001 "$data"
fi

# Secret files. A Compose file secret, or any other file bind-mounted from
# the host, keeps the host file's owner and mode: usually root and 0600, which
# wmi cannot read. The host file is never chmod-ed or chown-ed here: it is the
# same file other containers read (the db service reads db_password as the
# postgres user), and on a read-only mount or a Docker secret it cannot change
# anyway. Instead wmi gets a private copy, on a tmpfs so it never reaches a
# disk, in a directory only wmi can open, and the variable points to it.
# Copies do not follow later changes to the original (TLS_CERT_FILE and
# TLS_KEY_FILE are otherwise reloaded when they change): to keep that, make
# the files readable by uid 10001.
secrets=${WMI_SECRETS_DIR:-}
if [ -z "$secrets" ]; then
	secrets=/run/wmi-secrets
	# /run is part of the container's writable layer; /dev/shm is a tmpfs in
	# Docker and Kubernetes.
	if awk '$2 == "/dev/shm" && $3 == "tmpfs" { found = 1 } END { exit !found }' /proc/mounts 2>/dev/null; then
		secrets=/dev/shm/wmi-secrets
	fi
fi
private() {
	var=$1 file=$2
	if [ -z "$file" ] || [ ! -f "$file" ] || su-exec wmi test -r "$file"; then
		return 0
	fi
	if ! mkdir -p "$secrets" || ! chmod 0700 "$secrets" || ! chown 10001:10001 "$secrets"; then
		echo "Cannot create $secrets for a copy of $var; Core will not be able to read $file." >&2
		return 0
	fi
	copy=$secrets/$var
	rm -f "$copy"
	# chmod before chown: once the copy belongs to wmi, changing its mode
	# would need CAP_FOWNER.
	if (umask 077 && cp "$file" "$copy") && chmod 0400 "$copy" && chown 10001:10001 "$copy"; then
		echo "The wmi user (uid 10001) cannot read $var ($file); Core reads a private copy at $copy." >&2
		export "$var=$copy"
	else
		rm -f "$copy"
		echo "Cannot copy $var ($file) for the wmi user (uid 10001); Core will not be able to read it." >&2
	fi
}
# Every environment variable that names a file Core or the wmi CLI reads.
# DATABASE_PASSWORD_FILE defaults to /run/secrets/db_password when
# DATABASE_URL is not set (internal/platform/database.go).
password_file=${DATABASE_PASSWORD_FILE:-}
if [ -z "$password_file" ] && [ -z "${DATABASE_URL:-}" ]; then
	password_file=/run/secrets/db_password
fi
private DATABASE_PASSWORD_FILE "$password_file"
private DATABASE_SSLROOTCERT "${DATABASE_SSLROOTCERT:-}"
private VALKEY_PASSWORD_FILE "${VALKEY_PASSWORD_FILE:-}"
private VALKEY_TLS_CA_FILE "${VALKEY_TLS_CA_FILE:-}"
private MASTER_KEY_FILE "${MASTER_KEY_FILE:-}"
private TLS_CERT_FILE "${TLS_CERT_FILE:-}"
private TLS_KEY_FILE "${TLS_KEY_FILE:-}"
private WMI_CA_FILE "${WMI_CA_FILE:-}"
private WMI_ENV_FILE "${WMI_ENV_FILE:-}"
private RUNNER_TOKEN_FILE "${RUNNER_TOKEN_FILE:-}"
# Core writes its authority for the bundled runner into this volume; a new
# named volume belongs to root.
if [ -n "${RUNNER_TRUST_DIR:-}" ] && [ -d "$RUNNER_TRUST_DIR" ] && [ "$(stat -c %u "$RUNNER_TRUST_DIR")" != 10001 ]; then
	chown 10001:10001 "$RUNNER_TRUST_DIR"
fi

join() {
	case " $(id -G wmi) " in *" $1 "*) return ;; esac
	name=$(awk -F: -v gid="$1" '$3 == gid { print $1; exit }' /etc/group)
	if [ -z "$name" ]; then
		name=docker$1
		addgroup -g "$1" "$name"
	fi
	addgroup wmi "$name"
}
for socket in ${DOCKER_SOCKET:-} /var/run/docker.sock /run/docker.sock /var/run/podman.sock /run/podman/podman.sock; do
	if [ -S "$socket" ]; then
		join "$(stat -c %g "$socket")"
	fi
done
if [ -n "${DOCKER_GID:-}" ]; then
	join "$DOCKER_GID"
fi
exec su-exec wmi "$@"
