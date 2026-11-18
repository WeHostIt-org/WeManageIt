package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shareClient is a second person on the fixture's Core.
type shareClient struct {
	f *fileChannelFixture
	c *http.Client
}

func (f *fileChannelFixture) person(username, role string) (string, *shareClient) {
	f.t.Helper()
	var created struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/users", map[string]string{"username": username, "password": username + "-password", "role": role}, 201), &created)
	jar, _ := cookiejar.New(nil)
	c := *f.srv.Client()
	c.Jar = jar
	p := &shareClient{f: f, c: &c}
	p.call("POST", "/api/auth/login", map[string]string{"username": username, "password": username + "-password"}, 200)
	return created.ID, p
}

func (p *shareClient) send(method, path string, body io.Reader, header map[string]string) (int, []byte) {
	p.f.t.Helper()
	req, _ := http.NewRequestWithContext(p.f.ctx, method, p.f.srv.URL+path, body)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := p.c.Do(req)
	if err != nil {
		p.f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

func (p *shareClient) raw(method, path string, body io.Reader, want int) []byte {
	p.f.t.Helper()
	status, data := p.send(method, path, body, map[string]string{"X-WMI-Request": "1", "Content-Type": "application/octet-stream"})
	if status != want {
		if len(data) > 300 {
			data = data[:300]
		}
		p.f.t.Fatalf("%s %s: %d %s", method, path, status, data)
	}
	return data
}

func (p *shareClient) call(method, path string, body any, want int) []byte {
	p.f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	return p.raw(method, path, reader, want)
}

// TestFileShares covers F2 end to end against a real agent: creating
// shares (system and missing folders refused), grants and their levels,
// the File Share page's API (list, download with ranges, resumable
// uploads, changes), hidden files, traversal, part files and links out of
// the share, quota, archive and restore, revoking, management checks for
// people without the right, CSRF on the page's API, and Activity and audit.
func TestFileShares(t *testing.T) {
	f := newFileChannelFixture(t)
	data := filepath.Join(f.root, "srv", "data")
	os.MkdirAll(filepath.Join(data, "docs"), 0o755)
	os.WriteFile(filepath.Join(data, "docs", "a.txt"), []byte("hello share"), 0o644)
	os.WriteFile(filepath.Join(data, ".secret"), []byte("hidden"), 0o644)
	os.WriteFile(filepath.Join(data, ".wmi-part-0123456789abcdef"), []byte("part"), 0o644)
	os.WriteFile(filepath.Join(f.root, "srv", "outside.txt"), []byte("outside"), 0o644)

	shareInput := func(slug, path string) map[string]any {
		return map[string]any{"name": "Share " + slug, "slug": slug, "source": "folder", "environmentId": f.server, "path": path, "protocols": []string{"web"}}
	}
	os.MkdirAll(filepath.Join(f.root, "etc"), 0o755)
	f.call("POST", "/api/file-shares", shareInput("etc", "/etc"), 400)
	f.call("POST", "/api/file-shares", shareInput("root", "/"), 400)
	f.call("POST", "/api/file-shares", shareInput("missing", "/srv/missing"), 400)
	f.call("POST", "/api/file-shares", shareInput("Bad Slug", "/srv/data"), 400)
	var share struct {
		ID       string
		Slug     string
		Writable bool
		Version  int
	}
	json.Unmarshal(f.call("POST", "/api/file-shares", shareInput("team-data", "/srv/data"), 201), &share)
	if !share.Writable || share.Slug != "team-data" {
		t.Fatalf("share %+v", share)
	}
	f.call("POST", "/api/file-shares", shareInput("team-data", "/srv/data"), 409)
	base := "/api/file-shares/" + share.ID

	readerID, reader := f.person("share-reader", "viewer")
	_, other := f.person("share-other", "viewer")

	// Without a grant: nothing listed, the share is unknown, management refused.
	var me struct {
		Shares []struct {
			Slug, Level string
		}
	}
	json.Unmarshal(reader.call("GET", "/files-api/me", nil, 200), &me)
	if len(me.Shares) != 0 {
		t.Fatalf("shares before grant %+v", me.Shares)
	}
	reader.call("GET", "/files-api/shares/team-data/list", nil, 404)
	reader.call("GET", "/files-api/shares/team-data/download?path=/docs/a.txt", nil, 404)
	reader.call("GET", base, nil, 403)
	reader.call("GET", base+"/grants", nil, 403)
	reader.call("POST", "/api/file-shares", shareInput("mine", "/srv"), 403)
	reader.call("POST", base+"/grants", map[string]any{"principal": "user", "userId": readerID, "level": "manage"}, 403)
	reader.call("GET", "/api/file-sharing/summary", nil, 403)
	var listed []struct{ ID string }
	json.Unmarshal(reader.call("GET", "/api/file-shares", nil, 200), &listed)
	if len(listed) != 0 {
		t.Fatalf("listed %+v", listed)
	}

	// A Read grant.
	f.call("POST", base+"/grants", map[string]any{"principal": "user", "userId": readerID, "level": "owner"}, 400)
	f.call("POST", base+"/grants", map[string]any{"principal": "user", "userId": readerID, "level": "read", "allowCidrs": []string{"not-an-address"}}, 400)
	var grant struct{ ID string }
	json.Unmarshal(f.call("POST", base+"/grants", map[string]any{"principal": "user", "userId": readerID, "level": "read"}, 201), &grant)
	f.call("POST", base+"/grants", map[string]any{"principal": "user", "userId": readerID, "level": "read"}, 409)
	json.Unmarshal(reader.call("GET", "/files-api/me", nil, 200), &me)
	if len(me.Shares) != 1 || me.Shares[0].Slug != "team-data" || me.Shares[0].Level != "read" {
		t.Fatalf("shares %+v", me.Shares)
	}
	other.call("GET", "/files-api/shares/team-data/list", nil, 404)

	var listing struct {
		Path    string
		Entries []struct{ Name, Type string }
	}
	names := func(path string) string {
		t.Helper()
		json.Unmarshal(reader.call("GET", "/files-api/shares/team-data/list?path="+path, nil, 200), &listing)
		var out []string
		for _, e := range listing.Entries {
			out = append(out, e.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names("/"); got != "docs" {
		t.Fatalf("root lists %q (hidden and part files must not show)", got)
	}
	if got := names("/docs"); got != "a.txt" {
		t.Fatalf("docs lists %q", got)
	}
	if got := string(reader.call("GET", "/files-api/shares/team-data/download?path=/docs/a.txt", nil, 200)); got != "hello share" {
		t.Fatalf("download %q", got)
	}
	status, body := reader.send("GET", "/files-api/shares/team-data/download?path=/docs/a.txt", nil, map[string]string{"Range": "bytes=0-4"})
	if status != 206 || string(body) != "hello" {
		t.Fatalf("range %d %q", status, body)
	}
	for _, p := range []string{"/.secret", "/../outside.txt", "/docs/../../outside.txt", "/..%2foutside.txt", "/.wmi-part-0123456789abcdef", "/docs/%00a.txt"} {
		status, body := reader.send("GET", "/files-api/shares/team-data/download?path="+p, nil, nil)
		if status == 200 || strings.Contains(string(body), "outside") || strings.Contains(string(body), "hidden") {
			t.Fatalf("download %s: %d %q", p, status, body)
		}
	}
	// Read cannot change anything.
	reader.call("POST", "/files-api/shares/team-data/uploads", map[string]any{"path": "/docs/new.bin", "size": 3}, 403)
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "mkdir", "path": "/docs/sub"}, 403)
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "delete", "path": "/docs/a.txt"}, 403)

	// A link inside the share that leads out of it is never followed.
	if err := os.Symlink(filepath.Join(f.root, "srv"), filepath.Join(data, "escape")); err == nil {
		for _, p := range []string{"/escape/outside.txt", "/escape"} {
			status, body := reader.send("GET", "/files-api/shares/team-data/download?path="+p, nil, nil)
			if status == 200 || strings.Contains(string(body), "outside") {
				t.Fatalf("download through link %s: %d %q", p, status, body)
			}
			status, body = reader.send("GET", "/files-api/shares/team-data/list?path="+p, nil, nil)
			if status == 200 || strings.Contains(string(body), "outside") {
				t.Fatalf("list through link %s: %d %q", p, status, body)
			}
		}
	} else {
		t.Logf("symbolic links unavailable: %v", err)
	}

	// Read And Write: resumable upload, then changes.
	f.call("PUT", base+"/grants/"+grant.ID, map[string]any{"level": "write"}, 200)
	content := bytes.Repeat([]byte("0123456789"), 1000)
	var up struct {
		ID       string
		Received int64
	}
	start := map[string]any{"path": "/docs/new.bin", "size": len(content)}
	json.Unmarshal(reader.call("POST", "/files-api/shares/team-data/uploads", start, 200), &up)
	reader.raw("PATCH", fmt.Sprintf("/files-api/uploads/%s?offset=0", up.ID), bytes.NewReader(content[:4000]), 200)
	reader.raw("PATCH", fmt.Sprintf("/files-api/uploads/%s?offset=0", up.ID), bytes.NewReader(content[:4000]), 409)
	other.raw("PATCH", fmt.Sprintf("/files-api/uploads/%s?offset=4000", up.ID), bytes.NewReader(content[4000:]), 404)
	reader.raw("PATCH", fmt.Sprintf("/files-api/uploads/%s?offset=4000", up.ID), bytes.NewReader(content[4000:]), 200)
	reader.call("POST", "/files-api/uploads/"+up.ID+"/commit", map[string]string{"sha256": sha(content)}, 200)
	if got, err := os.ReadFile(filepath.Join(data, "docs", "new.bin")); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("uploaded file differs: %v", err)
	}
	reader.call("POST", "/files-api/shares/team-data/uploads", start, 409)
	// A name with .. stays inside the share.
	json.Unmarshal(reader.call("POST", "/files-api/shares/team-data/uploads", map[string]any{"path": "/../escaped.bin", "size": 2}, 200), &up)
	reader.raw("PATCH", fmt.Sprintf("/files-api/uploads/%s?offset=0", up.ID), strings.NewReader("hi"), 200)
	reader.call("POST", "/files-api/uploads/"+up.ID+"/commit", map[string]string{}, 200)
	if _, err := os.Stat(filepath.Join(f.root, "srv", "escaped.bin")); err == nil {
		t.Fatal("upload left the share")
	}
	if _, err := os.Stat(filepath.Join(data, "escaped.bin")); err != nil {
		t.Fatalf("upload not in share: %v", err)
	}
	reader.call("POST", "/files-api/shares/team-data/uploads", map[string]any{"path": "/.hidden.bin", "size": 2}, 404)
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "mkdir", "path": "/docs/sub"}, 200)
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "rename", "path": "/docs/new.bin", "target": "/docs/sub/moved.bin"}, 200)
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "rename", "path": "/docs/a.txt", "target": "/../a.txt"}, 200)
	if _, err := os.Stat(filepath.Join(data, "a.txt")); err != nil {
		t.Fatalf("rename target not inside the share: %v", err)
	}
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "delete", "path": "/"}, 400)
	reader.call("POST", "/files-api/shares/team-data/change", map[string]any{"action": "delete", "path": "/escaped.bin"}, 200)
	if _, err := os.Stat(filepath.Join(data, "docs", "sub", "moved.bin")); err != nil {
		t.Fatalf("moved file: %v", err)
	}
	// The page's API refuses requests without the protection header.
	status, _ = reader.send("POST", "/files-api/shares/team-data/change", strings.NewReader(`{"action":"mkdir","path":"/csrf"}`), map[string]string{"Content-Type": "application/json"})
	if status != 403 {
		t.Fatalf("change without header: %d", status)
	}
	status, _ = reader.send("POST", "/files-api/shares/team-data/change", strings.NewReader(`{"action":"mkdir","path":"/csrf"}`), map[string]string{"Content-Type": "application/json", "X-WMI-Request": "1", "Origin": "https://evil.example"})
	if status != 403 {
		t.Fatalf("cross-origin change: %d", status)
	}
	// Signed out: nothing.
	anonymous := &shareClient{f: f, c: f.srv.Client()}
	anonymous.call("GET", "/files-api/me", nil, 401)
	anonymous.call("GET", "/files-api/shares/team-data/list", nil, 401)

	// Quota.
	var current struct{ Version int }
	json.Unmarshal(f.call("GET", base, nil, 200), &current)
	f.call("PUT", base, map[string]any{"name": "Team Data", "description": "", "quotaBytes": 50, "protocols": []string{"web"}, "version": current.Version}, 200)
	reader.call("POST", "/files-api/shares/team-data/uploads", map[string]any{"path": "/big.bin", "size": 1000}, 507)
	f.call("PUT", base, map[string]any{"name": "Team Data", "quotaBytes": nil, "protocols": []string{"web"}, "version": current.Version}, 409)

	// Archive stops access; restore brings it back with the grant.
	f.call("POST", base+"/archive", nil, 200)
	reader.call("GET", "/files-api/shares/team-data/list", nil, 404)
	f.call("POST", base+"/restore", nil, 200)
	reader.call("GET", "/files-api/shares/team-data/list", nil, 200)

	// Activity and audit.
	var activity struct {
		Items []struct{ Action, Outcome, Who, Path string }
	}
	json.Unmarshal(f.call("GET", base+"/activity", nil, 200), &activity)
	seen := map[string]bool{}
	for _, it := range activity.Items {
		seen[it.Action+":"+strings.SplitN(it.Outcome, ":", 2)[0]] = true
	}
	for _, want := range []string{"download:success", "upload:success", "mkdir:success", "rename:success", "delete:success", "upload:refused"} {
		if !seen[want] {
			t.Errorf("activity lacks %s: %+v", want, activity.Items)
		}
	}
	reader.call("GET", base+"/activity", nil, 403)
	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.share.create','fileshare.grant.create','fileshare.grant.update','fileshare.share.archive','fileshare.share.restore','fileshare.share.update')`).Scan(&n)
	if n < 6 {
		t.Errorf("audit entries %d", n)
	}
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.upload','fileshare.download')`).Scan(&n)
	if n < 2 {
		t.Errorf("transfer audit entries %d", n)
	}

	// Revoking applies at once.
	f.call("DELETE", base+"/grants/"+grant.ID, nil, 200)
	reader.call("GET", "/files-api/shares/team-data/list", nil, 404)
	var summary struct{ Shares, People int }
	json.Unmarshal(f.call("GET", "/api/file-sharing/summary", nil, 200), &summary)
	if summary.Shares != 1 || summary.People != 0 {
		t.Errorf("summary %+v", summary)
	}

	// An active share keeps its server; an archived one lets it go and
	// cannot be restored without it.
	if !strings.Contains(string(f.call("DELETE", "/api/environments/"+f.server, nil, 409)), "file shares") {
		t.Error("removing a server with an active share does not say why")
	}
	f.call("POST", base+"/archive", nil, 200)
	f.call("DELETE", "/api/environments/"+f.server, nil, 200)
	f.call("POST", base+"/restore", nil, 409)
}
