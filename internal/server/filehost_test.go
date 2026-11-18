package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/fileshare"
)

type fakeTXT struct{ values []string }

func (f *fakeTXT) LookupTXT(context.Context, string) ([]string, error) { return f.values, nil }

// TestFileHostname covers F9: setting the File Share hostname (checks,
// step-up, a new token), the well-known proof, verification by TXT record
// and routing (refused while the record is wrong), and FileHosts: on the
// verified name only the File Share page, its API, sign-in, links and
// WebDAV answer; the main app and its API are not found; other names are
// unchanged; removing the name restores them.
func TestFileHostname(t *testing.T) {
	f := newFileChannelFixture(t)
	txt := &fakeTXT{}
	oldResolver, oldDial := fileshare.HostResolver, fileshare.HostProofDial
	t.Cleanup(func() { fileshare.HostResolver, fileshare.HostProofDial = oldResolver, oldDial })
	fileshare.HostResolver = txt
	addr := f.srv.Listener.Addr().String()
	fileshare.HostProofDial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	pushed := []string{}
	f.app.FileShare.SetHostname = func(h string) { pushed = append(pushed, h) }

	for _, bad := range []string{"1.2.3.4", "*.example.test", "https://files.example.test/", "nodot"} {
		f.call("PUT", "/api/file-page", map[string]any{"title": "File Share", "hostname": bad}, 400)
	}
	_, viewer := f.person("pageviewer", "viewer")
	viewer.call("PUT", "/api/file-page", map[string]any{"title": "File Share", "hostname": "files.example.test"}, 403)
	type page struct {
		Hostname, State, Token, Record string
		Check                          *struct {
			TXT, Routing bool
			Error        string
		}
	}
	var p page
	json.Unmarshal(f.call("PUT", "/api/file-page", map[string]any{"title": "Contoso Files", "hostname": "Files.Example.Test."}, 200), &p)
	if p.Hostname != "files.example.test" || p.State != "pending" || !strings.HasPrefix(p.Token, "wmi-files-") || p.Record != "_wemanageit-files.files.example.test" {
		t.Fatalf("page %+v", p)
	}
	host := func(method, path, name string, body io.Reader) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, body)
		req.Host = name
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		c := f.srv.Client()
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	// The proof answers while pending; nothing else does.
	if res, body := host("GET", "/.well-known/wemanageit-files/"+p.Token, "files.example.test", nil); res.StatusCode != 200 || body != p.Token {
		t.Fatalf("proof %d %q", res.StatusCode, body)
	}
	if res, _ := host("GET", "/.well-known/wemanageit-files/wrong", "files.example.test", nil); res.StatusCode != 404 {
		t.Fatalf("wrong token %d", res.StatusCode)
	}
	if res, _ := host("GET", "/files-api/me", "files.example.test", nil); res.StatusCode != 404 {
		t.Fatalf("pending served %d", res.StatusCode)
	}
	// A wrong record fails.
	txt.values = []string{"someone-else"}
	json.Unmarshal(f.call("POST", "/api/file-page/domain/verify", nil, 200), &p)
	if p.State != "failed" || p.Check == nil || p.Check.TXT || !p.Check.Routing {
		t.Fatalf("wrong record %+v %+v", p, p.Check)
	}
	txt.values = []string{p.Token}
	json.Unmarshal(f.call("POST", "/api/file-page/domain/verify", nil, 200), &p)
	if p.State != "verified" || !p.Check.TXT || !p.Check.Routing {
		t.Fatalf("verify %+v %+v", p, p.Check)
	}
	if len(pushed) == 0 || pushed[len(pushed)-1] != "files.example.test" {
		t.Fatalf("certificate names %v", pushed)
	}

	// On the name: the File Share page's paths only.
	if res, _ := host("GET", "/", "files.example.test", nil); res.StatusCode != 302 || res.Header.Get("Location") != "/files/" {
		t.Fatalf("root %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	for _, path := range []string{"/api/me", "/api/users", "/api/file-shares", "/api/agents/enroll", "/scim/v2/Users", "/settings", "/api/auth/login"} {
		if res, _ := host("GET", path, "files.example.test", nil); res.StatusCode != 404 {
			t.Errorf("%s answered %d on the File Share name", path, res.StatusCode)
		}
	}
	if res, _ := host("GET", "/files-api/me", "files.example.test", nil); res.StatusCode == 404 {
		t.Fatal("the File Share API is not served on the name")
	}
	if res, _ := host("POST", "/api/auth/login", "files.example.test", strings.NewReader(`{"username":"x","password":"y"}`)); res.StatusCode == 404 {
		t.Fatal("sign-in is not served on the name")
	}
	if res, _ := host("PROPFIND", "/dav/", "files.example.test", nil); res.StatusCode != 404 && res.StatusCode != 401 {
		t.Fatalf("dav %d", res.StatusCode)
	}
	// Other names are unchanged.
	if res, _ := host("GET", "/api/me", "core.example.test", nil); res.StatusCode == 404 {
		t.Fatal("the main API is gone from other names")
	}
	// Removing the name.
	p = page{}
	json.Unmarshal(f.call("PUT", "/api/file-page", map[string]any{"title": "Contoso Files", "hostname": ""}, 200), &p)
	if p.State != "none" || p.Token != "" {
		t.Fatalf("removed %+v", p)
	}
	if res, _ := host("GET", "/.well-known/wemanageit-files/x", "files.example.test", nil); res.StatusCode == 200 {
		t.Fatal("the proof still answers")
	}
	if pushed[len(pushed)-1] != "" {
		t.Fatalf("certificate names after removal %v", pushed)
	}
	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.hostname.update','fileshare.hostname.verify')`).Scan(&n)
	if n < 4 {
		t.Fatalf("audits %d", n)
	}
}
