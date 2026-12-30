package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

var base64Part = regexp.MustCompile(`(?s)Content-Type: ([a-z]+/[a-z]+)[^\r\n]*\r\nContent-Transfer-Encoding: base64\r\n(?:Content-[^\r\n]*\r\n)*\r\n(.*?)\r\n--`)

// partsOf are the decoded parts of a caught email by content type.
func partsOf(t *testing.T, mail string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range base64Part.FindAllStringSubmatch(mail, -1) {
		b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(m[2], "\r\n", ""))
		if err != nil {
			t.Fatalf("part %s: %v", m[1], err)
		}
		out[m[1]] = string(b)
	}
	return out
}

// TestTenantMail covers a tenant's email and webhooks: its own sender, look
// and words; invitations by email; an own mail server that must be safe and
// falls back for pages; and webhooks that name and sign the tenant.
func TestTenantMail(t *testing.T) {
	f, alphaID, bravoID, ann, ben := ownServersFixture(t, "tenantmail")
	db := f.app.Auth.DB
	otto := f.join(ann, "operator", "otto")
	const route = "/api/tenant/email"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	get := func(c *http.Client) (s tenancy.TenantMail) {
		t.Helper()
		f.decode(f.expect(c, "GET", route, nil, nil, 200, ""), &s)
		return
	}
	input := func(s tenancy.TenantMail) tenancy.TenantMailInput {
		return tenancy.TenantMailInput{SenderName: s.SenderName, ReplyTo: s.ReplyTo, OwnServer: s.OwnServer,
			Server:  tenancy.TenantMailServer{Host: s.Server.Host, Port: s.Server.Port, Security: s.Server.Security, Username: s.Server.Username, From: s.Server.From},
			Wording: s.Wording, Version: s.Version}
	}
	put := func(c *http.Client, in tenancy.TenantMailInput, status int, message string) {
		t.Helper()
		// passwordSet is only in what Core answers.
		b, _ := json.Marshal(in)
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		delete(v["server"].(map[string]any), "passwordSet")
		f.expect(c, "PUT", route, v, nil, status, message)
	}

	// Only those who manage the tenant.
	f.expect(otto, "GET", route, nil, nil, 403, "")
	f.expect(otto, "PUT", route, input(tenancy.TenantMail{}), nil, 403, "")
	f.expect(otto, "POST", route+"/signing-key", nil, nil, 403, "")
	f.expect(otto, "POST", route+"/test", map[string]string{"kind": "page"}, nil, 403, "")

	// Without a mail server nothing pretends to be sent.
	if s := get(ann); s.PlatformMail || s.SigningKey || s.OwnServer {
		t.Fatalf("a new tenant's email %+v", s)
	}
	invite := map[string]any{"role": "viewer", "note": "", "email": "new@example.com"}
	f.expect(ann, "POST", "/api/tenant/invitations", invite, nil, 409, "Invitations cannot be emailed: no mail server is set up. Leave the email out and send the link yourself.")

	port, mails := mailCatcher(t)
	var mail struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/authentication/mail", nil, nil, 200, ""), &mail)
	f.expect(f.admin, "PUT", "/api/authentication/mail", map[string]any{"host": "127.0.0.1", "port": port, "security": "none", "from": "Platform <noreply@provider.example>", "version": mail.Version}, nil, 200, "")
	one := func() string {
		t.Helper()
		got := mails()
		if len(got) != 1 {
			t.Fatalf("%d emails, want 1", len(got))
		}
		return got[0]
	}

	// The sender, the words and who may be answered.
	in := input(get(ann))
	in.SenderName = "Alpha Hosting"
	in.ReplyTo = "help@alpha.example"
	put(ann, in, 400, "Replies can go to an address in an email domain you verified on the Sign-In page")
	exec(`INSERT INTO tenant_email_domains(id,tenant_id,domain,token,created_by,verified_at) VALUES(gen_random_uuid(),$1,'alpha.example','x','ann',now())`, alphaID)
	bad := in
	bad.SenderName = "Bank <pay@bank.example>"
	put(ann, bad, 400, "Use a sender name of at most 60 characters, without an address")
	bad = in
	bad.Wording = map[string]tenancy.MailWording{"invitation": {Opening: "Hello {password}"}}
	put(ann, bad, 400, "")
	bad.Wording = map[string]tenancy.MailWording{"invitation": {Subject: "a\r\nBcc: x@example.com"}}
	put(ann, bad, 400, "Use a subject of at most 150 characters on one line")
	in.Wording = map[string]tenancy.MailWording{"invitation": {Subject: "{tenant} is waiting for you", Opening: "Hello from {inviter} <b>"}}
	put(ann, in, 200, "")
	put(ann, in, 409, "The email settings changed since you opened them; reload and try again")
	if s := get(ben); s.SenderName != "" || len(s.Wording) != 0 || s.Version != 0 {
		t.Fatalf("bravo sees alpha's email settings: %+v", s)
	}

	// An invitation by email, in the tenant's name and look.
	var inv tenancy.NewInvitation
	f.decode(f.expect(ann, "POST", "/api/tenant/invitations", invite, nil, 201, ""), &inv)
	if inv.Email != "new@example.com" || inv.MailError != "" || inv.Token == "" {
		t.Fatalf("invitation %+v", inv)
	}
	got := one()
	for _, want := range []string{"RCPT TO:<new@example.com>", `Alpha Hosting via `, "<noreply@provider.example>", "help@alpha.example", "Subject: Alpha Ltd is waiting for you"} {
		if !strings.Contains(got, want) {
			t.Errorf("the invitation lacks %q:\n%.900s", want, got)
		}
	}
	parts := partsOf(t, got)
	link := "https://core.invalid" + inv.Path
	if text := parts["text/plain"]; !strings.Contains(text, link) || !strings.HasPrefix(text, "Hello from ann <b>") || !strings.Contains(text, "Sent by Alpha Ltd through ") {
		t.Errorf("text %q", text)
	}
	if page := parts["text/html"]; !strings.Contains(page, `href="`+link+`"`) || !strings.Contains(page, "Hello from ann &lt;b&gt;") || strings.Contains(page, "<b>") {
		t.Errorf("html %q", page)
	}
	f.accept(inv.Token, "newbie")
	var list []tenancy.Invitation
	f.decode(f.expect(ann, "GET", "/api/tenant/invitations", nil, nil, 200, ""), &list)
	found := false
	for _, i := range list {
		found = found || i.Email == "new@example.com"
	}
	if !found {
		t.Error("the list does not say where the invitation went")
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer", "email": "a@example.com, b@example.com"}, nil, 400, "Enter one email address, or none")
	// Bravo's goes out in its own name and the standard words.
	f.expect(ben, "POST", "/api/tenant/invitations", invite, nil, 201, "")
	if got := one(); strings.Contains(got, "Alpha") || !strings.Contains(got, "Bravo Ltd via ") || !strings.Contains(got, "Subject: You are invited to Bravo Ltd") {
		t.Errorf("bravo's invitation:\n%.900s", got)
	}
	// Fifty a day.
	exec(`INSERT INTO tenant_invitations(id,tenant_id,digest,role,note,created_by,expires_at,email)
 SELECT gen_random_uuid(),$1,md5(n::text),'viewer','','ann',now()+interval '1 day','x@example.com' FROM generate_series(1,50) n`, alphaID)
	f.expect(ann, "POST", "/api/tenant/invitations", invite, nil, 429, "")
	f.expect(ben, "POST", "/api/tenant/invitations", invite, nil, 201, "")
	one()

	// A test goes only to the person who asks.
	f.expect(ann, "POST", route+"/test", map[string]string{"kind": "page"}, nil, 409, "Add an email address to your account first")
	exec(`UPDATE users SET email='ann@alpha.example' WHERE username='ann'`)
	f.expect(ann, "POST", route+"/test", map[string]string{"kind": "other"}, nil, 400, "kind is invitation or page")
	f.expect(ann, "POST", route+"/test", map[string]string{"kind": "page"}, nil, 200, "")
	if got := one(); !strings.Contains(got, "RCPT TO:<ann@alpha.example>") {
		t.Errorf("test email:\n%.600s", got)
	}

	// An own server: encrypted, allowed, never private, password write-only.
	in = input(get(ann))
	in.OwnServer = true
	in.Server = tenancy.TenantMailServer{Host: "127.0.0.1", Port: port, Security: "none", From: "ops@alpha.example"}
	put(ann, in, 400, "Your mail server must use STARTTLS or TLS")
	in.Server.Security = "starttls"
	in.Server.Username, in.Server.Password = "alpha", "alpha-mail-secret"
	put(ann, in, 200, "")
	body := string(f.expect(ann, "GET", route, nil, nil, 200, ""))
	if strings.Contains(body, "alpha-mail-secret") || !strings.Contains(body, `"passwordSet":true`) {
		t.Fatalf("own server %s", body)
	}
	var stored string
	if err := db.QueryRow(f.ctx, `SELECT password FROM tenant_mail WHERE tenant_id=$1`, alphaID).Scan(&stored); err != nil || stored == "" || strings.Contains(stored, "alpha-mail-secret") {
		t.Fatalf("stored password %q %v", stored, err)
	}
	f.expect(ann, "POST", route+"/test", map[string]string{"kind": "page"}, nil, 502, "")
	tenantMailPrivate = true
	t.Cleanup(func() { tenantMailPrivate = false })
	// This server offers no STARTTLS: nothing goes out in the clear.
	f.expect(ann, "POST", route+"/test", map[string]string{"kind": "page"}, nil, 502, "")
	if n := mails(); len(n) != 0 {
		t.Fatalf("%d emails over a server without STARTTLS", len(n))
	}
	// Pages fall back to the platform's server.
	if err := f.app.Incidents.TenantMail(tenant.With(f.ctx, tenant.ID(alphaID)), "ann@alpha.example", "Disk full", "web-1 is full"); err != nil {
		t.Fatal(err)
	}
	if got := one(); !strings.Contains(got, "Alpha Hosting via ") || !strings.Contains(got, "noreply@provider.example") {
		t.Errorf("a page's way back:\n%.600s", got)
	}
	// Another server or account never gets the stored password.
	in = input(get(ann))
	in.Server.Username = "someone"
	put(ann, in, 200, "")
	if s := get(ann); s.Server.PasswordSet {
		t.Error("the password stayed with another account")
	}

	// Webhooks say whose they are; the signature is the tenant's own.
	type hook struct {
		header http.Header
		body   []byte
	}
	var mu sync.Mutex
	hooks := map[string]hook{}
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		hooks[r.URL.Path] = hook{r.Header, b}
		mu.Unlock()
	}))
	defer receiver.Close()
	var key tenancy.WebhookKey
	f.decode(f.expect(ann, "POST", route+"/signing-key", nil, nil, 201, ""), &key)
	if !get(ann).SigningKey || strings.Contains(string(f.expect(ann, "GET", route, nil, nil, 200, "")), key.Key) {
		t.Fatal("the key is shown again, or not at all")
	}
	for _, who := range []struct {
		c    *http.Client
		slug string
		id   int64
	}{{ann, "alpha", alphaID}, {ben, "bravo", bravoID}} {
		var set incidents.Settings
		f.decode(f.expect(who.c, "GET", "/api/incidents/settings", nil, nil, 200, ""), &set)
		f.expect(who.c, "PUT", "/api/incidents/settings", set, nil, 200, "")
		exec(`UPDATE incident_settings SET private_hosts='{127.0.0.1}' WHERE tenant_id=$1`, who.id)
		var cm incidents.ContactMethod
		f.decode(f.expect(who.c, "POST", "/api/me/contact-methods", map[string]any{"kind": "webhook", "label": "x", "fields": map[string]string{"url": receiver.URL + "/" + who.slug}}, nil, 201, ""), &cm)
		f.expect(who.c, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, nil, 200, "")
		mu.Lock()
		h := hooks["/"+who.slug]
		mu.Unlock()
		var payload struct{ Tenant any }
		_ = json.Unmarshal(h.body, &payload)
		if h.header.Get("X-WMI-Tenant") != who.slug || !strings.Contains(fmt.Sprint(payload.Tenant), who.slug) {
			t.Errorf("%s: header %q payload %s", who.slug, h.header.Get("X-WMI-Tenant"), h.body)
		}
		mac := hmac.New(sha256.New, []byte(key.Key))
		mac.Write(h.body)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if who.slug == "bravo" {
			want = ""
		}
		if got := h.header.Get("X-WMI-Tenant-Signature"); got != want {
			t.Errorf("%s: signature %q, want %q", who.slug, got, want)
		}
	}

	// Each change is in the tenant's audit log, without a secret.
	var n, leaked int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE action LIKE 'tenancy.mail.%' OR action='tenancy.webhook-key.create'),count(*) FILTER (WHERE details::text LIKE '%alpha-mail-secret%' OR details::text LIKE '%wmiwh_%') FROM audit WHERE tenant_id=$1`, alphaID).Scan(&n, &leaked); err != nil || n < 4 || leaked != 0 {
		t.Errorf("audit entries %d, leaked %d, %v", n, leaked, err)
	}
}
