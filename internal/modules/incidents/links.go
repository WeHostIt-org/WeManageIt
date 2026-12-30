package incidents

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Acknowledge links let one paged person acknowledge one incident. GET
// only shows a page (chat apps and mail scanners open links to preview
// them); POST acknowledges. A link signs nobody in, only ever
// acknowledges (decision 7), and does so once: an incident that is
// triggered again later needs the link of its next page.

var errLinkUsed = errors.New("this link was used before")

func (m *Module) registerLinks(public *http.ServeMux) {
	public.HandleFunc("GET /hooks/incidents/ack/{token}", m.ackPage)
	public.HandleFunc("POST /hooks/incidents/ack/{token}", m.ackPost)
	public.HandleFunc("POST /hooks/incidents/received/{token}", m.received)
}

// newAckLink creates a link for a page; only its digest is stored.
func (m *Module) newAckLink(ctx context.Context, incidentID, userID string, pageID int64) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return "", err
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO incident_links(token_digest,incident_id,user_id,page_id,expires_at) VALUES($1,$2,$3,$4,$5)`,
		sum[:], incidentID, userID, nullInt(pageID), m.now().Add(time.Duration(s.LinkHours)*time.Hour)); err != nil {
		return "", err
	}
	return m.base(ctx) + "/hooks/incidents/ack/" + token, nil
}

type ackLink struct {
	incident, user, username string
	number                   int64
	title, state             string
	expires                  time.Time
	used                     *time.Time
	tenant                   int64
}

func (m *Module) lookupLink(ctx context.Context, token string) (ackLink, error) {
	var l ackLink
	sum := sha256.Sum256([]byte(token))
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT l.incident_id::text,l.user_id::text,u.username,i.number,i.title,i.state,l.expires_at,l.used_at,i.tenant_id FROM incident_links l
 JOIN incidents i ON i.id=l.incident_id JOIN users u ON u.id=l.user_id WHERE l.token_digest=$1 AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, sum[:]).
		Scan(&l.incident, &l.user, &l.username, &l.number, &l.title, &l.state, &l.expires, &l.used, &l.tenant)
	return l, err
}

// nonce binds the acknowledge form to the page Core rendered, so another
// site cannot post it.
func (m *Module) nonce(token string, at int64) string {
	mac := hmac.New(sha256.New, m.Vault.Derive("incidents.ack-form"))
	fmt.Fprintf(mac, "%s|%d", token, at)
	return hex.EncodeToString(mac.Sum(nil))
}

var ackPage = template.Must(template.New("ack").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer">
<title>{{.Heading}}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;margin:0;padding:24px 16px;background:#f6f7f9;color:#1b1f24}main{max-width:420px;margin:0 auto;background:#fff;border:1px solid #d8dde3;border-radius:10px;padding:20px}
h1{font-size:20px;margin:0 0 8px}p{margin:8px 0}.meta{color:#57606a;font-size:14px}button{font:inherit;font-weight:600;width:100%;padding:12px;border:0;border-radius:8px;background:#1f6feb;color:#fff;margin-top:12px}
@media (prefers-color-scheme:dark){body{background:#0d1117;color:#e6edf3}main{background:#161b22;border-color:#30363d}.meta{color:#8b949e}}</style></head>
<body><main><h1>{{.Heading}}</h1>{{if .Number}}<p><strong>INC-{{.Number}}</strong>: {{.Title}}</p><p class="meta">State: {{.State}}</p>{{end}}<p>{{.Message}}</p>
{{if .Form}}<form method="post"><input type="hidden" name="t" value="{{.At}}"><input type="hidden" name="n" value="{{.Nonce}}"><button type="submit">Acknowledge as {{.User}}</button></form>{{end}}
</main></body></html>`))

type ackView struct {
	Heading, Title, State, Message, User, Nonce string
	Number, At                                  int64
	Form                                        bool
}

func (m *Module) ackHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (m *Module) renderAck(w http.ResponseWriter, status int, v ackView) {
	m.ackHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = ackPage.Execute(w, v)
}

func (m *Module) ackPage(w http.ResponseWriter, r *http.Request) {
	l, err := m.lookupLink(r.Context(), r.PathValue("token"))
	if err != nil {
		m.renderAck(w, 404, ackView{Heading: "Link not valid", Message: "This acknowledge link is not valid."})
		return
	}
	v := ackView{Heading: "Acknowledge incident", Number: l.number, Title: l.title, State: l.state, User: l.username}
	switch {
	case l.state == "resolved":
		v.Message = "This incident is resolved."
	case m.now().After(l.expires):
		v.Message = "This link has expired. Open WeManageIt to acknowledge."
	case l.state != "triggered":
		v.Message = "This incident is already acknowledged."
	case l.used != nil:
		v.Message = "This link was used before. Use the one in the latest page, or open WeManageIt to acknowledge."
	default:
		v.At = m.now().Unix()
		v.Nonce, v.Form = m.nonce(r.PathValue("token"), v.At), true
		v.Message = "Acknowledging stops the escalation: nobody else is paged."
	}
	m.renderAck(w, 200, v)
}

