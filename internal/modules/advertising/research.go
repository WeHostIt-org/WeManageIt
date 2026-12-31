package advertising

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Research looks at the ads of other companies, through Meta's own Ad
// Library API. Nothing here opens Meta's pages like a person would: that
// breaks their terms, and an ad the API does not give is added by hand.

const (
	// researchCalls is how many requests an hour searches may make, so that
	// reading the accounts always has some left.
	researchCalls  = 200
	researchWindow = 59 * time.Minute
	// foundKept is how long ads nobody saved stay after they were last
	// seen.
	foundKept = 180
	foundPage = 100
)

// everyAd are the countries where Meta's library has all ads, not only
// those about politics and society.
var everyAd = strings.Fields("AT BE BG CY CZ DE DK EE ES FI FR GB GR HR HU IE IT LT LU LV MT NL PL PT RO SE SI SK")

// Search is one kept, with when it repeats.
type Search struct {
	Kept
	Name  string `json:"name"`
	Words string `json:"words"`
	// Without leaves out ads with these words.
	Without []string `json:"without"`
	Country string   `json:"country"`
	Topic   string   `json:"topic"`
	// Page is a company's page at Meta: every ad of it.
	Page string `json:"page"`
	// Repeat is empty, daily or weekly.
	Repeat string `json:"repeat"`
	// Most is how many ads to read, 100 to 500.
	Most int `json:"most"`
	// Running leaves out ads that ended.
	Running bool `json:"running"`
}

var pageID = regexp.MustCompile(`^[0-9]{5,30}$`)

func (s *Search) title() string { return s.Name }

func (s *Search) check(ctx context.Context, m *Module, _ *http.Request) error {
	s.Words, s.Country, s.Page = line(s.Words, 100), strings.ToUpper(strings.TrimSpace(s.Country)), pageOf(s.Page)
	s.Without = lines(s.Without, 100, 80)
	if s.Most == 0 {
		s.Most = 100
	}
	s.Name = firstOf(line(s.Name, 120), s.Words, s.Page)
	switch {
	case s.Words == "" && s.Page == "":
		return bad("Say what to look for")
	case s.Page != "" && !pageID.MatchString(s.Page):
		return bad("Paste the company's address in Meta's Ad Library, or its page ID")
	case !slices.Contains(everyAd, s.Country):
		return bad("Meta's library gives commercial ads only for the European Union and the United Kingdom. For other countries, open the library and add an ad by hand")
	case !slices.Contains([]string{"", "daily", "weekly"}, s.Repeat):
		return bad("Repeat it every day, every week or not at all")
	case !between(s.Most, 10, 500):
		return bad("Read 10 to 500 ads")
	}
	return m.topicExists(ctx, s.Topic)
}

// pageOf takes a page's ID out of an address of the Ad Library.
func pageOf(s string) string {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		return firstOf(u.Query().Get("view_all_page_id"), u.Query().Get("page_id"), s)
	}
	return s
}

// Topic groups searches, companies and saved ads.
type Topic struct {
	Kept
	Name  string `json:"name"`
	About string `json:"about"`
}

func (t *Topic) title() string { return t.Name }
func (t *Topic) check(context.Context, *Module, *http.Request) error {
	t.Name, t.About = line(t.Name, 80), line(t.About, 300)
	return nil
}

func (m *Module) topicExists(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	_, err := oneKept[Topic](ctx, m, "topic", id)
	return err
}

func (m *Module) topicGone(ctx context.Context, id string) error {
	if _, err := m.DB.Exec(ctx, `UPDATE advertising_found SET topic='' WHERE tenant_id=$1 AND topic=$2`, owner(ctx), id); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `UPDATE advertising_kept SET data=jsonb_set(data,'{topic}','""'),revision=revision+1 WHERE tenant_id=$1 AND kind IN ('search','company') AND data->>'topic'=$2`, owner(ctx), id)
	return err
}

// Company is one someone follows.
type Company struct {
	Kept
	Name  string `json:"name"`
	Page  string `json:"page"`
	Topic string `json:"topic"`
	Notes string `json:"notes"`
}

func (c *Company) title() string { return c.Name }
func (c *Company) check(ctx context.Context, m *Module, _ *http.Request) error {
	c.Name, c.Page, c.Notes = line(c.Name, 200), pageOf(c.Page), block(c.Notes, 2000)
	if c.Page != "" && !pageID.MatchString(c.Page) {
		return bad("Paste the company's address in Meta's Ad Library, or its page ID")
	}
	return m.topicExists(ctx, c.Topic)
}

