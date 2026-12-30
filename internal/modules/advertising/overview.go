package advertising

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Overview is the workspace's first page.
type Overview struct {
	Manage bool  `json:"manage"`
	Setup  Setup `json:"setup"`
	Days   int   `json:"days"`
	// Since and Until are the period, both days included; every account
	// counts its days in its own time zone.
	Since string `json:"since"`
	Until string `json:"until"`
	Needs []Need `json:"needs"`
	// Spend is one entry per currency: amounts of different currencies are
	// never added together.
	Spend    []CurrencySpend `json:"spend"`
	Accounts []Account       `json:"accounts"`
}

// Setup is how far the workspace is set up, for people who manage it.
type Setup struct {
	PublicURL bool `json:"publicUrl"`
	App       bool `json:"app"`
	Connected bool `json:"connected"`
	Chosen    bool `json:"chosen"`
	Read      bool `json:"read"`
}

// Need is something a person has to do.
type Need struct {
	// Kind is signin, ending, account, unread or removed.
	Kind         string `json:"kind"`
	Level        string `json:"level"`
	Network      string `json:"network"`
	AccountID    string `json:"accountId"`
	ConnectionID string `json:"connectionId"`
	Title        string `json:"title"`
	Message      string `json:"message"`
}

// CurrencySpend is what was spent in one currency. Amounts are millionths.
type CurrencySpend struct {
	Currency string       `json:"currency"`
	Totals   []NetworkSum `json:"totals"`
	Days     []SpendDay   `json:"days"`
}

// NetworkSum is one network's numbers over the period.
type NetworkSum struct {
	Network     string  `json:"network"`
	Spend       int64   `json:"spend"`
	Before      int64   `json:"before"`
	Impressions int64   `json:"impressions"`
	Clicks      int64   `json:"clicks"`
	Results     float64 `json:"results"`
}

// SpendDay is a day's spend by network.
type SpendDay struct {
	Day    string `json:"day"`
	Meta   int64  `json:"meta"`
	Google int64  `json:"google"`
	TikTok int64  `json:"tiktok"`
}

