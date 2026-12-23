#!/bin/sh
# Installs and removes the agent the package carries. The package keeps its
# copy in /usr/lib/wemanageit-agent and this puts it where the agent runs
# from, /usr/local/bin, which upgrades from Core replace too
# (docs/UPGRADES.md). So a package never puts back an older agent than the
# one Core installed, and neither channel breaks the other.
#
#   agent-files.sh install   after the package is installed or upgraded
#   agent-files.sh stop      before it is removed
#   agent-files.sh remove    after it is removed
#   agent-files.sh purge     also the identity and the settings
set -eu
# Fixed: root runs this, so no environment variable changes it. The tests run
# a copy with other values (test.sh).
root=''
settle=5
from=$root/usr/lib/wemanageit-agent/wemanageit-agent
to=$root/usr/local/bin/wemanageit-agent
systemd() { [ -n "$root" ] || [ -d /run/systemd/system ]; }

# newer A B: version A is later than version B, or B is not a version.
newer() {
	case $2 in [0-9]*.[0-9]*.[0-9]*) ;; *) return 0 ;; esac
	[ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n 1)" = "$1" ]
}

put() {
	install -m 0755 "$1" "$to.new"
	mv -f "$to.new" "$to"
}

case ${1:-} in
install)
	if systemd; then systemctl daemon-reload || true; fi
	mkdir -p "$(dirname "$to")"
	have=
	[ ! -x "$to" ] || have=$("$to" -version 2>/dev/null || echo unknown)
	want=$("$from" -version)
	if [ -n "$have" ] && ! newer "$want" "$have"; then
		[ "$have" = "$want" ] || echo "wemanageit-agent $have stays: it is newer than this package's $want"
		exit 0
	fi
	running=
	if systemd && systemctl is-active --quiet wemanageit-agent; then running=1; fi
	[ -z "$have" ] || cp -p "$to" "$to.previous"
	put "$from"
	if [ -z "$have" ]; then
		[ -s "$root/var/lib/wemanageit-agent/identity.json" ] || echo "Connect this server to Core with: sudo wemanageit-agent-setup --core https://core.example.com"
		exit 0
	fi
	[ -n "$running" ] || exit 0
	systemctl restart wemanageit-agent || true
	sleep "$settle"
	if ! systemctl is-active --quiet wemanageit-agent; then
		put "$to.previous"
		systemctl restart wemanageit-agent || true
		echo "wemanageit-agent $want did not stay running, so $have is back. See journalctl -u wemanageit-agent" >&2
		exit 1
	fi
	;;
stop)
	if systemd; then systemctl disable --now wemanageit-agent >/dev/null 2>&1 || true; fi
	;;
remove | purge)
	rm -f "$to" "$to.previous" "$to.new"
	if systemd; then systemctl daemon-reload || true; fi
	[ "$1" = purge ] || exit 0
	rm -f "$root/etc/wemanageit/enrollment.key" "$root/etc/wemanageit/agent.env" "$root/etc/wemanageit/core-ca.pem"
	rm -f "$root/etc/systemd/system/wemanageit-agent.service.d/install.conf"
	rmdir "$root/etc/systemd/system/wemanageit-agent.service.d" "$root/etc/wemanageit" 2>/dev/null || true
	state=$root/var/lib/wemanageit-agent
	rm -f "$state/identity.json" "$state"/identity.json.*.bak
	rm -rf "$state/upgrade"
	# Stacks' project files are data, so they stay.
	if [ -d "$state" ] && ! rmdir "$state" 2>/dev/null; then
		echo "$state still holds files of this server's Stacks; delete it when you no longer need them"
	fi
	;;
*)
	echo "usage: agent-files.sh install|stop|remove|purge" >&2
	exit 2
	;;
esac
