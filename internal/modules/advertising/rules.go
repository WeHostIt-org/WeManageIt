package advertising

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Rules act without anyone watching: they pause what does not work, raise
// what does, and stop ads whose page is down. A rule acts as the person who
// saved it, with what they may do now, and follows the same limits and
// approvals as they would.

// Rule is one of them.
type Rule struct {
	Kept
	Name string `json:"name"`
	// State is off, dry (it only says what it would do) or on.
	State string `json:"state"`
	// Accounts it covers; none is every one its owner may buy for.
	Accounts []string `json:"accounts"`
	// Level is campaign, set or ad.
	Level string `json:"level"`
	// Words limits it to names with these words.
	Words string `json:"words"`
	// When is numbers, or page when the landing page is down.
	When string `json:"when"`
	// Conditions must all be true.
	Conditions []Condition `json:"conditions"`
	// Currency is that of the amounts; accounts with another are left out.
	Currency string `json:"currency"`
	// Then is pause, budget or suggest.
	Then string `json:"then"`
	// Percent changes a budget by -50 to 50, and Most is the highest day's
	// budget it may reach.
	Percent int   `json:"percent"`
	Most    int64 `json:"most"`
	// Again starts what it paused once the page answers.
	Again bool `json:"again"`
	// OwnerID is who it acts as.
	OwnerID string `json:"ownerId"`
}

// Condition compares a number of the last days, today included.
type Condition struct {
	Metric string `json:"metric"`
	// Is is below, above.
	Is string `json:"is"`
	// Value is in millionths for money, and a share of 1 for a rate.
	Value float64 `json:"value"`
	Days  int     `json:"days"`
}

// ruleMetrics are what conditions may ask about.
var ruleMetrics = []Metric{{"spend", "Spend", "money", false}, {"results", "Results", "count", false}, {"leads", "Leads", "count", false}, {"purchases", "Purchases", "count", false},
	{"costPerResult", "Cost per Result", "money", true}, {"costPerLead", "Cost per Lead", "money", true}, {"costPerPurchase", "Cost per Purchase", "money", true}, {"return", "Return on Spend", "times", false},
	{"clicks", "Clicks", "count", false}, {"clickRate", "Click Rate", "percent", false}, {"costPerClick", "Cost per Click", "money", true}, {"cpm", "Cost per 1,000", "money", true}, {"impressions", "Impressions", "count", false}, {"frequency", "Times Seen per Person, 7 Days", "times", true}}

func metricOf(id string) (Metric, bool) {
	i := slices.IndexFunc(ruleMetrics, func(m Metric) bool { return m.ID == id })
	if i < 0 {
		return Metric{}, false
	}
	return ruleMetrics[i], true
}

func (r *Rule) title() string { return r.Name }

func (r *Rule) check(_ context.Context, m *Module, req *http.Request) error {
	r.Name, r.Words, r.Currency = line(r.Name, 120), line(r.Words, 120), currencyOf(r.Currency)
	r.State, r.Level, r.When = firstOf(r.State, "dry"), firstOf(r.Level, "ad"), firstOf(r.When, "numbers")
	// Whoever saves it is who it acts as from now on.
	r.OwnerID = platform.CurrentUser(req).ID
	if !slices.Contains([]string{"off", "dry", "on"}, r.State) || levelNames[r.Level] == "" || r.When != "numbers" && r.When != "page" {
		return bad("A rule is off, a dry run or on, and looks at campaigns, ad sets or ads")
	}
	levels, err := m.levels(req)
	if err != nil {
		return err
	}
	if len(r.Accounts) > 200 {
		return bad("Choose at most 200 ad accounts")
	}
	if r.Accounts == nil {
		r.Accounts = []string{}
	}
	for _, id := range r.Accounts {
		if rank(levels[id]) < rank("buyer") {
			return denied("A rule covers only ad accounts you may buy for")
		}
	}
	if r.When == "page" {
		r.Level, r.Then, r.Conditions = "ad", "pause", []Condition{}
		return nil
	}
	r.Again = false
	if len(r.Conditions) == 0 || len(r.Conditions) > 6 {
		return bad("Give a rule 1 to 6 conditions")
	}
	for _, c := range r.Conditions {
		x, ok := metricOf(c.Metric)
		switch {
		case !ok || c.Is != "below" && c.Is != "above":
			return bad("Each condition names a number that is above or below a value")
		case math.IsNaN(c.Value) || c.Value < 0 || c.Value > 1e15:
			return bad("Give the value of each condition")
		case !between(c.Days, 1, 30):
			return bad("Look at the last 1 to 30 days")
		case x.Kind == "money" && r.Currency == "":
			return bad("Say which currency the amounts are in")
		case c.Metric == "frequency" && r.Level != "ad":
			return bad("Only single ads know how often each person saw them")
		}
	}
	switch r.Then {
	case "pause":
	case "budget":
		if r.Level == "ad" {
			return bad("An ad has no budget. Choose campaigns or ad sets")
		}
		if r.Percent == 0 || !between(r.Percent, -50, 50) {
			return bad("Change a budget by up to 50 percent at once")
		}
		if r.Percent > 0 && r.Most <= 0 {
			return bad("Say the highest budget a day the rule may reach")
		}
		if r.Percent > 0 && r.Currency == "" {
			return bad("Say which currency the amounts are in")
		}
	case "suggest":
		if r.Level != "ad" {
			return bad("New versions are made of single ads")
		}
	default:
		return bad("A rule pauses, changes a budget or suggests new versions")
	}
	return nil
}

