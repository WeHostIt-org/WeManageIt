package uptime

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// PublicStatus is what a published status page says now, for other public
// places such as a chat: nothing the page does not show.
type PublicStatus struct {
	Title, Slug string
	// State is operational, partial, major, maintenance, unchecked or empty,
	// and Words says it.
	State, Words string
	Services     []PublicService
	// Incidents are the titles of the open ones.
	Incidents []string
}

// PublicService is a line of it. Status is up, down, pending, maintenance,
// paused or unknown.
type PublicService struct{ Name, Status string }

// Public reads the platform's status page with an ID; false when there is
// none that is published.
func (m *Module) Public(ctx context.Context, id string) (PublicStatus, bool, error) {
	var slug string
	err := m.DB.QueryRow(ctx, `SELECT slug FROM uptime_pages WHERE id::text=$1 AND published AND tenant_id=1`, id).Scan(&slug)
	var d *pageData
	if err == nil {
		d, err = m.loadPageData(ctx, slug, 0)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicStatus{}, false, nil
	}
	if err != nil {
		return PublicStatus{}, false, err
	}
	out := PublicStatus{Title: d.page.Title, Slug: d.page.Slug}
	states := []string{}
	for _, g := range d.page.Groups {
		for _, pm := range g.Monitors {
			mon, ok := d.monitors[pm.MonitorID]
			if !ok {
				continue
			}
			name := mon.Name
			if pm.DisplayName != "" {
				name = pm.DisplayName
			}
			states = append(states, mon.State.Status)
			out.Services = append(out.Services, PublicService{name, mon.State.Status})
		}
	}
	v := overallVerdict(states)
	out.State, out.Words = v.State, v.Words
	for _, in := range d.incidents {
		if in.ResolvedAt == nil {
			out.Incidents = append(out.Incidents, in.Title)
		}
	}
	return out, true, nil
}