// Block keeps a company or a word out of every search.
type Block struct {
	Kept
	// What is company or word.
	What  string `json:"what"`
	Value string `json:"value"`
	Why   string `json:"why"`
}

func (b *Block) title() string { return b.Value }
func (b *Block) check(context.Context, *Module, *http.Request) error {
	if b.Value, b.Why = line(b.Value, 200), line(b.Why, 300); b.What != "company" && b.What != "word" {
		return bad("Block a company or a word")
	}
	return nil
}

// foundText is an ad as Meta's library gives it.
type foundText struct {
	id, page, company, headline, body, link string
	places                                  []string
	started, ended                          string
}

func (f foundText) hash() string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join([]string{f.page + f.company, f.headline, f.body, f.link}, "|"))))
	return hex.EncodeToString(sum[:])
}

// library reads other companies' ads. It answers how many requests that
// took, also when one failed.
func (n *meta) library(ctx context.Context, s session, q Search) ([]foundText, int, error) {
	v := url.Values{"ad_type": {"ALL"}, "ad_reached_countries": {`["` + q.Country + `"]`}, "limit": {strconv.Itoa(min(q.Most, foundPage))}, "ad_active_status": {map[bool]string{true: "ACTIVE", false: "ALL"}[q.Running]},
		"fields": {"id,page_id,page_name,ad_creative_bodies,ad_creative_link_titles,ad_creative_link_captions,ad_delivery_start_time,ad_delivery_stop_time,publisher_platforms"}}
	if q.Words != "" {
		v.Set("search_terms", q.Words)
	}
	if q.Page != "" {
		v.Set("search_page_ids", `["`+q.Page+`"]`)
	}
	out, calls := []foundText{}, 0
	for len(out) < q.Most {
		var b struct {
			Data []struct {
				ID       text     `json:"id"`
				Page     text     `json:"page_id"`
				Company  string   `json:"page_name"`
				Bodies   []string `json:"ad_creative_bodies"`
				Titles   []string `json:"ad_creative_link_titles"`
				Captions []string `json:"ad_creative_link_captions"`
				Start    string   `json:"ad_delivery_start_time"`
				Stop     string   `json:"ad_delivery_stop_time"`
				Places   []string `json:"publisher_platforms"`
			} `json:"data"`
			Paging struct {
				Next    string `json:"next"`
				Cursors struct {
					After string `json:"after"`
				} `json:"cursors"`
			} `json:"paging"`
		}
		calls++
		if err := n.get(ctx, s.app, s.token, "GET", "/ads_archive", v, &b); err != nil {
			return out, calls, err
		}
		first := func(l []string) string {
			if len(l) == 0 {
				return ""
			}
			return l[0]
		}
		for _, x := range b.Data {
			if !pageID.MatchString(string(x.ID)) {
				continue
			}
			places := []string{}
			for _, p := range x.Places {
				places = append(places, strings.ToLower(clip(p, 40)))
			}
			out = append(out, foundText{id: string(x.ID), page: clip(string(x.Page), 30), company: clip(x.Company, 200), headline: clip(first(x.Titles), 500), body: clip(first(x.Bodies), 5000), link: clip(first(x.Captions), 500),
				places: places, started: clip(x.Start, 10), ended: clip(x.Stop, 10)})
		}
		after := b.Paging.Cursors.After
		if b.Paging.Next == "" || after == "" || after == v.Get("after") {
			break
		}
		v.Set("after", after)
	}
	if len(out) > q.Most {
		out = out[:q.Most]
	}
	return out, calls, nil
}

// FoundAd is another company's ad.
type FoundAd struct {
	ID string `json:"id"`
	// Library is its page in Meta's Ad Library.
	Library  string   `json:"library"`
	Page     string   `json:"page"`
	Company  string   `json:"company"`
	Headline string   `json:"headline"`
	Body     string   `json:"body"`
	Link     string   `json:"link"`
	Button   string   `json:"button"`
	Places   []string `json:"places"`
	Country  string   `json:"country"`
	// StartedOn and EndedOn are days; Days is how long it ran.
	StartedOn string `json:"startedOn"`
	EndedOn   string `json:"endedOn"`
	Days      int    `json:"days"`
	Topic     string `json:"topic"`
	// Seen is how often searches found it, or one that says the same.
	Seen    int        `json:"seen"`
	FirstAt time.Time  `json:"firstAt"`
	LastAt  time.Time  `json:"lastAt"`
	SavedAt *time.Time `json:"savedAt"`
	SavedBy string     `json:"savedBy"`
	Notes   string     `json:"notes"`
	AssetID string     `json:"assetId"`
	// New says that the last search was the first to find it.
	New bool `json:"new"`
}

