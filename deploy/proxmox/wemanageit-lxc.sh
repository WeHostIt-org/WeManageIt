#!/bin/sh
# Makes a Debian container on this Proxmox VE node and installs WeManageIt
# in it with a release's installer. Run it as root on the node, with the
# installer and its checksum beside each other. Docs: docs/INSTALL.md.
#
#   sh wemanageit-lxc.sh --installer ./wemanageit-install.sh [options]
#
# Options:
#   --installer FILE    the release's installer; FILE.sha256 must be beside it
#   --id ID             the container's ID (default: the next free one)
#   --name NAME         its host name (default wemanageit)
#   --storage NAME      where its disk goes (default local-lvm)
#   --template-storage NAME  where the Debian template is kept (default local)
#   --bridge NAME       its network bridge (default vmbr0)
#   --ip ADDRESS/BITS   a fixed address, with --gateway (default: DHCP)
#   --gateway ADDRESS
#   --disk GB           (default 32)
#   --memory MB         (default 4096)
#   --cores N           (default 2)
#   --edition NAME      full (default), status, observe, vulnerabilities or backup
#   --hostnames NAMES   names and addresses people will use, for the certificate
#   --listen ADDRESS    the container's address people reach it at (default
#                       0.0.0.0: every address the container has)
#   --docker-socket     let WeManageIt control the container's Docker engine,
#                       which is as much as root in the container
#   --dry-run           print what would run and change nothing
#   --yes               do not ask
#
# The container is unprivileged with nesting on, which Docker needs. It gets
# no password: open it from the node with pct enter ID. Debian's own signed
# packages provide Docker; nothing is piped from the internet into a shell.
set -eu

INSTALLER='' ID='' NAME=wemanageit STORAGE=local-lvm TEMPLATES=local BRIDGE=vmbr0 IP=dhcp GATEWAY=''
DISK=32 MEMORY=4096 CORES=2 EDITION=full HOSTNAMES='' DRY='' YES=''
LISTEN=0.0.0.0 SOCKET=''

say() { printf '%s\n' "$*"; }
fail() { printf 'error: %s\n' "$*" >&2; exit 1; }
need() { [ $# -ge 2 ] && [ -n "$2" ] || fail "$1 needs a value"; }
while [ $# -gt 0 ]; do
	case $1 in
	--installer) need "$@"; INSTALLER=$2; shift ;;
	--id) need "$@"; ID=$2; shift ;;
	--name) need "$@"; NAME=$2; shift ;;
	--storage) need "$@"; STORAGE=$2; shift ;;
	--template-storage) need "$@"; TEMPLATES=$2; shift ;;
	--bridge) need "$@"; BRIDGE=$2; shift ;;
	--ip) need "$@"; IP=$2; shift ;;
	--gateway) need "$@"; GATEWAY=$2; shift ;;
	--disk) need "$@"; DISK=$2; shift ;;
	--memory) need "$@"; MEMORY=$2; shift ;;
	--cores) need "$@"; CORES=$2; shift ;;
	--edition) need "$@"; EDITION=$2; shift ;;
	--hostnames) need "$@"; HOSTNAMES=$2; shift ;;
	--listen) need "$@"; LISTEN=$2; shift ;;
	--docker-socket) SOCKET=1 ;;
	--dry-run) DRY=1 ;;
	--yes | -y) YES=1 ;;
	--help | -h) sed -n '2,/^set -eu/p' "$0" | sed -e '/^set -eu/d' -e 's/^# \{0,1\}//'; exit 0 ;;
	*) fail "unknown option $1 (see --help)" ;;
	esac
	shift
done

