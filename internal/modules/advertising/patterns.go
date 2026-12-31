package advertising

import (
	"math"
	"math/bits"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Which ads win, and what they have in common. This is Ad Studio's method,
// ported with its tests: within each ad set the best share of ads are the
// winners, a trait counts when more of its ads win than chance gives, and
// how sure that is comes from shuffling the winners many times and
// correcting for how many traits were tried (Benjamini and Hochberg). It
// shows what goes together, not what causes what.

const (
	shuffles       = 4095
	mostCandidates = 256
	mostUnits      = 2000
)

// Trait is one thing an ad has.
type Trait struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// adUnit is one picture or video in one ad set, over the period.
type adUnit struct {
	// cohort are the ads it competes with: the same account, ad set,
	// goal and kind.
	cohort, currency, asset string
	traits                  []Trait
	f                       Figures
	network                 string

	score float64
}

// Pattern is one or two traits that good ads share.
type Pattern struct {
	Traits []Trait `json:"traits"`
	// Ads have it, Wins of them are winners, and Expected would be by
	// chance.
	Ads      int     `json:"ads"`
	Wins     int     `json:"wins"`
	Expected float64 `json:"expected"`
	P        float64 `json:"p"`
	Q        float64 `json:"q"`
	// Strong holds after the correction; everything else is an early sign.
	Strong bool `json:"strong"`
	// Better is false for a trait whose ads do worse.
	Better bool `json:"better"`
	// Value is the metric of its ads, and Others of the ads they compete
	// with. Null when they are in more than one currency.
	Value    any    `json:"value"`
	Others   any    `json:"others"`
	Currency string `json:"currency"`
	// Assets are some of its ads.
	Assets []string `json:"assets"`
}

// Patterns is what was found, and what it was found in.
type Patterns struct {
	Metric   string    `json:"metric"`
	Since    string    `json:"since"`
	Until    string    `json:"until"`
	Patterns []Pattern `json:"patterns"`
	Tested   int       `json:"tested"`
	Eligible int       `json:"eligible"`
	Winners  int       `json:"winners"`
	Groups   int       `json:"groups"`
	// Unlinked ads have no picture in the library, so nothing is known of
	// what they show.
	Unlinked int `json:"unlinked"`
	// Repeated ads show a picture that counts once elsewhere already.
	Repeated int           `json:"repeated"`
	Limits   PatternLimits `json:"limits"`
	Makers   []string      `json:"makers"`
}

// Metric is a way to compare ads.
type Metric struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Low says that less is better.
	Low bool `json:"low"`
}

var patternMetrics = []Metric{{"costPerResult", "Cost per Result", "money", true}, {"costPerLead", "Cost per Lead", "money", true}, {"costPerPurchase", "Cost per Purchase", "money", true}, {"return", "Return on Spend", "times", false}, {"clickRate", "Click Rate", "percent", false},
	{"outboundRate", "Outbound Click Rate", "percent", false}, {"hookRate", "Hook Rate", "percent", false}, {"holdRate", "Hold Rate", "percent", false}, {"resultRate", "Results per Click", "percent", false}, {"engagementRate", "Engagement Rate", "percent", false},
	{"spend", "Share of Spend", "money", false}, {"cpm", "Cost per 1,000", "money", true}}

