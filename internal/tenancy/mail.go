package tenancy

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/edition"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Email (docs/TENANTS.md, "Email"): what people receive from a tenant wears
// its name, logo and words, and goes out through the platform's mail server
// or the tenant's own. Through the platform's server the sender's name
// always says so ("Northwind via WeManageIt"), and every message ends with
// who sent it, so a tenant cannot pass itself off as someone else with the
// platform's address. Webhooks name the tenant and are signed with its key.

// mailTables: one row per tenant, platform-global like the other tenancy
// tables. The password and the webhooks' key are sealed with the tenant's
// data key.
const mailTables = `
CREATE TABLE IF NOT EXISTS tenant_mail(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 sender_name text NOT NULL DEFAULT '' CHECK(length(sender_name)<=60),
 reply_to text NOT NULL DEFAULT '' CHECK(length(reply_to)<=254),
 own_server boolean NOT NULL DEFAULT false,
 host text NOT NULL DEFAULT '',
 port integer NOT NULL DEFAULT 587,
 security text NOT NULL DEFAULT 'starttls' CHECK(security IN ('starttls','tls')),
 username text NOT NULL DEFAULT '',
 password text NOT NULL DEFAULT '',
 from_address text NOT NULL DEFAULT '',
 wording jsonb NOT NULL DEFAULT '{}',
 webhook_key text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
ALTER TABLE tenant_invitations ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '';
ALTER TABLE tenant_invitations ADD COLUMN IF NOT EXISTS emailed_at timestamptz;`

const (
	mailSeal    = "tenancy.mail.password"
	webhookSeal = "tenancy.webhook.key"
	// invitationMails is how many invitations a tenant emails in a day.
	invitationMails = 50
	mailTime        = 30 * time.Second
)

// MailWording is the tenant's own subject and opening of one kind of email.
type MailWording struct {
	Subject string `json:"subject"`
	Opening string `json:"opening"`
}

// mailKinds are the emails a tenant sends, with the standard subject of
// each and the words it may use between braces.
var mailKinds = map[string]struct {
	subject string
	words   []string
}{
	"invitation": {"You are invited to {tenant}", []string{"tenant", "inviter"}},
	"page":       {"{title}", []string{"tenant", "title"}},
}

// TenantMailServer is a tenant's own mail server. Password is write-only.
type TenantMailServer struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	From     string `json:"from"`
	// PasswordSet says one is stored.
	PasswordSet bool `json:"passwordSet"`
}

// TenantMail is how a tenant's emails and webhooks go out.
type TenantMail struct {
	SenderName string `json:"senderName"`
	ReplyTo    string `json:"replyTo"`
	OwnServer  bool   `json:"ownServer"`
	// Server is the tenant's own, kept while the platform's is used.
	Server  TenantMailServer       `json:"server"`
	Wording map[string]MailWording `json:"wording"`
	// SigningKey says webhooks are signed; the key is shown once, when made.
	SigningKey bool `json:"signingKey"`
	// PlatformMail says the platform has a mail server to send through.
	PlatformMail bool `json:"platformMail"`
	// Domains are the verified email domains ReplyTo may use.
	Domains []string `json:"domains"`
	Version int      `json:"version"`
}

// TenantMailInput changes it. An empty password keeps the stored one.
type TenantMailInput struct {
	SenderName string                 `json:"senderName"`
	ReplyTo    string                 `json:"replyTo"`
	OwnServer  bool                   `json:"ownServer"`
	Server     TenantMailServer       `json:"server"`
	Wording    map[string]MailWording `json:"wording"`
	Version    int                    `json:"version"`
}

// WebhookKey is a new signing key, shown this once.
type WebhookKey struct {
	Key string `json:"key"`
}

// Sender is what the alerts module puts on a tenant's messages, and the
// tenant's own mail server when it uses one.
type Sender struct {
	Slug, Name, Key   string
	FromName, ReplyTo string
	Subject, Opening  string
	Footer, Accent    string
	Logo              []byte
	Server            *TenantMailServer
}

type mailRow struct {
	TenantMail
	password, key string
}

