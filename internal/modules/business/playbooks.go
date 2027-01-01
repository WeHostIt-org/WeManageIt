package business

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Playbooks are Flows that start on something that happens to a customer.
// Business says what happened; Flows runs them, as whoever saved the Flow.
const (
	EventCustomer = "business.customer.added"
	EventHealth   = "business.health.dropped"
	EventSilent   = "business.customer.no_contact"
	EventStarted  = "business.playbook.started"
)

// Playbook is a Flow with one of these events.
type Playbook struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Events are what starts it.
	Events   []string `json:"events"`
	Disabled bool     `json:"disabled"`
	// ByHand says someone can start it for a customer.
	ByHand bool `json:"byHand"`
}

// PlaybookList is every playbook.
type PlaybookList struct {
	Playbooks []Playbook `json:"playbooks"`
}

const (
	// atRisk is the score a customer is at risk below.
	atRisk = 60
	// silentDays is how long without a word is too long.
	silentDays = 90
)

func (m *Module) listPlaybooks(_ http.ResponseWriter, r *http.Request) (any, error) {
	out := PlaybookList{Playbooks: []Playbook{}}
	if m.Playbooks == nil {
		return out, nil
	}
	list, err := m.Playbooks(r.Context())
	if list != nil {
		out.Playbooks = list
	}
	return out, err
}

func (m *Module) startPlaybook(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("playbook")
	c, err := companyByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if c.Archived {
		return nil, conflict("%s is archived", c.Name)
	}
	if m.Playbooks == nil || m.Event == nil {
		return nil, &refusal{404, "Playbook not found"}
	}
	list, err := m.Playbooks(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.ID != id {
			continue
		}
		if p.Disabled || !p.ByHand {
			return nil, conflict("%s is off, or cannot be started by hand", p.Name)
		}
		if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			return audit(ctx, tx, r, "business.playbook.start", c.Name, nil, map[string]string{"playbook": p.Name, "flow": p.ID})
		}); err != nil {
			return nil, err
		}
		if m.fire(ctx, EventStarted, c.ID, id, map[string]any{"startedBy": who(r)}) == 0 {
			return nil, conflict("%s did not start. Whoever saved it may no longer run it: open it in Flows and save it again", p.Name)
		}
		return nil, nil
	}
	return nil, &refusal{404, "Playbook not found"}
}

// fire tells the playbooks what happened to a company; flow starts only
// that one. It answers how many started.
func (m *Module) fire(ctx context.Context, event, company, flow string, more map[string]any) int {
	if m.Event == nil {
		return 0
	}
	c, err := companyByID(ctx, m.DB, company)
	if err != nil {
		slog.WarnContext(ctx, "Business: an event was not passed on", "event", event, "error", err)
		return 0
	}
	var account string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(user_id,'') FROM business_people WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), c.OwnerID).Scan(&account)
	data := map[string]any{"companyId": c.ID, "company": c.Name, "kind": c.Kind, "owner": c.Owner, "ownerId": account}
	for k, v := range more {
		data[k] = v
	}
	return m.Event(ctx, event, c.ID, flow, data)
}

func (m *Module) becameCustomer(ctx context.Context, before *Company, after Company) {
	if after.Kind == "customer" && (before == nil || before.Kind != "customer") {
		m.fire(ctx, EventCustomer, after.ID, "", nil)
	}
}

// watch notes which customers are at risk or were not spoken with, and
// fires once when that begins.
func (m *Module) watch(ctx context.Context, list []Health) error {
	low, scores := map[string]bool{}, map[string]int{}
	for _, h := range list {
		if h.Score != nil {
			low[h.CompanyID], scores[h.CompanyID] = *h.Score < atRisk, *h.Score
		}
	}
	heard := `c.created_at,(SELECT max(a.happened_at) FROM business_activities a WHERE a.company_id=c.id)`
	if m.work {
		heard += `,(SELECT max(i.created_at) FROM work_issues i WHERE i.tenant_id=c.tenant_id AND i.org_id=c.org_id)`
	}
	silent := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,GREATEST(`+heard+`)<$2 FROM business_companies c WHERE c.tenant_id=$1 AND c.kind='customer' AND c.archived_at IS NULL`, owner(ctx), m.now().AddDate(0, 0, -silentDays))
	if err != nil {
		return err
	}
	var id string
	var is bool
	if _, err = pgx.ForEachRow(rows, []any{&id, &is}, func() error { silent[id] = is; return nil }); err != nil {
		return err
	}
	for state, now := range map[string]map[string]bool{"at_risk": low, "silent": silent} {
		var on, off []string
		for id, is := range now {
			if is {
				on = append(on, id)
			} else {
				off = append(off, id)
			}
		}
		if _, err = m.DB.Exec(ctx, `DELETE FROM business_states WHERE tenant_id=$1 AND state=$2 AND company_id::text=ANY($3)`, owner(ctx), state, off); err != nil {
			return err
		}
		rows, err := m.DB.Query(ctx, `INSERT INTO business_states(tenant_id,company_id,state) SELECT $1,c.id,$2 FROM business_companies c WHERE c.tenant_id=$1 AND c.id::text=ANY($3) ON CONFLICT DO NOTHING RETURNING company_id::text`, owner(ctx), state, on)
		if err != nil {
			return err
		}
		began, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range began {
			if state == "at_risk" {
				m.fire(ctx, EventHealth, id, "", map[string]any{"score": scores[id]})
			} else {
				m.fire(ctx, EventSilent, id, "", map[string]any{"days": silentDays})
			}
		}
	}
	return nil
}

// minute does what is due: reminders, and leads kept long enough.
func (m *Module) minute(ctx context.Context) error {
	if err := m.remind(ctx); err != nil {
		return err
	}
	if err := m.dropLeads(ctx); err != nil {
		return err
	}
	if err := m.startJobs(ctx); err != nil {
		return err
	}
	if err := m.runSteps(ctx); err != nil {
		return err
	}
	return m.mailReports(ctx)
}

// Run keeps the scores once an hour, and does what is due every minute.
func (m *Module) Run(ctx context.Context, failed func(error)) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for n := 0; ; n++ {
		if n%60 == 0 {
			if err := m.Snapshot(ctx); err != nil && ctx.Err() == nil {
				failed(err)
			}
			if err := m.prune(ctx); err != nil && ctx.Err() == nil {
				failed(err)
			}
			if err := m.remindDocuments(ctx); err != nil && ctx.Err() == nil {
				failed(err)
			}
			if err := m.remindRenewals(ctx); err != nil && ctx.Err() == nil {
				failed(err)
			}
			if err := m.remindExempt(ctx); err != nil && ctx.Err() == nil {
				failed(err)
			}
			if err := m.followMoney(ctx); err != nil && ctx.Err() == nil {
				failed(err)
			}
		}
		if err := m.minute(ctx); err != nil && ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// accountOf is the account of someone in the directory, or "".
func accountOf(ctx context.Context, q querier, person string) (string, error) {
	if person == "" {
		return "", nil
	}
	var id string
	err := q.QueryRow(ctx, `SELECT COALESCE(user_id,'') FROM business_people WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), person).Scan(&id)
	if err == pgx.ErrNoRows {
		err = bad("The person who looks after it was not found")
	}
	return id, err
}

// first is the first line of a text, at most n characters.
func first(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
