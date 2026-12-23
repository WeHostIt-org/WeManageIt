package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"
)

// kindNames are contact method kinds as the unsubscribe page names them.
var kindNames = map[string]string{
	"email": "Email", "sms": "SMS", "ntfy": "ntfy", "gotify": "Gotify", "pushover": "Pushover", "slack": "Slack",
	"discord": "Discord", "teams": "Teams", "telegram": "Telegram", "matrix": "Matrix", "apprise": "Apprise", "webhook": "Webhook",
}

var unsubscribePage = template.Must(template.New("unsubscribe").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer"><meta name="robots" content="noindex">
<title>{{.Heading}} · {{.Sender}}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;margin:0;padding:24px 16px;background:#f6f7f9;color:#1b1f24}main{max-width:420px;margin:0 auto;background:#fff;border:1px solid #d8dde3;border-radius:10px;padding:20px}
h1{font-size:20px;margin:0 0 8px}p{margin:8px 0}.meta{color:#57606a;font-size:14px}button{font:inherit;font-weight:600;width:100%;padding:12px;border:0;border-radius:8px;background:#1f6feb;color:#fff;margin-top:12px;cursor:pointer}
@media (prefers-color-scheme:dark){body{background:#0d1117;color:#e6edf3}main{background:#161b22;border-color:#30363d}.meta{color:#8b949e}}</style></head>
<body><main><h1>{{.Heading}}</h1>
{{if .Form}}<p>Stop notifications from {{.Sender}} to <strong>{{.Method}}</strong>?</p><p class="meta">Other ways you are reached are not changed.</p>
<form method="post"><input type="hidden" name="t" value="{{.At}}"><input type="hidden" name="n" value="{{.Nonce}}"><button type="submit">Unsubscribe</button></form>
{{else if .Method}}<p><strong>{{.Method}}</strong> will get no more notifications from {{.Sender}}.</p><p class="meta">Changed your mind? Ask whoever added you to turn it back on.</p>
{{else}}<p>{{.Message}}</p>{{end}}
</main></body></html>`))

type unsubscribeView struct {
	Heading, Method, Message, Nonce string
	// Sender is the Notifications sender name (Settings).
	Sender string
	At     int64
	Form   bool
}

func (m *Module) renderUnsubscribe(w http.ResponseWriter, status int, v unsubscribeView) {
	v.Sender = m.senderName(context.Background())
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = unsubscribePage.Execute(w, v)
}

var invalidUnsubscribe = unsubscribeView{Heading: "Link Not Valid", Message: "This unsubscribe link is not valid, or the address it was for has been removed."}

// unsubscribeNonce binds the page's form to the page Core rendered, so
// another site cannot post it.
func (m *Module) unsubscribeNonce(token string, at int64) string {
	mac := hmac.New(sha256.New, m.Vault.DeriveLive("notify.unsubscribe-form"))
	fmt.Fprintf(mac, "%s|%d", token, at)
	return hex.EncodeToString(mac.Sum(nil))
}

// unsubscribeTarget checks a token and names its contact method by kind
// and hint, and says whether it is already unsubscribed.
func (m *Module) unsubscribeTarget(ctx context.Context, token string) (sub, contact, method string, done, ok bool) {
	sub, contact, ok = m.readUnsubscribe(token)
	if !ok || m.Contacts == nil {
		return "", "", "", false, false
	}
	var exists bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM notify_subscribers WHERE id::text=$1 AND kind='external')`, sub).Scan(&exists); err != nil || !exists {
		return "", "", "", false, false
	}
	kind, hint, err := m.Contacts.Describe(ctx, sub, contact)
	if err != nil {
		return "", "", "", false, false
	}
	name := kindNames[kind]
	if name == "" {
		name = kind
	}
	method = name
	if hint != "" && hint != kind {
		method += " · " + hint
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM notify_unsubscribes WHERE subscriber_id::text=$1 AND contact_method_id::text=$2 AND event_type='*')`, sub, contact).Scan(&done)
	return sub, contact, method, done, true
}

// unsubscribePage is what the link in a message opens: it asks first, and
// changes nothing until the button is pressed.
func (m *Module) unsubscribePage(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	_, _, method, done, ok := m.unsubscribeTarget(r.Context(), token)
	switch {
	case !ok:
		m.renderUnsubscribe(w, 404, invalidUnsubscribe)
	case done:
		m.renderUnsubscribe(w, 200, unsubscribeView{Heading: "Unsubscribed", Method: method})
	default:
		at := time.Now().Unix()
		m.renderUnsubscribe(w, 200, unsubscribeView{Heading: "Unsubscribe", Method: method, Form: true, At: at, Nonce: m.unsubscribeNonce(token, at)})
	}
}

// unsubscribeForm handles the page's button.
func (m *Module) unsubscribeForm(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	sub, contact, method, done, ok := m.unsubscribeTarget(r.Context(), token)
	if !ok {
		m.renderUnsubscribe(w, 404, invalidUnsubscribe)
		return
	}
	at, _ := strconv.ParseInt(r.PostForm.Get("t"), 10, 64)
	now := time.Now().Unix()
	if !hmac.Equal([]byte(r.PostForm.Get("n")), []byte(m.unsubscribeNonce(token, at))) || now-at > 3600 || at > now+60 {
		m.renderUnsubscribe(w, 400, unsubscribeView{Heading: "Not Unsubscribed", Message: "Open the link again and press Unsubscribe."})
		return
	}
	if !done {
		if err := m.stopContact(r, sub, contact); err != nil {
			m.renderUnsubscribe(w, 500, unsubscribeView{Heading: "Not Unsubscribed", Message: "Something went wrong. Try again in a moment."})
			return
		}
	}
	m.renderUnsubscribe(w, 200, unsubscribeView{Heading: "Unsubscribed", Method: method})
}
