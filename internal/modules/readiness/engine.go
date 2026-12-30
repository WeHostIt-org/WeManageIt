package readiness

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform/tenant"
)

// Service is one service as collected: the facts the built-in checks judge
// and the fields the inventory checks may read. The fields are used once
// and never stored.
type Service struct {
	Facts Facts
	Asset Asset
	Parts []Asset
}

// Collected is one collection. Complete is false while the inventory has
// not been collected yet: nothing is stored then.
type Collected struct {
	Services []Service
	Complete bool
}

// flowTimeout is how long a Flow check may run before its answer is given
// up on.
const flowTimeout = 6 * time.Hour

// run collects facts, asks the custom checks, stores today's scores and
// raises and resolves alerts. The caller holds the lock.
func (m *Module) run(ctx context.Context) error {
	if m.Gather == nil {
		return nil
	}
	got, err := m.Gather(ctx)
	if err != nil || !got.Complete {
		return err
	}
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	custom, err := m.checks(ctx)
	if err != nil {
		return err
	}
	for i := range custom {
		m.ask(ctx, &custom[i], got.Services, now)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ids := make([]string, 0, len(got.Services))
	for _, x := range got.Services {
		raw, err := json.Marshal(x.Facts)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO readiness_services(service_id,facts,collected_at) VALUES($1,$2,$3)
 ON CONFLICT (tenant_id,service_id) DO UPDATE SET facts=EXCLUDED.facts,collected_at=EXCLUDED.collected_at`, x.Facts.ID, raw, now); err != nil {
			return err
		}
		ids = append(ids, x.Facts.ID)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM readiness_services WHERE NOT service_id::text=ANY($1)`, ids); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	st, err := m.load(ctx)
	if err != nil {
		return err
	}
	cards := st.cards(now)
	for _, c := range cards {
		level := ""
		if c.Level != nil {
			level = c.Level.Name
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO readiness_history(service_id,day,score,rank,level,failing) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (tenant_id,service_id,day) DO UPDATE SET score=EXCLUDED.score,rank=EXCLUDED.rank,level=EXCLUDED.level,failing=EXCLUDED.failing`,
			c.ID, m.today(), c.Score, c.Rank, level, c.failing()); err != nil {
			return err
		}
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM readiness_history WHERE day<$1`, m.today().AddDate(0, 0, -s.HistoryDays)); err != nil {
		return err
	}
	m.alert(ctx, st, cards)
	if m.Publish != nil {
		m.Publish(ctx, "/readiness")
	}
	return nil
}

// ask answers one custom check for every service and stores the answers.
func (m *Module) ask(ctx context.Context, c *Check, services []Service, now time.Time) {
	if !c.Enabled {
		return
	}
	if c.Kind == KindInventory {
		if c.Query == nil {
			return
		}
		answers := make(map[string]Answer, len(services))
		q := *c.Query
		if err := q.valid(); err != nil {
			return
		}
		for _, s := range services {
			answers[s.Facts.ID] = q.Ask(s.Asset, s.Parts)
		}
		m.keep(ctx, c, answers, now)
		return
	}
	m.askFlow(ctx, c, services, now)
}

func (m *Module) keep(ctx context.Context, c *Check, answers map[string]Answer, now time.Time) {
	raw, err := json.Marshal(answers)
	if err != nil {
		return
	}
	// The version guards against answers to a question that was changed
	// meanwhile.
	if _, err := m.DB.Exec(ctx, `UPDATE readiness_checks SET answers=$3,answered_at=$4,error='',run_id='' WHERE id::text=$1 AND version=$2`, c.ID, c.Version, raw, now); err != nil {
		slog.WarnContext(ctx, "Readiness: saving a check's answers failed", "check", c.ID, "error", err)
	}
}

// askFlow reads the answer of the Flow run it started, and starts the next
// one when it is due. One run answers for every service.
func (m *Module) askFlow(ctx context.Context, c *Check, services []Service, now time.Time) {
	if m.StartFlow == nil || m.FlowAnswer == nil {
		return
	}
	fail := func(msg string) {
		_, _ = m.DB.Exec(ctx, `UPDATE readiness_checks SET error=$3,run_id='' WHERE id::text=$1 AND version=$2`, c.ID, c.Version, clip(msg, 300))
		c.runID = ""
	}
	if c.runID != "" {
		done, result, err := m.FlowAnswer(ctx, c.runID)
		switch {
		case err != nil:
			fail(err.Error())
		case done:
			answers, err := flowAnswers(result, services)
			if err != nil {
				fail(err.Error())
				break
			}
			m.keep(ctx, c, answers, now)
			c.runID = ""
		case c.runAt != nil && now.Sub(*c.runAt) > flowTimeout:
			fail("The Flow did not finish in 6 hours")
		default:
			return
		}
	}
	if c.runAt != nil && now.Sub(*c.runAt) < time.Duration(c.EveryHours)*time.Hour {
		return
	}
	list := make([]map[string]any, 0, len(services))
	for _, s := range services {
		list = append(list, map[string]any{"id": s.Facts.ID, "key": s.Facts.Key, "name": s.Facts.Name, "ownerId": s.Facts.OwnerID, "owner": s.Facts.OwnerName,
			"tier": s.Facts.Tier, "stage": s.Facts.Stage, "project": s.Facts.Project})
	}
	id, err := m.StartFlow(ctx, c.runAs, c.FlowID, map[string]any{"check": c.Name, "services": list})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE readiness_checks SET error=$3,run_at=$4,run_id='' WHERE id::text=$1 AND version=$2`, c.ID, c.Version, clip(err.Error(), 300), now)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE readiness_checks SET run_id=$3,run_at=$4 WHERE id::text=$1 AND version=$2`, c.ID, c.Version, id, now)
}

// Start collects on every interval, on the active Core. The inventory is
// closed inside tenants, so it collects for the platform tenant only.
func (m *Module) Start(ctx context.Context) {
	go func() {
		// The inventory collects first after a start.
		timer := time.NewTimer(3 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			case <-m.wake:
			}
			own := tenant.With(ctx, tenant.Platform)
			if m.collecting.TryLock() {
				runCtx, cancel := context.WithTimeout(own, 10*time.Minute)
				if err := m.run(runCtx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "Readiness: evaluating failed", "error", err)
				}
				cancel()
				m.collecting.Unlock()
			}
			wait := time.Hour
			if s, err := m.settings(own); err == nil {
				wait = time.Duration(s.IntervalMinutes) * time.Minute
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
		}
	}()
}

