package pangolin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
)

const inventorySchema = `
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS synced_at timestamptz;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS sync_error text NOT NULL DEFAULT '';
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS ownership_conflicts jsonb NOT NULL DEFAULT '[]';
CREATE TABLE IF NOT EXISTS pangolin_objects(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,kind text NOT NULL,external_id text NOT NULL,
 nice_id text NOT NULL DEFAULT '',name text NOT NULL DEFAULT '',data jsonb NOT NULL,synced_at timestamptz NOT NULL,PRIMARY KEY(connection_id,kind,external_id));
CREATE TABLE IF NOT EXISTS pangolin_site_links(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,site_id text NOT NULL,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,linked_by text NOT NULL DEFAULT '',linked_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connection_id,site_id));
CREATE TABLE IF NOT EXISTS pangolin_target_links(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,target_id text NOT NULL,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,kind text NOT NULL,resource text NOT NULL,linked_by text NOT NULL DEFAULT '',linked_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(connection_id,target_id));
CREATE TABLE IF NOT EXISTS pangolin_mappings(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,object_kind text NOT NULL,object_id text NOT NULL,
 resource_id text NOT NULL DEFAULT '',site_id text NOT NULL DEFAULT '',state text NOT NULL,environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,kind text NOT NULL DEFAULT '',
 resource text NOT NULL DEFAULT '',via text NOT NULL DEFAULT '',candidates jsonb NOT NULL DEFAULT '[]',reason text NOT NULL DEFAULT '',evaluated_at timestamptz NOT NULL,
 PRIMARY KEY(connection_id,object_kind,object_id));`

// Container is what the mapping needs to know of a container: its names,
// Compose service, addresses and ports.
type Container struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	Project string `json:"project"`
	Image   string `json:"image"`
	ImageID string `json:"imageId"`
	State   string `json:"state"`
	// IPs are its addresses on Docker networks.
	IPs []string `json:"ips"`
	// Networks are the Docker networks it is on.
	Networks []string `json:"networks"`
	// Labels are its pangolin.* labels, which Pangolin's connector reads
	// as blueprint definitions.
	Labels map[string]string `json:"labels,omitempty"`
	// Health is its Docker health check status: healthy, unhealthy or
	// starting, empty without a health check.
	Health string `json:"health,omitempty"`
	Ports  []Port `json:"ports"`
}

// Port is a container port, published on the host when Public is set.
type Port struct {
	Private  int    `json:"private"`
	Public   int    `json:"public"`
	Protocol string `json:"protocol"`
}

