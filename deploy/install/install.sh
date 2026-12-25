#!/bin/sh
# WeManageIt installer: Core, PostgreSQL and Valkey on one Linux host with
# Docker Compose. Docs: docs/INSTALL.md.
#
#   sh install.sh check                  look at this host and change nothing
#   sudo sh install.sh install           install, or finish an interrupted install
#   sudo sh install.sh upgrade           upgrade to this installer's version
#   sudo sh install.sh rollback          go back to what ran before the last upgrade
#   sudo sh install.sh status            what runs, and whether it is healthy
#   sudo sh install.sh uninstall         stop and remove it, keeping the data
#
# Options:
#   --dir DIR           where the files live (default /opt/wemanageit)
#   --edition NAME      full (default), status, observe, vulnerabilities or backup
#   --hostnames NAMES   comma-separated names and addresses people will use
#   --acme-domain NAME  get a certificate from Let's Encrypt for this name
#   --acme-email EMAIL  the contact address Let's Encrypt asks for
#   --port PORT         HTTPS port on this host (default 9387)
#   --sftp-port PORT    port for File Sharing over SFTP, which is off until
#                       turned on in WeManageIt (default 2222; full only)
#   --listen ADDRESS    the address of this host other machines reach it at, or
#                       0.0.0.0 for all of them (default 127.0.0.1: this host
#                       only; asked when you install)
#   --docker-socket     let Core use this host's Docker engine, which is as
#                       much as root on this host. Off by default
#   --no-docker-socket  take it away again
#   --registry ADDRESS  the registry and path the images come from
#   --version VERSION   another version than this installer's (tags only, so
#                       without this installer's pinned digests)
#   --keep-backups N    how many backups from before upgrades to keep
#                       (default 5)
#   --skip-trial        upgrade without the trial run on a copy of the database
#   --remove-data       with uninstall: delete the database, the vault key and
#                       the passwords too (asks first)
#   --yes               do not ask
#
# What it does not do: it downloads nothing itself (Docker pulls the images
# by digest), installs no packages, sets no password you did not see made,
# sends nothing anywhere, and changes nothing outside --dir and Docker. No
# environment variable changes what it does.
#
# A release's copy of this file has the version, the registry, the images'
# digests and the Compose files filled in (scripts/package-installer.sh),
# so checking its one SHA-256 checksum covers everything it will run.
set -eu

# Filled in by scripts/package-installer.sh. From a checkout, the images
# come from --registry at --version and the Compose files from the checkout.
RELEASE_VERSION=''
RELEASE_REGISTRY=''
RELEASE_DIGESTS=''

DIR=/opt/wemanageit
EDITION='' HOSTNAMES='' ACME_DOMAIN='' ACME_EMAIL='' PORT='' SFTP_PORT='' SOCKET='' REGISTRY='' VERSION=''
BIND='' KEEP=''
YES='' TRIAL=1 REMOVE_DATA='' COMMAND=''
# Fixed: the tests run a copy with other values (deploy/install/test.sh).
ROOT=''
OWNER=0
READY_TRIES=60
TRIAL_DB=''

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
fail() { printf '\nerror: %s\n' "$*" >&2; exit 1; }
usage() { sed -n '2,/^set -eu/p' "$0" | sed -e '/^set -eu/d' -e 's/^# \{0,1\}//'; }
need() { [ $# -ge 2 ] && [ -n "$2" ] || fail "$1 needs a value"; }

while [ $# -gt 0 ]; do
	case $1 in
	check | install | upgrade | rollback | status | uninstall)
		[ -z "$COMMAND" ] || fail "give one command, not $COMMAND and $1"
		COMMAND=$1 ;;
	--dir) need "$@"; DIR=$2; shift ;;
	--edition) need "$@"; EDITION=$2; shift ;;
	--hostnames) need "$@"; HOSTNAMES=$2; shift ;;
	--acme-domain) need "$@"; ACME_DOMAIN=$2; shift ;;
	--acme-email) need "$@"; ACME_EMAIL=$2; shift ;;
	--port) need "$@"; PORT=$2; shift ;;
	--sftp-port) need "$@"; SFTP_PORT=$2; shift ;;
	--registry) need "$@"; REGISTRY=$2; shift ;;
	--version) need "$@"; VERSION=$2; shift ;;
	--listen) need "$@"; BIND=$2; shift ;;
	--keep-backups) need "$@"; KEEP=$2; shift ;;
	--docker-socket) SOCKET=on ;;
	--no-docker-socket) SOCKET=off ;;
	--skip-trial) TRIAL='' ;;
	--remove-data) REMOVE_DATA=1 ;;
	--yes | -y) YES=1 ;;
	--help | -h) usage; exit 0 ;;
	*) fail "unknown option $1 (see --help)" ;;
	esac
	shift
