#!/bin/sh
# WeManageIt agent installer. Core serves this script at /agent/v1/install.sh;
# "Add environment" in Core gives the command that runs it, with the Core
# address and a single-use onboarding key:
#
#    export WMI_ONBOARDING_KEY=<key>; curl -fsSL https://core.example.org/agent/v1/install.sh |
#     sudo --preserve-env=WMI_ONBOARDING_KEY sh -s -- --core https://core.example.org --method systemd
#
# The key comes in the environment (WMI_ONBOARDING_KEY) so that it never
# appears on a command line, where ps shows it to every user.
#
# Options:
#   --core URL          Core's HTTPS address (required)
#   --key KEY           onboarding key, instead of WMI_ONBOARDING_KEY (visible
#                       in ps while the installer runs)
#   --name NAME         server name in Core (default: this host's name)
#   --method METHOD     systemd (a service, binary downloaded from Core),
#                       docker (a container from --image) or recovery (the
#                       agent in the foreground of a live system booted on a
#                       machine to restore bare-metal; nothing is installed)
#   --image IMAGE       agent image for the docker method
#   --host-management   host filesystem, disks and package inventory
#   --backups           backup policies (restic)
#   --machine-backups   machine images of this server (implies --backups)
#   --builds            image builds
#   --projects          Git Stacks, in /var/lib/wemanageit-agent/projects
#   --stack-dirs DIRS   comma-separated directories adopted Git Stacks keep
#                       running in, such as /etc/komodo/stacks (systemd only)
#   --terminal          host shells (systemd only)
#   --uptime            uptime checks for Status (a vantage point)
#   --force             replace an existing installation and identity
#   --ca-file FILE      Core's certificate authority, when public authorities do
#                       not trust Core's certificate; used for the downloads and
#                       kept for the agent (-ca)
#   --ca-sha256 HASH    the SHA-256 digest FILE must have
#   --insecure-skip-checksum
#                       install the downloaded agent even when Core serves no
#                       checksum for it or it does not match (not recommended)
# See docs/AGENT-SETUP.md.
set -eu

core= key=${WMI_ONBOARDING_KEY:-} name= method=systemd image= force= ca_file= ca_sha256= copy=
unset WMI_ONBOARDING_KEY
host_management= backups= builds= terminal= machine_backups= uptime= projects= stack_dirs=

fail() { printf 'wemanageit-agent: %s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }

download() { # url file
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 ${ca_file:+--cacert "$ca_file"} -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q ${ca_file:+--ca-certificate="$ca_file"} -O "$2" "$1"
	else
		fail "curl or wget is required"
	fi
}

# verify_agent FILE PLATFORM checks a downloaded agent against the
# SHA256SUMS built into Core's image with the agent binaries, and refuses
# it when the checksum is missing or differs, unless
# --insecure-skip-checksum was given.
skip_checksum=
checksum_failed() {
	if [ -n "$skip_checksum" ]; then
		warn "$* (installing anyway: --insecure-skip-checksum)"
	else
		fail "$*. Run the command again, or pass --insecure-skip-checksum to install it anyway"
	fi
}
verify_agent() {
	sums=$(mktemp)
	if ! download "$core/agent/v1/download/SHA256SUMS" "$sums"; then
		rm -f "$sums"
		checksum_failed "could not download the agent checksums from Core"
		return 0
	fi
	want=$(awk -v f="wemanageit-agent-$2" '$2 == f || $2 == "*" f { print $1; exit }' "$sums")
	rm -f "$sums"
	if [ -z "$want" ]; then
		checksum_failed "Core lists no checksum for the $2 agent"
		return 0
	fi
	got=$(sha256sum "$1" | cut -d' ' -f1)
	[ "$got" = "$want" ] || checksum_failed "the downloaded agent does not match its checksum"
}

# wait_for TEST... runs TEST every two seconds for up to two minutes.
wait_for() {
	i=0
	while [ $i -lt 60 ]; do
		if "$@"; then return 0; fi
		i=$((i + 1))
		sleep 2
	done
	return 1
}

install_systemd() {
	[ -d /run/systemd/system ] || fail "systemd is not running here; rerun the command with --method docker"
	command -v docker >/dev/null 2>&1 || warn "Docker is not installed: containers and stacks on this server will not work until it is"
	if [ -n "$backups" ] && ! command -v restic >/dev/null 2>&1; then
		warn "restic 0.17 or later is needed on PATH for backup policies"
	fi
	identity=/var/lib/wemanageit-agent/identity.json
	if [ -s "$identity" ]; then
		[ -n "$force" ] || fail "this server is already enrolled ($identity). Rerun with --force to enrol it again as a new server"
		systemctl stop wemanageit-agent 2>/dev/null || true
		mv "$identity" "$identity.$(date +%Y%m%d%H%M%S).bak"
	fi
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	armv7* | armv8l) arch=arm ;;
	*) fail "no agent binary for $(uname -m); see docs/AGENT-SETUP.md" ;;
	esac

	say "Downloading the agent for linux-$arch from $core"
	tmp=$(mktemp)
	trap 'rm -f "$tmp" ${copy:+"$copy"}' EXIT
	download "$core/agent/v1/download/linux-$arch" "$tmp" || fail "could not download the agent from Core; try --method docker"
	verify_agent "$tmp" "linux-$arch"
	chmod 0755 "$tmp"
	version=$("$tmp" -version) || fail "the downloaded agent does not run on this server"
	install -m 0755 "$tmp" /usr/local/bin/wemanageit-agent
	say "Installed wemanageit-agent $version"

	install -d -m 0700 /etc/wemanageit
	printf '%s\n' "$key" >/etc/wemanageit/enrollment.key
	chmod 0600 /etc/wemanageit/enrollment.key
	# systemd keeps "${WMI_NAME}" as one argument, spaces included.
	escaped=$(printf '%s' "$name" | sed 's/\\/\\\\/g; s/"/\\"/g')
	{
		printf 'WMI_CORE=%s\n' "$core"
		printf 'WMI_NAME="%s"\n' "$escaped"
	} >/etc/wemanageit/agent.env
	chmod 0600 /etc/wemanageit/agent.env

	cat >/etc/systemd/system/wemanageit-agent.service <<'UNIT'
