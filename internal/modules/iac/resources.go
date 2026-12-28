package iac

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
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
// ID), gives Cloud servers their Managed by IaC badge and lets Cloud tell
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
ALTER TABLE iac_environments ADD COLUMN IF NOT EXISTS indexed_version text NOT NULL DEFAULT '';
`

// maxResources bounds the resources indexed per environment.
const maxResources = 2000

// cloudTypes are the resource types that are servers of Core's Cloud
// providers. Plugins' clouds are not listed: they report their own
// resources to the inventory.
var cloudTypes = map[string]string{"hcloud_server": "hetzner", "digitalocean_droplet": "digitalocean"}

// externalTypes are the resource types whose provider ID is kept: cloud
// servers, volumes, addresses and load balancers, whose IDs are the
// provider's own. Other resources' id attributes (random_*, local files,
// generated names and keys) can hold anything, and are never stored.
var externalTypes = map[string]bool{
	"hcloud_server": true, "hcloud_volume": true, "hcloud_primary_ip": true, "hcloud_floating_ip": true, "hcloud_load_balancer": true, "hcloud_network": true,
	"digitalocean_droplet": true, "digitalocean_volume": true, "digitalocean_reserved_ip": true, "digitalocean_loadbalancer": true, "digitalocean_vpc": true,
	"aws_instance": true, "aws_ebs_volume": true, "aws_eip": true, "google_compute_instance": true, "google_compute_disk": true,
	"azurerm_linux_virtual_machine": true, "azurerm_windows_virtual_machine": true, "proxmox_vm_qemu": true, "proxmox_lxc": true,
}

// maxAddress bounds a resource's address; a longer one keeps its start and
// a hash of the whole, so two long addresses never index as one.
const maxAddress = 512

// resourceAddress is a resource's address as indexed.
func resourceAddress(addr string) string {
	addr = clipLine(addr, 1<<16)
	if len(addr) <= maxAddress {
		return addr
	}
	sum := sha256.Sum256([]byte(addr))
	return cutText(addr, maxAddress-18) + "#" + hex.EncodeToString(sum[:8])
}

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
				return clipLine(v, 200)
			}
			x := Resource{Address: resourceAddress(addr), Type: clipLine(r.Type, 128), Provider: providerSource(r.Provider), Cloud: cloudTypes[r.Type], Addresses: []string{}}
			if externalTypes[r.Type] {
				x.ExternalID = text("id")
			}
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
	return clipLine(p, 200)
}

// indexResources replaces an environment's indexed resources with those of
// a state version, and records which version is indexed.
func indexResources(ctx context.Context, q execer, env, version string, body []byte) error {
	if _, err := q.Exec(ctx, `DELETE FROM iac_resources WHERE environment_id=$1`, env); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE iac_environments SET indexed_version=$2 WHERE id=$1`, env, version); err != nil {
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
// an IaC environment manages, for a caller who holds Read infrastructure
// as code and sees the project; to anyone else every server looks
// unmanaged. Cloud also checks the server's own labels name the
// environment (wmi_environment_id) before it shows the badge.
func (m *Module) Managed(ctx context.Context, cloud string, externalIDs []string) map[string]ManagedRef {
	out := map[string]ManagedRef{}
	if cloud == "" || len(externalIDs) == 0 || !m.holds(ctx, caller(ctx), "iac.read") {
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

// Readable says whether the caller may see an environment's project: Read
// infrastructure as code and the project's Access list. Cloud shows a
// pool's IaC target only to them.
func (m *Module) Readable(ctx context.Context, envID string) bool {
	if !uuidPattern.MatchString(envID) || !m.holds(ctx, caller(ctx), "iac.read") {
		return false
	}
	_, _, err := m.environment(ctx, envID)
	return err == nil
}

// labelValue makes a value usable as a cloud label or tag value: lower
// case letters, digits, dots, dashes and underscores, at most 63.
func labelValue(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b = append(b, byte(r))
		case r == ' ' || r == '/':
			b = append(b, '_')
		}
	}
	return cutText(strings.Trim(string(b), "._-"), 63)
}

// wmiTags is the value of the wmi_tags variable every Terraform or OpenTofu
// run gets (as TF_VAR_wmi_tags, an HCL map), for modules that declare it
// and label what they make with it. Cloud counts a server as the
// environment's only when its labels carry wmi_environment_id. Values are
// label-safe; wmi_tags is not part of the plan's fingerprint.
func wmiTags(projectName, environmentName, environmentID string) string {
	return `{ wmi_managed = "iac", wmi_project = "` + labelValue(projectName) + `", wmi_environment = "` + labelValue(environmentName) +
		`", wmi_environment_id = "` + labelValue(environmentID) + `" }`
}

// Members lists the provider's server IDs an environment's built-in state
// holds, for a Cloud pool scaled through IaC, and whether the index is the
// environment's newest built-in state version: a pool never decides on an
// index that is missing or behind.
func (m *Module) Members(ctx context.Context, environmentID, cloud string) ([]string, bool) {
	var indexed bool
	if m.DB.QueryRow(ctx, `SELECT e.backend='builtin' AND e.indexed_version<>'' AND e.indexed_version=COALESCE((SELECT v.id::text FROM iac_state_versions v
 WHERE v.environment_id=e.id ORDER BY v.created_at DESC,v.serial DESC LIMIT 1),'') FROM iac_environments e WHERE e.id::text=$1`, environmentID).Scan(&indexed) != nil || !indexed {
		return nil, false
	}
	rows, err := m.DB.Query(ctx, `SELECT external_id FROM iac_resources WHERE environment_id::text=$1 AND cloud=$2 AND external_id<>'' ORDER BY external_id LIMIT `+itoa(maxResources), environmentID, cloud)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			return nil, false
		}
		out = append(out, id)
	}
	return out, rows.Err() == nil
}

