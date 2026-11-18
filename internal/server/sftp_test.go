package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/platform"
)

type sshKey struct {
	signer  ssh.Signer
	private ed25519.PrivateKey
	line    string
}

func newSSHKey(t *testing.T) sshKey {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return sshKey{signer: s, private: priv, line: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))}
}

func sftpPort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// TestSFTP covers File Sharing F4 end to end with real SSH and SFTP
// client libraries against a real agent: the protocol settings (step-up,
// host key, rotation), sign-in with an account password, a file access
// password and keys (a key for another name refused, a web password never
// accepted), the share tree, levels (Read, Upload Only, Read And Write),
// traversal and links out of a share, legacy SCP, a revoked secret ending
// an open session, the files lockout factor apart from web sign-in, the
// standby tunnel keeping the client's address, and turning SFTP off.
func TestSFTP(t *testing.T) {
	f := newFileChannelFixture(t)
	data := filepath.Join(f.root, "srv", "exchange")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "report.txt"), []byte("quarterly"), 0o644)
	outside := filepath.Join(f.root, "srv", "private")
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644)
	links := runtime.GOOS != "windows" && os.Symlink(outside, filepath.Join(data, "escape")) == nil
	var share, other struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Exchange", "slug": "exchange", "source": "folder", "environmentId": f.server, "path": "/srv/exchange", "protocols": []string{"web", "sftp", "scp"}}, 201), &share)
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Private", "slug": "private", "source": "folder", "environmentId": f.server, "path": "/srv/private", "protocols": []string{"web"}}, 201), &other)

	// Settings: off, no key; only administrators; port checked.
	var protocols []struct {
		Protocol string
		Enabled  bool
		Version  int
		HostKey  *struct{ Fingerprint, KnownHosts string }
		State    struct{ Listening bool }
	}
	json.Unmarshal(f.call("GET", "/api/file-protocols", nil, 200), &protocols)
	if len(protocols) != 3 || protocols[0].Protocol != "sftp" || protocols[0].Enabled || protocols[0].HostKey != nil {
		t.Fatalf("protocols %+v", protocols)
	}
	_, viewer := f.person("viewer-1", "viewer")
	viewer.call("GET", "/api/file-protocols", nil, 403)
	viewer.call("PUT", "/api/file-protocols/sftp", map[string]any{"enabled": true}, 403)
	f.call("PUT", "/api/file-protocols/sftp", map[string]any{"enabled": true, "listen": "127.0.0.1:99999"}, 400)
	f.call("PUT", "/api/file-protocols/smb", map[string]any{"enabled": true, "listen": ":445"}, 400)
	port := sftpPort(t)
	addr := "127.0.0.1:" + strconv.Itoa(port)
	var sftpSettings struct {
		Version int
		HostKey struct{ Fingerprint, KnownHosts string }
	}
	json.Unmarshal(f.call("PUT", "/api/file-protocols/sftp", map[string]any{"enabled": true, "listen": addr, "options": map[string]any{"scp": true}, "version": protocols[0].Version}, 200), &sftpSettings)
	if !strings.HasPrefix(sftpSettings.HostKey.Fingerprint, "SHA256:") || !strings.Contains(sftpSettings.HostKey.KnownHosts, "ssh-ed25519 ") {
		t.Fatalf("host key %+v", sftpSettings.HostKey)
	}
	fingerprint := sftpSettings.HostKey.Fingerprint
	var sealed string
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT host_key FROM file_protocols WHERE protocol='sftp'`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "PRIVATE KEY") {
		t.Fatal("the host key is not sealed")
	}

	listenCtx, stopListeners := context.WithCancel(f.ctx)
	defer stopListeners()
	go f.app.FileShare.RunListeners(listenCtx)
	waitUntil(t, 10*time.Second, "SFTP listening", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	})

	// Accounts: a Share User with a password and a key (Read And Write), an
	// Upload Only Share User with a key, and a regular user with Read.
	partnerKey, dropperKey := newSSHKey(t), newSSHKey(t)
	var partner struct {
		User     struct{ ID string }
		Password string
	}
	json.Unmarshal(f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "partner", "passwordMode": "generate",
		"sshKeys": []map[string]any{{"publicKey": partnerKey.line, "name": "laptop"}}, "grants": []map[string]any{{"shareId": share.ID, "level": "write"}}}, 201), &partner)
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "dropper", "passwordMode": "none",
		"sshKeys": []map[string]any{{"publicKey": dropperKey.line}}, "grants": []map[string]any{{"shareId": share.ID, "level": "upload"}}}, 201)
	carolID, carol := f.person("carol", "viewer")
	f.call("POST", "/api/file-shares/"+share.ID+"/grants", map[string]any{"principal": "user", "userId": carolID, "level": "read"}, 201)
	f.call("POST", "/api/file-shares/"+other.ID+"/grants", map[string]any{"principal": "user", "userId": carolID, "level": "read"}, 201)
	var carolSecret struct {
		Secret   struct{ ID string }
		Password string
	}
	json.Unmarshal(carol.call("POST", "/api/me/file-access", map[string]any{"kind": "password", "generate": true}, 201), &carolSecret)

	// My Access tells them where to connect and what to compare.
	var portal struct {
		Connect []struct {
			Protocol, Host, Fingerprint, Command string
			Port                                 int
			Available                            bool
		}
	}
	json.Unmarshal(carol.call("GET", "/files-api/me", nil, 200), &portal)
	if len(portal.Connect) != 1 || !portal.Connect[0].Available || portal.Connect[0].Port != port || !strings.Contains(portal.Connect[0].Fingerprint, fingerprint) {
		t.Fatalf("connect %+v", portal.Connect)
	}

	config := func(user string, auths ...ssh.AuthMethod) *ssh.ClientConfig {
		return &ssh.ClientConfig{User: user, Auth: auths, Timeout: 10 * time.Second, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != fingerprint {
				return fmt.Errorf("host key %s, want %s", ssh.FingerprintSHA256(key), fingerprint)
			}
			return nil
		}}
	}
	open := func(c *ssh.Client) *sftp.Client {
		t.Helper()
		s, err := sftp.NewClient(c)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	dial := func(user string, auths ...ssh.AuthMethod) (*ssh.Client, error) {
		return ssh.Dial("tcp", addr, config(user, auths...))
	}
	mustDial := func(user string, auths ...ssh.AuthMethod) *ssh.Client {
		t.Helper()
		c, err := dial(user, auths...)
		if err != nil {
			t.Fatalf("%s: %v", user, err)
		}
		return c
	}

	// The Share User's account password works (local, no second factor).
	pc := mustDial("partner", ssh.Password(partner.Password))
	ps := open(pc)
	root, err := ps.ReadDir("/")
	if err != nil || len(root) != 1 || root[0].Name() != "exchange" || !root[0].IsDir() {
		t.Fatalf("root %v %v", root, err)
	}
	if b := readAll(t, ps, "/exchange/report.txt"); string(b) != "quarterly" {
		t.Fatalf("report %q", b)
	}
	if err := ps.Mkdir("/exchange/in"); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 3<<20+17)
	rand.Read(payload)
	w, err := ps.Create("/exchange/in/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.ReadFrom(bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(data, "in", "big.bin")); sha(got) != sha(payload) {
		t.Fatal("the upload differs on disk")
	}
	if err := ps.Rename("/exchange/in/big.bin", "/exchange/in/renamed.bin"); err != nil {
		t.Fatal(err)
	}
	if st, err := ps.Stat("/exchange/in/renamed.bin"); err != nil || st.Size() != int64(len(payload)) {
		t.Fatalf("stat %v %v", st, err)
	}
	if err := ps.Remove("/exchange/in/renamed.bin"); err != nil {
		t.Fatal(err)
	}
	// The tree's top is read-only; other shares and paths out are not there.
	if err := ps.Mkdir("/new-share"); err == nil {
		t.Fatal("made a folder in /")
	}
	if _, err := ps.ReadDir("/private"); err == nil {
		t.Fatal("listed a share without access")
	}
	for _, p := range []string{"/exchange/../private/secret.txt", "/exchange/../../srv/private/secret.txt", "/../../../srv/private/secret.txt", "/exchange/\x01x"} {
		if _, err := ps.Open(p); err == nil {
			t.Fatalf("opened %q", p)
		}
	}
	if links {
		if _, err := ps.Open("/exchange/escape/secret.txt"); err == nil {
			t.Fatal("followed a link out of the share")
		}
	}
	if err := ps.Rename("/exchange/report.txt", "/private/report.txt"); err == nil {
		t.Fatal("moved a file to another share")
	}
	ps.Close()
	pc.Close()

	// Keys: the owner's key for their own name only.
	kc := mustDial("partner", ssh.PublicKeys(partnerKey.signer))
	if _, err := open(kc).ReadDir("/exchange"); err != nil {
		t.Fatal(err)
	}
	kc.Close()
	if _, err := dial("dropper", ssh.PublicKeys(partnerKey.signer)); err == nil {
		t.Fatal("a key signed in for another account")
	}

	// Upload Only: uploads, sees only its own uploads, cannot download or
	// replace.
	dc := mustDial("dropper", ssh.PublicKeys(dropperKey.signer))
	ds := open(dc)
	dw, err := ds.Create("/exchange/drop.txt")
	if err != nil {
		t.Fatal(err)
	}
	dw.Write([]byte("dropped"))
	if err = dw.Close(); err != nil {
		t.Fatal(err)
	}
	list, err := ds.ReadDir("/exchange")
	if err != nil || len(list) != 1 || list[0].Name() != "drop.txt" {
		t.Fatalf("upload only list %v %v", names(list), err)
	}
	if r, err := ds.Open("/exchange/drop.txt"); err == nil {
		if _, err = io.ReadAll(r); err == nil {
			t.Fatal("Upload Only downloaded")
		}
	}
	if w, err := ds.Create("/exchange/report.txt"); err == nil {
		w.Write([]byte("x"))
		if w.Close() == nil {
			t.Fatal("Upload Only replaced a file")
		}
	}
	if b, _ := os.ReadFile(filepath.Join(data, "report.txt")); string(b) != "quarterly" {
		t.Fatal("report.txt changed")
	}
	ds.Close()
	dc.Close()

	// A regular user: never their web password; their file access password
	// at Read, which lists only shares allowing SFTP.
	if _, err := dial("carol", ssh.Password("carol-password")); err == nil {
		t.Fatal("a web password signed in over SFTP")
	}
	cc := mustDial("carol", ssh.Password(carolSecret.Password))
	cs := open(cc)
	if root, _ := cs.ReadDir("/"); len(root) != 1 || root[0].Name() != "exchange" {
		t.Fatalf("carol's root %v", names(root))
	}
	if _, err := cs.Create("/exchange/nope.txt"); err == nil {
		t.Fatal("Read created a file")
	}
	// Revoking the password ends the open session within seconds.
	carol.call("POST", "/api/me/file-access/"+carolSecret.Secret.ID+"/revoke", nil, 200)
	waitUntil(t, 15*time.Second, "the revoked session to end", func() bool {
		_, err := cs.ReadDir("/exchange")
		return err != nil
	})
	cc.Close()

	// Legacy SCP: upload into a folder, a name with a path refused, download.
	sc := mustDial("partner", ssh.PublicKeys(partnerKey.signer))
	out, code := scpRun(t, sc, "scp -t /exchange/", "C0644 5 hello.txt\nhello\x00")
	if code != 0 || out[0] != 0 {
		t.Fatalf("scp -t: %d %q", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(data, "hello.txt")); string(b) != "hello" {
		t.Fatalf("scp upload %q", b)
	}
	out, code = scpRun(t, sc, "scp -t /exchange/", "C0644 1 ../evil.txt\nx\x00")
	if code == 0 || !bytes.Contains(out, []byte("invalid name")) {
		t.Fatalf("scp path name: %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.root, "srv", "evil.txt")); err == nil {
		t.Fatal("scp wrote outside the share")
	}
	out, code = scpRun(t, sc, "scp -f /exchange/report.txt", "\x00\x00\x00\x00")
	if code != 0 || !bytes.HasPrefix(out, []byte("C0644 9 report.txt\nquarterly\x00")) {
		t.Fatalf("scp -f: %d %q", code, out)
	}
	if _, code = scpRun(t, sc, "ls -la", ""); code == 0 {
		t.Fatal("ran a command other than scp")
	}
	sc.Close()

	// The files lockout factor: failures over file programs lock file
	// sign-in from that network, and never the person's web sign-in.
	check := func(ctx context.Context, userID, password string) bool {
		return f.app.FileShare.CheckFileAccessPassword(ctx, userID, password, "sftp", netipAddr("203.0.113.9"))
	}
	for i := 0; i < 5; i++ {
		if _, err := f.app.Auth.ProtocolPassword(f.ctx, "partner", "wrong-password-guess", "203.0.113.9", "sftp", check); !errors.Is(err, auth.ErrProtocolFailed) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := f.app.Auth.ProtocolPassword(f.ctx, "partner", partner.Password, "203.0.113.9", "sftp", check); !errors.Is(err, auth.ErrProtocolLocked) {
		t.Fatalf("after five failures: %v", err)
	}
	if _, err := f.app.Auth.ProtocolPassword(f.ctx, "partner", partner.Password, "198.51.100.20", "sftp", check); err != nil {
		t.Fatalf("from another network: %v", err)
	}
	// A local Share User's account password also guards the web, so its
	// failures count there too, from that network only.
	locks := func(name string) (files, web int) {
		f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE factor='files'), count(*) FILTER (WHERE factor='password') FROM auth_failures WHERE locked_until>now() AND subject LIKE '%'||$1||'%'`, name).Scan(&files, &web)
		return
	}
	if files, web := locks("partner"); files != 1 || web != 1 {
		t.Fatalf("partner's locks: files %d, web %d", files, web)
	}
	f.signIn("partner", partner.Password, 200)
	// A regular user's guesses over file programs lock file sign-in only.
	for i := 0; i < 6; i++ {
		f.app.Auth.ProtocolPassword(f.ctx, "carol", "carol-password", "203.0.113.10", "sftp", check)
	}
	if files, web := locks("carol"); files != 1 || web != 0 {
		t.Fatalf("carol's locks: files %d, web %d", files, web)
	}
	if left := f.app.Auth.ProtocolLockedFor(f.ctx, "carol", "203.0.113.10"); left <= 0 {
		t.Fatal("carol's file sign-in is not locked")
	}

	// A standby's tunnel: signed, with the client's address kept.
	f.app.Audit.DB.Exec(f.ctx, `DELETE FROM file_transfers`)
	unsigned := tunnelConn(t, f, "", "198.51.100.7:4444")
	if unsigned != nil {
		t.Fatal("an unsigned tunnel was accepted")
	}
	tc := tunnelConn(t, f, "standby-1", "198.51.100.7:4444")
	if tc == nil {
		t.Fatal("the signed tunnel was refused")
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(tc, "tunnel", config("partner", ssh.PublicKeys(partnerKey.signer)))
	if err != nil {
		t.Fatal(err)
	}
	ts := open(ssh.NewClient(sshConn, chans, reqs))
	tw, err := ts.Create("/exchange/via-standby.txt")
	if err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("forwarded"))
	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}
	ts.Close()
	var ip string
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT host(client_ip) FROM file_transfers WHERE path='/via-standby.txt' AND protocol='sftp'`).Scan(&ip)
	if ip != "198.51.100.7" {
		t.Fatalf("tunnel address %q", ip)
	}

	// Audit: sign-ins, settings, transfers.
	var signins, failed, settings, uploads int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE action='fileshare.signin'), count(*) FILTER (WHERE action='fileshare.signin.failed'),
 count(*) FILTER (WHERE action='fileshare.protocol.update'), count(*) FILTER (WHERE action='fileshare.upload') FROM audit`).Scan(&signins, &failed, &settings, &uploads)
	if signins < 6 || failed < 6 || settings != 1 || uploads < 3 {
		t.Fatalf("audit: signins %d failed %d settings %d uploads %d", signins, failed, settings, uploads)
	}

	// OpenSSH's own clients, when asked for (WMI_OPENSSH_TEST=1).
	if os.Getenv("WMI_OPENSSH_TEST") != "" {
		openSSHClients(t, port, partnerKey, data)
	}

	// Rotation: the previous key keeps answering for 7 days, the new key is
	// announced; a second rotation waits.
	var rotated struct {
		HostKey    struct{ Fingerprint string }
		OldHostKey *struct {
			Fingerprint string
			Until       time.Time
		}
	}
	json.Unmarshal(f.call("POST", "/api/file-protocols/sftp/rotate-key", nil, 200), &rotated)
	if rotated.OldHostKey == nil || rotated.OldHostKey.Fingerprint != fingerprint || rotated.HostKey.Fingerprint == fingerprint || time.Until(rotated.OldHostKey.Until) < 6*24*time.Hour {
		t.Fatalf("rotated %+v", rotated)
	}
	f.call("POST", "/api/file-protocols/sftp/rotate-key", nil, 409)
	time.Sleep(6 * time.Second)
	rc := mustDial("partner", ssh.PublicKeys(partnerKey.signer))
	rc.Close()

	// Turning SFTP off closes the listener within seconds.
	var all []struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/file-protocols", nil, 200), &all)
	f.call("PUT", "/api/file-protocols/sftp", map[string]any{"enabled": false, "listen": addr, "options": map[string]any{"scp": true}, "version": all[0].Version}, 200)
	waitUntil(t, 10*time.Second, "SFTP to stop", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
		}
		return err != nil
	})
}