// scored is how good an ad is, more being better, or false when it cannot
// be said.
func scored(metric string, u adUnit) (float64, bool) {
	f := u.f
	if slices.Contains(unknown[u.network], map[string]string{"costPerLead": "leads", "costPerPurchase": "purchases", "return": "value", "hookRate": "plays3", "holdRate": "whole", "engagementRate": "engagement"}[metric]) {
		return 0, false
	}
	n := func(v int64) float64 { return float64(v) }
	div := func(a, b float64) (float64, bool) { return a / max(b, 1e-9), b > 0 }
	switch metric {
	// An ad that spent without a result counts as the worst, not as
	// missing.
	case "costPerResult":
		return div(f.Results, n(f.Spend))
	case "costPerLead":
		return div(f.Leads, n(f.Spend))
	case "costPerPurchase":
		return div(f.Purchases, n(f.Spend))
	case "return":
		return div(n(f.Value), n(f.Spend))
	case "clickRate":
		return div(n(f.Clicks), n(f.Impressions))
	case "outboundRate":
		return div(n(f.Outbound), n(f.Impressions))
	case "hookRate":
		if f.Plays3 == 0 {
			return 0, false
		}
		return div(n(f.Plays3), n(f.Impressions))
	case "holdRate":
		return div(n(f.Thru), n(f.Plays3))
	case "resultRate":
		return div(f.Results, max(n(f.Outbound), n(f.Clicks)*b2f(f.Outbound == 0)))
	case "engagementRate":
		return div(n(f.Engagement), n(f.Impressions))
	case "spend":
		return n(f.Spend), true
	case "cpm":
		v, ok := div(n(f.Spend), n(f.Impressions))
		return -v, ok && f.Spend > 0
	}
	return 0, false
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

type mask []uint64

func (m mask) set(i int) { m[i/64] |= 1 << (i % 64) }
func (m mask) has(i int) bool {
	return m[i/64]&(1<<(i%64)) != 0
}
func (m mask) both(o mask) int {
	n := 0
	for i, w := range m {
		n += bits.OnesCount64(w & o[i])
	}
	return n
}

// findPatterns looks for traits in units that are already one for each
// picture and ad set.
func findPatterns(units []adUnit, metric string, l PatternLimits) (Patterns, error) {
	out := Patterns{Metric: metric, Patterns: []Pattern{}, Limits: l}
	if len(units) > mostUnits {
		return out, bad("Choose one account or fewer days: this compares at most %d ads", mostUnits)
	}
	kept := []adUnit{}
	for _, u := range units {
		if u.f.Clicks < int64(l.Clicks) {
			continue
		}
		var ok bool
		if u.score, ok = scored(metric, u); ok {
			kept = append(kept, u)
		}
	}
	// A picture used in several ad sets counts once, where it was seen
	// most, so that copies do not look like proof.
	best := map[string]int{}
	for i, u := range kept {
		j, ok := best[u.asset]
		if !ok || u.f.Impressions > kept[j].f.Impressions || u.f.Impressions == kept[j].f.Impressions && u.cohort < kept[j].cohort {
			best[u.asset] = i
		}
	}
	cohorts := map[string][]adUnit{}
	for i, u := range kept {
		if best[u.asset] != i {
			out.Repeated++
			continue
		}
		cohorts[u.cohort] = append(cohorts[u.cohort], u)
	}
	names := []string{}
	for c := range cohorts {
		names = append(names, c)
	}
	slices.Sort(names)
	all := []adUnit{}
	type stratum struct{ from, size, wins int }
	strata := []stratum{}
	for _, c := range names {
		g := cohorts[c]
		if len(g) < l.Group {
			continue
		}
		results, spend := 0.0, int64(0)
		for _, u := range g {
			switch metric {
			case "costPerLead":
				results += u.f.Leads
			case "costPerPurchase":
				results += u.f.Purchases
			default:
				results += u.f.Results
			}
			spend += u.f.Spend
		}
		if strings.HasPrefix(metric, "costPer") || metric == "resultRate" {
			if results < float64(l.GroupResults) {
				continue
			}
		}
		if metric == "spend" && spend <= 0 {
			continue
		}
		slices.SortFunc(g, func(a, b adUnit) int {
			if a.score != b.score {
				if a.score > b.score {
					return -1
				}
				return 1
			}
			return strings.Compare(a.asset, b.asset)
		})
		n := int(math.Ceil(float64(len(g)) * float64(l.Winners) / 100))
		if n >= len(g) || g[n-1].score == g[n].score {
			// A tie at the edge would make a winner of the alphabet.
			continue
		}
		strata = append(strata, stratum{len(all), len(g), n})
		all = append(all, g...)
	}
	out.Eligible, out.Groups = len(all), len(strata)
	if len(all) == 0 {
		return out, nil
	}
	words := (len(all) + 63) / 64
	winners := make(mask, words)
	for _, s := range strata {
		out.Winners += s.wins
		for i := s.from; i < s.from+s.wins; i++ {
			winners.set(i)
		}
	}
	has := map[Trait]mask{}
	for i, u := range all {
		for _, t := range u.traits {
			if has[t] == nil {
				has[t] = make(mask, words)
			}
			has[t].set(i)
		}
	}
	// A trait says something only where some ads of a set have it and
	// others do not.
	within := func(m mask) (mask, float64, int) {
		out, expected, n := make(mask, words), 0.0, 0
		for _, s := range strata {
			c := 0
			for i := s.from; i < s.from+s.size; i++ {
				if m.has(i) {
					c++
				}
			}
			if c == 0 || c == s.size {
				continue
			}
			expected += float64(c*s.wins) / float64(s.size)
			n += c
			for i := s.from; i < s.from+s.size; i++ {
				if m.has(i) {
					out.set(i)
				}
			}
		}
		return out, expected, n
	}
	order := func(a, b Trait) int {
		if c := strings.Compare(a.Field, b.Field); c != 0 {
			return c
		}
		return strings.Compare(a.Value, b.Value)
	}
	singles := []Trait{}
	for t, m := range has {
		if _, _, n := within(m); n > 0 {
			singles = append(singles, t)
		}
	}
	slices.SortFunc(singles, order)
	type candidate struct {
		traits       []Trait
		m            mask
		ads, wins    int
		expected     float64
		up, down     int
		p, q, pd, qd float64
	}
	list := []*candidate{}
	try := func(traits []Trait, m mask) {
		m, expected, n := within(m)
		if n >= l.Ads {
			list = append(list, &candidate{traits: traits, m: m, ads: n, wins: m.both(winners), expected: expected, up: 1, down: 1})
		}
	}
	for i, a := range singles {
		try([]Trait{a}, has[a])
		for _, b := range singles[i+1:] {
			if a.Field == b.Field {
				continue
			}
			m := make(mask, words)
			any := false
			for w := range m {
				m[w] = has[a][w] & has[b][w]
				any = any || m[w] != 0
			}
			if any {
				try([]Trait{a, b}, m)
			}
		}
	}
	slices.SortStableFunc(list, func(a, b *candidate) int { return b.ads - a.ads })
	if len(list) > mostCandidates {
		list = list[:mostCandidates]
	}
	out.Tested = len(list)
	// The same numbers give the same answer each time.
	rng := rand.New(rand.NewPCG(195558010, 1))
	sample := make(mask, words)
	places := make([]int, len(all))
	for range shuffles {
		clear(sample)
		for _, s := range strata {
			p := places[:s.size]
			for i := range p {
				p[i] = s.from + i
			}
			for i := range s.wins {
				j := i + rng.IntN(s.size-i)
				p[i], p[j] = p[j], p[i]
				sample.set(p[i])
			}
		}
		for _, c := range list {
			n := sample.both(c.m)
			if n >= c.wins {
				c.up++
			}
			if n <= c.wins {
				c.down++
			}
		}
	}
	correct := func(p func(*candidate) *float64, q func(*candidate) *float64, count func(*candidate) int) {
		sorted := slices.Clone(list)
		slices.SortStableFunc(sorted, func(a, b *candidate) int { return count(a) - count(b) })
		v := 1.0
		for i := len(sorted) - 1; i >= 0; i-- {
			c := sorted[i]
			*p(c) = float64(count(c)) / float64(shuffles+1)
			v = min(v, *p(c)*float64(len(sorted))/float64(i+1))
			*q(c) = v
		}
	}
	correct(func(c *candidate) *float64 { return &c.p }, func(c *candidate) *float64 { return &c.q }, func(c *candidate) int { return c.up })
	correct(func(c *candidate) *float64 { return &c.pd }, func(c *candidate) *float64 { return &c.qd }, func(c *candidate) int { return c.down })
	sure := float64(l.Chance) / 100
	for _, c := range list {
		if float64(c.wins) == c.expected {
			continue
		}
		x := Pattern{Traits: c.traits, Ads: c.ads, Wins: c.wins, Expected: math.Round(c.expected*100) / 100, P: c.p, Q: c.q, Better: float64(c.wins) > c.expected, Assets: []string{}}
		if !x.Better {
			x.P, x.Q = c.pd, c.qd
			if x.P > 0.25 {
				// Few winners among few ads means nothing.
				continue
			}
		}
		x.Strong = x.Q <= sure
		var with, without Figures
		one := true
		for _, s := range strata {
			some := false
			for i := s.from; i < s.from+s.size; i++ {
				some = some || c.m.has(i)
			}
			if !some {
				continue
			}
			for i := s.from; i < s.from+s.size; i++ {
				u := all[i]
				if x.Currency == "" {
					x.Currency = u.currency
				}
				one = one && x.Currency == u.currency
				if c.m.has(i) {
					with.add(u.f)
					if len(x.Assets) < 12 {
						x.Assets = append(x.Assets, u.asset)
					}
				} else {
					without.add(u.f)
				}
			}
		}
		if money := slices.ContainsFunc(patternMetrics, func(m Metric) bool { return m.ID == metric && m.Kind == "money" }); one || !money {
			if metric == "spend" {
				x.Value, x.Others = with.Spend, without.Spend
			} else {
				x.Value, x.Others = with.values("results", "", 0)[metric], without.values("results", "", 0)[metric]
			}
		}
		out.Patterns = append(out.Patterns, x)
	}
	slices.SortStableFunc(out.Patterns, func(a, b Pattern) int {
		if a.Better != b.Better {
			return int(b2f(b.Better) - b2f(a.Better))
		}
		switch {
		case a.Q < b.Q:
			return -1
		case a.Q > b.Q:
			return 1
		}
		x, y := math.Abs(float64(a.Wins)-a.Expected), math.Abs(float64(b.Wins)-b.Expected)
		switch {
		case x > y:
			return -1
		case x < y:
			return 1
		}
		return len(a.Traits) - len(b.Traits)
	})
	if len(out.Patterns) > 50 {
		out.Patterns = out.Patterns[:50]
	}
	return out, nil
}

// traitsOf are what is known of a picture or video.
func traitsOf(a Asset) []Trait {
	out := []Trait{}
	add := func(field, value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value != "" && value != "unknown" && value != "none" && value != "null" && len(value) <= 500 {
			out = append(out, Trait{field, value})
		}
	}
	d := a.Details
	for k, v := range d.fields() {
		add(k, *v)
	}
	add("madeBy", a.MadeBy)
	add("source", a.Source)
	add("kind", a.Kind)
	add("ready style", a.StyleID)
	add("brand", a.BrandID)
	add("product", a.ProductID)
	add("button", a.Button)
	for k, v := range a.Tags {
		add("tag: "+k, v)
	}
	slices.SortFunc(out, func(a, b Trait) int { return strings.Compare(a.Field+"\n"+a.Value, b.Field+"\n"+b.Value) })
	return out
}

func (m *Module) readPatterns(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, p := r.Context(), r.URL.Query()
	metric := firstOf(p.Get("metric"), "costPerResult")
	if !slices.ContainsFunc(patternMetrics, func(x Metric) bool { return x.ID == metric }) {
		return nil, bad("There is no such metric")
	}
	days, err := numberOf(r, "days", 90, 7, 90)
	if err != nil {
		return nil, err
	}
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	if id := p.Get("account"); id != "" {
		mine = slices.DeleteFunc(mine, func(a Account) bool { return a.ID != id })
	}
	// Results of the last days still come in, so those days wait.
	until := m.now().UTC().AddDate(0, 0, -s.Patterns.Settled-1)
	since := until.AddDate(0, 0, 1-days)
	rows, err := m.DB.Query(ctx, `SELECT x.account_id::text,x.adset,x.asset_id,COALESCE(max(c.objective),''),`+figureSums+` FROM advertising_ad_days n JOIN advertising_ads x ON x.account_id=n.account_id AND x.external_id=n.ad
 LEFT JOIN advertising_campaigns c ON c.account_id=x.account_id AND c.external_id=x.campaign WHERE n.account_id::text=ANY($1) AND n.day BETWEEN $2::date AND $3::date GROUP BY 1,2,3`, idsOf(mine), day(since), day(until))
	type sum struct {
		account, set, asset, goal string
		f                         Figures
	}
	list, err := collect(rows, err, func(r pgx.CollectableRow, x *sum) error {
		return r.Scan(append([]any{&x.account, &x.set, &x.asset, &x.goal}, x.f.into()...)...)
	})
	if err != nil {
		return nil, err
	}
	var unlinked int
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM advertising_ads x WHERE x.account_id::text=ANY($1) AND x.asset_id='' AND EXISTS(SELECT 1 FROM advertising_ad_days n WHERE n.account_id=x.account_id AND n.ad=x.external_id AND n.day BETWEEN $2::date AND $3::date)`,
		idsOf(mine), day(since), day(until)).Scan(&unlinked); err != nil {
		return nil, err
	}
	ids := []string{}
	for _, x := range list {
		if x.asset != "" && !slices.Contains(ids, x.asset) {
			ids = append(ids, x.asset)
		}
	}
	assets, err := m.assetsWhere(ctx, `WHERE a.id::text=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	known := map[string]Asset{}
	makers := []string{}
	for _, a := range assets {
		known[a.ID] = a
		if a.MadeBy != "" && !slices.Contains(makers, a.MadeBy) {
			makers = append(makers, a.MadeBy)
		}
	}
	slices.Sort(makers)
	units := []adUnit{}
	for _, x := range list {
		a, ok := known[x.asset]
		if !ok || p.Get("maker") != "" && a.MadeBy != p.Get("maker") {
			continue
		}
		acc := mine[slices.IndexFunc(mine, func(a Account) bool { return a.ID == x.account })]
		units = append(units, adUnit{cohort: strings.Join([]string{x.account, x.set, x.goal, a.Kind}, "|"), currency: acc.Currency, network: acc.Network, asset: x.asset, traits: traitsOf(a), f: x.f})
	}
	out, err := findPatterns(units, metric, s.Patterns)
	out.Since, out.Until, out.Unlinked, out.Makers = day(since), day(until), unlinked, makers
	return out, err
}
