package business

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// LeadInput is someone who asked about your services.
type LeadInput struct {
	// Name is the company, or the person when there is none.
	Name    string `json:"name"`
	Person  string `json:"person"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Message string `json:"message"`
	OwnerID string `json:"ownerId"`
}

// Lead is a lead that waits, or what became of it.
type Lead struct {
	ID string `json:"id"`
	LeadInput
	Owner string `json:"owner"`
	// Source is form or added.
	Source string `json:"source"`
	// NewsAt is when they agreed to news and offers, or null.
	NewsAt *time.Time `json:"newsAt"`
	// Spam says it looks like spam.
	Spam bool `json:"spam"`
	// State is new, deal or unfit.
	State     string     `json:"state"`
	DealID    string     `json:"dealId"`
	CreatedAt time.Time  `json:"createdAt"`
	ClosedAt  *time.Time `json:"closedAt"`
}

// LeadList is leads, newest first.
type LeadList struct {
	Leads []Lead `json:"leads"`
	// Waiting counts every new one that does not look like spam.
	Waiting int `json:"waiting"`
}

// LeadChange gives a lead to someone, or says whether it fits.
type LeadChange struct {
	OwnerID string `json:"ownerId"`
	// State is new or unfit.
	State string `json:"state"`
}

// LeadRule gives leads that mention some words to a person.
type LeadRule struct {
	Words    string `json:"words"`
	PersonID string `json:"personId"`
}

// LeadFormInput is the form on your website, and who gets what it brings.
type LeadFormInput struct {
	Open   bool   `json:"open"`
	Title  string `json:"title"`
	Thanks string `json:"thanks"`
	// Share is turns, rules or nobody.
	Share string `json:"share"`
	// People take turns, in this order.
	People []string   `json:"people"`
	Rules  []LeadRule `json:"rules"`
	// KeepDays is how long a lead that is not a fit stays.
	KeepDays int `json:"keepDays"`
}

// LeadForm is the form with its address.
type LeadForm struct {
	LeadFormInput
	// URL is where the form is, for a link or a frame on a website.
	URL string `json:"url"`
	key string
}

// LeadDeal is what a lead became.
type LeadDeal struct {
	DealID    string `json:"dealId"`
	CompanyID string `json:"companyId"`
}

const leadSelect = `SELECT l.id::text,l.name,l.person,l.email,l.phone,l.message,COALESCE(l.owner_id::text,''),COALESCE(p.name,''),l.source,l.news_at,l.spam,l.state,COALESCE(l.deal_id::text,''),l.created_at,l.closed_at
 FROM business_leads l LEFT JOIN business_people p ON p.id=l.owner_id WHERE l.tenant_id=$1`

func scanLead(row pgx.CollectableRow) (l Lead, err error) {
	return l, row.Scan(&l.ID, &l.Name, &l.Person, &l.Email, &l.Phone, &l.Message, &l.OwnerID, &l.Owner, &l.Source, &l.NewsAt, &l.Spam, &l.State, &l.DealID, &l.CreatedAt, &l.ClosedAt)
}

func leadByID(ctx context.Context, q querier, id string) (Lead, error) {
	rows, err := q.Query(ctx, leadSelect+` AND l.id::text=$2 FOR UPDATE OF l`, owner(ctx), id)
	if err != nil {
		return Lead{}, err
	}
	l, err := pgx.CollectExactlyOneRow(rows, scanLead)
	if errors.Is(err, pgx.ErrNoRows) {
		err = &refusal{404, "Lead not found"}
	}
	return l, err
}

func (m *Module) listLeads(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, state := r.Context(), r.URL.Query().Get("state")
	if state == "" {
		state = "new"
	}
	if !slices.Contains([]string{"new", "deal", "unfit"}, state) {
		return nil, bad("state is new, deal or unfit")
	}
	out := LeadList{Leads: []Lead{}}
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM business_leads WHERE tenant_id=$1 AND state='new' AND NOT spam`, owner(ctx)).Scan(&out.Waiting); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, leadSelect+` AND l.state=$2 ORDER BY l.spam,l.created_at DESC,l.id LIMIT 500`, owner(ctx), state)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanLead)
	if list != nil {
		out.Leads = list
	}
	return out, err
}