func (m *Module) mailOf(ctx context.Context, q querier, id tenant.ID) (mailRow, error) {
	r := mailRow{TenantMail: TenantMail{Wording: map[string]MailWording{}, Domains: []string{}, Server: TenantMailServer{Port: 587, Security: "starttls"}}}
	var wording []byte
	err := q.QueryRow(ctx, `SELECT sender_name,reply_to,own_server,host,port,security,username,password,from_address,wording,webhook_key,version FROM tenant_mail WHERE tenant_id=$1`, int64(id)).Scan(
		&r.SenderName, &r.ReplyTo, &r.OwnServer, &r.Server.Host, &r.Server.Port, &r.Server.Security, &r.Server.Username, &r.password, &r.Server.From, &wording, &r.key, &r.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.Server.PasswordSet, r.SigningKey = r.password != "", r.key != ""
	return r, json.Unmarshal(wording, &r.Wording)
}

func (m *Module) mailDomains(ctx context.Context, id tenant.ID) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT domain FROM tenant_email_domains WHERE tenant_id=$1 AND verified_at IS NOT NULL ORDER BY domain`, int64(id))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, err
}

// Sender is how tenant id's messages of a kind look. A tenant whose Email
// or Branding section the platform withheld has the standard ones.
func (m *Module) Sender(ctx context.Context, id tenant.ID, kind string) (Sender, error) {
	ctx = tenant.AsPlatform(ctx)
	var s Sender
	if err := m.DB.QueryRow(ctx, `SELECT slug,name FROM tenants WHERE id=$1`, int64(id)).Scan(&s.Slug, &s.Name); err != nil {
		return s, err
	}
	withheld, err := withheldSections(ctx, m.DB, id)
	if err != nil {
		return s, err
	}
	var row mailRow
	if !containsString(withheld, "tenant/email") {
		if row, err = m.mailOf(ctx, m.DB, id); err != nil {
			return s, err
		}
	}
	s.FromName, s.ReplyTo = row.SenderName, row.ReplyTo
	if s.FromName == "" {
		s.FromName = s.Name
	}
	w := row.Wording[kind]
	s.Subject, s.Opening = w.Subject, w.Opening
	s.Footer = "Sent by " + s.Name + " through " + edition.Product() + "."
	if row.key != "" {
		if s.Key, err = m.OpenFor(ctx, id, webhookSeal, id.String(), row.key); err != nil {
			return s, errors.New("Could not read the tenant's signing key")
		}
	}
	if row.OwnServer {
		server := row.Server
		if row.password != "" {
			if server.Password, err = m.OpenFor(ctx, id, mailSeal, id.String(), row.password); err != nil {
				return s, errors.New("Could not read the tenant's mail password")
			}
		}
		s.Server = &server
	} else {
		s.FromName += " via " + edition.Product()
	}
	if !containsString(withheld, "tenant/branding") {
		b, err := readBrand(ctx, m.DB, id)
		if err != nil {
			return s, err
		}
		s.Accent = b.AccentLight
		if b.Logo {
			if s.Logo, err = m.BrandImage(ctx, id, "logo"); err != nil {
				return s, err
			}
		}
	}
	return s, nil
}

// sendMail sends one email as tenant id.
func (m *Module) sendMail(ctx context.Context, id tenant.ID, kind, to, subject, body string, words map[string]string) error {
	if m.SendAs == nil {
		return errors.New("Email is not available")
	}
	s, err := m.Sender(ctx, id, kind)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, mailTime)
	defer cancel()
	return m.SendAs(ctx, s, id, to, subject, body, words)
}

// ReachMail refuses a tenant's mail server that is not one of its allowed
// outgoing addresses. What an address may be is the dialer's to check.
func (m *Module) ReachMail(ctx context.Context, id tenant.ID, host string) error {
	hosts, err := m.EgressHosts(ctx, id)
	if err != nil {
		return err
	}
	if !netguard.HostAllowed(hosts, host) {
		return netguard.ErrHost
	}
	return nil
}

func (m *Module) shownMail(ctx context.Context, id tenant.ID) (TenantMail, error) {
	r, err := m.mailOf(ctx, m.DB, id)
	if err == nil {
		r.Domains, err = m.mailDomains(ctx, id)
	}
	r.PlatformMail = m.HasMail != nil && m.HasMail(ctx)
	return r.TenantMail, err
}

// GetMail shows a tenant's email settings to its Owners and Admins.
func (m *Module) GetMail(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	out, err := m.shownMail(r.Context(), a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the email settings")
		return
	}
	platform.JSON(w, 200, out)
}

// bareAddress is an email address alone, without a name.
func bareAddress(s string) (string, bool) {
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil || a.Name != "" || len(a.Address) > 254 || !strings.Contains(a.Address, "@") {
		return "", false
	}
	return a.Address, true
}

// cleanWording checks a tenant's own words; a kind without any is left out.
func cleanWording(in map[string]MailWording) (map[string]MailWording, string) {
	out := map[string]MailWording{}
	for kind, w := range in {
		k, known := mailKinds[kind]
		if !known {
			return nil, "Unknown email " + kind
		}
		subject, ok := cleanText(w.Subject, 150)
		if !ok {
			return nil, "Use a subject of at most 150 characters on one line"
		}
		opening := strings.TrimSpace(strings.ReplaceAll(w.Opening, "\r\n", "\n"))
		if len([]rune(opening)) > 1000 || strings.IndexFunc(opening, func(c rune) bool { return unicode.IsControl(c) && c != '\n' }) >= 0 {
			return nil, "Use an opening of at most 1,000 characters"
		}
		for _, text := range []string{subject, opening} {
			for rest := text; ; {
				_, after, found := strings.Cut(rest, "{")
				if !found {
					break
				}
				word, tail, closed := strings.Cut(after, "}")
				if !closed || !slices.Contains(k.words, word) {
					return nil, "This email knows {" + strings.Join(k.words, "} and {") + "}"
				}
				rest = tail
			}
		}
		if subject != "" || opening != "" {
			out[kind] = MailWording{Subject: subject, Opening: opening}
		}
	}
	return out, ""
}

// PutMail changes them.
func (m *Module) PutMail(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var in TenantMailInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	name, ok := cleanText(in.SenderName, 60)
	if !ok || strings.ContainsAny(name, `<>@"`) {
		platform.Error(w, 400, "Use a sender name of at most 60 characters, without an address")
		return
	}
	if in.ReplyTo != "" {
		addr, ok := bareAddress(in.ReplyTo)
		if !ok {
			platform.Error(w, 400, "Enter one email address for replies")
			return
		}
		domains, err := m.mailDomains(ctx, a.Tenant)
		if err != nil {
			platform.Error(w, 500, "Could not save the email settings")
			return
		}
		if !slices.Contains(domains, strings.ToLower(addr[strings.LastIndexByte(addr, '@')+1:])) {
			platform.Error(w, 400, "Replies can go to an address in an email domain you verified on the Sign-In page")
			return
		}
		in.ReplyTo = addr
	}
	wording, problem := cleanWording(in.Wording)
	s := in.Server
	s.Host, s.Username = strings.ToLower(strings.TrimSpace(s.Host)), strings.TrimSpace(s.Username)
	if s.Port == 0 {
		s.Port = 587
	}
	if s.Security == "" {
		s.Security = "starttls"
	}
	if s.From != "" && problem == "" {
		if s.From, ok = bareAddress(s.From); !ok {
			problem = "Enter one email address to send from"
		}
	}
	switch {
	case problem != "":
	case s.Security != "starttls" && s.Security != "tls":
		problem = "Your mail server must use STARTTLS or TLS"
	case s.Port < 1 || s.Port > 65535:
		problem = "Enter a port from 1 to 65535"
	case s.Host != "" && !validMailHost(s.Host):
		problem = "Enter your mail server's name, such as smtp.example.com"
	case len(s.Username) > 254 || len(s.Password) > 1024 || strings.ContainsAny(s.Username+s.Password, "\r\n\x00"):
		problem = "Check the user name and password"
	case in.OwnServer && (s.Host == "" || s.From == ""):
		problem = "Your own mail server needs its name and the address to send from"
	}
	if problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	if in.OwnServer {
		if err := m.ReachMail(ctx, a.Tenant, s.Host); errors.Is(err, netguard.ErrHost) {
			platform.Error(w, 400, "The platform does not allow this tenant to connect to "+s.Host)
			return
		} else if err != nil {
			platform.Error(w, 500, "Could not save the email settings")
			return
		}
	}
	sealed := ""
	if s.Password != "" {
		var err error
		if m.SealFor == nil {
			err = errors.New("no vault")
		} else {
			sealed, err = m.SealFor(ctx, a.Tenant, mailSeal, a.Tenant.String(), s.Password)
		}
		if err != nil {
			platform.Error(w, 500, "Could not store the password")
			return
		}
	}
	words, _ := json.Marshal(wording)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_mail(tenant_id,version) VALUES($1,0) ON CONFLICT DO NOTHING`, int64(a.Tenant)); err != nil {
			return err
		}
		// A stored password never goes to another server or account.
		tag, err := tx.Exec(ctx, `UPDATE tenant_mail SET sender_name=$2,reply_to=$3,own_server=$4,host=$5,port=$6,security=$7,username=$8,from_address=$9,wording=$10,
 password=CASE WHEN $11<>'' THEN $11 WHEN $8='' OR host<>$5 OR port<>$6 OR username<>$8 THEN '' ELSE password END,
 version=version+1,updated_at=now(),updated_by=$12 WHERE tenant_id=$1 AND version=$13`,
			int64(a.Tenant), name, in.ReplyTo, in.OwnServer, s.Host, s.Port, s.Security, s.Username, s.From, words, sealed, platform.CurrentUser(r).Username, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			return refusal{409, "The email settings changed since you opened them; reload and try again"}
		}
		if err != nil {
			return err
		}
		return entry(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.mail.update", a.Tenant.String(), "success", map[string]any{"ownServer": in.OwnServer, "host": s.Host, "from": s.From, "replyTo": in.ReplyTo}))
	})
	if err != nil {
		var refused refusal
		if errors.As(err, &refused) {
			platform.Error(w, refused.status, refused.text)
			return
		}
		platform.Error(w, 500, "Could not save the email settings")
		return
	}
	m.GetMail(w, r)
}

func validMailHost(h string) bool {
	return net.ParseIP(h) != nil || len(h) <= 253 && strings.Contains(h, ".") && egressHost.MatchString(h) && !strings.HasPrefix(h, "*")
}

// PostWebhookKey makes a new key for the tenant's webhooks and shows it.
func (m *Module) PostWebhookKey(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	key := "wmiwh_" + base64.RawURLEncoding.EncodeToString(raw)
	if m.SealFor == nil {
		platform.Error(w, 503, "Secrets are unavailable")
		return
	}
	sealed, err := m.SealFor(ctx, a.Tenant, webhookSeal, a.Tenant.String(), key)
	if err == nil {
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO tenant_mail(tenant_id,webhook_key,version) VALUES($1,$2,0) ON CONFLICT(tenant_id) DO UPDATE SET webhook_key=$2`, int64(a.Tenant), sealed); err != nil {
				return err
			}
			return entry(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.webhook-key.create", a.Tenant.String(), "success", nil))
		})
	}
	if err != nil {
		platform.Error(w, 500, "Could not make a signing key")
		return
	}
	platform.JSON(w, 201, WebhookKey{Key: key})
}