done
[ -n "$COMMAND" ] || { usage; exit 2; }

# Values end up in a Compose .env file: only plain characters are taken.
plain() {
	case $2 in
	*[!A-Za-z0-9.,:@/_*-]*) fail "$1 has a character that is not allowed: $2" ;;
	esac
}
plain --hostnames "$HOSTNAMES"
plain --acme-domain "$ACME_DOMAIN"
plain --acme-email "$ACME_EMAIL"
plain --registry "$REGISTRY"
plain --version "$VERSION"
case $DIR in
/*) ;;
*) fail "--dir must be an absolute path" ;;
esac
case $DIR in
/ | /etc | /usr | /var | /home | /root | /opt | /bin | /boot | /srv) fail "--dir must be a directory of its own, not $DIR" ;;
*[!A-Za-z0-9._/-]* | */../* | */..) fail "--dir has a character that is not allowed: $DIR" ;;
esac
port_number() {
	case $2 in
	'') return 0 ;;
	*[!0-9]* | ??????*) fail "$1 must be a number between 1 and 65535" ;;
	esac
	[ "$2" -ge 1 ] && [ "$2" -le 65535 ] || fail "$1 must be a number between 1 and 65535"
}
listen_address() {
	case $1 in
	'' | 0.0.0.0 | '[::]' | '[::1]') return 0 ;;
	\[*[!0-9A-Fa-f:]*\] | *\[?*\[* | *\]?*) fail "--listen is not an address: $1" ;;
	\[*:*\]) return 0 ;;
	*[!0-9.]* | *..* | .* | *. | *.*.*.*.*) fail "--listen must be an address of this host, such as 192.0.2.10 or [2001:db8::1]" ;;
	*.*.*.*) return 0 ;;
	*) fail "--listen must be an address of this host, such as 192.0.2.10 or [2001:db8::1]" ;;
	esac
}
listen_address "$BIND"
case $KEEP in
'') ;;
0* | *[!0-9]* | ????*) fail "--keep-backups must be a number from 1 to 999" ;;
esac
port_number --port "$PORT"
port_number --sftp-port "$SFTP_PORT"
case $EDITION in
'' | full | status | observe | vulnerabilities | backup) ;;
*) fail "--edition must be full, status, observe, vulnerabilities or backup" ;;
esac

ENV_FILE=$DIR/.env
COMPOSE_FILE=$DIR/compose.yaml

# setting reads one value of an existing installation's .env.
setting() {
	[ -f "$ENV_FILE" ] || return 0
	sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1
}

compose() { docker compose --project-directory "$DIR" --env-file "$ENV_FILE" -f "$COMPOSE_FILE" "$@"; }

confirm() {
	[ -z "$YES" ] || return 0
	[ -t 0 ] || fail "$1 Run again with --yes to agree without being asked."
	printf '%s [y/N] ' "$1"
	read -r answer
	case $answer in
	y | Y | yes | YES | Yes) ;;
	*) fail "stopped; nothing was changed" ;;
	esac
}

# Checks ---------------------------------------------------------------------

problems=0 warnings=0
good() { printf '  ok       %s\n' "$*"; }
warn() { warnings=$((warnings + 1)); printf '  warning  %s\n' "$*"; }
bad() { problems=$((problems + 1)); printf '  problem  %s\n' "$*"; }

# at_least VERSION MAJOR MINOR
at_least() {
	major=${1%%.*}
	rest=${1#*.}
	minor=${rest%%.*}
	case $major$minor in '' | *[!0-9]*) return 1 ;; esac
	[ "$major" -gt "$2" ] || { [ "$major" -eq "$2" ] && [ "$minor" -ge "$3" ]; }
}