func (l *LeadInput) check() error {
	if err := tidyAll(tidy{"The company or name", &l.Name, 120}, tidy{"The person", &l.Person, 120}, tidy{"The email address", &l.Email, 254}, tidy{"The phone number", &l.Phone, 60}); err != nil {
		return err
	}
	if l.Name == "" {
		l.Name = l.Person
	}
	if l.Name == "" {
		return bad("Write a company or a name")
	}
	if err := checkEmail(l.Email); err != nil {
		return err
	}
	var err error
	l.Message, err = block("What they need", l.Message, 5000)
	return err
}

func (m *Module) addLead(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LeadInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	var out Lead
	err := pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) (err error) {
		if out, err = m.putLead(r.Context(), tx, who(r), in, "added", nil); err != nil {
			return err
		}
		return audit(r.Context(), tx, r, "business.lead.create", out.ID, nil, nil)
	})
	if err == nil {
		m.tellLead(r.Context(), out, platform.CurrentUser(r).ID)
	}
	return out, err
}

// putLead stores a checked lead and gives it to someone.
func (m *Module) putLead(ctx context.Context, tx pgx.Tx, by string, in LeadInput, source string, news *time.Time) (Lead, error) {
	spam := source == "form" && looksLikeSpam(in)
	if in.OwnerID == "" && !spam {
		var err error
		if in.OwnerID, err = m.share(ctx, tx, in); err != nil {
			return Lead{}, err
		}
	} else if _, err := accountOf(ctx, tx, in.OwnerID); err != nil {
		return Lead{}, err
	}
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO business_leads(tenant_id,id,name,person,email,phone,message,source,news_at,spam,owner_id,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12)`,
		owner(ctx), id, in.Name, in.Person, in.Email, in.Phone, in.Message, source, news, spam, in.OwnerID, by); err != nil {
		return Lead{}, err
	}
	return leadByID(ctx, tx, id)
}

// share chooses who gets a lead: whoever's turn it is, whoever a rule
// names, or nobody. People who left are skipped.
func (m *Module) share(ctx context.Context, tx pgx.Tx, in LeadInput) (string, error) {
	f, err := leadForm(ctx, tx, true)
	if err != nil {
		return "", err
	}
	here := func(ids []string) (map[string]bool, error) {
		rows, err := tx.Query(ctx, `SELECT id::text FROM business_people WHERE tenant_id=$1 AND id::text=ANY($2) AND (left_on IS NULL OR left_on>=$3)`, owner(ctx), ids, m.today())
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		out := map[string]bool{}
		for _, id := range list {
			out[id] = true
		}
		return out, err
	}
	switch f.Share {
	case "rules":
		text := strings.ToLower(strings.Join([]string{in.Name, in.Person, in.Email, in.Message}, "\n"))
		ids := []string{}
		for _, x := range f.Rules {
			ids = append(ids, x.PersonID)
		}
		working, err := here(ids)
		if err != nil {
			return "", err
		}
		for _, x := range f.Rules {
			if working[x.PersonID] && slices.ContainsFunc(strings.Split(strings.ToLower(x.Words), ","), func(w string) bool {
				w = strings.TrimSpace(w)
				return w != "" && strings.Contains(text, w)
			}) {
				return x.PersonID, nil
			}
		}
	case "turns":
		working, err := here(f.People)
		if err != nil || len(working) == 0 {
			return "", err
		}
		var last string
		if err = tx.QueryRow(ctx, `SELECT COALESCE(last_person::text,'') FROM business_lead_form WHERE tenant_id=$1`, owner(ctx)).Scan(&last); err != nil {
			return "", err
		}
		at := slices.Index(f.People, last)
		for i := range f.People {
			id := f.People[(at+1+i)%len(f.People)]
			if working[id] {
				_, err = tx.Exec(ctx, `UPDATE business_lead_form SET last_person=$2 WHERE tenant_id=$1`, owner(ctx), id)
				return id, err
			}
		}
	}
	return "", nil
}

var (
	linkText  = regexp.MustCompile(`(?i)https?://|www\.|\[url`)
	spamWords = regexp.MustCompile(`(?i)\b(seo|backlinks?|guest posts?|casino|viagra|crypto(currency)? investment|web traffic|visitors (a|per) (day|month)|rank(ing)? (higher|first|on google)|first page of google)\b`)
)

