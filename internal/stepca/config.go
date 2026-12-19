package stepca

import (
	"encoding/json"
	"errors"
	"time"
)

// Paths inside the step-ca add-on's container, as step ca init writes them.
const (
	Home             = "/home/step"
	ConfigPath       = Home + "/config/ca.json"
	RootPath         = Home + "/certs/root_ca.crt"
	IntermediatePath = Home + "/certs/intermediate_ca.crt"
	SSHUserCAPath    = Home + "/certs/ssh_user_ca_key.pub"
	SSHHostCAPath    = Home + "/certs/ssh_host_ca_key.pub"
)

// DNSName is the authority's own name: its TLS certificate covers it and
// Core addresses tokens to it, whatever address it reaches it on.
const DNSName = "step-ca"

// Provisioner names Core uses.
const (
	AgentsProvisioner = "wmi-agents"
	SSHProvisioner    = "wmi-ssh"
)

// Config is what Core decides about the authority; Render writes it as
// step-ca's ca.json.
type Config struct {
	// DNSNames are the authority's names: its TLS certificate covers them
	// and tokens are addressed to them.
	DNSNames []string
	Agents   Provisioner
	SSH      Provisioner
	// AgentLifetime is the default and longest agent certificate.
	AgentLifetime time.Duration
}

// Agent certificate bounds: renewals happen in the last third of the life
// (older agents in the last 7 days), so nothing shorter than 14 days.
const (
	MinAgentLifetime = 14 * 24 * time.Hour
	MaxAgentLifetime = 30 * 24 * time.Hour
	// UserCertLifetime is an SSH Login certificate: only for logging in.
	UserCertLifetime = 5 * time.Minute
	// UserCertMax is the longest SSH user certificate the CA signs: a run
	// certificate (an Ansible playbook) lasts its time limit, up to this.
	UserCertMax      = time.Hour
	HostCertLifetime = 30 * 24 * time.Hour
)

// agentTemplate makes client-authentication certificates only: the
// subject and SANs come from Core's token, never from the request.
const agentTemplate = `{"subject": {"commonName": {{ toJson .Subject.CommonName }}}, "sans": {{ toJson .SANs }},
 "keyUsage": ["digitalSignature"], "extKeyUsage": ["clientAuth"]}`

// sshTemplate gives user certificates a pseudo-terminal and nothing else
// (no agent, port or X11 forwarding), usable only from the Server itself,
// where Core's tunnel arrives; host certificates carry only their names.
const sshTemplate = `{"type": {{ toJson .Type }}, "keyId": {{ toJson .KeyID }}, "principals": {{ toJson .Principals }}
{{- if eq .Type "user" }}, "extensions": {"permit-pty": ""}, "criticalOptions": {"source-address": "127.0.0.1/32,::1/128"}{{ end }}}`

func duration(d time.Duration) string { return d.String() }

// Render is ca.json for c.
func Render(c Config) ([]byte, error) {
	if len(c.DNSNames) == 0 || c.Agents.Key == nil || c.SSH.Key == nil {
		return nil, errors.New("step-ca needs DNS names and both provisioner keys")
	}
	life := c.AgentLifetime
	if life < MinAgentLifetime || life > MaxAgentLifetime {
		return nil, errors.New("agent certificates last 14 to 30 days")
	}
	no, yes := false, true
	agents := map[string]any{
		"type": "JWK", "name": c.Agents.Name, "key": c.Agents.PublicJWK(),
		"claims": map[string]any{"minTLSCertDuration": duration(MinAgentLifetime), "maxTLSCertDuration": duration(MaxAgentLifetime),
			"defaultTLSCertDuration": duration(life), "enableSSHCA": &no, "disableRenewal": &yes},
		"options": map[string]any{"x509": map[string]any{"template": agentTemplate}},
	}
	sshp := map[string]any{
		"type": "JWK", "name": c.SSH.Name, "key": c.SSH.PublicJWK(),
		"claims": map[string]any{"enableSSHCA": &yes, "disableRenewal": &yes,
			"minUserSSHCertDuration": duration(time.Minute), "maxUserSSHCertDuration": duration(UserCertMax), "defaultUserSSHCertDuration": duration(UserCertLifetime),
			"minHostSSHCertDuration": duration(time.Hour), "maxHostSSHCertDuration": duration(HostCertLifetime), "defaultHostSSHCertDuration": duration(HostCertLifetime)},
		"options": map[string]any{"ssh": map[string]any{"template": sshTemplate}},
	}
	cfg := map[string]any{
		"root": RootPath, "federatedRoots": nil, "crt": IntermediatePath, "key": Home + "/secrets/intermediate_ca_key",
		"address": ":9000", "insecureAddress": "", "dnsNames": c.DNSNames,
		"logger": map[string]any{"format": "text"},
		"db":     map[string]any{"type": "badgerv2", "dataSource": Home + "/db"},
		"ssh":    map[string]any{"hostKey": Home + "/secrets/ssh_host_ca_key", "userKey": Home + "/secrets/ssh_user_ca_key"},
		// Only Core's provisioners: the one step ca init made is dropped.
		"authority": map[string]any{"provisioners": []any{agents, sshp}},
		"tls":       map[string]any{"minVersion": 1.2, "maxVersion": 1.3, "renegotiation": false},
	}
	return json.MarshalIndent(cfg, "", "  ")
}