// indexBestEffort indexes a new state version without ever failing the
// write that stores it: the state is what matters after a real apply. In
// a transaction the index is written under a savepoint and rolled back
// alone when it fails; the environment then shows as not indexed (a pool
// waits) until the next version, or the back-fill at start, indexes it.
func indexBestEffort(ctx context.Context, q execer, env, version string, body []byte) {
	if _, err := q.Exec(ctx, `SAVEPOINT iac_index`); err != nil {
		// Not in a transaction: each statement stands alone.
		if err := indexResources(ctx, q, env, version, body); err != nil {
			log.Printf("iac: indexing state version %s of environment %s failed", version, env)
		}
		return
	}
	if err := indexResources(ctx, q, env, version, body); err != nil {
		log.Printf("iac: indexing state version %s of environment %s failed", version, env)
		_, _ = q.Exec(ctx, `ROLLBACK TO SAVEPOINT iac_index`)
	}
	_, _ = q.Exec(ctx, `RELEASE SAVEPOINT iac_index`)
}

// backfillResources indexes, at start, the newest built-in state version of
// environments whose index is missing or behind (versions stored before
// indexing existed, or whose indexing failed): at most 200 at a time.
func (m *Module) backfillResources(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,v.id::text,v.state FROM iac_environments e
 JOIN LATERAL (SELECT id,state FROM iac_state_versions WHERE environment_id=e.id ORDER BY created_at DESC,serial DESC LIMIT 1) v ON true
 WHERE e.backend='builtin' AND e.indexed_version<>v.id::text ORDER BY e.id LIMIT 200`)
	if err != nil {
		return
	}
	type pending struct{ env, version, sealed string }
	var list []pending
	for rows.Next() {
		var x pending
		if rows.Scan(&x.env, &x.version, &x.sealed) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		body, err := m.openState(x.version, x.sealed)
		if err != nil {
			continue
		}
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			return
		}
		indexBestEffort(ctx, tx, x.env, x.version, body)
		_ = tx.Commit(ctx)
	}
}