// FoundList is what a search or a list gives.
type FoundList struct {
	Ads       []FoundAd `json:"ads"`
	Total     int       `json:"total"`
	Companies int       `json:"companies"`
	New       int       `json:"new"`
	Repeats   int       `json:"repeats"`
	Blocked   int       `json:"blocked"`
	Usage     Research  `json:"usage"`
}

// Research says how much searching is left, and what each day used.
type Research struct {
	Limit   int `json:"limit"`
	Used    int `json:"used"`
	Left    int `json:"left"`
	Minutes int `json:"minutes"`
	// Ready is false without a sign-in to Meta.
	Ready     bool          `json:"ready"`
	Countries []string      `json:"countries"`
	Days      []ResearchDay `json:"days"`
	Runs      []ResearchRun `json:"runs"`
}

// ResearchDay is a day's searching.
type ResearchDay struct {
	Day      string `json:"day"`
	Searches int    `json:"searches"`
	Calls    int    `json:"calls"`
	Found    int    `json:"found"`
	Kept     int    `json:"kept"`
}

// ResearchRun is one search that was made.
type ResearchRun struct {
	At       time.Time `json:"at"`
	SearchID string    `json:"searchId"`
	Name     string    `json:"name"`
	Country  string    `json:"country"`
	By       string    `json:"by"`
	Calls    int       `json:"calls"`
	Found    int       `json:"found"`
	New      int       `json:"new"`
	Repeats  int       `json:"repeats"`
	Blocked  int       `json:"blocked"`
	Message  string    `json:"message"`
}