// Site is a Pangolin site as imported.
type Site struct {
	SiteID      int    `json:"siteId"`
	NiceID      string `json:"niceId"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Online      bool   `json:"online"`
	Address     string `json:"address"`
	NewtVersion string `json:"newtVersion"`
	Status      string `json:"status"`
}

// Resource is a public resource: an HTTP site on a domain, or a raw TCP or
// UDP port on Pangolin's proxy, and how access to it is controlled.
type Resource struct {
	ResourceID   int      `json:"resourceId"`
	NiceID       string   `json:"niceId"`
	Name         string   `json:"name"`
	Mode         string   `json:"mode"`
	HTTP         *bool    `json:"http"`
	Protocol     string   `json:"protocol"`
	FullDomain   *string  `json:"fullDomain"`
	DomainID     *string  `json:"domainId"`
	ProxyPort    *int     `json:"proxyPort"`
	SSL          bool     `json:"ssl"`
	SSO          bool     `json:"sso"`
	BlockAccess  bool     `json:"blockAccess"`
	Enabled      bool     `json:"enabled"`
	PasswordID   *int     `json:"passwordId"`
	PincodeID    *int     `json:"pincodeId"`
	Whitelist    bool     `json:"whitelist"`
	HeaderAuthID *int     `json:"headerAuthId"`
	Health       *string  `json:"health"`
	Targets      []Target `json:"targets"`
}

// Target is where a resource's traffic goes: an address and port reached
// from a site.
type Target struct {
	TargetID     int     `json:"targetId"`
	ResourceID   int     `json:"resourceId"`
	SiteID       int     `json:"siteId"`
	IP           string  `json:"ip"`
	Port         int     `json:"port"`
	Mode         *string `json:"mode"`
	Method       *string `json:"method"`
	Enabled      bool    `json:"enabled"`
	HealthStatus *string `json:"healthStatus"`
	HCEnabled    *bool   `json:"hcEnabled"`
}

// PrivateResource is a host or network reachable through a site by
// Pangolin clients.
type PrivateResource struct {
	SiteResourceID int     `json:"siteResourceId"`
	SiteID         int     `json:"siteId"`
	NiceID         string  `json:"niceId"`
	Name           string  `json:"name"`
	Mode           string  `json:"mode"`
	Destination    string  `json:"destination"`
	Alias          *string `json:"alias"`
	TCPPorts       string  `json:"tcpPortRangeString"`
	UDPPorts       string  `json:"udpPortRangeString"`
	Enabled        *bool   `json:"enabled"`
}

// Role is an organization role resources can be limited to.
type Role struct {
	RoleID  int    `json:"roleId"`
	Name    string `json:"name"`
	IsAdmin bool   `json:"isAdmin"`
}

// Domain is a domain the organization publishes on.
type Domain struct {
	DomainID   string `json:"domainId"`
	BaseDomain string `json:"baseDomain"`
	Verified   bool   `json:"verified"`
	Type       string `json:"type"`
}

// Kind of a resource: http, tcp or udp. Older releases say http/protocol.
func (r Resource) Kind() string {
	switch {
	case r.Mode != "":
		return r.Mode
	case r.HTTP != nil && *r.HTTP:
		return "http"
	case r.Protocol != "":
		return r.Protocol
	}
	return "http"
}

// Authentication describes what Pangolin asks of a visitor. Raw TCP and
// UDP resources have no Pangolin authentication at all.
func (r Resource) Authentication() []string {
	if r.Kind() == "tcp" || r.Kind() == "udp" {
		return []string{}
	}
	out := []string{}
	if r.SSO {
		out = append(out, "Pangolin sign-in")
	}
	if r.PasswordID != nil {
		out = append(out, "password")
	}
	if r.PincodeID != nil {
		out = append(out, "PIN code")
	}
	if r.Whitelist {
		out = append(out, "email allow list")
	}
	if r.HeaderAuthID != nil {
		out = append(out, "header authentication")
	}
	return out
}

// Address is where a resource is reached publicly.
func (r Resource) Address() string {
	if r.FullDomain != nil && *r.FullDomain != "" {
		return *r.FullDomain
	}
	if r.ProxyPort != nil {
		return fmt.Sprintf("%s port %d", strings.ToUpper(r.Kind()), *r.ProxyPort)
	}
	return ""
}

// Inventory is what a connection last imported, with each target's
// mapping to a workload.
type Inventory struct {
	SyncedAt  *time.Time     `json:"syncedAt"`
	Stale     bool           `json:"stale"`
	Error     string         `json:"error"`
	Sites     []SiteView     `json:"sites"`
	Resources []ResourceView `json:"resources"`
	Private   []PrivateView  `json:"private"`
	Domains   []Domain       `json:"domains"`
	Roles     []Role         `json:"roles"`
	Summary   map[string]int `json:"summary"`
	// Conflicts are objects two configuration owners claim.
	Conflicts []string `json:"conflicts"`
}

type SiteView struct {
	Site
	EnvironmentID   string `json:"environmentId"`
	EnvironmentName string `json:"environmentName"`
}

type ResourceView struct {
	Resource
	Authentication []string  `json:"authentication"`
	Address        string    `json:"address"`
	Mappings       []Mapping `json:"mappings"`
	// ManagedBy names the configuration owner WeManageIt knows of: its own
	// publishing, a blueprint in a resource sync, or Compose labels.
	ManagedBy string `json:"managedBy"`
	// ContainedBy is the vulnerability mitigation restricting it, if any.
	ContainedBy string `json:"containedBy"`
}

type PrivateView struct {
	PrivateResource
	Mapping Mapping `json:"mapping"`
}

// Mapping is how an object maps to a workload: linked (an administrator
// chose it), matched (one workload fits), ambiguous (several do) or
// unmapped, with why.
type Mapping struct {
	ObjectKind      string      `json:"objectKind"`
	ObjectID        string      `json:"objectId"`
	SiteID          string      `json:"siteId"`
	State           string      `json:"state"`
	EnvironmentID   string      `json:"environmentId"`
	EnvironmentName string      `json:"environmentName"`
	Kind            string      `json:"kind"`
	Resource        string      `json:"resource"`
	Via             string      `json:"via"`
	Candidates      []Candidate `json:"candidates"`
	Reason          string      `json:"reason"`
	EvaluatedAt     time.Time   `json:"evaluatedAt"`
	Target          *Target     `json:"target,omitempty"`
}

// Candidate is a workload a target could be.
type Candidate struct {
	Kind     string `json:"kind"`
	Resource string `json:"resource"`
	Via      string `json:"via"`
}

// StaleAfter is how old an import may be before its evidence is stale.
const StaleAfter = 30 * time.Minute

// page reads every page of a list.
func (c *Client) list(ctx context.Context, path, key string, paged string, into any) error {
	all := []json.RawMessage{}
	for page := 1; page <= 50; page++ {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		q := fmt.Sprintf("%spageSize=1000&page=%d", sep, page)
		if paged == "offset" {
			q = fmt.Sprintf("%slimit=1000&offset=%d", sep, (page-1)*1000)
		}
		var data map[string]json.RawMessage
		if err := c.Get(ctx, path+q, &data); err != nil {
			return err
		}
		var items []json.RawMessage
		if raw := data[key]; raw != nil {
			if err := json.Unmarshal(raw, &items); err != nil {
				return fmt.Errorf("Pangolin's %s list did not have the expected fields", key)
			}
		}
		all = append(all, items...)
		var pagination struct {
			Total int `json:"total"`
		}
		_ = json.Unmarshal(data["pagination"], &pagination)
		if len(items) < 1000 || len(all) >= pagination.Total {
			break
		}
	}
	raw, _ := json.Marshal(all)
	return json.Unmarshal(raw, into)
}

// Fetch reads the organization's sites, public resources and their
// targets, private resources and domains.
func (c *Client) Fetch(ctx context.Context, conn Connection, p Profile) (sites []Site, resources []Resource, private []PrivateResource, domains []Domain, roles []Role, err error) {
	org := "/org/" + url.PathEscape(conn.OrgID)
	if err = c.list(ctx, org+"/sites", "sites", "page", &sites); err != nil {
		return
	}
	if err = c.list(ctx, org+"/"+p.Resources()+"s", "resources", "page", &resources); err != nil {
		return
	}
	for i := range resources {
		// The resource list carries a summary of its targets; the target
		// list has their sites and modes.
		var targets []Target
		if err = c.list(ctx, fmt.Sprintf("/%s/%d/targets", p.Resources(), resources[i].ResourceID), "targets", "offset", &targets); err != nil {
			return
		}
		for j := range targets {
			targets[j].ResourceID = resources[i].ResourceID
		}
		resources[i].Targets = targets
	}
	if p.Require("privateResources", "") == nil {
		if err = c.list(ctx, org+"/private-resources", "siteResources", "page", &private); err != nil && !isStatus(err, 403) && !isStatus(err, 404) {
			return
		}
	}
	if err = c.list(ctx, org+"/domains", "domains", "offset", &domains); err != nil {
		return
	}
	// Roles are for choosing access; a key that may not read them still
	// imports everything else.
	if rerr := c.list(ctx, org+"/roles", "roles", "offset", &roles); rerr != nil && !isStatus(rerr, 403) && !isStatus(rerr, 404) {
		err = rerr
	}
	return
}

// Sync imports a connection's inventory and maps its targets to workloads.
func (m *Module) Sync(ctx context.Context, id string) (Inventory, error) {
	c, conn, err := m.Connect(ctx, id)
	if err != nil {
		return Inventory{}, err
	}
	err = m.sync(ctx, c, conn)
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_connections SET sync_error=$2 WHERE id::text=$1`, id, err.Error())
		return Inventory{}, err
	}
	return m.Inventory(ctx, id)
}

