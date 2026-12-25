package proxmox

import (
	"net/http"

	"wemanageit/internal/platform"
)

// stepCatalog is the Step Library's starting points: blank templates an
// administrator adds to the library and fills in. None carries a value;
// Debian first. Each check exits 0 when the step is already in place, so
// the bootstrap skips it.
var stepCatalog = []Step{
	{Name: "SSH hardening", Kind: "typed", Template: "ssh-hardening", OS: []string{"debian"},
		Description: "Key-only SSH on a chosen port, for one login user, allowed only from the sources you list (the routing peer or the mesh range).",
		Params: []StepParam{
			{Name: "port", Label: "Port", Type: "number", Required: true, Default: "22"},
			{Name: "user", Label: "Login User", Type: "text", Required: true},
		},
		Apply: `set -e
install -d -m 755 /etc/ssh/sshd_config.d
cat > /etc/ssh/sshd_config.d/10-wemanageit.conf <<'EOF'
Port {{port}}
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
AllowUsers {{user}}
EOF
sshd -t
systemctl reload ssh 2>/dev/null || systemctl reload sshd`,
		Check: `grep -q '^Port {{port}}$' /etc/ssh/sshd_config.d/10-wemanageit.conf && grep -q '^PasswordAuthentication no$' /etc/ssh/sshd_config.d/10-wemanageit.conf`},
	{Name: "Firewall (nftables)", Kind: "typed", Template: "firewall", OS: []string{"debian"},
		Description: "Drops inbound traffic except established connections and SSH from the sources you list.",
		Params: []StepParam{
			{Name: "sshPort", Label: "SSH Port", Type: "number", Required: true, Default: "22"},
			{Name: "sshSources", Label: "SSH Sources", Type: "list", Required: true, Hint: "Addresses or ranges, separated by commas, such as 10.0.0.1, 100.64.0.0/10"},
		},
		Apply: `set -e
command -v nft >/dev/null || (apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q nftables)
cat > /etc/nftables.conf <<'EOF'
#!/usr/sbin/nft -f
flush ruleset
table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;
    ct state established,related accept
    iif lo accept
    meta l4proto { icmp, ipv6-icmp } accept
    tcp dport {{sshPort}} ip saddr { {{sshSources}} } accept
  }
}
EOF
nft -c -f /etc/nftables.conf
systemctl enable --now nftables
nft -f /etc/nftables.conf`,
		Check: `nft list chain inet filter input 2>/dev/null | grep -q 'tcp dport {{sshPort}}'`},
	{Name: "Packages", Kind: "typed", Template: "packages", OS: []string{"debian"},
		Description: "Installs packages with apt.",
		Params:      []StepParam{{Name: "packages", Label: "Packages", Type: "list", Required: true, Hint: "Separated by spaces"}},
		Apply:       `apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q {{packages}}`,
		Check:       `for p in {{packages}}; do dpkg -s "$p" >/dev/null 2>&1 || exit 1; done`},
	{Name: "DNS", Kind: "typed", Template: "dns", OS: []string{"debian"},
		Description: "Sets the resolvers and search domain, for guests whose network does not give them. Put it first.",
		Params: []StepParam{
			{Name: "servers", Label: "DNS Servers", Type: "list", Required: true, Hint: "Separated by spaces"},
			{Name: "search", Label: "Search Domain", Type: "text"},
		},
		Apply: `set -e
{ for s in {{servers}}; do echo "nameserver $s"; done; if [ -n {{search|q}} ]; then echo "search "{{search|q}}; fi; } > /etc/resolv.conf.wmi
mv /etc/resolv.conf.wmi /etc/resolv.conf`,
		Check: `for s in {{servers}}; do grep -q "^nameserver $s$" /etc/resolv.conf || exit 1; done`},
	{Name: "Time zone", Kind: "typed", Template: "timezone", OS: []string{"debian"},
		Params: []StepParam{{Name: "zone", Label: "Time Zone", Type: "text", Required: true, Hint: "Such as Etc/UTC"}},
		Apply:  `timedatectl set-timezone {{zone|q}} 2>/dev/null || ln -sf /usr/share/zoneinfo/{{zone}} /etc/localtime`,
		Check:  `[ "$(readlink -f /etc/localtime)" = /usr/share/zoneinfo/{{zone}} ]`},
	{Name: "Unattended upgrades", Kind: "typed", Template: "unattended-upgrades", OS: []string{"debian"},
		Apply: `apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q unattended-upgrades && dpkg-reconfigure -f noninteractive unattended-upgrades`,
		Check: `dpkg -s unattended-upgrades >/dev/null 2>&1 && grep -q '"1"' /etc/apt/apt.conf.d/20auto-upgrades`},
	{Name: "QEMU guest agent", Kind: "typed", Template: "qemu-guest-agent", OS: []string{"debian"}, Roles: []string{"qemu"},
		Apply: `apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q qemu-guest-agent && systemctl enable --now qemu-guest-agent`,
		Check: `systemctl is-active --quiet qemu-guest-agent`},
	{Name: "Users and keys", Kind: "typed", Template: "users", OS: []string{"debian"},
		Params: []StepParam{
			{Name: "user", Label: "User", Type: "text", Required: true},
			{Name: "keys", Label: "Public Keys", Type: "text", Required: true, Hint: "One key per line"},
			{Name: "sudo", Label: "Sudo", Type: "select", Options: []string{"no", "yes"}, Default: "no"},
		},
		Apply: `set -e
id {{user|q}} >/dev/null 2>&1 || useradd -m -s /bin/bash {{user|q}}
install -d -m 700 -o {{user|q}} -g {{user|q}} ~{{user}}/.ssh
printf '%s\n' {{keys|q}} > ~{{user}}/.ssh/authorized_keys
chown {{user|q}}: ~{{user}}/.ssh/authorized_keys && chmod 600 ~{{user}}/.ssh/authorized_keys
if [ {{sudo|q}} = yes ]; then echo {{user|q}}' ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/90-{{user}}; chmod 440 /etc/sudoers.d/90-{{user}}; fi`,
		Check: `id {{user|q}} >/dev/null 2>&1 && [ -s ~{{user}}/.ssh/authorized_keys ]`},
	{Name: "Break-glass password", Kind: "typed", Template: "breakglass", OS: []string{"debian"}, RunsOn: "core", Hook: "breakglass",
		Description: "Core makes a random local password for root and stores it sealed: it is revealed only with a recent sign-in and a written reason. SSH password login stays off. Follow it with the Set break-glass password step."},
	{Name: "Set break-glass password", Kind: "typed", Template: "breakglass-set", OS: []string{"debian"},
		Description: "Sets root's local password to the one Core stored, for the console only.",
		Apply:       `printf 'root:%s\n' {{breakglass.password|q}} | chpasswd`},
	{Name: "WeManageIt agent", Kind: "typed", Template: "wemanageit-agent", OS: []string{"debian"}, RunsOn: "core", Hook: "wemanageit.agent",
		Description: "Core makes a one-use enrolment command for this guest's agent (host management, Host Scripts and the browser terminal). Follow it with the Enrol WeManageIt agent step."},
	{Name: "Enrol WeManageIt agent", Kind: "typed", Template: "wemanageit-agent-run", OS: []string{"debian"},
		Apply: `{{agent.install}}`,
		Check: `systemctl is-active --quiet wemanageit-agent`},
	{Name: "NetBird", Kind: "integration", Template: "netbird", OS: []string{"debian"},
		Description: "Joins the guest to a NetBird network. LXC containers need /dev/net/tun; the step checks it and stops with the reason.",
		Params: []StepParam{
			{Name: "managementUrl", Label: "Management URL", Type: "text", Required: true},
			{Name: "setupKey", Label: "Setup Key", Type: "secret", Required: true},
		},
		Apply: `set -e
[ -c /dev/net/tun ] || { echo "/dev/net/tun is missing: allow the tun device for this container first"; exit 1; }
command -v netbird >/dev/null || curl -fsSL https://pkgs.netbird.io/install.sh | sh
netbird up --management-url {{managementUrl|q}} --setup-key {{setupKey|q}}`,
		Check: `netbird status 2>/dev/null | grep -q 'Management: Connected'`},
	{Name: "Tailscale", Kind: "integration", Template: "tailscale", OS: []string{"debian"},
		Params: []StepParam{{Name: "authKey", Label: "Auth Key", Type: "secret", Required: true}, {Name: "loginServer", Label: "Login Server", Type: "text"}},
		Apply: `set -e
[ -c /dev/net/tun ] || { echo "/dev/net/tun is missing: allow the tun device for this container first"; exit 1; }
command -v tailscale >/dev/null || curl -fsSL https://tailscale.com/install.sh | sh
if [ -n {{loginServer|q}} ]; then tailscale up --authkey {{authKey|q}} --login-server {{loginServer|q}}; else tailscale up --authkey {{authKey|q}}; fi`,
		Check: `tailscale status >/dev/null 2>&1`},
	{Name: "CrowdSec agent", Kind: "integration", Template: "crowdsec", OS: []string{"debian"},
		Description: "Installs CrowdSec and points it at a central Local API, with a machine login registered there beforehand or an auto-registration token. The guest's own Local API is turned off, so its detections and decisions live in one place.",
		Params: []StepParam{
			{Name: "lapiUrl", Label: "Local API URL", Type: "text", Required: true, Hint: "The central Local API, such as http://crowdsec.example.com:8080"},
			{Name: "enrolKey", Label: "Machine Password", Type: "secret", Hint: "The password the machine was registered with on the Local API (cscli machines add). Leave it blank to use an auto-registration token"},
			{Name: "registrationToken", Label: "Auto-Registration Token", Type: "secret", Hint: "The token in the Local API's api.server.auto_registration settings: the guest registers itself with it. It is one secret for every guest, and is in the script each guest runs. Not used when a machine password is given"},
			{Name: "machine", Label: "Machine Name", Type: "text", Default: "{{guest.name}}", Hint: "The name it was registered under, or registers itself under"},
		},
		Apply: `set -e
url={{lapiUrl|q}}
machine={{machine|q}}
password={{enrolKey|q}}
token={{registrationToken|q}}
if [ -z "$password" ] && [ -z "$token" ]; then
  echo "Give this step a Machine Password or an Auto-Registration Token"
  exit 1
fi
if ! command -v cscli >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q || true
  command -v curl >/dev/null 2>&1 || apt-get install -y -q curl ca-certificates
  # CrowdSec's own repository may not have this release yet; the system's
  # package is used then.
  curl -fsSL https://install.crowdsec.net | sh || echo "CrowdSec's repository could not be added; using the system's own package"
  apt-get update -q || true
  apt-get install -y -q crowdsec
fi
umask 077
cd /etc/crowdsec
if [ ! -f config.yaml.local ] || grep -q '^# Written by WeManageIt' config.yaml.local; then
  printf '# Written by WeManageIt: this machine uses a central Local API.\napi:\n  server:\n    enable: false\n' > config.yaml.local
elif ! grep -Eq '^[[:space:]]+enable:[[:space:]]*false' config.yaml.local; then
  echo "/etc/crowdsec/config.yaml.local has settings of its own: add api.server.enable: false to it, then run this again"
  exit 1
fi
if [ -f local_api_credentials.yaml ] && [ ! -f local_api_credentials.yaml.before-wemanageit ]; then
  cp -p local_api_credentials.yaml local_api_credentials.yaml.before-wemanageit
fi
quote() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/''/g")"; }
refused="check that this guest reaches it and that the machine is registered there with this password"
if [ -n "$password" ]; then
  printf 'url: %s\nlogin: %s\npassword: %s\n' "$(quote "$url")" "$(quote "$machine")" "$(quote "$password")" > local_api_credentials.yaml.new
  mv local_api_credentials.yaml.new local_api_credentials.yaml
else
  refused="check that this guest reaches it and that the machine is validated there"
  # A machine that registered itself before keeps the login it was given.
  if ! grep -qF "$url" local_api_credentials.yaml 2>/dev/null || ! cscli lapi status >/dev/null 2>&1; then
    if ! cscli lapi register --url "$url" --machine "$machine" --token "$token"; then
      echo "The Local API at $url did not register machine $machine: check the token, that this guest's address is in its allowed_ranges, that no machine has this name there yet, and that this guest's cscli knows --token (older CrowdSec releases do not)"
      exit 1
    fi
  fi
fi
n=0
until cscli lapi status; do
  n=$((n+1))
  if [ "$n" -ge 5 ]; then
    echo "The Local API at $url did not accept machine $machine: $refused"
    exit 1
  fi
  sleep 3
done
systemctl enable crowdsec
if ! systemctl restart crowdsec; then
  echo "CrowdSec did not start. Its last log lines:"
  journalctl -u crowdsec -n 20 --no-pager || true
  tail -n 20 /var/log/crowdsec.log || true
  exit 1
fi`,
		Check: `systemctl is-active --quiet crowdsec && grep -qF {{lapiUrl|q}} /etc/crowdsec/local_api_credentials.yaml && grep -Eq '^[[:space:]]+enable:[[:space:]]*false' /etc/crowdsec/config.yaml.local && cscli lapi status >/dev/null 2>&1`},
	{Name: "Fail2ban", Kind: "integration", Template: "fail2ban", OS: []string{"debian"},
		Params: []StepParam{{Name: "sshPort", Label: "SSH Port", Type: "number", Default: "22"}},
		Apply: `set -e
apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q fail2ban
printf '[sshd]\nenabled = true\nport = %s\n' {{sshPort|q}} > /etc/fail2ban/jail.d/wemanageit.conf
systemctl enable --now fail2ban && systemctl reload fail2ban`,
		Check: `systemctl is-active --quiet fail2ban && [ -f /etc/fail2ban/jail.d/wemanageit.conf ]`},
	{Name: "Custom shell", Kind: "custom", Template: "custom",
		Description: "Your own commands. Write a check that exits 0 when they are already done, so running the bootstrap again skips them."},
	{Name: "Cloud-init", Kind: "cloudinit", Template: "cloudinit", Roles: []string{"qemu"},
		Description: "Raw cloud-config, merged into the virtual machine's user-data."},
	{Name: "Ansible playbook", Kind: "custom", Template: "ansible", OS: []string{"debian"},
		Description: "Runs a playbook from a Git repository on the guest itself (ansible-pull).",
		Params:      []StepParam{{Name: "repository", Label: "Repository URL", Type: "text", Required: true}, {Name: "playbook", Label: "Playbook", Type: "text", Required: true, Default: "site.yml"}},
		Apply: `set -e
command -v ansible-pull >/dev/null || (apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q ansible git)
ansible-pull -U {{repository|q}} {{playbook|q}}`},
}

func (m *Module) stepTemplates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := make([]Step, 0, len(stepCatalog))
	for _, s := range stepCatalog {
		if s.Params == nil {
			s.Params = []StepParam{}
		}
		if s.OS == nil {
			s.OS = []string{}
		}
		if s.Roles == nil {
			s.Roles = []string{}
		}
		if s.RunsOn == "" {
			s.RunsOn = "guest"
		}
		s.Available, s.Reason = m.stepAvailable(r.Context(), s)
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}
