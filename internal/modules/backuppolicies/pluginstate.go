package backuppolicies

import (
	"context"
	"slices"
)

// CoverageOf is the backup coverage of the given servers (every server
// when none), judged against the report's default limits, for plugins
// with host backups.read (plugin API 17). It names policies and when
// things were last copied and restore-tested; never what a copy holds,
// a repository's address or credentials, or keys.
func CoverageOf(ctx context.Context, m *Module, servers []string) (Coverage, error) {
	c, err := m.Coverage(ctx, 48, 30)
	if err != nil || len(servers) == 0 {
		return c, err
	}
	kept := []ServerCoverage{}
	totals := map[string]int{}
	for _, s := range c.Servers {
		if !slices.Contains(servers, s.ID) {
			continue
		}
		kept = append(kept, s)
		for _, r := range s.Resources {
			totals[r.Status]++
		}
	}
	c.Servers, c.Totals = kept, totals
	return c, nil
}
