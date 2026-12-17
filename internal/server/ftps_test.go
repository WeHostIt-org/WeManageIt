package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"

	"wemanageit/internal/modules/flows"
)

// TestFTPS covers F8 with a real FTP client library (jlaffaye/ftp) against
// a real agent: explicit and implicit TLS, sign-in with a file access
// password (a web password refused, a named account refused on a plain
// connection before its password), list, download, upload (streamed and
// committed), rename, delete, mkdir, resume refused, folders confined to
// the shares, anonymous access over FTPS and, with Allow Plain FTP, over
// plain FTP, read-only; then the F6 FTPS client: a File Connection to this
// server (pinned certificate), browse, a gateway share on it, and a
// Transfer Job end on it (F7).
func TestFTPS(t *testing.T) {
	f := newFileChannelFixture(t)
	docs := filepath.Join(f.root, "srv", "docs")
	os.MkdirAll(docs, 0o755)
	os.WriteFile(filepath.Join(docs, "hello.txt"), []byte("hello over ftps"), 0o644)
	os.WriteFile(filepath.Join(f.root, "srv", "outside.txt"), []byte("outside"), 0o644)
	f.app.FileShare.TLS = func() *tls.Config { return f.srv.TLS }

	var share struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Docs", "slug": "docs", "source": "folder", "environmentId": f.server, "path": "/srv/docs", "protocols": []string{"web", "ftps"}}, 201), &share)
	userID, user := f.person("ftpuser", "viewer")
	f.call("POST", "/api/file-shares/"+share.ID+"/grants", map[string]any{"principal": "user", "userId": userID, "level": "write"}, 201)
	var secret struct{ Password string }
	json.Unmarshal(user.call("POST", "/api/me/file-access", map[string]any{"kind": "password", "generate": true}, 201), &secret)

	port, implicit, passive := sftpPort(t), sftpPort(t), sftpPort(t)
	addr, implicitAddr := "127.0.0.1:"+strconv.Itoa(port), "127.0.0.1:"+strconv.Itoa(implicit)
	var protocols []struct {
		Protocol string
		Version  int
	}
	json.Unmarshal(f.call("GET", "/api/file-protocols", nil, 200), &protocols)
	version := 0
	for _, p := range protocols {
		if p.Protocol == "ftps" {
			version = p.Version
		}
	}
	opts := map[string]any{"implicitListen": implicitAddr, "passiveStart": passive, "passiveEnd": passive + 9, "passiveHost": "127.0.0.1"}
	f.call("PUT", "/api/file-protocols/ftps", map[string]any{"enabled": true, "listen": addr, "options": map[string]any{"passiveStart": 80, "passiveEnd": 90}, "version": version}, 400)
	f.call("PUT", "/api/file-protocols/ftps", map[string]any{"enabled": true, "listen": addr, "options": map[string]any{"passiveStart": port, "passiveEnd": port + 5}, "version": version}, 400)
	var out struct{ Version int }
	json.Unmarshal(f.call("PUT", "/api/file-protocols/ftps", map[string]any{"enabled": true, "listen": addr, "options": opts, "version": version}, 200), &out)
	listenCtx, stop := context.WithCancel(f.ctx)
	defer stop()
	go f.app.FileShare.RunListeners(listenCtx)
	waitUntil(t, 10*time.Second, "FTPS listening", func() bool {
		c, err := net.DialTimeout("tcp", implicitAddr, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	tc := &tls.Config{InsecureSkipVerify: true}
	explicit := func() *ftp.ServerConn {
		t.Helper()
		c, err := ftp.Dial(addr, ftp.DialWithExplicitTLS(tc), ftp.DialWithTimeout(10*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// A web password is not a file access password.
	c := explicit()
	if err := c.Login("ftpuser", "ftpuser-password"); err == nil {
		t.Fatal("a web password signed in")
	}
	c.Quit()
	c = explicit()
	if err := c.Login("ftpuser", secret.Password); err != nil {
		t.Fatal(err)
	}
	entries, err := c.List("/")
	if err != nil || len(entries) != 1 || entries[0].Name != "docs" {
		t.Fatalf("root %+v %v", entries, err)
	}
	r, err := c.Retr("/docs/hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "hello over ftps" {
		t.Fatalf("download %q", b)
	}
	content := bytes.Repeat([]byte("ftps upload "), 300_000)
	if err := c.Stor("/docs/up.bin", bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(docs, "up.bin")); !bytes.Equal(got, content) {
		t.Fatalf("upload: %d bytes", len(got))
	}
	if err := c.StorFrom("/docs/up.bin", bytes.NewReader([]byte("more")), 10); err == nil {
		t.Fatal("a resumed upload was accepted")
	}
	if err := c.MakeDir("/docs/sub"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("/docs/up.bin", "/docs/sub/moved.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(docs, "sub", "moved.bin")); err != nil {
		t.Fatal("rename did not reach the folder")
	}
	if err := c.Delete("/docs/sub/moved.bin"); err != nil {
		t.Fatal(err)
	}
	if err := c.MakeDir("/newshare"); err == nil {
		t.Fatal("made a folder in the root")
	}
	if r, err := c.Retr("/docs/../../outside.txt"); err == nil {
		b, _ := io.ReadAll(r)
		r.Close()
		t.Fatalf("read outside the share: %q", b)
	}
	c.Quit()

	// Implicit TLS.
	ic, err := ftp.Dial(implicitAddr, ftp.DialWithTLS(tc), ftp.DialWithTimeout(10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := ic.Login("ftpuser", secret.Password); err != nil {
		t.Fatal(err)
	}
	if names, err := ic.NameList("/docs"); err != nil || !strings.Contains(strings.Join(names, ","), "hello.txt") {
		t.Fatalf("implicit list %v %v", names, err)
	}
	ic.Quit()

	// Plain FTP: refused for named accounts; anonymous only with Allow
	// Plain FTP, read-only.
	plain := func() *ftp.ServerConn {
		t.Helper()
		c, err := ftp.Dial(addr, ftp.DialWithTimeout(10*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	p := plain()
	if err := p.Login("ftpuser", secret.Password); err == nil {
		t.Fatal("a named account signed in without TLS")
	}
	var full struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/file-shares/"+share.ID, nil, 200), &full)
	f.call("PUT", "/api/file-shares/"+share.ID, map[string]any{"name": "Docs", "slug": "docs", "protocols": []string{"web", "ftps"}, "version": full.Version,
		"anonymous": map[string]any{"protocols": []string{"ftps", "ftp"}}}, 200)
	p = plain()
	if err := p.Login("anonymous", "guest@example.com"); err == nil {
		t.Fatal("plain anonymous without Allow Plain FTP")
	}
	a := explicit()
	if err := a.Login("anonymous", "guest@example.com"); err != nil {
		t.Fatal(err)
	}
	if r, err := a.Retr("/docs/hello.txt"); err != nil {
		t.Fatal(err)
	} else {
		r.Close()
	}
	if err := a.Stor("/docs/anon.txt", strings.NewReader("no")); err == nil {
		t.Fatal("anonymous uploaded")
	}
	a.Quit()
	opts["allowPlain"] = true
	f.call("PUT", "/api/file-protocols/ftps", map[string]any{"enabled": true, "listen": addr, "options": opts, "version": out.Version}, 200)
	// The new settings restart the listeners: until they are back, a
	// connection is refused, so the wait retries instead of failing.
	waitUntil(t, 10*time.Second, "plain anonymous", func() bool {
		p, err := ftp.Dial(addr, ftp.DialWithTimeout(time.Second))
		if err != nil {
			return false
		}
		defer p.Quit()
		return p.Login("anonymous", "guest@example.com") == nil
	})
	p = plain()
	if err := p.Login("anonymous", "guest@example.com"); err != nil {
		t.Fatal(err)
	}
	r, err = p.Retr("/docs/hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(r)
	r.Close()
	if string(b) != "hello over ftps" {
		t.Fatalf("plain anonymous read %q", b)
	}
	if err := p.Stor("/docs/anon.txt", strings.NewReader("no")); err == nil {
		t.Fatal("plain anonymous uploaded")
	}
	p.Quit()
	if _, err := os.Stat(filepath.Join(docs, "anon.txt")); err == nil {
		t.Fatal("anonymous upload reached the folder")
	}
	var protos []string
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT array_agg(DISTINCT protocol) FROM file_transfers WHERE share_id=$1`, share.ID).Scan(&protos)
	if !strings.Contains(strings.Join(protos, ","), "ftps") || !strings.Contains(strings.Join(protos, ","), "ftp") {
		t.Fatalf("activity protocols %v", protos)
	}

	// The F6 FTPS client against this server.
	ws := idOf(f.call("POST", "/api/workspaces", map[string]any{"name": "FTPS"}, 200))
	cred := idOf(f.call("POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "docs-ftps", "type": "basic_auth",
		"value": map[string]any{"user": "ftpuser", "password": secret.Password, "allowedHosts": "127.0.0.1"}}, 200))
	var conn struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-connections", map[string]any{"name": "Docs Over FTPS", "protocol": "ftps", "host": "127.0.0.1", "port": port, "basePath": "/docs",
		"workspaceId": ws, "credentialId": cred, "options": map[string]any{"tls": "explicit", "pinCertificate": true}}, 201), &conn)
	var test struct {
		OK      bool
		Message string
	}
	json.Unmarshal(f.call("POST", "/api/file-connections/"+conn.ID+"/test", nil, 200), &test)
	if !test.OK {
		t.Fatalf("FTPS connection test: %s", test.Message)
	}
	if b := f.call("GET", "/api/file-connections/"+conn.ID+"/files/download?path=/hello.txt", nil, 200); string(b) != "hello over ftps" {
		t.Fatalf("FTPS client download %q", b)
	}
	var gw struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Gateway FTPS", "slug": "gw-ftps", "source": "remote", "connectionId": conn.ID, "path": "/", "protocols": []string{"web"}}, 201), &gw)
	f.call("POST", "/api/file-shares/"+gw.ID+"/grants", map[string]any{"principal": "user", "userId": userID, "level": "read"}, 201)
	if b := user.raw("GET", "/files-api/shares/gw-ftps/download?path=/hello.txt", nil, 200); string(b) != "hello over ftps" {
		t.Fatalf("gateway download %q", b)
	}
	// A transfer from the FTPS connection into the share (as an admin with
	// File sharing management and use of the Credential).
	adminID := ""
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT saved_by::text FROM file_connections WHERE id=$1`, conn.ID).Scan(&adminID)
	f.call("POST", "/api/file-shares/"+share.ID+"/grants", map[string]any{"principal": "user", "userId": adminID, "level": "write"}, 201)
	res, err := f.app.FileShare.Transfer(f.ctx, flows.TransferSpec{UserID: adminID, Mode: "copy", Overwrite: "never", Verify: "sha256",
		Source: flows.TransferEnd{Kind: "connection", ID: conn.ID, Path: "/"}, Target: flows.TransferEnd{Kind: "share", ID: share.ID, Path: "/sub"}, Include: []string{"hello.txt"}})
	if err != nil || res.Copied != 1 {
		t.Fatalf("transfer from FTPS %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(docs, "sub", "hello.txt")); string(b) != "hello over ftps" {
		t.Fatalf("transferred %q", b)
	}
}
