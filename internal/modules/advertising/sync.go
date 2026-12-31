package advertising

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const (
	// firstDays is how far back the first reading goes, and the reading
	// once a day after it: networks count a result on the day of its
	// click, so past days still change.
	firstDays = 90
	// windowDays is the most days asked for at once: TikTok allows no more
	// by day, and Meta refuses reports that are too large.
	windowDays = 30
	// keepDays is how long numbers are kept.
	keepDays = 800
	// perRound is the most accounts of a network read in one round.
	perRound = 25
	// again is how soon someone may ask for an account to be read again.
	again = time.Minute
)

type due struct {
	id, connection, network string
	tenant                  int64
	found                   foundAccount
	failures                int
	fullAt                  *time.Time
}

// step reads the accounts that are due. It works for every tenant, as the
// platform; each network's accounts are read one after another, and a
// network that is slow or down does not hold up the others.
func (m *Module) step(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(ctx), 20*time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, len(networkOrder)+1)
	for i, n := range networkOrder {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = m.readDue(ctx, n)
		}()
	}
	wg.Wait()
	old := day(m.now().AddDate(0, 0, -keepDays))
	for _, q := range []string{`DELETE FROM advertising_days WHERE day<$1::date`, `DELETE FROM advertising_ad_days WHERE day<$1::date`, `DELETE FROM advertising_marks WHERE at<$1::date`, `DELETE FROM advertising_use WHERE day<$1::date`, `DELETE FROM advertising_results WHERE at<$1::date`} {
		if _, err := m.DB.Exec(ctx, q, old); err != nil {
			errs[len(networkOrder)] = err
		}
	}
	errs = append(errs, m.watch(ctx))
	return errors.Join(errs...)
}