port_busy() {
	hex=$(printf '%04X' "$1")
	for table in "$ROOT/proc/net/tcp" "$ROOT/proc/net/tcp6"; do
		if [ -r "$table" ] && awk -v p=":$hex" '$4 == "0A" && substr($2, length($2) - 4) == p { found = 1 } END { exit !found }' "$table"; then
			return 0
		fi
	done
	return 1
}

free_kb() { df -Pk "$1" 2>/dev/null | awk 'NR == 2 { print $4 }'; }

preflight() {
	step "Checking this host"
	case $(uname -s) in
	Linux) good "Linux" ;;
	*) bad "This installer is for Linux. On other systems see docs/NATIVE.md" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64 | aarch64 | arm64) good "Processor: $(uname -m)" ;;
	*) bad "No images are published for $(uname -m); x86_64 and arm64 are supported" ;;
	esac
	docker_root=/var/lib/docker
	if ! command -v docker >/dev/null 2>&1; then
		bad "Docker is not installed. Install Docker Engine from your distribution or docs.docker.com, then run this again"
	elif ! engine=$(docker version --format '{{.Server.Version}}' 2>/dev/null) || [ -z "$engine" ]; then
		bad "The Docker engine does not answer. Start it (systemctl start docker), or run this as root"
	else
		if at_least "$engine" 24 0; then good "Docker Engine $engine"; else bad "Docker Engine $engine is too old; 24.0 or later is needed"; fi
		docker_root=$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)
		[ -d "${docker_root:-/nonexistent}" ] || docker_root=/
		plugin=$(docker compose version --short 2>/dev/null || true)
		plugin=${plugin#v}
		if [ -z "$plugin" ]; then
			bad "The Docker Compose plugin is not installed (the docker-compose-plugin package)"
		elif at_least "$plugin" 2 20; then
			good "Docker Compose $plugin"
		else
			bad "Docker Compose $plugin is too old; 2.20 or later is needed"
		fi
	fi
	free=$(free_kb "$docker_root" || true)
	if [ -z "$free" ]; then
		warn "Could not read the free disk space of $docker_root"
	elif [ "$free" -lt 5242880 ]; then
		bad "Only $((free / 1024)) MB free on $docker_root; at least 5 GB is needed"
	elif [ "$free" -lt 20971520 ]; then
		warn "$((free / 1048576)) GB free on $docker_root; 20 GB or more is recommended"
	else
		good "$((free / 1048576)) GB free on $docker_root"
	fi
	memory=$(awk '/^MemTotal:/ { print $2 }' "$ROOT/proc/meminfo" 2>/dev/null || true)
	if [ -z "$memory" ]; then
		warn "Could not read this host's memory"
	elif [ "$memory" -lt 1500000 ]; then
		bad "$((memory / 1024)) MB of memory; at least 2 GB is needed"
	elif [ "$memory" -lt 3500000 ]; then
		warn "$((memory / 1024)) MB of memory; 4 GB or more is recommended"
	else
		good "$((memory / 1048576)) GB of memory"
	fi
	want=${PORT:-$(setting WMI_PORT)}
	want=${want:-9387}
	if [ -f "$COMPOSE_FILE" ]; then
		good "Port $want belongs to the installation in $DIR"
	elif port_busy "$want"; then
		bad "Port $want is already in use. Choose another with --port"
	else
		good "Port $want is free"
	fi
	sftp=${SFTP_PORT:-2222}
	if [ "$EDITION" = full ] && [ ! -f "$COMPOSE_FILE" ]; then
		if [ "$sftp" = "$want" ]; then
			bad "--port and --sftp-port are both $want"
		elif port_busy "$sftp"; then
			bad "Port $sftp, for File Sharing over SFTP, is already in use. Choose another with --sftp-port"
		else
			good "Port $sftp is free"
		fi
	fi
	bind=${BIND:-$(setting WMI_BIND)}
	case ${bind:-127.0.0.1} in
	127.* | '[::1]')
		if [ -n "$ACME_DOMAIN" ]; then
			warn "Only this host can reach it (--listen), so Let's Encrypt cannot check $ACME_DOMAIN unless a proxy here passes it on"
		else
			good "Only this host can reach it; --listen lets other machines in"
		fi ;;
	0.0.0.0 | '[::]') warn "Everyone who can reach this host can reach it on port $want" ;;
	*) good "It answers on $bind" ;;
	esac
	names=${HOSTNAMES:-$(setting TLS_HOSTNAMES)}
	[ -z "$ACME_DOMAIN" ] || names=${names:+$names,}$ACME_DOMAIN
	if [ -z "$names" ]; then
		warn "No name was given: Core's certificate will cover localhost only. Add the names and addresses people use with --hostnames"
	fi
	for name in $(printf '%s' "$names" | tr ',' ' '); do
		case $name in
		*:* | *[!0-9.]*)
			if getent hosts "$name" >/dev/null 2>&1; then good "$name resolves"; else warn "$name does not resolve from this host yet"; fi ;;
		esac
	done
	clock=$(timedatectl show --property=NTPSynchronized --value 2>/dev/null || true)
	case $clock in
	yes) good "The clock is synchronised" ;;
	no) warn "The clock is not synchronised; sign-in codes and agents need the right time. Turn on NTP (timedatectl set-ntp true)" ;;
	*) warn "Could not tell whether the clock is synchronised" ;;
	esac
	if [ "$problems" -gt 0 ]; then
		say ''
		say "$problems problem(s) and $warnings warning(s). Nothing was changed."
		return 1
	fi
	say ''
	say "This host is ready ($warnings warning(s))."
}

