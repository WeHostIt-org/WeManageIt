package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"time"
	"wemanageit/internal/datetime"
	"wemanageit/internal/netguard"

	"wemanageit/internal/platform"
)

// Notification is what an Alerter sends: an alert being opened or resolved,
// or a test.
type Notification struct {
	Event string `json:"event"`
	Alert Alert  `json:"alert"`
	// Links are actions for the reader, such as an incident's acknowledge
	// and open links: every kind lists them in the text, ntfy shows them as
	// buttons and webhooks receive them as links.
	Links []Link `json:"links,omitempty"`
	// Changes are likely related changes, in words: every kind lists them
	// in the text. They are near in time and place, never the cause.
	Changes []string `json:"changes,omitempty"`
	// Attachments are files only email carries (see Attachment).
	Attachments []Attachment `json:"-"`
	// Key, when set, replaces wmi-<alert ID> as the deduplication key
	// providers receive: Notifications events use their own.
	Key string `json:"key,omitempty"`
	// Title and Body, when set, replace the standard title and text: a
	// Notifications template rendered for the Channel's format.
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	// FromName, when set, is the name email carries as its sender (the
	// Notifications sender name, for external subscribers).
	FromName string `json:"fromName,omitempty"`
	// FromAddress, when set, is the address email is sent from instead of
	// the mail settings' own (a service desk's).
	FromAddress string `json:"fromAddress,omitempty"`
	// Dates is how the text writes times: the recipient's date and time
	// preferences when they are a known person, else the instance
	// default (internal/datetime). Display only.
	Dates datetime.Prefs `json:"-"`
	// Plain marks a message written for readers outside the team (see
	// Plain): no links into this app or related changes are added to it.
	Plain bool `json:"plain,omitempty"`
}

// when is the time the notified event happened, written with n.Dates.
func (n Notification) when() string {
	at := n.Alert.StartedAt
	if n.Event == "resolve" && n.Alert.ResolvedAt != nil {
		at = *n.Alert.ResolvedAt
	}
	return n.Dates.Format(at)
}

type fromNameKey struct{}

// WithFromName makes email sent with ctx carry name as its sender's name.
func WithFromName(ctx context.Context, name string) context.Context {
	if name == "" {
		return ctx
	}
	return context.WithValue(ctx, fromNameKey{}, name)
}

type fromAddressKey struct{}

// WithFromAddress makes email sent with ctx come from address. A mail
// server that refuses it gets the message again from its own address, with
// address to reply to.
func WithFromAddress(ctx context.Context, address string) context.Context {
	if address == "" {
		return ctx
	}
	return context.WithValue(ctx, fromAddressKey{}, address)
}

// Link is an action in a notification. Kind is acknowledge, open or
// runbook; an acknowledge link may be POSTed to (ntfy's http action).
type Link struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

func (n Notification) title() string {
	if n.Title != "" {
		return n.Title
	}
	prefix := map[string]string{"info": "ℹ️", "warning": "⚠️", "critical": "🔴"}[n.Alert.Level]
	switch n.Event {
	case "resolve":
		return "✅ Resolved: " + n.Alert.Title
	case "test":
		return n.Alert.Title
	}
	return prefix + " " + strings.ToUpper(n.Alert.Level) + ": " + n.Alert.Title
}

// Preview is the title and text a Channel would receive for n.
func Preview(n Notification) (title, body string) { return n.title(), n.body() }

func (n Notification) body() string {
	if n.Body != "" {
		// A template's own markup is left as it is.
		if t := strings.TrimSpace(n.Body); len(n.Changes) == 0 || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "{") {
			return n.Body
		}
		return n.Body + "\n\n" + strings.Join(ChangeLines(n.Changes), "\n")
	}
	lines := []string{}
	if n.Alert.Message != "" {
		lines = append(lines, n.Alert.Message)
	}
	if n.Alert.Environment != "" {
		lines = append(lines, "Environment: "+n.Alert.Environment)
	}
	keys := make([]string, 0, len(n.Alert.Details))
	for k := range n.Alert.Details {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		lines = append(lines, k+": "+n.Alert.Details[k])
	}
	lines = append(lines, "Time: "+n.when())
	lines = append(lines, ChangeLines(n.Changes)...)
	for _, l := range n.Links {
		lines = append(lines, l.Label+": "+l.URL)
	}
	return strings.Join(lines, "\n")
}