// looksLikeSpam marks a lead, and never drops it: a person decides.
func looksLikeSpam(l LeadInput) bool {
	text := l.Name + "\n" + l.Person + "\n" + l.Message
	return spamWords.MatchString(text) || len(linkText.FindAllString(text, 3)) >= 3 || linkText.MatchString(l.Name+l.Person)
}

// tellLead tells whoever got a lead, unless they gave it to themselves.
func (m *Module) tellLead(ctx context.Context, l Lead, by string) {
	account, err := accountOf(ctx, m.DB, l.OwnerID)
	if err != nil || account == "" || account == by || m.Tell == nil {
		return
	}
	if err = m.Tell(ctx, account, Note{Type: "business.lead.new", Title: "New Lead: " + l.Name, Body: first(l.Message, 200), Link: "#Business%20deals?view=leads"}); err != nil {
		slog.WarnContext(ctx, "Business: a note about a lead was not sent", "error", err)
	}
}

func (m *Module) changeLead(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LeadChange](w, r)
	if !ok {
		return answered{}, nil
	}
	if in.State != "new" && in.State != "unfit" {
		return nil, bad("state is new or unfit")
	}
	ctx := r.Context()
	var before, out Lead
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
		if before, err = leadByID(ctx, tx, r.PathValue("lead")); err != nil {
			return err
		}
		if before.State == "deal" {
			return conflict("%s is a deal already", before.Name)
		}
		if _, err = accountOf(ctx, tx, in.OwnerID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE business_leads SET owner_id=NULLIF($3,'')::uuid,closed_at=CASE WHEN $4='new' THEN NULL WHEN state=$4 THEN closed_at ELSE now() END,state=$4 WHERE tenant_id=$1 AND id=$2`, owner(ctx), before.ID, in.OwnerID, in.State); err != nil {
			return err
		}
		if out, err = leadByID(ctx, tx, before.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.lead.update", out.ID, map[string]string{"state": before.State, "ownerId": before.OwnerID}, in)
	})
	if err == nil && out.State == "new" && out.OwnerID != before.OwnerID {
		m.tellLead(ctx, out, platform.CurrentUser(r).ID)
	}
	return out, err
}

func (m *Module) deleteLead(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		l, err := leadByID(ctx, tx, r.PathValue("lead"))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_leads WHERE tenant_id=$1 AND id=$2`, owner(ctx), l.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.lead.delete", l.ID, nil, nil)
	})
}

// leadToDeal makes a deal of a lead, with a prospect and a contact when
// they are not here yet.
func (m *Module) leadToDeal(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var out LeadDeal
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		l, err := leadByID(ctx, tx, r.PathValue("lead"))
		if err != nil {
			return err
		}
		if l.State == "deal" {
			return conflict("%s is a deal already", l.Name)
		}
		err = tx.QueryRow(ctx, `SELECT id::text FROM business_companies WHERE tenant_id=$1 AND lower(name)=lower($2) ORDER BY archived_at NULLS FIRST,created_at LIMIT 1`, owner(ctx), l.Name).Scan(&out.CompanyID)
		if errors.Is(err, pgx.ErrNoRows) {
			var c Company
			if c, err = m.putCompany(ctx, tx, who(r), nil, CompanyInput{Name: l.Name, Kind: "prospect", OwnerID: l.OwnerID}); err == nil {
				out.CompanyID, err = c.ID, audit(ctx, tx, r, "business.company.create", c.Name, nil, c)
			}
		}
		if err != nil {
			return err
		}
		if l.Person != "" || l.Email != "" {
			if err = m.leadContact(ctx, tx, who(r), out.CompanyID, l); err != nil {
				return err
			}
		}
		reply := l.Person
		if reply == "" {
			reply = l.Name
		}
		if out.DealID, err = newDeal(ctx, tx, who(r), out.CompanyID, DealInput{Name: "First contact", Stage: "new", Value: "0", Per: "month", NextStep: "Reply to " + reply, OwnerID: l.OwnerID, Notes: l.Message}); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE business_leads SET state='deal',deal_id=$3,closed_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), l.ID, out.DealID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.lead.deal", l.Name, nil, out)
	})
}