# Files ----------------------------------------------------------------------

image_name() {
	case $1 in
	full) echo server ;;
	status) echo wemonitorit ;;
	observe) echo weobserveit ;;
	vulnerabilities) echo wesecureit ;;
	backup) echo werecoverit ;;
	esac
}

# image NAME: the image's address, by digest when this installer knows it.
image() {
	digest=''
	if [ -n "$RELEASE_VERSION" ] && [ "$VERSION" = "$RELEASE_VERSION" ] && [ "$REGISTRY" = "$RELEASE_REGISTRY" ]; then
		digest=$(printf '%s\n' "$RELEASE_DIGESTS" | awk -v n="$1" '$1 == n { print $2 }')
		[ -n "$digest" ] || fail "this installer has no digest for the $1 image"
	fi
	printf '%s/%s:%s%s\n' "$REGISTRY" "$1" "$VERSION" "${digest:+@$digest}"
}

resolve_images() {
	REGISTRY=${REGISTRY:-$(setting WMI_REGISTRY)}
	REGISTRY=${REGISTRY:-$RELEASE_REGISTRY}
	REGISTRY=${REGISTRY%/}
	[ -n "$REGISTRY" ] || fail "--registry is needed: this copy of the installer does not name one (docs/INSTALL.md)"
	VERSION=${VERSION:-$RELEASE_VERSION}
	[ -n "$VERSION" ] || fail "--version is needed: this copy of the installer is not from a release (docs/INSTALL.md)"
	[ "$VERSION" != latest ] || fail "--version takes a version such as 1.4.2, so an upgrade is always your decision"
	SERVER_IMAGE=$(image "$(image_name "$EDITION")")
	RUNNER_IMAGE=''
	[ "$EDITION" != full ] || RUNNER_IMAGE=$(image runner)
	AGENT_IMAGE=$(image agent)
}

# compose_yaml EDITION prints the edition's Compose file.
# @embedded-compose@
compose_yaml() {
	here=$(cd "$(dirname "$0")/../.." && pwd)
	file=$here/compose.yaml
	[ "$1" = full ] || file=$here/compose.$1.yaml
	[ -f "$file" ] || fail "$file is missing; run the installer from a checkout or use a release's"
	sh "$here/scripts/installer-compose.sh" "$file"
}
# @end-embedded-compose@

# write FILE MODE: standard input becomes FILE at once, or not at all.
write() {
	tmp=$(mktemp "$1.XXXXXX")
	cat >"$tmp"
	[ -s "$tmp" ] || { rm -f "$tmp"; fail "$1 could not be made"; }
	chmod "$2" "$tmp"
	mv -f "$tmp" "$1"
}

secret() {
	[ ! -s "$DIR/.secrets/$1" ] || return 0
	od -An -N32 -tx1 /dev/urandom | tr -d ' \n' | write "$DIR/.secrets/$1" 0600
	say "  made $DIR/.secrets/$1"
}

