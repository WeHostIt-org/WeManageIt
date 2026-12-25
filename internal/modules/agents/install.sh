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
#   --backup-commands   backup hooks, command sources and recovery checks,
#                       which run as the agent's user
#   --compliance-tools  compliance scans run Lynis, OpenSCAP and kube-bench
#                       as root when installed (systemd only)
#   --plugin-relay      relay installed plugins' HTTP requests through this
#                       server
#   --projects          Git Stacks, in /var/lib/wemanageit-agent/projects
#   --stack-dirs DIRS   comma-separated directories adopted Git Stacks keep
#                       running in, such as /etc/komodo/stacks or, for Komodo
#                       Stacks from linked repositories, /etc/komodo/repos;
#                       each must exist (systemd only)
#   --terminal          host shells (systemd only)
#   --os-updates        package upgrades and restarts from remediation runs
#                       (implies --host-management; systemd only)
#   --host-scripts      Host Scripts: scripts administrators run on this host,
#                       outside the agent's sandbox (systemd only)
#   --host-script-users USERS
#                       comma-separated users Host Scripts may run as
#                       (default root); kept by --update-options unless given
#   --uptime           uptime checks for Status (a vantage point)
#   --network-probes   measure latency, loss and jitter to the other servers
#                       of Network Quality groups
#   --network-echo-port PORT
#                       with --network-probes, also answer their signed UDP
#                       echoes on PORT; kept by --update-options unless given
#   --ssh-certificates  SSH Logins from Terminals: sshd trusts the SSH
#                       certificates Core issues through step-ca (systemd only)
#   --file-connector P  File Sharing LAN connector: this server may present
#                       shares to its own network over P (nfs), listening
#                       only on the private addresses an administrator picks
#                       in Core (systemd only)
#   --jump              Remote Access: Core may reach hosts on this server's
#                       network through the agent, as a bastion (TCP to the
#                       allowed ports only; never this server itself,
#                       link-local or cloud metadata addresses)
#   --jump-ports PORTS  comma-separated ports jumps may reach (default 22)
#   --jump-networks NETS
#                       comma-separated networks (CIDR) or addresses jumps
#                       may reach (default: any the rules above allow)
#   --profile workstation
#                       a computer somebody works on: the agent checks in now
#                       and then, shows Core only its hardware, system,
#                       updates and security state (plus --share), and never
#                       opens its files (implies --host-management; systemd
#                       only); kept by --update-options unless given
#   --share LIST        what a workstation also shows Core, comma-separated:
#                       packages, services, sessions, network, compliance,
#                       containers, or none (default packages,services); kept
#                       by --update-options unless given
#   --remote-assistance Core may ask the person at this computer to share
#                       their screen; they are asked every time (systemd only)
#   --system-roots      also trust the system's certificate authorities for
#                       Core when its own authority is pinned, as while Core
#                       moves to a publicly trusted certificate
#   --no-docker-restricted
#                       let Core run privileged containers, host paths and
#                       namespaces, Docker plugins and image builds here; new
#                       installs refuse them (-docker-restricted) by default
#   --docker-restricted refuse them (the default for new installs)
#   --force             replace an existing installation and identity
#
# On a server whose systemd agent is already enrolled, without a key:
#   --update-options    set the agent's options to exactly the ones given
#                       (--host-management, --backups, --machine-backups,
#                       --builds, --terminal, --os-updates, --host-scripts,
#                       --uptime, --network-probes, --jump, --jump-ports,
#                       --jump-networks,
#                       --remote-assistance,
#                       --system-roots, --ssh-certificates,
#                       --file-connector), keeping its
#                       identity and any other flags, and restart it;
#                       --projects and --stack-dirs replace its projects and
#                       stack directories, which are kept otherwise;
#                       --no-projects turns projects off;
#                       --backup-commands, --compliance-tools and
#                       --plugin-relay, or their --no- forms, turn those on
#                       or off, kept otherwise;
#                       --docker-restricted or --no-docker-restricted turns
#                       -docker-restricted on or off, kept otherwise
#   --upgrade           replace the agent with Core's version, keeping the
#                       previous binary; it is put back if the new one does
#                       not start
#   --uninstall         stop and remove the agent, with the config files and
#                       the secrets in them that Core delivered into this
#                       server's memory; no key and no --core. The agent's
#                       data in /var/lib/wemanageit-agent is kept. Give
#                       --method docker for a container
#   --ca-file FILE      Core's certificate authority, when public authorities do
#                       not trust Core's certificate; used for the downloads and
#                       kept for the agent (-ca)
#   --ca-sha256 HASH    the SHA-256 digest FILE must have
#   --release-key FILE  the release signing key (PEM) to check the agent's
#                       release with, instead of the one in this script; for
#                       a fork that signs its own releases
#   --insecure-skip-signature
#                       when the release signature cannot be checked (no
#                       openssl, a development build of Core, no signed
#                       release on Core), check the agent only against the
#                       checksums Core serves (not recommended)
#   --insecure-skip-checksum
#                       install the downloaded agent even when it does not
#                       match its signed release or Core's checksum
#                       (not recommended; implies --insecure-skip-signature)
# See docs/AGENT-SETUP.md.
set -eu

