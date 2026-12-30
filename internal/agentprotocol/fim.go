package agentprotocol

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// FIMScanTask reads a Server's files for file integrity monitoring,
// read-only: for each file below the paths Core sends, its kind, size,
// mode, owner, times and SHA-256, and with Sensors the host's users,
// groups, loaded kernel modules and containers with host access. The agent
// sends no file's contents, with one exception a person turns on: with
// Texts, the text of the few configuration files FIMTextPath names, with
// everything that looks like a secret masked before it leaves the Server.
// Files that may hold secrets (FIMSecret)
// are never opened: only their metadata is sent. Paths are resolved
// through symlinks below the host root and refused when they end outside
// FIMAllowedRoots; symlinks met while walking are recorded, never
// followed. Nothing in the request becomes part of a command: the task
// runs none. Agents that predate it answer "Unknown agent operation" and
// Core says to upgrade.
const FIMScanTask = "fim-scan"

// Hard caps on one scan, whatever Core asks.
const (
	FIMMaxFiles      = 100000
	FIMMaxMB         = 4096
	FIMMaxFileMB     = 256
	FIMMaxCPUPercent = 50
	FIMMaxSeconds    = 300
	FIMMaxPaths      = 32
	FIMMaxExcludes   = 64
	FIMMaxSensors    = 5000
	FIMMaxContainers = 200
	// Texts are kept small: configuration, not data.
	FIMMaxTexts     = 200
	FIMMaxTextBytes = 64 << 10
	FIMMaxTextsMB   = 4
)

// Defaults for a Server whose settings leave a budget out.
const (
	FIMDefaultFiles      = 20000
	FIMDefaultMB         = 512
	FIMDefaultFileMB     = 64
	FIMDefaultCPUPercent = 20
)

// FIMDefaultPaths are watched when file integrity monitoring is turned on
// for a Server: configuration, local binaries, SSH keys, Docker's
// configuration, Compose directories and cron.
var FIMDefaultPaths = []string{"/etc", "/usr/local/bin", "/usr/local/sbin", "/root/.ssh", "/home/*/.ssh", "/opt", "/srv", "/var/spool/cron"}

// FIMAllowedRoots are the only trees a scan reads. A "*" stands for one
// path segment. A path, or the place its symlinks lead, must be one of
// them or below one.
var FIMAllowedRoots = []string{"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/opt", "/srv",
	"/root/.ssh", "/home/*/.ssh", "/var/spool/cron"}

// fimSecretNames are file names (or patterns of them) whose files may hold
// secrets, anywhere.
var fimSecretNames = []string{"shadow", "shadow-", "gshadow", "gshadow-", "opasswd", "id_*", "*.key", "*.pem", "*.p12", "*.pfx", "*.jks",
	"*.keystore", "*.kdbx", ".env", ".env.*", "*.env", "*secret*", "*password*", "*passwd*.bak", "*token*", "*credential*",
	".netrc", ".pgpass", "*.ovpn", "key.json", "ssh_host_*_key", "privkey*", "*.gpg", "*.asc",
	// Private keys under other names, and files that hold a short password
	// next to text anyone could guess, whose hash alone could be brute-forced.
	"*_key", "*-key", "*.ppk", "*_rsa", "*_dsa", "*_ecdsa", "*_ed25519", "*.keytab", "*.keyring", "*.psk", "*htpasswd*", "*_passwd*",
	"*smbpasswd*", "passwd.client", "*pgpass*", "*.nmconnection", "wpa_supplicant*.conf", "hostapd*.conf", "debian.cnf", ".my.cnf",
	"ddclient.conf", "*fetchmailrc", "*msmtprc", ".git-credentials", "*.kubeconfig", "kubeconfig", "k3s.yaml", "wp-config.php",
	"*.tfstate", "*.tfstate.backup", "auth.json", ".npmrc", ".pypirc", ".dockercfg"}