func (m *Module) sync(ctx context.Context, c *Client, conn Connection) error {
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	sites, resources, private, domains, roles, err := c.Fetch(ctx, conn, p)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM pangolin_objects WHERE connection_id=$1`, conn.ID); err != nil {
		return err
	}
	put := func(kind string, id int, niceID, name string, v any) error {
		raw, _ := json.Marshal(v)
		_, err := tx.Exec(ctx, `INSERT INTO pangolin_objects(connection_id,kind,external_id,nice_id,name,data,synced_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, conn.ID, kind, strconv.Itoa(id), niceID, name, raw, now)
		return err
	}
	for _, s := range sites {
		if err = put("site", s.SiteID, s.NiceID, s.Name, s); err != nil {
			return err
		}
	}
	for _, r := range resources {
		if err = put("resource", r.ResourceID, r.NiceID, r.Name, r); err != nil {
			return err
		}
	}
	for _, r := range private {
		if err = put("private", r.SiteResourceID, r.NiceID, r.Name, r); err != nil {
			return err
		}
	}
	for _, r := range roles {
		if err = put("role", r.RoleID, "", r.Name, r); err != nil {
			return err
		}
	}
	for _, d := range domains {
		raw, _ := json.Marshal(d)
		if _, err = tx.Exec(ctx, `INSERT INTO pangolin_objects(connection_id,kind,external_id,name,data,synced_at) VALUES($1,'domain',$2,$3,$4,$5)`, conn.ID, d.DomainID, d.BaseDomain, raw, now); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE pangolin_connections SET synced_at=$2,sync_error='' WHERE id::text=$1`, conn.ID, now); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if err = m.Map(ctx, conn.ID); err != nil {
		return err
	}
	// Health changes since the last import become events and alerts.
	return m.health(ctx, conn)
}

// Map matches each target and private resource to a workload in the
// environment its site is linked to. An administrator's link wins; one
// fitting workload is a match; several are ambiguous; none is unmapped.
// Nothing is guessed across environments.
func (m *Module) Map(ctx context.Context, connectionID string) error {
	siteEnv := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT site_id,environment_id::text FROM pangolin_site_links WHERE connection_id::text=$1`, connectionID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var site, env string
		if rows.Scan(&site, &env) == nil {
			siteEnv[site] = env
		}
	}
	rows.Close()
	type link struct{ env, kind, resource string }
	explicit := map[string]link{}
	rows, err = m.DB.Query(ctx, `SELECT target_id,environment_id::text,kind,resource FROM pangolin_target_links WHERE connection_id::text=$1`, connectionID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var l link
		if rows.Scan(&id, &l.env, &l.kind, &l.resource) == nil {
			explicit[id] = l
		}
	}
	rows.Close()
	containers := map[string][]Container{}
	containerErr := map[string]string{}
	inventory := func(env string) []Container {
		if list, seen := containers[env]; seen {
			return list
		}
		list := []Container{}
		if m.Containers == nil {
			containerErr[env] = "Container inventory is unavailable"
		} else if got, err := m.Containers(ctx, env); err != nil {
			containerErr[env] = "Could not read the server's containers: " + err.Error()
		} else {
			list = got
		}
		containers[env] = list
		return list
	}
	now := time.Now().UTC()
	resources, err := m.objects(ctx, connectionID, "resource")
	if err != nil {
		return err
	}
	privates, err := m.objects(ctx, connectionID, "private")
	if err != nil {
		return err
	}
	batch := []Mapping{}
	for _, raw := range resources {
		var r Resource
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		for _, t := range r.Targets {
			mp := Mapping{ObjectKind: "target", ObjectID: strconv.Itoa(t.TargetID), SiteID: strconv.Itoa(t.SiteID), Candidates: []Candidate{}, EvaluatedAt: now}
			env := siteEnv[mp.SiteID]
			if l, has := explicit[mp.ObjectID]; has {
				mp.State, mp.EnvironmentID, mp.Kind, mp.Resource, mp.Via, mp.Reason = "linked", l.env, l.kind, l.resource, "administrator", "Linked by an administrator"
			} else if env == "" {
				mp.State, mp.Reason = "unmapped", "Its site is not linked to a server"
			} else {
				mp.EnvironmentID = env
				candidates := match(inventory(env), t.IP, t.Port)
				switch {
				case containerErr[env] != "":
					mp.State, mp.Reason = "unmapped", containerErr[env]
				case len(candidates) == 1:
					mp.State, mp.Kind, mp.Resource, mp.Via, mp.Reason = "matched", candidates[0].Kind, candidates[0].Resource, candidates[0].Via, "One workload fits "+t.IP+":"+strconv.Itoa(t.Port)
				case len(candidates) > 1:
					mp.State, mp.Candidates, mp.Reason = "ambiguous", candidates, fmt.Sprintf("%d workloads fit %s:%d; link the right one", len(candidates), t.IP, t.Port)
				default:
					mp.State, mp.Reason = "unmapped", "No container on the server fits "+t.IP+":"+strconv.Itoa(t.Port)
				}
			}
			mp.Target = &Target{}
			*mp.Target = t
			batch = append(batch, mp)
		}
	}
	for _, raw := range privates {
		var p PrivateResource
		if json.Unmarshal(raw, &p) != nil {
			continue
		}
		mp := Mapping{ObjectKind: "private", ObjectID: strconv.Itoa(p.SiteResourceID), SiteID: strconv.Itoa(p.SiteID), Candidates: []Candidate{}, EvaluatedAt: now}
		env := siteEnv[mp.SiteID]
		switch {
		case env == "":
			mp.State, mp.Reason = "unmapped", "Its site is not linked to a server"
		case p.Mode == "cidr":
			mp.State, mp.EnvironmentID, mp.Kind, mp.Resource, mp.Reason = "matched", env, "network", p.Destination, "A network range reached through the site"
		default:
			mp.EnvironmentID = env
			candidates := match(inventory(env), p.Destination, 0)
			switch {
			case len(candidates) == 1:
				mp.State, mp.Kind, mp.Resource, mp.Via, mp.Reason = "matched", candidates[0].Kind, candidates[0].Resource, candidates[0].Via, "One workload fits "+p.Destination
			case len(candidates) > 1:
				mp.State, mp.Candidates, mp.Reason = "ambiguous", candidates, fmt.Sprintf("%d workloads fit %s", len(candidates), p.Destination)
			case isHostAddress(p.Destination):
				mp.State, mp.Kind, mp.Resource, mp.Via, mp.Reason = "matched", "host", "", "host address", "The server itself"
			default:
				mp.State, mp.Reason = "unmapped", "No container on the server is "+p.Destination
			}
		}
		batch = append(batch, mp)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM pangolin_mappings WHERE connection_id::text=$1`, connectionID); err != nil {
		return err
	}
	for _, mp := range batch {
		candidates, _ := json.Marshal(mp.Candidates)
		resourceID := ""
		if mp.Target != nil {
			resourceID = strconv.Itoa(mp.Target.ResourceID)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO pangolin_mappings(connection_id,object_kind,object_id,resource_id,site_id,state,environment_id,kind,resource,via,candidates,reason,evaluated_at)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10,$11,$12,$13)`, connectionID, mp.ObjectKind, mp.ObjectID, resourceID, mp.SiteID, mp.State, mp.EnvironmentID, mp.Kind, mp.Resource, mp.Via, candidates, mp.Reason, mp.EvaluatedAt); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	// Compose labels on linked servers are a configuration owner too.
	envs := []string{}
	for _, env := range siteEnv {
		if !slices.Contains(envs, env) {
			envs = append(envs, env)
		}
	}
	sort.Strings(envs)
	conflicts, err := m.claimLabels(ctx, connectionID, inventory, envs)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(conflicts)
	if _, err = m.DB.Exec(ctx, `UPDATE pangolin_connections SET ownership_conflicts=$2 WHERE id::text=$1`, connectionID, raw); err != nil {
		return err
	}
	m.changed(ctx)
	return nil
}

