package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMailcowHost answers mailcow's API over HTTP and Dovecot's IMAP on the
// same port, as the plugin's sandbox lets handlers reach only mailcow's own
// host and port: a client that speaks first is HTTP, one that waits for a
// greeting is IMAP.
type fakeMailcowHost struct {
	mu        sync.Mutex
	mailboxes map[string]map[string]any
	folders   map[string][]string
	acl       map[string]map[string]string // owner/folder → identifier → rights
	subs      map[string][]string
	logins    []string
	addr      string
}

const masterLogin = "wemanageit@mailcow.local"

func newFakeMailcowHost(t *testing.T) *fakeMailcowHost {
	t.Helper()
	f := &fakeMailcowHost{
		mailboxes: map[string]map[string]any{},
		folders: map[string][]string{
			"kyle@wehostit.org":       {"INBOX", "Sent"},
			"kyle@gfgevents.org":      {"INBOX", "Sent", "Archive/2026"},
			"licensing@gfgevents.org": {"INBOX"},
		},
		acl:  map[string]map[string]string{},
		subs: map[string][]string{},
	}
	for u := range f.folders {
		f.mailboxes[u] = map[string]any{"username": u, "domain": strings.Split(u, "@")[1], "active": 1, "sender_acl": []any{}, "custom_attributes": []any{}}
	}
	f.mailboxes["kyle@wehostit.org"]["sender_acl"] = []any{"@manual.example"}
	f.mailboxes["kyle@gfgevents.org"]["custom_attributes"] = map[string]any{"department": "events"}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.addr = ln.Addr().String()
	httpConns := make(chan net.Conn)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				close(httpConns)
				return
			}
			go func() {
				br := bufio.NewReader(c)
				c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
				_, err := br.Peek(1)
				c.SetReadDeadline(time.Time{})
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					f.imap(c, br)
					return
				}
				httpConns <- &peeked{Conn: c, r: br}
			}()
		}
	}()
	srv := &http.Server{Handler: http.HandlerFunc(f.api)}
	go srv.Serve(&chanListener{conns: httpConns, addr: ln.Addr()})
	t.Cleanup(func() { ln.Close(); srv.Close() })
	return f
}

type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p *peeked) Read(b []byte) (int, error) { return p.r.Read(b) }

type chanListener struct {
	conns chan net.Conn
	addr  net.Addr
}