core= key=${WMI_ONBOARDING_KEY:-} name= method=systemd image= force= ca_file= ca_sha256= copy=
unset WMI_ONBOARDING_KEY
host_management= backups= builds= terminal= machine_backups= uptime= network_probes= network_echo_port= os_updates= host_scripts= host_script_users= system_roots= ssh_certificates= file_connector= projects= stack_dirs= jump= jump_ports= jump_networks= profile= share= remote_assistance= mode=install
# backup_commands, compliance_tools and plugin_relay are 1 (on), 0 (off) or
# empty: --update-options keeps what the agent runs with unless given.
backup_commands= compliance_tools= plugin_relay=
# docker_restricted is 1 (on), 0 (off) or empty: on for a new install, and
# what the agent runs with for --update-options (Security 18).
docker_restricted=
# WMI_INSTALL_ROOT moves the files --update-options and --upgrade change
# under another directory, for the installer's tests.
root=${WMI_INSTALL_ROOT:-}
unit=$root/etc/systemd/system/wemanageit-agent.service
# The apt and rpm packages keep the unit where packages do.
if [ ! -e "$unit" ] && [ -e "$root/usr/lib/systemd/system/wemanageit-agent.service" ]; then
	unit=$root/usr/lib/systemd/system/wemanageit-agent.service
fi
dropins=$root/etc/systemd/system/wemanageit-agent.service.d
identity=$root/var/lib/wemanageit-agent/identity.json
binary=$root/usr/local/bin/wemanageit-agent
# Every ExecStart the installer writes starts with this; options follow.
execstart='/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}'