func isHostAddress(ip string) bool {
	switch strings.ToLower(ip) {
	case "localhost", "127.0.0.1", "::1", "host.docker.internal", "172.17.0.1":
		return true
	}
	return false
}

// match finds the workloads an address and port can be on one server: a
// container or Compose service by name, a container's network address, or
// a port the host publishes. Replicas of one Compose service are the
// service. Port 0 matches any port.
func match(list []Container, ip string, port int) []Candidate {
	ip = strings.ToLower(strings.TrimSpace(ip))
	out := []Candidate{}
	add := func(c Candidate) {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	exposes := func(c Container) bool {
		if port == 0 || len(c.Ports) == 0 {
			// Unpublished ports are not listed; the name or address fits.
			return true
		}
		for _, p := range c.Ports {
			if p.Private == port {
				return true
			}
		}
		return false
	}
	services := map[string][]Container{}
	for _, c := range list {
		if c.State != "running" {
			continue
		}
		switch {
		case strings.ToLower(c.Name) == ip && exposes(c):
			add(Candidate{"container", c.Name, "container name"})
		case c.Service != "" && strings.ToLower(c.Service) == ip && exposes(c):
			services[c.Project+"/"+c.Service] = append(services[c.Project+"/"+c.Service], c)
		case slices.Contains(c.IPs, ip) && exposes(c):
			add(Candidate{"container", c.Name, "container address"})
		case isHostAddress(ip):
			for _, p := range c.Ports {
				if p.Public == port && port != 0 {
					add(Candidate{"container", c.Name, fmt.Sprintf("published port %d", port)})
				}
			}
		}
	}
	keys := make([]string, 0, len(services))
	for k := range services {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(Candidate{"service", k, "Compose service name"})
	}
	return out
}

func (m *Module) objects(ctx context.Context, connectionID, kind string) ([][]byte, error) {
	rows, err := m.DB.Query(ctx, `SELECT data FROM pangolin_objects WHERE connection_id::text=$1 AND kind=$2 ORDER BY name,external_id`, connectionID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := [][]byte{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, rows.Err()
}

// Inventory reads a connection's last import and mappings.
func (m *Module) Inventory(ctx context.Context, id string) (Inventory, error) {
	inv := Inventory{Sites: []SiteView{}, Resources: []ResourceView{}, Private: []PrivateView{}, Domains: []Domain{}, Roles: []Role{}, Summary: map[string]int{}, Conflicts: []string{}}
	var conflicts []byte
	if err := m.DB.QueryRow(ctx, `SELECT synced_at,sync_error,ownership_conflicts FROM pangolin_connections WHERE id::text=$1`, id).Scan(&inv.SyncedAt, &inv.Error, &conflicts); err != nil {
		return inv, errors.New("Pangolin connection not found")
	}
	_ = json.Unmarshal(conflicts, &inv.Conflicts)
	owners, err := m.managed(ctx, id, "")
	if err != nil {
		return inv, err
	}
	inv.Stale = inv.SyncedAt == nil || time.Since(*inv.SyncedAt) > StaleAfter
	names := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments`)
	if err != nil {
		return inv, err
	}
	for rows.Next() {
		var envID, name string
		if rows.Scan(&envID, &name) == nil {
			names[envID] = name
		}
	}
	rows.Close()
	links := map[string]string{}
	rows, err = m.DB.Query(ctx, `SELECT site_id,environment_id::text FROM pangolin_site_links WHERE connection_id::text=$1`, id)
	if err != nil {
		return inv, err
	}
	for rows.Next() {
		var site, env string
		if rows.Scan(&site, &env) == nil {
			links[site] = env
		}
	}
	rows.Close()
	mappings := map[string]Mapping{}
	rows, err = m.DB.Query(ctx, `SELECT object_kind,object_id,site_id,state,COALESCE(environment_id::text,''),kind,resource,via,candidates,reason,evaluated_at FROM pangolin_mappings WHERE connection_id::text=$1`, id)
	if err != nil {
		return inv, err
	}
	for rows.Next() {
		var mp Mapping
		var candidates []byte
		if rows.Scan(&mp.ObjectKind, &mp.ObjectID, &mp.SiteID, &mp.State, &mp.EnvironmentID, &mp.Kind, &mp.Resource, &mp.Via, &candidates, &mp.Reason, &mp.EvaluatedAt) == nil {
			_ = json.Unmarshal(candidates, &mp.Candidates)
			mp.EnvironmentName = names[mp.EnvironmentID]
			mappings[mp.ObjectKind+":"+mp.ObjectID] = mp
		}
	}
	rows.Close()
	sites, err := m.objects(ctx, id, "site")
	if err != nil {
		return inv, err
	}
	for _, raw := range sites {
		var s SiteView
		if json.Unmarshal(raw, &s.Site) == nil {
			s.EnvironmentID = links[strconv.Itoa(s.SiteID)]
			s.EnvironmentName = names[s.EnvironmentID]
			inv.Sites = append(inv.Sites, s)
		}
	}
	resources, err := m.objects(ctx, id, "resource")
	if err != nil {
		return inv, err
	}
	for _, raw := range resources {
		var r ResourceView
		if json.Unmarshal(raw, &r.Resource) != nil {
			continue
		}
		r.Authentication, r.Address, r.Mappings = r.Resource.Authentication(), r.Resource.Address(), []Mapping{}
		if x, found := owners["resource:"+strconv.Itoa(r.ResourceID)]; found {
			r.ManagedBy = describeOwner(x)
		}
		if exception, _, contained := m.containedBy(ctx, id, r.ResourceID); contained {
			r.ContainedBy = exception
		}
		for _, t := range r.Targets {
			mp := mappings["target:"+strconv.Itoa(t.TargetID)]
			mp.Target = &Target{}
			*mp.Target = t
			r.Mappings = append(r.Mappings, mp)
			inv.Summary[mp.State]++
		}
		inv.Resources = append(inv.Resources, r)
	}
	private, err := m.objects(ctx, id, "private")
	if err != nil {
		return inv, err
	}
	for _, raw := range private {
		var p PrivateView
		if json.Unmarshal(raw, &p.PrivateResource) == nil {
			p.Mapping = mappings["private:"+strconv.Itoa(p.SiteResourceID)]
			inv.Summary[p.Mapping.State]++
			inv.Private = append(inv.Private, p)
		}
	}
	roles, err := m.objects(ctx, id, "role")
	if err != nil {
		return inv, err
	}
	for _, raw := range roles {
		var r Role
		if json.Unmarshal(raw, &r) == nil {
			inv.Roles = append(inv.Roles, r)
		}
	}
	domains, err := m.objects(ctx, id, "domain")
	if err != nil {
		return inv, err
	}
	for _, raw := range domains {
		var d Domain
		if json.Unmarshal(raw, &d) == nil {
			inv.Domains = append(inv.Domains, d)
		}
	}
	return inv, nil
}

func (m *Module) syncNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	inv, err := m.Sync(ctx, r.PathValue("id"))
	if err != nil {
		platform.Audit(m.DB, r, "pangolin.sync", r.PathValue("id"), "failure")
		platform.Error(w, 502, "Could not import from Pangolin: "+err.Error())
		return
	}
	// Events are best effort: a failed poll is recorded on the connection.
	_ = m.FollowEvents(ctx, r.PathValue("id"))
	platform.Audit(m.DB, r, "pangolin.sync", r.PathValue("id"), "success")
	platform.JSON(w, 200, inv)
}

func (m *Module) inventory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	inv, err := m.Inventory(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, inv)
}

// linkSite links a site to the server it runs on, or unlinks it.
func (m *Module) linkSite(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string `json:"environmentId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id, site := r.PathValue("id"), r.PathValue("site")
	var exists bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM pangolin_objects WHERE connection_id::text=$1 AND kind='site' AND external_id=$2)`, id, site).Scan(&exists)
	if !exists {
		platform.Error(w, 404, "Site not found; import the inventory first")
		return
	}
	var err error
	if in.EnvironmentID == "" {
		_, err = m.DB.Exec(r.Context(), `DELETE FROM pangolin_site_links WHERE connection_id::text=$1 AND site_id=$2`, id, site)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_site_links(connection_id,site_id,environment_id,linked_by) SELECT $1::uuid,$2,e.id,$4 FROM environments e WHERE e.id::text=$3
 ON CONFLICT(connection_id,site_id) DO UPDATE SET environment_id=EXCLUDED.environment_id,linked_by=EXCLUDED.linked_by,linked_at=now()`, id, site, in.EnvironmentID, platform.CurrentUser(r).Username)
		if err == nil && tag.RowsAffected() == 0 {
			err = errors.New("no such server")
		}
	}
	if err != nil {
		platform.Error(w, 400, "Choose an existing server")
		return
	}
	if err = m.Map(r.Context(), id); err != nil {
		platform.Error(w, 500, "Could not map targets")
		return
	}
	platform.Audit(m.DB, r, "pangolin.site.link", id+"/"+site, "success")
	inv, _ := m.Inventory(r.Context(), id)
	platform.JSON(w, 200, inv)
}

