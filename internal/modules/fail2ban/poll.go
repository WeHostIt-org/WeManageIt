package fail2ban

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
)

// target is a Server Fail2ban is read on.
type target struct {
	ID, Name, Agent string
}

// eligible are the agent-managed Servers with host management on.
const eligible = `SELECT e.id::text,e.name,substr(e.endpoint,9) FROM environments e
 JOIN host_management h ON h.environment_id=e.id AND h.enabled
 WHERE e.endpoint LIKE 'agent://%'`

// Run asks due Servers every minute and prunes history daily, until ctx
// ends. Only the leading Core runs it.
func (m *Module) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var pruned time.Time
	for {
		m.interrupted(ctx)
		m.pollDue(ctx)
		if m.now().Sub(pruned) > 24*time.Hour {
			if err := m.prune(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Fail2ban: pruning history failed", "error", err)
			}
			pruned = m.now()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// interrupted fails requests whose Core stopped before they finished, and
// queued ones that never started.
func (m *Module) interrupted(ctx context.Context) {
	tag, err := m.DB.Exec(ctx, `UPDATE fail2ban_requests SET state='failed',finished_at=$1,
 message='Interrupted: WeManageIt stopped before it finished; check the Server and ask again'
 WHERE state IN ('queued','running') AND COALESCE(started_at,created_at) < $2`, m.now(), m.now().Add(-requestTimeout-time.Minute))
	if err == nil && tag.RowsAffected() > 0 {
		_ = live.Publish(ctx, m.DB, "/fail2ban/requests")
	}
}

// pollDue asks the Servers whose last answer is older than their interval.
func (m *Module) pollDue(ctx context.Context) {
	if m.Status == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+eligible+`) t(id,name,agent)
 LEFT JOIN fail2ban_servers s ON s.environment_id::text=t.id
 WHERE s.checked_at IS NULL OR s.checked_at < $1::timestamptz - CASE WHEN s.state IN ('not_installed','unavailable') THEN $3::interval ELSE $2::interval END
 ORDER BY s.checked_at NULLS FIRST LIMIT 200`, m.now(), pollEvery-30*time.Second, absentEvery)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "Fail2ban: listing Servers failed", "error", err)
		}
		return
	}
	var due []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ID, &t.Name, &t.Agent) == nil {
			due = append(due, t)
		}
	}
	rows.Close()
	sem := make(chan struct{}, parallel)
	done := make(chan struct{})
	for _, t := range due {
		sem <- struct{}{}
		go func(t target) {
			defer func() { <-sem; done <- struct{}{} }()
			if err := m.poll(ctx, t); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Fail2ban: reading Server failed", "server_id", t.ID, "server", t.Name, "error", err)
			}
		}(t)
	}
	for range due {
		<-done
	}
}

// poll reads one Server's Fail2ban and keeps what it found; concurrent
// polls of the same Server wait for the first.
func (m *Module) poll(ctx context.Context, t target) error {
	if _, busy := m.refreshing.LoadOrStore(t.ID, true); busy {
		return nil
	}
	defer m.refreshing.Delete(t.ID)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	st, err := m.Status(ctx, t.Agent)
	if err != nil {
		st = agentprotocol.Fail2banStatus{State: agentprotocol.Fail2banError, Message: err.Error(), CheckedAt: m.now()}
		if strings.Contains(err.Error(), "Unknown agent operation") {
			st.State, st.Message = agentprotocol.Fail2banUnavailable, "This Server's agent predates Fail2ban status; upgrade it"
		}
	}
	return m.apply(ctx, t, st)
}

// Change is what one poll found new.
type Change struct {
	Banned, Gone []Ban
	// Counts are new bans per jail since the last poll.
	Counts map[string]int
}

// Ban is an address banned in a jail.
type Ban struct {
	Jail    string `json:"jail"`
	Address string `json:"address"`
}

// diff compares the bans and counters kept from the last poll with a new
// status. A jail's ban count is the growth of its Total banned counter, so
// bans that came and went between polls count; a counter that went down
// means Fail2ban restarted, and its new value is the count.
func diff(prevBans map[Ban]bool, prevTotals map[string]int64, st agentprotocol.Fail2banStatus) Change {
	c := Change{Counts: map[string]int{}}
	now := map[Ban]bool{}
	for _, j := range st.Jails {
		for _, b := range j.Bans {
			k := Ban{Jail: j.Name, Address: b.Address}
			now[k] = true
			if !prevBans[k] {
				c.Banned = append(c.Banned, k)
			}
		}
		prev, seen := prevTotals[j.Name]
		switch {
		case !seen:
			// A jail seen for the first time counts what it bans now, not
			// its lifetime total; the first poll of a Server counts nothing.
			if len(prevTotals) > 0 {
				c.Counts[j.Name] = j.CurrentBanned
			}
		case j.TotalBanned >= prev:
			c.Counts[j.Name] = int(j.TotalBanned - prev)
		default:
			c.Counts[j.Name] = int(j.TotalBanned)
		}
	}
	for k := range prevBans {
		if !now[k] {
			c.Gone = append(c.Gone, k)
		}
	}
	// The first poll of a Server records what is banned, not as new bans.
	if len(prevTotals) == 0 && len(prevBans) == 0 {
		c.Banned = nil
	}
	sortBans(c.Banned)
	sortBans(c.Gone)
	return c
}

