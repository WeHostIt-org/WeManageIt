package vulnerabilities

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/datetime"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// fullScanSchema is the fifteenth schema version: the scheduled full scan
// of every server (Daily at 03:00 by default, for new and existing
// installations) and when each server last had its turn.
const fullScanSchema = `ALTER TABLE vuln_settings ADD COLUMN full_scan text NOT NULL DEFAULT 'daily' CHECK(full_scan IN ('off','daily','weekly')),
 ADD COLUMN full_scan_time text NOT NULL DEFAULT '03:00',ADD COLUMN full_scan_day integer NOT NULL DEFAULT 0 CHECK(full_scan_day BETWEEN 0 AND 6);
CREATE TABLE vuln_full_scans(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,attempted_at timestamptz NOT NULL,outcome text NOT NULL DEFAULT '');`

// recentScan is how recently a server may have been scanned for its turn in
// a full scan round to be skipped.
const recentScan = 6 * time.Hour

// FullScanStatus is when the scheduled full scan last ran and runs next, in
// UTC (the page shows them in the instance's time zone).
type FullScanStatus struct {
	Last *time.Time `json:"last"`
	Next *time.Time `json:"next"`
	// TimeZone is the instance time zone the schedule's time of day is in.
	TimeZone string `json:"timeZone"`
}