write_env() {
	{
		say "# Settings of the WeManageIt installation in this directory, written by"
		say "# install.sh. Edit a value and run: docker compose up -d"
		say "WMI_INSTALL_EDITION=$EDITION"
		say "WMI_REGISTRY=$REGISTRY"
		say "WMI_VERSION=$VERSION"
		say "WMI_SERVER_IMAGE=$SERVER_IMAGE"
		say "WMI_RUNNER_IMAGE=$RUNNER_IMAGE"
		say "WMI_AGENT_IMAGE=$AGENT_IMAGE"
		say "WMI_BIND=$BIND"
		say "WMI_PORT=$PORT"
		say "WMI_SFTP_PORT=$SFTP_PORT"
		say "WMI_INSTALL_DOCKER_SOCKET=$SOCKET"
		say "WMI_INSTALL_KEEP_BACKUPS=$KEEP"
		say "TLS_HOSTNAMES=$HOSTNAMES"
		say "TLS_ACME_DOMAINS=$ACME_DOMAIN"
		say "TLS_ACME_EMAIL=$ACME_EMAIL"
		# Settings added by hand stay.
		if [ -f "$ENV_FILE" ]; then
			grep -Ev '^(#|$|WMI_INSTALL_EDITION=|WMI_REGISTRY=|WMI_VERSION=|WMI_SERVER_IMAGE=|WMI_RUNNER_IMAGE=|WMI_AGENT_IMAGE=|WMI_BIND=|WMI_INSTALL_DOCKER_SOCKET=|WMI_INSTALL_KEEP_BACKUPS=|WMI_PORT=|WMI_SFTP_PORT=|TLS_HOSTNAMES=|TLS_ACME_DOMAINS=|TLS_ACME_EMAIL=)' "$ENV_FILE" || true
		fi
	} | write "$ENV_FILE.new" 0600
	mv -f "$ENV_FILE.new" "$ENV_FILE"
}

# The Compose files leave the Docker socket out; it goes in beside Core's
# data when it was asked for.
write_compose() {
	if [ "$SOCKET" = on ]; then
		compose_yaml "$EDITION" | sed 's#^\( *- \)app-data:/data$#&\
\1/var/run/docker.sock:/var/run/docker.sock#' | write "$COMPOSE_FILE" 0644
		grep -q '^ *- /var/run/docker.sock:/var/run/docker.sock$' "$COMPOSE_FILE" || fail "the Docker socket could not be added to $COMPOSE_FILE"
	else
		compose_yaml "$EDITION" | write "$COMPOSE_FILE" 0644
	fi
}

# keep_settings takes what was not given from the installation in DIR.
keep_settings() {
	was=$(setting WMI_INSTALL_EDITION)
	EDITION=${EDITION:-${was:-full}}
	HOSTNAMES=${HOSTNAMES:-$(setting TLS_HOSTNAMES)}
	ACME_DOMAIN=${ACME_DOMAIN:-$(setting TLS_ACME_DOMAINS)}
	ACME_EMAIL=${ACME_EMAIL:-$(setting TLS_ACME_EMAIL)}
	BIND=${BIND:-$(setting WMI_BIND)}
	SOCKET=${SOCKET:-$(setting WMI_INSTALL_DOCKER_SOCKET)}
	SOCKET=${SOCKET:-off}
	KEEP=${KEEP:-$(setting WMI_INSTALL_KEEP_BACKUPS)}
	KEEP=${KEEP:-5}
	case $KEEP in 0* | *[!0-9]* | ????*) fail "WMI_INSTALL_KEEP_BACKUPS in $ENV_FILE must be a number from 1 to 999" ;; esac
	PORT=${PORT:-$(setting WMI_PORT)}
	PORT=${PORT:-9387}
	SFTP_PORT=${SFTP_PORT:-$(setting WMI_SFTP_PORT)}
	SFTP_PORT=${SFTP_PORT:-2222}
}

