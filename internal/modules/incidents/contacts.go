package incidents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
	"wemanageit/internal/webpush"
)

// ContactMethod is one of a person's own destinations for pages. Its
// destination is write-only: only a hint is ever returned.
type ContactMethod struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Label      string            `json:"label"`
	Hint       string            `json:"hint"`
	Verified   bool              `json:"verified"`
	VerifiedAt *time.Time        `json:"verifiedAt"`
	LastResult string            `json:"lastResult"`
	LastSentAt *time.Time        `json:"lastSentAt"`
	Fields     map[string]string `json:"fields,omitempty"`
	Version    int               `json:"version"`
}

// contactKinds are the kinds a person may page themselves with. email and
// sms hold only an address or number and go out through a paging
// provider; the others hold the person's own destination.
var contactKinds = []string{"email", "sms", "ntfy", "gotify", "pushover", "slack", "discord", "teams", "telegram", "matrix", "apprise", "webhook"}

// builtinContact are the contact kinds that use the alerts module's own
// Destination fields rather than a registered kind's Fields.
var builtinContact = map[string][]string{"ntfy": {"url", "token"}, "gotify": {"url", "token"}, "slack": {"url"}, "discord": {"url"}, "telegram": {"token", "chatId"}, "webhook": {"url", "secret"},
	// Apprise: an Apprise API address (/notify/<key>, or /notify with the
	// person's own Apprise URLs in targets), and optionally a tag.
	"apprise": {"url", "targets", "tag"}}

var phone = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

func (m *Module) registerContacts(private *http.ServeMux) {
	private.HandleFunc("GET /api/me/contact-methods", personal(m.listContacts))
	private.HandleFunc("POST /api/me/contact-methods", personal(m.saveContact))
	private.HandleFunc("PUT /api/me/contact-methods/{id}", personal(m.saveContact))
	private.HandleFunc("DELETE /api/me/contact-methods/{id}", personal(m.deleteContact))
	private.HandleFunc("POST /api/me/contact-methods/{id}/verify", personal(m.verifyContact))
	private.HandleFunc("POST /api/me/contact-methods/{id}/test", personal(m.testContact))
	private.HandleFunc("GET /api/me/notification-rules", personal(m.getRules))
	private.HandleFunc("PUT /api/me/notification-rules", personal(m.putRules))
	private.HandleFunc("GET /api/users/{id}/contact-summary", m.contactSummary)
}

// destinationOf turns a contact method's fields into an alerts
// destination of its kind.
func destinationOf(kind string, f map[string]string) alerts.Destination {
	d := alerts.Destination{}
	if keys, ok := builtinContact[kind]; ok {
		for _, k := range keys {
			switch k {
			case "url":
				d.URL = f["url"]
			case "token":
				d.Token = f["token"]
			case "chatId":
				d.ChatID = f["chatId"]
			case "secret":
				d.Secret = f["secret"]
			case "targets":
				d.Targets = f["targets"]
			case "tag":
				d.Tag = f["tag"]
			}
		}
		return d
	}
	d.Fields = map[string]string{}
	for k, v := range f {
		d.Fields[k] = v
	}
	return d
}

// hintOf is what the person sees of a stored destination.
func hintOf(kind string, f map[string]string) string {
	switch kind {
	case "email":
		a := f["address"]
		if at := strings.IndexByte(a, '@'); at > 1 {
			return a[:1] + "…" + a[at:]
		}
		return "…"
	case "sms":
		n := f["number"]
		if len(n) > 4 {
			return "… " + n[len(n)-4:]
		}
		return "…"
	}
	for _, key := range []string{"url", "webhookUrl", "homeserver"} {
		if u, err := url.Parse(f[key]); err == nil && u.Host != "" {
			return u.Host + "/…"
		}
	}
	if f["chatId"] != "" {
		return "chat " + f["chatId"]
	}
	return kind
}