[Unit]
Description=WeManageIt outbound server agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
User=root
UMask=0077
StateDirectory=wemanageit-agent
EnvironmentFile=/etc/wemanageit/agent.env
ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}
Restart=on-failure
RestartSec=15
TimeoutStopSec=40
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/wemanageit-agent

[Install]
WantedBy=multi-user.target
UNIT

	dropin=/etc/systemd/system/wemanageit-agent.service.d/install.conf
	flags=
	[ -z "$host_management" ] || flags="$flags -host-root /"
	[ -z "$backups" ] || flags="$flags -backups"
	[ -z "$machine_backups" ] || flags="$flags -machine-backups"
	[ -z "$builds" ] || flags="$flags -builds"
	[ -z "$projects" ] || flags="$flags -projects /var/lib/wemanageit-agent/projects"
	[ -z "$stack_dirs" ] || flags="$flags -stack-dirs $stack_dirs"
	[ -z "$terminal" ] || flags="$flags -terminal"
	[ -z "$uptime" ] || flags="$flags -uptime"
	if [ -n "$ca_file" ]; then
		install -m 0644 "$ca_file" /etc/wemanageit/core-ca.pem
		flags="$flags -ca /etc/wemanageit/core-ca.pem"
	fi
	if [ -n "$flags" ]; then
		install -d -m 0755 "${dropin%/*}"
		{
			echo "# Written by the WeManageIt installer with the options it was given."
			echo "[Service]"
			echo "ExecStart="
			echo "ExecStart=/usr/local/bin/wemanageit-agent -core \${WMI_CORE} -name \${WMI_NAME}$flags"
			# Adopted Git Stacks write into their own directories.
			[ -z "$stack_dirs" ] || echo "ReadWritePaths=$(printf '%s' "$stack_dirs" | tr ',' ' ')"
			# Backup policies read home directories.
			[ -z "$backups" ] || echo "ProtectHome=read-only"
			# Block images of logical volumes take LVM snapshots.
			[ -z "$machine_backups" ] || echo "ReadWritePaths=-/etc/lvm -/run/lock -/run/lvm"
			# Shells behave like an SSH session, so they leave the sandbox.
			[ -z "$terminal" ] || printf '%s\n' ProtectSystem=false ProtectHome=false PrivateTmp=false NoNewPrivileges=false
		} >"$dropin"
		chmod 0644 "$dropin"
	else
		rm -f "$dropin"
	fi
	chmod 0644 /etc/systemd/system/wemanageit-agent.service

	say "Starting the wemanageit-agent service"
	systemctl daemon-reload
	systemctl enable wemanageit-agent >/dev/null 2>&1
	systemctl restart wemanageit-agent
	if wait_for test -s "$identity"; then
		rm -f /etc/wemanageit/enrollment.key
		say "$name is enrolled and connected to $core"
		echo "    Logs: journalctl -u wemanageit-agent -f"
	else
		journalctl -u wemanageit-agent -n 20 --no-pager >&2 || true
		fail "the agent has not enrolled yet. Check the log above (journalctl -u wemanageit-agent -f)"
	fi
}

