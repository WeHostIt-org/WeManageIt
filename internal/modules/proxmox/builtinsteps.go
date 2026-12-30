package proxmox

import "strings"

// builtinPrefix starts the ID of a step WeManageIt ships ready to use.
const builtinPrefix = "builtin:"

// newGuest is a shell test: true while the script sets up a new guest,
// false when a profile is applied to a guest that already exists.
const newGuest = `[ "${WMI_ADOPT:-0}" != 1 ]`

// restartFlag asks the bootstrap to restart the guest once every step ran
// and the results are reported (script).
const restartFlag = "/run/wemanageit-restart"

// aptPrelude is what both steps need of apt. On a first boot the system's
// own apt timers may hold its locks, so both commands wait for them.
const aptPrelude = `export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a
command -v apt-get >/dev/null || { echo "This step needs apt: use it on Debian or Ubuntu"; exit 1; }
apt_get() { apt-get -q -y -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"; }
apt_update() {
  n=0
  until apt_get update; do
    n=$((n+1))
    [ "$n" -lt 10 ] || { echo "apt could not read its package lists"; return 1; }
    sleep 6
  done
}
`

// wantedPackages lists the chosen packages in $want, and refuses what is
// not a package name.
const wantedPackages = `set -f
want=$(printf '%s ' {{essentials|q}} {{terminal|q}} {{troubleshooting|q}} {{more|q}} | tr ',\n\t' '   ')
if [ {{guestAgent|q}} = yes ] && [ {{role|q}} != lxc ]; then want="$want qemu-guest-agent"; fi
for p in $want; do
  case $p in [!a-z0-9]*|*[!a-z0-9.+-]*) echo "$p is not a Debian package name"; exit 1;; esac
done
installed() { dpkg-query -W -f='${Status}' "$1" 2>/dev/null | grep -q 'ok installed'; }
`

// builtinSteps are always in the Step Library, ready for any profile. They
// are part of WeManageIt, not rows an administrator owns: they cannot be
// edited or removed, and a new version of WeManageIt updates them.
var builtinSteps = []Step{
	{ID: builtinPrefix + "setup-update", Name: "Update packages during setup", Kind: "typed", OS: []string{"debian", "ubuntu"},
		Description: "Brings every installed package up to date once, while the guest is set up. It does not turn on automatic updates.",
		Params: []StepParam{
			{Name: "restart", Label: "Restart Afterwards If an Update Needs It", Type: "checkbox", Default: "yes"},
		},
		// upgrade --with-new-pkgs brings new kernels but never removes a
		// package. The note holds the guest's ID, so a guest cloned from
		// this one is updated again.
		Apply: "set -e\n" + aptPrelude + `core() { dpkg-query -W -f='${Package} ${Version}\n' libc6 systemd 2>/dev/null || true; }
before=$(core)
apt_update
apt_get upgrade --with-new-pkgs
install -d -m 755 /var/lib/wemanageit
echo {{guest.vmid|q}} > /var/lib/wemanageit/updated-during-setup
newest=$(ls /boot/vmlinuz-* 2>/dev/null | sort -V | tail -n 1)
why=
if [ -f /run/reboot-required ]; then why="an update asks for it"
elif [ -n "$newest" ] && [ "$newest" != "/boot/vmlinuz-$(uname -r)" ]; then why="a newer kernel is installed"
elif [ "$before" != "$(core)" ]; then why="the system's core libraries changed"
fi
if [ -z "$why" ]; then echo "No restart is needed"
elif [ {{restart|q}} != yes ]; then echo "Restart this guest when it suits you: $why"
elif ` + newGuest + `; then echo "The guest restarts after the last step: $why"; : > ` + restartFlag + `
else echo "Restart this guest when it suits you: $why. WeManageIt restarts only guests it is creating"
fi`,
		Check: `grep -qxF {{guest.vmid|q}} /var/lib/wemanageit/updated-during-setup`},
	{ID: builtinPrefix + "install-packages", Name: "Install packages", Kind: "typed", OS: []string{"debian", "ubuntu"},
		Description: "Installs Docker and the packages you tick. Docker comes from Docker's own repository, with Compose and Buildx.",
		Params: []StepParam{
			{Name: "docker", Label: "Docker Engine and Compose", Type: "checkbox", Group: "Services"},
			{Name: "guestAgent", Label: "QEMU Guest Agent", Type: "checkbox", Group: "Services"},
			{Name: "essentials", Label: "Essentials", Type: "multiselect", Options: []string{"sudo", "curl", "wget", "ca-certificates", "gnupg", "git", "unzip", "rsync"}},
			{Name: "terminal", Label: "Terminal", Type: "multiselect", Options: []string{"vim", "nano", "tmux", "htop"}},
			{Name: "troubleshooting", Label: "Troubleshooting", Type: "multiselect", Options: []string{"jq", "bind9-dnsutils", "net-tools", "lsof"}},
			{Name: "more", Label: "More Packages", Type: "list", Hint: "Debian package names, separated by spaces."},
		},
		// --no-remove: Docker never replaces a container runtime that is
		// already there; apt stops and says which package is in the way.
		Apply: "set -e\n" + aptPrelude + wantedPackages + `docker={{docker|q}}
if command -v docker >/dev/null 2>&1; then docker=no; fi
if [ -n "$(echo $want)" ] || [ "$docker" = yes ]; then apt_update; fi
if [ -n "$(echo $want)" ]; then apt_get install --no-remove $want; fi
if [ "$docker" = yes ]; then
  . /etc/os-release
  case $ID in debian|ubuntu) ;; *) echo "Docker's repository is for Debian and Ubuntu, not $ID"; exit 1;; esac
  apt_get install --no-remove ca-certificates curl
  install -d -m 755 /etc/apt/keyrings
  curl -fsSL --retry 5 "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
  chmod 644 /etc/apt/keyrings/docker.asc
  printf 'Types: deb\nURIs: https://download.docker.com/linux/%s\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/docker.asc\n' \
    "$ID" "${UBUNTU_CODENAME:-$VERSION_CODENAME}" "$(dpkg --print-architecture)" > /etc/apt/sources.list.d/docker.sources
  apt_update
  apt_get install --no-remove docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  systemctl enable --now docker
fi
if [ {{guestAgent|q}} = yes ] && [ {{role|q}} != lxc ]; then systemctl start qemu-guest-agent || echo "Turn on QEMU Guest Agent in the guest's Proxmox options, then restart the guest"; fi`,
		Check: wantedPackages + `for p in $want; do installed "$p" || { echo "$p is not installed"; exit 1; }; done
[ {{docker|q}} != yes ] || command -v docker >/dev/null || { echo "Docker is not installed"; exit 1; }`},
}

func init() {
	for i := range builtinSteps {
		s := &builtinSteps[i]
		s.BuiltIn, s.RunsOn, s.Roles, s.Version = true, "guest", []string{}, 1
	}
}

// isBuiltin says whether a step ID names one of builtinSteps.
func isBuiltin(id string) bool { return strings.HasPrefix(id, builtinPrefix) }