func (m *Module) leadContact(ctx context.Context, tx pgx.Tx, by, company string, l Lead) error {
	list, err := m.contacts(ctx, tx, company, "")
	if err != nil {
		return err
	}
	for _, k := range list {
		if l.Email != "" && key(k.Email) == key(l.Email) || l.Email == "" && key(k.Name) == key(l.Person) {
			_, err = tx.Exec(ctx, `UPDATE business_contacts SET news_at=COALESCE($3,news_at) WHERE tenant_id=$1 AND id=$2`, owner(ctx), k.ID, l.NewsAt)
			return err
		}
	}
	in := ContactInput{Name: l.Person, Email: l.Email, Phone: l.Phone, Main: len(list) == 0}
	if in.Name == "" {
		in.Name = l.Email
	}
	if in.Name = first(in.Name, 120); in.Name == "" {
		return nil
	}
	k, err := m.putContact(ctx, tx, by, company, nil, in)
	if err == nil && l.NewsAt != nil {
		_, err = tx.Exec(ctx, `UPDATE business_contacts SET news_at=$3 WHERE tenant_id=$1 AND id=$2`, owner(ctx), k.ID, l.NewsAt)
	}
	return err
}

// dropLeads deletes leads that were not a fit, once their time is up.
func (m *Module) dropLeads(ctx context.Context) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM business_leads WHERE tenant_id=$1 AND state='unfit' AND closed_at<$2::timestamptz-make_interval(days=>COALESCE((SELECT keep_days FROM business_lead_form WHERE tenant_id=$1),90))`, owner(ctx), m.now())
	return err
}

// leadForm reads the form; without one yet it is closed and has no address.
func leadForm(ctx context.Context, q querier, lock bool) (LeadForm, error) {
	f := LeadForm{LeadFormInput: LeadFormInput{Title: "Ask Us About Our Services", Thanks: "Thank you. We will get back to you soon.", Share: "nobody", People: []string{}, Rules: []LeadRule{}, KeepDays: 90}}
	var rules []byte
	text := `SELECT form_key,is_open,title,thanks,share,people::text[],rules,keep_days FROM business_lead_form WHERE tenant_id=$1`
	if lock {
		text += ` FOR UPDATE`
	}
	err := q.QueryRow(ctx, text, owner(ctx)).Scan(&f.key, &f.Open, &f.Title, &f.Thanks, &f.Share, &f.People, &rules, &f.KeepDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(rules, &f.Rules)
}

func (m *Module) address(r *http.Request, path string) string {
	base := ""
	if m.Base != nil {
		base = strings.TrimRight(m.Base(r.Context()), "/")
	}
	if base == "" {
		base = "http://" + r.Host
		if r.TLS != nil {
			base = "https://" + r.Host
		}
	}
	return base + path
}

func (m *Module) readLeadForm(_ http.ResponseWriter, r *http.Request) (any, error) {
	f, err := leadForm(r.Context(), m.DB, false)
	if f.key != "" {
		f.URL = m.address(r, "/public/leads/"+f.key)
	}
	return f, err
}

func (m *Module) saveLeadForm(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LeadFormInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The title", &in.Title, 120}, tidy{"The answer", &in.Thanks, 300}); err != nil {
		return nil, err
	}
	switch {
	case in.Title == "":
		return nil, bad("Give the form a title")
	case !slices.Contains([]string{"turns", "rules", "nobody"}, in.Share):
		return nil, bad("share is turns, rules or nobody")
	case len(in.People) > 50 || len(in.Rules) > 50:
		return nil, bad("At most 50 people and 50 rules")
	case in.Share == "turns" && len(in.People) == 0:
		return nil, bad("Choose who takes turns")
	case in.KeepDays < 1 || in.KeepDays > 730:
		return nil, bad("Leads that are not a fit stay for 1 to 730 days")
	}
	if in.People == nil {
		in.People = []string{}
	}
	if in.Rules == nil {
		in.Rules = []LeadRule{}
	}
	ids := slices.Clone(in.People)
	for i := range in.Rules {
		if err := tidyAll(tidy{"The words", &in.Rules[i].Words, 200}); err != nil {
			return nil, err
		}
		if in.Rules[i].Words == "" {
			return nil, bad("Write the words of each rule")
		}
		ids = append(ids, in.Rules[i].PersonID)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	ctx := r.Context()
	var out LeadForm
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM business_people WHERE tenant_id=$1 AND id::text=ANY($2)`, owner(ctx), ids).Scan(&n); err != nil {
			return err
		}
		if n != len(ids) {
			return bad("Choose people from the directory")
		}
		before, err := leadForm(ctx, tx, true)
		if err != nil {
			return err
		}
		if before.key == "" {
			raw := make([]byte, 18)
			if _, err = rand.Read(raw); err != nil {
				return err
			}
			before.key = base64.RawURLEncoding.EncodeToString(raw)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_lead_form(tenant_id,form_key,is_open,title,thanks,share,people,rules,keep_days,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7::text[]::uuid[],$8,$9,$10)
 ON CONFLICT(tenant_id) DO UPDATE SET is_open=excluded.is_open,title=excluded.title,thanks=excluded.thanks,share=excluded.share,people=excluded.people,rules=excluded.rules,keep_days=excluded.keep_days,updated_by=excluded.updated_by,updated_at=now()`,
			owner(ctx), before.key, in.Open, in.Title, in.Thanks, in.Share, in.People, plain(in.Rules), in.KeepDays, who(r)); err != nil {
			return err
		}
		out = LeadForm{LeadFormInput: in, URL: m.address(r, "/public/leads/"+before.key)}
		return audit(ctx, tx, r, "business.lead_form.update", in.Title, before.LeadFormInput, in)
	})
	return out, err
}

// --- The public form ----------------------------------------------------

// visits count what each address asks of the public form, in memory alone:
// strangers' addresses are not stored.
type visits struct {
	mu     sync.Mutex
	minute int64
	counts map[string]int
}

const (
	readsPerMinute = 60
	leadsPerMinute = 5
	// allLeadsPerMinute is for everyone together.
	allLeadsPerMinute = 60
)

func (v *visits) allow(key string, now time.Time, most int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if minute := now.Unix() / 60; minute != v.minute || v.counts == nil {
		v.minute, v.counts = minute, map[string]int{}
	}
	if _, known := v.counts[key]; !known && len(v.counts) >= 20000 {
		return false
	}
	v.counts[key]++
	return v.counts[key] <= most
}

var leadPages = template.Must(template.New("lead").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}}</title>
<style>:root{color-scheme:light dark}*{box-sizing:border-box}body{font:16px/1.5 system-ui,sans-serif;margin:0;padding:24px 16px}main{max-width:480px;margin:0 auto}
h1{font-size:24px;line-height:1.25;margin:0 0 16px;text-wrap:balance}label{display:block;margin:0 0 16px;font-weight:600}label small{font-weight:400}input,textarea{display:block;width:100%;font:inherit;font-weight:400;padding:10px 12px;margin-top:4px;border:1px solid #6b7280;border-radius:8px}
.ok{display:flex;gap:10px;font-weight:400}.ok input{width:20px;height:20px;flex:none;margin:2px 0 0}button{font:inherit;font-weight:600;min-height:44px;padding:0 20px;border:0;border-radius:8px;background:#0b5c7a;color:#fff;cursor:pointer}
:focus-visible{outline:3px solid #0b84ad;outline-offset:2px}.no{border:1px solid #b42318;border-radius:8px;padding:10px 12px}.hp{position:absolute;left:-9999px}</style></head>
<body><main><h1>{{.Title}}</h1>
{{if .Done}}<p role="status">{{.Done}}</p>{{else if .Closed}}<p>{{.Closed}}</p>{{else}}{{if .Error}}<p class="no" role="alert">{{.Error}}</p>{{end}}
<form method="post">
<label>Your Name<input name="person" autocomplete="name" maxlength="120" required value="{{.In.Person}}"></label>
<label>Company <small>(optional)</small><input name="name" autocomplete="organization" maxlength="120" value="{{.In.Name}}"></label>
<label>Email<input name="email" type="email" autocomplete="email" maxlength="254" required value="{{.In.Email}}"></label>
<label>What Do You Need?<textarea name="message" rows="5" maxlength="5000" required>{{.In.Message}}</textarea></label>
<div class="hp" aria-hidden="true"><label>Website<input name="website" tabindex="-1" autocomplete="off"></label></div>
<label class="ok"><input name="news" type="checkbox" value="yes"{{if .News}} checked{{end}}><span>You may email me news and offers. I can stop this at any time.</span></label>
<button type="submit">Send</button></form>{{end}}
</main></body></html>`))

