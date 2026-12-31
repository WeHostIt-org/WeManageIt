package advertising

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The client view: someone who runs ads for others shows each client, a
// tenant, the accounts that are theirs. The tenant never reads the
// workspace's own tables: what it may see is written into rows of its own,
// after each reading, and is gone when the account is taken back.

// ClientReport is one ad account as its client sees it.
type ClientReport struct {
	ID       string    `json:"id"`
	Account  string    `json:"account"`
	Network  string    `json:"network"`
	Currency string    `json:"currency"`
	ReadAt   time.Time `json:"readAt"`
	// Periods are the last 7, 28 and 90 days.
	Periods []ClientPeriod `json:"periods"`
}

// ClientPeriod is what ran in some days, each with what it cost.
type ClientPeriod struct {
	Days      int          `json:"days"`
	Since     string       `json:"since"`
	Until     string       `json:"until"`
	Total     ClientSum    `json:"total"`
	Before    ClientSum    `json:"before"`
	Series    []ClientDay  `json:"series"`
	Campaigns []ClientLine `json:"campaigns"`
	Ads       []ClientLine `json:"ads"`
}

// ClientSum adds up a period.
type ClientSum struct {
	Spend         int64   `json:"spend"`
	Impressions   int64   `json:"impressions"`
	Clicks        int64   `json:"clicks"`
	Results       float64 `json:"results"`
	CostPerResult *int64  `json:"costPerResult"`
}

func (s *ClientSum) work() {
	if s.Results > 0 {
		v := int64(float64(s.Spend) / s.Results)
		s.CostPerResult = &v
	}
}

// ClientDay is one day.
type ClientDay struct {
	Day     string  `json:"day"`
	Spend   int64   `json:"spend"`
	Results float64 `json:"results"`
}

// ClientLine is a campaign or ad.
type ClientLine struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Headline string `json:"headline,omitempty"`
	Body     string `json:"body,omitempty"`
	// Picture is the ID of its preview.
	Picture string `json:"picture,omitempty"`
	ClientSum
}

var clientPeriods = []int{7, 28, 90}

const (
	clientLines   = 100
	clientAds     = 30
	clientPicture = 512 << 10
)

// Client is a tenant that may be given ad accounts.
type Client struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (m *Module) listClients(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	if m.Clients == nil {
		return []Client{}, nil
	}
	list, err := m.Clients(r.Context())
	if list == nil {
		list = []Client{}
	}
	return list, err
}

// ClientInput gives an ad account to a client, or takes it back.
type ClientInput struct {
	// TenantID is the client's; 0 takes the account back.
	TenantID int64 `json:"tenantId"`
}