// fimSSHFiles are the only files of an .ssh directory a scan may hash:
// keys a user may have named anything, so all else is metadata only.
var fimSSHFiles = []string{"authorized_keys", "authorized_keys2", "known_hosts", "known_hosts.old", "config", "rc"}

// fimSecretDirs are directories whose files may all hold secrets.
var fimSecretDirs = []string{"/etc/ssl/private", "/etc/wireguard", "/etc/letsencrypt", "/etc/pki/tls/private", "/etc/ipsec.d/private",
	"/etc/openvpn", "/etc/sudoers.d/.secrets"}

// FIMSecret reports whether a file (its path after symlinks) may hold
// secrets: it is then never opened, and only its metadata is sent. A
// public key (".pub") is not a secret. Any path segment named "secrets"
// or "private" makes the files below it secret too.
func FIMSecret(p string) bool {
	p = path.Clean("/" + p)
	base := path.Base(p)
	if strings.HasSuffix(base, ".pub") {
		return false
	}
	low := strings.ToLower(base)
	for _, pat := range fimSecretNames {
		if ok, _ := path.Match(pat, low); ok {
			return true
		}
	}
	for _, d := range fimSecretDirs {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for _, s := range segs[:len(segs)-1] {
		switch strings.ToLower(s) {
		case "secrets", "private", ".gnupg":
			return true
		case ".ssh":
			if !slices.Contains(fimSSHFiles, base) {
				return true
			}
		}
	}
	return false
}

// fimTextPaths are the only files whose text a scan may send, each a
// pattern over the whole path where a "*" stays within one segment: plain
// configuration that decides who gets in and what runs. A file FIMSecret
// names is never among them.
var fimTextPaths = []string{
	"/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d/*.conf", "/etc/ssh/ssh_config", "/etc/ssh/ssh_config.d/*.conf",
	"/etc/sudoers", "/etc/sudoers.d/*", "/etc/pam.d/*", "/etc/login.defs", "/etc/security/*.conf",
	"/etc/crontab", "/etc/anacrontab", "/etc/cron.d/*", "/etc/cron.hourly/*", "/etc/cron.daily/*", "/etc/cron.weekly/*", "/etc/cron.monthly/*",
	"/etc/systemd/*.conf", "/etc/systemd/system/*.service", "/etc/systemd/system/*.timer", "/etc/systemd/system/*.socket",
	"/etc/systemd/system/*.d/*.conf", "/etc/systemd/network/*", "/etc/systemd/resolved.conf.d/*.conf",
	"/etc/hosts", "/etc/hosts.allow", "/etc/hosts.deny", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/fstab", "/etc/exports",
	"/etc/sysctl.conf", "/etc/sysctl.d/*.conf", "/etc/modules", "/etc/modules-load.d/*.conf", "/etc/modprobe.d/*.conf", "/etc/ld.so.conf",
	"/etc/ld.so.conf.d/*.conf", "/etc/ld.so.preload", "/etc/profile", "/etc/profile.d/*.sh", "/etc/rc.local",
	"/etc/nftables.conf", "/etc/nftables.d/*.nft", "/etc/iptables/rules.v4", "/etc/iptables/rules.v6", "/etc/default/ufw", "/etc/ufw/*.conf", "/etc/ufw/*.rules",
	"/etc/firewalld/firewalld.conf", "/etc/firewalld/zones/*.xml", "/etc/fail2ban/*.conf", "/etc/fail2ban/*.local", "/etc/fail2ban/jail.d/*",
	"/etc/nginx/*.conf", "/etc/nginx/conf.d/*.conf", "/etc/nginx/sites-available/*", "/etc/nginx/snippets/*.conf",
	"/etc/apache2/*.conf", "/etc/apache2/conf-available/*.conf", "/etc/apache2/sites-available/*.conf", "/etc/httpd/conf/*.conf", "/etc/httpd/conf.d/*.conf",
	"/etc/haproxy/haproxy.cfg", "/etc/caddy/Caddyfile", "/etc/docker/daemon.json",
	"/etc/apt/sources.list", "/etc/apt/sources.list.d/*", "/etc/yum.repos.d/*.repo",
	"/opt/*/compose.y*ml", "/opt/*/docker-compose.y*ml", "/opt/*/*/compose.y*ml", "/opt/*/*/docker-compose.y*ml",
	"/srv/*/compose.y*ml", "/srv/*/docker-compose.y*ml", "/srv/*/*/compose.y*ml", "/srv/*/*/docker-compose.y*ml",
}

// FIMTextPaths lists the patterns, for people to read.
func FIMTextPaths() []string { return slices.Clone(fimTextPaths) }

// FIMTextPath reports whether a scan with Texts may send a file's masked
// text.
func FIMTextPath(p string) bool {
	if path.Clean(p) != p || FIMSecret(p) {
		return false
	}
	for _, pat := range fimTextPaths {
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
	}
	return false
}

// FIMAllowed reports whether a clean absolute path is one of the allowed
// roots or below one.
func FIMAllowed(p string) bool {
	if p == "" || p[0] != '/' || path.Clean(p) != p {
		return false
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for _, root := range FIMAllowedRoots {
		r := strings.Split(strings.Trim(root, "/"), "/")
		if len(segs) < len(r) {
			continue
		}
		ok := true
		for i, s := range r {
			if s == "*" {
				if segs[i] == "" || segs[i] == "." || segs[i] == ".." {
					ok = false
				}
				continue
			}
			if segs[i] != s {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

var fimPathChars = regexp.MustCompile(`^/[A-Za-z0-9._@+/*-]*$`)

// ValidFIMPath checks a path to watch: absolute and clean, in letters,
// digits and . _ - @ + /, at most 256 characters, and an allowed root or
// below one. A "*" may stand for one whole segment, as in /home/*/.ssh.
func ValidFIMPath(p string) bool {
	if len(p) == 0 || len(p) > 256 || !fimPathChars.MatchString(p) || path.Clean(p) != p {
		return false
	}
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		if strings.Contains(s, "*") && s != "*" {
			return false
		}
	}
	return FIMAllowed(p)
}

var fimExcludeChars = regexp.MustCompile(`^[A-Za-z0-9._@+/*?-]+$`)

// ValidFIMExclude checks an exclusion: a glob over a whole path (starting
// with /) or over a file name (without /), at most 128 characters, in
// letters, digits, . _ - @ + / * and ?.
func ValidFIMExclude(p string) bool {
	if len(p) == 0 || len(p) > 128 || !fimExcludeChars.MatchString(p) {
		return false
	}
	_, err := path.Match(p, "x")
	return err == nil
}

// FIMExcluded reports whether a path matches an exclusion: patterns with
// a / match the whole path or a directory above it, others the file name.
func FIMExcluded(p string, exclude []string) bool {
	base := path.Base(p)
	for _, e := range exclude {
		if strings.Contains(e, "/") {
			for q := p; q != "/" && q != "."; q = path.Dir(q) {
				if ok, _ := path.Match(e, q); ok {
					return true
				}
			}
		} else if ok, _ := path.Match(e, base); ok {
			return true
		}
	}
	return false
}

// FIMScanRequest is the body of a FIMScanTask. Budgets of zero take the
// defaults; larger ones are cut to the hard caps.
type FIMScanRequest struct {
	Paths   []string `json:"paths"`
	Exclude []string `json:"exclude"`
	// MaxFiles is the most entries a scan reads; the scan stops there.
	MaxFiles int `json:"maxFiles,omitempty"`
	// MaxMB is the most data hashed in one scan; files past it are sent
	// with their metadata only.
	MaxMB int `json:"maxMB,omitempty"`
	// MaxFileMB is the largest file hashed; larger ones are sent with their
	// metadata only.
	MaxFileMB int `json:"maxFileMB,omitempty"`
	// CPUPercent is the share of one processor the scan's hashing may use;
	// it pauses to stay below it.
	CPUPercent int  `json:"cpuPercent,omitempty"`
	Sensors    bool `json:"sensors,omitempty"`
	// Texts asks for the masked text of the files FIMTextPath names.
	Texts bool `json:"texts,omitempty"`
}

// Clamp applies the defaults and the hard caps.
func (r *FIMScanRequest) Clamp() {
	clamp := func(v *int, def, max int) {
		if *v <= 0 {
			*v = def
		}
		if *v > max {
			*v = max
		}
	}
	clamp(&r.MaxFiles, FIMDefaultFiles, FIMMaxFiles)
	clamp(&r.MaxMB, FIMDefaultMB, FIMMaxMB)
	clamp(&r.MaxFileMB, FIMDefaultFileMB, FIMMaxFileMB)
	clamp(&r.CPUPercent, FIMDefaultCPUPercent, FIMMaxCPUPercent)
}

// Entry kinds.
const (
	FIMFile  = "f"
	FIMDir   = "d"
	FIMLink  = "l"
	FIMOther = "o"
)

// Why an entry has no hash.
const (
	FIMSkipSecret     = "secret"
	FIMSkipLarge      = "large"
	FIMSkipBudget     = "budget"
	FIMSkipUnreadable = "unreadable"
)

// FIMEntry is one file, directory or link. Short names keep large answers
// small.
type FIMEntry struct {
	Path string `json:"p"`
	Kind string `json:"k"`
	Size int64  `json:"s,omitempty"`
	// Mode is the permission bits, with setuid, setgid and sticky.
	Mode uint32 `json:"m"`
	UID  int    `json:"u"`
	GID  int    `json:"g"`
	// MTime and CTime are Unix seconds; CTime is the inode's change time,
	// which no program can set back.
	MTime  int64  `json:"t,omitempty"`
	CTime  int64  `json:"c,omitempty"`
	SHA256 string `json:"h,omitempty"`
	// Target is a symlink's target, as written.
	Target string `json:"l,omitempty"`
	// Skipped says why SHA256 is empty for a file.
	Skipped string `json:"z,omitempty"`
}

// Sensor kinds.
const (
	SensorUser      = "user"
	SensorGroup     = "group"
	SensorModule    = "module"
	SensorContainer = "container"
)

// FIMSensor is one item a host sensor reports: a user or group (from
// /etc/passwd and /etc/group, never their password fields), a loaded
// kernel module, or a running container with host access (privileged, the
// host's PID or network namespace, the Docker socket or a sensitive host
// path mounted). Detail is what is compared between scans.
type FIMSensor struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// FIMText is a configuration file's text with its secrets masked. SHA256
// is the hash of the file as it is, so Core knows which state it shows.
type FIMText struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Text   string `json:"text"`
}

// FIMRefused is a path the scan did not read, and why.
type FIMRefused struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// FIMScan answers a FIMScanTask.
type FIMScan struct {
	// State is ok, unavailable (no -host-root) or error.
	State   string       `json:"state"`
	Message string       `json:"message,omitempty"`
	Entries []FIMEntry   `json:"entries"`
	Sensors []FIMSensor  `json:"sensors"`
	Refused []FIMRefused `json:"refused"`
	Texts   []FIMText    `json:"texts,omitempty"`
	// Complete is set when every path was read to the end, so a file missing
	// from Entries was removed.
	Complete bool `json:"complete"`
	// Stopped says why the scan stopped early: files, time.
	Stopped     string `json:"stopped,omitempty"`
	HashedBytes int64  `json:"hashedBytes"`
	// PackageDigest identifies the state of the package database (dpkg, rpm
	// or apk); PackageChangedAt is when it last changed.
	PackageDigest    string    `json:"packageDigest,omitempty"`
	PackageChangedAt time.Time `json:"packageChangedAt,omitempty"`
	CheckedAt        time.Time `json:"checkedAt"`
	TookMillis       int64     `json:"tookMillis"`
}
