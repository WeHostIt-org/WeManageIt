package stepca_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/stepca"
	"wemanageit/internal/stepca/stepcatest"
)

func provisioner(t *testing.T, name string) stepca.Provisioner {
	key, err := stepca.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return stepca.Provisioner{Name: name, Key: key}
}

func client(t *testing.T, s *stepcatest.Server) *stepca.Client {
	c, err := stepca.New(s.URL, stepcatest.Name, s.RootPEM(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSignAgentCertificate(t *testing.T) {
	agents := provisioner(t, stepca.AgentsProvisioner)
	s := stepcatest.New(map[string]ed25519.PublicKey{agents.Name: agents.Key.Public().(ed25519.PublicKey)})
	defer s.Close()
	c := client(t, s)
	ctx := context.Background()
	if err := c.Health(ctx); err != nil {
		t.Fatal(err)
	}
	// An agent's request is empty: Core names the subject.
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	csr, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	signed, err := c.Sign(ctx, agents, csr, "agent-1", []string{"urn:wemanageit:i:agent:agent-1"}, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if signed.Leaf.Subject.CommonName != "agent-1" || len(signed.Intermediates) != 1 || len(signed.Leaf.URIs) != 1 {
		t.Fatalf("leaf %v, intermediates %d", signed.Leaf.Subject, len(signed.Intermediates))
	}
	if life := time.Until(signed.Leaf.NotAfter); life < 29*24*time.Hour {
		t.Fatalf("lifetime %v", life)
	}
	roots, inter := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(s.Root)
	inter.AddCert(signed.Intermediates[0])
	if _, err = signed.Leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := signed.Leaf.PublicKey.(ed25519.PublicKey); !ok {
		t.Fatal("the agent's Ed25519 key was not kept")
	}

	// A provisioner step-ca does not know is refused, and not as unavailable.
	_, err = c.Sign(ctx, provisioner(t, "other"), csr, "agent-1", nil, 0)
	if err == nil || stepca.Unavailable(err) {
		t.Fatalf("unknown provisioner: %v", err)
	}
	s.SetDown(true)
	if _, err = c.Sign(ctx, agents, csr, "agent-1", nil, 0); !stepca.Unavailable(err) {
		t.Fatalf("down: %v", err)
	}
}

func TestSignSSHAndRevoke(t *testing.T) {
	p := provisioner(t, stepca.SSHProvisioner)
	s := stepcatest.New(map[string]ed25519.PublicKey{p.Name: p.Key.Public().(ed25519.PublicKey)})
	defer s.Close()
	c := client(t, s)
	ctx := context.Background()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := ssh.NewPublicKey(pub)
	cert, err := c.SignSSH(ctx, p, key, stepca.UserCert, "wmi:u1:t1", []string{"deploy"}, stepca.UserCertLifetime)
	if err != nil {
		t.Fatal(err)
	}
	if cert.CertType != ssh.UserCert || cert.KeyId != "wmi:u1:t1" || cert.ValidPrincipals[0] != "deploy" {
		t.Fatalf("cert %+v", cert)
	}
	checker := ssh.CertChecker{SupportedCriticalOptions: []string{"source-address"}, IsUserAuthority: func(a ssh.PublicKey) bool { return string(a.Marshal()) == string(s.UserCA.PublicKey().Marshal()) }}
	if err = checker.CheckCert("deploy", cert); err != nil {
		t.Fatal(err)
	}
	host, err := c.SignSSH(ctx, p, key, stepca.HostCert, "web-1", []string{"web-1", "web-1.lan"}, stepca.HostCertLifetime)
	if err != nil || host.CertType != ssh.HostCert {
		t.Fatalf("host %v %v", host, err)
	}
	if err = c.Revoke(ctx, p, "12345", stepca.ReasonCessationOfOperation, "Server revoked"); err != nil {
		t.Fatal(err)
	}
	if s.Revoked["12345"] != stepca.ReasonCessationOfOperation {
		t.Fatal("revocation not recorded")
	}
}

func TestPinnedRoot(t *testing.T) {
	p := provisioner(t, stepca.AgentsProvisioner)
	s := stepcatest.New(map[string]ed25519.PublicKey{p.Name: p.Key.Public().(ed25519.PublicKey)})
	defer s.Close()
	other := stepcatest.New(nil)
	defer other.Close()
	// A client pinned to another authority's root does not talk to it.
	c, err := stepca.New(s.URL, stepcatest.Name, other.RootPEM(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Health(context.Background()); err == nil {
		t.Fatal("an unpinned authority was trusted")
	}
}

func TestRender(t *testing.T) {
	agents, sshp := provisioner(t, stepca.AgentsProvisioner), provisioner(t, stepca.SSHProvisioner)
	b, err := stepca.Render(stepca.Config{DNSNames: []string{"step-ca", "10.0.0.7"}, Agents: agents, SSH: sshp, AgentLifetime: 30 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		DNSNames  []string `json:"dnsNames"`
		Authority struct {
			Provisioners []struct {
				Name   string            `json:"name"`
				Key    map[string]string `json:"key"`
				Claims map[string]any    `json:"claims"`
			} `json:"provisioners"`
		} `json:"authority"`
	}
	if err = json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Authority.Provisioners) != 2 || cfg.Authority.Provisioners[0].Key["kid"] != agents.KeyID() || cfg.Authority.Provisioners[0].Claims["defaultTLSCertDuration"] != "720h0m0s" {
		t.Fatalf("config %s", b)
	}
	if strings.Contains(string(b), "PRIVATE") || strings.Contains(string(b), `"d"`) {
		t.Fatal("a private key is in the configuration")
	}
	if _, err = stepca.Render(stepca.Config{DNSNames: []string{"x"}, Agents: agents, SSH: sshp, AgentLifetime: time.Hour}); err == nil {
		t.Fatal("a one-hour lifetime was accepted")
	}
}