// soon asks the active Core to evaluate again, after a change that needs
// new answers. Another Core's request is served at its next interval.
func (m *Module) soon() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// alert opens an alert for every service that falls short of a rule that
// alerts, and, when the settings ask for it, for every service that lost a
// level within a week; it resolves those that cleared, and those of rules,
// levels and services that are gone.
func (m *Module) alert(ctx context.Context, s *state, cards []Card) {
	if m.Raise == nil || m.Resolve == nil || m.OpenAlerts == nil {
		return
	}
	open := map[string]bool{}
	for _, prefix := range []string{alerts.ReadinessShortfall + ":", alerts.ReadinessSlipped + ":"} {
		keys, err := m.OpenAlerts(ctx, prefix)
		if err != nil {
			slog.WarnContext(ctx, "Readiness: loading open alerts failed", "error", err)
			return
		}
		for _, k := range keys {
			open[k] = true
		}
	}
	want := map[string]bool{}
	raise := func(typ, key, title, message string, c Card) {
		want[key] = true
		if open[key] {
			return
		}
		// Only administrators see alerts of this kind (alerts.AdminOnlyKinds):
		// they name a service that others may not be allowed to see.
		if err := m.Raise(ctx, alerts.Event{Key: key, Type: typ, Level: "warning", ResourceKind: "readiness", ResourceID: c.ID, ResourceName: c.Name,
			Title: title, Message: message, Details: map[string]string{"link": "#readiness/" + c.ID}}); err != nil {
			slog.WarnContext(ctx, "Readiness: raising an alert failed", "service", c.ID, "type", typ, "error", err)
		}
	}
	for _, c := range cards {
		missing := ""
		if c.Next != nil {
			for i, k := range c.Next.Checks {
				if i > 0 {
					missing += ", "
				}
				missing += s.checkName(k)
			}
		}
		if missing != "" {
			missing = " Required checks not met: " + missing + "."
		}
		for _, x := range c.Shortfalls {
			if i := indexRule(s.rules, x.RuleID); i < 0 || !s.rules[i].Alert {
				continue
			}
			raise(alerts.ReadinessShortfall, alerts.ReadinessShortfall+":"+x.RuleID+":"+c.ID, c.Name+" is below "+x.Level,
				"The rule \""+x.Rule+"\" asks for "+x.Level+"; its score is "+itoa(c.Score)+"."+missing, c)
		}
		if p, ok := s.before[c.ID]; ok && s.settings.AlertSlipped && c.Rank < p.Rank {
			raise(alerts.ReadinessSlipped, alerts.ReadinessSlipped+":"+c.ID, c.Name+" lost a readiness level this week",
				"It was "+p.Level+" with a score of "+itoa(p.Score)+"; its score is now "+itoa(c.Score)+"."+missing, c)
		}
	}
	for key := range open {
		if !want[key] {
			if err := m.Resolve(ctx, key, "Cleared"); err != nil {
				slog.WarnContext(ctx, "Readiness: resolving an alert failed", "key", key, "error", err)
			}
		}
	}
}

func indexRule(rules []Rule, id string) int {
	for i, r := range rules {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// Blocked are the services among ids that a rule keeps from being
// deployed: they fall short of a rule that blocks. An installation that
// has not been evaluated yet blocks nothing.
func (m *Module) Blocked(ctx context.Context, ids []string) ([]Card, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rules, err := m.rules(ctx)
	if err != nil {
		return nil, err
	}
	any := false
	for _, r := range rules {
		any = any || r.Enabled && r.Block
	}
	if !any {
		return nil, nil
	}
	s, err := m.load(ctx)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	out := []Card{}
	now := m.now()
	for _, f := range s.facts {
		if !wanted[f.ID] {
			continue
		}
		c := s.card(f, now)
		for _, x := range c.Shortfalls {
			if x.Blocks {
				out = append(out, c)
				break
			}
		}
	}
	return out, nil
}

// Cards are the scorecards of these services.
func (m *Module) Cards(ctx context.Context, ids []string) ([]Card, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	s, err := m.load(ctx)
	if err != nil {
		return nil, err
	}
	out := []Card{}
	now := m.now()
	for _, f := range s.facts {
		if slices.Contains(ids, f.ID) {
			out = append(out, s.card(f, now))
		}
	}
	return out, nil
}

// Blocks reports whether any rule blocks deployments, so a caller can
// skip finding out what a deployment touches.
func (m *Module) Blocks(ctx context.Context) (bool, error) {
	var any bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM readiness_rules WHERE enabled AND block)`).Scan(&any)
	return any, err
}