func (l *chanListener) Accept() (net.Conn, error) {
	c, ok := <-l.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (l *chanListener) Close() error   { return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

func (f *fakeMailcowHost) api(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-API-Key") != "key-1" {
		w.WriteHeader(401)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	ok := `[{"type":"success","msg":["ok"]}]`
	var body struct {
		Items []string       `json:"items"`
		Attr  map[string]any `json:"attr"`
	}
	if r.Method == "POST" {
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &body)
	}
	switch {
	case p == "get/status/version":
		io.WriteString(w, `{"version":"2026-09"}`)
	case p == "get/status/containers":
		io.WriteString(w, `{"dovecot-mailcow":{"container":"dovecot-mailcow","state":"running"}}`)
	case p == "get/status/vmail":
		io.WriteString(w, `{}`)
	case p == "get/mailbox/all":
		keys := make([]string, 0, len(f.mailboxes))
		for k := range f.mailboxes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		list := []any{}
		for _, k := range keys {
			list = append(list, f.mailboxes[k])
		}
		json.NewEncoder(w).Encode(list)
	case strings.HasPrefix(p, "get/mailbox/"):
		if m, found := f.mailboxes[strings.TrimPrefix(p, "get/mailbox/")]; found {
			json.NewEncoder(w).Encode(m)
		} else {
			io.WriteString(w, `{}`)
		}
	case p == "edit/mailbox/custom-attribute":
		names, _ := body.Attr["attribute"].([]any)
		values, _ := body.Attr["value"].([]any)
		attrs := map[string]any{}
		for i, n := range names {
			attrs[n.(string)] = values[i]
		}
		for _, u := range body.Items {
			f.mailboxes[u]["custom_attributes"] = attrs
		}
		io.WriteString(w, ok)
	case p == "edit/mailbox":
		for _, u := range body.Items {
			if acl, set := body.Attr["sender_acl"]; set {
				f.mailboxes[u]["sender_acl"] = acl
			}
		}
		io.WriteString(w, ok)
	default:
		http.NotFound(w, r)
	}
}

var imapToken = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"|(\S+)`)

func imapArgs(s string) []string {
	var out []string
	for _, m := range imapToken.FindAllStringSubmatch(s, -1) {
		if m[2] != "" {
			out = append(out, m[2])
		} else {
			out = append(out, strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(m[1]))
		}
	}
	return out
}

// imap is a small Dovecot: master logins, LIST with a shared namespace,
// the ACL extension and subscriptions.
func (f *fakeMailcowHost) imap(c net.Conn, br *bufio.Reader) {
	defer c.Close()
	fmt.Fprint(c, "* OK [CAPABILITY IMAP4rev1 ACL] Dovecot ready.\r\n")
	user := ""
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		a := imapArgs(strings.TrimRight(line, "\r\n"))
		if len(a) < 2 {
			return
		}
		tag, cmd := a[0], strings.ToUpper(a[1])
		f.mu.Lock()
		reply := "OK done"
		switch {
		case cmd == "LOGIN" && len(a) == 4:
			who, master, _ := strings.Cut(a[2], "*")
			if _, ok := f.folders[who]; !ok || master != masterLogin || a[3] != "master-pw" {
				reply = "NO [AUTHENTICATIONFAILED] Authentication failed."
			} else {
				user = who
				f.logins = append(f.logins, who)
			}
		case user == "":
			reply = "NO Log in first"
		case cmd == "LIST":
			fmt.Fprint(c, "* LIST (\\Noselect \\HasChildren) \"/\" \"Shared\"\r\n")
			fmt.Fprint(c, "* LIST (\\HasNoChildren) \"/\" \"Shared/corey@wehostit.org/INBOX\"\r\n")
			for _, folder := range f.folders[user] {
				fmt.Fprintf(c, "* LIST (\\HasNoChildren) \"/\" \"%s\"\r\n", folder)
			}
		case cmd == "SETACL" && len(a) == 5:
			key := user + "/" + a[2]
			if f.acl[key] == nil {
				f.acl[key] = map[string]string{}
			}
			f.acl[key][a[3]] = a[4]
		case cmd == "DELETEACL" && len(a) == 4:
			delete(f.acl[user+"/"+a[2]], a[3])
		case cmd == "GETACL" && len(a) == 3:
			out := fmt.Sprintf("* ACL \"%s\" owner lrwstipekxa", a[2])
			for who, r := range f.acl[user+"/"+a[2]] {
				out += fmt.Sprintf(" \"%s\" %s", who, r)
			}
			fmt.Fprint(c, out+"\r\n")
		case cmd == "SUBSCRIBE" && len(a) == 3:
			if !slices.Contains(f.subs[user], a[2]) {
				f.subs[user] = append(f.subs[user], a[2])
			}
		case cmd == "UNSUBSCRIBE" && len(a) == 3:
			f.subs[user] = slices.DeleteFunc(f.subs[user], func(s string) bool { return s == a[2] })
		case cmd == "LSUB" && len(a) == 4:
			for _, s := range f.subs[user] {
				if strings.HasPrefix(s, strings.TrimSuffix(a[3], "*")) {
					fmt.Fprintf(c, "* LSUB () \"/\" \"%s\"\r\n", s)
				}
			}
		case cmd == "LOGOUT":
			fmt.Fprint(c, "* BYE Logging out\r\n")
			fmt.Fprintf(c, "%s OK Logout completed.\r\n", tag)
			f.mu.Unlock()
			return
		default:
			reply = "BAD Unknown command"
		}
		f.mu.Unlock()
		fmt.Fprintf(c, "%s %s\r\n", tag, reply)
	}
}

func (f *fakeMailcowHost) rights(owner, folder, who string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acl[owner+"/"+folder][who]
}

func (f *fakeMailcowHost) subscribed(user string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.subs[user]...)
}

func (f *fakeMailcowHost) field(user, key string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mailboxes[user][key]
}