func (m *Module) readDue(ctx context.Context, name string) error {
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.connection_id::text,a.network,a.tenant_id,a.external_id,a.manager_id,a.currency,a.zone,a.failures,a.full_at
 FROM advertising_accounts a JOIN advertising_connections c ON c.id=a.connection_id
 WHERE a.network=$1 AND a.used AND c.state='connected' AND a.next_at<=$2 ORDER BY a.next_at LIMIT $3`, name, m.now(), perRound)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
		var d due
		return d, row.Scan(&d.id, &d.connection, &d.network, &d.tenant, &d.found.id, &d.found.manager, &d.found.currency, &d.found.zone, &d.failures, &d.fullAt)
	})
	if err != nil {
		return err
	}
	held := map[string]time.Duration{}
	for _, d := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dctx := tenant.With(ctx, tenant.ID(d.tenant))
		if wait, ok := held[d.connection]; ok {
			// The network asked this sign-in to wait.
			if _, err = m.DB.Exec(dctx, `UPDATE advertising_accounts SET next_at=$2 WHERE id=$1`, d.id, m.now().Add(wait)); err != nil {
				return err
			}
			continue
		}
		rerr := m.read(dctx, d)
		if rerr == nil {
			continue
		}
		var e *networkError
		if errors.As(rerr, &e) && e.wait > 0 {
			held[d.connection] = e.wait
		}
		if err = m.failed(dctx, d, rerr); err != nil {
			return err
		}
	}
	return nil
}

// failed notes why an account could not be read and when to try again: when
// the network says, else after longer and longer, up to six hours.
func (m *Module) failed(ctx context.Context, d due, cause error) error {
	cause = m.spent(ctx, d.connection, cause)
	wait := min(5*time.Minute<<min(d.failures, 10), 6*time.Hour)
	message := cause.Error()
	var e *networkError
	if errors.As(cause, &e) && e.wait > 0 {
		wait = e.wait
	}
	if errors.Is(cause, errSignIn) {
		message = "Sign in again"
	}
	slog.WarnContext(ctx, "Advertising: could not read an ad account", "network", d.network, "account", d.id, "error", cause)
	_, err := m.DB.Exec(ctx, `UPDATE advertising_accounts SET failures=failures+1,message=$2,tried_at=$3,next_at=$4 WHERE id=$1`, d.id, clip(message, 300), m.now(), m.now().Add(wait))
	return err
}

// read reads one account's campaigns and the days that may have changed.
func (m *Module) read(ctx context.Context, d due) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	s, err := m.open(ctx, d.connection)
	if err != nil {
		return err
	}
	campaigns, err := s.n.campaigns(ctx, s.app, s.token, d.found)
	if err != nil {
		return err
	}
	cfg, err := m.settings(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	loc, err := time.LoadLocation(d.found.zone)
	if err != nil {
		loc = time.UTC
	}
	// Days are the account's own.
	y, mo, day := now.In(loc).Date()
	until := time.Date(y, mo, day, 0, 0, 0, 0, time.UTC)
	back, full := cfg.Import.Days, false
	switch {
	case d.fullAt == nil:
		back, full = firstDays, true
	case now.Sub(*d.fullAt) >= 24*time.Hour:
		back, full = cfg.Import.FullDays, true
	}
	since := until.AddDate(0, 0, 1-back)
	days := []foundDay{}
	for from := since; !from.After(until); from = from.AddDate(0, 0, windowDays) {
		to := from.AddDate(0, 0, windowDays-1)
		if to.After(until) {
			to = until
		}
		part, err := s.n.days(ctx, s.app, s.token, d.found, from, to)
		if err != nil {
			return err
		}
		days = append(days, part...)
	}
	// The ads come first: only a whole reading moves the account's clock.
	if err = m.readAds(ctx, s, d, since, until, now); err != nil {
		return err
	}
	return m.keepReading(ctx, d, campaigns, days, since, until, now, full, time.Duration(cfg.Import.Minutes)*time.Minute)
}

type dayKey struct{ campaign, day string }

// keepReading replaces what is known of the days that were read, all of it
// or none.
func (m *Module) keepReading(ctx context.Context, d due, campaigns []foundCampaign, days []foundDay, since, until, now time.Time, full bool, every time.Duration) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The connection may have been removed, or the account put aside,
	// while the network answered.
	var used bool
	if err = tx.QueryRow(ctx, `SELECT used FROM advertising_accounts WHERE id=$1 FOR UPDATE`, d.id).Scan(&used); missing(err) || err == nil && !used {
		return nil
	} else if err != nil {
		return err
	}
	batch := &pgx.Batch{}
	const put = `INSERT INTO advertising_campaigns(account_id,external_id,name,state,network_state,objective,budget,budget_kind,seen_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) `
	known := map[string]bool{}
	for _, c := range campaigns {
		if c.id == "" || known[c.id] {
			continue
		}
		known[c.id] = true
		batch.Queue(put+`ON CONFLICT(account_id,external_id) DO UPDATE SET name=$3,state=$4,network_state=$5,objective=$6,budget=$7,budget_kind=$8,seen_at=$9`,
			d.id, clip(c.id, 60), firstOf(clip(c.name, 300), c.id), c.state, clip(c.networkState, 80), clip(c.objective, 80), c.budget, c.budgetKind, now, d.tenant)
	}
	// One the network stopped listing was removed there. Its past stays.
	batch.Queue(`UPDATE advertising_campaigns SET state='removed',network_state='' WHERE account_id=$1 AND seen_at<$2 AND state<>'removed'`, d.id, now)
	batch.Queue(`DELETE FROM advertising_days WHERE account_id=$1 AND day BETWEEN $2::date AND $3::date`, d.id, since.Format(time.DateOnly), until.Format(time.DateOnly))
	sum := map[dayKey]*foundDay{}
	order := []dayKey{}
	for _, x := range days {
		at, err := time.Parse(time.DateOnly, x.day)
		if err != nil || at.Before(since) || at.After(until) || x.campaign == "" {
			return errors.New(networkLabels[d.network] + " sent numbers for a day nobody asked about")
		}
		k := dayKey{x.campaign, x.day}
		if s := sum[k]; s != nil {
			s.spend, s.impressions, s.clicks, s.results = s.spend+x.spend, s.impressions+x.impressions, s.clicks+x.clicks, s.results+x.results
			continue
		}
		sum[k] = &x
		order = append(order, k)
		if !known[x.campaign] {
			known[x.campaign] = true
			batch.Queue(put+`ON CONFLICT(account_id,external_id) DO NOTHING`, d.id, clip(x.campaign, 60), firstOf(clip(x.name, 300), x.campaign), "removed", "", "", nil, "", now, d.tenant)
		}
	}
	for _, k := range order {
		x := sum[k]
		batch.Queue(`INSERT INTO advertising_days(account_id,campaign,day,spend,impressions,clicks,results,tenant_id) VALUES($1,$2,$3::date,$4,$5,$6,$7,$8)`,
			d.id, clip(x.campaign, 60), x.day, x.spend, x.impressions, x.clicks, x.results, d.tenant)
	}
	batch.Queue(`UPDATE advertising_accounts SET read_at=$2,tried_at=$2,next_at=$3,full_at=CASE WHEN $4 THEN $2 ELSE full_at END,failures=0,message='' WHERE id=$1`, d.id, now, now.Add(every), full)
	if err = tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// syncAccount asks for an account to be read now.
func (m *Module) syncAccount(w http.ResponseWriter, r *http.Request) {
	// full reads its whole history again, as on the first day.
	level, full := "viewer", r.URL.Query().Get("full") == "1"
	if full {
		level = "admin"
	}
	id, ok := m.atLeast(w, r, level)
	if !ok {
		return
	}
	now := m.now()
	tag, err := m.DB.Exec(r.Context(), `UPDATE advertising_accounts a SET next_at=$2,full_at=CASE WHEN $4 THEN NULL ELSE a.full_at END FROM advertising_connections c WHERE a.id=$1 AND c.id=a.connection_id AND a.used
 AND c.state='connected' AND (a.tried_at IS NULL OR a.tried_at<$3)`, id, now, now.Add(-again), full)
	if err != nil {
		platform.Error(w, 500, "Could not ask for the account to be read")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This account was read less than a minute ago, is not used, or needs someone to sign in again")
		return
	}
	m.audited(r, "advertising.account.sync", id, nil, map[string]any{"full": full})
	m.hurry()
	platform.JSON(w, 202, map[string]bool{"ok": true})
}