// TestMail sends one kind of email to the address of the person who asks.
func (m *Module) TestMail(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	var in struct {
		Kind string `json:"kind"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if _, known := mailKinds[in.Kind]; !known {
		platform.Error(w, 400, "kind is invitation or page")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("tenant-mail:"+a.Tenant.String()) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var to string
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(email,'') FROM users WHERE id::text=$1`, u.ID).Scan(&to); err != nil || to == "" {
		platform.Error(w, 409, "Add an email address to your account first")
		return
	}
	var err error
	if in.Kind == "invitation" {
		err = m.mailInvitation(ctx, a.Tenant, to, u.Username, "This is a test: it invites nobody.", "")
	} else {
		err = m.sendMail(ctx, a.Tenant, "page", to, "SEV-3: Test page", "This is a test page. Nothing is wrong.", nil)
	}
	if err != nil {
		slog.Warn("tenant test email", "tenant", int64(a.Tenant), "error", err)
		platform.Error(w, 502, "Sending failed: "+clipText(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, map[string]string{"to": to})
}

// mailInvitation emails an invitation's link.
func (m *Module) mailInvitation(ctx context.Context, id tenant.ID, to, inviter, note, link string) error {
	var name string
	if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT name FROM tenants WHERE id=$1`, int64(id)).Scan(&name); err != nil {
		return err
	}
	body := inviter + " invited you to " + name + "."
	if note != "" {
		body += "\n\n" + note
	}
	if link != "" {
		body += "\n\nOpen this link to join. It works once:\n" + link + "\n\nIf you did not expect this, ignore this email."
	}
	return m.sendMail(ctx, id, "invitation", to, "You are invited to "+name, body, map[string]string{"inviter": inviter})
}

// mayMailInvitation checks, before an invitation is made, that it can be
// emailed: a public address to link to, and the day's limit.
func (m *Module) mayMailInvitation(ctx context.Context, tx pgx.Tx, id tenant.ID) error {
	if m.SendAs == nil || m.PublicURL == nil || m.PublicURL(ctx) == "" {
		return refusal{409, "Invitations cannot be emailed: the platform's public address is not set. Leave the email out and send the link yourself."}
	}
	row, err := m.mailOf(ctx, tx, id)
	if err != nil {
		return err
	}
	if !row.OwnServer && (m.HasMail == nil || !m.HasMail(ctx)) {
		return refusal{409, "Invitations cannot be emailed: no mail server is set up. Leave the email out and send the link yourself."}
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_invitations WHERE tenant_id=$1 AND email<>'' AND created_at>now()-interval '1 day'`, int64(id)).Scan(&n); err != nil {
		return err
	}
	if n >= invitationMails {
		return refusal{429, fmt.Sprintf("This tenant emailed %d invitations in the last day, the most allowed. Leave the email out and send the link yourself.", n)}
	}
	return nil
}
