package business

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A guest is someone in the directory without an account, such as a new
// starter before their first day. A private link, kept only as a digest,
// lets them sign, read policies and hand in their details. The page never
// shows details that were saved: whoever finds the link learns nothing.

// GuestInput makes someone's private link.
type GuestInput struct {
	// UntilOn is the last day it works, at most 90 days ahead.
	UntilOn string `json:"untilOn"`
}

// GuestLink is a link that was just made. It is never shown again.
type GuestLink struct {
	URL     string `json:"url"`
	UntilOn string `json:"untilOn"`
}

func digestOf(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (m *Module) inviteGuest(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[GuestInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if in.UntilOn == "" || checkDay("The last day", in.UntilOn) != nil || in.UntilOn < m.today() || in.UntilOn > m.now().UTC().AddDate(0, 0, 90).Format(time.DateOnly) {
		return nil, bad("Choose a last day within 90 days")
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if p.State == "left" {
		return nil, conflict("%s has left", p.Name)
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return nil, err
	}
	key := base64.RawURLEncoding.EncodeToString(raw)
	if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO business_guests(tenant_id,person_id,digest,until_on,created_by) VALUES($1,$2,$3,$4,$5) ON CONFLICT(person_id) DO UPDATE SET digest=excluded.digest,until_on=excluded.until_on,created_by=excluded.created_by,created_at=now(),seen_at=NULL`, owner(ctx), p.ID, digestOf(key), in.UntilOn, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.guest.invite", p.Name, nil, map[string]string{"until": in.UntilOn})
	}); err != nil {
		return nil, err
	}
	return GuestLink{m.address(r, "/public/start/"+key), in.UntilOn}, nil
}

func (m *Module) endGuest(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM business_guests WHERE tenant_id=$1 AND person_id=$2`, owner(ctx), p.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.guest.end", p.Name, nil, nil)
	})
}

var guestPages = template.Must(template.New("guest").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}}</title>
<style>:root{color-scheme:light dark}*{box-sizing:border-box}body{font:16px/1.5 system-ui,sans-serif;margin:0;padding:24px 16px}main{max-width:640px;margin:0 auto}
h1{font-size:24px;line-height:1.25;margin:0 0 8px;text-wrap:balance}h2{font-size:18px;margin:0 0 8px}section{border-top:1px solid #6b7280;padding:20px 0}label{display:block;margin:0 0 16px;font-weight:600}label small{font-weight:400}
input,textarea{display:block;width:100%;font:inherit;font-weight:400;padding:10px 12px;margin-top:4px;border:1px solid #6b7280;border-radius:8px}pre{white-space:pre-wrap;overflow-wrap:anywhere;font:inherit;max-height:420px;overflow:auto;border:1px solid #6b7280;border-radius:8px;padding:12px}
button,.file{display:inline-block;font:inherit;font-weight:600;line-height:44px;min-height:44px;padding:0 20px;border:0;border-radius:8px;background:#0b5c7a;color:#fff;cursor:pointer;text-decoration:none}
.file{margin:0 0 16px}:focus-visible{outline:3px solid #0b84ad;outline-offset:2px}.no{border:1px solid #b42318;border-radius:8px;padding:10px 12px}.yes{border:1px solid #18794e;border-radius:8px;padding:10px 12px}</style></head>
<body><main><h1>{{.Title}}</h1>
{{if .Closed}}<p>{{.Closed}}</p>{{else}}{{if .Intro}}<p>{{.Intro}}</p>{{end}}
{{if .Error}}<p class="no" role="alert">{{.Error}}</p>{{end}}{{if .Done}}<p class="yes" role="status">{{.Done}}</p>{{end}}
{{range .Documents}}<section><h2>{{.Name}}</h2>{{if .SignedAt}}<p>You signed this on {{.SignedAt.UTC.Format "January 2, 2006"}}.</p>{{end}}
<a class="file" href="{{$.Path}}/{{.ID}}">Download {{.FileName}}</a>
{{if and .Signing (not .SignedAt)}}<form method="post"><input type="hidden" name="what" value="sign"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="digest" value="{{.Digest}}">
<label>Type Your Full Name to Sign<small> Your name, the time, your internet address and a fingerprint of the file are kept.</small><input name="name" autocomplete="name" maxlength="120" required></label><button type="submit">Sign</button></form>{{end}}</section>{{end}}
{{range .Policies}}<section><h2>{{.Title}}</h2><pre tabindex="0" role="region" aria-label="{{.Title}}">{{.Body}}</pre>
<form method="post"><input type="hidden" name="what" value="policy"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="version" value="{{.Version}}"><button type="submit">I Have Read This and Accept It</button></form></section>{{end}}
<section><h2>Your Details</h2><p>{{if .Saved}}Your details were saved. What you send again replaces them; what you leave empty stays.{{else}}Only you and the people who look after HR can read these.{{end}}</p>
<form method="post"><input type="hidden" name="what" value="details">
<label>Home Address<textarea name="address" rows="3" maxlength="500" autocomplete="street-address"></textarea></label>
<label>Private Phone<input name="phone" type="tel" autocomplete="tel" maxlength="60"></label>
<label>Birthday<input name="birthday" type="date" autocomplete="bday"></label>
<label>Emergency Contact<input name="emergencyName" maxlength="120"></label>
<label>Their Phone<input name="emergencyPhone" type="tel" maxlength="60"></label>
<label>Bank Account Holder<input name="bankHolder" maxlength="120"></label>
<label>Bank<input name="bankName" maxlength="120"></label>
<label>Account Number or IBAN<small> Someone checks it with you before it is used.</small><input name="bankNumber" maxlength="80" autocomplete="off"></label>
<button type="submit">Save My Details</button></form></section>
<p><small>This link is yours alone. It works until {{.Until}}.</small></p>{{end}}
</main></body></html>`))

type guestView struct {
	Title, Intro, Closed, Error, Done, Path, Until string
	Documents                                      []Document
	Policies                                       []Policy
	Saved                                          bool
}

func showGuest(w http.ResponseWriter, status int, v guestView) {
	h := w.Header()
	guestHeaders(h)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = guestPages.Execute(w, v)
}

func guestHeaders(h http.Header) {
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
}

// guest finds whose link a request has, or answers it.
func (m *Module) guest(w http.ResponseWriter, r *http.Request) (context.Context, Person, string, bool) {
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	ctx := tenant.AsPlatform(r.Context())
	if !m.visits.allow("start "+platform.ClientIP(r), m.now(), readsPerMinute) || !m.visits.allow("start", m.now(), allLeadsPerMinute*readsPerMinute) {
		w.Header().Set("Retry-After", "60")
		showGuest(w, 429, guestView{Title: "Please Wait a Minute", Closed: "Too many tries at once. Try again in a minute."})
		return ctx, Person{}, "", false
	}
	var id, until string
	key := r.PathValue("key")
	err := pgx.ErrNoRows
	if len(key) == 43 {
		err = m.DB.QueryRow(ctx, `UPDATE business_guests SET seen_at=now() WHERE digest=$1 AND until_on>=$2 RETURNING person_id::text,until_on::text`, digestOf(key), m.today()).Scan(&id, &until)
	}
	var p Person
	if err == nil {
		p, err = m.personByID(ctx, m.DB, id)
	}
	if err != nil || p.State == "left" {
		showGuest(w, 404, guestView{Title: "This Link Does Not Work", Closed: "It may have ended, or a newer one was made. Ask whoever sent it to you."})
		return ctx, p, "", false
	}
	return ctx, p, until, true
}

func (m *Module) guestPage(w http.ResponseWriter, r *http.Request) {
	if ctx, p, until, ok := m.guest(w, r); ok {
		m.showStart(ctx, w, r, p, until, 200, "", "")
	}
}

func (m *Module) showStart(ctx context.Context, w http.ResponseWriter, r *http.Request, p Person, until string, status int, problem, done string) {
	v := guestView{Title: "Welcome, " + p.Name, Error: problem, Done: done, Path: "/public/start/" + r.PathValue("key"), Until: longDay(until)}
	if p.State == "starting" {
		v.Intro = "You start on " + longDay(p.StartedOn) + ". Please finish these before then."
	}
	var err error
	if v.Documents, err = m.documents(ctx, m.DB, `AND d.person_id=$2 AND d.visible ORDER BY d.signing AND d.signed_at IS NULL DESC,d.created_at`, p.ID); err == nil {
		v.Policies, err = m.toAccept(ctx, m.DB, p)
	}
	for i := range v.Policies {
		if err == nil {
			err = m.DB.QueryRow(ctx, `SELECT body FROM business_policies WHERE id=$1`, v.Policies[i].ID).Scan(&v.Policies[i].Body)
		}
	}
	if err == nil {
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_private WHERE person_id=$1)`, p.ID).Scan(&v.Saved)
	}
	if err != nil {
		slog.ErrorContext(ctx, "Business: a guest's page failed", "error", err)
		showGuest(w, 500, guestView{Title: "Something Went Wrong", Closed: "Try again in a minute."})
		return
	}
	showGuest(w, status, v)
}

func (m *Module) guestDocument(w http.ResponseWriter, r *http.Request) {
	ctx, p, _, ok := m.guest(w, r)
	if !ok {
		return
	}
	list, err := m.documents(ctx, m.DB, `AND d.id::text=$2 AND d.person_id=$3 AND d.visible`, r.PathValue("document"), p.ID)
	var b []byte
	if err == nil && len(list) == 1 {
		b, err = m.documentFile(ctx, m.DB, list[0].ID)
	}
	if err != nil || len(list) != 1 {
		showGuest(w, 404, guestView{Title: "Not Found", Closed: "This document is not here any more. Go back and load the page again."})
		return
	}
	guestHeaders(w.Header())
	_, _ = sendFile(w, plainName(list[0].FileName), list[0].FileType, b)
}

func (m *Module) guestSend(w http.ResponseWriter, r *http.Request) {
	ctx, p, until, ok := m.guest(w, r)
	if !ok {
		return
	}
	if !m.visits.allow("start send "+platform.ClientIP(r), m.now(), 20) {
		m.showStart(ctx, w, r, p, until, 429, "Too many tries at once. Try again in a minute.", "")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		m.showStart(ctx, w, r, p, until, 400, "That was too long, or could not be read.", "")
		return
	}
	f := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	record := func(tx pgx.Tx, action string, details any) error {
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: p.Name + " (private link)", Action: action, Resource: p.Name, Outcome: "success", Address: platform.ClientIP(r), Details: details})
	}
	var err error
	done := ""
	switch f("what") {
	case "sign":
		in := SignInput{f("name"), f("digest")}
		if err = tidyAll(tidy{"Your name", &in.Name, 120}); err != nil {
			break
		}
		var d Document
		d, err = m.sign(ctx, p, f("id"), in, platform.ClientIP(r), func(tx pgx.Tx, d Document) error {
			return record(tx, "business.document.sign", map[string]string{"document": d.Name, "digest": d.Digest})
		})
		done = "Thank you. You signed " + d.Name + "."
	case "policy":
		version, _ := strconv.Atoi(f("version"))
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			title, err := m.accept(ctx, tx, p, f("id"), version, platform.ClientIP(r))
			if err != nil {
				return err
			}
			done = "Thank you. You accepted " + title + "."
			return record(tx, "business.policy.accept", map[string]any{"policy": title, "version": version})
		})
	case "details":
		err = m.guestDetails(ctx, p, f, record)
		done = "Your details were saved."
	default:
		err = bad("That could not be read")
	}
	var no *refusal
	switch {
	case errors.As(err, &no):
		m.showStart(ctx, w, r, p, until, no.status, no.message+".", "")
	case errors.Is(err, pgx.ErrNoRows):
		m.showStart(ctx, w, r, p, until, 404, "That is not here any more.", "")
	case err != nil:
		slog.ErrorContext(ctx, "Business: a guest's form failed", "error", err)
		m.showStart(ctx, w, r, p, until, 500, "Something went wrong. Try again in a minute.", "")
	default:
		m.showStart(ctx, w, r, p, until, 200, "", done)
	}
}