// RuleHit is something a rule did, or would have done.
type RuleHit struct {
	ID        string    `json:"id"`
	RuleID    string    `json:"ruleId"`
	Rule      string    `json:"rule"`
	At        time.Time `json:"at"`
	AccountID string    `json:"accountId"`
	Level     string    `json:"level"`
	ThingID   string    `json:"thingId"`
	Name      string    `json:"name"`
	Action    string    `json:"action"`
	// State is would, done, refused, suggested or undone.
	State   string `json:"state"`
	Message string `json:"message"`
	JobID   string `json:"jobId"`
	AssetID string `json:"assetId"`
	// Copies are new versions of an ad's text.
	Copies []Copy `json:"copies"`
}

// RuleRow is a rule with its owner and last hit.
type RuleRow struct {
	Rule
	Owner string   `json:"owner"`
	Last  *RuleHit `json:"last"`
	// Hits is how often it acted or would have in 28 days.
	Hits int `json:"hits"`
	// Problem is why it does nothing.
	Problem string `json:"problem"`
	MayEdit bool   `json:"mayEdit"`
}

// RuleList is every rule, and what conditions may ask about.
type RuleList struct {
	Rules   []RuleRow `json:"rules"`
	Metrics []Metric  `json:"metrics"`
}

const hitColumns = `SELECT h.id::text,h.rule_id,h.rule,h.at,h.account_id::text,h.level,h.thing,h.name,h.action,h.state,h.message,h.job_id,h.asset_id,h.copies FROM advertising_rule_hits h `

func scanHit(r pgx.CollectableRow, x *RuleHit) error {
	return r.Scan(&x.ID, &x.RuleID, &x.Rule, &x.At, &x.AccountID, &x.Level, &x.ThingID, &x.Name, &x.Action, &x.State, &x.Message, &x.JobID, &x.AssetID, &x.Copies)
}

func (m *Module) listRules(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := readKept[Rule](ctx, m, "rule", "")
	if err != nil {
		return nil, err
	}
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON(h.rule_id) `+strings.TrimPrefix(hitColumns, "SELECT ")+`WHERE h.tenant_id=$1 AND h.account_id::text=ANY($2) ORDER BY h.rule_id,h.at DESC,h.seq DESC`, owner(ctx), idsOf(mine))
	last, err := collect(rows, err, scanHit)
	if err != nil {
		return nil, err
	}
	out := RuleList{Rules: []RuleRow{}, Metrics: ruleMetrics}
	for _, x := range list {
		row := RuleRow{Rule: x, MayEdit: m.manages(r) || x.OwnerID == platform.CurrentUser(r).ID}
		if u, ok := m.person(ctx, x.OwnerID); ok {
			row.Owner = u.Username
		} else {
			row.Problem = "The person it acts as can no longer sign in. Save it again to take it over"
		}
		if i := slices.IndexFunc(last, func(h RuleHit) bool { return h.RuleID == x.ID }); i >= 0 {
			row.Last = &last[i]
		}
		if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM advertising_rule_hits WHERE rule_id=$1 AND at>$2::timestamptz-interval '28 days'`, x.ID, m.now()).Scan(&row.Hits); err != nil {
			return nil, err
		}
		out.Rules = append(out.Rules, row)
	}
	return out, nil
}

