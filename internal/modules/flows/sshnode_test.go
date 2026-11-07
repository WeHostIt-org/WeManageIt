package flows

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"

	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
)

// remoteRig runs the SSH, SFTP and Git nodes with a test Credential and
// the in-memory binary store.
type remoteRig struct {
	*fileRig
	res *fakeResources
}

func newRemoteRig(t *testing.T, res *fakeResources) *remoteRig {
	f := &remoteRig{fileRig: newFileRig(t), res: res}
	f.m.Resources, f.m.Credentials = res, res
	return f
}

func (f *remoteRig) run(typ string, params map[string]any, in []Item) ([][]Item, error) {
	f.t.Helper()
	n := Node{ID: "node", Name: "Node", Type: typ, Parameters: params}
	if f.res != nil {
		n.Credentials = map[string]string{"credential": "res"}
	}
	g := &Graph{Nodes: []Node{n}}
	r := f.graphRun(g)
	r.actor = platform.User{ID: "u1", Username: "ops-lead", Role: "operator"}
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	inputs := [][]Item{in}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: in, creds: &nodeCreds{}}
	out, err := nodeTypes[typ].Run(context.Background(), c)
	r.credentialsDone(context.Background(), c.creds, err)
	return out, err
}

func (f *remoteRig) must(typ string, params map[string]any, in []Item) []Item {
	f.t.Helper()
	out, err := f.run(typ, params, in)
	if err != nil {
		f.t.Fatalf("%s %v: %v", typ, params, err)
	}
	return out[0]
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Fatalf("want an error with %q, got %v", part, err)
	}
}

func TestSSHNode(t *testing.T) {
	s := newTestSSH(t)
	f := newRemoteRig(t, s.resource(nil))
	host := map[string]any{"host": "127.0.0.1", "port": s.port()}
	with := func(extra map[string]any) map[string]any {
		p := map[string]any{}
		for k, v := range host {
			p[k] = v
		}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}

	// One command per item, over one connection; stdout, stderr and the
	// exit code are items.
	out := f.must("core.ssh", with(map[string]any{"command": "echo {{ $json.word }}"}), items(map[string]any{"word": "alpha"}, map[string]any{"word": "beta"}))
	if len(out) != 2 || out[0].JSON["stdout"] != "alpha\n" || out[1].JSON["stdout"] != "beta\n" || fmt.Sprint(out[0].JSON["exitCode"]) != "0" || out[1].PairedItem[0].Item != 1 {
		t.Fatalf("echo: %s", jsonString(jsonOf(out)))
	}
	if len(s.users) != 1 || s.users[0] != "ops" {
		t.Fatalf("one login as ops: %v", s.users)
	}
	out = f.must("core.ssh", with(map[string]any{"command": "fail"}), nil)
	if out[0].JSON["stderr"] != "boom\n" || out[0].JSON["stdout"] != "partial\n" || fmt.Sprint(out[0].JSON["exitCode"]) != "3" {
		t.Fatalf("failing command: %v", out[0].JSON)
	}
	_, err := f.run("core.ssh", with(map[string]any{"command": "fail", "failOnError": true}), nil)
	wantErr(t, err, "exited with 3")
	out = f.must("core.ssh", with(map[string]any{"command": "pwd", "cwd": "/srv/app"}), nil)
	if out[0].JSON["stdout"] != "/srv/app\n" {
		t.Fatalf("working directory: %v %v", out[0].JSON, s.execs[len(s.execs)-1])
	}
	out = f.must("core.ssh", with(map[string]any{"command": "sleep", "timeout": 1}), nil)
	if out[0].JSON["timedOut"] != true || out[0].JSON["exitCode"] != nil {
		t.Fatalf("timeout: %v", out[0].JSON)
	}
	if len(f.res.done) == 0 || f.res.done[0] != nil {
		t.Fatalf("the Credential's use is audited once per node run: %v", f.res.done)
	}

	// A password login, and a one-line key a form field flattened.
	pw := newRemoteRig(t, s.resource(map[string]any{"privateKey": nil, "password": s.password}))
	if out := pw.must("core.ssh", with(map[string]any{"command": "echo pw"}), nil); out[0].JSON["stdout"] != "pw\n" {
		t.Fatalf("password: %v", out[0].JSON)
	}
	flat := newRemoteRig(t, s.resource(map[string]any{"privateKey": strings.ReplaceAll(s.keyPEM, "\n", "")}))
	if out := flat.must("core.ssh", with(map[string]any{"command": "echo flat"}), nil); out[0].JSON["stdout"] != "flat\n" {
		t.Fatalf("flattened key: %v", out[0].JSON)
	}
	wrong := newRemoteRig(t, s.resource(map[string]any{"privateKey": nil, "password": "nope-nope"}))
	_, err = wrong.run("core.ssh", with(map[string]any{"command": "echo x"}), nil)
	wantErr(t, err, "refused the SSH Credential ops-ssh's login as ops")
	if strings.Contains(err.Error(), "nope-nope") {
		t.Fatal("the password is in the error")
	}
}