// limiter counts acknowledge posts per address per minute.
type limiter struct {
	mu     sync.Mutex
	minute int64
	counts map[string]int
}

var ackLimit = &limiter{counts: map[string]int{}}

func (l *limiter) allow(key string, now time.Time, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if m := now.Unix() / 60; m != l.minute {
		l.minute, l.counts = m, map[string]int{}
	}
	l.counts[key]++
	return l.counts[key] <= max
}

func (m *Module) ackPost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	address := platform.ClientAddress(r)
	direct := r.Header.Get("X-WMI-Ack") == "1"
	fail := func(status int, message string) {
		if direct {
			m.ackHeaders(w)
			platform.Error(w, status, message)
			return
		}
		m.renderAck(w, status, ackView{Heading: "Not acknowledged", Message: message})
	}
	if !ackLimit.allow(address, m.now(), 20) {
		fail(429, "Too many attempts; wait a minute")
		return
	}
	token := r.PathValue("token")
	l, err := m.lookupLink(ctx, token)
	if err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "acknowledge link", Action: "auth.failed", Resource: "incident acknowledge link", Outcome: "denied", Category: "authentication", Address: address})
		fail(404, "This acknowledge link is not valid.")
		return
	}
	// Acknowledging is the work of the incident's tenant.
	ctx, live := m.ofHook(ctx, l.tenant)
	if !live {
		fail(410, "This link has expired or the incident is resolved.")
		return
	}
	if !direct {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			fail(400, "Send the form from the acknowledge page")
			return
		}
		at, _ := strconv.ParseInt(r.PostForm.Get("t"), 10, 64)
		if !hmac.Equal([]byte(r.PostForm.Get("n")), []byte(m.nonce(token, at))) || m.now().Unix()-at > 3600 || at > m.now().Unix()+60 {
			fail(400, "Open the link again and press Acknowledge")
			return
		}
	}
	if m.now().After(l.expires) || l.state == "resolved" {
		fail(410, "This link has expired or the incident is resolved.")
		return
	}
	a := Actor{Kind: "ack_link", ID: l.user, Name: l.username}
	already := l.state != "triggered"
	if !already {
		pctx, p := withPending(ctx)
		err = m.tx(pctx, func(tx pgx.Tx) error {
			var responder bool
			if err := tx.QueryRow(pctx, `SELECT EXISTS(SELECT 1 FROM incident_responders WHERE incident_id::text=$1 AND user_id::text=$2)`, l.incident, l.user).Scan(&responder); err != nil || !responder {
				return errors.New("no longer a responder")
			}
			// Using it up first makes a second request with the same link
			// wait, then find it used.
			sum := sha256.Sum256([]byte(token))
			tag, err := tx.Exec(pctx, `UPDATE incident_links SET used_at=now(),used_from=$2 WHERE token_digest=$1 AND used_at IS NULL`, sum[:], address)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errLinkUsed
			}
			if err := m.transition(pctx, tx, l.incident, "acknowledged", a, "From a notification", ""); err != nil {
				return err
			}
			return platform.WriteAudit(pctx, tx, platform.AuditEntry{Actor: l.username + " (acknowledge link)", ActorID: l.user, Action: "incident.acknowledge", Resource: l.incident, Outcome: "success",
				Address: address, Details: map[string]any{"via": "acknowledge link", "userAgent": r.UserAgent()}})
		})
		if err != nil {
			p.reset()
			switch now, lookErr := m.lookupLink(ctx, token); {
			case errors.Is(err, errState), errors.Is(err, errLinkUsed) && lookErr == nil && now.state != "triggered":
				already = true
			case errors.Is(err, errLinkUsed):
				fail(410, "This link was used before. Use the one in the latest page.")
				return
			default:
				fail(403, "This link can no longer acknowledge the incident.")
				return
			}
		} else {
			m.fire(context.WithoutCancel(pctx), p)
		}
	}
	message := "Acknowledged. Escalation stopped."
	if already {
		message = "Already acknowledged."
	}
	if direct {
		m.ackHeaders(w)
		platform.JSON(w, 200, map[string]any{"ok": true, "message": message, "number": l.number})
		return
	}
	m.renderAck(w, 200, ackView{Heading: message, Number: l.number, Title: l.title, State: "acknowledged", Message: "Open WeManageIt to work on it."})
}