func (m *Module) person(ctx context.Context, id string) (platform.User, bool) {
	if m.ActiveUser == nil || id == "" {
		return platform.User{}, false
	}
	return m.ActiveUser(ctx, id)
}

func (m *Module) saveRule(w http.ResponseWriter, r *http.Request) (any, error) {
	v, ok := input[Rule](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	if v.ID = r.PathValue("id"); v.ID == "" {
		v.Kept = Kept{}
	} else if err := m.mayRule(r, v.ID); err != nil {
		return nil, err
	}
	return &v, saveKept[Rule](ctx, m, r, "rule", &v)
}

// mayRule lets the person a rule acts as change it, and those who manage.
func (m *Module) mayRule(r *http.Request, id string) error {
	old, err := oneKept[Rule](r.Context(), m, "rule", id)
	if err == nil && old.OwnerID != platform.CurrentUser(r).ID && !m.manages(r) {
		err = denied("Only the person this rule acts as, or someone who manages Advertising, may change it")
	}
	return err
}

func (m *Module) removeRule(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	if err := m.mayRule(r, id); err != nil {
		return nil, err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM advertising_kept WHERE id::text=$1 AND kind='rule'`, id); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.rule.delete", id, nil, nil)
	return nil, nil
}

func (m *Module) listHits(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, hitColumns+`WHERE h.tenant_id=$1 AND h.account_id::text=ANY($2) AND ($3='' OR h.rule_id=$3) ORDER BY h.at DESC,h.seq DESC LIMIT 200`, owner(ctx), idsOf(mine), r.URL.Query().Get("rule"))
	return collect(rows, err, scanHit)
}

// tryRule answers what a rule would do now, without doing it.
func (m *Module) tryRule(w http.ResponseWriter, r *http.Request) (any, error) {
	v, ok := input[Rule](w, r)
	if !ok {
		return raw{}, nil
	}
	if err := v.check(r.Context(), m, r); err != nil {
		return nil, err
	}
	out := []RuleHit{}
	accounts, err := m.ruled(r.Context(), v, platform.CurrentUser(r))
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		list, err := m.matches(r.Context(), v, a)
		if err != nil {
			return nil, err
		}
		for _, x := range list {
			h := RuleHit{Rule: v.Name, At: m.now(), AccountID: a.ID, Level: v.Level, ThingID: x.id, Name: x.name, Action: v.Then, State: "would", Message: x.why, AssetID: x.asset, Copies: []Copy{}}
			if c, skip := v.change(a, x); skip != "" {
				h.State, h.Message = "refused", skip
			} else if v.Then == "budget" {
				h.Message = "Budget " + inMoney(c.Was, a.Currency) + " to " + inMoney(c.Budget, a.Currency) + ". " + h.Message
			}
			out = append(out, h)
		}
	}
	return out, nil
}

// ruled are the accounts a rule covers and its owner may still buy for.
func (m *Module) ruled(ctx context.Context, r Rule, u platform.User) ([]Account, error) {
	list, err := m.accountsWhere(ctx, `WHERE a.used AND a.tenant_id=$1`, owner(ctx))
	if err != nil {
		return nil, err
	}
	out := []Account{}
	for _, a := range list {
		if len(r.Accounts) > 0 && !slices.Contains(r.Accounts, a.ID) || r.Currency != "" && a.Currency != r.Currency {
			continue
		}
		level, err := m.levelOf(ctx, u, a.ID)
		if err != nil {
			return nil, err
		}
		if rank(level) >= rank("buyer") {
			out = append(out, a)
		}
	}
	return out, nil
}

// measured is a campaign, ad set or ad with its figures.
type measured struct {
	id, name, asset, link, headline, body, why string
	budget                                     *int64
	budgetKind                                 string
	frequency                                  *float64
	f                                          Figures
}

// running lists what runs at a level, with its last days.
func (m *Module) running(ctx context.Context, account, level string, days int) ([]measured, error) {
	from, on, frequency, more := "advertising_ads t", "x.external_id=t.external_id", "t.frequency", "t.asset_id,t.link,t.headline,t.body,NULL::bigint,''"
	switch level {
	case "campaign":
		from, on, frequency, more = "advertising_campaigns t", "x.campaign=t.external_id", "NULL::double precision", "'','','','',t.budget,t.budget_kind"
	case "set":
		from, on, frequency, more = "advertising_sets t", "x.adset=t.external_id", "NULL::double precision", "'','','','',t.budget,t.budget_kind"
	}
	rows, err := m.DB.Query(ctx, `SELECT t.external_id,t.name,`+more+`,`+frequency+`,`+figureSums+` FROM `+from+` LEFT JOIN advertising_ads x ON x.account_id=t.account_id AND `+on+`
 LEFT JOIN advertising_ad_days n ON n.account_id=x.account_id AND n.ad=x.external_id AND n.day>$2::date-$3::int AND n.day<=$2::date
 WHERE t.account_id=$1 AND t.state='running' GROUP BY t.account_id,t.external_id ORDER BY t.external_id`, account, day(m.now().UTC()), days)
	return collect(rows, err, func(r pgx.CollectableRow, x *measured) error {
		return r.Scan(append([]any{&x.id, &x.name, &x.asset, &x.link, &x.headline, &x.body, &x.budget, &x.budgetKind, &x.frequency}, x.f.into()...)...)
	})
}

// matches are what a rule is about right now.
func (m *Module) matches(ctx context.Context, r Rule, a Account) ([]measured, error) {
	if r.When == "page" {
		return m.pagesDown(ctx, r, a)
	}
	// Numbers from before a break in reading would act on the past.
	if a.ReadAt == nil || a.ReadAt.Before(m.now().Add(-6*time.Hour)) {
		return nil, nil
	}
	by := map[int]map[string]measured{}
	var first []measured
	for _, c := range r.Conditions {
		if by[c.Days] != nil {
			continue
		}
		list, err := m.running(ctx, a.ID, r.Level, c.Days)
		if err != nil {
			return nil, err
		}
		by[c.Days] = map[string]measured{}
		for _, x := range list {
			by[c.Days][x.id] = x
		}
		if first == nil {
			first = list
		}
	}
	out := []measured{}
	for _, x := range first {
		if r.Words != "" && !strings.Contains(strings.ToLower(x.name), strings.ToLower(r.Words)) {
			continue
		}
		why, all := []string{}, true
		for _, c := range r.Conditions {
			y := by[c.Days][x.id]
			v, ok := asNumber(y.f.values("results", a.Network, 0)[c.Metric])
			if c.Metric == "frequency" {
				if ok = y.frequency != nil; ok {
					v = *y.frequency
				}
			}
			if !ok || c.Is == "below" && v >= c.Value || c.Is == "above" && v <= c.Value {
				all = false
				break
			}
			k, _ := metricOf(c.Metric)
			why = append(why, fmt.Sprintf("%s is %s in %s", k.Name, shown(k, v, a.Currency), plural(c.Days, "day")))
		}
		if all {
			x.why = strings.Join(why, ", ")
			out = append(out, x)
		}
	}
	return out, nil
}

func shown(k Metric, v float64, currency string) string {
	switch k.Kind {
	case "money":
		return inMoney(int64(v), currency)
	case "percent":
		return strconv.FormatFloat(v*100, 'f', 2, 64) + "%"
	}
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

// pageWait is how long a page must be down.
const pageWait = 5 * time.Minute

// pagesDown are the running ads whose page Status says is down.
func (m *Module) pagesDown(ctx context.Context, r Rule, a Account) ([]measured, error) {
	if m.Monitor == nil {
		return nil, nil
	}
	list, err := m.running(ctx, a.ID, "ad", 1)
	if err != nil {
		return nil, err
	}
	state := map[string]bool{}
	out := []measured{}
	for _, x := range list {
		if x.link == "" || r.Words != "" && !strings.Contains(strings.ToLower(x.name), strings.ToLower(r.Words)) {
			continue
		}
		down, ok := state[x.link]
		if !ok {
			if down, err = m.downFor(ctx, x.link); err != nil {
				return nil, err
			}
			state[x.link] = down
		}
		if down {
			x.why = clip(x.link, 200) + " does not answer"
			out = append(out, x)
		}
	}
	return out, nil
}

// downFor is true once a page has been down for pageWait.
func (m *Module) downFor(ctx context.Context, link string) (bool, error) {
	sum := sha256.Sum256([]byte(link))
	key := "down-" + hex.EncodeToString(sum[:8])
	if m.Monitor(ctx, link) != "down" {
		_, err := m.DB.Exec(ctx, `DELETE FROM advertising_marks WHERE tenant_id=$1 AND name=$2`, owner(ctx), key)
		return false, err
	}
	if _, err := m.once(ctx, key); err != nil {
		return false, err
	}
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT at FROM advertising_marks WHERE tenant_id=$1 AND name=$2`, owner(ctx), key).Scan(&at)
	return err == nil && !at.After(m.now().Add(-pageWait)), err
}

// change is what a rule asks for, or why it does not.
func (r Rule) change(a Account, x measured) (Change, string) {
	c := Change{AccountID: a.ID, Level: r.Level, ID: x.id, Action: "pause", Reason: x.why, Rule: r.Name, Confirm: true}
	if r.Then != "budget" {
		return c, ""
	}
	if x.budget == nil {
		return c, "It has no budget of its own"
	}
	if x.budgetKind != "daily" {
		return c, "Rules change only budgets for a day"
	}
	c.Action, c.Was = "budget", *x.budget
	// Whole cents.
	c.Budget = int64(math.Round(float64(c.Was)*(1+float64(r.Percent)/100)/1e4)) * 1e4
	if r.Percent > 0 && c.Budget > r.Most {
		if c.Budget = r.Most; c.Was >= r.Most {
			return c, "It is at the most this rule allows"
		}
	}
	if c.Budget == c.Was || c.Budget <= 0 {
		return c, "The budget is too small to change"
	}
	return c, ""
}

// stepRules runs the rules: those about pages each minute, the others once
// an hour.
func (m *Module) stepRules(ctx context.Context) error {
	b, err := m.brakes(ctx, m.DB)
	if err != nil || b.Stopped {
		return err
	}
	list, err := readKept[Rule](ctx, m, "rule", "")
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.State != "on" && r.State != "dry" {
			continue
		}
		u, ok := m.person(ctx, r.OwnerID)
		if !ok {
			continue
		}
		if r.When != "page" {
			new, err := m.once(ctx, "rule-"+r.ID+"-"+strconv.Itoa(r.Revision)+"-"+m.now().UTC().Format("2006010215"))
			if err != nil {
				return err
			}
			if !new {
				continue
			}
		}
		accounts, err := m.ruled(ctx, r, u)
		if err != nil {
			return err
		}
		for _, a := range accounts {
			found, err := m.matches(ctx, r, a)
			if err != nil {
				return err
			}
			for _, x := range found {
				if err = m.act(ctx, r, u, a, x); err != nil {
					return err
				}
			}
			if r.When == "page" && r.Again && r.State == "on" {
				if err = m.startAgain(ctx, r, u, a); err != nil {
					return err
				}
			}
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM advertising_rule_hits WHERE tenant_id=$1 AND at<$2::timestamptz-interval '1 year'`, owner(ctx), m.now())
	return err
}

// rest is how long a rule leaves something alone after it looked at it: a
// changed budget needs its days to show.
func (r Rule) rest() time.Duration {
	most := 1
	for _, c := range r.Conditions {
		most = max(most, c.Days)
	}
	switch r.Then {
	case "budget":
		return time.Duration(most) * 24 * time.Hour
	case "suggest":
		return 14 * 24 * time.Hour
	}
	return 24 * time.Hour
}

func (m *Module) act(ctx context.Context, r Rule, u platform.User, a Account, x measured) error {
	var recent bool
	// What it only would have done does not keep it from doing it.
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM advertising_rule_hits WHERE rule_id=$1 AND account_id=$2 AND thing=$3 AND at>$4 AND (state<>'would' OR $5) AND state<>'undone')`, r.ID, a.ID, x.id, m.now().Add(-r.rest()), r.State == "dry").Scan(&recent); err != nil || recent {
		return err
	}
	h := RuleHit{RuleID: r.ID, Rule: r.Name, AccountID: a.ID, Level: r.Level, ThingID: x.id, Name: x.name, Action: r.Then, State: "done", Message: x.why, AssetID: x.asset, Copies: []Copy{}}
	c, skip := r.change(a, x)
	if r.Then == "budget" && skip == "" {
		h.Message = "Budget " + inMoney(c.Was, a.Currency) + " to " + inMoney(c.Budget, a.Currency) + ". " + h.Message
	}
	switch {
	case skip != "":
		h.State, h.Message = "refused", skip
	case r.State == "dry":
		h.State = "would"
	case r.Then == "suggest":
		h.State = "suggested"
		h.Copies = m.versions(ctx, u, x)
	default:
		j, err := m.change(ctx, u, a, c)
		if err != nil {
			status, message := words(err)
			if status == 500 {
				return err
			}
			h.State, h.Message = "refused", message
		}
		h.JobID = j.ID
		if err == nil && j.State == "approval" {
			h.Message += ". It waits for approval"
		}
	}
	if err := m.hit(ctx, h); err != nil {
		return err
	}
	if h.State == "done" || h.State == "suggested" {
		what := map[string]string{"pause": " Paused ", "budget": " Changed the Budget of ", "suggest": " Suggests New Versions of "}[r.Then]
		m.tell(ctx, "advertising-rule-"+r.ID+"-"+x.id, "info", "Rule "+r.Name+what+x.name, h.Message, map[string]string{"Account": a.Name})
	}
	return nil
}

func (m *Module) hit(ctx context.Context, h RuleHit) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO advertising_rule_hits(id,rule_id,rule,at,account_id,level,thing,name,action,state,message,job_id,asset_id,copies,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		platform.ID(), h.RuleID, h.Rule, m.now(), h.AccountID, h.Level, h.ThingID, clip(h.Name, 300), h.Action, h.State, clip(h.Message, 500), h.JobID, h.AssetID, h.Copies, owner(ctx))
	return err
}