func netipAddr(s string) netip.Addr {
	a, _ := netip.ParseAddr(s)
	return a
}

func names(list []os.FileInfo) []string {
	out := []string{}
	for _, i := range list {
		out = append(out, i.Name())
	}
	return out
}

func readAll(t *testing.T, s *sftp.Client, p string) []byte {
	t.Helper()
	r, err := s.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitUntil(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// scpRun runs an exec request, sends input and returns stdout and the
// exit status.
func scpRun(t *testing.T, c *ssh.Client, cmd, input string) ([]byte, int) {
	t.Helper()
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var out, errOut bytes.Buffer
	s.Stdout, s.Stderr = &out, &errOut
	s.Stdin = strings.NewReader(input)
	err = s.Run(cmd)
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return append(out.Bytes(), errOut.Bytes()...), exit.ExitStatus()
	}
	if err != nil {
		return append(out.Bytes(), []byte(err.Error())...), -1
	}
	return out.Bytes(), 0
}

// tunnelConn opens /files-tunnel/sftp as a standby would, signed with the
// master key's replica key when id is set; nil when refused.
func tunnelConn(t *testing.T, f *fileChannelFixture, id, client string) net.Conn {
	t.Helper()
	host := strings.TrimPrefix(f.srv.URL, "https://")
	conn, err := tls.Dial("tcp", host, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "https://"+host+"/files-tunnel/sftp", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "wmi-tunnel")
	if id != "" {
		vault, _ := platform.NewVault(bytes.Repeat([]byte{43}, 32))
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		h := hmac.New(sha256.New, vault.Derive("core-replicas"))
		h.Write([]byte(strings.Join([]string{id, ts, client, "https", "GET", "/files-tunnel/sftp"}, "\n")))
		req.Header.Set("X-WMI-Replica", strings.Join([]string{id, ts, client, "https", hex.EncodeToString(h.Sum(nil))}, " "))
	}
	if err = req.Write(conn); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return nil
	}
	return conn
}