# trusted PATH: only root may change it. This runs as root, reads its settings
# from --dir and mounts files from it, so a directory somebody else can write
# to would let them run what they like as root.
trusted() {
	[ ! -L "$1" ] || fail "$1 is a link. Give --dir the directory itself"
	owner=$(stat -c %u "$1") || fail "$1 cannot be read"
	[ "$owner" = "$OWNER" ] || [ "$owner" = 0 ] || fail "$1 belongs to another user, who could change what runs as root. Use another --dir, or give it to root: chown root $1"
	group=$(stat -c %g "$1")
	case $(stat -c %A "$1") in
	????????w[!tT]) fail "everyone can write to $1. Take that away first: chmod o-w $1" ;;
	????????w?) [ -n "${2:-}" ] || fail "everyone can write to $1. Take that away first: chmod o-w $1" ;;
	?????w????) [ "$group" = 0 ] || fail "the group of $1 can write to it. Take that away first: chmod g-w $1" ;;
	esac
}
check_dir() {
	parent=$DIR
	while [ "$parent" != / ]; do
		parent=$(dirname "$parent")
		[ ! -e "$parent" ] || trusted "$parent" parent
	done
	[ -e "$DIR" ] || [ -L "$DIR" ] || return 0
	[ -d "$DIR" ] || [ -L "$DIR" ] || fail "$DIR is not a directory"
	for f in "$DIR" "$DIR/.secrets" "$DIR/.secrets/db_password" "$DIR/.secrets/valkey_password" "$ENV_FILE" "$COMPOSE_FILE" "$DIR/before-upgrade"; do
		[ ! -e "$f" ] && [ ! -L "$f" ] || trusted "$f"
	done
}
installed() {
	[ -f "$COMPOSE_FILE" ] && [ -f "$ENV_FILE" ] || fail "there is no installation in $DIR"
	check_dir
}
as_root() { [ "$(id -u)" = "$OWNER" ] || fail "run this as root (sudo sh install.sh $COMMAND)"; }

# ask_listen: who may reach it is a choice, not a default nobody saw.
ask_listen() {
	if [ -z "$BIND" ] && [ -z "$YES" ] && [ -t 0 ]; then
		say ''
		say "Who may reach WeManageIt? 127.0.0.1 is this host only, for example behind a"
		say "proxy on it. Give this host's address in your network to let other machines"
		say "and agents in, or 0.0.0.0 for every address it has."
		printf 'Address [127.0.0.1] '
		read -r BIND
		listen_address "$BIND"
	fi
	BIND=${BIND:-127.0.0.1}
}

# show_token: the token makes the first administrator, so it goes to the
# terminal of whoever runs this and never to standard output, which may be a
# log.
show_token() {
	if [ -n "$1" ] && (: >/dev/tty) 2>/dev/null; then
		printf 'Setup token (works once, until the administrator exists): %s\n' "$1" >/dev/tty
	else
		say "Core asks for the setup token. Read it on this host:"
		say "  cd $DIR && docker compose logs app | grep 'setup token'"
	fi
}

# cleanup runs however this ends: a copy of the database never stays behind.
cleanup() {
	[ -n "$TRIAL_DB" ] || return 0
	TRIAL_DB=''
	in_db 'dropdb --if-exists --force wemanageit_trial' >/dev/null 2>&1 || say "the copy of the database, wemanageit_trial, could not be removed; drop it by hand" >&2
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

wait_ready() {
	i=0
	while [ "$i" -lt "$READY_TRIES" ]; do
		if compose exec -T app sh -c 'wget -q -O /dev/null http://127.0.0.1:8081/readyz || wget -q -O /dev/null http://127.0.0.1:8080/readyz' >/dev/null 2>&1; then
			return 0
		fi
		i=$((i + 1))
		sleep 5
	done
	return 1
}

# Commands -------------------------------------------------------------------

# docker_warning says what the Docker socket gives away before it is asked for.
docker_warning() {
	[ "$SOCKET" = on ] || return 0
	say ''
	say "WARNING: with --docker-socket, WeManageIt controls this host's Docker engine."
	say "That is as much as root on this host, for everyone who administers WeManageIt."
}

install_command() {
	as_root
	check_dir
	keep_settings
	if [ -f "$COMPOSE_FILE" ] && [ -n "$(setting WMI_VERSION)" ] && [ -f "$DIR/.installed" ]; then
		have=$(setting WMI_VERSION)
		[ "${VERSION:-${RELEASE_VERSION:-$have}}" = "$have" ] || fail "version $have is installed in $DIR; use the upgrade command"
		VERSION=$have
	fi
	resolve_images
	preflight || exit 1
	ask_listen
	docker_warning
	confirm "Install $(image_name "$EDITION") $VERSION in $DIR, answering on $BIND port $PORT?"
	step "Writing the files"
	umask 077
	mkdir -p "$DIR/.secrets"
	chmod 0750 "$DIR"
	chmod 0700 "$DIR/.secrets"
	secret db_password
	secret valkey_password
	write_env
	write_compose
	say "  wrote $COMPOSE_FILE and $ENV_FILE"
	step "Pulling the images"
	compose pull || fail "Docker could not pull the images. If the registry is private, sign in first: docker login ${REGISTRY%%/*}"
	step "Starting"
	compose up -d
	wait_ready || fail "Core did not become ready. Read its log: cd $DIR && docker compose logs app"
	: >"$DIR/.installed"
	token=$(compose logs --no-color app 2>/dev/null | sed -n 's/.*First-run setup token (required only once): \([0-9a-f]\{16,\}\).*/\1/p' | tail -n 1)
	first=${HOSTNAMES%%,*}
	step "Done"
	say "Open https://${ACME_DOMAIN:-${first:-localhost}}:$PORT and create the first administrator."
	case $BIND in 127.* | '[::1]') say "Only this host can open it. To let other machines in: --listen, and install again." ;; esac
	[ -f "$DIR/.token-shown" ] || show_token "$token"
	: >"$DIR/.token-shown"
	say ''
	say "Keep a copy of the vault's key: without it, stored secrets cannot be read"
	say "after a restore. docs/DISASTER-RECOVERY.md says how."
}

