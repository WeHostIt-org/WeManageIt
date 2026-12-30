package incidents

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Runbooks (package runbooks) are suggested on incidents and their runs
// are attached to them. These are the reads and writes they use; the
// server wires them, so neither package imports the other.

// ReadIncident reads one incident the person making r may read, with the
// types of its signals.
func (m *Module) ReadIncident(r *http.Request, ref string) (*Incident, []string, bool) {
	r = r.WithContext(own(r.Context()))
	i, err := m.byRef(r.Context(), m.DB, ref)
	if err != nil {
		return nil, nil, false
	}
	list := m.filter(r, m.viewerOf(r), []*Incident{&i})
	if len(list) == 0 {
		return nil, nil, false
	}
	return list[0], m.SignalTypes(r.Context(), list[0].ID), true
}

// IncidentByID reads one incident without a permission check, for
// notifications.
func (m *Module) IncidentByID(ctx context.Context, id string) (*Incident, []string, bool) {
	ctx = own(ctx)
	i, err := m.byRef(ctx, m.DB, id)
	if err != nil {
		return nil, nil, false
	}
	return &i, m.SignalTypes(ctx, i.ID), true
}

// SignalTypes are the types of an incident's signals.
func (m *Module) SignalTypes(ctx context.Context, id string) []string {
	types := []string{}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT a.type FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id::text=$1 ORDER BY 1`, id)
	if err != nil {
		return types
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			types = append(types, t)
		}
	}
	return types
}

// IsResponder reports whether someone is a commander or responder on an
// incident.
func (m *Module) IsResponder(ctx context.Context, incidentID, userID string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_responders WHERE incident_id::text=$1 AND user_id::text=$2 AND role IN ('commander','responder'))`, incidentID, userID).Scan(&ok)
	return ok
}

// RunbookEvent adds a Runbook run's entry to an incident's timeline.
func (m *Module) RunbookEvent(ctx context.Context, tx pgx.Tx, incidentID, kind string, u platform.User, body string, data map[string]any) error {
	actor := actorOf(u)
	if u.ID == "" {
		actor = Actor{Kind: "system", Name: u.Username}
	}
	_, err := addEvent(ctx, tx, incidentID, kind, actor, body, data)
	return err
}