// parseClock reads "HH:MM".
func parseClock(at string) (hour, minute int, ok bool) {
	h, m, found := strings.Cut(at, ":")
	if !found || len(h) != 2 || len(m) != 2 {
		return 0, 0, false
	}
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

// fullScanSlots returns the start of the latest scheduled round at or
// before now and of the next one after it: daily at the time of day, or
// weekly on that day (0 is Sunday), in loc. Off has neither.
func fullScanSlots(mode, at string, day int, loc *time.Location, now time.Time) (last, next *time.Time) {
	hour, minute, ok := parseClock(at)
	if mode == "off" || !ok {
		return nil, nil
	}
	local := now.In(loc)
	// Today's time in loc, walked back to the latest one at or before now.
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	step := 1
	if mode == "weekly" {
		step = 7
		slot = slot.AddDate(0, 0, (day-int(slot.Weekday())+7)%7)
	}
	for slot.After(now) {
		slot = slot.AddDate(0, 0, -step)
	}
	following := slot.AddDate(0, 0, step)
	l, n := slot.UTC(), following.UTC()
	return &l, &n
}

// staggerOffset is when, after a round starts, the i-th of n servers has
// its turn: every ten minutes, closer together for many servers so a round
// fits in three hours.
func staggerOffset(i, n int) time.Duration {
	if n <= 1 || i <= 0 {
		return 0
	}
	gap := 10 * time.Minute
	if spread := 3 * time.Hour / time.Duration(n); spread < gap {
		gap = spread
	}
	return time.Duration(i) * gap
}

// passBudget is how many servers one watcher pass (every five minutes) may
// start scanning: enough for a round to fit in three hours, so a round
// that starts late (Core was down, or the schedule was just turned on)
// is spread out too.
func passBudget(n int) int {
	return max(1, (n*5+179)/180)
}

// fullScanTurn decides what to do with a server in the round that started
// at slot: wait for its turn, skip it (handled this round already, or
// scanned within recentScan of its turn), or scan it.
func fullScanTurn(slot time.Time, offset time.Duration, now time.Time, attempted, scanned *time.Time) string {
	turn := slot.Add(offset)
	switch {
	case attempted != nil && !attempted.Before(slot):
		return "done"
	case now.Before(turn):
		return "wait"
	case scanned != nil && turn.Sub(*scanned) < recentScan:
		return "recent"
	default:
		return "scan"
	}
}

// fullScanStatus reads when the scheduled full scan last ran and runs next.
func (m *Module) fullScanStatus(ctx context.Context, s Settings) FullScanStatus {
	prefs := datetime.LoadInstance(ctx, m.DB)
	out := FullScanStatus{TimeZone: prefs.ZoneName()}
	_ = m.DB.QueryRow(ctx, `SELECT max(attempted_at) FROM vuln_full_scans`).Scan(&out.Last)
	_, out.Next = fullScanSlots(s.FullScan, s.FullScanTime, s.FullScanDay, prefs.Location(), m.now())
	return out
}

// scheduledScans queues the scheduled full scan of every reachable Docker
// server, each at its turn in the round, with its own packages where its
// agent can read them. It runs in the watcher, which only the active Core
// runs; the turn is claimed in the database as well, so two Cores never
// scan a server twice in a round.
func (m *Module) scheduledScans(ctx context.Context, s Settings, actor platform.User) error {
	loc := datetime.LoadInstance(ctx, m.DB).Location()
	slot, _ := fullScanSlots(s.FullScan, s.FullScanTime, s.FullScanDay, loc, m.now())
	if slot == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,f.attempted_at,c.scanned_at FROM environments e
 LEFT JOIN vuln_full_scans f ON f.environment_id=e.id LEFT JOIN vuln_coverage c ON c.environment_id=e.id
 WHERE e.kind='docker' ORDER BY e.id`)
	if err != nil {
		return err
	}
	type server struct {
		id                 string
		attempted, scanned *time.Time
	}
	list := []server{}
	for rows.Next() {
		var x server
		if err = rows.Scan(&x.id, &x.attempted, &x.scanned); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	budget := passBudget(len(list))
	for i, x := range list {
		decision := fullScanTurn(*slot, staggerOffset(i, len(list)), m.now(), x.attempted, x.scanned)
		if decision == "done" || decision == "wait" || (decision == "scan" && budget == 0) {
			continue
		}
		// Claim the turn; another Core that got there first has it.
		tag, err := m.DB.Exec(ctx, `INSERT INTO vuln_full_scans(environment_id,attempted_at,outcome) VALUES($1,$2,$3)
 ON CONFLICT(environment_id) DO UPDATE SET attempted_at=EXCLUDED.attempted_at,outcome=EXCLUDED.outcome WHERE vuln_full_scans.attempted_at<$4`, x.id, m.now(), decision, *slot)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 || decision == "recent" {
			continue
		}
		budget--
		// A scan reads the host packages of every server with an agent;
		// asking for them (host true) would only fail servers without one.
		outcome := "queued"
		if why := m.reachable(ctx, x.id); why != "" {
			outcome = "unreachable: " + why
		} else if p, err := m.PrepareScan(ctx, x.id, false, "scheduled full scan"); err != nil {
			outcome = err.Error()
		} else if _, err = m.Jobs.Enqueue(ctx, actor, p.Kind, p.Resource, p.Label, p.Payload); errors.Is(err, jobs.ErrBusy) {
			outcome = "a scan was already running"
		} else if errors.As(err, new(*jobs.StoppedError)) {
			outcome = "agent jobs were stopped by a kill switch"
		} else if err != nil {
			return err
		}
		if outcome != "queued" {
			slog.InfoContext(ctx, "Vulnerabilities: scheduled full scan skipped a server", "environment", x.id, "reason", outcome)
		}
		_, _ = m.DB.Exec(ctx, `UPDATE vuln_full_scans SET outcome=$2 WHERE environment_id::text=$1`, x.id, outcome)
	}
	return nil
}

// reachable says why a server cannot be scanned now, or nothing.
func (m *Module) reachable(ctx context.Context, id string) string {
	env, credentials, err := m.Environments.Get(ctx, id)
	if err != nil {
		return err.Error()
	}
	if m.onWindows(ctx, env.Endpoint) {
		// Docker is rare there: the scan asks the agent itself.
		return ""
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	e, err := containers.NewEngine(callCtx, env, credentials, m.Environments.AgentTransport)
	if err != nil {
		return err.Error()
	}
	defer e.Close()
	if _, err = e.Call(callCtx, "GET", "/version", nil); err != nil {
		return fmt.Sprint(err)
	}
	return ""
}
