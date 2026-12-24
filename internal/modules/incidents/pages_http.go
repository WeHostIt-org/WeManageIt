package incidents

import (
	"net/http"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// PageDelivery is one page of an incident: to whom or which channel, by
// which kind, and how it went. Addresses are never included.
type PageDelivery struct {
	ID       int64      `json:"id"`
	Username string     `json:"username,omitempty"`
	Alerter  string     `json:"alerter,omitempty"`
	Kind     string     `json:"kind"`
	Hint     string     `json:"hint,omitempty"`
	Provider string     `json:"provider,omitempty"`
	Event    string     `json:"event"`
	Step     int        `json:"step"`
	Round    int        `json:"round"`
	State    string     `json:"state"`
	Attempts int        `json:"attempts"`
	Error    string     `json:"error"`
	Due      time.Time  `json:"due"`
	SentAt   *time.Time `json:"sentAt"`
	// Delivery is the page's stage: queued, held (quiet hours), retrying,
	// sent, delivered (the device confirmed it), acknowledged, failed or
	// cancelled.
	Delivery string `json:"delivery"`
	// Confirms says the method confirms deliveries (push notifications).
	Confirms       bool       `json:"confirms"`
	DeliveredAt    *time.Time `json:"deliveredAt"`
	AcknowledgedAt *time.Time `json:"acknowledgedAt"`
	// FellBack says the person's next method was used instead.
	FellBack bool `json:"fellBack"`
}

// stage is a page's stage for people, from its queue state.
func (p PageDelivery) stage(held bool) string {
	switch p.State {
	case "scheduled", "pending":
		if held {
			return "held"
		}
		return "queued"
	case "failed":
		return "retrying"
	case "exhausted":
		return "failed"
	case "sent":
		if p.AcknowledgedAt != nil {
			return "acknowledged"
		}
		if p.DeliveredAt != nil {
			return "delivered"
		}
	}
	return p.State
}

func (m *Module) registerPages(private *http.ServeMux) {
	private.HandleFunc("GET /api/incidents/{id}/pages", m.listPages)
	private.HandleFunc("POST /api/incident-pages/{id}/retry", m.retryPage)
}

func (m *Module) listPages(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.load(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT p.id,COALESCE(u.username,''),COALESCE(a.name,''),COALESCE(c.kind,a.kind,''),COALESCE(c.hint,''),COALESCE(pp.name,''),p.event,p.step,p.round,p.state,p.attempts,p.last_error,p.next_attempt,p.sent_at,p.delivered_at,p.acknowledged_at,p.fell_back,p.held
 FROM incident_pages p LEFT JOIN users u ON u.id=p.user_id LEFT JOIN alerters a ON a.id=p.alerter_id LEFT JOIN contact_methods c ON c.id=p.contact_method_id LEFT JOIN incident_paging_providers pp ON pp.id=p.provider_id
 WHERE p.incident_id::text=$1 ORDER BY p.id DESC LIMIT 200`, i.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load pages")
		return
	}
	defer rows.Close()
	out := []PageDelivery{}
	for rows.Next() {
		var p PageDelivery
		var held bool
		if rows.Scan(&p.ID, &p.Username, &p.Alerter, &p.Kind, &p.Hint, &p.Provider, &p.Event, &p.Step, &p.Round, &p.State, &p.Attempts, &p.Error, &p.Due, &p.SentAt, &p.DeliveredAt, &p.AcknowledgedAt, &p.FellBack, &held) == nil {
			p.Delivery, p.Confirms = p.stage(held), p.Kind == alerts.WebPush
			// Only the person paged sees their own method's hint.
			if p.Username != platform.CurrentUser(r).Username {
				p.Hint = ""
			}
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) retryPage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var event, state string
	if err := m.DB.QueryRow(r.Context(), `SELECT p.event,i.state FROM incident_pages p JOIN incidents i ON i.id=p.incident_id WHERE p.id::text=$1 AND p.state IN ('failed','exhausted')`, r.PathValue("id")).Scan(&event, &state); err != nil {
		platform.Error(w, 404, "No failed page with that ID")
		return
	}
	if (event == "trigger" || event == "escalate" || event == "reminder") && state != "triggered" {
		platform.Error(w, 409, "The incident is no longer waiting for an acknowledgement")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE incident_pages SET state='pending',attempts=0,next_attempt=now(),last_error='',fell_back=false WHERE id::text=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not retry the page")
		return
	}
	platform.Audit(m.DB, r, "incident.page.retry", r.PathValue("id"), "success")
	m.signal()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// details adds what the incident page shows beyond the list: the pages
// summary, the policy's name and the runbooks of its assets.
func (m *Module) details(r *http.Request, i *Incident) {
	ctx := r.Context()
	s := &PagesSummary{}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='sent'),count(*) FILTER (WHERE state IN ('pending','scheduled')),count(*) FILTER (WHERE state IN ('failed','exhausted')),
 count(*) FILTER (WHERE state='sent' AND delivered_at IS NOT NULL),count(*) FILTER (WHERE state='sent' AND acknowledged_at IS NOT NULL)
 FROM incident_pages WHERE incident_id::text=$1`, i.ID).Scan(&s.Sent, &s.Pending, &s.Failed, &s.Delivered, &s.Acknowledged)
	i.Pages = s
	if i.EscalationPolicyID != "" {
		_ = m.DB.QueryRow(ctx, `SELECT name FROM escalation_policies WHERE id::text=$1`, i.EscalationPolicyID).Scan(&i.EscalationPolicy)
	}
	i.Runbooks = m.runbooksFor(ctx, i)
	i.Notify = m.notifyOrigin(ctx, i.ID)
	if m.RunbookSuggestions != nil {
		i.SuggestedRunbooks = m.RunbookSuggestions(r, i)
	}
}
