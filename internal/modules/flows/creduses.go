package flows

import (
	"context"
	"slices"
)

// CredentialUse is a Flow whose nodes use one of the asked Credentials:
// for the AI policy's Flows notice (docs/AI.md#flows).
type CredentialUse struct {
	FlowID, Name, SavedBy string
	// NodeTypes are the types of the nodes that use them.
	NodeTypes []string
}

// CredentialUses lists the Flows whose current graphs use any of ids.
// Definitions are sealed, so each graph is opened to look.
func (m *Module) CredentialUses(ctx context.Context, ids []string) ([]CredentialUse, error) {
	out := []CredentialUse{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,updated_by,definition FROM flows WHERE kind=$1 ORDER BY name`, KindGraph)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u CredentialUse
		var sealed string
		if err := rows.Scan(&u.FlowID, &u.Name, &u.SavedBy, &sealed); err != nil {
			return nil, err
		}
		g, err := m.openGraph(sealed)
		if err != nil {
			continue
		}
		for _, n := range g.Nodes {
			for _, c := range n.Credentials {
				if slices.Contains(ids, c) && !slices.Contains(u.NodeTypes, n.Type) {
					u.NodeTypes = append(u.NodeTypes, n.Type)
				}
			}
		}
		if len(u.NodeTypes) > 0 {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}