// CampaignRow is a campaign with its numbers over the period.
type CampaignRow struct {
	AccountID    string `json:"accountId"`
	Account      string `json:"account"`
	Network      string `json:"network"`
	Currency     string `json:"currency"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	State        string `json:"state"`
	NetworkState string `json:"networkState"`
	Objective    string `json:"objective"`
	// Budget is in millionths; null when the campaign has none of its own.
	Budget      *int64  `json:"budget"`
	BudgetKind  string  `json:"budgetKind"`
	Spend       int64   `json:"spend"`
	Impressions int64   `json:"impressions"`
	Clicks      int64   `json:"clicks"`
	Results     float64 `json:"results"`
	// CostPerResult is null without results.
	CostPerResult *int64 `json:"costPerResult"`
}

// CampaignList is a page of campaigns.
type CampaignList struct {
	Since     string        `json:"since"`
	Until     string        `json:"until"`
	Total     int           `json:"total"`
	Campaigns []CampaignRow `json:"campaigns"`
}

// period reads days (7, 14, 30 or 90; 7 when left out).
func (m *Module) period(w http.ResponseWriter, r *http.Request) (days int, since, until time.Time, ok bool) {
	days = 7
	if s := r.URL.Query().Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || !slices.Contains([]int{7, 14, 30, 90}, n) {
			platform.Error(w, 400, "days is 7, 14, 30 or 90")
			return 0, since, until, false
		}
		days = n
	}
	until = m.now().UTC().Truncate(24 * time.Hour)
	return days, until.AddDate(0, 0, 1-days), until, true
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	days, since, until, ok := m.period(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := Overview{Manage: m.manages(r), Days: days, Since: since.Format(time.DateOnly), Until: until.Format(time.DateOnly), Needs: []Need{}, Spend: []CurrencySpend{}}
	fail := func() { platform.Error(w, 500, "Could not load Advertising") }
	var err error
	if out.Accounts, err = m.readable(r); err != nil {
		fail()
		return
	}
	connections, err := m.connections(ctx, `WHERE tenant_id=$1`, owner(ctx))
	if err != nil {
		fail()
		return
	}
	if out.Manage {
		apps, err := m.apps(ctx)
		if err != nil {
			fail()
			return
		}
		out.Setup = Setup{PublicURL: m.redirectURL(ctx) != "",
			App:       slices.ContainsFunc(apps, func(a NetworkApp) bool { return a.Configured }),
			Connected: slices.ContainsFunc(connections, func(c Connection) bool { return c.State != "disconnected" }),
			Chosen:    len(out.Accounts) > 0,
			Read:      slices.ContainsFunc(out.Accounts, func(a Account) bool { return a.ReadAt != nil })}
	}
	out.Needs = m.needs(connections, out.Accounts, out.Manage)
	if out.Spend, err = m.spend(ctx, out.Accounts, days, since, until); err != nil {
		fail()
		return
	}
	platform.JSON(w, 200, out)
}

// needs lists what a person has to do about what they can see.
func (m *Module) needs(connections []Connection, accounts []Account, manage bool) []Need {
	out := []Need{}
	quiet := map[string]bool{}
	for _, c := range connections {
		mine := slices.ContainsFunc(accounts, func(a Account) bool { return a.ConnectionID == c.ID })
		if !mine && !manage {
			continue
		}
		who := networkLabels[c.Network]
		if manage && c.Person != "" {
			who += " as " + c.Person
		}
		n := Need{Network: c.Network, ConnectionID: c.ID}
		switch {
		case c.State == "signin":
			quiet[c.ID] = true
			n.Kind, n.Level, n.Title, n.Message = "signin", "error", "Sign In to "+networkLabels[c.Network]+" Again", "Spend stopped updating for "+who+"."
			if !manage {
				n.Message += " Ask someone who manages Advertising."
			}
		case c.State == "disconnected":
			quiet[c.ID] = true
			continue
		case manage && c.ExpiresAt != nil && c.ExpiresAt.Before(m.now().Add(soon)):
			n.Kind, n.Level, n.Title, n.Message = "ending", "warning", networkLabels[c.Network]+" Sign-In Ends Soon", "Sign in again before "+c.ExpiresAt.UTC().Format("2 January")+" to keep "+who+" updating."
		case manage && c.Message != "":
			n.Kind, n.Level, n.Title, n.Message = "unread", "warning", "Could Not List "+networkLabels[c.Network]+" Accounts", c.Message
		default:
			continue
		}
		out = append(out, n)
	}
	for _, a := range accounts {
		n := Need{Network: a.Network, ConnectionID: a.ConnectionID, AccountID: a.ID}
		switch {
		case quiet[a.ConnectionID]:
			continue
		case a.Status != "active":
			n.Kind, n.Level, n.Title, n.Message = "account", "error", a.Name+" Cannot Run Ads", a.StatusNote
		case !a.Listed:
			n.Kind, n.Level, n.Title, n.Message = "removed", "warning", a.Name+" Is No Longer Shared", networkLabels[a.Network]+" does not offer this account to the sign-in any more."
		case a.Message != "":
			n.Kind, n.Level, n.Title, n.Message = "unread", "warning", "Could Not Read "+a.Name, a.Message
		default:
			continue
		}
		out = append(out, n)
	}
	slices.SortStableFunc(out, func(a, b Need) int { return strings.Compare(a.Level, b.Level) })
	return out
}

func idsOf(accounts []Account) []string {
	out := make([]string, len(accounts))
	for i, a := range accounts {
		out[i] = a.ID
	}
	return out
}

func (m *Module) spend(ctx context.Context, accounts []Account, days int, since, until time.Time) ([]CurrencySpend, error) {
	out := []CurrencySpend{}
	if len(accounts) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT a.currency,a.network,d.day,sum(d.spend)::bigint,sum(d.impressions)::bigint,sum(d.clicks)::bigint,sum(d.results)
 FROM advertising_days d JOIN advertising_accounts a ON a.id=d.account_id WHERE a.id::text=ANY($1) AND d.day BETWEEN $2::date AND $3::date
 GROUP BY 1,2,3 ORDER BY 1,3`, idsOf(accounts), since.AddDate(0, 0, -days).Format(time.DateOnly), until.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := map[string]int{}
	entry := func(currency string) *CurrencySpend {
		i, ok := at[currency]
		if !ok {
			i = len(out)
			at[currency] = i
			c := CurrencySpend{Currency: currency, Totals: []NetworkSum{}}
			for d := range days {
				c.Days = append(c.Days, SpendDay{Day: since.AddDate(0, 0, d).Format(time.DateOnly)})
			}
			out = append(out, c)
		}
		return &out[i]
	}
	// Every account's currency and network shows, also with nothing spent.
	for _, n := range networkOrder {
		for _, a := range accounts {
			if a.Network != n {
				continue
			}
			c := entry(a.Currency)
			if !slices.ContainsFunc(c.Totals, func(t NetworkSum) bool { return t.Network == n }) {
				c.Totals = append(c.Totals, NetworkSum{Network: n})
			}
		}
	}
	for rows.Next() {
		var currency, network string
		var day time.Time
		var s NetworkSum
		if err = rows.Scan(&currency, &network, &day, &s.Spend, &s.Impressions, &s.Clicks, &s.Results); err != nil {
			return nil, err
		}
		c := entry(currency)
		i := slices.IndexFunc(c.Totals, func(t NetworkSum) bool { return t.Network == network })
		if i < 0 {
			continue
		}
		t := &c.Totals[i]
		if day.Before(since) {
			t.Before += s.Spend
			continue
		}
		t.Spend, t.Impressions, t.Clicks, t.Results = t.Spend+s.Spend, t.Impressions+s.Impressions, t.Clicks+s.Clicks, t.Results+s.Results
		x := &c.Days[int(day.Sub(since).Hours()/24)]
		switch network {
		case Meta:
			x.Meta = s.Spend
		case Google:
			x.Google = s.Spend
		case TikTok:
			x.TikTok = s.Spend
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// The currency with the most accounts first.
	n := map[string]int{}
	for _, a := range accounts {
		n[a.Currency]++
	}
	slices.SortStableFunc(out, func(a, b CurrencySpend) int {
		if d := n[b.Currency] - n[a.Currency]; d != 0 {
			return d
		}
		return strings.Compare(a.Currency, b.Currency)
	})
	return out, nil
}

var campaignStates = []string{"running", "paused", "review", "attention", "ended", "removed"}

// listCampaigns lists the campaigns of the accounts the person may see: by
// default those that run, or spent something in the period.
func (m *Module) listCampaigns(w http.ResponseWriter, r *http.Request) {
	_, since, until, ok := m.period(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	account, network, state, term := q.Get("account"), q.Get("network"), q.Get("state"), strings.TrimSpace(q.Get("q"))
	limit, offset := 50, 0
	bad := ""
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 200 {
			bad = "limit is 1 to 200"
		}
		limit = n
	}
	if s := q.Get("offset"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > 1_000_000 {
			bad = "offset is a number from 0"
		}
		offset = n
	}
	switch {
	case network != "" && !slices.Contains(networkOrder, network):
		bad = "network is meta, google or tiktok"
	case state != "" && state != "all" && !slices.Contains(campaignStates, state):
		bad = "state is all, " + strings.Join(campaignStates, ", ")
	case len(term) > 200:
		bad = "Search for at most 200 characters"
	}
	if bad != "" {
		platform.Error(w, 400, bad)
		return
	}
	accounts, err := m.readable(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the campaigns")
		return
	}
	ids := []string{}
	for _, a := range accounts {
		if account == "" || a.ID == account {
			ids = append(ids, a.ID)
		}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT a.id::text,a.name,a.network,a.currency,c.external_id,c.name,c.state,c.network_state,c.objective,c.budget,c.budget_kind,
 COALESCE(d.spend,0),COALESCE(d.impressions,0),COALESCE(d.clicks,0),COALESCE(d.results,0),count(*) OVER()
 FROM advertising_campaigns c JOIN advertising_accounts a ON a.id=c.account_id
 LEFT JOIN (SELECT account_id,campaign,sum(spend)::bigint spend,sum(impressions)::bigint impressions,sum(clicks)::bigint clicks,sum(results) results FROM advertising_days
  WHERE account_id::text=ANY($1) AND day BETWEEN $2::date AND $3::date GROUP BY 1,2) d ON d.account_id=c.account_id AND d.campaign=c.external_id
 WHERE a.id::text=ANY($1) AND ($4='' OR a.network=$4) AND ($5='all' OR c.state=$5 OR ($5='' AND (c.state IN ('running','attention','review') OR COALESCE(d.spend,0)>0)))
 AND ($6='' OR strpos(lower(c.name),lower($6))>0 OR c.external_id=$6)
 ORDER BY COALESCE(d.spend,0) DESC,lower(c.name),c.external_id LIMIT $7 OFFSET $8`,
		ids, since.Format(time.DateOnly), until.Format(time.DateOnly), network, state, term, limit, offset)
	out := CampaignList{Since: since.Format(time.DateOnly), Until: until.Format(time.DateOnly), Campaigns: []CampaignRow{}}
	if err == nil {
		var list []CampaignRow
		list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (CampaignRow, error) {
			var c CampaignRow
			err := row.Scan(&c.AccountID, &c.Account, &c.Network, &c.Currency, &c.ID, &c.Name, &c.State, &c.NetworkState, &c.Objective, &c.Budget, &c.BudgetKind,
				&c.Spend, &c.Impressions, &c.Clicks, &c.Results, &out.Total)
			if c.Results > 0 {
				v := int64(float64(c.Spend) / c.Results)
				c.CostPerResult = &v
			}
			return c, err
		})
		out.Campaigns = append(out.Campaigns, list...)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the campaigns")
		return
	}
	platform.JSON(w, 200, out)
}
