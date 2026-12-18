package agentprotocol

// SSHHostTask manages a server's SSH certificates (Terminals › SSH Login):
// Action "inspect" reads the host key and whether the server was set up
// with install.sh --ssh-certificates; "install" writes SSHHost's files and
// reloads sshd; "remove" stops certificate logins. The agent needs -tunnel
// and only writes below /etc/ssh/wemanageit.
const SSHHostTask = "ssh-host"

// SSHHost is the body of an "install".
type SSHHost struct {
	// Certificate is the host certificate (authorized_keys format) for the
	// host key the inspection returned.
	Certificate string `json:"certificate"`
	// UserCAs are the user certificate authorities sshd trusts, one per
	// line (step-ca's, and later Teleport's).
	UserCAs []string `json:"userCAs"`
	// Logins are the Unix users certificates may log in as: each gets a
	// principals file naming itself, and every other file is removed.
	Logins []string `json:"logins"`
	// ServerID is this Server's ID in Core. Each login's principals file
	// also names login@ServerID, the only principal automated runs'
	// certificates (Ansible) carry, so such a certificate is valid on the
	// run's own Servers only.
	ServerID string `json:"serverId,omitempty"`
}

// SSHHostState is what an "inspect" or "install" returns.
type SSHHostState struct {
	// SetUp reports install.sh --ssh-certificates was run (its sshd
	// drop-in exists).
	SetUp bool `json:"setUp"`
	// HostKey is /etc/ssh/ssh_host_ed25519_key.pub.
	HostKey string `json:"hostKey"`
	// Port is the port sshd listens on (from sshd -T, else 22).
	Port int `json:"port"`
	// Hostname is the server's host name.
	Hostname string `json:"hostname"`
	// Message explains a server that is not set up.
	Message string `json:"message,omitempty"`
}