func (m *Module) researchUse(ctx context.Context) (Research, error) {
	out := Research{Limit: researchCalls, Countries: everyAd}
	now := m.now()
	var oldest *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(sum(calls),0),min(at),EXISTS(SELECT 1 FROM advertising_connections WHERE tenant_id=$1 AND network='meta' AND state='connected') FROM advertising_searches WHERE tenant_id=$1 AND at>$2`, owner(ctx), now.Add(-researchWindow)).Scan(&out.Used, &oldest, &out.Ready); err != nil {
		return out, err
	}
	if out.Left = max(0, out.Limit-out.Used); oldest != nil {
		out.Minutes = int(oldest.Add(researchWindow).Sub(now)/time.Minute) + 1
	}
	return out, nil
}

func (m *Module) readResearch(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out, err := m.researchUse(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT at::date,count(*)::int,sum(calls)::int,sum(found)::int,sum(fresh)::int FROM advertising_searches WHERE tenant_id=$1 AND at>$2::timestamptz-interval '30 days' GROUP BY 1 ORDER BY 1 DESC`, owner(ctx), m.now())
	if out.Days, err = collect(rows, err, func(r pgx.CollectableRow, d *ResearchDay) error {
		var at time.Time
		err := r.Scan(&at, &d.Searches, &d.Calls, &d.Found, &d.Kept)
		d.Day = day(at)
		return err
	}); err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT at,search_id,name,country,made_by,calls,found,fresh,repeats,blocked,message FROM advertising_searches WHERE tenant_id=$1 ORDER BY at DESC LIMIT 200`, owner(ctx))
	out.Runs, err = collect(rows, err, func(r pgx.CollectableRow, x *ResearchRun) error {
		return r.Scan(&x.At, &x.SearchID, &x.Name, &x.Country, &x.By, &x.Calls, &x.Found, &x.New, &x.Repeats, &x.Blocked, &x.Message)
	})
	return out, err
}

// search looks in Meta's library and keeps what it finds: an ad that says
// the same as one already there is joined with it.
func (m *Module) search(ctx context.Context, q Search, by string) (FoundList, error) {
	out := FoundList{Ads: []FoundAd{}}
	use, err := m.researchUse(ctx)
	if err != nil {
		return out, err
	}
	if use.Left < (q.Most+foundPage-1)/foundPage {
		return out, conflict("This hour's %d requests are used up. Try again in %d minutes", researchCalls, use.Minutes)
	}
	var connection string
	if err = m.DB.QueryRow(ctx, `SELECT id::text FROM advertising_connections WHERE tenant_id=$1 AND network='meta' AND state='connected' ORDER BY connected_at LIMIT 1`, owner(ctx)).Scan(&connection); missing(err) {
		return out, conflict("Sign in to Meta under Connections first: its library answers only someone who confirmed their identity")
	} else if err != nil {
		return out, err
	}
	s, err := m.open(ctx, connection)
	if err != nil {
		return out, err
	}
	n, ok := s.n.(*meta)
	if !ok {
		return out, conflict("Only Meta has a library to search")
	}
	now := m.now()
	list, calls, cause := n.library(ctx, s, q)
	message := ""
	if cause != nil {
		cause = m.spent(ctx, connection, cause)
		_, message = words(cause)
	}
	blocks, err := readKept[Block](ctx, m, "block", "")
	if err != nil {
		return out, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	ids, seen, total := []string{}, map[string]bool{}, len(list)
	for _, x := range list {
		if blocked(x, blocks, q.Without) {
			out.Blocked++
			continue
		}
		h := x.hash()
		if seen[h] {
			out.Repeats++
			continue
		}
		seen[h] = true
		var id string
		var fresh bool
		if err = tx.QueryRow(ctx, `INSERT INTO advertising_found AS f(id,network_id,page,company,headline,body,link,places,country,started_on,ended_on,hash,topic,search_id,first_at,last_at,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'')::date,NULLIF($11,'')::date,$12,$13,$14,$15,$15,$16)
 ON CONFLICT(tenant_id,hash) DO UPDATE SET last_at=$15,seen=f.seen+1,network_id=$2,started_on=LEAST(f.started_on,NULLIF($10,'')::date),ended_on=NULLIF($11,'')::date,places=$8,topic=CASE WHEN f.topic='' THEN $13 ELSE f.topic END RETURNING id::text,seen=1`,
			platform.ID(), x.id, x.page, x.company, x.headline, x.body, x.link, x.places, q.Country, realDay(x.started), realDay(x.ended), h, q.Topic, q.ID, now, owner(ctx)).Scan(&id, &fresh); err != nil {
			return out, err
		}
		if fresh {
			out.New++
		} else {
			out.Repeats++
		}
		ids = append(ids, id)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO advertising_searches(id,at,search_id,name,country,made_by,calls,found,fresh,repeats,blocked,message,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		platform.ID(), now, q.ID, q.Name, q.Country, by, calls, total, out.New, out.Repeats, out.Blocked, clip(message, 300), owner(ctx)); err != nil {
		return out, err
	}
	if err = tx.Commit(ctx); err != nil {
		return out, err
	}
	if cause != nil && len(ids) == 0 {
		return out, cause
	}
	if out.Ads, err = m.foundWhere(ctx, `WHERE f.id::text=ANY($1) ORDER BY f.started_on NULLS LAST,f.id`, ids); err != nil {
		return out, err
	}
	companies := map[string]bool{}
	for i := range out.Ads {
		out.Ads[i].New = out.Ads[i].Seen == 1
		companies[firstOf(out.Ads[i].Page, out.Ads[i].Company)] = true
	}
	out.Total, out.Companies = len(out.Ads), len(companies)
	out.Usage, err = m.researchUse(ctx)
	return out, err
}

func realDay(s string) string {
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return ""
	}
	return s
}

func blocked(x foundText, blocks []Block, without []string) bool {
	all := strings.ToLower(strings.Join([]string{x.company, x.headline, x.body, x.link}, "\n"))
	for _, w := range without {
		if strings.Contains(all, strings.ToLower(w)) {
			return true
		}
	}
	for _, b := range blocks {
		v := strings.ToLower(b.Value)
		if b.What == "company" && (strings.ToLower(x.company) == v || x.page == v) || b.What == "word" && strings.Contains(all, v) {
			return true
		}
	}
	return false
}

func (m *Module) foundWhere(ctx context.Context, where string, args ...any) ([]FoundAd, error) {
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,f.network_id,f.page,f.company,f.headline,f.body,f.link,f.button,f.places,f.country,COALESCE(f.started_on::text,''),COALESCE(f.ended_on::text,''),
 COALESCE(LEAST(f.ended_on,f.last_at::date)-f.started_on,0),f.topic,f.seen,f.first_at,f.last_at,f.saved_at,f.saved_by,f.notes,f.asset_id,f.url FROM advertising_found f `+where, args...)
	return collect(rows, err, func(r pgx.CollectableRow, x *FoundAd) error {
		var id, own string
		err := r.Scan(&x.ID, &id, &x.Page, &x.Company, &x.Headline, &x.Body, &x.Link, &x.Button, &x.Places, &x.Country, &x.StartedOn, &x.EndedOn, &x.Days, &x.Topic, &x.Seen, &x.FirstAt, &x.LastAt, &x.SavedAt, &x.SavedBy, &x.Notes, &x.AssetID, &own)
		if x.Library = own; id != "" {
			x.Library = "https://www.facebook.com/ads/library/?id=" + id
		}
		return err
	})
}