fail() { printf 'wemanageit-agent: %s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }

fallback_ca=
fetch() { # url file [ca]
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 ${3:+--cacert "$3"} -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q ${3:+--ca-certificate="$3"} -O "$2" "$1"
	else
		fail "curl or wget is required"
	fi
}
download() { # url file
	fetch "$1" "$2" "$ca_file" && return 0
	# With --upgrade, Core may still use the authority an earlier install
	# kept in /etc/wemanageit/core-ca.pem.
	if [ -z "$ca_file" ] && [ -n "$fallback_ca" ] && fetch "$1" "$2" "$fallback_ca"; then
		ca_file=$fallback_ca
		return 0
	fi
	return 1
}

# The WeManageIt release signing key (internal/releasekey/release-signing.pub).
# The release job signs a manifest naming the SHA-256 of each agent binary
# Core serves, with this key; Core serves the manifest of its own release
# at /agent/v1/download/manifest.json and the signature at manifest.sig.
# The key is part of this script rather than downloaded: a Core or
# connection that serves another agent cannot serve a matching signature.
# Core replaces it only when WMI_RELEASE_PUBLIC_KEY gives a fork's key.
release_key='-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAExFd0/dMt93mwN2Vbab0QzHgeKT/0
YOy6MUiKVs75lsF+XgQ/Q96KEzsB1zQM2JGtv2X5F9h4EqYBrGa0odKNqQ==
-----END PUBLIC KEY-----'
release_key_file=

# verify_agent FILE PLATFORM checks a downloaded agent against the signed
# manifest of the release Core runs and refuses it when the signature or
# the SHA-256 does not match. When the signature cannot be checked at all
# (no openssl, nothing signed on Core), it refuses too, unless
# --insecure-skip-signature was given: then it checks the agent against the
# SHA256SUMS built into Core's image with the agent binaries, as before.
# --insecure-skip-checksum installs the agent whatever the checks say.
skip_checksum= skip_signature=
checksum_failed() {
	if [ -n "$skip_checksum" ]; then
		warn "$* (installing anyway: --insecure-skip-checksum)"
	else
		fail "$*. Run the command again, or pass --insecure-skip-checksum to install it anyway"
	fi
}
# signature_unavailable REASON returns 1 so the caller falls back to Core's
# checksum when the signature check was skipped, and stops otherwise.
signature_unavailable() {
	if [ -n "$skip_signature" ] || [ -n "$skip_checksum" ]; then
		warn "$*; checking the agent only against Core's checksum (--insecure-skip-signature)"
		return 1
	fi
	fail "$*. The agent's release signature cannot be checked, so nothing was installed. See docs/AGENT-SETUP.md; --insecure-skip-signature checks the agent only against Core's checksum (not recommended)"
}
# verify_signed FILE PLATFORM checks FILE against the signed release
# manifest; it returns 1 only when the check was skipped.
verify_signed() {
	command -v openssl >/dev/null 2>&1 || { signature_unavailable "openssl is not installed"; return 1; }
	sigdir=$(mktemp -d)
	if ! download "$core/agent/v1/download/manifest.json" "$sigdir/manifest.json" ||
		! download "$core/agent/v1/download/manifest.sig" "$sigdir/manifest.sig"; then
		rm -rf "$sigdir"
		signature_unavailable "Core serves no signed release manifest (a development build, or Core has not found its release yet)"
		return 1
	fi
	if [ -n "$release_key_file" ]; then
		cat "$release_key_file" >"$sigdir/key.pem" || { rm -rf "$sigdir"; fail "cannot read $release_key_file"; }
	else
		printf '%s\n' "$release_key" >"$sigdir/key.pem"
	fi
	# cosign sign-blob writes the signature in base64: ECDSA P-256 over the
	# manifest's SHA-256, or Ed25519 over the manifest, which openssl checks
	# from 3.0 (pkeyutl -rawin).
	if openssl pkey -pubin -in "$sigdir/key.pem" -noout -text 2>/dev/null | grep -qi ed25519 &&
		! openssl pkeyutl -help 2>&1 | grep -q -- -rawin; then
		rm -rf "$sigdir"
		signature_unavailable "the release key is an Ed25519 key, which this openssl ($(openssl version 2>/dev/null)) cannot check; OpenSSL 3.0 or later can"
		return 1
	fi
	ok=
	if tr -d '\r\n' <"$sigdir/manifest.sig" | openssl base64 -d -A -out "$sigdir/manifest.der" 2>/dev/null && [ -s "$sigdir/manifest.der" ]; then
		if openssl dgst -sha256 -verify "$sigdir/key.pem" -signature "$sigdir/manifest.der" "$sigdir/manifest.json" >/dev/null 2>&1 ||
			openssl pkeyutl -verify -pubin -inkey "$sigdir/key.pem" -rawin -in "$sigdir/manifest.json" -sigfile "$sigdir/manifest.der" >/dev/null 2>&1; then
			ok=1
		fi
	fi
	if [ -z "$ok" ]; then
		rm -rf "$sigdir"
		checksum_failed "the release manifest Core serves is not signed with the WeManageIt release key"
		return 0
	fi
	release=$(sed -n 's/^{"version":"\([^"]*\)".*/\1/p' "$sigdir/manifest.json")
	want=$(grep -o "\"$2\":\"sha256:[0-9a-f]*\"" "$sigdir/manifest.json" | head -1 | sed 's/.*"sha256:\([0-9a-f]*\)"$/\1/')
	rm -rf "$sigdir"
	if [ -z "$want" ]; then
		checksum_failed "the signed release ${release:-manifest} names no $2 agent"
		return 0
	fi
	got=$(sha256sum "$1" | cut -d' ' -f1)
	if [ "$got" = "$want" ]; then
		say "The agent matches the signed release ${release:-manifest}"
	else
		checksum_failed "the downloaded agent is not the one release ${release:-manifest} signed"
	fi
}
verify_agent() {
	verify_signed "$1" "$2" && return 0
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

# fetch_agent downloads Core's agent for this machine to $tmp, checks it and
# sets $version.
fetch_agent() {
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
}

# SSH Logins (Terminals): sshd trusts WeManageIt's SSH certificates
# through this drop-in, and the agent writes the files it names.
ssh_dropin=$root/etc/ssh/sshd_config.d/50-wemanageit.conf
ssh_dir=$root/etc/ssh/wemanageit

# sshd_ok checks sshd's configuration (skipped under WMI_INSTALL_ROOT).
sshd_ok() {
	[ -n "$root" ] && return 0
	sshd -t
}

reload_sshd() {
	systemctl reload ssh 2>/dev/null || systemctl reload sshd 2>/dev/null || warn "could not reload sshd; restart it to apply the change"
}

# setup_ssh_certificates makes sshd trust the SSH certificates Core
# issues through step-ca: the user authorities, this server's host
# certificate and one principals file per login, all written later by the
# agent in /etc/ssh/wemanageit. Until Core sets the server up there are no
# authorities, so nothing logs in with a certificate. sshd's own keys and
# authorized_keys keep working. A configuration sshd refuses is put back.
setup_ssh_certificates() {
	[ -f "$root/etc/ssh/ssh_host_ed25519_key.pub" ] || fail "--ssh-certificates needs OpenSSH and its Ed25519 host key (/etc/ssh/ssh_host_ed25519_key; create it with ssh-keygen -A)"
	grep -Eqi '^[[:space:]]*Include[[:space:]]+/etc/ssh/sshd_config\.d/\*(\.conf)?' "$root/etc/ssh/sshd_config" 2>/dev/null ||
		fail "--ssh-certificates: /etc/ssh/sshd_config does not include /etc/ssh/sshd_config.d/*.conf; add 'Include /etc/ssh/sshd_config.d/*.conf' at its top and run this again"
	install -d -m 0755 "$ssh_dir" "$ssh_dir/principals" "${ssh_dropin%/*}"
	[ -f "$ssh_dir/user_cas.pub" ] || { : >"$ssh_dir/user_cas.pub"; chmod 0644 "$ssh_dir/user_cas.pub"; }
	had=
	if [ -f "$ssh_dropin" ]; then cp -p "$ssh_dropin" "$ssh_dropin.bak"; had=1; fi
	{
		echo "# Written by the WeManageIt installer (--ssh-certificates): SSH Logins"
		echo "# from Terminals. Remove with install.sh --update-options without it."
		echo "TrustedUserCAKeys /etc/ssh/wemanageit/user_cas.pub"
		echo "HostCertificate /etc/ssh/wemanageit/ssh_host_ed25519_key-cert.pub"
		echo "AuthorizedPrincipalsFile /etc/ssh/wemanageit/principals/%u"
	} >"$ssh_dropin.new"
	chmod 0644 "$ssh_dropin.new"
	mv "$ssh_dropin.new" "$ssh_dropin"
	if ! sshd_ok; then
		if [ -n "$had" ]; then mv "$ssh_dropin.bak" "$ssh_dropin"; else rm -f "$ssh_dropin"; fi
		fail "sshd refused the configuration for SSH certificates, so it was put back as it was; check sshd -t"
	fi
	rm -f "$ssh_dropin.bak"
	reload_sshd
	say "sshd trusts WeManageIt's SSH certificates once Core sets this server up (Server › SSH Certificates)"
}

# remove_ssh_certificates stops sshd trusting them. The files in
# /etc/ssh/wemanageit stay, unused.
remove_ssh_certificates() {
	[ -f "$ssh_dropin" ] || return 0
	mv "$ssh_dropin" "$ssh_dropin.removed"
	if ! sshd_ok; then
		mv "$ssh_dropin.removed" "$ssh_dropin"
		fail "sshd refused its configuration without the SSH certificates drop-in, so it was left in place; check sshd -t"
	fi
	reload_sshd
	say "sshd no longer trusts WeManageIt's SSH certificates (the old drop-in is $ssh_dropin.removed)"
}

# managed_flags prints the agent flags for the options given.
managed_flags() {
	f=
	[ -z "$host_management" ] || f="$f -host-root /"
	[ -z "$backups" ] || f="$f -backups"
	[ -z "$machine_backups" ] || f="$f -machine-backups"
	[ -z "$builds" ] || f="$f -builds"
	[ "$backup_commands" != 1 ] || f="$f -backup-commands"
	[ "$projects" != 1 ] || f="$f -projects /var/lib/wemanageit-agent/projects"
	[ -z "$stack_dirs" ] || f="$f -stack-dirs $stack_dirs"
	[ -z "$terminal" ] || f="$f -terminal"
	[ -z "$os_updates" ] || f="$f -os-updates"
	[ -z "$host_scripts" ] || f="$f -host-scripts"
	# Kept while Host Scripts are off, so turning them on again does not
	# go back to root only.
	[ -z "$host_script_users" ] || f="$f -host-script-users $host_script_users"
	[ -z "$uptime" ] || f="$f -uptime"
	[ -z "$network_probes" ] || f="$f -network-probes"
	[ -z "$network_probes" ] || [ -z "$network_echo_port" ] || f="$f -network-echo-port $network_echo_port"
	[ -z "$jump" ] || f="$f -jump"
	[ -z "$jump" ] || [ -z "$jump_ports" ] || f="$f -jump-ports $jump_ports"
	[ -z "$jump" ] || [ -z "$jump_networks" ] || f="$f -jump-networks $jump_networks"
	[ -z "$system_roots" ] || f="$f -system-roots"
	[ -z "$ssh_certificates" ] || f="$f -tunnel"
	[ -z "$file_connector" ] || f="$f -file-connector $file_connector"
	[ "$compliance_tools" != 1 ] || f="$f -compliance-tools"
	[ "$plugin_relay" != 1 ] || f="$f -plugin-relay"
	[ "$docker_restricted" != 1 ] || f="$f -docker-restricted"
	[ "$profile" != workstation ] || f="$f -profile workstation"
	[ -z "$share" ] || f="$f -share $share"
	[ -z "$remote_assistance" ] || f="$f -remote-assistance"
	printf '%s' "$f"
}

# write_options KEPT writes install.conf, the drop-in with the agent's
# options: the ones given, then KEPT (other flags, such as -ca), with the
# sandbox changes each option needs. It is the only drop-in that should set
# ExecStart; with no options it is removed.
write_options() {
	dropin=$dropins/install.conf
	flags="$(managed_flags)$1"
	if [ -z "$flags" ]; then
		rm -f "$dropin"
		return
	fi
	install -d -m 0755 "$dropins"
	{
		echo "# Written by the WeManageIt installer with the options it was given."
		echo "# Change them with install.sh --update-options (docs/AGENT-SETUP.md);"
		echo "# other drop-ins must not set ExecStart, or these options are lost."
		echo "[Service]"
		echo "ExecStart="
		echo "ExecStart=$execstart$flags"
		# Adopted Git Stacks write into their own directories. The "-" lets
		# the agent start when one is removed later: without it, systemd
		# refuses to start the unit (226/NAMESPACE).
		[ -z "$stack_dirs" ] || echo "ReadWritePaths=-$(printf '%s' "$stack_dirs" | sed 's/,/ -/g')"
		# Backup policies read home directories.
		[ -z "$backups" ] || echo "ProtectHome=read-only"
		# Block images of logical volumes take LVM snapshots.
		[ -z "$machine_backups" ] || echo "ReadWritePaths=-/etc/lvm -/run/lock -/run/lvm"
		# Package managers write the system directories.
		[ -z "$os_updates" ] || echo "ProtectSystem=false"
		# Host Scripts need nothing here: they run in transient units that
		# systemd-run starts outside the sandbox.
		# Shells behave like an SSH session, so they leave the sandbox.
		[ -z "$terminal" ] || printf '%s\n' ProtectSystem=false ProtectHome=false PrivateTmp=false NoNewPrivileges=false
		# SSH Logins: the agent writes sshd's certificate files.
		[ -z "$ssh_certificates" ] || echo "ReadWritePaths=/etc/ssh/wemanageit"
	} >"$dropin.new"
	chmod 0644 "$dropin.new"
	mv "$dropin.new" "$dropin"
}

# effective_execstart prints the ExecStart systemd uses: the last one set
# in the unit and its drop-ins, read in systemd's order.
effective_execstart() {
	# shellcheck disable=SC2046
	awk '/^[[:space:]]*ExecStart=/ { sub(/^[[:space:]]*ExecStart=/, ""); v = $0 } END { print v }' "$unit" $(ls "$dropins"/*.conf 2>/dev/null | LC_ALL=C sort)
}

# require_enrolled stops unless a systemd agent is installed and enrolled.
require_enrolled() {
	[ -d "$root/run/systemd/system" ] || fail "systemd is not running here; --update-options and --upgrade are for the systemd service"
	[ -f "$unit" ] && [ -x "$binary" ] || fail "the wemanageit-agent service is not installed here; install it with the command from Add environment in Core"
	[ -s "$identity" ] || fail "the agent on this server is not enrolled yet ($identity)"
}

# check_stack_dirs stops when a --stack-dirs directory does not exist on
# this server: the sandbox could not mount it, and Git Stacks run elsewhere.
check_stack_dirs() {
	missing=
	set -f
	for d in $(printf '%s' "$stack_dirs" | tr ',' ' '); do
		[ -d "$root$d" ] || missing="${missing:+$missing, }$d"
	done
	set +f
	[ -z "$missing" ] && return 0
	fail "--stack-dirs: no directory $missing on this server. Give the directories your Stacks' containers run in; find them with
    docker inspect --format '{{index .Config.Labels \"com.docker.compose.project.working_dir\"}}' \$(docker ps -q)
(Komodo runs Stacks in /etc/komodo/stacks, and Stacks from linked repositories in /etc/komodo/repos)"
}

# keep_dirs FLAG VALUE keeps the agent's -projects or -stack-dirs when
# --update-options was not given --projects or --stack-dirs.
keep_dirs() {
	case "$1" in
	-projects)
		[ -z "$projects" ] || return 0
		if [ "$2" = /var/lib/wemanageit-agent/projects ]; then projects=1; else kept="$kept -projects $2"; fi
		;;
	-stack-dirs) [ -n "$stack_dirs" ] || stack_dirs=$2 ;;
	-host-script-users) [ -n "$host_script_users" ] || host_script_users=$2 ;;
	-profile) [ -n "$profile" ] || profile=$2 ;;
	-share) [ -n "$share" ] || share=$2 ;;
	-network-echo-port) [ -n "$network_echo_port" ] || network_echo_port=$2 ;;
	esac
}

# update_options sets the agent's options to exactly the ones given,
# keeping its identity and every flag the installer does not manage, and
# restarts it. Older layouts, where other drop-ins (terminal.conf,
# os-updates.conf, override.conf…) set ExecStart, are merged: their flags
# move to install.conf and their ExecStart lines are commented out (a copy
# of each file is kept), so no option is lost to "the last ExecStart wins".
update_options() {
	require_enrolled
	current=$(effective_execstart)
	case "$current" in
	"$execstart" | "$execstart "*) ;;
	*) fail "the agent's ExecStart is not the installer's ($current); change its options by hand (docs/AGENT-SETUP.md)" ;;
	esac
	before=${current#"$execstart"}
	# Keep what the installer does not manage, in order. The agent's
	# projects and stack directories are kept unless given again.
	kept= skip=
	set -f
	for t in $before; do
		if [ -n "$skip" ]; then
			keep_dirs "$skip" "$t"
			skip=
			continue
		fi
		case "$t" in
		-host-root | -projects | -stack-dirs | -host-script-users | -file-connector | -network-echo-port | -jump-ports | -jump-networks | -profile | -share) skip=$t ;;
		-jump | -jump=* | -jump-ports=* | -jump-networks=*) ;;
		-file-connector=*) ;;
		-projects=* | -stack-dirs=* | -host-script-users=* | -network-echo-port=* | -profile=* | -share=*) keep_dirs "${t%%=*}" "${t#*=}" ;;
		-host-root=* | -backups | -machine-backups | -builds | -terminal | -os-updates | -host-scripts | -uptime | -network-probes | -system-roots | -tunnel | -remote-assistance) ;;
		-docker-restricted | -docker-restricted=true) [ -n "$docker_restricted" ] || docker_restricted=1 ;;
		-docker-restricted=*) [ -n "$docker_restricted" ] || docker_restricted=0 ;;
		-backup-commands | -backup-commands=true) [ -n "$backup_commands" ] || backup_commands=1 ;;
		-backup-commands=*) [ -n "$backup_commands" ] || backup_commands=0 ;;
		-compliance-tools | -compliance-tools=true) [ -n "$compliance_tools" ] || compliance_tools=1 ;;
		-compliance-tools=*) [ -n "$compliance_tools" ] || compliance_tools=0 ;;
		-plugin-relay | -plugin-relay=true) [ -n "$plugin_relay" ] || plugin_relay=1 ;;
		-plugin-relay=*) [ -n "$plugin_relay" ] || plugin_relay=0 ;;
		*) kept="$kept $t" ;;
		esac
	done
	set +f
	stamp=$(date +%Y%m%d%H%M%S)
	moved=
	for f in "$dropins"/*.conf; do
		[ -f "$f" ] && [ "${f##*/}" != install.conf ] || continue
		grep -q '^[[:space:]]*ExecStart=' "$f" || continue
		cp -p "$f" "$f.$stamp.bak"
		sed 's/^\([[:space:]]*ExecStart=.*\)$/# Moved to install.conf by install.sh --update-options: \1/' "$f.$stamp.bak" >"$f"
		moved="$moved $f"
		say "Moved the ExecStart in $f to install.conf (a copy is in $f.$stamp.bak; its other settings still apply)"
	done
	had_install=
	if [ -f "$dropins/install.conf" ]; then
		cp -p "$dropins/install.conf" "$dropins/install.conf.$stamp.bak"
		had_install=1
	fi
	if [ -n "$ssh_certificates" ]; then setup_ssh_certificates; else remove_ssh_certificates; fi
	write_options "$kept"
	after=$(managed_flags)$kept
	say "Agent options: ${before# }"
	say "          now: ${after# }"
	if [ -z "$system_roots" ] && grep -q '^WMI_SYSTEM_ROOTS=true' "$root/etc/wemanageit/agent.env" 2>/dev/null; then
		echo "    WMI_SYSTEM_ROOTS=true in /etc/wemanageit/agent.env still applies"
	fi
	if [ "$docker_restricted" != 1 ] && grep -q '^WMI_DOCKER_RESTRICTED=true' "$root/etc/wemanageit/agent.env" 2>/dev/null; then
		echo "    WMI_DOCKER_RESTRICTED=true in /etc/wemanageit/agent.env still applies"
	fi
	restart_agent && return 0
	# The agent does not run with the new options: put the drop-ins back
	# as they were, so the server is not left offline.
	journalctl -u wemanageit-agent -n 20 --no-pager >&2 || true
	set -f
	for f in $moved; do cp -p "$f.$stamp.bak" "$f"; done
	set +f
	if [ -n "$had_install" ]; then
		cp -p "$dropins/install.conf.$stamp.bak" "$dropins/install.conf"
	else
		rm -f "$dropins/install.conf"
	fi
	systemctl daemon-reload
	systemctl restart wemanageit-agent || true
	fail "the agent did not stay running with the new options, so the previous ones are back. Check the log above"
}

# restart_agent restarts the service and checks it stays up for about 15
# seconds; systemd restarts a failing agent, so one check is not enough.
restart_agent() {
	systemctl daemon-reload
	systemctl restart wemanageit-agent || return 1
	sleep 5
	i=0
	while [ $i -lt 5 ]; do
		systemctl is-active --quiet wemanageit-agent || return 1
		i=$((i + 1))
		sleep 2
	done
	say "The agent restarted. Logs: journalctl -u wemanageit-agent -f"
}

# remove_secret_files removes the folders the agent wrote config files into,
# each of which holds its record, and nothing else there.
remove_secret_files() {
	{
		echo /run/wemanageit-files
		cat "$unit" "$dropins"/*.conf "$root/etc/wemanageit/agent.env" "$root/opt/wemanageit-agent/compose.yaml" 2>/dev/null |
			sed -n 's/.*-secret-files[=", ]*\(\/[^", ]*\).*/\1/p; s/.*WMI_SECRET_FILES[=:" ]*\(\/[^" ]*\).*/\1/p'
	} | sort -u | while IFS= read -r dir; do
		for record in "$root$dir"/*/.wmi-files.json; do
			[ -f "$record" ] || continue
			[ -L "${record%/*}" ] && continue
			rm -rf "${record%/*}"
			say "Removed the config files in ${record%/*}"
		done
	done
}

# uninstall_agent stops the agent first, so that it writes nothing again.
uninstall_agent() {
	if [ "$method" = docker ]; then
		compose=$root/opt/wemanageit-agent/compose.yaml
		[ -f "$compose" ] || fail "there is no $compose here"
		docker compose -f "$compose" down || fail "the agent's container could not be stopped, so nothing was removed"
		remove_secret_files
		say "The agent is stopped. Its settings and data are still in /opt/wemanageit-agent and its volumes"
		return
	fi
	systemctl disable --now wemanageit-agent || fail "the wemanageit-agent service could not be stopped, so nothing was removed"
	remove_secret_files
	rm -f "$unit" "$dropins/install.conf" "$binary" "$binary.previous"
	rmdir "$dropins" 2>/dev/null || true
	systemctl daemon-reload || true
	say "The agent is removed. Its identity and data are still in /var/lib/wemanageit-agent, its settings in /etc/wemanageit"
	echo "    Revoke the server in Core too: Servers"
}

# upgrade_agent replaces the agent with Core's version: the current binary
# is kept as wemanageit-agent.previous and put back when the new one does
# not stay running.
upgrade_agent() {
	require_enrolled
	old=$("$binary" -version 2>/dev/null || echo unknown)
	fetch_agent
	if [ "$version" = "$old" ]; then
		say "The agent already runs $version"
		return 0
	fi
	cp -p "$binary" "$binary.previous"
	install -m 0755 "$tmp" "$binary.new"
	mv "$binary.new" "$binary"
	say "Installed wemanageit-agent $version (the previous agent, $old, is $binary.previous)"
	if restart_agent; then
		return 0
	fi
	journalctl -u wemanageit-agent -n 20 --no-pager >&2 || true
	install -m 0755 "$binary.previous" "$binary.new"
	mv "$binary.new" "$binary"
	systemctl restart wemanageit-agent || true
	fail "the new agent did not stay running, so $old is back. Check the log above"
}

install_systemd() {
	[ -d /run/systemd/system ] || fail "systemd is not running here; rerun the command with --method docker"
	[ "$profile" = workstation ] || command -v docker >/dev/null 2>&1 || warn "Docker is not installed: containers and stacks on this server will not work until it is"
	if [ -n "$backups" ] && ! command -v restic >/dev/null 2>&1; then
		warn "restic 0.17 or later is needed on PATH for backup policies"
	fi
	if [ -s "$identity" ]; then
		[ -n "$force" ] || fail "this server is already enrolled ($identity). To change its options, rerun with --update-options; to upgrade the agent, with --upgrade (neither needs a key). --force enrols it again as a new server"
		systemctl stop wemanageit-agent 2>/dev/null || true
		mv "$identity" "$identity.$(date +%Y%m%d%H%M%S).bak"
	fi
	fetch_agent
	install -m 0755 "$tmp" "$binary"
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

	unit=/etc/systemd/system/wemanageit-agent.service
	cat >"$unit" <<'UNIT'
[Unit]
Description=WeManageIt outbound server agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
User=root
UMask=0077
StateDirectory=wemanageit-agent
# Memory for config files, used when agent.env sets
# WMI_SECRET_FILES=/run/wemanageit-files. They go when the agent stops, unless Core says otherwise.
RuntimeDirectory=wemanageit-files
RuntimeDirectoryMode=0711
RuntimeDirectoryPreserve=yes
EnvironmentFile=/etc/wemanageit/agent.env
ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}
# An agent that was killed or crashed could not empty that folder itself.
ExecStopPost=-/usr/local/bin/wemanageit-agent -drop-secret-files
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

	kept=
	if [ -n "$ca_file" ]; then
		install -m 0644 "$ca_file" /etc/wemanageit/core-ca.pem
		kept=" -ca /etc/wemanageit/core-ca.pem"
	fi
	[ -z "$ssh_certificates" ] || setup_ssh_certificates
	write_options "$kept"
	chmod 0644 "$unit"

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

# yaml quotes a value for the compose file: as data, never as a printf format,
# without control characters (a newline would start another YAML key).
yaml() { printf '"%s"' "$(printf '%s' "$1" | tr -d '\000-\037' | sed 's/\\/\\\\/g; s/"/\\"/g')"; }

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
	[ -z "$ssh_certificates" ] || warn "SSH certificates need the systemd service; skipping --ssh-certificates"
	[ -z "$file_connector" ] || warn "LAN connectors need the systemd service; skipping --file-connector"
	[ -z "$host_scripts" ] || warn "Host Scripts need the systemd service; skipping --host-scripts"
	[ -z "$os_updates" ] || warn "OS updates need the systemd service here (see docs/AGENT-SETUP.md for containers); skipping --os-updates"
	[ "$compliance_tools" != 1 ] || warn "compliance tools need the systemd service; skipping --compliance-tools"
	[ "$projects" != 1 ] || warn "Git Stack files need the systemd service; skipping --projects"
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
		[ "$backup_commands" != 1 ] || echo "      - -backup-commands"
		[ "$plugin_relay" != 1 ] || echo "      - -plugin-relay"
		[ -z "$uptime" ] || echo "      - -uptime"
		[ -z "$network_probes" ] || echo "      - -network-probes"
		[ -z "$network_probes" ] || [ -z "$network_echo_port" ] || echo "      - -network-echo-port=$network_echo_port"
		[ -z "$jump" ] || echo "      - -jump"
		[ -z "$jump" ] || [ -z "$jump_ports" ] || echo "      - -jump-ports=$jump_ports"
		[ -z "$jump" ] || [ -z "$jump_networks" ] || echo "      - -jump-networks=$jump_networks"
		[ -z "$system_roots" ] || echo "      - -system-roots"
		[ "$docker_restricted" != 1 ] || echo "      - -docker-restricted"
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
		--no-projects) projects=0; shift ;;
		--backup-commands) backup_commands=1; shift ;;
		--no-backup-commands) backup_commands=0; shift ;;
		--compliance-tools) compliance_tools=1; shift ;;
		--no-compliance-tools) compliance_tools=0; shift ;;
		--plugin-relay) plugin_relay=1; shift ;;
		--no-plugin-relay) plugin_relay=0; shift ;;
		--stack-dirs) stack_dirs=${2:-}; shift 2 ;;
		--terminal) terminal=1; shift ;;
		--uptime) uptime=1; shift ;;
		--network-probes) network_probes=1; shift ;;
		--network-echo-port) network_echo_port=${2:-}; shift 2 ;;
		--jump) jump=1; shift ;;
		--jump-ports) jump_ports=${2:-}; shift 2 ;;
		--jump-networks) jump_networks=${2:-}; shift 2 ;;
		--os-updates) os_updates=1 host_management=1; shift ;;
		--host-scripts) host_scripts=1; shift ;;
		--host-script-users) host_script_users=${2:-}; shift 2 ;;
		--profile) profile=${2:-}; shift 2 ;;
		--share) share=${2:-}; shift 2 ;;
		--remote-assistance) remote_assistance=1; shift ;;
		--system-roots) system_roots=1; shift ;;
		--ssh-certificates) ssh_certificates=1; shift ;;
		--file-connector) file_connector=${2:-}; shift 2 ;;
		--docker-restricted) docker_restricted=1; shift ;;
		--no-docker-restricted) docker_restricted=0; shift ;;
		--update-options) mode=update; shift ;;
		--upgrade) mode=upgrade; shift ;;
		--uninstall) mode=uninstall; shift ;;
		--force) force=1; shift ;;
		--ca-file) ca_file=${2:-}; shift 2 ;;
		--ca-sha256) ca_sha256=${2:-}; shift 2 ;;
		--insecure-skip-checksum) skip_checksum=1; shift ;;
		--insecure-skip-signature) skip_signature=1; shift ;;
		--release-key) release_key_file=${2:-}; shift 2 ;;
		*) fail "unknown option $1" ;;
		esac
	done

	[ "$(id -u)" -eq 0 ] || fail "run as root, for example with sudo"
	[ "$(uname -s)" = Linux ] || fail "this installer supports Linux; see docs/AGENT-SETUP.md for macOS and Windows"
	if [ -n "$stack_dirs" ]; then
		[ "$method" = systemd ] || fail "--stack-dirs needs the systemd method"
		case ",$stack_dirs," in *[!A-Za-z0-9_.,/-]* | *,[!/]* | *,/,*) fail "--stack-dirs takes absolute directories other than /, separated by commas" ;; esac
		check_stack_dirs
	fi
	if [ -n "$host_script_users" ]; then
		case ",$host_script_users," in *[!a-z0-9_.,-]* | *,[!a-z_]*) fail "--host-script-users takes user names separated by commas, such as root,deploy" ;; esac
	fi
	case "$profile" in
	'' | server) ;;
	workstation)
		[ "$method" = systemd ] || fail "--profile workstation needs the systemd method"
		host_management=1
		;;
	*) fail "--profile is server or workstation" ;;
	esac
	if [ -n "$share" ]; then
		for s in $(printf '%s' "$share" | tr ',' ' '); do
			case "$s" in packages | services | sessions | network | compliance | containers | none) ;; *) fail "--share takes packages, services, sessions, network, compliance, containers or none, separated by commas" ;; esac
		done
	fi
	if [ -n "$remote_assistance" ]; then
		[ "$method" = systemd ] || fail "--remote-assistance needs the systemd method"
		host_management=1
		command -v x11vnc >/dev/null 2>&1 || warn "remote assistance needs x11vnc; install it with this system's package manager"
		command -v zenity >/dev/null 2>&1 || command -v kdialog >/dev/null 2>&1 || warn "remote assistance needs zenity or kdialog to ask the person at this computer; install one of them"
	fi
	if [ -n "$network_echo_port" ]; then
		case "$network_echo_port" in *[!0-9]* | 0*) fail "--network-echo-port takes a port number, such as 8621" ;; esac
		[ "$network_echo_port" -le 65535 ] || fail "--network-echo-port takes a port number, such as 8621"
		[ -n "$network_probes" ] || fail "--network-echo-port needs --network-probes"
	fi
	if [ -n "$jump_ports" ]; then
		case ",$jump_ports," in *[!0-9,]* | *,,*) fail "--jump-ports takes port numbers separated by commas, such as 22,2222" ;; esac
	fi
	if [ -n "$jump_networks" ]; then
		case ",$jump_networks," in *[!0-9A-Fa-f:./,]* | *,,*) fail "--jump-networks takes networks or addresses separated by commas, such as 10.20.0.0/16" ;; esac
	fi
	if [ -z "$jump" ] && [ -n "$jump_ports$jump_networks" ]; then
		fail "--jump-ports and --jump-networks need --jump"
	fi
	case "$file_connector" in
	'' | nfs) ;;
	smb | *smb*) fail "--file-connector: SMB is not available; use nfs (docs/FILE-SHARING.md#smb)" ;;
	*) fail "--file-connector takes nfs" ;;
	esac
	if [ "$mode" = uninstall ]; then
		uninstall_agent
		return
	fi
	# Changing an enrolled agent needs no key; options need no download.
	if [ "$mode" = update ]; then
		[ "$method" = systemd ] || fail "--update-options is for the systemd service; for a container, edit /opt/wemanageit-agent/compose.yaml"
		update_options
		return
	fi
	if [ -z "$core" ] && [ "$mode" = upgrade ] && [ -r "$root/etc/wemanageit/agent.env" ]; then
		core=$(sed -n 's/^WMI_CORE=//p' "$root/etc/wemanageit/agent.env" | head -1)
	fi
	core=${core%/}
	case "$core" in https://?*) ;; *) fail "--core must be Core's HTTPS address" ;; esac
	if [ "$mode" = upgrade ]; then
		[ "$method" = systemd ] || fail "--upgrade is for the systemd service; upgrade a container from Settings → Versions in Core"
		[ -z "$ca_file" ] || { copy=$(mktemp); cat "$ca_file" >"$copy" || fail "cannot read $ca_file"; ca_file=$copy; }
		# A Core with its own authority, which an earlier install kept.
		[ -r "$root/etc/wemanageit/core-ca.pem" ] && fallback_ca=$root/etc/wemanageit/core-ca.pem
		upgrade_agent
		return
	fi
	[ -n "$key" ] || fail "the onboarding key is missing (WMI_ONBOARDING_KEY); copy the whole command from Add environment in Core"
	# New installs refuse what would give Core the host through Docker
	# unless told otherwise (docs/AGENT-SETUP.md).
	[ -n "$docker_restricted" ] || docker_restricted=1
	if [ "$docker_restricted" = 1 ] && [ -n "$builds" ] && [ "$method" != recovery ]; then
		warn "image builds are refused with the Docker restriction; add --no-docker-restricted to allow them on this server"
	fi
	[ -n "$name" ] || name=$(uname -n)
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
