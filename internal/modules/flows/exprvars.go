package flows

import "context"

// maxExprVars is the most Shared Values $vars holds.
const maxExprVars = 1000

// sharedVars are the non-secret Shared Values a run's expressions read as
// $vars: every one for an active instance administrator, else those the
// Flow's workspace allows. Secret values are never included.
func (m *Module) sharedVars(ctx context.Context, workspaceID, actorID string) map[string]any {
	out := map[string]any{}
	if m.DB == nil || m.Vault == nil {
		return out
	}
	names, err := m.varNames(ctx, workspaceID, actorID)
	if err != nil || len(names) == 0 {
		return out
	}
	rows, err := m.DB.Query(ctx, `SELECT name,value FROM stack_values WHERE NOT secret AND name=ANY($1)`, names)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name, sealed string
		if rows.Scan(&name, &sealed) != nil {
			continue
		}
		if v, err := m.Vault.Open(sealed); err == nil {
			out[name] = v
		}
	}
	return out
}

// varNames are the names of the non-secret Shared Values $vars may hold,
// sorted, without their values.
func (m *Module) varNames(ctx context.Context, workspaceID, actorID string) ([]string, error) {
	if inTenant(ctx) {
		// Shared Values are the platform's.
		return nil, nil
	}
	var admin bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND role='admin' AND status='active')`, actorID).Scan(&admin)
	rows, err := m.DB.Query(ctx, `SELECT name FROM stack_values WHERE NOT secret
 AND ($2 OR name=ANY(COALESCE((SELECT shared_values FROM workspaces WHERE id::text=$1),'{}'))) ORDER BY name LIMIT $3`, workspaceID, admin, maxExprVars)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var n string
		if err = rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}