# sql runs a client program in the database container as Core's user.
in_db() { compose exec -T db sh -c 'export PGUSER=wmi PGPASSWORD="$(cat /run/secrets/db_password)"; '"$1"; }

trial() {
	step "Trying the upgrade on a copy of the database"
	# Sample data is made up and belongs to a role of its own, so it stays out.
	TRIAL_DB=1
	in_db 'dropdb --if-exists --force wemanageit_trial && createdb wemanageit_trial && pg_dump -Fc --exclude-table-data="*_telemetry.*" --exclude-schema="*_sample" --exclude-schema="*_sample_telemetry" wemanageit | pg_restore --no-owner -d wemanageit_trial' ||
		fail "the database could not be copied; nothing was changed"
	ok=1
	WMI_SERVER_IMAGE=$SERVER_IMAGE compose run --rm --no-deps -T -e DATABASE_NAME=wemanageit_trial app check-upgrade || ok=''
	cleanup
	[ -n "$ok" ] || fail "version $VERSION could not update a copy of your database. Your installation was not changed; the messages above say why"
	say "  the new version updated the copy without problems"
}

upgrade_command() {
	as_root
	installed
	was_version=$(setting WMI_VERSION)
	was_edition=$(setting WMI_INSTALL_EDITION)
	keep_settings
	resolve_images
	if [ "$VERSION" = "$was_version" ] && [ "$EDITION" = "$was_edition" ]; then
		say "Version $VERSION is already installed."
		exit 0
	fi
	preflight || exit 1
	BIND=${BIND:-127.0.0.1}
	docker_warning
	confirm "Upgrade $DIR from $was_version to $VERSION?"
	step "Pulling the images"
	docker pull "$SERVER_IMAGE"
	[ -z "$RUNNER_IMAGE" ] || docker pull "$RUNNER_IMAGE"
	[ -z "$TRIAL" ] || trial
	step "Backing up the database"
	umask 077
	stamp=$(date -u +%Y%m%d-%H%M%S)
	before=$DIR/before-upgrade
	mkdir -p "$before"
	# Under its name only once it is whole, so a failed one never counts as kept.
	compose exec -T app wmi admin database backup --out - >"$before/partial" || { rm -f "$before/partial"; fail "the backup failed; nothing was changed"; }
	[ -s "$before/partial" ] || { rm -f "$before/partial"; fail "the backup is empty; nothing was changed"; }
	mv "$before/partial" "$before/$stamp.sql.gz"
	cp -p "$ENV_FILE" "$before/$stamp.env"
	cp -p "$COMPOSE_FILE" "$before/$stamp.compose.yaml"
	say "$stamp" | write "$before/latest" 0600
	say "  saved $before/$stamp.sql.gz"
	step "Starting version $VERSION"
	write_env
	write_compose
	compose up -d
	if ! wait_ready; then
		fail "version $VERSION did not become ready. Read its log (cd $DIR && docker compose logs app), or go back: sudo sh install.sh rollback --dir $DIR"
	fi
	step "Done"
	say "Version $VERSION runs. The backup from before is in $before."
	prune
}

