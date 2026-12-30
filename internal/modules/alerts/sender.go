package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"html"
	"regexp"
	"strings"

	"wemanageit/internal/platform"
)

// Sender is on whose behalf a message goes out: a tenant, with its own
// name, look and words (docs/TENANTS.md, "Email"). Without one a message is
// the instance's.
type Sender struct {
	// Slug and Name are the tenant's, sent with every webhook; Key signs
	// them ("" does not).
	Slug, Name, Key string
	// FromName is the name an email comes from, ReplyTo where answers go.
	FromName, ReplyTo string
	// Subject and Opening are the tenant's own words, with {tenant} and
	// {title} and what Words adds; "" keeps the message's.
	Subject, Opening string
	Words            map[string]string
	// Footer says who sent it. Accent is #rrggbb and Logo a PNG.
	Footer, Accent string
	Logo           []byte
}

type senderKey struct{}

// WithSender has what is sent under ctx go out as s.
func WithSender(ctx context.Context, s Sender) context.Context {
	return context.WithValue(ctx, senderKey{}, &s)
}

func senderOf(ctx context.Context) *Sender {
	s, _ := ctx.Value(senderKey{}).(*Sender)
	return s
}

func (s *Sender) fill(text, title string) string {
	pairs := []string{"{tenant}", s.Name, "{title}", title}
	for k, v := range s.Words {
		pairs = append(pairs, "{"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// words are the subject and text of an email in the sender's own words. The
// message itself always stays, with the line that says who sent it.
func (s *Sender) words(subject, body string) (string, string) {
	title := subject
	if s.Subject != "" {
		subject = strings.Join(strings.Fields(s.fill(s.Subject, title)), " ")
	}
	if s.Opening != "" {
		body = s.fill(s.Opening, title) + "\n\n" + body
	}
	if s.Footer != "" {
		body += "\n\n-- \n" + s.Footer
	}
	return subject, body
}

// sign adds the headers that name the tenant to a webhook, and the
// signature of its payload with the tenant's key.
func (s *Sender) sign(headers map[string]string, payload []byte) {
	headers["X-WMI-Tenant"] = s.Slug
	if s.Key != "" {
		mac := hmac.New(sha256.New, []byte(s.Key))
		mac.Write(payload)
		headers["X-WMI-Tenant-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
}

var mailLink = regexp.MustCompile(`https?://[^\s<>"']+[^\s<>"'.,;:!?)]`)

// page is the HTML of an email: its text, escaped, with the logo, the
// accent and links that can be clicked. No script, no remote picture.
func (s *Sender) page(body, logo string) string {
	accent := s.Accent
	if accent == "" {
		accent = "#00788c"
	}
	text, footer, _ := strings.Cut(body, "\n\n-- \n")
	var b strings.Builder
	last := 0
	for _, at := range mailLink.FindAllStringIndex(text, -1) {
		b.WriteString(html.EscapeString(text[last:at[0]]))
		link := html.EscapeString(text[at[0]:at[1]])
		b.WriteString(`<a href="` + link + `" style="color:` + accent + `">` + link + `</a>`)
		last = at[1]
	}
	b.WriteString(html.EscapeString(text[last:]))
	out := `<!doctype html><html><body style="margin:0;padding:24px;background:#f3f5f7;color:#171b1f;font:16px/1.5 system-ui,-apple-system,'Segoe UI',sans-serif">` +
		`<div style="max-width:560px;margin:0 auto;padding:24px;background:#ffffff;border-top:4px solid ` + accent + `">`
	if logo != "" {
		out += `<p style="margin:0 0 16px"><img src="cid:` + logo + `" alt="` + html.EscapeString(s.Name) + `" style="max-height:48px;max-width:200px"></p>`
	} else {
		out += `<p style="margin:0 0 16px;font-weight:700">` + html.EscapeString(s.Name) + `</p>`
	}
	return out + `<div style="white-space:pre-wrap;overflow-wrap:anywhere">` + b.String() + `</div></div>` +
		`<p style="max-width:560px;margin:16px auto 0;color:#4b5563;font-size:13px">` + html.EscapeString(footer) + `</p></body></html>`
}

// mime is an email's content type and body: its text, and the same with the
// tenant's look for readers that show HTML.
func (s *Sender) mime(body string) (string, string) {
	alt, rel := "alt-"+platform.ID(), "rel-"+platform.ID()
	logo := ""
	if len(s.Logo) > 0 {
		logo = "logo-" + platform.ID() + "@wemanageit"
	}
	page := encoded([]byte(s.page(body, logo)))
	var b bytes.Buffer
	part := func(boundary, headers, content string) {
		b.WriteString("--" + boundary + "\r\n" + headers + "\r\n\r\n" + content + "\r\n")
	}
	part(alt, "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64", encoded([]byte(crlf(body))))
	htmlHeaders := "Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64"
	if logo == "" {
		part(alt, htmlHeaders, page)
	} else {
		b.WriteString("--" + alt + "\r\nContent-Type: multipart/related; boundary=\"" + rel + "\"\r\n\r\n")
		part(rel, htmlHeaders, page)
		part(rel, "Content-Type: image/png\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <"+logo+">\r\nContent-Disposition: inline; filename=\"logo.png\"", encoded(s.Logo))
		b.WriteString("--" + rel + "--\r\n")
	}
	b.WriteString("--" + alt + "--\r\n")
	return `multipart/alternative; boundary="` + alt + `"`, b.String()
}

// encoded is base64 in lines of 76 characters (RFC 2045).
func encoded(data []byte) string {
	s := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	return b.String() + s
}