// ChangeLines are a notification's likely related changes as lines of
// text, under a heading that does not call them the cause.
func ChangeLines(changes []string) []string {
	if len(changes) == 0 {
		return nil
	}
	out := []string{"Likely related changes:"}
	for _, c := range changes {
		out = append(out, "- "+c)
	}
	return out
}

// recipientDates is how a delivery writes times: a person's own date and
// time preferences when it goes to one of their contact methods, else
// the instance default.
func (m *Module) recipientDates(ctx context.Context, contact string) datetime.Prefs {
	user := ""
	if contact != "" {
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(user_id::text,'') FROM contact_methods WHERE id::text=$1`, contact).Scan(&user)
	}
	return datetime.ForUser(ctx, m.DB, user)
}

// Deliver sends due deliveries. A failed attempt is retried with
// exponential backoff (see backoff) up to MaxAttempts; then the delivery
// is exhausted.
func (m *Module) Deliver(ctx context.Context) error {
	for {
		rows, err := m.DB.Query(ctx, `UPDATE alert_deliveries SET next_attempt=now()+interval '5 minutes' WHERE id IN (
 SELECT id FROM alert_deliveries WHERE state IN ('pending','failed') AND next_attempt<=now() ORDER BY next_attempt,id LIMIT 20 FOR UPDATE SKIP LOCKED)
 RETURNING id,coalesce(alert_id,0),coalesce(alerter_id::text,''),coalesce(contact_method_id::text,''),event,attempts,rendered`)
		if err != nil {
			return err
		}
		type due struct {
			id, alert      int64
			alerter, event string
			// contact is a subscriber's contact method, sent through SendContact.
			contact  string
			attempts int
			// rendered is a Notifications event's notification (alert 0).
			rendered []byte
		}
		batch := []due{}
		for rows.Next() {
			var d due
			if err = rows.Scan(&d.id, &d.alert, &d.alerter, &d.contact, &d.event, &d.attempts, &d.rendered); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, d)
		}
		rows.Close()
		if err = rows.Err(); err != nil || len(batch) == 0 {
			if err == nil {
				m.pruneAttachments(ctx)
			}
			return err
		}
		list, err := m.alerters(ctx, m.DB, true)
		if err != nil {
			return err
		}
		byID := map[string]Alerter{}
		for _, a := range list {
			byID[a.ID] = a
		}
		for _, d := range batch {
			var n Notification
			if d.alert == 0 {
				// A Notifications event, sent as the route decided.
				if err = json.Unmarshal(d.rendered, &n); err == nil {
					n.Event = d.event
					if !n.Plain {
						n.Links = append(n.Links, m.links(ctx)...)
					}
				} else {
					err = errors.New("the stored notification could not be read")
				}
			} else {
				var a Alert
				err = m.DB.QueryRow(ctx, `SELECT a.id,a.type,a.level,COALESCE(a.environment_id::text,''),COALESCE(e.name,''),a.resource_kind,a.resource_id,a.resource_name,a.title,a.message,a.started_at,a.resolved_at,a.details
 FROM alerts a LEFT JOIN environments e ON e.id=a.environment_id WHERE a.id=$1`, d.alert).Scan(&a.ID, &a.Type, &a.Level, &a.EnvironmentID, &a.Environment, &a.ResourceKind, &a.ResourceID, &a.ResourceName, &a.Title, &a.Message, &a.StartedAt, &a.ResolvedAt, &a.Details)
				n = Notification{Event: d.event, Alert: a, Links: m.links(ctx)}
			}
			n.Dates = m.recipientDates(ctx, d.contact)
			if err == nil && d.event == "open" && !n.Plain && m.TopChanges != nil {
				n.Changes = m.TopChanges(ctx, d.contact, n.Alert)
			}
			a := n.Alert
			alerter, ok := byID[d.alerter]
			switch {
			case err != nil:
			case d.contact != "" && m.SendContact == nil:
				err = errors.New("contact methods cannot be reached")
			case d.contact != "":
				sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				err = m.SendContact(sendCtx, d.contact, n)
				cancel()
			case !ok:
				err = errors.New("the Alerter was removed")
			}
			if err == nil && alerter.Kind == "email" && d.alert != 0 {
				n.Attachments, err = m.attachments(ctx, a.ID)
			}
			if err == nil && d.contact == "" {
				sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				err = m.send(sendCtx, alerter, n)
				cancel()
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil {
				_, err = m.DB.Exec(ctx, `UPDATE alert_deliveries SET state='sent',attempts=attempts+1,sent_at=now(),last_error='' WHERE id=$1`, d.id)
			} else {
				state, next := "failed", backoff(d.attempts+1)
				if d.attempts+1 >= MaxAttempts {
					state, next = "exhausted", 0
				}
				message := err.Error()
				if len(message) > 500 {
					message = message[:500]
				}
				_, err = m.DB.Exec(ctx, `UPDATE alert_deliveries SET state=$2,attempts=attempts+1,last_error=$3,next_attempt=now()+$4::interval WHERE id=$1`, d.id, state, message, fmt.Sprintf("%d seconds", int(next.Seconds())))
			}
			if err != nil {
				return err
			}
		}
	}
}

func (m *Module) client() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (m *Module) post(ctx context.Context, address string, headers map[string]string, body []byte, contentType string) error {
	req, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "WeManageIt")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := m.client().Do(req)
	if err != nil {
		// Do not echo addresses, which can carry tokens.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("HTTP %d %s", res.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}

func postJSON(ctx context.Context, m *Module, address string, headers map[string]string, v any) error {
	body, _ := json.Marshal(v)
	return m.post(ctx, address, headers, body, "application/json")
}

// send delivers one notification through an Alerter.
func (m *Module) send(ctx context.Context, a Alerter, n Notification) error {
	if m.RunbookLink != nil && n.Alert.Type != "incident" && !slices.ContainsFunc(n.Links, func(l Link) bool { return l.Kind == "runbook" }) {
		if name, url := m.RunbookLink(ctx, a.ID, n.Alert.Type); url != "" {
			n.Links = append(n.Links, Link{Kind: "runbook", Label: "Runbook: " + name, URL: url})
		}
	}
	if !detailed(a) {
		n = Plain(n)
	}
	d := a.Destination
	title, body := n.title(), n.body()
	switch a.Kind {
	case "slack":
		// Slack and Mattermost incoming webhooks.
		return postJSON(ctx, m, d.URL, nil, map[string]string{"text": "*" + title + "*\n" + body})
	case "discord":
		text := "**" + title + "**\n" + body
		if len(text) > 2000 {
			text = text[:1997] + "…"
		}
		return postJSON(ctx, m, d.URL, nil, map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}})
	case "telegram":
		base := strings.TrimRight(d.URL, "/")
		if base == "" {
			base = m.Telegram
		}
		if base == "" {
			base = "https://api.telegram.org"
		}
		return postJSON(ctx, m, base+"/bot"+d.Token+"/sendMessage", nil, map[string]any{"chat_id": d.ChatID, "text": title + "\n\n" + body, "disable_web_page_preview": true})
	case "ntfy":
		headers := map[string]string{"Title": mime.QEncoding.Encode("utf-8", title), "Priority": map[string]string{"info": "3", "warning": "4", "critical": "5"}[n.Alert.Level], "Tags": map[string]string{"open": "warning", "resolve": "white_check_mark", "test": "bell"}[n.Event]}
		if n.Event == "resolve" {
			headers["Priority"] = "3"
		}
		if actions := ntfyActions(n.Links); actions != "" {
			headers["Actions"] = actions
		}
		if d.Token != "" {
			headers["Authorization"] = "Bearer " + d.Token
		} else if d.Username != "" {
			req, _ := http.NewRequest("GET", "/", nil)
			req.SetBasicAuth(d.Username, d.Password)
			headers["Authorization"] = req.Header.Get("Authorization")
		}
		return m.post(ctx, d.URL, headers, []byte(body), "text/plain; charset=utf-8")
	case "gotify":
		priority := map[string]int{"info": 2, "warning": 5, "critical": 8}[n.Alert.Level]
		if n.Event != "open" {
			priority = 2
		}
		return postJSON(ctx, m, strings.TrimRight(d.URL, "/")+"/message", map[string]string{"X-Gotify-Key": d.Token}, map[string]any{"title": title, "message": body, "priority": priority})
	case "apprise":
		// Apprise can echo the URLs it failed on, credentials and all.
		if err := postJSON(ctx, m, d.URL, nil, apprisePayload(n, d)); err != nil {
			return errors.New(RedactURLs(err.Error()))
		}
		return nil
	case "webhook":
		fields := map[string]any{"event": n.Event, "title": title, "body": body, "alert": n.Alert, "sentAt": m.now().UTC()}
		if len(n.Links) > 0 {
			fields["links"] = n.Links
		}
		as := senderOf(ctx)
		if as != nil {
			fields["tenant"] = map[string]string{"slug": as.Slug, "name": as.Name}
		}
		payload, _ := json.Marshal(fields)
		headers := map[string]string{"X-WMI-Event": "alert." + n.Event}
		for k, v := range d.Headers {
			headers[k] = v
		}
		if d.Secret != "" {
			mac := hmac.New(sha256.New, []byte(d.Secret))
			mac.Write(payload)
			headers["X-WMI-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
		}
		if as != nil {
			as.sign(headers, payload)
		}
		return m.post(ctx, d.URL, headers, payload, "application/json")
	case "email":
		if len(n.Attachments) > 0 {
			// The attached files replace the details that link to them.
			return m.emailWith(ctx, d, title, withoutDetails(n).body(), n.Attachments)
		}
		return m.email(ctx, d, title, body)
	}
	if k := kindOf(a.Kind); k != nil {
		return k.Send(ctx, m, d.Fields, n)
	}
	if strings.HasPrefix(a.Kind, "plugin:") {
		return errors.New("The plugin that provides this Channel is not installed")
	}
	return fmt.Errorf("unsupported destination %q", a.Kind)
}

// links point a notification back at Alerts in the web app.
func (m *Module) links(ctx context.Context) []Link {
	if m.Base == nil {
		return nil
	}
	base := strings.TrimRight(m.Base(ctx), "/")
	if base == "" {
		return nil
	}
	return []Link{{Kind: "open", Label: "Open", URL: base + "/#Alerts"}}
}

// ntfyActions renders links as ntfy action buttons: acknowledge links as
// an http POST (one tap acknowledges), the others as view actions.
func ntfyActions(links []Link) string {
	out := []string{}
	for _, l := range links {
		label := strings.NewReplacer(";", " ", ",", " ").Replace(l.Label)
		if strings.ContainsAny(l.URL, ";, ") {
			continue
		}
		if l.Kind == "acknowledge" {
			out = append(out, "http, "+label+", "+l.URL+", method=POST, headers.X-WMI-Ack=1, clear=true")
		} else {
			out = append(out, "view, "+label+", "+l.URL)
		}
		if len(out) == 3 {
			break
		}
	}
	return strings.Join(out, "; ")
}

// SendMail sends a plain-text message through an SMTP server described as
// an email Alerter's destination, for other modules' account email.
func (m *Module) SendMail(ctx context.Context, d Destination, subject, body string) error {
	files, _ := ctx.Value(filesKey{}).([]Attachment)
	return m.emailWith(ctx, d, subject, body, files)
}

type filesKey struct{}

// WithFiles has the emails SendMail sends under ctx carry files.
func WithFiles(ctx context.Context, files ...Attachment) context.Context {
	return context.WithValue(ctx, filesKey{}, files)
}

// email sends a plain-text message over SMTP, with STARTTLS, implicit TLS,
// or (for local relays) neither.
func (m *Module) email(ctx context.Context, d Destination, subject, body string) error {
	return m.emailWith(ctx, d, subject, body, nil)
}

type smtpDialerKey struct{}

// WithSMTPDialer has the SMTP connections made under ctx use d, such as a
// guarded dialer for a server someone other than an administrator chose.
func WithSMTPDialer(ctx context.Context, d *net.Dialer) context.Context {
	return context.WithValue(ctx, smtpDialerKey{}, d)
}

// emailWith sends a message with attachments (multipart/mixed) or, without
// any, as plain text.
func (m *Module) emailWith(ctx context.Context, d Destination, subject, body string, files []Attachment) error {
	own, _ := ctx.Value(fromAddressKey{}).(string)
	if own == "" {
		return m.emailFrom(ctx, d, "", "", subject, body, files)
	}
	err := m.emailFrom(ctx, d, own, "", subject, body, files)
	var refused senderRefused
	if errors.As(err, &refused) {
		return m.emailFrom(ctx, d, "", own, subject, body, files)
	}
	return err
}

// senderRefused is a mail server's lasting refusal of a message once it knew
// the sender: some say so at MAIL, some at RCPT and some after DATA.
type senderRefused struct{ error }

func (e senderRefused) Unwrap() error { return e.error }

func refusal(err error) error {
	var said *textproto.Error
	if errors.As(err, &said) && said.Code >= 500 {
		return senderRefused{err}
	}
	return err
}

// emailFrom sends one message from an address, or the destination's own,
// with replyTo as its Reply-To when set.
func (m *Module) emailFrom(ctx context.Context, d Destination, fromAddress, replyTo, subject, body string, files []Attachment) error {
	address := net.JoinHostPort(d.Host, strconv.Itoa(d.Port))
	dialer := netguard.Guard(&net.Dialer{Timeout: 15 * time.Second})
	if guarded, ok := ctx.Value(smtpDialerKey{}).(*net.Dialer); ok && guarded != nil {
		dialer = guarded
	}
	var conn net.Conn
	var err error
	config := &tls.Config{ServerName: d.Host, MinVersion: tls.VersionTLS12}
	if d.Security == "tls" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: config}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	c, err := smtp.NewClient(conn, d.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if d.Security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server does not offer STARTTLS")
		}
		if err = c.StartTLS(config); err != nil {
			return err
		}
	}
	if d.Username != "" {
		if err = c.Auth(smtp.PlainAuth("", d.Username, d.Password, d.Host)); err != nil {
			return err
		}
	}
	from, err := mail.ParseAddress(d.From)
	if err != nil {
		return err
	}
	if name, _ := ctx.Value(fromNameKey{}).(string); name != "" {
		from.Name = name
	}
	if fromAddress != "" {
		from.Address = fromAddress
	}
	as := senderOf(ctx)
	if as != nil {
		subject, body = as.words(subject, body)
		if as.FromName != "" {
			from.Name = as.FromName
		}
		if replyTo == "" {
			replyTo = as.ReplyTo
		}
	}
	if err = c.Mail(from.Address); err != nil {
		return refusal(err)
	}
	recipients := []string{}
	for _, to := range d.To {
		addr, err := mail.ParseAddress(to)
		if err != nil {
			return err
		}
		if err = c.Rcpt(addr.Address); err != nil {
			return refusal(err)
		}
		recipients = append(recipients, addr.String())
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	head := "From: " + from.String() + "\r\nTo: " + strings.Join(recipients, ", ") + "\r\nSubject: " + mime.QEncoding.Encode("utf-8", subject) +
		"\r\nDate: " + m.now().Format(time.RFC1123Z) + "\r\nMessage-ID: <" + platform.ID() + "@wemanageit>\r\nMIME-Version: 1.0\r\n"
	if replyTo != "" {
		head += "Reply-To: " + (&mail.Address{Address: replyTo}).String() + "\r\n"
	}
	message := head + "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + crlf(body) + "\r\n"
	if as != nil && len(files) == 0 {
		contentType, parts := as.mime(body)
		message = head + "Content-Type: " + contentType + "\r\n\r\n" + parts
	}
	if len(files) > 0 {
		contentType, parts := mimeBody(body, files)
		message = head + "Content-Type: " + contentType + "\r\n\r\n" + parts
	}
	if _, err = io.WriteString(w, message); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return refusal(err)
	}
	return c.Quit()
}
