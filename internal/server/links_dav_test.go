package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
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

// visitor is a browser with no account: its own cookies, no session.
func (f *fileChannelFixture) visitor() *shareClient {
	jar, _ := cookiejar.New(nil)
	c := *f.srv.Client()
	c.Jar = jar
	return &shareClient{f: f, c: &c}
}

// TestLinks covers F5's public links end to end against a real agent:
// making links (checks on expiry, password, kind, the creator's access),
// a folder link's listing, downloads (attachment, nosniff, no-store,
// noindex) and zip, the download limit, a single-file link, a password
// with its cookie and lock after ten wrong tries, a drop box (uploads,
// never listing; a clash gets " (2)"), revoking, a Manage grant's own
// links, a link that stops when its creator's grant goes, and audit.
func TestLinks(t *testing.T) {
	f := newFileChannelFixture(t)
	data := filepath.Join(f.root, "srv", "outbox")
	os.MkdirAll(filepath.Join(data, "docs"), 0o755)
	os.MkdirAll(filepath.Join(data, "drop"), 0o755)
	os.WriteFile(filepath.Join(data, "docs", "plan.txt"), []byte("the plan"), 0o644)
	os.WriteFile(filepath.Join(data, "docs", "page.html"), []byte("<script>alert(1)</script>"), 0o644)
	os.WriteFile(filepath.Join(data, "top.txt"), []byte("top"), 0o644)
	var share struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Outbox", "slug": "outbox", "source": "folder", "environmentId": f.server, "path": "/srv/outbox", "protocols": []string{"web", "sftp"}}, 201), &share)
	links := "/api/file-shares/" + share.ID + "/links"
	week := time.Now().Add(7 * 24 * time.Hour)

	// Checks.
	f.call("POST", links, map[string]any{"kind": "files", "path": "/docs"}, 400)
	f.call("POST", links, map[string]any{"kind": "files", "path": "/docs", "expiresAt": time.Now().Add(-time.Hour)}, 400)
	f.call("POST", links, map[string]any{"kind": "files", "path": "/docs", "expiresAt": time.Now().Add(400 * 24 * time.Hour)}, 400)
	f.call("POST", links, map[string]any{"kind": "files", "path": "/docs", "expiresAt": week, "password": "short"}, 400)
	f.call("POST", links, map[string]any{"kind": "files", "path": "/../etc", "expiresAt": week}, 400)
	f.call("POST", links, map[string]any{"kind": "files", "path": "/missing", "expiresAt": week}, 400)
	f.call("POST", links, map[string]any{"kind": "dropbox", "path": "/top.txt", "expiresAt": week}, 400)
	f.call("POST", links, map[string]any{"kind": "other", "path": "/", "expiresAt": week}, 400)

	type created struct {
		Link  struct{ ID, Hint, State string }
		Token string
		URL   string
	}
	var folder created
	json.Unmarshal(f.call("POST", links, map[string]any{"kind": "files", "path": "/docs", "expiresAt": week, "maxDownloads": 3, "label": "Docs", "message": "Here you go"}, 201), &folder)
	if !strings.HasPrefix(folder.Token, "wms_") || !strings.HasSuffix(folder.URL, "/s/"+folder.Token) || folder.Link.Hint != folder.Token[len(folder.Token)-4:] || folder.Link.State != "active" {
		t.Fatalf("link %+v", folder)
	}
	var stored []byte
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT digest FROM file_share_links WHERE id=$1`, folder.Link.ID).Scan(&stored)
	if len(stored) != 32 || bytes.Contains(stored, []byte(folder.Token)) {
		t.Fatal("the token is stored")
	}
	var listed []struct{ ID, State string }
	json.Unmarshal(f.call("GET", links, nil, 200), &listed)
	if len(listed) != 1 || bytes.Contains(f.call("GET", links, nil, 200), []byte(folder.Token)) {
		t.Fatalf("links %+v", listed)
	}

	// A visitor: the page, info, listing, download headers, zip.
	v := f.visitor()
	base := "/s/" + folder.Token
	// The page is the File Share app (files.html; the test has no web build).
	res := v.head(base + "/info")
	if res.Header.Get("X-Robots-Tag") == "" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("page headers %v", res.Header)
	}
	var info struct {
		Label, Kind, Target, Message, SharedBy, State string
		Unlocked                                      bool
		DownloadsLeft                                 *int
	}
	json.Unmarshal(v.call("GET", base+"/info", nil, 200), &info)
	if info.Label != "Docs" || info.Target != "folder" || !info.Unlocked || info.Message != "Here you go" || info.DownloadsLeft == nil || *info.DownloadsLeft != 3 || info.SharedBy == "" {
		t.Fatalf("info %+v", info)
	}
	var listing struct {
		Entries []struct{ Name string }
	}
	json.Unmarshal(v.call("GET", base+"/list?path=/", nil, 200), &listing)
	if len(listing.Entries) != 2 {
		t.Fatalf("listing %+v", listing)
	}
	// Dot-dot stops at the link's own folder.
	json.Unmarshal(v.call("GET", base+"/list?path=/../", nil, 200), &listing)
	if len(listing.Entries) != 2 {
		t.Fatalf("listing above the link %+v", listing)
	}
	status, _ := v.send("GET", base+"/download?path=/../top.txt", nil, nil)
	if status == 200 {
		t.Fatal("escaped the link's folder")
	}
	req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+base+"/download?path=/page.html", nil)
	r, err := v.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || string(body) != "<script>alert(1)</script>" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") || r.Header.Get("X-Content-Type-Options") != "nosniff" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("download %d %v", r.StatusCode, r.Header)
	}
	v.raw("GET", base+"/zip?path=/", nil, 200)
	// Three downloads were allowed: the third went to the zip; the next is refused.
	v.raw("GET", base+"/download?path=/plan.txt", nil, 200)
	v.raw("GET", base+"/download?path=/plan.txt", nil, 410)
	v.call("POST", base+"/uploads", map[string]any{"path": "/x.txt", "size": 1}, 403)
	// Unsafe methods need the request header, as on the File Share page.
	if status, _ := v.send("POST", base+"/unlock", strings.NewReader(`{"password":"x"}`), nil); status != 403 {
		t.Fatalf("unlock without the header: %d", status)
	}
	v.call("GET", "/s/wms_nope/info", nil, 404)
	v.call("GET", "/s/"+strings.ToUpper(folder.Token)+"/info", nil, 404)

	// One file, with a password.
	var file created
	json.Unmarshal(f.call("POST", links, map[string]any{"kind": "files", "path": "/top.txt", "expiresAt": week, "password": "correct horse"}, 201), &file)
	fb := "/s/" + file.Token
	json.Unmarshal(v.call("GET", fb+"/info", nil, 200), &info)
	if info.Unlocked || info.Message != "" || info.Target != "file" {
		t.Fatalf("locked info %+v", info)
	}
	v.call("GET", fb+"/download", nil, 401)
	v.call("POST", fb+"/unlock", map[string]string{"password": "wrong one"}, 403)
	v.call("POST", fb+"/unlock", map[string]string{"password": "correct horse"}, 200)
	if b := v.raw("GET", fb+"/download", nil, 200); string(b) != "top" {
		t.Fatalf("file %q", b)
	}
	v.call("GET", fb+"/list?path=/", nil, 403)
	// The cookie is for that link only.
	other := f.visitor()
	other.c.Jar.SetCookies(req.URL, v.c.Jar.Cookies(req.URL))
	var guarded created
	json.Unmarshal(f.call("POST", links, map[string]any{"kind": "files", "path": "/docs", "expiresAt": week, "password": "another one"}, 201), &guarded)
	other.call("GET", "/s/"+guarded.Token+"/list?path=/", nil, 401)
	// Ten wrong passwords lock it for 15 minutes, even for the right one.
	for i := 0; i < 9; i++ {
		other.call("POST", "/s/"+guarded.Token+"/unlock", map[string]string{"password": "guess " + strconv.Itoa(i)}, 403)
	}
	other.call("POST", "/s/"+guarded.Token+"/unlock", map[string]string{"password": "guess 9"}, 423)
	other.call("POST", "/s/"+guarded.Token+"/unlock", map[string]string{"password": "another one"}, 423)
	json.Unmarshal(f.call("GET", links, nil, 200), &listed)
	for _, l := range listed {
		if l.ID == guarded.Link.ID && l.State != "locked" {
			t.Fatalf("state %s", l.State)
		}
	}

	// A drop box: uploads, a name clash, never a listing or download.
	var drop created
	json.Unmarshal(f.call("POST", links, map[string]any{"kind": "dropbox", "path": "/drop", "expiresAt": week, "maxUploadBytes": 1000}, 201), &drop)
	db := "/s/" + drop.Token
	upload := func(name string, content []byte) string {
		t.Helper()
		var up struct{ ID, Path string }
		json.Unmarshal(v.call("POST", db+"/uploads", map[string]any{"path": name, "size": len(content)}, 200), &up)
		v.raw("PATCH", fmt.Sprintf("%s/uploads/%s?offset=0", db, up.ID), bytes.NewReader(content), 200)
		var e struct{ Name string }
		json.Unmarshal(v.call("POST", db+"/uploads/"+up.ID+"/commit", map[string]string{"sha256": sha(content), "name": "Dana"}, 200), &e)
		return e.Name
	}
	if n := upload("/report.pdf", []byte("first")); n != "report.pdf" {
		t.Fatalf("name %q", n)
	}
	if n := upload("/report.pdf", []byte("second")); n != "report (2).pdf" {
		t.Fatalf("clash %q", n)
	}
	if n := upload("/../escape.txt", []byte("x")); n == "" {
		t.Log("traversal refused")
	}
	if _, err := os.Stat(filepath.Join(f.root, "srv", "escape.txt")); err == nil {
		t.Fatal("a drop box wrote outside its folder")
	}
	if b, _ := os.ReadFile(filepath.Join(data, "drop", "report.pdf")); string(b) != "first" {
		t.Fatalf("first upload %q", b)
	}
	v.call("POST", db+"/uploads", map[string]any{"path": "/big.bin", "size": 5000}, 413)
	v.call("GET", db+"/list?path=/", nil, 403)
	v.call("GET", db+"/download?path=/report.pdf", nil, 403)
	var who string
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT who FROM file_transfers WHERE link_id=$1 AND action='upload' ORDER BY at DESC LIMIT 1`, drop.Link.ID).Scan(&who)
	if !strings.Contains(who, "Dana") {
		t.Fatalf("who %q", who)
	}

	// Revoke.
	f.call("POST", links+"/"+folder.Link.ID+"/revoke", nil, 200)
	f.call("POST", links+"/"+folder.Link.ID+"/revoke", nil, 404)
	v.call("GET", base+"/info", nil, 404)

	// A Manage grant makes its own links on the File Share page; when the
	// grant goes, the link stops.
	carolID, carol := f.person("carol", "viewer")
	var grant struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares/"+share.ID+"/grants", map[string]any{"principal": "user", "userId": carolID, "level": "manage"}, 201), &grant)
	var mine created
	json.Unmarshal(carol.call("POST", "/files-api/shares/outbox/links", map[string]any{"kind": "files", "path": "/docs", "expiresAt": week}, 201), &mine)
	var own []struct{ ID string }
	json.Unmarshal(carol.call("GET", "/files-api/shares/outbox/links", nil, 200), &own)
	if len(own) != 1 || own[0].ID != mine.Link.ID {
		t.Fatalf("own links %+v", own)
	}
	v.call("GET", "/s/"+mine.Token+"/list?path=/", nil, 200)
	f.call("DELETE", "/api/file-shares/"+share.ID+"/grants/"+grant.ID, nil, 200)
	v.call("GET", "/s/"+mine.Token+"/list?path=/", nil, 410)
	carol.call("GET", "/files-api/shares/outbox/links", nil, 404)
	// A Read grant cannot make a drop box; a grant limited to addresses
	// makes no links.
	json.Unmarshal(f.call("POST", "/api/file-shares/"+share.ID+"/grants", map[string]any{"principal": "user", "userId": carolID, "level": "manage", "allowCidrs": []string{"10.0.0.0/8"}}, 201), &grant)
	carol.call("POST", "/files-api/shares/outbox/links", map[string]any{"kind": "files", "path": "/", "expiresAt": week}, 404)

	// Archiving the share revokes its links.
	f.call("POST", "/api/file-shares/"+share.ID+"/archive", nil, 200)
	v.call("GET", db+"/info", nil, 404)

	for _, action := range []string{"fileshare.link.create", "fileshare.link.revoke", "fileshare.link.unlock-failed", "fileshare.link.locked"} {
		var n int
		f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n)
		if n == 0 {
			t.Errorf("no %s audit", action)
		}
	}
}