func sortBans(b []Ban) {
	sort.Slice(b, func(i, j int) bool {
		if b[i].Jail != b[j].Jail {
			return b[i].Jail < b[j].Jail
		}
		return b[i].Address < b[j].Address
	})
}

// apply keeps a Server's new status: its state, jails and bans replace the
// last ones, new and gone bans become events and ban counts grow. Then it
// raises or resolves the Server's alerts.
func (m *Module) apply(ctx context.Context, t target, st agentprotocol.Fail2banStatus) error {
	now := m.now().UTC()
	var prevState string
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_ = tx.QueryRow(ctx, `SELECT state FROM fail2ban_servers WHERE environment_id::text=$1 FOR UPDATE`, t.ID).Scan(&prevState)
	var change Change
	if st.State == agentprotocol.Fail2banOK {
		prevBans := map[Ban]bool{}
		rows, err := tx.Query(ctx, `SELECT jail,host(address) FROM fail2ban_bans WHERE environment_id::text=$1`, t.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var b Ban
			if rows.Scan(&b.Jail, &b.Address) == nil {
				prevBans[b] = true
			}
		}
		rows.Close()
		prevTotals := map[string]int64{}
		rows, err = tx.Query(ctx, `SELECT jail,total_banned FROM fail2ban_jails WHERE environment_id::text=$1`, t.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var j string
			var n int64
			if rows.Scan(&j, &n) == nil {
				prevTotals[j] = n
			}
		}
		rows.Close()
		change = diff(prevBans, prevTotals, st)
		if err = replaceJails(ctx, tx, t.ID, st, now); err != nil {
			return err
		}
		if err = recordEvents(ctx, tx, t.ID, change, now); err != nil {
			return err
		}
	} else if st.State != agentprotocol.Fail2banError && st.State != agentprotocol.Fail2banNotRunning {
		// Without Fail2ban there is nothing banned; a failed or stopped
		// read keeps the last state shown.
		if _, err = tx.Exec(ctx, `DELETE FROM fail2ban_jails WHERE environment_id::text=$1`, t.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM fail2ban_bans WHERE environment_id::text=$1`, t.ID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fail2ban_servers(environment_id,state,version,mode,message,truncated,checked_at,ok_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,CASE WHEN $2='ok' THEN $7::timestamptz END)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,version=CASE WHEN EXCLUDED.version<>'' THEN EXCLUDED.version ELSE fail2ban_servers.version END,
 mode=CASE WHEN EXCLUDED.mode<>'' THEN EXCLUDED.mode ELSE fail2ban_servers.mode END,message=EXCLUDED.message,truncated=EXCLUDED.truncated,
 checked_at=EXCLUDED.checked_at,ok_at=COALESCE(EXCLUDED.ok_at,fail2ban_servers.ok_at)`,
		t.ID, st.State, st.Version, st.Mode, clip(st.Message, 500), st.Truncated, now); err != nil {
		return err
	}
	if err = live.Publish(ctx, tx, "/environments/"+t.ID+"/fail2ban"); err != nil {
		return err
	}
	if err = live.Publish(ctx, tx, "/fail2ban"); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	return m.evaluate(ctx, t, prevState, st)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func replaceJails(ctx context.Context, tx pgx.Tx, env string, st agentprotocol.Fail2banStatus, now time.Time) error {
	names := []string{}
	for _, j := range st.Jails {
		names = append(names, j.Name)
		if _, err := tx.Exec(ctx, `INSERT INTO fail2ban_jails(environment_id,jail,current_failed,total_failed,current_banned,total_banned,bantime,findtime,maxretry,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(environment_id,jail) DO UPDATE SET current_failed=EXCLUDED.current_failed,total_failed=EXCLUDED.total_failed,
 current_banned=EXCLUDED.current_banned,total_banned=EXCLUDED.total_banned,bantime=COALESCE(EXCLUDED.bantime,fail2ban_jails.bantime),
 findtime=COALESCE(EXCLUDED.findtime,fail2ban_jails.findtime),maxretry=COALESCE(EXCLUDED.maxretry,fail2ban_jails.maxretry),updated_at=EXCLUDED.updated_at`,
			env, j.Name, j.CurrentFailed, j.TotalFailed, j.CurrentBanned, j.TotalBanned, j.BanTime, j.FindTime, j.MaxRetry, now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM fail2ban_jails WHERE environment_id=$1 AND NOT (jail = ANY($2))`, env, names); err != nil {
		return err
	}
	// Bans are replaced, keeping when each was first seen.
	var jails, addrs []string
	var banned, ends []*time.Time
	for _, j := range st.Jails {
		for _, b := range j.Bans {
			if _, err := netip.ParseAddr(b.Address); err != nil {
				continue
			}
			jails, addrs, banned, ends = append(jails, j.Name), append(addrs, b.Address), append(banned, b.BannedAt), append(ends, b.EndsAt)
		}
	}
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE fail2ban_new(jail text,address inet,banned_at timestamptz,ends_at timestamptz) ON COMMIT DROP;
`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO fail2ban_new SELECT * FROM unnest($1::text[],$2::inet[],$3::timestamptz[],$4::timestamptz[])`, jails, addrs, banned, ends); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM fail2ban_bans b WHERE b.environment_id=$1 AND NOT EXISTS(SELECT 1 FROM fail2ban_new n WHERE n.jail=b.jail AND n.address=b.address)`, env); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO fail2ban_bans(environment_id,jail,address,banned_at,ends_at,first_seen)
 SELECT DISTINCT ON (jail,address) $1::uuid,jail,address,banned_at,ends_at,$2::timestamptz FROM fail2ban_new
 ON CONFLICT(environment_id,jail,address) DO UPDATE SET banned_at=EXCLUDED.banned_at,ends_at=EXCLUDED.ends_at`, env, now)
	return err
}

func recordEvents(ctx context.Context, tx pgx.Tx, env string, c Change, now time.Time) error {
	var jails, addrs, kinds []string
	for _, b := range c.Banned {
		jails, addrs, kinds = append(jails, b.Jail), append(addrs, b.Address), append(kinds, "ban")
	}
	for _, b := range c.Gone {
		jails, addrs, kinds = append(jails, b.Jail), append(addrs, b.Address), append(kinds, "gone")
	}
	if len(jails) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO fail2ban_events(environment_id,jail,address,kind,source,at)
 SELECT $1,j,a,k,'fail2ban',$5 FROM unnest($2::text[],$3::inet[],$4::text[]) AS u(j,a,k)`, env, jails, addrs, kinds, now); err != nil {
			return err
		}
	}
	at := now.Truncate(bucket)
	for jail, n := range c.Counts {
		if n <= 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO fail2ban_counts(environment_id,jail,bucket,bans) VALUES($1,$2,$3,$4)
 ON CONFLICT(environment_id,jail,bucket) DO UPDATE SET bans=fail2ban_counts.bans+EXCLUDED.bans`, env, jail, at, n); err != nil {
			return err
		}
	}
	return nil
}

// Spike is a jail's recent ban count against its usual one.
type Spike struct {
	// Recent is bans in the last 15 minutes; Baseline the median 15-minute
	// count over 7 days.
	Recent, Baseline int
	// Level is "" (no spike), warning or critical; Clear reports that no
	// 15-minute window of the last hour reached the threshold.
	Level string
	Clear bool
}

// spike judges a jail's counts, newest bucket first (one per 5 minutes,
// zero where there were none), over 7 days.
func spike(counts []int, s Settings) Spike {
	window := func(i int) int {
		n := 0
		for k := i; k < i+spikeBuckets && k < len(counts); k++ {
			n += counts[k]
		}
		return n
	}
	var windows []int
	for i := 0; i+spikeBuckets <= len(counts); i += spikeBuckets {
		windows = append(windows, window(i))
	}
	sorted := append([]int(nil), windows...)
	sort.Ints(sorted)
	baseline := 0
	if len(sorted) > 0 {
		baseline = sorted[len(sorted)/2]
	}
	threshold := float64(s.SpikeMinimum)
	if f := s.SpikeFactor * float64(max(baseline, 1)); f > threshold {
		threshold = f
	}
	res := Spike{Recent: window(0), Baseline: baseline, Clear: true}
	if float64(res.Recent) >= threshold {
		res.Level = "warning"
		if float64(res.Recent) >= 4*threshold {
			res.Level = "critical"
		}
	}
	for i := 0; i < 12 && i < len(counts); i++ {
		if float64(window(i)) >= threshold {
			res.Clear = false
		}
	}
	return res
}

// evaluate raises and resolves a Server's Fail2ban alerts.
func (m *Module) evaluate(ctx context.Context, t target, prevState string, st agentprotocol.Fail2banStatus) error {
	if m.Raise == nil || m.Resolve == nil {
		return nil
	}
	downKey := "fail2ban:down:" + t.ID
	switch {
	case st.State == agentprotocol.Fail2banOK:
		_ = m.Resolve(ctx, downKey, "Fail2ban answers again")
	case (st.State == agentprotocol.Fail2banNotRunning || st.State == agentprotocol.Fail2banError) && prevState == agentprotocol.Fail2banOK:
		if err := m.Raise(ctx, alerts.Event{Key: downKey, Type: AlertType, Level: "warning", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
			Title: "Fail2ban stopped answering on " + t.Name, Message: st.Message, Details: map[string]string{"state": st.State}}); err != nil {
			return err
		}
	case st.State == agentprotocol.Fail2banNotInstalled || st.State == agentprotocol.Fail2banUnavailable:
		_ = m.Resolve(ctx, downKey, "Fail2ban is no longer read on this Server")
	}
	if st.State != agentprotocol.Fail2banOK {
		return nil
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	// Ban spikes per jail.
	since := m.now().UTC().Truncate(bucket).Add(-7*24*time.Hour + bucket)
	slots := int(7 * 24 * time.Hour / bucket)
	for _, j := range st.Jails {
		counts := make([]int, slots)
		rows, err := m.DB.Query(ctx, `SELECT bucket,bans FROM fail2ban_counts WHERE environment_id::text=$1 AND jail=$2 AND bucket>=$3`, t.ID, j.Name, since)
		if err != nil {
			return err
		}
		newest := m.now().UTC().Truncate(bucket)
		for rows.Next() {
			var at time.Time
			var n int
			if rows.Scan(&at, &n) == nil {
				if i := int(newest.Sub(at) / bucket); i >= 0 && i < slots {
					counts[i] += n
				}
			}
		}
		rows.Close()
		sp := spike(counts, s)
		key := "fail2ban:spike:" + t.ID + ":" + j.Name
		details := map[string]string{"jail": j.Name, "bans": strconv.Itoa(sp.Recent), "baseline": strconv.Itoa(sp.Baseline)}
		switch {
		case sp.Level != "":
			if err := m.Raise(ctx, alerts.Event{Key: key, Type: AlertType, Level: sp.Level, EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
				Title:   fmt.Sprintf("Fail2ban ban spike in %s on %s", j.Name, t.Name),
				Message: fmt.Sprintf("%d bans in the last 15 minutes; usually %d.", sp.Recent, sp.Baseline), Details: details}); err != nil {
				return err
			}
		case sp.Clear:
			_ = m.Resolve(ctx, key, "Bans are back to normal")
		}
	}
	// Protected addresses Fail2ban banned by itself.
	protected := m.protected(ctx, s, "")
	var hits []string
	for _, j := range st.Jails {
		for _, b := range j.Bans {
			if a, err := netip.ParseAddr(b.Address); err == nil && covers(protected, a) {
				hits = append(hits, b.Address+" in "+j.Name)
			}
		}
	}
	key := "fail2ban:protected:" + t.ID
	if len(hits) == 0 {
		_ = m.Resolve(ctx, key, "No protected address is banned")
		return nil
	}
	sort.Strings(hits)
	return m.Raise(ctx, alerts.Event{Key: key, Type: AlertType, Level: "critical", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
		Title: "Fail2ban banned a protected address on " + t.Name, Message: "Unban it from the Server's Fail2ban tab, and check why it was banned.",
		Details: map[string]string{"bans": strconv.Itoa(len(hits)), "addresses": strings.Join(hits, ", ")}})
}

// prune removes history older than the settings keep.
func (m *Module) prune(ctx context.Context) error {
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	if _, err = m.DB.Exec(ctx, `DELETE FROM fail2ban_events WHERE at < $1`, now.Add(-time.Duration(s.EventDays)*24*time.Hour)); err != nil {
		return err
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM fail2ban_counts WHERE bucket < $1`, now.Add(-time.Duration(s.CountDays)*24*time.Hour)); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM fail2ban_requests WHERE created_at < $1 AND state NOT IN ('approval','queued','running')`, now.Add(-time.Duration(s.EventDays)*24*time.Hour))
	return err
}

var errNoAgent = errors.New("Fail2ban needs an agent-managed Server")