func (m *Module) saveClient(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	in, ok := input[ClientInput](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	a, err := m.account(r, r.PathValue("id"), "admin")
	if err != nil {
		return nil, err
	}
	name := ""
	if in.TenantID != 0 {
		if m.ClientOf == nil {
			return nil, bad("There are no tenants here")
		}
		if name, ok = m.ClientName(ctx, in.TenantID); !ok {
			return nil, &refusal{404, "Tenant not found"}
		}
	}
	was := a.ClientID
	if was != 0 && was != in.TenantID {
		if err = m.forgetClient(ctx, a.ID, was); err != nil {
			return nil, err
		}
	}
	if _, err = m.DB.Exec(ctx, `UPDATE advertising_accounts SET client_id=NULLIF($2,0),client=$3 WHERE id=$1`, a.ID, in.TenantID, name); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.account.client", a.ID, map[string]any{"tenant": was}, map[string]any{"tenant": in.TenantID})
	if in.TenantID != 0 {
		a.ClientID = in.TenantID
		if err = m.writeClient(ctx, a); err != nil {
			return nil, err
		}
	}
	return m.account(r, a.ID, "admin")
}

// forgetClient removes what a client could see of an account.
func (m *Module) forgetClient(ctx context.Context, account string, client int64) error {
	ctx = tenant.With(ctx, tenant.ID(client))
	for _, t := range []string{"advertising_client_pictures", "advertising_client_reports"} {
		if _, err := m.DB.Exec(ctx, `DELETE FROM `+t+` WHERE account_id=$1 AND tenant_id=$2`, account, client); err != nil {
			return err
		}
	}
	return nil
}

// writeClient writes what the client of an account may see.
func (m *Module) writeClient(ctx context.Context, a Account) error {
	report := ClientReport{ID: a.ID, Account: a.Name, Network: a.Network, Currency: a.Currency, ReadAt: m.now(), Periods: []ClientPeriod{}}
	if a.ReadAt != nil {
		report.ReadAt = *a.ReadAt
	}
	today := m.now().UTC().Truncate(24 * time.Hour)
	pictures := map[string]string{}
	for _, days := range clientPeriods {
		p := ClientPeriod{Days: days, Since: day(today.AddDate(0, 0, 1-days)), Until: day(today), Series: []ClientDay{}}
		rows, err := m.DB.Query(ctx, `SELECT g.day::date::text,COALESCE(sum(d.spend),0)::bigint,COALESCE(sum(d.impressions),0)::bigint,COALESCE(sum(d.clicks),0)::bigint,COALESCE(sum(d.results),0)::float8
 FROM generate_series($2::date-$3::int+1,$2::date,'1 day') g(day) LEFT JOIN advertising_days d ON d.day=g.day::date AND d.account_id=$1 GROUP BY 1 ORDER BY 1`, a.ID, day(today), days*2)
		if err != nil {
			return err
		}
		var at string
		var x ClientSum
		if _, err = pgx.ForEachRow(rows, []any{&at, &x.Spend, &x.Impressions, &x.Clicks, &x.Results}, func() error {
			to := &p.Before
			if at >= p.Since {
				to = &p.Total
				p.Series = append(p.Series, ClientDay{at, x.Spend, x.Results})
			}
			to.Spend, to.Impressions, to.Clicks, to.Results = to.Spend+x.Spend, to.Impressions+x.Impressions, to.Clicks+x.Clicks, to.Results+x.Results
			return nil
		}); err != nil {
			return err
		}
		p.Total.work()
		p.Before.work()
		lines := func(sql string, most int, ads bool) ([]ClientLine, error) {
			rows, err := m.DB.Query(ctx, sql, a.ID, p.Since, p.Until, most)
			return collect(rows, err, func(r pgx.CollectableRow, l *ClientLine) error {
				var asset string
				if err := r.Scan(&l.Name, &l.State, &l.Headline, &l.Body, &asset, &l.Spend, &l.Impressions, &l.Clicks, &l.Results); err != nil {
					return err
				}
				if l.work(); asset != "" && ads {
					if pictures[asset] == "" {
						pictures[asset] = platform.ID()
					}
					l.Picture = pictures[asset]
				}
				return nil
			})
		}
		const sums = `COALESCE(sum(d.spend),0)::bigint,COALESCE(sum(d.impressions),0)::bigint,COALESCE(sum(d.clicks),0)::bigint,COALESCE(sum(d.results),0)::float8`
		if p.Campaigns, err = lines(`SELECT c.name,c.state,'','','',`+sums+` FROM advertising_campaigns c LEFT JOIN advertising_days d ON d.account_id=c.account_id AND d.campaign=c.external_id AND d.day BETWEEN $2::date AND $3::date
 WHERE c.account_id=$1 GROUP BY c.external_id,c.name,c.state HAVING c.state='running' OR sum(d.spend)>0 ORDER BY COALESCE(sum(d.spend),0) DESC,c.name LIMIT $4`, clientLines, false); err != nil {
			return err
		}
		if p.Ads, err = lines(`SELECT x.name,x.state,x.headline,x.body,x.asset_id,`+sums+` FROM advertising_ads x JOIN advertising_ad_days d ON d.account_id=x.account_id AND d.ad=x.external_id AND d.day BETWEEN $2::date AND $3::date
 WHERE x.account_id=$1 GROUP BY x.external_id,x.name,x.state,x.headline,x.body,x.asset_id HAVING sum(d.spend)>0 ORDER BY sum(d.spend) DESC,x.name LIMIT $4`, clientAds, true); err != nil {
			return err
		}
		report.Periods = append(report.Periods, p)
	}
	type picture struct {
		id, mime string
		data     []byte
	}
	list := []picture{}
	for asset, id := range pictures {
		x, err := m.asset(ctx, asset)
		if err != nil {
			if missing(err) || errors.Is(err, errMissing) {
				continue
			}
			return err
		}
		if b, mime, err := m.bytesOf(ctx, firstOf(x.small, x.file), clientPicture); err == nil && kindOf(mime) == "image" {
			list = append(list, picture{id, mime, b})
		}
	}
	slices.SortFunc(list, func(a, b picture) int { return len(a.data) - len(b.data) })
	kept := map[string]bool{}
	for _, p := range list {
		kept[p.id] = true
	}
	for i := range report.Periods {
		for j := range report.Periods[i].Ads {
			if l := &report.Periods[i].Ads[j]; !kept[l.Picture] {
				l.Picture = ""
			}
		}
	}
	// From here on everything belongs to the client.
	ctx = tenant.With(ctx, tenant.ID(a.ClientID))
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM advertising_client_pictures WHERE account_id=$1 AND tenant_id=$2`, a.ID, a.ClientID); err != nil {
		return err
	}
	for _, p := range list {
		if _, err = tx.Exec(ctx, `INSERT INTO advertising_client_pictures(id,account_id,mime,data,tenant_id) VALUES($1,$2,$3,$4,$5)`, p.id, a.ID, p.mime, p.data, a.ClientID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO advertising_client_reports(account_id,data,at,tenant_id) VALUES($1,$2,$3,$4) ON CONFLICT(account_id) DO UPDATE SET data=$2,at=$3,tenant_id=$4`, a.ID, asJSON(report), m.now(), a.ClientID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// writeClients writes again what changed since it was last read.
func (m *Module) writeClients(ctx context.Context) error {
	list, err := m.accountsWhere(ctx, `WHERE a.used AND a.tenant_id=$1 AND a.client_id IS NOT NULL AND a.read_at IS NOT NULL AND NOT EXISTS(SELECT 1 FROM advertising_client_reports c WHERE c.account_id=a.id AND c.at>=a.read_at)`, owner(ctx))
	if err != nil {
		return err
	}
	for _, a := range list {
		if _, ok := m.ClientName(ctx, a.ClientID); !ok {
			continue
		}
		if err = m.writeClient(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// ClientName is a tenant's name, for giving it an account.
func (m *Module) ClientName(ctx context.Context, id int64) (string, bool) {
	if m.ClientOf == nil || id == int64(tenant.Platform) {
		return "", false
	}
	return m.ClientOf(ctx, id)
}

// readClient answers a tenant's member with the accounts that are theirs.
func (m *Module) readClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT data FROM advertising_client_reports WHERE tenant_id=$1 ORDER BY data->>'account',account_id`, owner(ctx))
	list, err := collect(rows, err, func(r pgx.CollectableRow, x *json.RawMessage) error { return r.Scan(x) })
	if err != nil {
		platform.Error(w, 500, "Could not load your ads")
		return
	}
	platform.JSON(w, 200, map[string]any{"accounts": list})
}

func (m *Module) clientPicture(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	var mime string
	var data []byte
	if !uuidText.MatchString(id) || m.DB.QueryRow(ctx, `SELECT mime,data FROM advertising_client_pictures WHERE id=$1 AND tenant_id=$2`, id, owner(ctx)).Scan(&mime, &data) != nil {
		platform.Error(w, 404, "Picture not found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}
