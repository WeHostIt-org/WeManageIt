package readiness

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform/tenant"
)

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	var v int
	var by string
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT spec,version,updated_by,updated_at FROM readiness_settings WHERE tenant_id=$1`, int64(tenant.Of(ctx))).Scan(&raw, &v, &by, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Levels = nil
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, err
	}
	if s.Weights == nil {
		s.Weights = map[string]int{}
	}
	s.Version, s.UpdatedBy, s.UpdatedAt = v, by, at
	return s, nil
}

type checkSpec struct {
	Description string `json:"description"`
	Fix         string `json:"fix"`
	Link        string `json:"link"`
	Query       *Query `json:"query,omitempty"`
	FlowID      string `json:"flowId,omitempty"`
	EveryHours  int    `json:"everyHours,omitempty"`
}

func (m *Module) checks(ctx context.Context) ([]Check, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,spec,weight,enabled,run_as,run_id,run_at,answers,answered_at,error,version,updated_by,updated_at
 FROM readiness_checks ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Check{}
	for rows.Next() {
		var c Check
		var spec, answers []byte
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &spec, &c.Weight, &c.Enabled, &c.runAs, &c.runID, &c.runAt, &answers, &c.AnsweredAt, &c.Error, &c.Version, &c.UpdatedBy, &c.UpdatedAt); err != nil {
			return nil, err
		}
		var x checkSpec
		if err := json.Unmarshal(spec, &x); err != nil {
			return nil, err
		}
		c.Description, c.Fix, c.Link, c.Query, c.FlowID, c.EveryHours = x.Description, x.Fix, x.Link, x.Query, x.FlowID, x.EveryHours
		if err := json.Unmarshal(answers, &c.answers); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) rules(ctx context.Context) ([]Rule, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,tiers,level_id,alert,block,enabled,version,updated_by,updated_at FROM readiness_rules ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.ID, &r.Name, &r.Tiers, &r.LevelID, &r.Alert, &r.Block, &r.Enabled, &r.Version, &r.UpdatedBy, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// exemptions reads the exemptions of one service, or of every one, newest
// first.
func (m *Module) exemptions(ctx context.Context, service string) ([]Exemption, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,service_id::text,check_key,reason,expires_at,created_by,created_at,ended_at,ended_by
 FROM readiness_exemptions WHERE $1='' OR service_id::text=$1 ORDER BY created_at DESC,id LIMIT 20000`, service)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Exemption{}
	now := m.now()
	for rows.Next() {
		var e Exemption
		if err := rows.Scan(&e.ID, &e.ServiceID, &e.Check, &e.Reason, &e.ExpiresAt, &e.CreatedBy, &e.CreatedAt, &e.EndedAt, &e.EndedBy); err != nil {
			return nil, err
		}
		e.stamp(now)
		out = append(out, e)
	}
	return out, rows.Err()
}

// past is a service's score from before.
type past struct {
	Day     time.Time
	Score   int
	Rank    int
	Level   string
	Failing []string
}

// weekAgo is each service's score of a week ago: the last one at least
// seven days old, or, for a service younger than that, its first.
func (m *Module) weekAgo(ctx context.Context) (map[string]past, error) {
	today := m.today()
	rows, err := m.DB.Query(ctx, `SELECT service_id::text,day,score,rank,level,failing FROM readiness_history WHERE day>=$1 AND day<$2 ORDER BY service_id,day`,
		today.AddDate(0, 0, -21), today)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]past{}
	edge := today.AddDate(0, 0, -7)
	for rows.Next() {
		var id string
		var p past
		if err := rows.Scan(&id, &p.Day, &p.Score, &p.Rank, &p.Level, &p.Failing); err != nil {
			return nil, err
		}
		if _, seen := out[id]; !seen || !p.Day.After(edge) {
			out[id] = p
		}
	}
	return out, rows.Err()
}

func (m *Module) today() time.Time { return m.now().UTC().Truncate(day) }

// state is everything a card is judged from.
type state struct {
	settings Settings
	checks   []Check
	rules    []Rule
	exempt   map[string]map[string]Exemption
	facts    []Facts
	at       map[string]time.Time
	before   map[string]past
}

func (m *Module) load(ctx context.Context) (*state, error) {
	s := &state{exempt: map[string]map[string]Exemption{}, at: map[string]time.Time{}}
	var err error
	if s.settings, err = m.settings(ctx); err != nil {
		return nil, err
	}
	if s.checks, err = m.checks(ctx); err != nil {
		return nil, err
	}
	if s.rules, err = m.rules(ctx); err != nil {
		return nil, err
	}
	list, err := m.exemptions(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, e := range list {
		// The newest decides; the list is newest first.
		if s.exempt[e.ServiceID] == nil {
			s.exempt[e.ServiceID] = map[string]Exemption{}
		}
		if _, seen := s.exempt[e.ServiceID][e.Check]; !seen {
			s.exempt[e.ServiceID][e.Check] = e
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT facts,collected_at FROM readiness_services`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var at time.Time
		if err := rows.Scan(&raw, &at); err != nil {
			return nil, err
		}
		var f Facts
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, err
		}
		s.facts = append(s.facts, f)
		s.at[f.ID] = at
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.before, err = m.weekAgo(ctx)
	return s, err
}

func (s *state) card(f Facts, now time.Time) Card {
	c := Judge(f, s.settings, s.exempt[f.ID], s.checks, s.rules, now)
	if at, ok := s.at[f.ID]; ok {
		c.CollectedAt = &at
	}
	if p, ok := s.before[f.ID]; ok {
		d := c.Score - p.Score
		c.Change = &d
	}
	return c
}

func (s *state) cards(now time.Time) []Card {
	out := make([]Card, 0, len(s.facts))
	for _, f := range s.facts {
		out = append(out, s.card(f, now))
	}
	return out
}

func (s *state) checkName(key string) string {
	if b := builtin(key); b != nil {
		return b.Name
	}
	if i := slices.IndexFunc(s.checks, func(c Check) bool { return c.Key() == key }); i >= 0 {
		return s.checks[i].Name
	}
	return "A removed check"
}