// checkContact validates a contact method and checks its addresses
// against the SSRF guard: no private or metadata addresses unless an
// administrator allowed the host.
func (m *Module) checkContact(ctx context.Context, kind string, f map[string]string) error {
	ctx = home(ctx)
	if kind == alerts.WebPush {
		return errors.New("turn push notifications on in the browser that is to get them")
	}
	if !slices.Contains(contactKinds, kind) {
		return errors.New("kind must be one of " + strings.Join(contactKinds, ", "))
	}
	switch kind {
	case "email":
		a, err := mail.ParseAddress(f["address"])
		if err != nil || a.Address != f["address"] || len(f) != 1 {
			return errors.New("an email method needs one address")
		}
		return nil
	case "sms":
		if !phone.MatchString(f["number"]) || len(f) != 1 {
			return errors.New("an SMS method needs one number in international form, such as +447700900123")
		}
		return nil
	}
	if keys, ok := builtinContact[kind]; ok {
		for k := range f {
			if !slices.Contains(keys, k) {
				return fmt.Errorf("%s has no setting %q", kind, k)
			}
		}
	}
	if err := alerts.ValidateDestination(kind, destinationOf(kind, f)); err != nil {
		return err
	}
	for k, v := range f {
		if kind == "apprise" && k == "targets" {
			continue
		}
		if u, err := url.Parse(v); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			if err := m.guardHost(ctx, u.Hostname()); err != nil {
				return err
			}
		}
	}
	if kind == "apprise" {
		return m.guardTargets(ctx, f["targets"])
	}
	return nil
}

// guardHost refuses hosts that resolve to private, loopback, link-local or
// metadata addresses, unless an administrator listed the host.
func (m *Module) guardHost(ctx context.Context, host string) error {
	if err := m.allowed(ctx, host); err != nil {
		return err
	}
	s, err := m.settings(ctx, m.DB)
	if err == nil && slices.Contains(s.PrivateHosts, strings.ToLower(host)) {
		return nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("could not resolve %s", host)
	}
	for _, a := range addrs {
		if probe.IsMetadata(a) || probe.IsPrivate(a) {
			return fmt.Errorf("%s is a private address; an administrator can allow it in Incident settings", host)
		}
	}
	return nil
}

// GuardHost is guardHost for the push module.
func (m *Module) GuardHost(ctx context.Context, host string) error { return m.guardHost(ctx, host) }

// Client is pageClient for the push module, which sends to addresses
// browsers give.
func (m *Module) Client(ctx context.Context) *http.Client { return m.pageClient(ctx) }

