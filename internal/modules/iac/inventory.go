package iac

import (
	"context"

	"wemanageit/internal/modules/inventory"
)

// InventorySource gives the inventory each OpenTofu or Terraform
// environment and the resources its newest built-in state manages. A
// resource that is a cloud server carries the provider's instance ID, so
// it merges with the cloud server and the Server it runs; the environment
// provisions it. Only the resource's address, type, provider and ID are
// shown, never its attributes. The assets are read with Infrastructure
// Administration, as IaC itself is.
func (m *Module) InventorySource() inventory.Source {
	return inventory.Source{Name: "iac", Collect: func(ctx context.Context) (inventory.Batch, error) {
		b := inventory.Batch{Complete: true}
		rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,p.name,p.id::text FROM iac_environments e JOIN iac_projects p ON p.id=e.project_id
 JOIN iac_runner_images i ON i.id=p.image_id WHERE e.tenant_id=$1 AND i.tool<>'ansible' ORDER BY lower(p.name),lower(e.name) LIMIT 2000`, tenantArg(ctx))
		if err != nil {
			return b, err
		}
		for rows.Next() {
			var id, env, project, projectID string
			if err := rows.Scan(&id, &env, &project, &projectID); err != nil {
				rows.Close()
				return b, err
			}
			b.Assets = append(b.Assets, inventory.Asset{Key: "iac-environment:" + id, Kind: "iac-environment", Name: project + " / " + env, Ref: id,
				PermKind: "infrastructure", Facts: map[string]any{"class": "iac.environment", "project": project, "projectId": projectID, "environment": env}})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return b, err
		}
		rows, err = m.DB.Query(ctx, `SELECT id,environment_id::text,address,type,provider,external_id,cloud,addresses FROM iac_resources WHERE tenant_id=$1 ORDER BY id LIMIT 20000`, tenantArg(ctx))
		if err != nil {
			return b, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var env, address, typ, provider, external, cloud string
			var addresses []string
			if err := rows.Scan(&id, &env, &address, &typ, &provider, &external, &cloud, &addresses); err != nil {
				return b, err
			}
			key := "iac-resource:" + env + ":" + address
			a := inventory.Asset{Key: key, Kind: "iac-resource", Name: address, Ref: itoa(int(id)), PermKind: "infrastructure", Scope: env,
				Facts: map[string]any{"class": "iac.resource", "type": typ, "provider": provider, "externalId": external}}
			if cloud != "" && external != "" {
				a.Identifiers = append(a.Identifiers, inventory.Identifier{Scheme: "cloud-instance:" + cloud, Value: external, Strength: 3, Trusted: true})
			}
			for _, ip := range addresses {
				a.Identifiers = append(a.Identifiers, inventory.Identifier{Scheme: "ip", Value: ip, Strength: 1, Trusted: true})
			}
			b.Assets = append(b.Assets, a)
			b.Edges = append(b.Edges, inventory.Edge{From: "iac-environment:" + env, To: key, Type: inventory.Provisions, Via: "iac", Rule: "iac.state"})
		}
		return b, rows.Err()
	}}
}
