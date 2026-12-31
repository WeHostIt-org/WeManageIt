package advertising

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Option is a value a network knows, with what people call it.
type Option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Objective is what a campaign can be for, and the goals and results that
// go with it.
type Objective struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Goals  []Option `json:"goals"`
	Events []Option `json:"events"`
}

// NetworkForm is what a campaign at a network can be.
type NetworkForm struct {
	Network    string      `json:"network"`
	Objectives []Objective `json:"objectives"`
	Buttons    []Option    `json:"buttons"`
	Placements []Option    `json:"placements"`
	Special    []Option    `json:"special"`
	Credits    []Option    `json:"credits"`
	Bids       []Option    `json:"bids"`
	Devices    []Option    `json:"devices"`
}

// Choice is something to pick in the builder: a page, a pixel, a place.
type Choice struct {
	// Code is what results are sent to, where that is not the ID.
	Code  string `json:"code,omitempty"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	About string `json:"about"`
}

type foundSet struct {
	id, campaign, name, state, networkState, goal, budgetKind string
	budget                                                    *int64
}

type foundAd struct {
	id, campaign, set, name, state, networkState, message, headline, body, link, button string
	// picture is an address that ends after a while; media is what the
	// network calls the picture or video.
	picture, media string
}

// Figures are what an ad did. What a network does not count is zero, and
// reports leave it out (knows).
type Figures struct {
	Spend       int64   `json:"spend"`
	Impressions int64   `json:"impressions"`
	Reach       int64   `json:"reach"`
	Clicks      int64   `json:"clicks"`
	LinkClicks  int64   `json:"linkClicks"`
	Outbound    int64   `json:"outbound"`
	Landings    int64   `json:"landings"`
	Results     float64 `json:"results"`
	Leads       float64 `json:"leads"`
	Purchases   float64 `json:"purchases"`
	Value       int64   `json:"value"`
	Engagement  int64   `json:"engagement"`
	Plays3      int64   `json:"plays3"`
	Thru        int64   `json:"thru"`
	P25         int64   `json:"p25"`
	P50         int64   `json:"p50"`
	P75         int64   `json:"p75"`
	P95         int64   `json:"p95"`
	P100        int64   `json:"p100"`
	WatchMS     int64   `json:"watchMs"`
}

type foundAdDay struct {
	ad, day string
	Figures
}

const figureColumns = `spend,impressions,reach,clicks,link_clicks,outbound,landings,results,leads,purchases,value,engagement,plays3,thruplays,p25,p50,p75,p95,p100,watch_ms`

// figureSums adds them up, in the order of figureColumns.
var figureSums = func() string {
	l := strings.Split(figureColumns, ",")
	for i, c := range l {
		l[i] = "COALESCE(sum(n." + c + "),0)::" + map[bool]string{true: "double precision", false: "bigint"}[c == "results" || c == "leads" || c == "purchases"]
	}
	return strings.Join(l, ",")
}()

func (f *Figures) into() []any {
	return []any{&f.Spend, &f.Impressions, &f.Reach, &f.Clicks, &f.LinkClicks, &f.Outbound, &f.Landings, &f.Results, &f.Leads, &f.Purchases, &f.Value, &f.Engagement, &f.Plays3, &f.Thru, &f.P25, &f.P50, &f.P75, &f.P95, &f.P100, &f.WatchMS}
}

// often reads how often each person saw an ad; nothing when it says none.
func often(s string) *float64 {
	if v := number(s); v > 0 {
		return &v
	}
	return nil
}

// readAds reads an account's ad sets, ads and what each ad did.
func (m *Module) readAds(ctx context.Context, s session, d due, since, until, now time.Time) error {
	sets, ads, err := s.n.ads(ctx, s, d.found)
	if err != nil {
		return err
	}
	days := []foundAdDay{}
	for from := since; !from.After(until); from = from.AddDate(0, 0, windowDays) {
		to := from.AddDate(0, 0, windowDays-1)
		if to.After(until) {
			to = until
		}
		part, err := s.n.adDays(ctx, s, d.found, from, to)
		if err != nil {
			return err
		}
		days = append(days, part...)
	}
	ranks, err := s.n.rankings(ctx, s, d.found)
	if err != nil {
		// They are only extra, and Meta has none for small ads.
		ranks = nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var used bool
	if err = tx.QueryRow(ctx, `SELECT used FROM advertising_accounts WHERE id=$1 FOR UPDATE`, d.id).Scan(&used); missing(err) || err == nil && !used {
		return nil
	} else if err != nil {
		return err
	}
	// Ads that were refused since the last reading are news.
	rows, err := tx.Query(ctx, `SELECT external_id,state FROM advertising_ads WHERE account_id=$1`, d.id)
	if err != nil {
		return err
	}
	before := map[string]string{}
	var id, state string
	if _, err = pgx.ForEachRow(rows, []any{&id, &state}, func() error { before[id] = state; return nil }); err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, x := range sets {
		if !idText.MatchString(x.id) {
			continue
		}
		b.Queue(`INSERT INTO advertising_sets(account_id,external_id,campaign,name,state,network_state,goal,budget,budget_kind,seen_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(account_id,external_id) DO UPDATE SET campaign=$3,name=$4,state=$5,network_state=$6,goal=$7,budget=$8,budget_kind=$9,seen_at=$10`,
			d.id, x.id, clip(x.campaign, 60), firstOf(clip(x.name, 300), x.id), x.state, clip(x.networkState, 80), clip(x.goal, 80), x.budget, x.budgetKind, now, d.tenant)
	}
	refused := []foundAd{}
	known := map[string]bool{}
	for _, x := range ads {
		if !idText.MatchString(x.id) {
			continue
		}
		known[x.id] = true
		if x.message != "" && x.state == "attention" && before[x.id] != "attention" && before[x.id] != "" {
			refused = append(refused, x)
		}
		k := ranks[x.id]
		b.Queue(`INSERT INTO advertising_ads(account_id,external_id,campaign,adset,name,state,network_state,message,headline,body,link,button,picture,media,quality,engagement_rank,conversion_rank,seen_at,first_at,tenant_id,frequency)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$18,$19,$20)
 ON CONFLICT(account_id,external_id) DO UPDATE SET campaign=$3,adset=$4,name=$5,state=$6,network_state=$7,message=$8,headline=COALESCE(NULLIF($9,''),advertising_ads.headline),body=COALESCE(NULLIF($10,''),advertising_ads.body),
 link=COALESCE(NULLIF($11,''),advertising_ads.link),button=$12,picture=$13,media=$14,quality=$15,engagement_rank=$16,conversion_rank=$17,seen_at=$18,frequency=$20`,
			d.id, x.id, clip(x.campaign, 60), clip(x.set, 60), firstOf(clip(x.name, 300), x.id), x.state, clip(x.networkState, 80), clip(x.message, 500), clip(x.headline, 500), clip(x.body, 5000), clip(x.link, 2000), clip(x.button, 60),
			clip(x.picture, 3000), clip(x.media, 200), clip(k.quality, 40), clip(k.engagement, 40), clip(k.conversion, 40), now, d.tenant, k.frequency)
	}
	for _, t := range []string{"advertising_sets", "advertising_ads"} {
		b.Queue(`UPDATE `+t+` SET state='removed' WHERE account_id=$1 AND seen_at<$2 AND state<>'removed'`, d.id, now)
	}
	// An ad with a picture the library already knows belongs to it: what
	// was published from here says which.
	b.Queue(`UPDATE advertising_ads a SET asset_id=k.asset_id FROM (SELECT media,min(asset_id) asset_id FROM advertising_ads WHERE account_id=$1 AND media<>'' AND asset_id<>'' GROUP BY media HAVING count(DISTINCT asset_id)=1) k
 WHERE a.account_id=$1 AND a.asset_id='' AND a.asset_by='' AND a.media=k.media`, d.id)
	b.Queue(`DELETE FROM advertising_ad_days WHERE account_id=$1 AND day BETWEEN $2::date AND $3::date`, d.id, day(since), day(until))
	sum := map[dayKey]*Figures{}
	order := []dayKey{}
	for _, x := range days {
		at, err := time.Parse(time.DateOnly, x.day)
		if err != nil || at.Before(since) || at.After(until) || !idText.MatchString(x.ad) {
			continue
		}
		k := dayKey{x.ad, x.day}
		if s := sum[k]; s != nil {
			s.add(x.Figures)
			continue
		}
		f := x.Figures
		sum[k] = &f
		if order = append(order, k); !known[x.ad] {
			known[x.ad] = true
			b.Queue(`INSERT INTO advertising_ads(account_id,external_id,name,state,seen_at,first_at,tenant_id) VALUES($1,$2,$3,'removed',$4,$4,$5) ON CONFLICT(account_id,external_id) DO NOTHING`, d.id, x.ad, "Ad "+x.ad, now, d.tenant)
		}
	}
	for _, k := range order {
		x := sum[k]
		b.Queue(`INSERT INTO advertising_ad_days(account_id,ad,day,`+figureColumns+`,tenant_id) VALUES($1,$2,$3::date,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
			d.id, k.campaign, k.day, x.Spend, x.Impressions, x.Reach, x.Clicks, x.LinkClicks, x.Outbound, x.Landings, x.Results, x.Leads, x.Purchases, x.Value, x.Engagement, x.Plays3, x.Thru, x.P25, x.P50, x.P75, x.P95, x.P100, x.WatchMS, d.tenant)
	}
	if err = tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	for _, x := range refused {
		m.tell(ctx, "advertising-ad-"+d.id+"-"+x.id, "warning", networkLabels[d.network]+" Refused the Ad "+x.name, x.message, nil)
	}
	return nil
}