func (m *Module) searchNow(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	q, ok := input[Search](w, r)
	if !ok {
		return raw{}, nil
	}
	if q.ID != "" {
		// A saved search runs as it was saved.
		var err error
		if q, err = oneKept[Search](ctx, m, "search", q.ID); err != nil {
			return nil, err
		}
	} else if err := q.check(ctx, m, r); err != nil {
		return nil, err
	}
	return m.search(ctx, q, who(r))
}

func (m *Module) listFound(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, p := r.Context(), r.URL.Query()
	limit, err := numberOf(r, "limit", 50, 1, 200)
	if err != nil {
		return nil, err
	}
	skip, err := numberOf(r, "offset", 0, 0, 1_000_000)
	if err != nil {
		return nil, err
	}
	order := map[string]string{"": "COALESCE(LEAST(f.ended_on,f.last_at::date)-f.started_on,0) DESC", "longest": "COALESCE(LEAST(f.ended_on,f.last_at::date)-f.started_on,0) DESC", "newest": "COALESCE(f.started_on,f.first_at::date) DESC", "saved": "f.saved_at DESC NULLS LAST"}[p.Get("sort")]
	if order == "" {
		return nil, bad("sort is longest, newest or saved")
	}
	where := `WHERE f.tenant_id=$1 AND ($2='' OR f.topic=$2) AND ($3='' OR f.page=$3 OR lower(f.company)=lower($3)) AND ($4='' OR f.search_id=$4) AND (NOT $5 OR f.saved_at IS NOT NULL) AND ($6='' OR strpos(lower(f.company||' '||f.headline||' '||f.body),lower($6))>0)`
	args := []any{owner(ctx), p.Get("topic"), p.Get("company"), p.Get("search"), p.Get("saved") == "true", line(p.Get("q"), 200)}
	out := FoundList{}
	if err = m.DB.QueryRow(ctx, `SELECT count(*),count(DISTINCT COALESCE(NULLIF(f.page,''),f.company)) FROM advertising_found f `+where, args...).Scan(&out.Total, &out.Companies); err != nil {
		return nil, err
	}
	if out.Ads, err = m.foundWhere(ctx, where+` ORDER BY `+order+`,f.id LIMIT $7 OFFSET $8`, append(args, limit, skip)...); err != nil {
		return nil, err
	}
	out.Usage, err = m.researchUse(ctx)
	return out, err
}

// FoundInput adds an ad by hand, or changes what is noted about one.
type FoundInput struct {
	Company   string `json:"company"`
	Headline  string `json:"headline"`
	Body      string `json:"body"`
	Link      string `json:"link"`
	Button    string `json:"button"`
	Address   string `json:"address"`
	StartedOn string `json:"startedOn"`
	Topic     string `json:"topic"`
	Notes     string `json:"notes"`
	// AssetID is its picture or video, uploaded to the library as saved.
	AssetID string `json:"assetId"`
	// Saved keeps it, or lets it go.
	Saved bool `json:"saved"`
}