# prune keeps the newest backups from before upgrades. Each is a whole copy of
# the database.
prune() {
	find "$before" -maxdepth 1 -type f -name '[0-9]*-[0-9]*.sql.gz' | sed -n 's#.*/\([0-9]\{8\}-[0-9]\{6\}\)\.sql\.gz$#\1#p' | sort -r | tail -n "+$((KEEP + 1))" | while read -r old; do
		rm -f "$before/$old.sql.gz" "$before/$old.env" "$before/$old.compose.yaml" "$before/$old.rolled-back"
		say "Removed the backup from $old (UTC): the newest $KEEP are kept (--keep-backups)."
	done
}

rollback_command() {
	as_root
	installed
	before=$DIR/before-upgrade
	[ -s "$before/latest" ] || fail "there is no upgrade to go back from in $DIR"
	stamp=$(cat "$before/latest")
	case $stamp in '' | *[!0-9-]*) fail "$before/latest is damaged" ;; esac
	for f in "$before/$stamp.sql.gz" "$before/$stamp.env" "$before/$stamp.compose.yaml"; do
		[ -s "$f" ] || fail "$f is missing"
	done
	confirm "Go back to the version and the data from $stamp (UTC)? Everything recorded since then is lost."
	step "Stopping Core"
	compose stop app
	step "Putting the earlier version and its data back"
	cp -p "$before/$stamp.env" "$ENV_FILE"
	cp -p "$before/$stamp.compose.yaml" "$COMPOSE_FILE"
	compose run --rm --no-deps -T -v "$before/$stamp.sql.gz:/restore.sql.gz:ro" --entrypoint wmi app admin database restore /restore.sql.gz --yes ||
		fail "the data could not be put back. Core is stopped and the database is as it was; run this again, or see docs/BACKUPS.md"
	compose up -d
	wait_ready || fail "Core did not become ready. Read its log: cd $DIR && docker compose logs app"
	mv "$before/latest" "$before/$stamp.rolled-back"
	step "Done"
	say "Version $(setting WMI_VERSION) runs with its data from $stamp (UTC)."
}

status_command() {
	installed
	say "Installed in $DIR: $(image_name "$(setting WMI_INSTALL_EDITION)") $(setting WMI_VERSION)"
	compose ps
	say ''
	compose exec -T app wmi admin self-check
}

uninstall_command() {
	as_root
	installed
	if [ -z "$REMOVE_DATA" ]; then
		confirm "Stop and remove the containers in $DIR? The data stays."
		compose --profile agent down
		say ''
		say "Removed the containers. The database, the vault's key and the passwords are"
		say "still in Docker's volumes and $DIR/.secrets; the install command starts them again."
		return 0
	fi
	say "This deletes the database, the vault's key, the passwords and the backups in"
	say "$DIR for good. There is no way back without a backup kept elsewhere."
	confirm "Delete all of it?"
	compose --profile agent down --volumes
	# Only what the installer made is removed, name by name.
	for f in "$DIR/.secrets/agent/enrollment.key" "$DIR/.secrets/db_password" "$DIR/.secrets/valkey_password" "$ENV_FILE" "$COMPOSE_FILE" "$DIR/.installed" "$DIR/.token-shown"; do
		[ ! -f "$f" ] || rm -f "$f"
	done
	if [ -d "$DIR/before-upgrade" ]; then
		find "$DIR/before-upgrade" -maxdepth 1 -type f \( -name '[0-9]*-[0-9]*.sql.gz' -o -name '[0-9]*-[0-9]*.env' -o -name '[0-9]*-[0-9]*.compose.yaml' -o -name '[0-9]*-[0-9]*.rolled-back' -o -name latest -o -name partial \) -exec rm -f {} +
	fi
	rmdir "$DIR/before-upgrade" "$DIR/.secrets/agent" "$DIR/.secrets" "$DIR" 2>/dev/null || true
	if [ -d "$DIR" ]; then say "$DIR holds files this installer did not make; they were kept."; fi
	say "Uninstalled. No password or key of this installation is left on this host."
}

case $COMMAND in
check) keep_settings; preflight ;;
install) install_command ;;
upgrade) upgrade_command ;;
rollback) rollback_command ;;
status) status_command ;;
uninstall) uninstall_command ;;
esac