func (f *Figures) add(x Figures) {
	f.Spend, f.Impressions, f.Reach, f.Clicks, f.LinkClicks, f.Outbound, f.Landings = f.Spend+x.Spend, f.Impressions+x.Impressions, f.Reach+x.Reach, f.Clicks+x.Clicks, f.LinkClicks+x.LinkClicks, f.Outbound+x.Outbound, f.Landings+x.Landings
	f.Results, f.Leads, f.Purchases, f.Value, f.Engagement = f.Results+x.Results, f.Leads+x.Leads, f.Purchases+x.Purchases, f.Value+x.Value, f.Engagement+x.Engagement
	f.Plays3, f.Thru, f.P25, f.P50, f.P75, f.P95, f.P100, f.WatchMS = f.Plays3+x.Plays3, f.Thru+x.Thru, f.P25+x.P25, f.P50+x.P50, f.P75+x.P75, f.P95+x.P95, f.P100+x.P100, f.WatchMS+x.WatchMS
}

// watchOdd warns once a day about an account that spent far more on a whole
// day than it does.
func (m *Module) watchOdd(ctx context.Context) error {
	yesterday := m.now().UTC().AddDate(0, 0, -1)
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.name,a.currency,d.spend,d.usual FROM advertising_accounts a JOIN LATERAL(
 SELECT COALESCE(sum(spend) FILTER(WHERE day=$2::date),0)::bigint spend,(COALESCE(sum(spend) FILTER(WHERE day<$2::date),0)/7)::bigint usual FROM advertising_days n WHERE n.account_id=a.id AND n.day BETWEEN $2::date-7 AND $2::date) d ON true
 WHERE a.used AND a.tenant_id=$1 AND a.read_at>=$2::date+1 AND d.usual>0 AND d.spend>d.usual*2 AND d.spend>10000000`, owner(ctx), day(yesterday))
	type odd struct {
		id, name, currency string
		spend, usual       int64
	}
	list, err := collect(rows, err, func(r pgx.CollectableRow, x *odd) error {
		return r.Scan(&x.id, &x.name, &x.currency, &x.spend, &x.usual)
	})
	for _, x := range list {
		new, err := m.once(ctx, "odd-"+x.id+"-"+day(yesterday))
		if err != nil {
			return err
		}
		if new {
			m.tell(ctx, "advertising-odd-"+x.id, "warning", x.name+" Spent Much More Than Usual", inMoney(x.spend, x.currency)+" was spent yesterday. The week before it was "+inMoney(x.usual, x.currency)+" a day.", nil)
		}
	}
	return err
}

// forms are what campaigns can be, by network.
func (m *Module) readForms(http.ResponseWriter, *http.Request) (any, error) {
	return []NetworkForm{metaForm, googleForm, tiktokForm}, nil
}

// readChoices lists an account's pages, pixels, audiences and places.
func (m *Module) readChoices(_ http.ResponseWriter, r *http.Request) (any, error) {
	a, err := m.account(r, r.PathValue("id"), "buyer")
	if err != nil {
		return nil, err
	}
	ctx, q := r.Context(), r.URL.Query()
	s, err := m.open(ctx, a.ConnectionID)
	if err != nil {
		return nil, m.spent(ctx, a.ConnectionID, err)
	}
	x := foundAccount{id: a.ExternalID, currency: a.Currency, zone: a.Zone}
	if err = m.DB.QueryRow(ctx, `SELECT manager_id FROM advertising_accounts WHERE id=$1`, a.ID).Scan(&x.manager); err != nil {
		return nil, err
	}
	list, err := s.n.choices(ctx, s, x, r.PathValue("kind"), line(q.Get("q"), 100), clip(q.Get("page"), 40))
	return list, m.spent(ctx, a.ConnectionID, err)
}

// jpegOrPNG is a picture as every network takes it.
func (m *Module) jpegOrPNG(ctx context.Context, a Asset) ([]byte, string, error) {
	b, mime, err := m.bytesOf(ctx, a.file, mostImage)
	if err != nil || mime == "image/jpeg" || mime == "image/png" {
		return b, mime, err
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", bad("%s cannot be read as a picture", a.Name)
	}
	var out bytes.Buffer
	if err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, "", err
	}
	return out.Bytes(), "image/jpeg", nil
}

// isWrite says whether a request changes something at a network.
func isWrite(req *http.Request) bool {
	p := req.URL.Path
	return req.Method != "GET" && !strings.HasSuffix(p, ":search") && !strings.HasSuffix(p, ":suggest") && !strings.Contains(p, "token")
}

// allow counts a request and refuses one the pace does not allow. What
// pauses ads always goes through.
func (c *caller) allow(ctx context.Context, network string, write bool) error {
	m := c.m
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	urgent := ctx.Value(urgentKey{}) != nil
	now := m.now().UTC()
	if !urgent {
		var until time.Time
		var why string
		err = m.DB.QueryRow(ctx, `SELECT held_until,why FROM advertising_use WHERE tenant_id=$1 AND network=$2 AND held_until>$3 ORDER BY held_until DESC LIMIT 1`, owner(ctx), network, now).Scan(&until, &why)
		if err == nil {
			return &networkError{network: network, status: 429, message: firstOf(why, "it asked to be left alone for a while"), wait: until.Sub(now) + time.Second}
		} else if !missing(err) {
			return err
		}
		m.pace.Lock()
		key := network + "|" + strconv.FormatInt(owner(ctx), 10)
		if minute := now.Unix() / 60; m.pace.minute[key] != minute {
			m.pace.minute[key], m.pace.asked[key] = minute, 0
		}
		m.pace.asked[key]++
		over := m.pace.asked[key] > s.Pace.PerMinute
		m.pace.Unlock()
		if over {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Until(now.Truncate(time.Minute).Add(time.Minute))):
			}
		}
	}
	reads, writes := 1, 0
	if write {
		reads, writes = 0, 1
	}
	var asked int
	if err = m.DB.QueryRow(ctx, `INSERT INTO advertising_use(network,day,reads,writes,tenant_id) VALUES($1,$2::date,$3,$4,$5)
 ON CONFLICT(tenant_id,network,day) DO UPDATE SET reads=advertising_use.reads+$3,writes=advertising_use.writes+$4 RETURNING reads+writes`, network, day(now), reads, writes, owner(ctx)).Scan(&asked); err != nil {
		return err
	}
	if asked > s.Pace.PerDay && !urgent {
		tomorrow := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
		return &networkError{network: network, status: 429, message: "today's " + strconv.Itoa(s.Pace.PerDay) + " requests, as set under Publishing Queue, are used up", wait: tomorrow.Sub(now)}
	}
	return nil
}

// noted holds a network back when it says that its allowance is nearly used.
func (c *caller) noted(ctx context.Context, network string, status int, h http.Header) {
	wait, why := time.Duration(0), ""
	if v, err := strconv.Atoi(h.Get("Retry-After")); err == nil && v > 0 && (status == 429 || status == 503) {
		wait, why = min(time.Duration(v)*time.Second, 24*time.Hour), "it asked to be left alone for a while"
	}
	if network == Meta {
		most, minutes := 0.0, 0.0
		look := func(m map[string]any) {
			for _, k := range []string{"call_count", "total_time", "total_cputime", "acc_id_util_pct"} {
				if v, ok := m[k].(float64); ok {
					most = max(most, v)
				}
			}
			if v, ok := m["estimated_time_to_regain_access"].(float64); ok {
				minutes = max(minutes, v)
			}
		}
		for _, k := range []string{"X-App-Usage", "X-Ad-Account-Usage"} {
			var m map[string]any
			if json.Unmarshal([]byte(h.Get(k)), &m) == nil {
				look(m)
			}
		}
		var list map[string][]map[string]any
		if json.Unmarshal([]byte(h.Get("X-Business-Use-Case-Usage")), &list) == nil {
			for _, l := range list {
				for _, m := range l {
					look(m)
				}
			}
		}
		if s, err := c.m.settings(ctx); err == nil && most >= float64(s.Pace.PausePercent) {
			wait = max(wait, 5*time.Minute, time.Duration(minutes)*time.Minute)
			why = strconv.Itoa(int(most)) + "% of its allowance is used"
		}
	}
	if wait > 0 {
		now := c.m.now().UTC()
		_, _ = c.m.DB.Exec(context.WithoutCancel(ctx), `UPDATE advertising_use SET held_until=$4,why=$5 WHERE tenant_id=$1 AND network=$2 AND day=$3::date`, owner(ctx), network, day(now), now.Add(wait), why)
	}
}

// bigClient is for uploads, which take longer than other requests.
var bigClient = &http.Client{Timeout: 10 * time.Minute, Transport: guardedClient.Transport, CheckRedirect: guardedClient.CheckRedirect}

// pageClient opens landing pages: public addresses only, with the few
// redirects such pages have.
var pageClient = &http.Client{Timeout: 15 * time.Second, Transport: guardedClient.Transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) > 5 || !slices.Contains([]string{"https", "http"}, req.URL.Scheme) {
		return http.ErrUseLastResponse
	}
	return nil
}}

// Matching asks which picture goes with which text.
type Matching struct {
	// Way is pairs (every picture with every text), even (pictures shared
	// out over the ad sets) or ai (pictures grouped by what they say).
	Way string `json:"way"`
	// Sets is how many ad sets to make for even and ai; 0 uses those there.
	Sets int `json:"sets"`
}

// matchDraft fills in a draft's ticks and which ad set each picture is in.
// The draft is changed only on the page, until someone saves it.
func (m *Module) matchDraft(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[Matching](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	d, _, err := m.draftFor(r, "buyer")
	if err != nil {
		return nil, err
	}
	if len(d.Pictures) == 0 {
		return nil, bad("Add pictures or videos first")
	}
	if in.Sets < 0 || in.Sets > mostSets || in.Way != "pairs" && in.Way != "even" && in.Way != "ai" {
		return nil, bad("Choose every pair, an even split or AI, and at most %d ad sets", mostSets)
	}
	if in.Way == "pairs" || len(d.Pairs) == 0 {
		d.Pairs = []Pair{}
		for _, p := range d.Pictures {
			for _, t := range d.Texts {
				d.Pairs = append(d.Pairs, Pair{Picture: p.ID, Text: t.ID})
			}
		}
	}
	if in.Way == "pairs" {
		for i := range d.Pictures {
			d.Pictures[i].Sets, d.Pictures[i].Why = nil, ""
		}
	} else {
		if in.Sets > 0 {
			base := AdSet{}
			if len(d.Sets) > 0 {
				base = d.Sets[0]
			}
			for len(d.Sets) < in.Sets {
				s := base
				s.ID, s.ExternalID, s.Name = platform.ID(), "", "Ad Set "+strconv.Itoa(len(d.Sets)+1)
				d.Sets = append(d.Sets, s)
			}
			d.Sets = d.Sets[:in.Sets]
		}
		if len(d.Sets) == 0 {
			return nil, bad("Add an ad set first")
		}
		if in.Way == "even" {
			for i := range d.Pictures {
				d.Pictures[i].Sets, d.Pictures[i].Why = []string{d.Sets[i%len(d.Sets)].ID}, ""
			}
		} else if err = m.group(ctx, platform.CurrentUser(r), &d); err != nil {
			return nil, err
		}
	}
	return &d, d.check(ctx, m, nil)
}

const groupPrompt = `Share out these ad pictures and videos over {count} ad sets, so that each ad set tests one idea: ads alike in style, message or angle belong together, and the ad sets differ from each other.

Pictures, by number:
<pictures>
{pictures}
</pictures>

Answer with JSON only: {"groups":[{"name":"the idea in 2 to 5 words","pictures":[1,2],"why":"one short sentence"}]}. Use exactly {count} groups and every number once.`

// group lets AI share out the pictures by what they show.
func (m *Module) group(ctx context.Context, u platform.User, d *Draft) error {
	about := []string{}
	for i, p := range d.Pictures {
		a, err := m.asset(ctx, p.Asset)
		if err != nil {
			return conflict("A picture is no longer in the library")
		}
		about = append(about, strconv.Itoa(i+1)+". "+line(a.Name+"; "+a.Headline+"; "+string(asJSON(a.Details))+"; "+string(asJSON(a.Tags)), 700))
	}
	res, err := m.ask(ctx, u, "match", campaignNode, adWriter, fill(groupPrompt, map[string]string{"count": strconv.Itoa(len(d.Sets)), "pictures": strings.Join(about, "\n")}), 300+60*len(d.Pictures)+120*len(d.Sets))
	if err != nil {
		return err
	}
	var out struct {
		Groups []struct {
			Name     string `json:"name"`
			Pictures []int  `json:"pictures"`
			Why      string `json:"why"`
		} `json:"groups"`
	}
	if err = fromAI(res.Text, &out); err != nil {
		return err
	}
	seen := map[int]bool{}
	for _, g := range out.Groups {
		for _, p := range g.Pictures {
			if p < 1 || p > len(d.Pictures) || seen[p] {
				return &refusal{502, "AI did not share out every picture once. Try again, or use the even split"}
			}
			seen[p] = true
		}
	}
	if len(out.Groups) != len(d.Sets) || len(seen) != len(d.Pictures) {
		return &refusal{502, "AI did not share out every picture once. Try again, or use the even split"}
	}
	for i, g := range out.Groups {
		if name := line(g.Name, 100); name != "" && d.Sets[i].ExternalID == "" {
			d.Sets[i].Name = name
		}
		for _, p := range g.Pictures {
			d.Pictures[p-1].Sets, d.Pictures[p-1].Why = []string{d.Sets[i].ID}, clip(g.Why, 300)
		}
	}
	return nil
}

// sameLink says whether two addresses are the same page, whatever tracking
// they carry.
func sameLink(a, b string) bool {
	x, err := url.Parse(a)
	y, err2 := url.Parse(b)
	return err == nil && err2 == nil && strings.EqualFold(x.Host, y.Host) && strings.TrimRight(x.Path, "/") == strings.TrimRight(y.Path, "/")
}