type leadView struct {
	Title, Done, Closed, Error string
	In                         LeadInput
	News                       bool
}

// showLead writes the page. It keeps no session and knows nobody, so any
// website may show it in a frame.
func showLead(w http.ResponseWriter, status int, v leadView) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors *; base-uri 'none'")
	h.Del("X-Frame-Options")
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = leadPages.Execute(w, v)
}

// openLeadForm finds the open form of a key, or answers the visitor.
func (m *Module) openLeadForm(w http.ResponseWriter, r *http.Request, what string, most int) (context.Context, LeadForm, bool) {
	ctx := r.Context()
	// Nothing about who is signed in here belongs to a stranger's form.
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	if !m.visits.allow(what+" "+platform.ClientIP(r), m.now(), most) || !m.visits.allow(what, m.now(), allLeadsPerMinute*most) {
		w.Header().Set("Retry-After", "60")
		showLead(w, 429, leadView{Title: "Please Wait a Minute", Closed: "Too many people, or too many tries, at once. Go back and send it again in a minute."})
		return ctx, LeadForm{}, false
	}
	var t int64
	k := r.PathValue("key")
	if len(k) < 20 || len(k) > 64 || m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT tenant_id FROM business_lead_form WHERE form_key=$1 AND is_open`, k).Scan(&t) != nil {
		showLead(w, 404, leadView{Title: "This Form Is Not Open", Closed: "It may have closed, or its address may have changed."})
		return ctx, LeadForm{}, false
	}
	ctx = tenant.With(ctx, tenant.ID(t))
	f, err := leadForm(ctx, m.DB, false)
	if err != nil {
		slog.ErrorContext(ctx, "Business: the lead form did not load", "error", err)
		showLead(w, 500, leadView{Title: "Something Went Wrong", Closed: "Try again in a few minutes."})
	}
	return ctx, f, err == nil
}

func (m *Module) leadPage(w http.ResponseWriter, r *http.Request) {
	if _, f, ok := m.openLeadForm(w, r, "read", readsPerMinute); ok {
		showLead(w, 200, leadView{Title: f.Title})
	}
}

func (m *Module) takeLead(w http.ResponseWriter, r *http.Request) {
	ctx, f, ok := m.openLeadForm(w, r, "send", leadsPerMinute)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		showLead(w, 400, leadView{Title: f.Title, Error: "That was too long, or could not be read."})
		return
	}
	p := r.PostForm
	v := leadView{Title: f.Title, In: LeadInput{Name: p.Get("name"), Person: p.Get("person"), Email: p.Get("email"), Message: p.Get("message")}, News: p.Get("news") == "yes"}
	thanks := f.Thanks
	if thanks == "" {
		thanks = "Thank you. We will get back to you soon."
	}
	// Only a program fills in the field that people do not see.
	if p.Get("website") != "" {
		showLead(w, 200, leadView{Title: f.Title, Done: thanks})
		return
	}
	in := v.In
	err := in.check()
	if err == nil && (strings.TrimSpace(in.Email) == "" || in.Message == "") {
		err = bad("Write your email address and what you need")
	}
	var out Lead
	if err == nil {
		var news *time.Time
		if v.News {
			at := m.now()
			news = &at
		}
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
			out, err = m.putLead(ctx, tx, "", in, "form", news)
			return err
		})
	}
	var no *refusal
	if errors.As(err, &no) {
		v.Error = no.message + "."
		showLead(w, 400, v)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "Business: a lead was not kept", "error", err)
		v.Error = "Something went wrong here. Try again in a few minutes."
		showLead(w, 500, v)
		return
	}
	if !out.Spam {
		m.tellLead(ctx, out, "")
	}
	showLead(w, 200, leadView{Title: f.Title, Done: thanks})
}
