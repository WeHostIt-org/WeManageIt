package advertising

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Results of your own: a goal reached on a site, or what another system
// sends. Each is kept once, counted for the ad that led to it, and sent back
// to the network when a source says so. Nobody's name, address or phone
// number is taken: the network's own click ID is all that leaves.

// Source is where results come from.
type Source struct {
	Kept
	Name string `json:"name"`
	// From is site (a goal in Web Analytics) or webhook.
	From string `json:"from"`
	Site string `json:"site"`
	Goal string `json:"goal"`
	// Counts is lead, purchase or customer; a webhook may say otherwise
	// for each result.
	Counts string `json:"counts"`
	// Value is what one is worth when nothing says so, in millionths.
	Value    int64  `json:"value"`
	Currency string `json:"currency"`
	// Targets are where at the networks results go back to.
	Targets []Target `json:"targets"`
	// Consent says that the people behind these results agreed to the use
	// of their data for ads, which Google asks about people in Europe.
	Consent bool `json:"consent"`
}

// Target is a pixel at Meta or TikTok, or a conversion action at Google.
type Target struct {
	AccountID string `json:"accountId"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	// Event is the name a pixel gets; empty is the usual one.
	Event string `json:"event"`
}

var resultKinds = []string{"lead", "purchase", "customer"}

func (s *Source) title() string { return s.Name }
func (s *Source) check(ctx context.Context, m *Module, r *http.Request) error {
	s.Name, s.Goal, s.Currency = line(s.Name, 120), line(s.Goal, 80), currencyOf(s.Currency)
	s.Counts = firstOf(s.Counts, "lead")
	switch {
	case s.From != "site" && s.From != "webhook":
		return bad("Results come from a site or a webhook")
	case s.From == "site" && (!uuidText.MatchString(s.Site) || s.Goal == ""):
		return bad("Choose the site and its goal")
	case !slices.Contains(resultKinds, s.Counts):
		return bad("Count them as leads, purchases or customers")
	case s.Value < 0 || s.Value > 1e15 || s.Value > 0 && s.Currency == "":
		return bad("Say which currency the value is in")
	case len(s.Targets) > 30:
		return bad("Send results to at most 30 places")
	}
	if s.From == "webhook" {
		s.Site, s.Goal = "", ""
	} else if m.SiteGoals != nil {
		sites, err := m.SiteGoals(ctx, r)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(sites, func(x SiteGoals) bool { return x.ID == s.Site })
		if i < 0 || !slices.Contains(sites[i].Goals, s.Goal) {
			return bad("That site has no such goal")
		}
	}
	mine, err := m.readable(r)
	if err != nil {
		return err
	}
	seen := []string{}
	for i := range s.Targets {
		t := &s.Targets[i]
		t.Name, t.Event = line(t.Name, 200), line(t.Event, 40)
		if !slices.ContainsFunc(mine, func(a Account) bool { return a.ID == t.AccountID }) {
			return bad("Choose the ad account of each place")
		}
		if !targetText.MatchString(t.ID) {
			return bad("Choose the pixel or conversion action")
		}
		if slices.Contains(seen, t.AccountID) {
			return bad("Choose one place for each ad account")
		}
		seen = append(seen, t.AccountID)
	}
	if s.Targets == nil {
		s.Targets = []Target{}
	}
	return nil
}

var targetText = regexp.MustCompile(`^[A-Za-z0-9]{1,40}$`)

// SiteGoals is a site of Web Analytics with what may be counted.
type SiteGoals struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Goals []string `json:"goals"`
	// Clicks says that the site keeps ad clicks; without them no goal can
	// be traced to an ad.
	Clicks bool `json:"clicks"`
}

// Result is one lead, purchase or customer.
type Result struct {
	ID        string     `json:"id"`
	SourceID  string     `json:"sourceId"`
	Source    string     `json:"source"`
	Kind      string     `json:"kind"`
	Value     *int64     `json:"value"`
	Currency  string     `json:"currency"`
	Network   string     `json:"network"`
	AccountID string     `json:"accountId"`
	Ad        string     `json:"ad"`
	AdName    string     `json:"adName"`
	At        time.Time  `json:"at"`
	State     string     `json:"state"`
	Message   string     `json:"message"`
	SentAt    *time.Time `json:"sentAt"`

	external, clickKind, clickID string
	clickedAt, receivedAt        time.Time
	consent                      bool
	attempts                     int
	tenant                       int64
}

var clickNetworks = map[string]string{"fbclid": Meta, "gclid": Google, "gbraid": Google, "wbraid": Google, "ttclid": TikTok}

// add keeps a result once, for the ad that led to it. It answers false for
// one that was there already.
func (m *Module) addResult(ctx context.Context, s Source, x Result) (bool, error) {
	now := m.now()
	if x.clickedAt.IsZero() {
		x.clickedAt = x.At
	}
	if x.Value == nil && s.Value > 0 {
		x.Value, x.Currency = &s.Value, s.Currency
	}
	network := clickNetworks[x.clickKind]
	var account *string
	if x.Ad != "" {
		var id string
		err := m.DB.QueryRow(ctx, `SELECT a.id::text FROM advertising_ads x JOIN advertising_accounts a ON a.id=x.account_id WHERE x.external_id=$1 AND a.tenant_id=$2 AND ($3='' OR a.network=$3) ORDER BY a.used DESC LIMIT 1`, x.Ad, owner(ctx), network).Scan(&id)
		if err == nil {
			account = &id
		} else if !missing(err) {
			return false, err
		} else {
			// An ID nobody knows yet may be of an ad that is read later.
			x.Message = "No ad with this ID is known yet"
		}
	}
	state := "kept"
	if x.clickID != "" && len(s.Targets) > 0 {
		state = "waiting"
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO advertising_results(id,source_id,source,external_id,kind,value,currency,click_kind,click_id,clicked_at,account_id,ad,at,received_at,state,message,consent,next_at,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$14,$18) ON CONFLICT(tenant_id,source_id,external_id) DO NOTHING`,
		platform.ID(), s.ID, s.Name, clip(x.external, 200), x.Kind, x.Value, x.Currency, x.clickKind, x.clickID, x.clickedAt, account, x.Ad, x.At, now, state, x.Message, s.Consent, owner(ctx))
	if err == nil && tag.RowsAffected() == 1 && state == "waiting" {
		m.hurry()
	}
	return err == nil && tag.RowsAffected() == 1, err
}