func (p *shareClient) head(path string) *http.Response {
	p.f.t.Helper()
	req, _ := http.NewRequestWithContext(p.f.ctx, "HEAD", p.f.srv.URL+path, nil)
	res, err := p.c.Do(req)
	if err != nil {
		p.f.t.Fatal(err)
	}
	res.Body.Close()
	return res
}

// TestWebDAV covers F5's WebDAV server with a real WebDAV client library
// (studio-b12/gowebdav) and raw requests: off until turned on, Basic
// sign-in with a file access password (never the web password), the share
// tree, read and write by level, traversal, moving between shares
// refused, Depth: infinity refused, cookies ignored, and anonymous
// read-only access over WebDAV and SFTP with its settings.
func TestWebDAV(t *testing.T) {
	f := newFileChannelFixture(t)
	data := filepath.Join(f.root, "srv", "team")
	os.MkdirAll(filepath.Join(data, "notes"), 0o755)
	os.WriteFile(filepath.Join(data, "notes", "a.txt"), []byte("alpha"), 0o644)
	pub := filepath.Join(f.root, "srv", "public")
	os.MkdirAll(pub, 0o755)
	os.WriteFile(filepath.Join(pub, "readme.txt"), []byte("hello world"), 0o644)
	var team, public struct {
		ID      string
		Version int
	}
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Team", "slug": "team", "source": "folder", "environmentId": f.server, "path": "/srv/team", "protocols": []string{"web", "webdav"}}, 201), &team)
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Public", "slug": "public", "source": "folder", "environmentId": f.server, "path": "/srv/public", "protocols": []string{"web", "webdav", "sftp"}}, 201), &public)
	daveID, dave := f.person("dave", "viewer")
	f.call("POST", "/api/file-shares/"+team.ID+"/grants", map[string]any{"principal": "user", "userId": daveID, "level": "write"}, 201)
	f.call("POST", "/api/file-shares/"+public.ID+"/grants", map[string]any{"principal": "user", "userId": daveID, "level": "read"}, 201)
	var secret struct{ Password string }
	json.Unmarshal(dave.call("POST", "/api/me/file-access", map[string]any{"kind": "password", "generate": true}, 201), &secret)

	client := func(user, pass string) *gowebdav.Client {
		c := gowebdav.NewClient(f.srv.URL+"/dav/", user, pass)
		c.SetTransport(f.srv.Client().Transport)
		c.SetTimeout(20 * time.Second)
		return c
	}
	c := client("dave", secret.Password)
	if _, err := c.ReadDir("/"); err == nil {
		t.Fatal("WebDAV answered while off")
	}
	var protocols []struct {
		Protocol string
		Version  int
	}
	json.Unmarshal(f.call("GET", "/api/file-protocols", nil, 200), &protocols)
	for _, p := range protocols {
		if p.Protocol == "webdav" {
			f.call("PUT", "/api/file-protocols/webdav", map[string]any{"enabled": true, "listen": "", "version": p.Version}, 200)
		}
	}
	waitUntil(t, 10*time.Second, "WebDAV on", func() bool { _, err := c.ReadDir("/"); return err == nil })

	if _, err := client("dave", "dave-password").ReadDir("/"); err == nil {
		t.Fatal("a web password signed in to WebDAV")
	}
	root, err := c.ReadDir("/")
	if err != nil || len(root) != 2 || root[0].Name() != "public" || root[1].Name() != "team" {
		t.Fatalf("root %v %v", names(root), err)
	}
	if b, err := c.Read("/team/notes/a.txt"); err != nil || string(b) != "alpha" {
		t.Fatalf("read %q %v", b, err)
	}
	if err := c.Write("/team/notes/b.txt", []byte("bravo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(data, "notes", "b.txt")); string(b) != "bravo" {
		t.Fatalf("written %q", b)
	}
	if err := c.WriteStream("/team/notes/big.bin", bytes.NewReader(bytes.Repeat([]byte("x"), 3<<20)), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(data, "notes", "big.bin")); err != nil || fi.Size() != 3<<20 {
		t.Fatalf("big %v %v", fi, err)
	}
	if err := c.Mkdir("/team/new", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("/team/notes/b.txt", "/team/new/b.txt", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("/team/new/b.txt", "/public/b.txt", false); err == nil {
		t.Fatal("moved between shares")
	}
	if err := c.Write("/public/x.txt", []byte("no"), 0o644); err == nil {
		t.Fatal("wrote with Read")
	}
	if err := c.Remove("/public/readme.txt"); err == nil {
		t.Fatal("removed with Read")
	}
	if err := c.Write("/top.txt", []byte("no"), 0o644); err == nil {
		t.Fatal("wrote in /")
	}
	if _, err := c.Read("/team/../public/readme.txt"); err != nil {
		t.Logf("dot-dot path: %v", err)
	}
	if _, err := c.Read("/team/notes/../../../etc/passwd"); err == nil {
		t.Fatal("escaped the share")
	}
	if err := c.Remove("/team/new/b.txt"); err != nil {
		t.Fatal(err)
	}

	// Raw requests: Depth: infinity, cookies alone, no credentials.
	raw := func(method, path, user, pass string, header map[string]string) *http.Response {
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, nil)
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := f.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res
	}
	if res := raw("PROPFIND", "/dav/team/", "dave", secret.Password, map[string]string{"Depth": "infinity"}); res.StatusCode != 403 {
		t.Fatalf("depth infinity %d", res.StatusCode)
	}
	if res := raw("COPY", "/dav/team/notes/", "dave", secret.Password, map[string]string{"Destination": f.srv.URL + "/dav/team/copy/"}); res.StatusCode != 403 {
		t.Fatalf("folder copy %d", res.StatusCode)
	}
	cookies := dave.c.Jar.Cookies(mustURL(t, f.srv.URL))
	header := map[string]string{"Depth": "1"}
	var parts []string
	for _, ck := range cookies {
		parts = append(parts, ck.Name+"="+ck.Value)
	}
	header["Cookie"] = strings.Join(parts, "; ")
	if res := raw("PROPFIND", "/dav/", "", "", header); res.StatusCode != 401 || !strings.Contains(res.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("cookies reached WebDAV: %d", res.StatusCode)
	}
	if res := raw("GET", "/dav/team/notes/a.txt", "dave", secret.Password, nil); res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers %v", res.Header)
	}

	// Anonymous: off until a share allows it; read-only; then caps.
	if _, err := client("anonymous", "").ReadDir("/"); err == nil {
		t.Fatal("anonymous signed in with no anonymous share")
	}
	var full struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/file-shares/"+public.ID, nil, 200), &full)
	f.call("PUT", "/api/file-shares/"+public.ID, map[string]any{"name": "Public", "slug": "public", "protocols": []string{"web", "webdav", "sftp"}, "version": full.Version,
		"anonymous": map[string]any{"protocols": []string{"webdav"}, "upload": true}}, 400)
	_, viewerClient := f.person("manager-less", "viewer")
	viewerClient.call("PUT", "/api/file-shares/"+public.ID, map[string]any{"name": "Public", "slug": "public", "version": full.Version, "anonymous": map[string]any{"protocols": []string{"webdav"}}}, 403)
	f.call("PUT", "/api/file-shares/"+public.ID, map[string]any{"name": "Public", "slug": "public", "protocols": []string{"web", "webdav", "sftp"}, "version": full.Version,
		"anonymous": map[string]any{"protocols": []string{"webdav", "sftp"}}}, 200)
	anon := client("anonymous", "anything")
	list, err := anon.ReadDir("/")
	if err != nil || len(list) != 1 || list[0].Name() != "public" {
		t.Fatalf("anonymous root %v %v", names(list), err)
	}
	if b, err := anon.Read("/public/readme.txt"); err != nil || string(b) != "hello world" {
		t.Fatalf("anonymous read %q %v", b, err)
	}
	if err := anon.Write("/public/up.txt", []byte("x"), 0o644); err == nil {
		t.Fatal("anonymous wrote")
	}
	if _, err := anon.Read("/team/notes/a.txt"); err == nil {
		t.Fatal("anonymous read a share that does not allow it")
	}

	// Settings: administrators only; a slow cap shows in a download.
	var settings struct{ AnonConnMbps, AnonShareMbps, AnonSessions int }
	json.Unmarshal(f.call("GET", "/api/file-sharing/settings", nil, 200), &settings)
	if settings.AnonConnMbps != 10 || settings.AnonShareMbps != 50 || settings.AnonSessions != 32 {
		t.Fatalf("defaults %+v", settings)
	}
	dave.call("GET", "/api/file-sharing/settings", nil, 403)
	f.call("PUT", "/api/file-sharing/settings", map[string]any{"anonConnMbps": -1, "anonShareMbps": 0, "anonSessions": 1}, 400)
	f.call("PUT", "/api/file-sharing/settings", map[string]any{"anonConnMbps": 1, "anonShareMbps": 0, "anonSessions": 32}, 200)
	os.WriteFile(filepath.Join(pub, "half.bin"), bytes.Repeat([]byte("y"), 300<<10), 0o644)
	slow := client("anonymous", "other") // a new session picks up the cap
	start := time.Now()
	if b, err := slow.Read("/public/half.bin"); err != nil || len(b) != 300<<10 {
		t.Fatalf("slow read %d %v", len(b), err)
	}
	// 1 Mbit/s is 125 KB/s: 300 KiB after the first burst takes over a second.
	if d := time.Since(start); d < time.Second {
		t.Fatalf("1 Mbit/s cap not applied: %v", d)
	}
	f.call("PUT", "/api/file-sharing/settings", map[string]any{"anonConnMbps": 0, "anonShareMbps": 0, "anonSessions": 32}, 200)

	// Anonymous SFTP: username anonymous, any password; read-only.
	port := sftpPort(t)
	addr := "127.0.0.1:" + strconv.Itoa(port)
	for _, p := range protocols {
		if p.Protocol == "sftp" {
			f.call("PUT", "/api/file-protocols/sftp", map[string]any{"enabled": true, "listen": addr, "version": p.Version}, 200)
		}
	}
	listenCtx, stop := context.WithCancel(f.ctx)
	defer stop()
	go f.app.FileShare.RunListeners(listenCtx)
	waitUntil(t, 10*time.Second, "SFTP listening", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	cfg := &ssh.ClientConfig{User: "anonymous", Auth: []ssh.AuthMethod{ssh.Password("guest@example.com")}, Timeout: 10 * time.Second, HostKeyCallback: ssh.InsecureIgnoreHostKey()}
	sc, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	sf, err := sftp.NewClient(sc)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := sf.ReadDir("/"); err != nil || len(list) != 1 || list[0].Name() != "public" {
		t.Fatalf("anonymous sftp root %v %v", list, err)
	}
	if b := readAll(t, sf, "/public/readme.txt"); string(b) != "hello world" {
		t.Fatalf("anonymous sftp read %q", b)
	}
	if w, err := sf.Create("/public/up.txt"); err == nil {
		_, err = w.Write([]byte("x"))
		if err == nil && w.Close() == nil {
			t.Fatal("anonymous sftp wrote")
		}
	}
	// No password at all works too.
	cfg.Auth = nil
	if c2, err := ssh.Dial("tcp", addr, cfg); err != nil {
		t.Fatalf("anonymous without a password: %v", err)
	} else {
		c2.Close()
	}
	// The anonymous cap.
	f.call("PUT", "/api/file-sharing/settings", map[string]any{"anonConnMbps": 0, "anonShareMbps": 0, "anonSessions": 1}, 200)
	if c3, err := ssh.Dial("tcp", addr, cfg); err == nil {
		if s3, err := sftp.NewClient(c3); err == nil {
			s3.Close()
			t.Fatal("an anonymous session over the cap")
		}
		c3.Close()
	}
	f.call("PUT", "/api/file-sharing/settings", map[string]any{"anonConnMbps": 0, "anonShareMbps": 0, "anonSessions": 32}, 200)

	var transfers int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM file_transfers WHERE protocol='webdav' AND action='upload' AND outcome='success'`).Scan(&transfers)
	if transfers < 2 {
		t.Fatalf("webdav uploads in Activity: %d", transfers)
	}
	var anonymousRead int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM file_transfers WHERE who='anonymous' AND action='download'`).Scan(&anonymousRead)
	if anonymousRead == 0 {
		t.Fatal("anonymous downloads are not in Activity")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
