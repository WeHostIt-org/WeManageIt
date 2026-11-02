package teleport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/teleport"
	"wemanageit/internal/teleport/teleporttest"
)

// Teleport's internal principals are not logins anyone can choose.
func TestLoginsDropInternalPrincipals(t *testing.T) {
	cert := &ssh.Certificate{ValidPrincipals: []string{"ubuntu", "-teleport-internal-join", "deploy", "-teleport-nologin-1"}}
	if got := teleport.Logins(cert); !slices.Equal(got, []string{"ubuntu", "deploy"}) {
		t.Fatalf("logins = %v", got)
	}
}

// A node must present a host certificate from the cluster's authority for
// the node it was dialled as; a plain key or another authority is refused.
func TestHostKeyCallback(t *testing.T) {
	ca, other := signer(t), signer(t)
	host := signer(t)
	cert := func(by ssh.Signer, principal string) ssh.PublicKey {
		c := &ssh.Certificate{Key: host.PublicKey(), CertType: ssh.HostCert, ValidPrincipals: []string{principal},
			ValidAfter: uint64(time.Now().Add(-time.Minute).Unix()), ValidBefore: uint64(time.Now().Add(time.Hour).Unix())}
		if err := c.SignCert(rand.Reader, by); err != nil {
			t.Fatal(err)
		}
		return c
	}
	check := teleport.HostKeyCallback([]ssh.PublicKey{ca.PublicKey()})
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}
	if err := check("node-1:0", addr, cert(ca, "node-1")); err != nil {
		t.Fatalf("a valid host certificate was refused: %v", err)
	}
	if err := check("node-1:0", addr, cert(other, "node-1")); err == nil {
		t.Fatal("a host certificate from another authority was accepted")
	}
	if err := check("node-1:0", addr, cert(ca, "node-2")); err == nil {
		t.Fatal("a host certificate for another node was accepted")
	}
	if err := check("node-1:0", addr, host.PublicKey()); err == nil || !strings.Contains(err.Error(), "host certificate") {
		t.Fatalf("a plain host key was accepted: %v", err)
	}
}

func TestDecodeEvent(t *testing.T) {
	raw := json.RawMessage(`{"uid":"u-1","user":"alice","login":"ubuntu","server_id":"n1","server_hostname":"web1","sid":"s-1","impersonator":"bot-wemanageit","success":false}`)
	at := time.Unix(1700000000, 0)
	e := teleport.DecodeEvent(raw, "", "session.start", "T2000I", at)
	if e.UID != "u-1" || e.User != "alice" || e.Login != "ubuntu" || e.ServerID != "n1" || e.ServerHost != "web1" || e.SessionID != "s-1" ||
		e.Impersonator != "bot-wemanageit" || e.Success == nil || *e.Success || e.Type != "session.start" || e.Code != "T2000I" || !e.Time.Equal(at) {
		t.Fatalf("event = %+v", e)
	}
	if e := teleport.DecodeEvent(raw, "given", "x", "", at); e.UID != "given" {
		t.Fatalf("an event's own UID should win: %q", e.UID)
	}
	if e := teleport.DecodeEvent(json.RawMessage(`not json`), "u", "x", "", at); e.UID != "u" || e.User != "" {
		t.Fatalf("a malformed event = %+v", e)
	}
}

func TestUnavailable(t *testing.T) {
	for err, want := range map[error]bool{
		nil: false,
		&net.OpError{Op: "dial", Err: errors.New("x")}: true,
		context.DeadlineExceeded:                       true,
		errors.New("rpc error: code = Unavailable"):    true,
		errors.New("access denied"):                    false,
	} {
		if got := teleport.Unavailable(err); got != want {
			t.Errorf("Unavailable(%v) = %v", err, got)
		}
	}
}

// Shell logs in to a node through the (fake) proxy with a user
// certificate and checks the node's host certificate.
func TestShellThroughFakeCluster(t *testing.T) {
	ctx := context.Background()
	c := teleporttest.New("example")
	c.NodeList = []teleport.Node{{ID: "n1", Hostname: "web1"}}
	c.LoginsOf["alice"] = []string{"ubuntu"}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	tlsPub, _ := x509.MarshalPKIXPublicKey(pub)
	certs, err := c.UserCerts(ctx, teleport.CertRequest{User: "alice", Node: "n1", TTL: time.Minute, SSHPublicKey: ssh.MarshalAuthorizedKey(sshPub), TLSPublicKey: tlsPub})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := teleport.ParseUserCert(certs.SSH)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := ssh.NewSignerFromKey(key)
	s, _ := ssh.NewCertSigner(cert, base)
	open := func(cas []ssh.PublicKey) (io.ReadWriteCloser, error) {
		conn, err := c.Dial(ctx, certs, key, "n1")
		if err != nil {
			t.Fatal(err)
		}
		return teleport.Shell(ctx, conn, "n1", "ubuntu", s, cas, 80, 24)
	}
	sess, err := open(certs.HostCAs)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 128)
	n, _ := sess.Read(buf)
	if !strings.Contains(string(buf[:n]), "logged in as ubuntu@n1") {
		t.Fatalf("greeting = %q", buf[:n])
	}
	sess.Write([]byte("exit\n"))
	sess.Close()
	if _, err := open([]ssh.PublicKey{signer(t).PublicKey()}); err == nil {
		t.Fatal("a node with a host certificate from another authority was trusted")
	}
}

// Core may only use Teleport's Apache-2.0 API module, never the AGPL
// teleport/lib tree.
func TestNoTeleportLibDependency(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "wemanageit/...").Output()
	if err != nil {
		t.Skip("go list unavailable: ", err)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.HasPrefix(p, "github.com/gravitational/teleport") && !strings.HasPrefix(p, "github.com/gravitational/teleport/api") {
			t.Errorf("Core depends on %s; only github.com/gravitational/teleport/api is allowed", p)
		}
	}
}

func signer(t *testing.T) ssh.Signer {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
