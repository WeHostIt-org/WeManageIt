package server

import (
	"context"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeMailcow answers mailcow's API (/api/v1) for wehostit.org and
// gfgevents.org, checking the API key. readonly is a read-only key.
type fakeMailcow struct {
	mu        sync.Mutex
	srv       *httptest.Server
	mailboxes map[string]map[string]any
	calls     []string
}

func newFakeMailcow(t *testing.T, key string) *fakeMailcow {
	t.Helper()
	f := &fakeMailcow{mailboxes: map[string]map[string]any{}}
	for _, u := range []string{"kyle@wehostit.org", "corey@wehostit.org", "kyle@gfgevents.org", "licensing@gfgevents.org"} {
		f.mailboxes[u] = map[string]any{"username": u, "domain": strings.Split(u, "@")[1], "quota": 3221225472, "quota_used": 0, "percent_in_use": 0, "sender_acl": []any{}}
	}
	f.mailboxes["kyle@wehostit.org"]["sender_acl"] = []any{"@manual.example"}
	f.mailboxes["corey@wehostit.org"]["percent_in_use"] = "95"
	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	ok := []map[string]any{{"type": "success", "msg": "Task completed"}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		p := strings.TrimPrefix(r.URL.Path, "/api/v1/")
		f.calls = append(f.calls, r.Method+" "+p)
		if k := r.Header.Get("X-API-Key"); k != key && k != "readonly" {
			reply(w, 401, map[string]string{"type": "error", "msg": "authentication failed"})
			return
		}
		if r.Method == "POST" && r.Header.Get("X-API-Key") == "readonly" {
			reply(w, 403, map[string]string{"type": "error", "msg": "API read/write access denied"})
			return
		}
		var body map[string]any
		var items []string
		if r.Method == "POST" {
			raw, _ := io.ReadAll(r.Body)
			if json.Unmarshal(raw, &body) != nil {
				json.Unmarshal(raw, &items)
			}
			for _, i := range asList(body["items"]) {
				items = append(items, i.(string))
			}
		}
		switch {
		case p == "get/status/version":
			reply(w, 200, map[string]string{"version": "2026-09"})
		case p == "get/status/containers":
			reply(w, 200, map[string]any{"postfix-mailcow": map[string]any{"state": "running"}, "dovecot-mailcow": map[string]any{"state": "running"}})
		case p == "get/status/vmail":
			reply(w, 200, map[string]any{"used": "1G"})
		case p == "get/domain/all":
			reply(w, 200, []map[string]any{{"domain_name": "wehostit.org", "relayhost": "1"}, {"domain_name": "gfgevents.org", "relayhost": "0"}})
		case p == "get/domain/gfgevents.org":
			reply(w, 200, map[string]any{"domain_name": "gfgevents.org", "relayhost": "0"})
		case strings.HasPrefix(p, "get/domain/"):
			reply(w, 200, map[string]any{})
		case p == "get/dkim/gfgevents.org":
			reply(w, 200, map[string]string{"dkim_selector": "dkim", "dkim_txt": "v=DKIM1;k=rsa;t=s;s=email;p=MIIBIjANBgkq"})
		case p == "get/alias/all", p == "get/mailq/all", p == "get/quarantine/all":
			reply(w, 200, map[string]any{})
		case p == "get/mailbox/all" || p == "get/mailbox/reduced":
			list := []map[string]any{}
			for _, u := range sortedKeys(f.mailboxes) {
				list = append(list, f.mailboxes[u])
			}
			reply(w, 200, list)
		case strings.HasPrefix(p, "get/mailbox/"):
			if b, ok := f.mailboxes[strings.TrimPrefix(p, "get/mailbox/")]; ok {
				reply(w, 200, b)
			} else {
				reply(w, 200, map[string]any{})
			}
		case strings.HasPrefix(p, "get/logs/postfix/"):
			reply(w, 200, []map[string]any{{"time": "1", "message": "relay=mail.smtp2go.com status=sent"}})
		case p == "add/mailbox":
			u := body["local_part"].(string) + "@" + body["domain"].(string)
			if _, exists := f.mailboxes[u]; exists {
				reply(w, 200, []map[string]any{{"type": "danger", "log": []any{"mailbox", "add"}, "msg": []any{"object_exists", u}}})
				return
			}
			f.mailboxes[u] = map[string]any{"username": u, "domain": body["domain"], "sender_acl": []any{}}
			reply(w, 200, ok)
		case p == "edit/mailbox":
			attr, _ := body["attr"].(map[string]any)
			for _, u := range items {
				b, exists := f.mailboxes[u]
				if !exists {
					reply(w, 200, []map[string]any{{"type": "danger", "msg": []any{"access_denied"}}})
					return
				}
				if acl, ok := attr["sender_acl"]; ok {
					b["sender_acl"] = acl
				}
				if q, ok := attr["quota"]; ok {
					b["quota"] = q
				}
				if pw, ok := attr["password"]; ok {
					b["password"] = pw
				}
			}
			reply(w, 200, ok)
		case p == "delete/mailbox":
			for _, u := range items {
				delete(f.mailboxes, u)
			}
			reply(w, 200, ok)
		default:
			reply(w, 200, map[string]any{})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func asList(v any) []any { l, _ := v.([]any); return l }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeMailcow) senderACL(u string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, v := range asList(f.mailboxes[u]["sender_acl"]) {
		out = append(out, v.(string))
	}
	return out
}

// fakeDovecot answers doveadm, run through the Docker exec API in the
// dovecot-mailcow container, with folders, ACLs and subscriptions.
type fakeDovecot struct {
	mu      sync.Mutex
	folders map[string][]string
	acl     map[string]map[string][]string // user/folder → grantee → rights
	subs    map[string][]string
	cmds    [][]string
	execs   map[string][]string
	exit    map[string]int
}

func newFakeDovecot() *fakeDovecot {
	return &fakeDovecot{
		folders: map[string][]string{
			"kyle@wehostit.org":       {"INBOX", "Sent"},
			"corey@wehostit.org":      {"INBOX"},
			"kyle@gfgevents.org":      {"INBOX", "Sent", "Archive/2026"},
			"licensing@gfgevents.org": {"INBOX"},
		},
		acl: map[string]map[string][]string{}, subs: map[string][]string{}, execs: map[string][]string{}, exit: map[string]int{},
	}
}

const dovecotID = "d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0"

func (d *fakeDovecot) run(cmd []string) (string, int) {
	if len(cmd) < 3 || cmd[0] != "doveadm" {
		return "unknown command", 64
	}
	d.cmds = append(d.cmds, cmd)
	args := cmd[1:]
	user := func(a []string) (string, []string) {
		for i := 0; i+1 < len(a); i++ {
			if a[i] == "-u" {
				return a[i+1], append(append([]string{}, a[:i]...), a[i+2:]...)
			}
		}
		return "", a
	}
	u, rest := user(args)
	if _, ok := d.folders[u]; !ok {
		return "Error: User doesn't exist", 67
	}
	var one func(u string, c []string) (string, int)
	one = func(u string, c []string) (string, int) {
		switch {
		case len(c) >= 2 && c[0] == "mailbox" && c[1] == "list":
			if slices.Contains(c, "-s") {
				return strings.Join(d.subs[u], "\n") + "\n", 0
			}
			return strings.Join(d.folders[u], "\n") + "\n", 0
		case len(c) >= 4 && c[0] == "acl" && c[1] == "set":
			key := u + "/" + c[2]
			if d.acl[key] == nil {
				d.acl[key] = map[string][]string{}
			}
			d.acl[key][c[3]] = c[4:]
			return "", 0
		case len(c) == 4 && c[0] == "acl" && c[1] == "delete":
			delete(d.acl[u+"/"+c[2]], c[3])
			return "", 0
		case len(c) == 3 && c[0] == "acl" && c[1] == "get":
			out := "ID                       Global Rights\n"
			for g, r := range d.acl[u+"/"+c[2]] {
				out += g + " " + strings.Join(r, " ") + "\n"
			}
			return out, 0
		case len(c) == 2 && c[0] == "acl" && c[1] == "recalc":
			return "", 0
		case len(c) == 3 && c[0] == "mailbox" && c[1] == "subscribe":
			if !slices.Contains(d.subs[u], c[2]) {
				d.subs[u] = append(d.subs[u], c[2])
			}
			return "", 0
		case len(c) == 3 && c[0] == "mailbox" && c[1] == "unsubscribe":
			d.subs[u] = slices.DeleteFunc(d.subs[u], func(s string) bool { return s == c[2] })
			return "", 0
		case len(c) >= 2 && c[0] == "batch":
			sep := c[1]
			var cur []string
			flush := func() (string, int) {
				if len(cur) == 0 {
					return "", 0
				}
				out, code := one(u, cur)
				cur = nil
				return out, code
			}
			for _, a := range c[2:] {
				if a == sep {
					if out, code := flush(); code != 0 {
						return out, code
					}
					continue
				}
				cur = append(cur, a)
			}
			return flush()
		}
		return "Unknown command " + strings.Join(c, " "), 64
	}
	return one(u, rest)
}

// handler answers the Docker API calls ExecService makes.
func (d *fakeDovecot) handler(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/version"):
		json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.45"})
	case strings.HasSuffix(p, "/containers/json"):
		var filters map[string][]string
		json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
		if slices.Contains(filters["label"], "com.docker.compose.service=dovecot-mailcow") {
			json.NewEncoder(w).Encode([]map[string]string{{"Id": dovecotID}})
			return
		}
		json.NewEncoder(w).Encode([]any{})
	case strings.HasSuffix(p, "/containers/"+dovecotID+"/exec"):
		var in struct{ Cmd []string }
		json.NewDecoder(r.Body).Decode(&in)
		id := fmt.Sprintf("%064x", len(d.execs)+1)
		d.execs[id] = in.Cmd
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case strings.HasSuffix(p, "/start"):
		id := strings.TrimSuffix(p[strings.Index(p, "/exec/")+6:], "/start")
		out, code := d.run(d.execs[id])
		d.exit[id] = code
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		header := make([]byte, 8)
		header[0] = 1
		binary.BigEndian.PutUint32(header[4:], uint32(len(out)))
		w.Write(append(header, out...))
	case strings.Contains(p, "/exec/") && strings.HasSuffix(p, "/json"):
		id := strings.TrimSuffix(p[strings.Index(p, "/exec/")+6:], "/json")
		json.NewEncoder(w).Encode(map[string]any{"ExitCode": d.exit[id], "Running": false})
	default:
		http.NotFound(w, r)
	}
}

func (d *fakeDovecot) rights(owner, folder, grantee string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.acl[owner+"/"+folder]["user="+grantee]
}

func (d *fakeDovecot) subscribed(u string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.subs[u]...)
}

// fakeResolver answers the DNS checks for gfgevents.org as found in the
// field: a proxied wildcard catches autodiscover, the DKIM record holds
// mailcow's value inside another, and SPF only includes the relay.
type fakeResolver struct{}

func (fakeResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return []*net.MX{{Host: "mail.wehostit.org.", Pref: 10}}, nil
}
func (fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	switch name {
	case "gfgevents.org":
		return []string{"v=spf1 include:spf.smtp2go.com ~all", "atlassian-domain-verification=x"}, nil
	case "dkim._domainkey.gfgevents.org":
		return []string{"v=DKIM1; k=rsa; p=v=DKIM1;k=rsa;t=s;s=email;p=MIIBIjANBgkq"}, nil
	case "_dmarc.gfgevents.org":
		return []string{"v=DMARC1;p=quarantine;rua=mailto:dmarc@gfgevents.org"}, nil
	}
	return nil, errors.New("no such host")
}
func (fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	switch host {
	case "127.0.0.1", "mail.wehostit.org":
		return []string{"127.0.0.1"}, nil
	case "autodiscover.gfgevents.org", "autoconfig.gfgevents.org":
		return []string{"104.21.54.37"}, nil
	}
	return nil, errors.New("no such host")
}
func (fakeResolver) LookupCNAME(_ context.Context, host string) (string, error) {
	return host + ".", nil
}
func (fakeResolver) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	return "", nil, errors.New("no such host")
}
func (fakeResolver) LookupAddr(_ context.Context, addr string) ([]string, error) {
	return []string{"vps-8870a5d5.vps.ovh.ca."}, nil
}