// pageClient sends pages: every connection is checked against the
// address it actually reaches, after name resolution.
func (m *Module) pageClient(ctx context.Context) *http.Client {
	allowed := map[string]bool{}
	if s, err := m.settings(ctx, m.DB); err == nil {
		for _, h := range s.PrivateHosts {
			allowed[strings.ToLower(h)] = true
		}
	}
	dialer := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second})
	transport := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 4,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(address)
			if err := m.allowed(ctx, host); err != nil {
				return nil, err
			}
			d := *dialer
			if !allowed[strings.ToLower(host)] {
				d.Control = func(_, addr string, _ syscall.RawConn) error {
					h, _, err := net.SplitHostPort(addr)
					if err != nil {
						return err
					}
					ip, err := netip.ParseAddr(h)
					if err != nil {
						return err
					}
					if probe.IsMetadata(ip) || probe.IsPrivate(ip) {
						return errors.New("private address blocked")
					}
					return nil
				}
			}
			return d.DialContext(ctx, network, address)
		}}
	return &http.Client{Timeout: 20 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (m *Module) sealContact(userID string, f map[string]string) string {
	raw, _ := json.Marshal(f)
	return m.Vault.SealFor("incidents.contact", userID, string(raw))
}

func (m *Module) openContact(userID, sealed string) (map[string]string, error) {
	plain, _, err := m.Vault.OpenFor("incidents.contact", userID, sealed)
	if err != nil {
		return nil, err
	}
	f := map[string]string{}
	return f, json.Unmarshal([]byte(plain), &f)
}

const contactColumns = `id::text,kind,label,hint,verified_at,last_result,last_sent_at,version`

func scanContact(row interface{ Scan(...any) error }) (ContactMethod, error) {
	var c ContactMethod
	err := row.Scan(&c.ID, &c.Kind, &c.Label, &c.Hint, &c.VerifiedAt, &c.LastResult, &c.LastSentAt, &c.Version)
	c.Verified = c.VerifiedAt != nil
	return c, err
}

func (m *Module) listContacts(w http.ResponseWriter, r *http.Request) {
	m.listContactsOf(w, r, userOwner(r))
}

func (m *Module) listContactsOf(w http.ResponseWriter, r *http.Request, o owner) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+contactColumns+` FROM contact_methods WHERE `+o.col+`::text=$1 ORDER BY created_at`, o.id)
	if err != nil {
		platform.Error(w, 500, "Could not load the contact methods")
		return
	}
	defer rows.Close()
	out := []ContactMethod{}
	for rows.Next() {
		if c, err := scanContact(rows); err == nil {
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
}

// ContactMethodInput adds or changes a contact method; empty secret fields
// keep the stored ones.
type ContactMethodInput struct {
	Kind    string            `json:"kind"`
	Label   string            `json:"label"`
	Fields  map[string]string `json:"fields"`
	Version int               `json:"version"`
}

func (m *Module) saveContact(w http.ResponseWriter, r *http.Request) {
	m.saveContactOf(w, r, userOwner(r), r.PathValue("id"))
}

func (m *Module) saveContactOf(w http.ResponseWriter, r *http.Request, o owner, id string) {
	var in ContactMethodInput
	if !platform.Decode(w, r, &in) {
		return
	}
	creating := id == ""
	ctx := r.Context()
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" || len(in.Label) > 60 {
		platform.Error(w, 400, "A label is 1–60 characters")
		return
	}
	if in.Fields == nil {
		in.Fields = map[string]string{}
	}
	var old map[string]string
	changed := true
	if id != "" {
		var sealed, kind string
		var version int
		if err := m.DB.QueryRow(ctx, `SELECT kind,destination,version FROM contact_methods WHERE id::text=$1 AND `+o.col+`::text=$2`, id, o.id).Scan(&kind, &sealed, &version); err != nil {
			platform.Error(w, 404, "Contact method not found")
			return
		}
		if version != in.Version {
			platform.Error(w, 409, "The contact method changed since you loaded it")
			return
		}
		if kind == alerts.WebPush {
			platform.Error(w, 400, "Change this device under Push Notifications")
			return
		}
		if in.Kind == "" {
			in.Kind = kind
		}
		if in.Kind != kind {
			platform.Error(w, 400, "A contact method's kind cannot change; add a new one")
			return
		}
		var err error
		if old, err = m.openContact(o.id, sealed); err != nil {
			platform.Error(w, 500, "Could not read the stored contact method")
			return
		}
		merged := map[string]string{}
		for k, v := range old {
			merged[k] = v
		}
		changed = false
		for k, v := range in.Fields {
			if v != "" && v != old[k] {
				merged[k] = v
				changed = true
			}
		}
		in.Fields = merged
	}
	if err := m.checkContact(ctx, in.Kind, in.Fields); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	hint := hintOf(in.Kind, in.Fields)
	sealed := m.sealContact(o.id, in.Fields)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if id == "" {
			var n int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM contact_methods WHERE `+o.col+`::text=$1 AND kind<>$2`, o.id, alerts.WebPush).Scan(&n); err != nil {
				return err
			}
			if n >= 10 {
				return httpError{400, "At most 10 contact methods"}
			}
			id = newID()
			_, err = tx.Exec(ctx, `INSERT INTO contact_methods(id,`+o.col+`,kind,label,destination,hint) VALUES($1,$2,$3,$4,$5,$6)`, id, o.id, in.Kind, in.Label, sealed, hint)
		} else {
			// A changed destination needs verifying again.
			_, err = tx.Exec(ctx, `UPDATE contact_methods SET label=$3,destination=$4,hint=$5,verified_at=CASE WHEN $6 THEN NULL ELSE verified_at END,version=version+1 WHERE id::text=$1 AND `+o.col+`::text=$2`,
				id, o.id, in.Label, sealed, hint, changed)
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, o.audit+".save", id, "success", nil, map[string]any{"kind": in.Kind, "label": in.Label, "hint": hint})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	c, _ := scanContact(m.DB.QueryRow(ctx, `SELECT `+contactColumns+` FROM contact_methods WHERE id::text=$1`, id))
	status := 200
	if creating {
		status = 201
	}
	platform.JSON(w, status, c)
}

func (m *Module) deleteContact(w http.ResponseWriter, r *http.Request) {
	m.deleteContactOf(w, r, userOwner(r), r.PathValue("id"))
}

func (m *Module) deleteContactOf(w http.ResponseWriter, r *http.Request, o owner, id string) {
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var verified bool
		if err := tx.QueryRow(ctx, `SELECT verified_at IS NOT NULL FROM contact_methods WHERE id::text=$1 AND `+o.col+`::text=$2`, id, o.id).Scan(&verified); err != nil {
			return httpError{404, "Contact method not found"}
		}
		if o.col == "user_id" && verified {
			if err := m.lastMethod(ctx, tx, o.id, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM contact_methods WHERE id::text=$1`, id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, o.audit+".delete", id, "success", nil, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) onSchedule(ctx context.Context, q querier, userID string) bool {
	var yes bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM oncall_layers WHERE $1::uuid=ANY(participants) AND (ends IS NULL OR ends>now()))`, userID).Scan(&yes)
	return yes
}

// VerifyInput is the code sent to an email address or phone.
type VerifyInput struct {
	Code string `json:"code"`
}

func (m *Module) verifyContact(w http.ResponseWriter, r *http.Request) {
	m.verifyContactOf(w, r, userOwner(r), r.PathValue("id"))
}

func (m *Module) verifyContactOf(w http.ResponseWriter, r *http.Request, o owner, id string) {
	var in VerifyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var digest []byte
	var expires *time.Time
	var attempts int
	if err := m.DB.QueryRow(ctx, `SELECT verify_digest,verify_expires,verify_attempts FROM contact_methods WHERE id::text=$1 AND `+o.col+`::text=$2`, id, o.id).Scan(&digest, &expires, &attempts); err != nil {
		platform.Error(w, 404, "Contact method not found")
		return
	}
	if len(digest) == 0 || expires == nil || m.now().After(*expires) || attempts >= 5 {
		platform.Error(w, 409, "Send a new code first (Test)")
		return
	}
	sum := sha256.Sum256([]byte(id + ":" + strings.TrimSpace(in.Code)))
	if subtle.ConstantTimeCompare(sum[:], digest) != 1 {
		_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET verify_attempts=verify_attempts+1 WHERE id::text=$1`, id)
		platform.Error(w, 400, "That code is not right")
		return
	}
	_, err := m.DB.Exec(ctx, `UPDATE contact_methods SET verified_at=now(),verify_digest=NULL,verify_expires=NULL,verify_attempts=0 WHERE id::text=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not verify")
		return
	}
	m.audit(r, o.audit+".verify", id, "success")
	c, _ := scanContact(m.DB.QueryRow(ctx, `SELECT `+contactColumns+` FROM contact_methods WHERE id::text=$1`, id))
	platform.JSON(w, 200, c)
}

// TestResult is the outcome of a test page.
type TestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	// CodeSent says a verification code went out (email and SMS).
	CodeSent bool `json:"codeSent"`
}

func (m *Module) testContact(w http.ResponseWriter, r *http.Request) {
	m.testContactOf(w, r, userOwner(r), r.PathValue("id"))
}

func (m *Module) testContactOf(w http.ResponseWriter, r *http.Request, o owner, id string) {
	ctx := r.Context()
	var kind, sealed string
	if err := m.DB.QueryRow(ctx, `SELECT kind,destination FROM contact_methods WHERE id::text=$1 AND `+o.col+`::text=$2`, id, o.id).Scan(&kind, &sealed); err != nil {
		platform.Error(w, 404, "Contact method not found")
		return
	}
	var recent int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM incident_contact_tests WHERE `+o.col+`::text=$1 AND contact_method_id IS NOT NULL AND at>now()-interval '1 hour'`, o.id).Scan(&recent)
	if recent >= 5 {
		platform.Error(w, 429, "At most 5 tests an hour")
		return
	}
	f, err := m.openContact(o.id, sealed)
	if err != nil {
		platform.Error(w, 500, "Could not read the stored contact method")
		return
	}
	n := alerts.Notification{Event: "test", Alert: alerts.Alert{Title: "WeManageIt test page", Level: "info", Message: "This is how incident pages reach you.", StartedAt: m.now(), Details: map[string]string{}}}
	out := TestResult{}
	if kind == "email" || kind == "sms" {
		code, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
		text := fmt.Sprintf("%06d", code.Int64())
		sum := sha256.Sum256([]byte(id + ":" + text))
		n.Alert.Title = "WeManageIt verification code: " + text
		n.Alert.Message = o.codeHelp
		if _, err = m.DB.Exec(ctx, `UPDATE contact_methods SET verify_digest=$2,verify_expires=now()+interval '15 minutes',verify_attempts=0 WHERE id::text=$1`, id, sum[:]); err != nil {
			platform.Error(w, 500, "Could not send a code")
			return
		}
		out.CodeSent = true
	}
	err = m.sendContact(ctx, o.id, "", kind, f, n)
	if err == nil {
		out.OK, out.Message = true, "Sent"
		if kind != "email" && kind != "sms" {
			_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET verified_at=COALESCE(verified_at,now()),last_result='sent',last_sent_at=now() WHERE id::text=$1`, id)
		}
	} else {
		out.Message = scrub(err.Error())
		_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET last_result=$2 WHERE id::text=$1`, id, out.Message)
	}
	_ = m.recordTest(ctx, o, id)
	m.audit(r, o.audit+".test", id, map[bool]string{true: "success", false: "failed"}[out.OK])
	platform.JSON(w, 200, out)
}

