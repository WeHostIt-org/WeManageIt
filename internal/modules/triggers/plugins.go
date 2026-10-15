package triggers

import (
	"context"
	"errors"
	"strings"
)

// Plugin triggers start an Action or Flow for an installed plugin's event,
// such as a new ticket or an accepted order. Config names the plugin, the
// event and optionally one of the plugin's connections; the plugins
// module pushes each recorded event here.

// FirePlugin starts every enabled trigger listening for a plugin's event
// on connection conn (the run gets event as its input). It returns how
// many started.
func (m *Module) FirePlugin(ctx context.Context, plugin, conn, event string, payload map[string]any) (int, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+from+` WHERE t.enabled AND t.kind='plugin' AND t.config->>'plugin'=$1 AND t.config->>'event'=$2
 AND COALESCE(t.config->>'connection','') IN ('',$3) ORDER BY t.name`, plugin, event, conn)
	if err != nil {
		return 0, err
	}
	var list []Trigger
	for rows.Next() {
		if t, err := scan(rows); err == nil {
			list = append(list, t)
		}
	}
	rows.Close()
	started := 0
	var failures []string
	for _, t := range list {
		if err := m.emit(ctx, t, payload); err != nil {
			m.status(ctx, t.ID, "error", err.Error())
			failures = append(failures, t.Name+": "+err.Error())
			continue
		}
		started++
	}
	if len(failures) > 0 {
		return started, errors.New(strings.Join(failures, "; "))
	}
	return started, nil
}
