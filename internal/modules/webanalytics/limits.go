package webanalytics

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

// Limits protect the platform from what visitors and tenants send, and
// visitors from what a page's address may hold. The platform's
// administrators set them.
type Limits struct {
	// Concurrent is how many events each Core counts at once, and
	// ConcurrentSite how many of them may be one site's.
	Concurrent     int `json:"concurrent"`
	ConcurrentSite int `json:"concurrentSite"`
	// ImportRows is how many imported rows each tenant and the platform
	// itself may have. A tenant's plan or quota goes before it.
	ImportRows int64 `json:"importRows"`
	// SecretParameters are words. A query parameter whose name ends with
	// one never leaves the visitor's browser.
	SecretParameters []string `json:"secretParameters"`
}

func defaultLimits() Limits {
	return Limits{Concurrent: 64, ConcurrentSite: 16, ImportRows: 2_000_000, SecretParameters: []string{
		"token", "code", "key", "password", "passwd", "pwd", "secret", "signature", "sig", "auth", "authorization", "credential", "session", "sessionid", "sid", "jwt", "otp", "state", "ticket", "email"}}
}

var wordText = regexp.MustCompile(`^[a-z0-9_.\-]{1,40}$`)

func (l *Limits) check() string {
	words := []string{}
	for _, w := range l.SecretParameters {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" && !slices.Contains(words, w) {
			if !wordText.MatchString(w) {
				return "Parameters are letters, digits and . _ -"
			}
			words = append(words, w)
		}
	}
	l.SecretParameters = words
	switch {
	case l.Concurrent < 2 || l.Concurrent > 1024:
		return "Count 2 to 1,024 events at once"
	case l.ConcurrentSite < 1 || l.ConcurrentSite > l.Concurrent:
		return "One site's share is at least 1 and at most the whole number of events"
	case l.ImportRows < 1000 || l.ImportRows > 1_000_000_000:
		return "Keep 1,000 to 1,000,000,000 imported rows"
	case len(words) > 100:
		return "Name up to 100 parameters"
	}
	return ""
}

// arrived are the places a request takes before its site is known, and
// belongs those it takes for the site. One tenant with many sites does not
// get all of them.
func (l Limits) arrived(address string) []intake.Seat {
	return []intake.Seat{{Key: "", Most: l.Concurrent}, {Key: "a:" + intake.Network(address), Most: l.ConcurrentSite}}
}

func (l Limits) belongs(s Site) []intake.Seat {
	return []intake.Seat{{Key: "s:" + s.ID, Most: l.ConcurrentSite},
		{Key: "t:" + strconv.FormatInt(int64(s.tenant), 10), Most: max((l.Concurrent+1)/2, l.ConcurrentSite)}}
}

// importRows is how many imported rows a tenant may keep, and imported how
// many it does.
func (m *Module) importRows(ctx context.Context, id tenant.ID) int64 {
	if id != tenant.Platform && m.ImportLimit != nil {
		if most := m.ImportLimit(ctx, id); most != nil {
			return *most
		}
	}
	return m.Limits.Get(ctx).ImportRows
}

func imported(ctx context.Context, q querier, id int64) (n int64, err error) {
	err = q.QueryRow(ctx, `SELECT count(*) FROM web_analytics_imported WHERE tenant_id=$1 AND site_id IN (SELECT id FROM web_analytics_sites WHERE tenant_id=$1)`, id).Scan(&n)
	return
}