// guestDetails takes the details someone filled in. Empty ones stay as
// they are, and bank details wait for a check like every other change.
func (m *Module) guestDetails(ctx context.Context, p Person, f func(string) string, record func(pgx.Tx, string, any) error) error {
	waits := false
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		d, err := m.readPrivate(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		in := d.PrivateInput
		for name, v := range map[string]*string{"address": &in.Address, "phone": &in.Phone, "birthday": &in.Birthday, "emergencyName": &in.EmergencyName, "emergencyPhone": &in.EmergencyPhone} {
			if s := f(name); s != "" {
				*v = s
			}
		}
		bank := in.Bank
		in.Bank = Bank{f("bankHolder"), f("bankName"), f("bankNumber")}
		if err = in.check(); err != nil {
			return err
		}
		fresh := in.Bank
		in.Bank = bank
		newBank, by := d.NewBank, d.BankBy
		if fresh.Number != "" && fresh != bank {
			newBank, by, waits = &fresh, p.Name, true
		}
		changed := changedDetails(d.PrivateInput, in)
		if len(changed) == 0 && !waits {
			return bad("Fill in at least one of your details")
		}
		if err = m.writePrivate(ctx, tx, p.ID, p.Name, in, newBank, by); err != nil {
			return err
		}
		return record(tx, "business.private.update", map[string]any{"changed": changed, "newBank": waits})
	})
	if err == nil && waits {
		m.tellBank(ctx, p)
	}
	return err
}