// linkTarget records which workload a target is, settling ambiguity, or
// removes the link.
func (m *Module) linkTarget(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string `json:"environmentId"`
		Kind          string `json:"kind"`
		Resource      string `json:"resource"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id, target := r.PathValue("id"), r.PathValue("target")
	var err error
	switch {
	case in.EnvironmentID == "":
		_, err = m.DB.Exec(r.Context(), `DELETE FROM pangolin_target_links WHERE connection_id::text=$1 AND target_id=$2`, id, target)
	case in.Kind != "container" && in.Kind != "service" && in.Kind != "host":
		platform.Error(w, 400, "Link a target to a container, a Compose service (project/service) or the host")
		return
	case in.Kind != "host" && (in.Resource == "" || len(in.Resource) > 255):
		platform.Error(w, 400, "Name the container or Compose service")
		return
	default:
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_target_links(connection_id,target_id,environment_id,kind,resource,linked_by) SELECT $1::uuid,$2,e.id,$4,$5,$6 FROM environments e WHERE e.id::text=$3
 ON CONFLICT(connection_id,target_id) DO UPDATE SET environment_id=EXCLUDED.environment_id,kind=EXCLUDED.kind,resource=EXCLUDED.resource,linked_by=EXCLUDED.linked_by,linked_at=now()`,
			id, target, in.EnvironmentID, in.Kind, in.Resource, platform.CurrentUser(r).Username)
		if err == nil && tag.RowsAffected() == 0 {
			err = errors.New("no such server")
		}
	}
	if err != nil {
		platform.Error(w, 400, "Choose an existing server")
		return
	}
	if err = m.Map(r.Context(), id); err != nil {
		platform.Error(w, 500, "Could not map targets")
		return
	}
	platform.Audit(m.DB, r, "pangolin.target.link", id+"/"+target, "success")
	inv, _ := m.Inventory(r.Context(), id)
	platform.JSON(w, 200, inv)
}