// GoalReached hears from Web Analytics that a visit which began with an ad
// reached a goal.
func (m *Module) GoalReached(ctx context.Context, site, visit, goal, clickKind, clickID, ad string, clickedAt, at time.Time) error {
	list, err := readKept[Source](ctx, m, "source", "")
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.From != "site" || s.Site != site || s.Goal != goal {
			continue
		}
		if _, err = m.addResult(ctx, s, Result{Kind: s.Counts, Ad: ad, At: at, external: visit, clickKind: clickKind, clickID: clickID, clickedAt: clickedAt}); err != nil {
			return err
		}
	}
	return nil
}

const mostHookResults = 500

var (
	clickText = regexp.MustCompile(`^[A-Za-z0-9_.\-]{10,500}$`)
	adIDText  = regexp.MustCompile(`^[0-9]{5,30}$`)
)

// HookResult is what another system sends about one lead, purchase or
// customer. Anything else it sends is not read.
type HookResult struct {
	// ID is that system's own, so that a result sent twice counts once.
	ID text `json:"id"`
	// Kind is lead, purchase or customer; empty is what the source counts.
	Kind     string `json:"kind"`
	Value    text   `json:"value"`
	Currency string `json:"currency"`
	// At is when it happened, and ClickedAt when the ad was clicked.
	At        *time.Time `json:"at"`
	ClickedAt *time.Time `json:"clickedAt"`
	// AdID is the ad's own, from the tracking code ad_id.
	AdID   text   `json:"adId"`
	Fbclid string `json:"fbclid"`
	Gclid  string `json:"gclid"`
	Gbraid string `json:"gbraid"`
	Wbraid string `json:"wbraid"`
	Ttclid string `json:"ttclid"`
}