number() {
	case $2 in '' | *[!0-9]*) fail "$1 must be a number" ;; esac
	[ "$2" -ge "$3" ] || fail "$1 must be at least $3"
}
word() {
	case $2 in *[!A-Za-z0-9._-]*) fail "$1 has a character that is not allowed: $2" ;; esac
}
number --disk "$DISK" 16
number --memory "$MEMORY" 2048
number --cores "$CORES" 1
[ -z "$ID" ] || number --id "$ID" 100
word --name "$NAME"
word --storage "$STORAGE"
word --template-storage "$TEMPLATES"
word --bridge "$BRIDGE"
case $IP$GATEWAY in *[!A-Fa-f0-9.:/dhcp]*) fail "--ip or --gateway is not an address" ;; esac
case $IP in dhcp) ;; */*) ;; *) fail "--ip needs its network's bits, such as 192.0.2.10/24" ;; esac
case $HOSTNAMES in *[!A-Za-z0-9.,:-]*) fail "--hostnames has a character that is not allowed" ;; esac
case $LISTEN in *[!0-9A-Fa-f.:]*) case $LISTEN in \[*[!0-9A-Fa-f:]*\]) fail "--listen is not an address" ;; \[*\]) ;; *) fail "--listen is not an address" ;; esac ;; esac
case $EDITION in full | status | observe | vulnerabilities | backup) ;; *) fail "--edition must be full, status, observe, vulnerabilities or backup" ;; esac

[ -n "$INSTALLER" ] || fail "--installer is needed: the release's wemanageit-install.sh"
[ -f "$INSTALLER" ] || fail "$INSTALLER does not exist"
[ -f "$INSTALLER.sha256" ] || fail "$INSTALLER.sha256 does not exist; take it from the release too"
want=$(cut -d' ' -f1 "$INSTALLER.sha256")
got=$(sha256sum "$INSTALLER" | cut -d' ' -f1)
[ -n "$want" ] && [ "$want" = "$got" ] || fail "$INSTALLER does not match its checksum; do not run it"

for tool in pct pveam pvesh pvesm; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool is missing: run this on a Proxmox VE node"
done
[ "$(id -u)" = 0 ] || fail "run this as root"
pvesm status --storage "$STORAGE" >/dev/null 2>&1 || fail "there is no storage called $STORAGE; choose one with --storage"
ID=${ID:-$(pvesh get /cluster/nextid)}
number --id "$ID" 100
if pct status "$ID" >/dev/null 2>&1; then fail "container $ID exists already; this never changes one it did not make"; fi

run() {
	if [ -n "$DRY" ]; then say "+ $*"; else "$@"; fi
}

template=$(pveam list "$TEMPLATES" 2>/dev/null | awk '$1 ~ /debian-13-standard/ { print $1 }' | sort -V | tail -n 1)
if [ -z "$template" ]; then
	name=$(pveam available --section system | awk '$2 ~ /^debian-13-standard/ { print $2 }' | sort -V | tail -n 1)
	[ -n "$name" ] || fail "no Debian 13 template is available; run pveam update and try again"
	template=$TEMPLATES:vztmpl/$name
	fetch=$name
else
	fetch=''
fi

net=name=eth0,bridge=$BRIDGE,ip=$IP
[ -z "$GATEWAY" ] || net=$net,gw=$GATEWAY
say "Container $ID ($NAME): $CORES cores, $MEMORY MB of memory, $DISK GB on $STORAGE, $net"
say "WeManageIt answers on $LISTEN port 9387 of the container: whoever can reach that can open it."
[ -z "$SOCKET" ] || say "WARNING: it will control the container's Docker engine, which is as much as root in the container."
if [ -z "$YES$DRY" ]; then
	[ -t 0 ] || fail "run again with --yes to agree without being asked"
	printf 'Make it? [y/N] '
	read -r answer
	case $answer in y | Y | yes) ;; *) fail "stopped; nothing was changed" ;; esac
fi

# Proxmox checks the template against its signed list.
[ -z "$fetch" ] || run pveam download "$TEMPLATES" "$fetch"
run pct create "$ID" "$template" --hostname "$NAME" --unprivileged 1 --features nesting=1,keyctl=1 \
	--cores "$CORES" --memory "$MEMORY" --swap 512 --rootfs "$STORAGE:$DISK" --net0 "$net" --onboot 1
run pct start "$ID"

i=0
while [ -z "$DRY" ] && ! pct exec "$ID" -- getent hosts deb.debian.org >/dev/null 2>&1; do
	i=$((i + 1))
	[ "$i" -lt 30 ] || fail "container $ID has no network yet. Check --bridge and --ip, then remove it with pct destroy $ID and try again"
	sleep 2
done
run pct exec "$ID" -- sh -c 'export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get upgrade -y -qq && apt-get install -y -qq --no-install-recommends docker.io docker-cli docker-compose ca-certificates iptables'
run pct push "$ID" "$INSTALLER" /root/wemanageit-install.sh --perms 0700
set -- --yes --edition "$EDITION" --listen "$LISTEN"
[ -z "$SOCKET" ] || set -- "$@" --docker-socket
[ -z "$HOSTNAMES" ] || set -- "$@" --hostnames "$HOSTNAMES"
if ! run pct exec "$ID" -- sh /root/wemanageit-install.sh install "$@"; then
	fail "the installer stopped. Container $ID is kept: open it with pct enter $ID and run sh /root/wemanageit-install.sh install again"
fi
say ''
say "WeManageIt runs in container $ID. Open it from this node with: pct enter $ID"
