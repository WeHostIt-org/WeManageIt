package advertising

import (
	"context"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// LimitUse is a monthly limit and how much of it is used.
type LimitUse struct {
	Limit
	Name  string `json:"name"`
	Spent int64  `json:"spent"`
	// Course is what the month ends at if it goes on like the last days.
	Course int64 `json:"course"`
	// Promised is what the month ends at if everything that runs spends its
	// whole budget. What is started or raised has to fit under the limit
	// with it.
	Promised int64 `json:"promised"`
	// PassesOn is the day the limit is reached on that course, or empty.
	PassesOn string `json:"passesOn"`
}

// covers says whether a limit counts an account's spending.
func (l Limit) covers(a Account) bool {
	return l.Currency == a.Currency && (l.Network == "" || l.Network == a.Network) && (l.AccountID == "" || l.AccountID == a.ID)
}

func (l Limit) name(accounts []Account) string {
	if l.AccountID != "" {
		for _, a := range accounts {
			if a.ID == l.AccountID {
				return a.Name
			}
		}
		return "An account that was removed"
	}
	if l.Network != "" {
		return networkLabels[l.Network]
	}
	return "All Networks"
}

func monthOf(now time.Time) (first time.Time, days int) {
	first = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return first, first.AddDate(0, 1, -1).Day()
}

// scaled is v*n/d without passing int64 on the way.
func scaled(v, n, d int64) int64 {
	if d == 0 {
		return 0
	}
	x := new(big.Int).Mul(big.NewInt(v), big.NewInt(n))
	x.Quo(x, big.NewInt(d))
	if !x.IsInt64() {
		return 1<<63 - 1
	}
	return x.Int64()
}

// used reads how much of every limit is used. Every account in use counts,
// also those the reader may not see.
func (m *Module) used(ctx context.Context, limits []Limit) ([]LimitUse, []Account, error) {
	accounts, err := m.accountsWhere(ctx, `WHERE a.used AND a.tenant_id=$1`, owner(ctx))
	if err != nil {
		return nil, nil, err
	}
	first, days := monthOf(m.now().UTC())
	today := m.now().UTC().Day()
	left := int64(days - today + 1)
	type sum struct{ spent, recent, daily, total int64 }
	sums := map[string]*sum{}
	for _, a := range accounts {
		sums[a.ID] = &sum{}
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,
 COALESCE((SELECT sum(spend) FROM advertising_days d WHERE d.account_id=a.id AND d.day>=$2::date),0)::bigint,
 COALESCE((SELECT sum(spend) FROM advertising_days d WHERE d.account_id=a.id AND d.day>=$3::date AND d.day<$4::date),0)::bigint,
 COALESCE((SELECT sum(budget) FROM advertising_campaigns c WHERE c.account_id=a.id AND c.state IN ('running','review','attention') AND c.budget_kind='daily'),0)::bigint
 +COALESCE((SELECT sum(s.budget) FROM advertising_sets s JOIN advertising_campaigns c ON c.account_id=s.account_id AND c.external_id=s.campaign
   WHERE s.account_id=a.id AND s.state IN ('running','review','attention') AND c.state IN ('running','review','attention') AND c.budget IS NULL AND s.budget_kind='daily'),0)::bigint,
 COALESCE((SELECT sum(greatest(c.budget-COALESCE((SELECT sum(spend) FROM advertising_days d WHERE d.account_id=a.id AND d.campaign=c.external_id),0),0)) FROM advertising_campaigns c
   WHERE c.account_id=a.id AND c.state IN ('running','review','attention') AND c.budget_kind='total'),0)::bigint
 FROM advertising_accounts a WHERE a.used AND a.tenant_id=$1`, owner(ctx), day(first), day(m.now().UTC().AddDate(0, 0, -7)), day(m.now().UTC()))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var s sum
		if err = rows.Scan(&id, &s.spent, &s.recent, &s.daily, &s.total); err != nil {
			return nil, nil, err
		}
		if sums[id] != nil {
			*sums[id] = s
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	out := []LimitUse{}
	for _, l := range limits {
		u := LimitUse{Limit: l, Name: l.name(accounts)}
		var recent int64
		for _, a := range accounts {
			if l.covers(a) {
				s := sums[a.ID]
				u.Spent += s.spent
				recent += s.recent
				u.Promised += s.daily*left + s.total
			}
		}
		u.Promised += u.Spent
		u.Course = u.Spent + scaled(recent, left-1, 7)
		if rate := recent / 7; u.Spent >= l.Amount {
			u.PassesOn = day(m.now().UTC())
		} else if rate > 0 && u.Course > l.Amount {
			u.PassesOn = day(m.now().UTC().AddDate(0, 0, int((l.Amount-u.Spent)/rate)+1))
		}
		out = append(out, u)
	}
	return out, accounts, nil
}

// room refuses spending more a day than the limits allow. from is when it
// starts. Without a limit nothing can be published at all.
func (m *Module) headroom(ctx context.Context, a Account, more int64, from time.Time) ([]LimitUse, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	mine := []Limit{}
	for _, l := range s.Limits {
		if l.covers(a) {
			mine = append(mine, l)
		}
	}
	if len(mine) == 0 {
		return nil, conflict("Set a monthly spending limit for %s in %s first, under Rules and Budgets", a.Name, firstOf(a.Currency, "its currency"))
	}
	uses, _, err := m.used(ctx, mine)
	if err != nil {
		return nil, err
	}
	now := m.now().UTC()
	if from.Before(now) {
		from = now
	}
	_, days := monthOf(from)
	first, _ := monthOf(from)
	this, _ := monthOf(now)
	left := int64(days - from.Day() + 1)
	for _, u := range uses {
		had := u.Promised
		if first.After(this) {
			// Next month starts from nothing, with what runs now.
			_, thisDays := monthOf(now)
			had = scaled(u.Promised-u.Spent, int64(days), int64(thisDays-now.Day()+1))
		}
		if end := had + more*left; more > 0 && end > u.Amount {
			return uses, conflict("%s would pass its monthly limit: up to %s of %s. Lower the budget, pause something, or change the limit",
				u.Name, inMoney(end, u.Currency), inMoney(u.Amount, u.Currency))
		}
	}
	return uses, nil
}

// wholeUnits are the currencies without cents.
var wholeUnits = map[string]bool{"BIF": true, "CLP": true, "DJF": true, "GNF": true, "HUF": true, "IDR": true, "ISK": true, "JPY": true, "KMF": true, "KRW": true, "MGA": true,
	"PYG": true, "RWF": true, "TWD": true, "UGX": true, "VND": true, "VUV": true, "XAF": true, "XOF": true, "XPF": true}

// inMoney writes millionths of a currency for people.
func inMoney(v int64, currency string) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	places := int64(2)
	if wholeUnits[currency] {
		places = 0
	}
	cents := v / 10_000
	if places == 0 {
		cents = v / 1_000_000 * 100
	}
	whole := []byte(strings.TrimSpace(big.NewInt(cents / 100).String()))
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = slices.Insert(whole, i, ',')
	}
	s := sign + string(whole)
	if places > 0 {
		c := cents % 100
		s += "." + string([]byte{byte('0' + c/10), byte('0' + c%10)})
	}
	return strings.TrimSpace(s + " " + currency)
}

// LimitList is every limit, how much is used, and what stops publishing.
type LimitList struct {
	Month  string     `json:"month"`
	Limits []LimitUse `json:"limits"`
	Brakes Brakes     `json:"brakes"`
	Manage bool       `json:"manage"`
}

// readLimits shows the limits that touch an account the reader may see.
func (m *Module) readLimits(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.limitsFor(ctx, r)
	if err != nil {
		return nil, err
	}
	b, err := m.brakes(ctx, m.DB)
	return LimitList{Month: m.now().UTC().Format("2006-01"), Limits: list, Brakes: b, Manage: m.manages(r)}, err
}

func (m *Module) limitsFor(ctx context.Context, r *http.Request) ([]LimitUse, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	uses, _, err := m.used(ctx, s.Limits)
	if err != nil {
		return nil, err
	}
	if m.manages(r) {
		return uses, nil
	}
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	// Only what covers nothing else: a shared limit would tell what
	// accounts they cannot see spend.
	accounts, err := m.accountsWhere(ctx, `WHERE a.used AND a.tenant_id=$1`, owner(ctx))
	if err != nil {
		return nil, err
	}
	out := []LimitUse{}
	for _, u := range uses {
		all, some := true, false
		for _, a := range accounts {
			if u.covers(a) {
				some = true
				all = all && slices.ContainsFunc(mine, func(x Account) bool { return x.ID == a.ID })
			}
		}
		if some && all {
			out = append(out, u)
		}
	}
	return out, nil
}

// watchLimits warns at 80 and 95 percent and when a limit is reached, and
// pauses what runs then if the settings say so.
func (m *Module) watchLimits(ctx context.Context) error {
	s, err := m.settings(ctx)
	if err != nil || len(s.Limits) == 0 {
		return err
	}
	uses, accounts, err := m.used(ctx, s.Limits)
	if err != nil {
		return err
	}
	month := m.now().UTC().Format("2006-01")
	for _, u := range uses {
		at := int64(0)
		for _, p := range []int64{80, 95, 100} {
			if scaled(u.Spent, 100, u.Amount) >= p {
				at = p
			}
		}
		if at == 0 {
			continue
		}
		key := "advertising-limit-" + firstOf(u.AccountID, u.Network, "all") + "-" + u.Currency + "-" + month
		new, err := m.once(ctx, key+"-"+big.NewInt(at).String())
		if err != nil {
			return err
		}
		if new {
			level, title := "warning", u.Name+": "+big.NewInt(at).String()+"% of the Monthly Limit Is Spent"
			if at == 100 {
				level, title = "critical", u.Name+" Reached Its Monthly Limit"
			}
			m.tell(ctx, key, level, title, inMoney(u.Spent, u.Currency)+" of "+inMoney(u.Amount, u.Currency)+" was spent this month.", nil)
		}
		if at == 100 && s.StopAtLimit {
			for _, a := range accounts {
				if u.covers(a) {
					if _, err = m.pauseAll(ctx, m.DB, a.ID, "The monthly limit is reached", "Monthly Limit", ""); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// once is true the first time a key is seen.
func (m *Module) once(ctx context.Context, key string) (bool, error) {
	tag, err := m.DB.Exec(ctx, `INSERT INTO advertising_marks(id,name,at,tenant_id) VALUES($1,$2,$3,$4) ON CONFLICT(tenant_id,name) DO NOTHING`, platform.ID(), key, m.now(), owner(ctx))
	return err == nil && tag.RowsAffected() == 1, err
}

func collect[T any](rows pgx.Rows, err error, scan func(pgx.CollectableRow, *T) error) ([]T, error) {
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) {
		var v T
		return v, scan(row, &v)
	})
	if out == nil {
		out = []T{}
	}
	return out, err
}