// HookAnswer says what became of what was sent.
type HookAnswer struct {
	Added int `json:"added"`
	// Known were sent before.
	Known   int      `json:"known"`
	Refused int      `json:"refused"`
	Errors  []string `json:"errors"`
}

func (h HookResult) read(now time.Time, s Source) (Result, error) {
	x := Result{Kind: firstOf(h.Kind, s.Counts), Currency: currencyOf(h.Currency), At: now, external: line(string(h.ID), 200), Ad: string(h.AdID)}
	if x.external == "" {
		return x, bad("each result needs an id")
	}
	if !slices.Contains(resultKinds, x.Kind) {
		return x, bad("kind is lead, purchase or customer")
	}
	if x.Ad != "" && !adIDText.MatchString(x.Ad) {
		return x, bad("adId is the number the network gave the ad")
	}
	if h.Value != "" {
		v, err := micros(string(h.Value), 1_000_000)
		if err != nil || v < 0 || v > 1e15 {
			return x, bad("value is an amount such as 49.90")
		}
		if x.Currency = firstOf(x.Currency, s.Currency); x.Currency == "" {
			return x, bad("say which currency the value is in")
		}
		x.Value = &v
	}
	if h.At != nil {
		x.At = *h.At
	}
	if h.ClickedAt != nil {
		x.clickedAt = *h.ClickedAt
	}
	for _, t := range []time.Time{x.At, x.clickedAt} {
		if !t.IsZero() && (t.After(now.Add(time.Hour)) || t.Before(now.AddDate(-2, 0, 0))) {
			return x, bad("a time is in the future or over two years ago")
		}
	}
	for _, c := range [][2]string{{"gclid", h.Gclid}, {"gbraid", h.Gbraid}, {"wbraid", h.Wbraid}, {"fbclid", h.Fbclid}, {"ttclid", h.Ttclid}} {
		if v := strings.TrimSpace(c[1]); v != "" {
			if !clickText.MatchString(v) {
				return x, bad("%s is not a click ID", c[0])
			}
			x.clickKind, x.clickID = c[0], v
			break
		}
	}
	return x, nil
}

// takeHook takes results from another system, at an address that is a
// secret of its own.
func (m *Module) takeHook(w http.ResponseWriter, r *http.Request) {
	ctx, now := tenant.AsPlatform(r.Context()), m.now()
	if !m.rate.Address("hook:", platform.ClientIP(r), 1200, now) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many requests. Try again in a minute")
		return
	}
	sum := sha256.Sum256([]byte(r.PathValue("key")))
	var source string
	var t int64
	if err := m.DB.QueryRow(ctx, `UPDATE advertising_hooks SET used_at=$2 WHERE digest=$1 RETURNING source_id,tenant_id`, hex.EncodeToString(sum[:]), now).Scan(&source, &t); err != nil {
		if missing(err) {
			platform.Error(w, 404, "There is no such address")
			return
		}
		platform.Error(w, 503, "Try again shortly")
		return
	}
	ctx = tenant.With(r.Context(), tenant.ID(t))
	s, err := oneKept[Source](ctx, m, "source", source)
	if err != nil {
		platform.Error(w, 404, "There is no such address")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Send at most 1 MB at once")
		return
	}
	var list []HookResult
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		err = json.Unmarshal(raw, &list)
	} else {
		list = make([]HookResult, 1)
		err = json.Unmarshal(raw, &list[0])
	}
	if err != nil || len(list) > mostHookResults {
		platform.Error(w, 400, "Send one result as JSON, or a list of up to 500")
		return
	}
	out := HookAnswer{Errors: []string{}}
	for i, h := range list {
		x, err := h.read(now, s)
		if err != nil {
			if out.Refused++; len(out.Errors) < 20 {
				out.Errors = append(out.Errors, "Result "+strconv.Itoa(i+1)+": "+err.Error())
			}
			continue
		}
		added, err := m.addResult(ctx, s, x)
		if err != nil {
			// What was added stays: sending it again changes nothing.
			slog.WarnContext(ctx, "Advertising: a result was not kept", "source", s.ID, "error", err)
			platform.Error(w, 503, "Try again shortly")
			return
		}
		if added {
			out.Added++
		} else {
			out.Known++
		}
	}
	status := 200
	if out.Refused == len(list) && len(list) > 0 {
		status = 400
	}
	platform.JSON(w, status, out)
}

