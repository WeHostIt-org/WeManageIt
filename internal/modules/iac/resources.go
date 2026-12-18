package iac

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Resources IaC manages: every new version of an environment's built-in
// state indexes the managed resources in it (address, type, provider, the
// provider's ID and addresses), never any other attribute. The index links
// them to the inventory (an iac-resource asset per resource, provisioned by
// its environment, merged with the cloud server it is by the provider's
// ID), gives Cloud servers their Managed By IaC badge and lets Cloud tell
// which of its servers no IaC environment manages.
//
// Only built-in state is read: an environment whose state is kept in the
// repository's backend is not indexed.

// Resource is one managed resource of an environment's newest state.
type Resource struct {
	ID            int64  `json:"id"`
	ProjectID     string `json:"projectId"`
	Project       string `json:"project"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Address       string `json:"address"`
	Type          string `json:"type"`
	// Provider is the provider's source, such as hetznercloud/hcloud.
	Provider string `json:"provider"`
	// ExternalID is the provider's ID of the resource (its id attribute).
	ExternalID string `json:"externalId"`
	// Cloud is the Cloud provider whose servers this resource is, when it
	// is one (hetzner or digitalocean), so it is matched with them.
	Cloud     string    `json:"cloud,omitempty"`
	Addresses []string  `json:"addresses"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ManagedRef says which IaC environment manages a resource.
type ManagedRef struct {
	ProjectID     string `json:"projectId"`
	Project       string `json:"project"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Address       string `json:"address"`
}

const resourceSchema = `
CREATE TABLE IF NOT EXISTS iac_resources(id bigserial PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES iac_projects(id) ON DELETE CASCADE,environment_id uuid NOT NULL REFERENCES iac_environments(id) ON DELETE CASCADE,
 address text NOT NULL,type text NOT NULL,provider text NOT NULL DEFAULT '',external_id text NOT NULL DEFAULT '',cloud text NOT NULL DEFAULT '',
 addresses text[] NOT NULL DEFAULT '{}',state_version text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS iac_resources_environment ON iac_resources(environment_id);
CREATE INDEX IF NOT EXISTS iac_resources_external ON iac_resources(cloud,external_id) WHERE external_id<>'';
`

// maxResources bounds the resources indexed per environment.
const maxResources = 2000

// cloudTypes are the resource types that are servers of Core's Cloud
// providers. Plugins' clouds are not listed: they report their own
// resources to the inventory.
var cloudTypes = map[string]string{"hcloud_server": "hetzner", "digitalocean_droplet": "digitalocean"}

// addressAttributes are the attributes read as a resource's addresses.
var addressAttributes = []string{"ipv4_address", "ipv6_address", "ipv4_address_private", "public_ip", "private_ip", "ip_address", "access_ip_v4", "access_ip_v6"}

// stateResources reads the managed resources of a version 4 state file.
func stateResources(body []byte) []Resource {
	var s struct {
		Resources []struct {
			Mode      string `json:"mode"`
			Module    string `json:"module"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Provider  string `json:"provider"`
			Instances []struct {
				IndexKey   any                        `json:"index_key"`
				Attributes map[string]json.RawMessage `json:"attributes"`
				Sensitive  json.RawMessage            `json:"sensitive_attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if json.Unmarshal(body, &s) != nil {
		return nil
	}
	out := []Resource{}
	for _, r := range s.Resources {
		if r.Mode != "managed" {
			continue
		}
		base := r.Type + "." + r.Name
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for _, in := range r.Instances {
			if len(out) >= maxResources {
				return out
			}
			addr := base
			switch k := in.IndexKey.(type) {
			case float64:
				addr += "[" + strconv.FormatFloat(k, 'f', -1, 64) + "]"
			case string:
				addr += `["` + k + `"]`
			}
			sensitive := string(in.Sensitive)
			text := func(name string) string {
				// A value the state marks sensitive is never read.
				if strings.Contains(sensitive, `"`+name+`"`) {
					return ""
				}
				var v string
				if json.Unmarshal(in.Attributes[name], &v) != nil {
					var n json.Number
					if json.Unmarshal(in.Attributes[name], &n) != nil {
						return ""
					}
					v = n.String()
				}
				return clip(v, 200)
			}
			x := Resource{Address: clip(addr, 512), Type: clip(r.Type, 128), Provider: providerSource(r.Provider), ExternalID: text("id"), Cloud: cloudTypes[r.Type], Addresses: []string{}}
			for _, a := range addressAttributes {
				if v := text(a); v != "" && addressPattern.MatchString(strings.SplitN(v, "/", 2)[0]) {
					x.Addresses = append(x.Addresses, strings.SplitN(v, "/", 2)[0])
				}
			}
			out = append(out, x)
		}
	}
	return out
}

// providerSource reads provider["registry.opentofu.org/hetznercloud/hcloud"]
// as hetznercloud/hcloud.
func providerSource(p string) string {
	p = strings.TrimSuffix(strings.TrimPrefix(p, `provider["`), `"]`)
	if i := strings.Index(p, `"]`); i >= 0 {
		p = p[:i]
	}
	parts := strings.Split(p, "/")
	if len(parts) >= 2 {
		p = parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	return clip(p, 200)
}

// indexResources replaces an environment's indexed resources with those of
// a state version, in the transaction that stores it.
func indexResources(ctx context.Context, q execer, env, version string, body []byte) error {
	if _, err := q.Exec(ctx, `DELETE FROM iac_resources WHERE environment_id=$1`, env); err != nil {
		return err
	}
	list := stateResources(body)
	if len(list) == 0 {
		return nil
	}
	var addr, typ, prov, ext, cloud, ips []string
	for _, r := range list {
		addr, typ, prov, ext, cloud = append(addr, r.Address), append(typ, r.Type), append(prov, r.Provider), append(ext, r.ExternalID), append(cloud, r.Cloud)
		ips = append(ips, strings.Join(r.Addresses, ","))
	}
	_, err := q.Exec(ctx, `INSERT INTO iac_resources(project_id,environment_id,address,type,provider,external_id,cloud,addresses,state_version,tenant_id)
 SELECT e.project_id,e.id,x.a,x.t,x.p,x.i,x.c,CASE WHEN x.ips='' THEN '{}'::text[] ELSE string_to_array(x.ips,',') END,$8,e.tenant_id
 FROM iac_environments e, unnest($2::text[],$3::text[],$4::text[],$5::text[],$6::text[],$7::text[]) AS x(a,t,p,i,c,ips) WHERE e.id=$1`,
		env, addr, typ, prov, ext, cloud, ips, version)
	return err
}

const resourceColumns = `r.id,r.project_id::text,p.name,r.environment_id::text,e.name,r.address,r.type,r.provider,r.external_id,r.cloud,r.addresses,r.updated_at`

// resources lists the indexed resources of the projects the caller may
// see, filtered by environment, project, cloud provider and external IDs.
func (m *Module) resources(ctx context.Context, environment, project, cloud string, external []string, limit int) ([]Resource, error) {
	args := []any{tenantArg(ctx)}
	where := ``
	add := func(clause string, v any) {
		args = append(args, v)
		where += ` AND ` + strings.ReplaceAll(clause, "?", "$"+itoa(len(args)))
	}
	if environment != "" {
		add(`r.environment_id::text=?`, environment)
	}
	if project != "" {
		add(`r.project_id::text=?`, project)
	}
	if cloud != "" {
		add(`r.cloud=?`, cloud)
	}
	if external != nil {
		add(`r.external_id=ANY(?) AND r.external_id<>''`, external)
	}
	filter, fargs := m.visibleFilter(ctx, len(args)+1)
	args = append(args, fargs...)
	rows, err := m.DB.Query(ctx, `SELECT `+resourceColumns+` FROM iac_resources r JOIN iac_projects p ON p.id=r.project_id JOIN iac_environments e ON e.id=r.environment_id
 WHERE r.tenant_id=$1`+where+filter+` ORDER BY lower(p.name),lower(e.name),r.address LIMIT `+itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Resource{}
	for rows.Next() {
		var x Resource
		if err := rows.Scan(&x.ID, &x.ProjectID, &x.Project, &x.EnvironmentID, &x.Environment, &x.Address, &x.Type, &x.Provider, &x.ExternalID, &x.Cloud, &x.Addresses, &x.UpdatedAt); err != nil {
			return nil, err
		}
		if x.Addresses == nil {
			x.Addresses = []string{}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// listResources lists the resources IaC manages
// (GET /api/iac/resources?environment=&project=&cloud=).
func (m *Module) listResources(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	for _, k := range []string{"environment", "project"} {
		if v := q.Get(k); v != "" && !uuidPattern.MatchString(v) {
			platform.Error(w, 400, "Choose a "+k+" from the list")
			return
		}
	}
	list, err := m.resources(r.Context(), q.Get("environment"), q.Get("project"), q.Get("cloud"), nil, 2000)
	if err != nil {
		platform.Error(w, 500, "Could not load the resources")
		return
	}
	platform.JSON(w, 200, list)
}

// Managed says which of a Cloud provider's servers (by the provider's ID)
// an IaC environment the caller may see manages. Hidden projects look
// unmanaged.
func (m *Module) Managed(ctx context.Context, cloud string, externalIDs []string) map[string]ManagedRef {
	out := map[string]ManagedRef{}
	if cloud == "" || len(externalIDs) == 0 {
		return out
	}
	list, err := m.resources(ctx, "", "", cloud, externalIDs, 5000)
	if err != nil {
		return out
	}
	for _, x := range list {
		out[x.ExternalID] = ManagedRef{ProjectID: x.ProjectID, Project: x.Project, EnvironmentID: x.EnvironmentID, Environment: x.Environment, Address: x.Address}
	}
	return out
}

// wmiTags is the value of the wmi_tags variable every Terraform or OpenTofu
// run gets (as TF_VAR_wmi_tags, an HCL map), for modules that declare it
// and tag what they make with it: the resources then name the project and
// environment that manage them, even outside WeManageIt's index.
func wmiTags(project, environment string) string {
	return `{ wmi_managed = "iac", wmi_project = "` + project + `", wmi_environment = "` + environment + `" }`
}

// Members lists the provider's server IDs an environment's newest built-in
// state holds, for a Cloud pool scaled through IaC. Cloud's autoscaler
// reads them for the pool an administrator tied to the environment.
func (m *Module) Members(ctx context.Context, environmentID, cloud string) []string {
	rows, err := m.DB.Query(ctx, `SELECT external_id FROM iac_resources WHERE environment_id::text=$1 AND cloud=$2 AND external_id<>'' ORDER BY external_id LIMIT `+itoa(maxResources), environmentID, cloud)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}