const versionPrompt = `People have seen this ad too often. Write 4 new versions that say the same offer in another way. Keep every fact, price and promise as it is and add none.
Headline: """{headline}"""
Text: """{body}"""
Answer only with JSON: {"variations":[{"headline":"under 40 characters","body":"under 200 characters","cta":"a button of two or three words"}]}`

// versions writes an ad's text anew; without AI the rule only points at the
// ad.
func (m *Module) versions(ctx context.Context, u platform.User, x measured) []Copy {
	out := []Copy{}
	if m.AI == nil || x.headline == "" && x.body == "" {
		return out
	}
	res, err := m.ask(ctx, u, "copy", createNode, adWriter, fill(versionPrompt, map[string]string{"headline": x.headline, "body": x.body}), 1500)
	if err != nil {
		return out
	}
	var got struct {
		Variations []struct{ Headline, Body, CTA string } `json:"variations"`
	}
	if fromAI(res.Text, &got) != nil {
		return out
	}
	for _, v := range got.Variations {
		c := Copy{Headline: v.Headline, Body: v.Body, Button: v.CTA}
		if c.tidy(&Brand{}); c.Headline != "" && len(out) < 4 {
			out = append(out, c)
		}
	}
	return out
}

// startAgain starts the ads a rule paused once their page answers. Starting
// may still need someone's approval.
func (m *Module) startAgain(ctx context.Context, r Rule, u platform.User, a Account) error {
	rows, err := m.DB.Query(ctx, hitColumns+`JOIN advertising_ads x ON x.account_id=h.account_id AND x.external_id=h.thing JOIN advertising_jobs j ON j.id::text=h.job_id
 WHERE h.rule_id=$1 AND h.account_id=$2 AND h.state='done' AND h.action='pause' AND j.state='done' AND x.state='paused' ORDER BY h.at,h.seq`, r.ID, a.ID)
	list, err := collect(rows, err, scanHit)
	if err != nil {
		return err
	}
	for _, h := range list {
		var link string
		if err = m.DB.QueryRow(ctx, `SELECT link FROM advertising_ads WHERE account_id=$1 AND external_id=$2`, a.ID, h.ThingID).Scan(&link); err != nil {
			return err
		}
		if m.Monitor(ctx, link) != "up" {
			continue
		}
		j, err := m.change(ctx, u, a, Change{AccountID: a.ID, Level: "ad", ID: h.ThingID, Action: "start", Reason: "Its page answers again", Rule: r.Name})
		message := "Its page answers again"
		if err != nil {
			status, say := words(err)
			if status == 500 {
				return err
			}
			message = say
		}
		if _, err = m.DB.Exec(ctx, `UPDATE advertising_rule_hits SET state='undone',message=$2 WHERE id=$1`, h.ID, clip(message, 500)); err != nil {
			return err
		}
		h.Action, h.State, h.Message, h.JobID = "start", "undone", message, j.ID
		if err = m.hit(ctx, h); err != nil {
			return err
		}
	}
	return nil
}