// SourceRow is a source with what came from it.
type SourceRow struct {
	Source
	// Address says that a webhook has one.
	Address bool       `json:"address"`
	Leads   int        `json:"leads"`
	Bought  int        `json:"purchases"`
	Won     int        `json:"customers"`
	Traced  int        `json:"traced"`
	Sent    int        `json:"sent"`
	Refused int        `json:"refused"`
	LastAt  *time.Time `json:"lastAt"`
}

// Sources is where results come from, with the last 28 days.
type Sources struct {
	Sources []SourceRow `json:"sources"`
	Sites   []SiteGoals `json:"sites"`
	// Manage says that the person may change them.
	Manage bool `json:"manage"`
}

func (m *Module) listSources(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := Sources{Sources: []SourceRow{}, Sites: []SiteGoals{}, Manage: m.manages(r)}
	list, err := readKept[Source](ctx, m, "source", "")
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		x := SourceRow{Source: s}
		if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM advertising_hooks h WHERE h.source_id=$1),count(*) FILTER(WHERE kind='lead'),count(*) FILTER(WHERE kind='purchase'),count(*) FILTER(WHERE kind='customer'),
 count(*) FILTER(WHERE ad<>'' OR click_id<>''),count(*) FILTER(WHERE state='sent'),count(*) FILTER(WHERE state='refused'),max(received_at) FROM advertising_results WHERE tenant_id=$2 AND source_id=$1 AND at>$3`, s.ID, owner(ctx), m.now().AddDate(0, 0, -28)).
			Scan(&x.Address, &x.Leads, &x.Bought, &x.Won, &x.Traced, &x.Sent, &x.Refused, &x.LastAt); err != nil {
			return nil, err
		}
		out.Sources = append(out.Sources, x)
	}
	if out.Manage && m.SiteGoals != nil {
		if out.Sites, err = m.SiteGoals(ctx, r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m *Module) saveSource(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	v, ok := input[Source](w, r)
	if !ok {
		return raw{}, nil
	}
	if v.ID = r.PathValue("id"); v.ID == "" {
		v.Kept = Kept{}
	}
	return &v, saveKept[Source](r.Context(), m, r, "source", &v)
}

func (m *Module) removeSource(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	ctx, id := r.Context(), r.PathValue("id")
	old, err := oneKept[Source](ctx, m, "source", id)
	if err != nil {
		return nil, err
	}
	if _, err = m.DB.Exec(ctx, `WITH h AS (DELETE FROM advertising_hooks WHERE source_id=$1) DELETE FROM advertising_kept WHERE id::text=$1 AND kind='source'`, id); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.source.delete", id, old, nil)
	return nil, nil
}

// HookAddress is where another system sends results. It is shown once.
type HookAddress struct {
	Address string `json:"address"`
}

// newHook makes a source's address, and ends the one before it.
func (m *Module) newHook(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	ctx, id := r.Context(), r.PathValue("id")
	s, err := oneKept[Source](ctx, m, "source", id)
	if err != nil {
		return nil, err
	}
	if s.From != "webhook" {
		return nil, bad("Only a webhook has an address")
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	key := hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(key))
	if _, err = m.DB.Exec(ctx, `INSERT INTO advertising_hooks(id,source_id,digest,made_by,made_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(tenant_id,source_id) DO UPDATE SET digest=$3,made_by=$4,made_at=$5,used_at=NULL`,
		platform.ID(), id, hex.EncodeToString(sum[:]), who(r), m.now(), owner(ctx)); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.source.address", id, nil, nil)
	base := ""
	if m.PublicURL != nil {
		base = strings.TrimRight(m.PublicURL(ctx), "/")
	}
	return HookAddress{base + "/hooks/advertising/" + key}, nil
}

const resultColumns = `SELECT x.id::text,x.source_id,x.source,x.kind,x.value,x.currency,x.click_kind,x.click_id,COALESCE(x.clicked_at,x.at),COALESCE(x.account_id::text,''),x.ad,COALESCE(a.name,''),x.at,x.received_at,x.state,x.message,x.sent_at,x.external_id,x.consent,x.attempts,x.tenant_id
 FROM advertising_results x LEFT JOIN advertising_ads a ON a.account_id=x.account_id AND a.external_id=x.ad `

func (m *Module) resultsWhere(ctx context.Context, where string, args ...any) ([]Result, error) {
	rows, err := m.DB.Query(ctx, resultColumns+where, args...)
	return collect(rows, err, func(r pgx.CollectableRow, x *Result) error {
		err := r.Scan(&x.ID, &x.SourceID, &x.Source, &x.Kind, &x.Value, &x.Currency, &x.clickKind, &x.clickID, &x.clickedAt, &x.AccountID, &x.Ad, &x.AdName, &x.At, &x.receivedAt, &x.State, &x.Message, &x.SentAt, &x.external, &x.consent, &x.attempts, &x.tenant)
		x.Network = clickNetworks[x.clickKind]
		return err
	})
}

func (m *Module) listResults(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, p := r.Context(), r.URL.Query()
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	limit, err := numberOf(r, "limit", 50, 1, 200)
	if err != nil {
		return nil, err
	}
	skip, err := numberOf(r, "offset", 0, 0, 1_000_000)
	if err != nil {
		return nil, err
	}
	state := p.Get("state")
	if state != "" && !slices.Contains([]string{"kept", "waiting", "sent", "refused"}, state) {
		return nil, bad("state is kept, waiting, sent or refused")
	}
	// Results nobody could trace belong to no account, so only people who
	// manage Advertising see them.
	return m.resultsWhere(ctx, `WHERE x.tenant_id=$1 AND (x.account_id::text=ANY($2) OR x.account_id IS NULL AND $3) AND ($4='' OR x.state=$4) AND ($5='' OR x.source_id=$5) ORDER BY x.received_at DESC,x.id LIMIT $6 OFFSET $7`,
		owner(ctx), idsOf(mine), m.manages(r), state, p.Get("source"), limit, skip)
}

// againResult sends a refused result once more.
func (m *Module) againResult(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE advertising_results SET state='waiting',attempts=0,next_at=$2,message='' WHERE id::text=$1 AND tenant_id=$3 AND state='refused'`, r.PathValue("id"), m.now(), owner(r.Context()))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, conflict("Only a refused result can be sent again")
	}
	m.hurry()
	return nil, nil
}