func (m *Module) addFound(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	x, ok := input[FoundInput](w, r)
	if !ok {
		return raw{}, nil
	}
	x.Company, x.Headline, x.Body, x.Link, x.Button, x.Address, x.Notes = line(x.Company, 200), line(x.Headline, 500), block(x.Body, 5000), line(x.Link, 2000), line(x.Button, 60), line(x.Address, 2000), block(x.Notes, 5000)
	if x.Company == "" {
		return nil, bad("Say whose ad it is")
	}
	if u, err := url.Parse(x.Address); x.Address != "" && (err != nil || u.Scheme != "https" || u.Host == "") {
		return nil, bad("The ad's address begins with https://")
	}
	if x.StartedOn != "" && realDay(x.StartedOn) == "" {
		return nil, bad("Write the day as 2026-12-31")
	}
	if x.Headline == "" && x.Body == "" && x.AssetID == "" {
		return nil, bad("Add its text or its picture")
	}
	if err := m.topicExists(ctx, x.Topic); err != nil {
		return nil, err
	}
	if x.AssetID != "" {
		if _, err := m.asset(ctx, x.AssetID); err != nil {
			return nil, err
		}
	}
	id := platform.ID()
	hash := foundText{company: x.Company, headline: x.Headline, body: x.Body, link: x.Link + x.AssetID}.hash()
	tag, err := m.DB.Exec(ctx, `INSERT INTO advertising_found(id,company,headline,body,link,button,url,started_on,hash,topic,notes,asset_id,first_at,last_at,saved_at,saved_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::date,$9,$10,$11,$12,$13,$13,$13,$14,$15) ON CONFLICT(tenant_id,hash) DO NOTHING`,
		id, x.Company, x.Headline, x.Body, x.Link, x.Button, x.Address, x.StartedOn, hash, x.Topic, x.Notes, x.AssetID, m.now(), who(r), owner(ctx))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, conflict("This ad is here already")
	}
	return m.oneFound(ctx, id)
}

func (m *Module) oneFound(ctx context.Context, id string) (FoundAd, error) {
	list, err := m.foundWhere(ctx, `WHERE f.id::text=$1 AND f.tenant_id=$2`, id, owner(ctx))
	if err == nil && len(list) == 0 {
		err = errMissing
	}
	if err != nil {
		return FoundAd{}, err
	}
	return list[0], nil
}

func (m *Module) changeFound(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	x, ok := input[FoundInput](w, r)
	if !ok {
		return raw{}, nil
	}
	if err := m.topicExists(ctx, x.Topic); err != nil {
		return nil, err
	}
	if x.AssetID != "" {
		if _, err := m.asset(ctx, x.AssetID); err != nil {
			return nil, err
		}
	}
	if _, err := m.DB.Exec(ctx, `UPDATE advertising_found SET topic=$3,notes=$4,asset_id=$5,saved_at=CASE WHEN $6 THEN COALESCE(saved_at,$7) END,saved_by=CASE WHEN NOT $6 THEN '' WHEN saved_at IS NULL THEN $8 ELSE saved_by END WHERE id::text=$1 AND tenant_id=$2`,
		id, owner(ctx), x.Topic, block(x.Notes, 5000), x.AssetID, x.Saved, m.now(), who(r)); err != nil {
		return nil, err
	}
	return m.oneFound(ctx, id)
}

func (m *Module) removeFound(_ http.ResponseWriter, r *http.Request) (any, error) {
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM advertising_found WHERE id::text=$1 AND tenant_id=$2`, r.PathValue("id"), owner(r.Context()))
	if err == nil && tag.RowsAffected() == 0 {
		err = errMissing
	}
	return nil, err
}

// CompanyRow is a company whose ads were found, followed or not.
type CompanyRow struct {
	// ID is empty for one nobody follows.
	ID       string    `json:"id"`
	Revision int       `json:"revision"`
	Name     string    `json:"name"`
	Page     string    `json:"page"`
	Topic    string    `json:"topic"`
	Notes    string    `json:"notes"`
	Ads      int       `json:"ads"`
	Running  int       `json:"running"`
	Saved    int       `json:"saved"`
	Longest  int       `json:"longest"`
	LastAt   time.Time `json:"lastAt"`
}

func (m *Module) listCompanies(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT max(f.company),f.page,count(*)::int,count(*) FILTER(WHERE f.ended_on IS NULL)::int,count(f.saved_at)::int,COALESCE(max(LEAST(f.ended_on,f.last_at::date)-f.started_on),0),max(f.last_at)
 FROM advertising_found f WHERE f.tenant_id=$1 GROUP BY f.page,CASE WHEN f.page='' THEN lower(f.company) END ORDER BY 3 DESC,1 LIMIT 1000`, owner(ctx))
	out, err := collect(rows, err, func(r pgx.CollectableRow, x *CompanyRow) error {
		return r.Scan(&x.Name, &x.Page, &x.Ads, &x.Running, &x.Saved, &x.Longest, &x.LastAt)
	})
	if err != nil {
		return nil, err
	}
	mine, err := readKept[Company](ctx, m, "company", "")
	for _, c := range mine {
		i := slices.IndexFunc(out, func(x CompanyRow) bool {
			return c.Page != "" && x.Page == c.Page || c.Page == "" && strings.EqualFold(x.Name, c.Name)
		})
		if i < 0 {
			i = len(out)
			out = append(out, CompanyRow{Page: c.Page, LastAt: c.UpdatedAt})
		}
		x := &out[i]
		x.ID, x.Revision, x.Name, x.Topic, x.Notes = c.ID, c.Revision, c.Name, c.Topic, c.Notes
	}
	// Those someone follows come first.
	slices.SortStableFunc(out, func(a, b CompanyRow) int { return int(b2f(b.ID != "") - b2f(a.ID != "")) })
	return out, err
}

