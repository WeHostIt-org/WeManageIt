package business

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The page where a customer reads a quote, asks about it, and accepts or
// declines it. It needs no account: the private link is the key, and only
// its digest is kept.

const paperStyle = `<style>:root{color-scheme:light dark}*{box-sizing:border-box}body{font:16px/1.5 system-ui,sans-serif;margin:0;padding:24px 16px}main{max-width:760px;margin:0 auto}
h1{font-size:26px;line-height:1.25;margin:0 0 4px;text-wrap:balance}h2{font-size:18px;margin:0 0 12px}section{border-top:1px solid #6b7280;padding:20px 0}p{margin:0 0 12px}.pre{white-space:pre-line;overflow-wrap:anywhere}
.two{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:16px;margin:16px 0}table{width:100%;border-collapse:collapse;font-variant-numeric:tabular-nums}th,td{text-align:left;padding:10px 8px;border-bottom:1px solid #6b7280;vertical-align:top}td small{display:block}.n{text-align:right;white-space:nowrap}tfoot td{border:0;padding:8px;font-weight:600}
label{display:block;margin:0 0 16px;font-weight:600}label small{font-weight:400;display:block}input,textarea{display:block;width:100%;font:inherit;font-weight:400;padding:10px 12px;margin-top:4px;border:1px solid #6b7280;border-radius:8px}.ok{display:flex;gap:10px;font-weight:400}.ok input{width:22px;height:22px;flex:none;margin:1px 0 0}
button,.file{display:inline-block;font:inherit;font-weight:600;line-height:44px;min-height:44px;padding:0 20px;border:0;border-radius:8px;background:#0b5c7a;color:#fff;cursor:pointer;text-decoration:none}button.plain,.file{background:transparent;color:inherit;box-shadow:inset 0 0 0 1px #6b7280}summary{cursor:pointer;font-weight:600;min-height:44px;line-height:44px}
:focus-visible{outline:3px solid #0b84ad;outline-offset:2px}.no{border:1px solid #b42318;border-radius:8px;padding:10px 12px}.yes{border:1px solid #18794e;border-radius:8px;padding:10px 12px}.talk{margin:0 0 12px;padding:0;list-style:none}.talk li{margin:0 0 12px}
@media(max-width:520px){th:nth-child(3),td.price{display:none}}</style>`