# run_recovery runs the agent in recovery mode in this live system's
# memory, for a bare-metal restore. Nothing is installed on the disks; the
# agent stops when the live system does.
run_recovery() {
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "no recovery agent for $(uname -m)" ;;
	esac
	dir=/tmp/wemanageit-recovery
	install -d -m 0700 "$dir"
	say "Downloading the agent for linux-$arch from $core"
	download "$core/agent/v1/download/linux-$arch" "$dir/wemanageit-agent" || fail "could not download the agent from Core"
	verify_agent "$dir/wemanageit-agent" "linux-$arch"
	chmod 0755 "$dir/wemanageit-agent"
	"$dir/wemanageit-agent" -version >/dev/null || fail "the downloaded agent does not run here"
	if ! command -v restic >/dev/null 2>&1; then
		say "Installing restic and the disk tools"
		if command -v apt-get >/dev/null 2>&1; then
			apt-get update -qq && apt-get install -y -qq restic lvm2 dosfstools xfsprogs gdisk >/dev/null
		elif command -v dnf >/dev/null 2>&1; then
			dnf -y -q install restic lvm2 dosfstools xfsprogs
		elif command -v apk >/dev/null 2>&1; then
			apk add -q restic lvm2 dosfstools xfsprogs e2fsprogs sfdisk
		elif command -v zypper >/dev/null 2>&1; then
			zypper -n -q install restic lvm2 dosfstools xfsprogs
		fi
		command -v restic >/dev/null 2>&1 || fail "restic is needed for the restore; install restic 0.17 or later in this live system and run the command again"
	fi
	printf '%s\n' "$key" >"$dir/enrollment.key"
	say "Starting the recovery agent as $name. Keep this system running until the restore finishes"
	echo "    Then choose $name as the recovery server in Core: Backups → Recovery → Restore a machine"
	if [ -n "$ca_file" ]; then
		install -m 0644 "$ca_file" "$dir/core-ca.pem"
		exec "$dir/wemanageit-agent" -core "$core" -name "$name" -key-file "$dir/enrollment.key" -identity "$dir/identity.json" -ca "$dir/core-ca.pem" -recovery
	fi
	exec "$dir/wemanageit-agent" -core "$core" -name "$name" -key-file "$dir/enrollment.key" -identity "$dir/identity.json" -recovery
}

yaml() { printf '"%s"'"$(printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g')"; }