// Run imports every connection's inventory periodically, so exposure
// evidence stays fresh.
func (m *Module) Run(ctx context.Context) {
	every := m.SyncEvery
	if every == 0 {
		every = 15 * time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			conns, err := m.Connections(ctx)
			if err != nil {
				continue
			}
			for _, c := range conns {
				sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				if _, err := m.Sync(sctx, c.ID); err == nil {
					_ = m.FollowEvents(sctx, c.ID)
				}
				cancel()
			}
		}
	}
}

// FromDocker reads containers as Docker's /containers/json lists them.
func FromDocker(rows []map[string]any) []Container {
	raw, _ := json.Marshal(rows)
	var list []struct {
		Names   []string
		Image   string
		ImageID string
		State   string
		Status  string
		Labels  map[string]string
		Ports   []struct {
			PrivatePort int
			PublicPort  int
			Type        string
		}
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress string }
		}
	}
	_ = json.Unmarshal(raw, &list)
	out := []Container{}
	for _, d := range list {
		c := Container{Image: d.Image, ImageID: d.ImageID, State: d.State, Service: d.Labels["com.docker.compose.service"], Project: d.Labels["com.docker.compose.project"], IPs: []string{}, Networks: []string{}, Ports: []Port{}}
		switch {
		case strings.Contains(d.Status, "(healthy)"):
			c.Health = "healthy"
		case strings.Contains(d.Status, "(unhealthy)"):
			c.Health = "unhealthy"
		case strings.Contains(d.Status, "(health: starting)"):
			c.Health = "starting"
		}
		for k, v := range d.Labels {
			if strings.HasPrefix(k, "pangolin.") {
				if c.Labels == nil {
					c.Labels = map[string]string{}
				}
				c.Labels[k] = v
			}
		}
		if len(d.Names) > 0 {
			c.Name = strings.TrimPrefix(d.Names[0], "/")
		}
		names := make([]string, 0, len(d.NetworkSettings.Networks))
		for n := range d.NetworkSettings.Networks {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			c.Networks = append(c.Networks, n)
			if ip := d.NetworkSettings.Networks[n].IPAddress; ip != "" {
				c.IPs = append(c.IPs, ip)
			}
		}
		for _, p := range d.Ports {
			port := Port{Private: p.PrivatePort, Public: p.PublicPort, Protocol: p.Type}
			if !slices.Contains(c.Ports, port) {
				c.Ports = append(c.Ports, port)
			}
		}
		out = append(out, c)
	}
	return out
}