// openSSHClients runs the OpenSSH sftp and legacy scp (-O) programs
// against the server with a key.
func openSSHClients(t *testing.T, port int, key sshKey, data string) {
	t.Helper()
	dir := t.TempDir()
	block, err := ssh.MarshalPrivateKey(key.private, "")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "id_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	os.WriteFile(filepath.Join(dir, "local.txt"), []byte("from openssh"), 0o644)
	batch := filepath.Join(dir, "batch")
	os.WriteFile(batch, []byte("ls /exchange\nput "+filepath.ToSlash(filepath.Join(dir, "local.txt"))+" /exchange/openssh.txt\nget /exchange/report.txt "+filepath.ToSlash(filepath.Join(dir, "got.txt"))+"\n"), 0o644)
	common := []string{"-i", keyFile, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=" + filepath.Join(dir, "known"), "-o", "BatchMode=yes", "-P", strconv.Itoa(port)}
	out, err := exec.Command("sftp", append(common, "-b", batch, "partner@127.0.0.1")...).CombinedOutput()
	if err != nil {
		t.Fatalf("sftp: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(data, "openssh.txt")); string(b) != "from openssh" {
		t.Fatalf("sftp put: %q\n%s", b, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "got.txt")); string(b) != "quarterly" {
		t.Fatalf("sftp get: %q\n%s", b, out)
	}
	out, err = exec.Command("scp", append(append([]string{"-O"}, common...), filepath.Join(dir, "local.txt"), "partner@127.0.0.1:/exchange/legacy.txt")...).CombinedOutput()
	if err != nil {
		t.Fatalf("scp -O upload: %v\n%s", err, out)
	}
	out, err = exec.Command("scp", append(append([]string{"-O"}, common...), "partner@127.0.0.1:/exchange/legacy.txt", filepath.Join(dir, "back.txt"))...).CombinedOutput()
	if err != nil {
		t.Fatalf("scp -O download: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "back.txt")); string(b) != "from openssh" {
		t.Fatalf("scp -O round trip: %q", b)
	}
	t.Logf("OpenSSH sftp and scp -O: ok")
}