func TestSSHHostKeysAndEgress(t *testing.T) {
	s := newTestSSH(t)
	host := map[string]any{"host": "127.0.0.1", "port": s.port(), "command": "echo hi"}

	// No pinned key: refused, and told which line to add.
	f := newRemoteRig(t, s.resource(map[string]any{"hostKeys": "# none yet"}))
	_, err := f.run("core.ssh", host, nil)
	wantErr(t, err, "is not pinned in the SSH Credential ops-ssh; if this is the right host, add this line to its host keys: "+s.knownHost())
	if len(s.execs) != 0 {
		t.Fatal("a command ran on an unpinned host")
	}
	// Another key pinned for the host: refused as a mismatch.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(other)
	f = newRemoteRig(t, s.resource(map[string]any{"hostKeys": strings.Replace(s.knownHost(), strings.Fields(s.knownHost())[2], strings.Fields(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(otherSigner.PublicKey()))))[1], 1)}))
	_, err = f.run("core.ssh", host, nil)
	wantErr(t, err, "is not the one the SSH Credential ops-ssh pins")
	// A SHA256 fingerprint pins it too.
	f = newRemoteRig(t, s.resource(map[string]any{"hostKeys": ssh.FingerprintSHA256(s.host.PublicKey())}))
	f.must("core.ssh", host, nil)

	// Hosts outside the allowed hosts are refused before connecting.
	f = newRemoteRig(t, s.resource(map[string]any{"allowedHosts": "web1.example.com"}))
	_, err = f.run("core.ssh", host, nil)
	wantErr(t, err, "may not be used for 127.0.0.1:")
	f = newRemoteRig(t, s.resource(map[string]any{"allowedHosts": "127.0.0.1:2222"}))
	_, err = f.run("core.ssh", host, nil)
	wantErr(t, err, "add the host to its allowed hosts")

	// Private addresses need an administrator's Credential or the Flow
	// settings' private hosts; metadata addresses are always refused.
	// (SFTP's list asks for no Approval, so it reaches the dial.)
	list := map[string]any{"operation": "list", "host": "127.0.0.1", "port": s.port(), "path": "/"}
	f = newRemoteRig(t, s.resource(nil))
	f.res.res["res"] = withAdmin(f.res.res["res"], false)
	_, err = f.run("core.sftp", list, nil)
	wantErr(t, err, "private network address blocked")
	f.m.testSettings.PrivateHosts = []string{"127.0.0.1"}
	f.must("core.sftp", list, nil)
	meta := newRemoteRig(t, s.resource(map[string]any{"allowedHosts": "169.254.169.254"}))
	_, err = meta.run("core.sftp", map[string]any{"operation": "list", "host": "169.254.169.254", "path": "/"}, nil)
	wantErr(t, err, "metadata")

	// Without unattended, or with it on a Credential an administrator did
	// not save last, every run asks for an Approval before connecting.
	before := len(s.execs)
	_, err = f.run("core.ssh", host, nil)
	wantErr(t, err, "approvals are unavailable")
	f = newRemoteRig(t, s.resource(map[string]any{"unattended": false}))
	_, err = f.run("core.ssh", host, nil)
	wantErr(t, err, "approvals are unavailable")
	if len(s.execs) != before {
		t.Fatalf("a command ran without an Approval: %v", s.execs)
	}
}

func withAdmin(r credentials.Resource, admin bool) credentials.Resource {
	r.AdminSaved = admin
	return r
}

func TestSSHKeys(t *testing.T) {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKeyWithPassphrase(k, "", []byte("secret phrase"))
	enc := string(pem.EncodeToMemory(block))
	if _, err := parseSSHKey(enc, ""); err == nil || !strings.Contains(err.Error(), "add its passphrase") {
		t.Fatalf("encrypted without a passphrase: %v", err)
	}
	if _, err := parseSSHKey(enc, "wrong"); err == nil || strings.Contains(err.Error(), "secret phrase") {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := parseSSHKey(strings.ReplaceAll(enc, "\n", " "), "secret phrase"); err != nil {
		t.Fatalf("a flattened encrypted key: %v", err)
	}
	if _, err := parseSSHKey("not a key", ""); err == nil || strings.Contains(err.Error(), "not a key") {
		t.Fatalf("garbage: %v", err)
	}
	for in, want := range map[string]string{"web1": "web1:22", "web1:2222": "web1:2222", "[::1]:22": "::1:22", "WEB1.Example.com": "web1.example.com:22"} {
		h, p, err := sshAddress(in, nil)
		if err != nil || fmt.Sprintf("%s:%d", h, p) != want {
			t.Errorf("%s: %s:%d %v", in, h, p, err)
		}
	}
	for _, bad := range []string{"", "user@web1", "web1/x", "web1:0", "web1:99999"} {
		if _, _, err := sshAddress(bad, nil); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if shortText("uptime") != "uptime" || !strings.Contains(shortText("a\nb"), "sha256") || shortText("a\nb") == shortText("a\nc") {
		t.Fatal("shortText")
	}
}

func TestSSHNodeChecks(t *testing.T) {
	if p := checkProblems("core.ssh", map[string]any{}); !strings.Contains(p, "SSH Credential") || !strings.Contains(p, "host") || !strings.Contains(p, "command") {
		t.Fatalf("empty SSH: %s", p)
	}
	if p := checkProblems("core.sftp", map[string]any{"operation": "rename", "host": "h", "path": "a"}); !strings.Contains(p, "new path") {
		t.Fatalf("rename without a new path: %s", p)
	}
	for _, typ := range []string{"core.ssh", "core.sftp", "core.git"} {
		s := specOf(typ)
		if s.Docs == "" || s.Icon == "" {
			t.Fatalf("%s spec: %+v", typ, s)
		}
		if _, err := os.Stat("../../../docs/" + s.Docs); err != nil {
			t.Fatalf("%s docs: %v", typ, err)
		}
	}

}
