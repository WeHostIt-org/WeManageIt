package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/studio-b12/gowebdav"
	"golang.org/x/crypto/ssh"
)

// TestFileConnections covers F6 end to end: File Connections over SFTP
// (an ssh Credential with a pinned host key) and WebDAV (a basic_auth
// Credential, pinned certificate) to this Core's own SFTP and WebDAV
// servers in front of a real agent; checks (metadata addresses, Via
// Server, Credential kinds and allowed hosts, who may save); test, browse
// and download, confinement to the base folder; and gateway shares on
// both, used through the File Share page, SFTP and WebDAV.
func TestFileConnections(t *testing.T) {
	f := newFileChannelFixture(t)
	src := filepath.Join(f.root, "srv", "source")
	os.MkdirAll(filepath.Join(src, "in"), 0o755)
	os.WriteFile(filepath.Join(src, "in", "hello.txt"), []byte("hello from the source"), 0o644)
	os.WriteFile(filepath.Join(f.root, "srv", "outside.txt"), []byte("outside"), 0o644)
	var source struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Source", "slug": "source", "source": "folder", "environmentId": f.server, "path": "/srv/source", "protocols": []string{"web", "sftp", "webdav"}}, 201), &source)
	svcID, svc := f.person("svc", "viewer")
	f.call("POST", "/api/file-shares/"+source.ID+"/grants", map[string]any{"principal": "user", "userId": svcID, "level": "write"}, 201)
	var secret struct{ Password string }
	json.Unmarshal(svc.call("POST", "/api/me/file-access", map[string]any{"kind": "password", "generate": true}, 201), &secret)

	// This Core's SFTP and WebDAV are the remote servers.
	port := sftpPort(t)
	sftpAddr := "127.0.0.1:" + strconv.Itoa(port)
	var protocols []struct {
		Protocol string
		Version  int
	}
	json.Unmarshal(f.call("GET", "/api/file-protocols", nil, 200), &protocols)
	var fingerprint string
	for _, p := range protocols {
		switch p.Protocol {
		case "sftp":
			var out struct{ HostKey struct{ Fingerprint string } }
			json.Unmarshal(f.call("PUT", "/api/file-protocols/sftp", map[string]any{"enabled": true, "listen": sftpAddr, "version": p.Version}, 200), &out)
			fingerprint = out.HostKey.Fingerprint
		case "webdav":
			f.call("PUT", "/api/file-protocols/webdav", map[string]any{"enabled": true, "listen": "", "version": p.Version}, 200)
		}
	}
	listenCtx, stop := context.WithCancel(f.ctx)
	defer stop()
	go f.app.FileShare.RunListeners(listenCtx)
	waitUntil(t, 10*time.Second, "SFTP listening", func() bool {
		c, err := net.DialTimeout("tcp", sftpAddr, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	u, _ := url.Parse(f.srv.URL)
	davPort, _ := strconv.Atoi(u.Port())

	ws := idOf(f.call("POST", "/api/workspaces", map[string]any{"name": "Transfers"}, 200))
	sshCred := idOf(f.call("POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "source-sftp", "type": "ssh",
		"value": map[string]any{"user": "svc", "password": secret.Password, "hostKeys": fingerprint, "allowedHosts": "127.0.0.1"}}, 200))
	davCred := idOf(f.call("POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "source-dav", "type": "basic_auth",
		"value": map[string]any{"user": "svc", "password": secret.Password, "allowedHosts": "127.0.0.1"}}, 200))
	otherCred := idOf(f.call("POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "elsewhere", "type": "basic_auth",
		"value": map[string]any{"user": "svc", "password": secret.Password, "allowedHosts": "files.example.com"}}, 200))
	if sshCred == "" || davCred == "" || otherCred == "" {
		t.Fatal("credentials")
	}

	conns := "/api/file-connections"
	// Checks.
	f.call("POST", conns, map[string]any{"name": "Meta", "protocol": "webdav", "host": "169.254.169.254", "workspaceId": ws, "credentialId": davCred}, 400)
	f.call("POST", conns, map[string]any{"name": "Via", "protocol": "webdav", "host": "127.0.0.1", "port": davPort, "workspaceId": ws, "credentialId": davCred, "viaEnvironmentId": f.server}, 400)
	f.call("POST", conns, map[string]any{"name": "Kind", "protocol": "sftp", "host": "127.0.0.1", "port": port, "workspaceId": ws, "credentialId": davCred}, 400)
	f.call("POST", conns, map[string]any{"name": "Hosts", "protocol": "webdav", "host": "127.0.0.1", "port": davPort, "workspaceId": ws, "credentialId": otherCred}, 400)
	f.call("POST", conns, map[string]any{"name": "SMB", "protocol": "smb", "host": "127.0.0.1", "workspaceId": ws, "credentialId": davCred}, 400)
	svc.call("GET", conns, nil, 403)
	svc.call("POST", conns, map[string]any{"name": "Mine", "protocol": "webdav", "host": "127.0.0.1", "port": davPort, "workspaceId": ws, "credentialId": davCred}, 403)

	type conn struct {
		ID         string
		AdminSaved bool
		Version    int
		Options    struct{ Certificate string }
		LastOK     bool
	}
	var viaSFTP, viaDAV conn
	json.Unmarshal(f.call("POST", conns, map[string]any{"name": "Source Over SFTP", "protocol": "sftp", "host": "127.0.0.1", "port": port, "basePath": "/source", "workspaceId": ws, "credentialId": sshCred}, 201), &viaSFTP)
	json.Unmarshal(f.call("POST", conns, map[string]any{"name": "Source Over WebDAV", "protocol": "webdav", "host": "127.0.0.1", "port": davPort, "basePath": "/dav/source", "workspaceId": ws, "credentialId": davCred,
		"options": map[string]any{"pinCertificate": true}}, 201), &viaDAV)
	if !viaSFTP.AdminSaved || !strings.HasPrefix(viaDAV.Options.Certificate, "SHA256:") {
		t.Fatalf("connections %+v %+v", viaSFTP, viaDAV)
	}
	f.call("POST", conns, map[string]any{"name": "Source Over SFTP", "protocol": "sftp", "host": "127.0.0.1", "port": port, "workspaceId": ws, "credentialId": sshCred}, 409)
	var unpinned conn
	json.Unmarshal(f.call("POST", conns, map[string]any{"name": "Unpinned", "protocol": "webdav", "host": "127.0.0.1", "port": davPort, "basePath": "/dav/source", "workspaceId": ws, "credentialId": davCred}, 201), &unpinned)

	type test struct {
		OK      bool
		Message string
		Entries int
	}
	for _, c := range []conn{viaSFTP, viaDAV} {
		var out test
		json.Unmarshal(f.call("POST", conns+"/"+c.ID+"/test", nil, 200), &out)
		if !out.OK || out.Entries != 1 {
			t.Fatalf("test %s: %+v", c.ID, out)
		}
		var listing struct {
			Entries []struct{ Name, Type string }
		}
		json.Unmarshal(f.call("GET", conns+"/"+c.ID+"/files?path=/in", nil, 200), &listing)
		if len(listing.Entries) != 1 || listing.Entries[0].Name != "hello.txt" {
			t.Fatalf("browse %+v", listing)
		}
		json.Unmarshal(f.call("GET", conns+"/"+c.ID+"/files?path=/../..", nil, 200), &listing)
		if len(listing.Entries) != 1 || listing.Entries[0].Name != "in" {
			t.Fatalf("above the base %+v", listing)
		}
		if b := f.call("GET", conns+"/"+c.ID+"/files/download?path=/in/hello.txt", nil, 200); string(b) != "hello from the source" {
			t.Fatalf("download %q", b)
		}
		f.call("GET", conns+"/"+c.ID+"/files/download?path=/../outside.txt", nil, 404)
	}
	var bad test
	json.Unmarshal(f.call("POST", conns+"/"+unpinned.ID+"/test", nil, 200), &bad)
	if bad.OK || !strings.Contains(strings.ToLower(bad.Message), "certificate") {
		t.Fatalf("an untrusted certificate was accepted: %+v", bad)
	}
	var listed []struct{ ID, Source, LastResult string }
	json.Unmarshal(f.call("GET", conns, nil, 200), &listed)
	if len(listed) != 3 {
		t.Fatalf("listed %+v", listed)
	}

	// Gateway shares: one on each connection.
	f.call("POST", "/api/file-shares", map[string]any{"name": "Nowhere", "slug": "nowhere", "source": "remote", "connectionId": viaDAV.ID, "path": "/missing", "protocols": []string{"web"}}, 400)
	var gwDAV, gwSFTP struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Gateway DAV", "slug": "gw-dav", "source": "remote", "connectionId": viaDAV.ID, "path": "/in", "protocols": []string{"web", "sftp"}}, 201), &gwDAV)
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Gateway SFTP", "slug": "gw-sftp", "source": "remote", "connectionId": viaSFTP.ID, "path": "/in", "protocols": []string{"web", "webdav"}}, 201), &gwSFTP)
	userID, user := f.person("gwuser", "viewer")
	for _, id := range []string{gwDAV.ID, gwSFTP.ID} {
		f.call("POST", "/api/file-shares/"+id+"/grants", map[string]any{"principal": "user", "userId": userID, "level": "write"}, 201)
	}
	var mine struct{ Password string }
	json.Unmarshal(user.call("POST", "/api/me/file-access", map[string]any{"kind": "password", "generate": true}, 201), &mine)

	// The File Share page lists and downloads through the gateway.
	var page struct {
		Entries []struct{ Name string }
	}
	for _, slug := range []string{"gw-dav", "gw-sftp"} {
		json.Unmarshal(user.call("GET", "/files-api/shares/"+slug+"/list?path=/", nil, 200), &page)
		if len(page.Entries) != 1 || page.Entries[0].Name != "hello.txt" {
			t.Fatalf("%s: %+v", slug, page)
		}
		if b := user.raw("GET", "/files-api/shares/"+slug+"/download?path=/hello.txt", nil, 200); string(b) != "hello from the source" {
			t.Fatalf("%s download %q", slug, b)
		}
		user.raw("GET", "/files-api/shares/"+slug+"/download?path=/../../outside.txt", nil, 404)
	}

	// SFTP into the WebDAV gateway: a write lands in the source folder.
	cfg := &ssh.ClientConfig{User: "gwuser", Auth: []ssh.AuthMethod{ssh.Password(mine.Password)}, Timeout: 10 * time.Second, HostKeyCallback: ssh.InsecureIgnoreHostKey()}
	sc, err := ssh.Dial("tcp", sftpAddr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	sf, err := sftp.NewClient(sc)
	if err != nil {
		t.Fatal(err)
	}
	defer sf.Close()
	content := bytes.Repeat([]byte("gateway "), 200_000)
	w, err := sf.Create("/gw-dav/through-sftp.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(w, bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(src, "in", "through-sftp.bin")); !bytes.Equal(b, content) {
		t.Fatalf("through the WebDAV gateway: %d bytes", len(b))
	}
	if b := readAll(t, sf, "/gw-dav/through-sftp.bin"); !bytes.Equal(b, content) {
		t.Fatalf("read back %d bytes", len(b))
	}
	if err := sf.Rename("/gw-dav/through-sftp.bin", "/gw-dav/renamed.bin"); err != nil {
		t.Fatal(err)
	}
	if err := sf.Remove("/gw-dav/renamed.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "in", "renamed.bin")); err == nil {
		t.Fatal("remove did not reach the source")
	}

	// WebDAV into the SFTP gateway.
	dc := gowebdav.NewClient(f.srv.URL+"/dav/", "gwuser", mine.Password)
	dc.SetTransport(f.srv.Client().Transport)
	if err := dc.Write("/gw-sftp/through-dav.txt", []byte("via dav and sftp"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(src, "in", "through-dav.txt")); string(b) != "via dav and sftp" {
		t.Fatalf("through the SFTP gateway: %q", b)
	}
	if err := dc.Mkdir("/gw-sftp/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(src, "in", "sub")); err != nil || !fi.IsDir() {
		t.Fatal("mkdir did not reach the source")
	}
	// No leftover part files.
	entries, _ := os.ReadDir(filepath.Join(src, "in"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "~wmi-part-") {
			t.Fatalf("part file left: %s", e.Name())
		}
	}

	// A share on a connection keeps it: the connection's Activity shows
	// the person, and the connection lists its shares.
	var who string
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT coalesce(u.username,'') FROM file_transfers t LEFT JOIN users u ON u.id=t.user_id WHERE t.share_id=$1 AND t.action='upload' ORDER BY t.at DESC LIMIT 1`, gwSFTP.ID).Scan(&who)
	if who != "gwuser" {
		t.Fatalf("activity names %q", who)
	}
	var one struct{ UsedBy []string }
	json.Unmarshal(f.call("GET", conns+"/"+viaDAV.ID, nil, 200), &one)
	if len(one.UsedBy) != 1 || one.UsedBy[0] != "Gateway DAV" {
		t.Fatalf("used by %+v", one.UsedBy)
	}
	// Changing a connection needs its version.
	f.call("PUT", conns+"/"+viaSFTP.ID, map[string]any{"name": "Source Over SFTP", "host": "127.0.0.1", "port": port, "basePath": "/source", "workspaceId": ws, "credentialId": sshCred, "version": 99}, 409)
	f.call("PUT", conns+"/"+viaSFTP.ID, map[string]any{"name": "Source SFTP", "host": "127.0.0.1", "port": port, "basePath": "/source", "workspaceId": ws, "credentialId": sshCred, "version": viaSFTP.Version}, 200)
	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.connection.create','fileshare.connection.update','fileshare.connection.download')`).Scan(&n)
	if n < 6 {
		t.Fatalf("connection audits: %d", n)
	}
}