// recordTest keeps a count of tests for the rate limit.
func (m *Module) recordTest(ctx context.Context, o owner, contact string) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO incident_contact_tests(`+o.col+`,contact_method_id) VALUES($1,$2)`, o.id, contact)
	return err
}

// scrub drops addresses and tokens from an error before it is stored:
// URLs of any scheme (Apprise's matrix://, signal:// … carry credentials),
// email addresses and phone numbers.
var addressLike = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]{1,31}://\S+|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+|\+?[0-9]{7,15})`)

func scrub(s string) string {
	s = addressLike.ReplaceAllString(s, "[address]")
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// sendContact delivers one notification to a person's contact method:
// email and SMS through the paging provider that applies, others to their
// own destination, always through the guarded client.
func (m *Module) sendContact(ctx context.Context, userID, incidentID, kind string, f map[string]string, n alerts.Notification) error {
	ctx = home(ctx)
	if kind == alerts.WebPush {
		if m.Push == nil {
			return errPermanent
		}
		err := m.Push(ctx, userID, f["device"], n)
		var refused webpush.StatusError
		if errors.Is(err, webpush.ErrGone) || (errors.As(err, &refused) && refused.Permanent()) {
			return fmt.Errorf("%w: %w", err, errPermanent)
		}
		return err
	}
	if inTenant(ctx) && m.AsTenant != nil {
		ctx = m.AsTenant(ctx)
	}
	client := m.pageClient(ctx)
	if kind == "email" || kind == "sms" {
		p, err := m.providerFor(ctx, incidentID, kind)
		if err != nil {
			return err
		}
		recipient := f["address"]
		if kind == "sms" {
			recipient = f["number"]
		}
		if err := m.allowedProvider(ctx, p); err != nil {
			return err
		}
		d := p.destination
		if p.Kind == "email" {
			d.To = []string{recipient}
		} else {
			if d.Fields == nil {
				d.Fields = map[string]string{}
			}
			d.Fields["to"] = recipient
		}
		if p.ID == "" {
			if inTenant(ctx) && m.TenantMail != nil {
				return m.TenantMail(ctx, recipient, n.Alert.Title, bodyOf(n))
			}
			// The instance's mail settings (as password resets use).
			if m.SendMail == nil {
				return errors.New("no email provider is set up")
			}
			return m.SendMail(ctx, recipient, n.Alert.Title, bodyOf(n))
		}
		err = alerts.Send(m.providerContext(ctx, p), client, alerts.Alerter{Name: p.Name, Kind: p.Kind, Destination: d}, n)
		m.providerResult(ctx, p.ID, err)
		return err
	}
	if kind == "apprise" {
		// The Apprise API connects to these hosts itself, beyond the guarded
		// client: check them again now, not only when saved, so a name that
		// has since moved to a private address is refused (audit 2026-11
		// L-12; Apprise still resolves on its own, so this narrows the
		// window rather than closing it).
		if err := m.guardTargets(ctx, f["targets"]); err != nil {
			return err
		}
	}
	return alerts.Send(ctx, client, alerts.Alerter{Name: "contact", Kind: kind, Destination: destinationOf(kind, f)}, n)
}

func bodyOf(n alerts.Notification) string {
	lines := []string{}
	if n.Alert.Message != "" {
		lines = append(lines, n.Alert.Message)
	}
	lines = append(lines, alerts.ChangeLines(n.Changes)...)
	for _, l := range n.Links {
		lines = append(lines, l.Label+": "+l.URL)
	}
	return strings.Join(lines, "\n")
}

// NotificationRules are a person's rules for each urgency.
type NotificationRules struct {
	High []NotificationRule `json:"high"`
	Low  []NotificationRule `json:"low"`
}

// NotificationRule pages a contact method after a delay.
type NotificationRule struct {
	DelayMinutes    int    `json:"delayMinutes"`
	ContactMethodID string `json:"contactMethodId"`
}

func (m *Module) getRules(w http.ResponseWriter, r *http.Request) {
	out := NotificationRules{High: []NotificationRule{}, Low: []NotificationRule{}}
	rows, err := m.DB.Query(r.Context(), `SELECT urgency,delay_minutes,contact_method_id::text FROM notification_rules WHERE user_id::text=$1 ORDER BY urgency,delay_minutes`, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load your rules")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var urgency string
		var x NotificationRule
		if rows.Scan(&urgency, &x.DelayMinutes, &x.ContactMethodID) == nil {
			if urgency == "high" {
				out.High = append(out.High, x)
			} else {
				out.Low = append(out.Low, x)
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) putRules(w http.ResponseWriter, r *http.Request) {
	var in NotificationRules
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	ctx := r.Context()
	if len(in.High)+len(in.Low) > 20 {
		platform.Error(w, 400, "At most 20 rules")
		return
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		verifiedNow := false
		for _, x := range append(append([]NotificationRule{}, in.High...), in.Low...) {
			var verified bool
			if err := tx.QueryRow(ctx, `SELECT verified_at IS NOT NULL FROM contact_methods WHERE id::text=$1 AND user_id::text=$2`, x.ContactMethodID, u.ID).Scan(&verified); err != nil {
				return httpError{400, "Rules name your own contact methods"}
			}
			if x.DelayMinutes < 0 || x.DelayMinutes > 120 {
				return httpError{400, "delayMinutes is 0–120"}
			}
			_ = verified
		}
		for _, x := range in.High {
			var verified bool
			_ = tx.QueryRow(ctx, `SELECT verified_at IS NOT NULL FROM contact_methods WHERE id::text=$1`, x.ContactMethodID).Scan(&verified)
			verifiedNow = verifiedNow || (verified && x.DelayMinutes == 0)
		}
		if !verifiedNow && m.onSchedule(ctx, tx, u.ID) {
			return httpError{400, "You are on an on-call schedule: high urgency needs a verified method at 0 minutes"}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notification_rules WHERE user_id::text=$1`, u.ID); err != nil {
			return err
		}
		for urgency, list := range map[string][]NotificationRule{"high": in.High, "low": in.Low} {
			for _, x := range list {
				if _, err := tx.Exec(ctx, `INSERT INTO notification_rules(id,user_id,urgency,delay_minutes,contact_method_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, newID(), u.ID, urgency, x.DelayMinutes, x.ContactMethodID); err != nil {
					return err
				}
			}
		}
		return platform.AuditTx(ctx, tx, r, "incident.notification_rules", u.ID, "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	m.getRules(w, r)
}

// ContactSummary says whether a person can be paged, without addresses.
type ContactSummary struct {
	Methods []ContactMethod `json:"methods"`
	Rules   int             `json:"rules"`
}

func (m *Module) contactSummary(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+contactColumns+` FROM contact_methods WHERE user_id::text=$1 ORDER BY created_at`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load contact methods")
		return
	}
	out := ContactSummary{Methods: []ContactMethod{}}
	for rows.Next() {
		if c, err := scanContact(rows); err == nil {
			c.Hint = ""
			out.Methods = append(out.Methods, c)
		}
	}
	rows.Close()
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM notification_rules WHERE user_id::text=$1`, r.PathValue("id")).Scan(&out.Rules)
	platform.JSON(w, 200, out)
}