// customers counts the customers your own systems reported, by account, ad
// set or campaign or ad, and day.
func (m *Module) customers(ctx context.Context, accounts []string, q question) (map[string]float64, error) {
	key, date := "x.ad", "''"
	switch q.By {
	case "set":
		key = "a.adset"
	case "campaign":
		key = "a.campaign"
	case "day":
		date = "(x.at AT TIME ZONE COALESCE(NULLIF(c.zone,''),'UTC'))::date::text"
	}
	rows, err := m.DB.Query(ctx, `SELECT x.account_id::text||'|'||`+key+`||'|'||`+date+`,count(*)::float8 FROM advertising_results x JOIN advertising_ads a ON a.account_id=x.account_id AND a.external_id=x.ad JOIN advertising_accounts c ON c.id=x.account_id
 WHERE x.kind='customer' AND x.account_id::text=ANY($1) AND (x.at AT TIME ZONE COALESCE(NULLIF(c.zone,''),'UTC'))::date BETWEEN $2::date AND $3::date GROUP BY 1`, accounts, day(q.since), day(q.until))
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	var k string
	var n float64
	_, err = pgx.ForEachRow(rows, []any{&k, &n}, func() error { out[k] = n; return nil })
	return out, err
}

const resultTries = 6

// sendResults sends what waits to the networks, and finds the ads of
// results that came before their ad was read.
func (m *Module) sendResults(ctx context.Context) error {
	if _, err := m.DB.Exec(ctx, `UPDATE advertising_results x SET account_id=a.account_id,message='' FROM advertising_ads a JOIN advertising_accounts c ON c.id=a.account_id WHERE x.account_id IS NULL AND x.ad<>'' AND a.external_id=x.ad AND c.tenant_id=x.tenant_id
 AND (x.click_kind='' OR c.network=CASE x.click_kind WHEN 'fbclid' THEN 'meta' WHEN 'ttclid' THEN 'tiktok' ELSE 'google' END) AND x.received_at>$1::timestamptz-interval '7 days'`, m.now()); err != nil {
		return err
	}
	list, err := m.resultsWhere(ctx, `WHERE x.state='waiting' AND x.next_at<=$1 ORDER BY x.next_at LIMIT 200`, m.now())
	if err != nil {
		return err
	}
	for _, x := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tctx := tenant.With(ctx, tenant.ID(x.tenant))
		b, err := m.brakes(tctx, m.DB)
		if err != nil {
			return err
		}
		if b.Stopped {
			continue
		}
		name, err := m.sendResult(tctx, x)
		state, message, wait := "sent", name, time.Duration(0)
		if err != nil {
			state, message = "refused", clip(err.Error(), 300)
			var e *networkError
			final := errors.As(err, &e) && e.wait == 0 && !e.signIn && e.status >= 400 && e.status < 500 || errors.As(err, new(*refusal))
			if !final && x.attempts+1 < resultTries {
				state, wait = "waiting", 5*time.Minute<<(2*x.attempts)
				if e != nil {
					wait = max(wait, e.wait)
				}
			}
			slog.InfoContext(tctx, "Advertising: a result was not sent", "result", x.ID, "error", err)
		}
		if _, err = m.DB.Exec(tctx, `UPDATE advertising_results SET state=$2,message=$3,attempts=attempts+1,next_at=$4,sent_at=CASE WHEN $2='sent' THEN $5 ELSE sent_at END WHERE id=$1 AND state='waiting'`, x.ID, state, message, m.now().Add(wait), m.now()); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) sendResult(ctx context.Context, x Result) (string, error) {
	s, err := oneKept[Source](ctx, m, "source", x.SourceID)
	if err != nil {
		return "", bad("Its source was removed")
	}
	ids := []string{}
	for _, t := range s.Targets {
		ids = append(ids, t.AccountID)
	}
	accounts, err := m.accountsWhere(ctx, `WHERE a.used AND a.id::text=ANY($1) AND a.network=$2`, ids, x.Network)
	if err != nil {
		return "", err
	}
	if len(accounts) == 0 {
		return "", bad("This source sends nothing to %s", networkLabels[x.Network])
	}
	a := accounts[0]
	if i := slices.IndexFunc(accounts, func(a Account) bool { return a.ID == x.AccountID }); i >= 0 {
		a = accounts[i]
	} else if x.AccountID != "" || len(accounts) > 1 {
		return "", bad("This source sends nothing to the ad's account")
	}
	t := s.Targets[slices.IndexFunc(s.Targets, func(t Target) bool { return t.AccountID == a.ID })]
	c, err := m.open(ctx, a.ConnectionID)
	if err != nil {
		return "", err
	}
	to := foundAccount{id: a.ExternalID, currency: a.Currency, zone: a.Zone}
	if err = m.DB.QueryRow(ctx, `SELECT manager_id FROM advertising_accounts WHERE id=$1`, a.ID).Scan(&to.manager); err != nil {
		return "", err
	}
	if err = c.n.report(ctx, c, to, t, x); err != nil {
		return "", m.spent(ctx, a.ConnectionID, err)
	}
	return firstOf(t.Name, t.ID), nil
}

