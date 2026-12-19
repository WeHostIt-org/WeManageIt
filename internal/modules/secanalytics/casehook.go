package secanalytics

import "context"

// CaseChange is a Case event for other modules: open, status (a new
// status that is not closed) or resolve (closed, merges included). It
// carries no evidence; a listener reads the Case as its own person.
type CaseChange struct {
	ID, Event, Title, Summary, Severity, Status string
	Number                                      int64
}

// caseChanged tells OnCase about a committed Case change.
func (m *Module) caseChanged(ctx context.Context, id, event string) {
	if m.OnCase == nil || id == "" {
		return
	}
	c := CaseChange{ID: id, Event: event}
	if err := m.DB.QueryRow(ctx, `SELECT number,title,summary,severity,status FROM sec_cases WHERE id::text=$1`, id).
		Scan(&c.Number, &c.Title, &c.Summary, &c.Severity, &c.Status); err != nil {
		return
	}
	m.OnCase(context.WithoutCancel(ctx), c)
}

// statusEvent is the CaseChange event for a status change, or "".
func statusEvent(before, after string) string {
	switch {
	case before == after:
		return ""
	case after == "closed":
		return "resolve"
	case before == "closed":
		return "open"
	}
	return "status"
}
