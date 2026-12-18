package iac

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"wemanageit/internal/modules/inventory"
)

// InventorySource gives the inventory each OpenTofu or Terraform
// environment and the resources its newest built-in state manages. A
// resource that is a cloud server carries the provider's instance ID, so
// it merges with the cloud server and the Server it runs; the environment
// provisions it. Only the resource's address, type, provider and ID are
// shown, never its attributes.
//
// The assets use the iac permission kind with the project's ID: they are
// read with Read infrastructure as code and changed with Manage
// infrastructure as code, both only by people the project's Access list
// shows it to. What state says about a resource is the repository's word,
// not the provider's: its identifiers are medium and weak, so they suggest
// a match with a cloud server and never merge one by themselves.
//
// The batch is complete only when no limit cut it, so a cut list never
// removes assets it left out.

// Limits of one collection.
const (
	maxInventoryEnvironments = 2000
	maxInventoryResources    = 20000
)

// resourceKey is a resource's inventory key: its address, or a hash of a
// long one, so keys stay short and distinct.
func resourceKey(env, address string) string {
	if len(address) <= 200 {
		return "iac-resource:" + env + ":" + address
	}
	sum := sha256.Sum256([]byte(address))
	return "iac-resource:" + env + ":#" + hex.EncodeToString(sum[:16])
}
func (m *Module) InventorySource() inventory.Source {
	return inventory.Source{Name: "iac", Collect: func(ctx context.Context) (inventory.Batch, error) {
		b := inventory.Batch{Complete: true}
		rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,p.name,p.id::text FROM iac_environments e JOIN iac_projects p ON p.id=e.project_id
 JOIN iac_runner_images i ON i.id=p.image_id WHERE e.tenant_id=$1 AND i.tool<>'ansible' ORDER BY lower(p.name),lower(e.name) LIMIT `+itoa(maxInventoryEnvironments+1), tenantArg(ctx))
		if err != nil {
			return b, err
		}
		envs := 0
		for rows.Next() {
			if envs++; envs > maxInventoryEnvironments {
				b.Complete = false
				break
			}
			var id, env, project, projectID string
			if err := rows.Scan(&id, &env, &project, &projectID); err != nil {
				rows.Close()
				return b, err
			}
			b.Assets = append(b.Assets, inventory.Asset{Key: "iac-environment:" + id, Kind: "iac-environment", Name: project + " / " + env, Ref: id,
				PermKind: "iac", PermID: projectID, Facts: map[string]any{"class": "iac.environment", "project": project, "projectId": projectID, "environment": env}})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return b, err
		}
		rows, err = m.DB.Query(ctx, `SELECT id,environment_id::text,project_id::text,address,type,provider,external_id,cloud,addresses FROM iac_resources WHERE tenant_id=$1 ORDER BY id LIMIT `+itoa(maxInventoryResources+1), tenantArg(ctx))
		if err != nil {
			return b, err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			if n++; n > maxInventoryResources {
				b.Complete = false
				break
			}
			var id int64
			var env, projectID, address, typ, provider, external, cloud string
			var addresses []string
			if err := rows.Scan(&id, &env, &projectID, &address, &typ, &provider, &external, &cloud, &addresses); err != nil {
				return b, err
			}
			key := resourceKey(env, address)
			a := inventory.Asset{Key: key, Kind: "iac-resource", Name: address, Ref: itoa(int(id)), PermKind: "iac", PermID: projectID, Scope: env,
				Facts: map[string]any{"class": "iac.resource", "type": typ, "provider": provider, "externalId": external}}
			if cloud != "" && external != "" {
				a.Identifiers = append(a.Identifiers, inventory.Identifier{Scheme: "cloud-instance:" + cloud, Value: external, Strength: 2, Trusted: true})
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