// SearchRow is a saved search with its last run.
type SearchRow struct {
	Search
	Last   *ResearchRun `json:"last"`
	NextAt *time.Time   `json:"nextAt"`
}

func (m *Module) searches(ctx context.Context) ([]SearchRow, error) {
	list, err := readKept[Search](ctx, m, "search", "")
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (search_id) at,search_id,name,country,made_by,calls,found,fresh,repeats,blocked,message FROM advertising_searches WHERE tenant_id=$1 AND search_id<>'' ORDER BY search_id,at DESC`, owner(ctx))
	runs, err := collect(rows, err, func(r pgx.CollectableRow, x *ResearchRun) error {
		return r.Scan(&x.At, &x.SearchID, &x.Name, &x.Country, &x.By, &x.Calls, &x.Found, &x.New, &x.Repeats, &x.Blocked, &x.Message)
	})
	out := []SearchRow{}
	for _, s := range list {
		x := SearchRow{Search: s}
		next := m.now()
		if i := slices.IndexFunc(runs, func(r ResearchRun) bool { return r.SearchID == s.ID }); i >= 0 {
			x.Last = &runs[i]
			next = runs[i].At.AddDate(0, 0, map[string]int{"daily": 1, "weekly": 7}[s.Repeat])
		}
		if s.Repeat != "" {
			x.NextAt = &next
		}
		out = append(out, x)
	}
	return out, err
}

func (m *Module) listSearches(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.searches(r.Context())
}

// repeatSearches runs those that are due.
func (m *Module) repeatSearches(ctx context.Context) error {
	list, err := m.searches(ctx)
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.NextAt == nil || s.NextAt.After(m.now()) {
			continue
		}
		out, err := m.search(ctx, s.Search, "")
		if err != nil {
			status, message := words(err)
			if status == 409 && s.Last != nil {
				// No sign-in, or this hour is used up: later.
				continue
			}
			if status == 500 {
				message = "It could not be read"
			}
			// The run counts, so that it is not tried every minute.
			if _, err = m.DB.Exec(ctx, `INSERT INTO advertising_searches(id,at,search_id,name,country,made_by,message,tenant_id) VALUES($1,$2,$3,$4,$5,'',$6,$7)`, platform.ID(), m.now(), s.ID, s.Name, s.Country, message, owner(ctx)); err != nil {
				return err
			}
			continue
		}
		if out.New > 0 && s.Last != nil && m.Notify != nil {
			lines := []string{}
			for _, x := range out.Ads {
				if x.New && len(lines) < 10 {
					lines = append(lines, x.Company+": "+clip(firstOf(x.Headline, x.Body), 120))
				}
			}
			if err = m.Notify(ctx, alerts.Event{Key: "advertising-search-" + s.ID + "-" + strconv.FormatInt(m.now().Unix(), 10), Type: alerts.AdvertisingReport, Level: "info",
				Title: strconv.Itoa(out.New) + " New Ads for " + s.Name, Message: strings.Join(lines, "\n")}); err != nil {
				return err
			}
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM advertising_found WHERE tenant_id=$1 AND saved_at IS NULL AND last_at<$2`, owner(ctx), m.now().AddDate(0, 0, -foundKept))
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM advertising_searches WHERE tenant_id=$1 AND at<$2`, owner(ctx), m.now().AddDate(-1, 0, 0))
	}
	return err
}