install_docker() {
	command -v docker >/dev/null 2>&1 || fail "Docker is not installed. Install Docker Engine (https://docs.docker.com/engine/install/) and run this command again"
	if docker compose version >/dev/null 2>&1; then
		compose() { docker compose -f /opt/wemanageit-agent/compose.yaml "$@"; }
	elif command -v docker-compose >/dev/null 2>&1; then
		compose() { docker-compose -f /opt/wemanageit-agent/compose.yaml "$@"; }
	else
		fail "the Docker Compose plugin is required: install docker-compose-plugin and run this command again"
	fi
	[ -n "$image" ] || fail "--image is required with --method docker"
	[ -z "$terminal" ] || warn "host shells need the systemd service; skipping --terminal"
	dir=/opt/wemanageit-agent
	if [ -f "$dir/compose.yaml" ]; then
		[ -n "$force" ] || fail "an agent is already installed in $dir. Rerun with --force to enrol this server again as a new server"
		compose down --volumes || true
	fi

	install -d -m 0700 "$dir" "$dir/secrets"
	printf '%s\n' "$key" >"$dir/secrets/enrollment.key"
	chmod 0600 "$dir/secrets/enrollment.key"
	[ -z "$ca_file" ] || install -m 0644 "$ca_file" "$dir/secrets/core-ca.pem"
	{
		echo "# Written by the WeManageIt installer. See docs/AGENT-SETUP.md."
		echo "name: wemanageit-agent"
		echo "services:"
		echo "  agent:"
		echo "    image: $(yaml "$image")"
		echo "    restart: unless-stopped"
		echo "    command:"
		echo "      - $(yaml "-core=$core")"
		echo "      - $(yaml "-name=$name")"
		[ -z "$host_management" ] || echo "      - -host-root=/host"
		[ -z "$backups" ] || echo "      - -backups"
		[ -z "$builds" ] || echo "      - -builds"
		[ -z "$uptime" ] || echo "      - -uptime"
		[ -z "$ca_file" ] || echo "      - -ca=/etc/wemanageit/core-ca.pem"
		echo "    volumes:"
		echo "      - /var/run/docker.sock:/var/run/docker.sock"
		echo "      - ./secrets:/etc/wemanageit:ro"
		echo "      - agent-identity:/var/lib/wemanageit-agent"
		[ -z "$host_management" ] || echo "      - /:/host:ro"
		[ -z "$backups" ] || echo "      - /var/lib/docker/volumes:/var/lib/docker/volumes:ro"
		echo "volumes:"
		echo "  agent-identity:"
	} >"$dir/compose.yaml"

	say "Pulling $image"
	if ! compose pull; then
		registry=${image%%/*}
		fail "could not pull $image. If the registry is private, run: docker login $registry (a token with read_registry), then run this command again"
	fi
	say "Starting the agent container"
	compose up -d
	enrolled() { compose exec -T agent test -s /var/lib/wemanageit-agent/identity.json 2>/dev/null </dev/null; }
	if wait_for enrolled; then
		rm -f "$dir/secrets/enrollment.key"
		say "$name is enrolled and connected to $core"
		echo "    Logs: docker compose -f $dir/compose.yaml logs -f"
	else
		compose logs --tail 20 >&2 || true
		fail "the agent has not enrolled yet. Check the log above (docker compose -f $dir/compose.yaml logs -f)"
	fi
}

# main runs last: sh reads the whole script from the pipe before any
# command that could read stdin starts.
main() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--core) core=${2:-}; shift 2 ;;
		--key) key=${2:-}; shift 2 ;;
		--name) name=${2:-}; shift 2 ;;
		--method) method=${2:-}; shift 2 ;;
		--image) image=${2:-}; shift 2 ;;
		--host-management) host_management=1; shift ;;
		--backups) backups=1; shift ;;
		--machine-backups) machine_backups=1 backups=1; shift ;;
		--builds) builds=1; shift ;;
		--projects) projects=1; shift ;;
		--stack-dirs) stack_dirs=${2:-}; shift 2 ;;
		--terminal) terminal=1; shift ;;
		--uptime) uptime=1; shift ;;
		--force) force=1; shift ;;
		--ca-file) ca_file=${2:-}; shift 2 ;;
		--ca-sha256) ca_sha256=${2:-}; shift 2 ;;
		--insecure-skip-checksum) skip_checksum=1; shift ;;
		*) fail "unknown option $1" ;;
		esac
	done

	core=${core%/}
	case "$core" in https://?*) ;; *) fail "--core must be Core's HTTPS address" ;; esac
	[ -n "$key" ] || fail "the onboarding key is missing (WMI_ONBOARDING_KEY); copy the whole command from Add environment in Core"
	[ "$(id -u)" -eq 0 ] || fail "run as root, for example with sudo"
	[ "$(uname -s)" = Linux ] || fail "this installer supports Linux; see docs/AGENT-SETUP.md for macOS and Windows"
	[ -n "$name" ] || name=$(uname -n)
	if [ -n "$stack_dirs" ]; then
		[ "$method" = systemd ] || fail "--stack-dirs needs the systemd method"
		case ",$stack_dirs," in *[!A-Za-z0-9_.,/-]* | *,[!/]* | *,/,*) fail "--stack-dirs takes absolute directories other than /, separated by commas" ;; esac
	fi
	if [ -n "$ca_file" ]; then
		# Work on a copy only root can change, then check its digest.
		copy=$(mktemp)
		trap 'rm -f "$copy"' EXIT
		cat "$ca_file" >"$copy" || fail "cannot read $ca_file"
		ca_file=$copy
		if [ -n "$ca_sha256" ]; then
			got=$(sha256sum "$ca_file" | cut -d" " -f1)
			[ "$got" = "$ca_sha256" ] || fail "Core's certificate authority does not match the install command; generate a new command in Core"
		fi
	fi
	umask 077

	case "$method" in
	systemd) install_systemd ;;
	docker) install_docker ;;
	recovery) run_recovery ;;
	*) fail "--method must be systemd, docker or recovery" ;;
	esac
}

main "$@"