var quotePages = template.Must(template.New("quote").Funcs(template.FuncMap{"day": longDay, "billed": func(s string) string { return billedLabels[s] }, "some": func(s string) bool { return cash(s) > 0 }, "money": func(c, s string) string { return money(c, cash(s)) }, "plain": plainNumber}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>{{.Title}}</title>` + paperStyle + `</head>
<body><main><h1>{{.Title}}</h1>{{if .Closed}}<p>{{.Closed}}</p>{{else}}{{with .Paper}}
<p>{{.Name}}</p>{{if $.Error}}<p class="no" role="alert">{{$.Error}}</p>{{end}}{{if $.Done}}<p class="yes" role="status">{{$.Done}}</p>{{end}}
<div class="two"><div><b>{{.Sender}}</b><div class="pre">{{.SenderAddress}}</div></div><div>For <b>{{.Company}}</b>{{if .Contact}}<div>{{.Contact}}</div>{{end}}<div class="pre">{{.Address}}</div></div></div>
<p>From {{day .Date}}, valid until <b>{{day .ValidUntil}}</b>.{{if .Replaces}} It replaces {{.Replaces}}.{{end}}</p>
{{if .Intro}}<p class="pre">{{.Intro}}</p>{{end}}{{if $.Term}}<p>Contract: {{$.Term}}.{{if .Hours}} {{.Hours}} hours a month are included.{{end}}</p>{{end}}
<table><thead><tr><th scope="col">Service</th><th scope="col" class="n">Quantity</th><th scope="col" class="n">Price</th><th scope="col" class="n">Amount</th></tr></thead><tbody>
{{range .Lines}}<tr><td>{{.Name}}<small>{{billed .Billed}}</small></td>{{if eq .Billed "hour"}}<td class="n">As Used</td><td class="n price">{{.Price}}</td><td class="n">{{.Price}}</td>{{else}}<td class="n">{{.Quantity}}</td><td class="n price">{{.Price}}</td><td class="n">{{.Total}}</td>{{end}}</tr>{{end}}</tbody></table>
<table><tfoot>{{if some .Discount}}<tr><td class="n">Discount</td><td class="n">{{plain .Discount}}%</td></tr>{{end}}{{if some .Month}}<tr><td class="n">Each Month, Before Tax</td><td class="n">{{money .Currency .Month}}</td></tr>{{end}}{{if some .Year}}<tr><td class="n">Each Year, Before Tax</td><td class="n">{{money .Currency .Year}}</td></tr>{{end}}{{if some .Once}}<tr><td class="n">Once, Before Tax</td><td class="n">{{money .Currency .Once}}</td></tr>{{end}}</tfoot></table>
<p><a class="file" href="{{$.Path}}/pdf">Download PDF</a></p>
{{if .Terms}}<section><details><summary>{{.Terms}}</summary><div class="pre">{{.TermsBody}}</div></details></section>{{end}}
{{if or $.Talk $.Open}}<section><h2>Questions</h2>{{if $.Talk}}<ul class="talk">{{range $.Talk}}<li><b>{{.Name}}</b>, {{.At.UTC.Format "January 2, 2006"}}<div class="pre">{{.Body}}</div></li>{{end}}</ul>{{end}}
{{if $.Open}}<form method="post"><input type="hidden" name="what" value="ask"><label>Your Name<input name="name" autocomplete="name" maxlength="120" required></label><label>Your Question<textarea name="body" rows="3" maxlength="4000" required></textarea></label><button type="submit" class="plain">Ask a Question</button></form>{{end}}</section>{{end}}
{{if $.Open}}<section><h2>Accept This Quote</h2><form method="post"><input type="hidden" name="what" value="accept"><input type="hidden" name="digest" value="{{$.Digest}}">
<label>Your Full Name<input name="name" autocomplete="name" maxlength="120" required></label><label>Your Order Number<small>{{if $.OrderNumber}}Your invoices need one.{{else}}Only if your company uses one.{{end}}</small><input name="order" maxlength="60"{{if $.OrderNumber}} required{{end}}></label>
<label class="ok"><input type="checkbox" name="may" value="yes" required><span>I may accept this for {{.Company}}{{if .Terms}}, and accept {{.Terms}}{{end}}</span></label><button type="submit">Accept Quote</button>
<p><small>Your name, the time, your internet address and a fingerprint of this quote are kept with it.</small></p></form>
<details><summary>Decline This Quote</summary><form method="post"><input type="hidden" name="what" value="decline"><label>Your Name<input name="name" autocomplete="name" maxlength="120" required></label><label>Why<small>Optional, but it helps us.</small><textarea name="body" rows="2" maxlength="1000"></textarea></label><button type="submit" class="plain">Decline Quote</button></form></details></section>{{end}}
<p><small>This link is private. Anyone who has it can read and answer this quote.</small></p>{{end}}{{end}}</main></body></html>`))

type quoteView struct {
	Title, Closed, Error, Done, Path, Term, Digest string
	Paper                                          *QuotePaper
	Talk                                           []QuoteTalk
	// Open says that it can still be answered.
	Open, OrderNumber bool
}

func showQuote(w http.ResponseWriter, status int, v quoteView) {
	showPrivate(w, status, func() { _ = quotePages.Execute(w, v) })
}

// showPrivate writes a page behind a private link.
func showPrivate(w http.ResponseWriter, status int, page func()) {
	h := w.Header()
	guestHeaders(h)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	page()
}

// private prepares a request to a private link, and says when there are too
// many.
func (m *Module) private(r *http.Request, what string, most int) (context.Context, bool) {
	// Who is signed in here says nothing about who has the link.
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	return tenant.AsPlatform(r.Context()), m.visits.allow(what+" "+platform.ClientIP(r), m.now(), most) && m.visits.allow(what, m.now(), allLeadsPerMinute*most)
}

const slowDown = "Too many tries at once. Try again in a minute."

// linked finds the quote of a private link, or answers the request.
func (m *Module) linked(w http.ResponseWriter, r *http.Request, what string, most int) (context.Context, Quote, bool) {
	ctx, ok := m.private(r, what, most)
	if !ok {
		w.Header().Set("Retry-After", "60")
		showQuote(w, 429, quoteView{Title: "Please Wait a Minute", Closed: slowDown})
		return ctx, Quote{}, false
	}
	var id string
	key := r.PathValue("key")
	err := pgx.ErrNoRows
	if len(key) == 43 {
		err = m.DB.QueryRow(ctx, `UPDATE business_quotes SET opened_at=COALESCE(opened_at,$2) WHERE link=$1 RETURNING id::text`, digestOf(key), m.now()).Scan(&id)
	}
	var x Quote
	if err == nil {
		x, err = m.quote(ctx, m.DB, id, "")
	}
	if err != nil || x.State == "withdrawn" {
		if err != nil && err != pgx.ErrNoRows {
			slog.ErrorContext(ctx, "Business: a quote's page failed", "error", err)
		}
		showQuote(w, 404, quoteView{Title: "This Link Does Not Work", Closed: "The quote may have been withdrawn, or a newer link was made. Ask whoever sent it to you."})
		return ctx, x, false
	}
	return ctx, x, true
}

func (m *Module) quoteOpen(w http.ResponseWriter, r *http.Request) {
	if ctx, x, ok := m.linked(w, r, "quote", readsPerMinute); ok {
		m.showLinked(ctx, w, r, x, 200, "", "")
	}
}

func (m *Module) showLinked(ctx context.Context, w http.ResponseWriter, r *http.Request, x Quote, status int, problem, done string) {
	p, err := m.paper(ctx, m.DB, x)
	v := quoteView{Title: "Quote " + x.Number, Error: problem, Done: done, Path: "/public/quote/" + r.PathValue("key"), Term: p.term(), Digest: x.Digest, Paper: &p, Open: x.State == "sent"}
	if err == nil {
		v.Talk, err = m.talk(ctx, m.DB, x.ID)
	}
	if err == nil {
		var c Company
		if c, err = companyByID(ctx, m.DB, x.CompanyID); err == nil {
			v.OrderNumber = c.Billing.OrderNumber
		}
	}
	if err != nil {
		slog.ErrorContext(ctx, "Business: a quote's page failed", "error", err)
		showQuote(w, 500, quoteView{Title: "Something Went Wrong", Closed: "Try again in a minute."})
		return
	}
	if done == "" {
		switch x.State {
		case "accepted":
			v.Done = x.AnsweredBy + " accepted this quote on " + x.ClosedAt.UTC().Format("January 2, 2006") + "."
		case "declined":
			v.Done = "This quote was declined on " + x.ClosedAt.UTC().Format("January 2, 2006") + "."
		case "expired":
			v.Error = "This quote was valid until " + longDay(x.ValidUntil) + ". Ask " + p.Sender + " for a new one."
		case "replaced":
			v.Error = "A newer quote took the place of this one."
		}
	}
	showQuote(w, status, v)
}

func (m *Module) quoteOpenPDF(w http.ResponseWriter, r *http.Request) {
	ctx, x, ok := m.linked(w, r, "quote", readsPerMinute)
	if !ok {
		return
	}
	p, err := m.paper(ctx, m.DB, x)
	var file []byte
	name := ""
	if err == nil {
		file, name, err = p.file()
	}
	if err != nil {
		slog.ErrorContext(ctx, "Business: a quote's file failed", "error", err)
		showQuote(w, 500, quoteView{Title: "Something Went Wrong", Closed: "Try again in a minute."})
		return
	}
	guestHeaders(w.Header())
	_, _ = sendFile(w, plainName(name), "application/pdf", file)
}

// quoteAnswer takes what a customer sends: a question, a yes or a no.
func (m *Module) quoteAnswer(w http.ResponseWriter, r *http.Request) {
	ctx, x, ok := m.linked(w, r, "quote send", 20)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		m.showLinked(ctx, w, r, x, 400, "That was too long, or could not be read.", "")
		return
	}
	f := func(name string) string { return r.PostForm.Get(name) }
	in, what := QuoteClose{Name: f("name"), OrderNumber: f("order"), Note: f("body")}, f("what")
	err := tidyAll(tidy{"Your name", &in.Name, 120}, tidy{"The order number", &in.OrderNumber, 60})
	if err == nil && in.Name == "" {
		err = bad("Write your name")
	}
	most := 1000
	if what == "ask" {
		most = 4000
	}
	if err == nil {
		in.Note, err = block("What you wrote", in.Note, most)
	}
	done, follow, note := "", func() {}, Note{}
	if err == nil {
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
			if x, err = m.quote(ctx, tx, x.ID, lockQuote); err != nil {
				return err
			}
			if x.State != "sent" {
				return conflict("This quote cannot be answered any more")
			}
			link := "/#Business%20quotes?quote=" + x.ID
			action := ""
			switch what {
			case "ask":
				if in.Note == "" {
					return bad("Write your question")
				}
				var n int
				if err = tx.QueryRow(ctx, `SELECT count(*) FROM business_quote_talk WHERE tenant_id=$1 AND quote_id=$2 AND NOT ours`, owner(ctx), x.ID).Scan(&n); err != nil {
					return err
				}
				if n >= 50 {
					return conflict("There are many questions already. Please call us")
				}
				if _, err = tx.Exec(ctx, `INSERT INTO business_quote_talk(tenant_id,id,quote_id,ours,name,body,at) VALUES($1,$2,$3,false,$4,$5,$6)`, owner(ctx), platform.ID(), x.ID, in.Name, in.Note, m.now()); err != nil {
					return err
				}
				action, done, note = "business.quote.question", "Your question was sent. The answer shows here.", Note{"business.quote", in.Name + " asks about " + x.Number, first(in.Note, 200), link}
			case "accept":
				if f("may") != "yes" {
					return bad("Tick that you may accept this quote")
				}
				if f("digest") != x.Digest {
					return conflict("This quote changed. Read it again before you accept it")
				}
				c, err := companyByID(ctx, tx, x.CompanyID)
				if err != nil {
					return err
				}
				if c.Billing.OrderNumber && in.OrderNumber == "" {
					return bad("Write your order number: your invoices need one")
				}
				in.State, in.Note = "accepted", ""
				if follow, err = m.settleQuote(ctx, tx, x, in, in.Name, platform.ClientIP(r)); err != nil {
					return err
				}
				action, done, note = "business.quote.accepted", "Thank you. You accepted this quote.", Note{"business.quote", x.Company + " accepted " + x.Number, "By " + in.Name + ". The contract is ready.", link}
			case "decline":
				in.State = "declined"
				if follow, err = m.settleQuote(ctx, tx, x, in, in.Name, platform.ClientIP(r)); err != nil {
					return err
				}
				action, done, note = "business.quote.declined", "Thank you for telling us. The quote is declined.", Note{"business.quote", x.Company + " declined " + x.Number, first(in.Note, 200), link}
			default:
				return bad("That could not be read")
			}
			return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: in.Name + " (private link)", Action: action, Resource: x.Company + "/" + x.Number, Outcome: "success", Address: platform.ClientIP(r), Details: map[string]string{"digest": x.Digest, "order": in.OrderNumber}})
		})
	}
	var no *refusal
	if errors.As(err, &no) {
		m.showLinked(ctx, w, r, x, no.status, no.message+".", "")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "Business: an answer to a quote was not kept", "error", err)
		m.showLinked(ctx, w, r, x, 500, "Something went wrong here. Try again in a minute.", "")
		return
	}
	follow()
	m.tellAuthor(ctx, x, note)
	if x, err = m.quote(ctx, m.DB, x.ID, ""); err == nil {
		m.showLinked(ctx, w, r, x, 200, "", done)
	}
}

// tellAuthor tells whoever wrote a quote, or else everyone who manages
// contracts.
func (m *Module) tellAuthor(ctx context.Context, x Quote, n Note) {
	n.Body = strings.TrimSpace(n.Body)
	if x.author != "" && m.Can != nil && (m.Can(ctx, x.author, ContractsRead) || m.Can(ctx, x.author, ContractsManage)) {
		m.tellAll(ctx, []string{x.author}, n)
		return
	}
	m.tellHolders(ctx, ContractsManage, "", n)
}