// TestMailcowLinks links mailboxes to a master mailbox through the official
// Mailcow plugin, in the sandbox: IMAP ACLs and subscriptions through the
// Dovecot master user, the link kept in mailcow's custom attributes, and
// the master's sender ACL read, merged and written back.
func TestMailcowLinks(t *testing.T) {
	m, _ := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	f := newFakeMailcowHost(t)
	_, port, _ := net.SplitHostPort(f.addr)
	p := installBuiltin(t, m, "wemanageit.mailcow")
	if p.Manifest.Version != "1.1.0" {
		t.Fatalf("version %s", p.Manifest.Version)
	}
	values := map[string]string{"url": "http://" + f.addr, "apiKey": "key-1", "masterUser": "wemanageit", "masterPassword": "master-pw", "imapPort": port}
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: values, Revision: p.Revision}, map[string]string{"id": p.ID}); w.Code != 200 {
		t.Fatalf("connection: %s", w.Body)
	}
	run := func(handler string, args map[string]any) (string, string) {
		t.Helper()
		res, err := m.Run(ctx, p.ID, handler, args)
		if err != nil {
			t.Fatalf("%s: %v", handler, err)
		}
		if res.Error != "" && res.Logs != "" {
			t.Logf("%s logs: %s", handler, res.Logs)
		}
		return string(res.Result), res.Error
	}
	if out, e := run("status", nil); e != "" || !strings.Contains(out, `"links":"Master login works"`) {
		t.Fatalf("status: %s %s", out, e)
	}

	for _, bad := range []map[string]any{
		{"master": "kyle@wehostit.org", "linked": "kyle@wehostit.org"},
		{"master": "kyle@wehostit.org", "linked": "nobody@gfgevents.org"},
	} {
		if _, e := run("linkMailbox", bad); e == "" {
			t.Errorf("link %v must be refused", bad)
		}
	}
	out, e := run("linkMailbox", map[string]any{"master": "Kyle@wehostit.org", "linked": "kyle@gfgevents.org", "rights": "full", "sendAs": true})
	if e != "" || !strings.Contains(out, "Shared 3 folders of kyle@gfgevents.org with kyle@wehostit.org") {
		t.Fatalf("link: %s %s", out, e)
	}
	for _, folder := range []string{"INBOX", "Sent", "Archive/2026"} {
		if r := f.rights("kyle@gfgevents.org", folder, "kyle@wehostit.org"); r != "lrswipkxte" {
			t.Fatalf("rights on %s: %q", folder, r)
		}
		if !slices.Contains(f.subscribed("kyle@wehostit.org"), "Shared/kyle@gfgevents.org/"+folder) {
			t.Fatalf("not subscribed to %s: %v", folder, f.subscribed("kyle@wehostit.org"))
		}
	}
	if f.rights("kyle@gfgevents.org", "Shared/corey@wehostit.org/INBOX", "kyle@wehostit.org") != "" {
		t.Fatal("other users' shared folders must not be shared on")
	}
	if acl := fmt.Sprint(f.field("kyle@wehostit.org", "sender_acl")); acl != "[@manual.example kyle@gfgevents.org]" {
		t.Fatalf("sender ACL %s", acl)
	}
	if attrs := fmt.Sprint(f.field("kyle@gfgevents.org", "custom_attributes")); !strings.Contains(attrs, "department:events") || !strings.Contains(attrs, "wmi_link_master:kyle@wehostit.org") {
		t.Fatalf("attributes %s", attrs)
	}
	if _, e = run("linkMailbox", map[string]any{"master": "kyle@gfgevents.org", "linked": "kyle@wehostit.org"}); !strings.Contains(e, "one way") {
		t.Fatalf("reverse link: %s", e)
	}
	if out, _ = run("links", nil); !strings.Contains(out, `"linked":"kyle@gfgevents.org"`) || !strings.Contains(out, `"sendAs":"Yes"`) {
		t.Fatalf("links: %s", out)
	}
	if out, e = run("checkLink", map[string]any{"linked": "kyle@gfgevents.org"}); e != "" || !strings.Contains(out, "All 3 folders") {
		t.Fatalf("check: %s %s", out, e)
	}

	// A read-only second link, then a reconcile shares a new folder.
	if _, e = run("linkMailbox", map[string]any{"master": "kyle@wehostit.org", "linked": "licensing@gfgevents.org", "rights": "read", "sendAs": false}); e != "" || f.rights("licensing@gfgevents.org", "INBOX", "kyle@wehostit.org") != "lr" {
		t.Fatalf("read-only link: %s", e)
	}
	f.mu.Lock()
	f.folders["kyle@gfgevents.org"] = append(f.folders["kyle@gfgevents.org"], "Invoices")
	f.mu.Unlock()
	if out, _ = run("checkLink", map[string]any{"linked": "kyle@gfgevents.org"}); !strings.Contains(out, "1 of 4 folders are not fully shared") {
		t.Fatalf("check before reconcile: %s", out)
	}
	if out, e = run("reconcileLinks", nil); e != "" || !strings.Contains(out, "Applied 2 of 2 links") || f.rights("kyle@gfgevents.org", "Invoices", "kyle@wehostit.org") == "" {
		t.Fatalf("reconcile: %s %s", out, e)
	}

	// Replacing who the master may send as keeps the link's address.
	if _, e = run("setSenders", map[string]any{"username": "kyle@wehostit.org", "senders": ""}); e != "" {
		t.Fatal(e)
	}
	if acl := fmt.Sprint(f.field("kyle@wehostit.org", "sender_acl")); acl != "[kyle@gfgevents.org]" {
		t.Fatalf("sender ACL after replace %s", acl)
	}

	// Unlink takes the rights, subscriptions, send-as and attributes away.
	if out, e = run("unlinkMailbox", map[string]any{"linked": "kyle@gfgevents.org"}); e != "" || !strings.Contains(out, "Stopped sharing 4 folders") {
		t.Fatalf("unlink: %s %s", out, e)
	}
	if f.rights("kyle@gfgevents.org", "INBOX", "kyle@wehostit.org") != "" || slices.Contains(f.subscribed("kyle@wehostit.org"), "Shared/kyle@gfgevents.org/INBOX") {
		t.Fatal("unlink left rights or subscriptions")
	}
	if acl := fmt.Sprint(f.field("kyle@wehostit.org", "sender_acl")); acl != "[]" {
		t.Fatalf("sender ACL after unlink %s", acl)
	}
	if attrs := fmt.Sprint(f.field("kyle@gfgevents.org", "custom_attributes")); attrs != "map[department:events]" {
		t.Fatalf("attributes after unlink %s", attrs)
	}

	// A wrong master password is reported by the connection test.
	p, _, _ = m.Plugin(ctx, p.ID)
	values["masterPassword"] = "wrong"
	serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: values, Revision: p.Revision}, map[string]string{"id": p.ID})
	if out, _ = run("status", nil); !strings.Contains(out, "refused the master login") {
		t.Fatalf("wrong master password: %s", out)
	}
}