func (x Result) event(t Target) string {
	return firstOf(t.Event, map[string]string{"lead": "Lead", "purchase": "Purchase", "customer": "Customer"}[x.Kind])
}

func (x Result) amount() (float64, bool) {
	if x.Value == nil || *x.Value == 0 || x.Currency == "" {
		return 0, false
	}
	return float64(*x.Value) / 1e6, true
}

// report sends a result through Meta's Conversions API.
func (n *meta) report(ctx context.Context, s session, _ foundAccount, t Target, x Result) error {
	e := map[string]any{"event_name": x.event(t), "event_time": x.At.Unix(), "event_id": x.ID, "action_source": "system_generated",
		"user_data": map[string]any{"fbc": "fb.1." + strconv.FormatInt(x.clickedAt.UnixMilli(), 10) + "." + x.clickID}}
	if v, ok := x.amount(); ok {
		e["custom_data"] = map[string]any{"value": v, "currency": x.Currency}
	}
	return n.post(ctx, s, "/"+t.ID+"/events", map[string]any{"data": []any{e}}, nil)
}

// report sends a result through TikTok's Events API.
func (n *tiktok) report(ctx context.Context, s session, _ foundAccount, t Target, x Result) error {
	e := map[string]any{"event": x.event(t), "event_time": x.At.Unix(), "event_id": x.ID, "user": map[string]any{"ttclid": x.clickID}}
	if v, ok := x.amount(); ok {
		e["properties"] = map[string]any{"value": v, "currency": x.Currency}
	}
	return n.change(ctx, s, "/event/track/", map[string]any{"event_source": "web", "event_source_id": t.ID, "data": []any{e}}, nil)
}