// TestMailcow manages a mailcow server through its API and links mailboxes
// to a master mailbox: Dovecot ACLs and subscriptions through doveadm in
// the Dovecot container (via the agent), and the master's sender ACL read,
// merged and written back.
func TestMailcow(t *testing.T) {
	f := newBackupFixture(t)
	dovecot := newFakeDovecot()
	f.mu.Lock()
	f.docker = dovecot.handler
	f.mu.Unlock()
	const key = "ABCDEF-123456-ABCDEF-123456-ABCDEF"
	mc := newFakeMailcow(t, key)
	u, _ := url.Parse(mc.srv.URL)
	// The address names mailcow by its certificate's name; the connect
	// address reaches it at the test server's port.
	address := "https://example.com:" + u.Port()
	for _, bad := range []map[string]any{
		{"name": "mail", "url": "http://mail.example.org", "apiKey": key},
		{"name": "mail", "url": address, "apiKey": "bad key!"},
		{"name": "mail", "url": address},
		{"name": "mail", "url": address, "apiKey": key, "connectAddress": "a b"},
		{"name": "mail", "url": address, "apiKey": key, "reconcileHours": 500},
		{"name": "mail", "url": address, "apiKey": key, "dovecotService": "x;y"},
	} {
		f.call("POST", "/api/mailcow", bad, 400)
	}
	// httptest's certificate is for example.com; trust it as a public
	// certificate would be.
	f.app.Mailcow.RootCAs = x509.NewCertPool()
	f.app.Mailcow.RootCAs.AddCert(mc.srv.Certificate())
	id := idFrom(f.call("POST", "/api/mailcow", map[string]any{"name": "MAIL01", "url": address, "apiKey": key, "connectAddress": u.Host}, 200))
	listed := string(f.call("GET", "/api/mailcow", nil, 200))
	if strings.Contains(listed, key) || !strings.Contains(listed, `"connectAddress":"`+u.Host+`"`) {
		t.Fatalf("listed %s", listed)
	}
	var test struct {
		OK                             bool
		MailcowVersion, Error, Dovecot string
	}
	json.Unmarshal(f.call("POST", "/api/mailcow/"+id+"/test", nil, 200), &test)
	if !test.OK || test.MailcowVersion != "2026-09" || test.Dovecot != "" {
		t.Fatalf("test %+v", test)
	}

	// Links need a server for Dovecot.
	f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "kyle@wehostit.org", "linked": "kyle@gfgevents.org"}, 409)
	var saved struct{ Version int }
	saved = f.mailcowVersion()
	f.call("PUT", "/api/mailcow/"+id, map[string]any{"name": "MAIL01", "url": address, "connectAddress": u.Host, "environmentId": f.server, "version": saved.Version, "reconcileHours": 24}, 200)
	json.Unmarshal(f.call("POST", "/api/mailcow/"+id+"/test", nil, 200), &test)
	if !test.OK || test.Dovecot != "ok" {
		t.Fatalf("test with Dovecot %+v", test)
	}

	// Catalog, overview and resources.
	var catalog struct {
		Kinds []struct{ ID, Get string }
		Logs  []string
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/kinds", nil, 200), &catalog)
	if len(catalog.Kinds) < 40 || !slices.Contains(catalog.Logs, "postfix") {
		t.Fatalf("catalog %+v", catalog)
	}
	var overview struct {
		Version                     string
		Domains, Mailboxes, Aliases int
		NearQuota                   []struct{ Username string }
		Errors                      []string
		Containers                  []map[string]any
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/overview", nil, 200), &overview)
	if overview.Version != "2026-09" || overview.Domains != 2 || overview.Mailboxes != 4 || overview.Aliases != 0 || len(overview.Errors) != 0 ||
		len(overview.NearQuota) != 1 || overview.NearQuota[0].Username != "corey@wehostit.org" || len(overview.Containers) != 2 {
		t.Fatalf("overview %+v", overview)
	}
	f.call("GET", "/api/mailcow/"+id+"/resources/nothing", nil, 404)
	f.call("GET", "/api/mailcow/"+id+"/resources/dkim", nil, 400)
	var dkim struct {
		DkimSelector string `json:"dkim_selector"`
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/resources/dkim?for=gfgevents.org", nil, 200), &dkim)
	if dkim.DkimSelector != "dkim" {
		t.Fatalf("dkim %+v", dkim)
	}
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox", map[string]any{"local_part": "licensing", "domain": "ayzybot.com", "password": "x-long-password", "password2": "x-long-password"}, 200)
	refused := string(f.call("POST", "/api/mailcow/"+id+"/resources/mailbox", map[string]any{"local_part": "licensing", "domain": "ayzybot.com"}, 422))
	if !strings.Contains(refused, "object_exists: licensing@ayzybot.com") {
		t.Fatalf("refused %s", refused)
	}
	f.call("POST", "/api/mailcow/"+id+"/resources/version", map[string]any{}, 405)
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox/edit", map[string]any{"items": []string{}, "attr": map[string]any{"quota": 1}}, 400)
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox/edit", map[string]any{"items": []string{"licensing@ayzybot.com"}, "attr": map[string]any{"quota": 2048}}, 200)
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox/delete", map[string]any{"items": []string{"licensing@ayzybot.com"}}, 400)
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox/delete", map[string]any{"items": []string{"licensing@ayzybot.com"}, "confirm": "licensing@ayzybot.com"}, 200)
	var logs []map[string]any
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/logs/postfix?count=5", nil, 200), &logs)
	if len(logs) != 1 || !mcContains(mc, "GET get/logs/postfix/5") {
		t.Fatalf("logs %v", logs)
	}
	f.call("GET", "/api/mailcow/"+id+"/logs/secrets", nil, 404)
	f.call("POST", "/api/mailcow/"+id+"/call", map[string]any{"path": "../../etc/passwd"}, 400)
	f.call("POST", "/api/mailcow/"+id+"/call", map[string]any{"path": "edit/mailbox"}, 400)
	if out := string(f.call("POST", "/api/mailcow/"+id+"/call", map[string]any{"path": "/api/v1/get/status/version"}, 200)); !strings.Contains(out, "2026-09") {
		t.Fatalf("call %s", out)
	}

	// Link kyle@gfgevents.org to kyle@wehostit.org.
	f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "kyle@wehostit.org", "linked": "kyle@wehostit.org"}, 400)
	f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "kyle@wehostit.org", "linked": "nobody@gfgevents.org"}, 400)
	f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "kyle@wehostit.org", "linked": "kyle@gfgevents.org", "rights": "owner"}, 400)
	state, output := f.waitLink(f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "Kyle@wehostit.org", "linked": "kyle@gfgevents.org", "sendAs": true}, 202))
	if state != "succeeded" || !strings.Contains(output, "Shared 3 folders of kyle@gfgevents.org with kyle@wehostit.org (full)") {
		t.Fatalf("link %s: %s", state, output)
	}
	for _, folder := range []string{"INBOX", "Sent", "Archive/2026"} {
		if r := dovecot.rights("kyle@gfgevents.org", folder, "kyle@wehostit.org"); len(r) != 10 || r[0] != "lookup" {
			t.Fatalf("rights on %s: %v", folder, r)
		}
		if !slices.Contains(dovecot.subscribed("kyle@wehostit.org"), "Shared/kyle@gfgevents.org/"+folder) {
			t.Fatalf("not subscribed to %s: %v", folder, dovecot.subscribed("kyle@wehostit.org"))
		}
	}
	if acl := mc.senderACL("kyle@wehostit.org"); !slices.Equal(acl, []string{"@manual.example", "kyle@gfgevents.org"}) {
		t.Fatalf("sender ACL %v", acl)
	}
	f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "kyle@gfgevents.org", "linked": "kyle@wehostit.org"}, 409)
	var links []struct {
		ID, Master, Linked, Status, Rights string
		Folders                            int
		SendAs                             bool
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/links", nil, 200), &links)
	if len(links) != 1 || links[0].Master != "kyle@wehostit.org" || links[0].Status != "linked" || links[0].Folders != 3 || !links[0].SendAs {
		t.Fatalf("links %+v", links)
	}
	var folders []struct {
		Name       string
		Rights     []string
		Subscribed bool
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/links/"+links[0].ID+"/folders", nil, 200), &folders)
	if len(folders) != 3 || !folders[0].Subscribed || len(folders[0].Rights) != 10 {
		t.Fatalf("folders %+v", folders)
	}

	// Replacing the master's sender ACL from the mailbox editor keeps the link.
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox/edit", map[string]any{"items": []string{"kyle@wehostit.org"}, "attr": map[string]any{"sender_acl": []string{}}}, 200)
	if acl := mc.senderACL("kyle@wehostit.org"); !slices.Equal(acl, []string{"kyle@gfgevents.org"}) {
		t.Fatalf("sender ACL after replace %v", acl)
	}

	// A second link, read-only, then a reconcile picks up a new folder.
	state, output = f.waitLink(f.call("POST", "/api/mailcow/"+id+"/links", map[string]any{"master": "kyle@wehostit.org", "linked": "licensing@gfgevents.org", "rights": "read"}, 202))
	if state != "succeeded" || !slices.Equal(dovecot.rights("licensing@gfgevents.org", "INBOX", "kyle@wehostit.org"), []string{"lookup", "read"}) {
		t.Fatalf("read-only link %s: %s", state, output)
	}
	dovecot.mu.Lock()
	dovecot.folders["kyle@gfgevents.org"] = append(dovecot.folders["kyle@gfgevents.org"], "Invoices")
	dovecot.mu.Unlock()
	state, output = f.wait(f.call("POST", "/api/mailcow/"+id+"/links/reconcile", nil, 202))
	if state != "succeeded" || len(dovecot.rights("kyle@gfgevents.org", "Invoices", "kyle@wehostit.org")) != 10 {
		t.Fatalf("reconcile %s: %s", state, output)
	}

	// Unlink takes the ACLs, subscriptions and send-as away, keeping the rest.
	state, output = f.waitLink(f.call("DELETE", "/api/mailcow/"+id+"/links/"+links[0].ID, nil, 202))
	if state != "succeeded" || len(dovecot.rights("kyle@gfgevents.org", "INBOX", "kyle@wehostit.org")) != 0 ||
		slices.Contains(dovecot.subscribed("kyle@wehostit.org"), "Shared/kyle@gfgevents.org/INBOX") {
		t.Fatalf("unlink %s: %s", state, output)
	}
	if acl := mc.senderACL("kyle@wehostit.org"); len(acl) != 0 {
		t.Fatalf("sender ACL after unlink %v", acl)
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/links", nil, 200), &links)
	if len(links) != 1 || links[0].Linked != "licensing@gfgevents.org" {
		t.Fatalf("links after unlink %+v", links)
	}

	// Deleting a mailbox removes its links.
	f.call("POST", "/api/mailcow/"+id+"/resources/mailbox/delete", map[string]any{"items": []string{"licensing@gfgevents.org"}, "confirm": "licensing@gfgevents.org"}, 200)
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/links", nil, 200), &links)
	if len(links) != 0 {
		t.Fatalf("links after mailbox delete %+v", links)
	}

	// DNS: the relayhost/SPF mismatch, the doubled DKIM value and the
	// wildcard autodiscover from the field.
	f.app.Mailcow.Resolver = fakeResolver{}
	var report struct {
		Hostname string
		Checks   []struct{ Name, Type, Status, Hint string }
	}
	json.Unmarshal(f.call("GET", "/api/mailcow/"+id+"/dns/gfgevents.org", nil, 200), &report)
	status := map[string]string{}
	for _, c := range report.Checks {
		status[c.Type+" "+c.Name] = c.Status
	}
	if status["MX gfgevents.org"] != "bad" || status["TXT (SPF) gfgevents.org"] != "bad" || status["TXT (DKIM) dkim._domainkey.gfgevents.org"] != "bad" ||
		status["TXT (DMARC) _dmarc.gfgevents.org"] != "ok" || status["CNAME autodiscover.gfgevents.org"] != "bad" || status["SRV _autodiscover._tcp.gfgevents.org"] != "warn" {
		t.Fatalf("dns %+v", report)
	}
	f.call("GET", "/api/mailcow/"+id+"/dns/ayzybot.com", nil, 404)

	// CSV import and bulk password reset.
	var rows []struct{ Email, Status, Password, Error string }
	csv := "email,name,quota\nkyle@ayzybot.com,Kyle,3072\nkyle@wehostit.org,Kyle,\nnot-an-address,,\n"
	json.Unmarshal(f.call("POST", "/api/mailcow/"+id+"/import/mailboxes", map[string]any{"csv": csv, "dryRun": true}, 200), &rows)
	if len(rows) != 3 || rows[0].Status != "ready" || rows[1].Status != "exists" || rows[2].Status != "failed" {
		t.Fatalf("dry run %+v", rows)
	}
	json.Unmarshal(f.call("POST", "/api/mailcow/"+id+"/import/mailboxes", map[string]any{"csv": csv}, 200), &rows)
	if rows[0].Status != "created" || len(rows[0].Password) < 20 {
		t.Fatalf("import %+v", rows)
	}
	f.call("POST", "/api/mailcow/"+id+"/mailboxes/passwords", map[string]any{"items": []string{"kyle@ayzybot.com"}, "confirm": "2"}, 400)
	var reset []struct{ Username, Password, Error string }
	json.Unmarshal(f.call("POST", "/api/mailcow/"+id+"/mailboxes/passwords", map[string]any{"items": []string{"kyle@ayzybot.com"}, "confirm": "1"}, 200), &reset)
	if len(reset) != 1 || reset[0].Password == "" || reset[0].Password == rows[0].Password {
		t.Fatalf("reset %+v", reset)
	}

	// A read-only key is refused at the test.
	saved = f.mailcowVersion()
	f.call("PUT", "/api/mailcow/"+id, map[string]any{"name": "MAIL01", "url": address, "apiKey": "readonly", "connectAddress": u.Host, "environmentId": f.server, "version": saved.Version}, 200)
	json.Unmarshal(f.call("POST", "/api/mailcow/"+id+"/test", nil, 200), &test)
	if test.OK || !strings.Contains(test.Error, "read-only") {
		t.Fatalf("read-only test %+v", test)
	}
	f.call("DELETE", "/api/mailcow/"+id, nil, 200)
	f.call("GET", "/api/mailcow/"+id+"/links", nil, 404)
}

func mcContains(mc *fakeMailcow, call string) bool {
	mc.mu.Lock()
	defer mc.mu.Unlock()
	return slices.Contains(mc.calls, call)
}

// waitLink follows the execution a link change queued.
func (f *backupFixture) waitLink(raw []byte) (string, string) {
	f.t.Helper()
	var res struct {
		Queued bool
		Job    struct{ ID string }
	}
	json.Unmarshal(raw, &res)
	if !res.Queued || res.Job.ID == "" {
		f.t.Fatalf("not queued: %s", raw)
	}
	return f.wait([]byte(`{"id":"` + res.Job.ID + `"}`))
}

// mailcowVersion reads the only mailcow server's version.
func (f *backupFixture) mailcowVersion() struct{ Version int } {
	var list []struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/mailcow", nil, 200), &list)
	if len(list) != 1 {
		f.t.Fatalf("servers %+v", list)
	}
	return list[0]
}
