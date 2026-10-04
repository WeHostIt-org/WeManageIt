package stacks

import (
	"context"
	"errors"
	"strings"
	"wemanageit/internal/modules/jobs"
)

func (m *Module) PrepareProcedure(ctx context.Context, id, action string) (jobs.Prepared, error) {
	if _, err := composeArgs(action); err != nil {
		return jobs.Prepared{}, err
	}
	var s Stack
	if err := m.DB.QueryRow(ctx, `SELECT id,environment_id,name,definition FROM stacks WHERE id=$1`, id).Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition); err != nil {
		return jobs.Prepared{}, errors.New("Stack not found")
	}
	definition, err := m.Vault.Open(s.Definition)
	if err != nil {
		return jobs.Prepared{}, errors.New("Could not decrypt stack")
	}
	e, c, err := m.Environments.Get(ctx, s.EnvironmentID)
	if err != nil {
		return jobs.Prepared{}, errors.New("Environment unavailable")
	}
	return jobs.Prepare("compose."+action, "compose:"+strings.TrimRight(e.Endpoint, "/")+":"+s.Name, s.Name+" · "+e.Name, execution{action, s.Name, definition, e, c})
}