// report sends a result through Google's Data Manager API: since June 2026
// the Google Ads API no longer takes offline conversions from new apps.
func (n *google) report(ctx context.Context, s session, a foundAccount, t Target, x Result) error {
	account := func(id string) map[string]any { return map[string]any{"accountType": "GOOGLE_ADS", "accountId": id} }
	e := map[string]any{"adIdentifiers": map[string]any{x.clickKind: x.clickID}, "eventTimestamp": x.At.UTC().Format(time.RFC3339), "transactionId": x.ID, "eventSource": "WEB"}
	if v, ok := x.amount(); ok {
		e["conversionValue"], e["currency"] = v, x.Currency
	}
	d := map[string]any{"operatingAccount": account(a.id), "productDestinationId": t.ID}
	if a.manager != "" {
		d["loginAccount"] = account(a.manager)
	}
	body := map[string]any{"destinations": []any{d}, "events": []any{e}, "validateOnly": false}
	if x.consent {
		body["consent"] = map[string]any{"adUserData": "CONSENT_GRANTED", "adPersonalization": "CONSENT_GRANTED"}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", n.at.results, strings.NewReader(string(asJSON(body))))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token.access)
	req.Header.Set("Content-Type", "application/json")
	status, _, answer, err := n.send(req, Google, s.token.access)
	if err != nil {
		return err
	}
	if status == 403 && strings.Contains(string(answer), "SCOPE") {
		return bad("Sign in to Google Ads again under Connections, and allow sending results")
	}
	if status != 200 {
		return n.refused(status, answer, s.token.access)
	}
	return nil
}
