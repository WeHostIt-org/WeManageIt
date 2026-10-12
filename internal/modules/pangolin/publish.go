package pangolin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

const publishSchema = `CREATE TABLE IF NOT EXISTS pangolin_managed(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,kind text NOT NULL,external_id text NOT NULL,
 workload text NOT NULL,owner text NOT NULL DEFAULT 'wemanageit',created boolean NOT NULL DEFAULT true,spec jsonb NOT NULL DEFAULT '{}',operation_id uuid,updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(connection_id,kind,external_id));
CREATE INDEX IF NOT EXISTS pangolin_managed_workload ON pangolin_managed(connection_id,workload);`

// PublishInput is what to publish: a container (or Compose service,
// project/service) on a server, the port it listens on, through which site,
// and how visitors reach it: an HTTP resource on a domain, or a raw TCP or
// UDP port on Pangolin's proxy.
type PublishInput struct {
	EnvironmentID string `json:"environmentId"`
	Container     string `json:"container"`
	Service       string `json:"service"`
	Port          int    `json:"port"`
	Protocol      string `json:"protocol"`
	// Method is how the site reaches an HTTP target: http or https.
	Method string `json:"method"`
	// Address overrides the target address; by default the container or
	// service name, which the site's connector resolves on a shared Docker
	// network.
	Address   string `json:"address"`
	SiteID    int    `json:"siteId"`
	Name      string `json:"name"`
	DomainID  string `json:"domainId"`
	Subdomain string `json:"subdomain"`
	ProxyPort int    `json:"proxyPort"`
	SSO       bool   `json:"sso"`
	RoleIDs   []int  `json:"roleIds"`
}

// Plan is the reviewed change: the steps, conflicts that block it, checks
// and a fingerprint that the apply must match.
type Plan struct {
	Workload   string   `json:"workload"`
	Address    string   `json:"address"`
	Target     string   `json:"target"`
	Steps      []string `json:"steps"`
	Conflicts  []string `json:"conflicts"`
	Warnings   []string `json:"warnings"`
	Checks     []Check  `json:"checks"`
	Changes    bool     `json:"changes"`
	OK         bool     `json:"ok"`
	Hash       string   `json:"hash"`
	ResourceID int      `json:"resourceId"`
	TargetID   int      `json:"targetId"`
	resource   map[string]any
	target     map[string]any
	access     map[string]any
	roles      []int
	setRoles   bool
	newRes     bool
	updRes     bool
	newTarget  bool
	updTarget  bool
}

// Managed is an object WeManageIt created or adopted for a workload, with
// the configuration owner: wemanageit (this API) or blueprint (Git).
type Managed struct {
	Kind       string `json:"kind"`
	ExternalID string `json:"externalId"`
	Workload   string `json:"workload"`
	Owner      string `json:"owner"`
	Created    bool   `json:"created"`
}

var (
	subdomainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	addressPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)
)

func (in *PublishInput) normalize() error {
	in.Protocol, in.Method = strings.ToLower(in.Protocol), strings.ToLower(in.Method)
	in.Subdomain, in.Name, in.Address = strings.ToLower(strings.TrimSpace(in.Subdomain)), strings.TrimSpace(in.Name), strings.TrimSpace(in.Address)
	if in.Protocol == "" {
		in.Protocol = "http"
	}
	if in.Method == "" && in.Protocol == "http" {
		in.Method = "http"
	}
	switch {
	case in.EnvironmentID == "":
		return errors.New("Choose the server")
	case (in.Container == "") == (in.Service == ""):
		return errors.New("Choose a container or a Compose service (project/service)")
	case in.Service != "" && strings.Count(in.Service, "/") != 1:
		return errors.New("Name the Compose service as project/service")
	case in.Port < 1 || in.Port > 65535:
		return errors.New("Enter the port the workload listens on")
	case in.Protocol != "http" && in.Protocol != "tcp" && in.Protocol != "udp":
		return errors.New("Publish over HTTP, or a raw TCP or UDP port")
	case in.Protocol == "http" && in.Method != "http" && in.Method != "https":
		return errors.New("The site reaches an HTTP target over http or https")
	case in.SiteID <= 0:
		return errors.New("Choose the site that reaches the server")
	case in.Address != "" && !addressPattern.MatchString(in.Address):
		return errors.New("Enter the target address as a host name or IP address")
	case in.Protocol == "http" && in.DomainID == "":
		return errors.New("Choose a domain for an HTTP resource")
	case in.Protocol == "http" && in.Subdomain != "" && !subdomainPattern.MatchString(in.Subdomain):
		return errors.New("Use a subdomain of letters, digits, hyphens and dots")
	case in.Protocol != "http" && (in.ProxyPort < 1 || in.ProxyPort > 65535):
		return errors.New("Choose the port Pangolin's proxy opens for a raw TCP or UDP resource")
	case in.Protocol != "http" && (in.SSO || len(in.RoleIDs) > 0):
		return errors.New("Raw TCP and UDP resources cannot require Pangolin sign-in; publish over HTTP for that")
	case len(in.Name) > 255:
		return errors.New("Use a name up to 255 characters")
	}
	if in.Name == "" {
		in.Name = in.Container
		if in.Service != "" {
			in.Name = strings.ReplaceAll(in.Service, "/", "-")
		}
	}
	slices.Sort(in.RoleIDs)
	in.RoleIDs = slices.Compact(in.RoleIDs)
	return nil
}

// workloadKey names a workload across modules: server/container or
// server/project/service.
func (in PublishInput) workloadKey() string {
	if in.Service != "" {
		return in.EnvironmentID + "/service/" + in.Service
	}
	return in.EnvironmentID + "/container/" + in.Container
}

func (m *Module) managed(ctx context.Context, connectionID, workload string) (map[string]Managed, error) {
	rows, err := m.DB.Query(ctx, `SELECT kind,external_id,workload,owner,created FROM pangolin_managed WHERE connection_id::text=$1 AND ($2='' OR workload=$2)`, connectionID, workload)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Managed{}
	for rows.Next() {
		var x Managed
		if rows.Scan(&x.Kind, &x.ExternalID, &x.Workload, &x.Owner, &x.Created) == nil {
			out[x.Kind+":"+x.ExternalID] = x
		}
	}
	return out, rows.Err()
}

// PlanPublish imports Pangolin's current state, then works out what
// publishing needs, what conflicts with it, and whether the site can reach
// the workload.
func (m *Module) PlanPublish(ctx context.Context, c *Client, conn Connection, in PublishInput) (Plan, error) {
	plan := Plan{Workload: in.workloadKey(), Steps: []string{}, Conflicts: []string{}, Warnings: []string{}, Checks: []Check{}}
	if err := in.normalize(); err != nil {
		return plan, err
	}
	plan.Workload = in.workloadKey()
	if err := m.sync(ctx, c, conn); err != nil {
		return plan, err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return plan, err
	}
	if err := p.Require("resources", "Publishing"); err != nil {
		return plan, err
	}
	inv, err := m.Inventory(ctx, conn.ID)
	if err != nil {
		return plan, err
	}
	managed, err := m.managed(ctx, conn.ID, "")
	if err != nil {
		return plan, err
	}
	conflict := func(s string) { plan.Conflicts = append(plan.Conflicts, s) }
	check := func(name, state, detail string) { plan.Checks = append(plan.Checks, Check{name, state, detail}) }

	// The site must be the one linked to this server.
	var site *SiteView
	for i := range inv.Sites {
		if inv.Sites[i].SiteID == in.SiteID {
			site = &inv.Sites[i]
		}
	}
	switch {
	case site == nil:
		conflict(fmt.Sprintf("Pangolin has no site %d in this organization", in.SiteID))
	case site.EnvironmentID != in.EnvironmentID:
		conflict(fmt.Sprintf("Site %s is not linked to this server; link it first so traffic reaches the right place", site.Name))
	case !site.Online:
		plan.Warnings = append(plan.Warnings, "Site "+site.Name+" is offline now; the resource will not answer until it connects")
	}

	// The workload is running and listens on the port; the site's connector
	// shares a Docker network with it.
	containers := []Container{}
	if m.Containers != nil {
		if containers, err = m.Containers(ctx, in.EnvironmentID); err != nil {
			return plan, fmt.Errorf("Could not read the server's containers: %w", err)
		}
	}
	members := []Container{}
	for _, ct := range containers {
		if (in.Container != "" && ct.Name == in.Container) || (in.Service != "" && ct.Project+"/"+ct.Service == in.Service) {
			members = append(members, ct)
		}
	}
	running := []Container{}
	for _, ct := range members {
		if ct.State == "running" {
			running = append(running, ct)
		}
	}
	plan.Address = in.Address
	if plan.Address == "" {
		plan.Address = in.Container
		if in.Service != "" {
			plan.Address = in.Service[strings.Index(in.Service, "/")+1:]
		}
	}
	plan.Target = plan.Address + ":" + strconv.Itoa(in.Port)
	switch {
	case len(members) == 0:
		conflict("The server has no such container or Compose service")
	case len(running) == 0:
		conflict("The workload is not running")
	default:
		check("Workload", "ok", fmt.Sprintf("%d running", len(running)))
		declared := false
		for _, ct := range running {
			for _, port := range ct.Ports {
				declared = declared || port.Private == in.Port
			}
		}
		if declared {
			check("Port", "ok", fmt.Sprintf("Listens on %d", in.Port))
		} else {
			check("Port", "unverified", fmt.Sprintf("Port %d is not declared by the image or published; Pangolin's health check will tell", in.Port))
		}
		connectors := []Container{}
		for _, ct := range containers {
			if ct.State == "running" && strings.Contains(ct.Image, "fosrl/newt") {
				connectors = append(connectors, ct)
			}
		}
		shared := false
		for _, n := range connectors {
			for _, ct := range running {
				for _, net := range ct.Networks {
					shared = shared || slices.Contains(n.Networks, net)
				}
			}
		}
		switch {
		case in.Address != "":
			check("Reachability", "unverified", "A chosen address; WeManageIt cannot tell whether the site reaches it")
		case len(connectors) == 0:
			check("Reachability", "unverified", "No Pangolin connector (newt) runs in Docker on this server; make sure the site resolves "+plan.Address)
		case shared:
			check("Reachability", "ok", "The site's connector shares a Docker network with the workload")
		default:
			conflict("The site's connector (" + connectors[0].Name + ") shares no Docker network with the workload, so it cannot reach " + plan.Address + "; connect them or enter an address it reaches")
		}
	}

	// The resource: this workload's managed one, or a new one whose domain
	// or proxy port nothing else uses.
	var existing *ResourceView
	for i := range inv.Resources {
		r := &inv.Resources[i]
		mine, isManaged := managed["resource:"+strconv.Itoa(r.ResourceID)]
		if isManaged && mine.Workload == plan.Workload {
			if mine.Owner != "wemanageit" {
				conflict("Resource " + r.Name + " is managed by " + describeOwner(mine) + "; change it there")
			}
			if id, until, contained := m.containedBy(ctx, conn.ID, r.ResourceID); contained {
				conflict("Resource " + r.Name + " is left alone: " + containedMessage(id, until))
			}
			existing = r
		}
	}
	full := ""
	if in.Protocol == "http" {
		var domain *Domain
		for i := range inv.Domains {
			if inv.Domains[i].DomainID == in.DomainID {
				domain = &inv.Domains[i]
			}
		}
		switch {
		case domain == nil:
			conflict("Pangolin has no domain " + in.DomainID + " in this organization")
		case !domain.Verified:
			conflict("Domain " + domain.BaseDomain + " is not verified in Pangolin yet")
		default:
			full = domain.BaseDomain
			if in.Subdomain != "" {
				full = in.Subdomain + "." + domain.BaseDomain
			}
		}
	}
	for _, r := range inv.Resources {
		if existing != nil && r.ResourceID == existing.ResourceID {
			continue
		}
		owner := ", which WeManageIt does not manage for this workload"
		if x, found := managed["resource:"+strconv.Itoa(r.ResourceID)]; found && x.Owner != "wemanageit" {
			owner = ", managed by " + describeOwner(x) + "; change it there"
		}
		if full != "" && r.FullDomain != nil && strings.EqualFold(*r.FullDomain, full) {
			conflict(full + " is already resource " + r.Name + owner)
		}
		if in.Protocol != "http" && r.Kind() == in.Protocol && r.ProxyPort != nil && *r.ProxyPort == in.ProxyPort {
			conflict(fmt.Sprintf("Proxy port %d/%s is already resource %s", in.ProxyPort, in.Protocol, r.Name))
		}
		for _, t := range r.Targets {
			if strings.EqualFold(t.IP, plan.Address) && t.Port == in.Port {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Resource %s also targets %s", r.Name, plan.Target))
			}
		}
	}
	if in.Protocol != "http" {
		plan.Warnings = append(plan.Warnings, "A raw "+strings.ToUpper(in.Protocol)+" resource is public with no Pangolin authentication; the workload must protect itself")
	}

	legacy := p.Routes == RoutesLegacy
	plan.resource = map[string]any{"name": in.Name}
	if in.Protocol == "http" {
		plan.resource["domainId"] = in.DomainID
		plan.resource["subdomain"] = nilIfEmpty(in.Subdomain)
		if legacy {
			plan.resource["http"], plan.resource["protocol"] = true, "tcp"
		} else {
			plan.resource["mode"] = "http"
		}
	} else {
		plan.resource["proxyPort"] = in.ProxyPort
		if legacy {
			plan.resource["http"], plan.resource["protocol"] = false, in.Protocol
		} else {
			plan.resource["mode"] = in.Protocol
		}
	}
	plan.target = map[string]any{"siteId": in.SiteID, "ip": plan.Address, "port": in.Port, "enabled": true}
	if in.Protocol == "http" {
		plan.target["method"] = in.Method
	}
	if !legacy {
		plan.target["mode"] = in.Protocol
	}
	if in.Protocol == "http" {
		plan.access = map[string]any{"sso": in.SSO}
		plan.roles = in.RoleIDs
	}

	if existing == nil {
		plan.newRes, plan.newTarget = true, true
		if in.Protocol == "http" {
			plan.Steps = append(plan.Steps, "Create HTTP resource "+in.Name+" on "+full)
		} else {
			plan.Steps = append(plan.Steps, fmt.Sprintf("Create %s resource %s on proxy port %d", strings.ToUpper(in.Protocol), in.Name, in.ProxyPort))
		}
		plan.Steps = append(plan.Steps, "Create target "+plan.Target+" through site "+siteName(site))
		if in.Protocol == "http" {
			plan.Steps = append(plan.Steps, accessStep(in))
			plan.setRoles = true
		}
	} else {
		plan.ResourceID = existing.ResourceID
		if existing.Name != in.Name || (full != "" && (existing.FullDomain == nil || *existing.FullDomain != full)) || (in.Protocol != "http" && (existing.ProxyPort == nil || *existing.ProxyPort != in.ProxyPort)) {
			plan.updRes = true
			plan.Steps = append(plan.Steps, "Update resource "+existing.Name)
		}
		var target *Target
		for i := range existing.Targets {
			t := existing.Targets[i]
			if _, mine := managed["target:"+strconv.Itoa(t.TargetID)]; mine {
				target = &t
			}
		}
		switch {
		case target == nil:
			plan.newTarget = true
			plan.Steps = append(plan.Steps, "Create target "+plan.Target+" through site "+siteName(site))
		case target.IP != plan.Address || target.Port != in.Port || target.SiteID != in.SiteID || (in.Protocol == "http" && (target.Method == nil || *target.Method != in.Method)):
			plan.TargetID, plan.updTarget = target.TargetID, true
			plan.Steps = append(plan.Steps, fmt.Sprintf("Change target %s:%d to %s", target.IP, target.Port, plan.Target))
		default:
			plan.TargetID = target.TargetID
		}
		if in.Protocol == "http" {
			current, err := m.resourceRoles(ctx, c, p, existing.ResourceID)
			if err != nil {
				return plan, err
			}
			if existing.SSO != in.SSO || !slices.Equal(current, in.RoleIDs) {
				plan.Steps = append(plan.Steps, accessStep(in))
				plan.setRoles = true
			}
		}
	}
	plan.Changes = len(plan.Steps) > 0
	if !plan.Changes {
		plan.Steps = append(plan.Steps, "Nothing to change: Pangolin already matches")
	}
	plan.OK = len(plan.Conflicts) == 0
	raw, _ := json.Marshal([]any{in, plan.Steps, plan.Conflicts, plan.ResourceID, plan.TargetID})
	sum := sha256.Sum256(raw)
	plan.Hash = hex.EncodeToString(sum[:])
	return plan, nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func siteName(s *SiteView) string {
	if s == nil {
		return "?"
	}
	return s.Name
}

func accessStep(in PublishInput) string {
	if !in.SSO {
		return "Leave Pangolin sign-in off (the workload authenticates visitors)"
	}
	if len(in.RoleIDs) == 0 {
		return "Require Pangolin sign-in"
	}
	return fmt.Sprintf("Require Pangolin sign-in for roles %v", in.RoleIDs)
}

func (m *Module) resourceRoles(ctx context.Context, c *Client, p Profile, id int) ([]int, error) {
	var data struct {
		Roles []struct {
			RoleID  int  `json:"roleId"`
			IsAdmin bool `json:"isAdmin"`
		} `json:"roles"`
	}
	if err := c.Get(ctx, fmt.Sprintf("/%s/%d/roles", p.Resources(), id), &data); err != nil {
		return nil, err
	}
	out := []int{}
	for _, r := range data.Roles {
		if !r.IsAdmin {
			out = append(out, r.RoleID)
		}
	}
	slices.Sort(out)
	return out, nil
}

// PublishRequest applies a reviewed plan, named by its fingerprint.
type PublishRequest struct {
	PublishInput
	Hash string `json:"hash"`
}

// publishJob is a reviewed plan to apply.
type publishJob struct {
	ConnectionID string       `json:"connectionId"`
	Input        PublishInput `json:"input"`
	Hash         string       `json:"hash"`
	Actor        string       `json:"actor"`
}

// Apply carries out a plan, recording each step so a failure can be
// undone. Objects it creates are managed for the workload.
func (m *Module) Apply(ctx context.Context, c *Client, conn Connection, plan Plan, actor string, out io.Writer) error {
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	op, err := m.Begin(ctx, conn.ID, "publish", plan.Workload, actor)
	if err != nil {
		return err
	}
	err = m.apply(ctx, c, conn, p, plan, op, out)
	op.Finish(ctx, err)
	if err != nil {
		fmt.Fprintf(out, "Stopped: %v\n", err)
		done := 0
		for _, s := range op.Steps {
			if s.Undo != "" {
				done++
			}
		}
		if done > 0 {
			fmt.Fprintf(out, "%d object(s) were created before the failure; undo operation %s to remove them, or apply again to finish.\n", done, op.ID)
		}
	}
	return err
}

func (m *Module) apply(ctx context.Context, c *Client, conn Connection, p Profile, plan Plan, op *Operation, out io.Writer) error {
	res := p.Resources()
	keep := func(kind string, id int, created bool, spec any) error {
		raw, _ := json.Marshal(spec)
		_, err := m.DB.Exec(ctx, `INSERT INTO pangolin_managed(connection_id,kind,external_id,workload,created,spec,operation_id) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(connection_id,kind,external_id) DO UPDATE SET spec=EXCLUDED.spec,operation_id=EXCLUDED.operation_id,updated_at=now()`, conn.ID, kind, strconv.Itoa(id), plan.Workload, created, raw, op.ID)
		return err
	}
	resourceID := plan.ResourceID
	if plan.newRes {
		var created struct {
			ResourceID int    `json:"resourceId"`
			NiceID     string `json:"niceId"`
			FullDomain string `json:"fullDomain"`
		}
		if err := c.Do(ctx, "PUT", "/org/"+url.PathEscape(conn.OrgID)+"/"+res, plan.resource, &created); err != nil {
			return Explain("Creating the resource", err)
		}
		resourceID = created.ResourceID
		if err := op.Record(ctx, Step{Action: "create", Object: "resource", ID: strconv.Itoa(resourceID), Undo: fmt.Sprintf("/%s/%d", res, resourceID)}); err != nil {
			return err
		}
		if err := keep("resource", resourceID, true, plan.resource); err != nil {
			return err
		}
		fmt.Fprintf(out, "Created resource %d (%s).\n", resourceID, created.FullDomain)
	} else if plan.updRes {
		// Updates take the resource's settings, not its mode.
		update := map[string]any{}
		for _, k := range []string{"name", "domainId", "subdomain", "proxyPort"} {
			if v, set := plan.resource[k]; set {
				update[k] = v
			}
		}
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d", res, resourceID), update, nil); err != nil {
			return Explain("Updating the resource", err)
		}
		_ = op.Record(ctx, Step{Action: "update", Object: "resource", ID: strconv.Itoa(resourceID)})
		if err := keep("resource", resourceID, true, plan.resource); err != nil {
			return err
		}
		fmt.Fprintf(out, "Updated resource %d.\n", resourceID)
	}
	switch {
	case plan.newTarget:
		var created struct {
			TargetID int `json:"targetId"`
		}
		if err := c.Do(ctx, "PUT", fmt.Sprintf("/%s/%d/target", res, resourceID), plan.target, &created); err != nil {
			return Explain("Creating the target", err)
		}
		if err := op.Record(ctx, Step{Action: "create", Object: "target", ID: strconv.Itoa(created.TargetID), Undo: fmt.Sprintf("/target/%d", created.TargetID)}); err != nil {
			return err
		}
		if err := keep("target", created.TargetID, true, plan.target); err != nil {
			return err
		}
		fmt.Fprintf(out, "Created target %d → %s.\n", created.TargetID, plan.Target)
	case plan.updTarget:
		if err := c.Do(ctx, "POST", fmt.Sprintf("/target/%d", plan.TargetID), plan.target, nil); err != nil {
			return Explain("Changing the target", err)
		}
		_ = op.Record(ctx, Step{Action: "update", Object: "target", ID: strconv.Itoa(plan.TargetID)})
		if err := keep("target", plan.TargetID, true, plan.target); err != nil {
			return err
		}
		fmt.Fprintf(out, "Changed target %d → %s.\n", plan.TargetID, plan.Target)
	}
	if plan.setRoles {
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d", res, resourceID), plan.access, nil); err != nil {
			return Explain("Setting access", err)
		}
		roles := plan.roles
		if roles == nil {
			roles = []int{}
		}
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d/roles", res, resourceID), map[string]any{"roleIds": roles}, nil); err != nil {
			return Explain("Setting roles", err)
		}
		_ = op.Record(ctx, Step{Action: "access", Object: "resource", ID: strconv.Itoa(resourceID)})
		fmt.Fprintf(out, "Access: sign-in %v, roles %v.\n", plan.access["sso"], roles)
	}
	if !plan.Changes {
		fmt.Fprintln(out, "Pangolin already matched; nothing changed.")
	}
	return m.sync(ctx, c, conn)
}

func (m *Module) planPublish(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	c, conn, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	plan, err := m.PlanPublish(r.Context(), c, conn, in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, plan)
}

// publish queues a reviewed plan; the job applies it only if a fresh plan
// still has the same fingerprint.
func (m *Module) publish(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PublishRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Hash == "" {
		platform.Error(w, 400, "Review the plan first")
		return
	}
	conn, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	job := publishJob{ConnectionID: conn.ID, Input: in.PublishInput, Hash: in.Hash, Actor: u.Username}
	label := "Publish " + in.Container + in.Service + " through Pangolin"
	j, err := m.Jobs.Enqueue(r.Context(), u, "pangolin.publish", "pangolin:"+conn.ID, label, job)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.publish", conn.ID, "queued")
	platform.JSON(w, 202, j)
}

func (m *Module) runPublish(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var job publishJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	c, conn, err := m.Connect(ctx, job.ConnectionID)
	if err != nil {
		return err
	}
	plan, err := m.PlanPublish(ctx, c, conn, job.Input)
	if err != nil {
		return err
	}
	if plan.Hash != job.Hash {
		fmt.Fprintln(out, "The plan now:")
		for _, s := range append(plan.Steps, plan.Conflicts...) {
			fmt.Fprintln(out, "  "+s)
		}
		return errors.New("Pangolin or the server changed since the plan was reviewed; review it again")
	}
	if !plan.OK {
		return errors.New("The plan has conflicts: " + strings.Join(plan.Conflicts, "; "))
	}
	for _, s := range plan.Steps {
		fmt.Fprintln(out, "• "+s)
	}
	return m.Apply(ctx, c, conn, plan, job.Actor, out)
}

// unpublishJob removes what WeManageIt created for a workload.
type unpublishJob struct {
	ConnectionID string `json:"connectionId"`
	Workload     string `json:"workload"`
	Actor        string `json:"actor"`
}

func (m *Module) unpublish(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.EnvironmentID == "" || (in.Container == "") == (in.Service == "") {
		platform.Error(w, 400, "Choose the server and the container or Compose service")
		return
	}
	conn, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	mine, err := m.managed(r.Context(), conn.ID, in.workloadKey())
	if err != nil || len(mine) == 0 {
		platform.Error(w, 404, "WeManageIt manages nothing in Pangolin for this workload")
		return
	}
	u := platform.CurrentUser(r)
	j, err := m.Jobs.Enqueue(r.Context(), u, "pangolin.unpublish", "pangolin:"+conn.ID, "Unpublish "+in.Container+in.Service+" from Pangolin", unpublishJob{conn.ID, in.workloadKey(), u.Username})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.unpublish", conn.ID, "queued")
	platform.JSON(w, 202, j)
}

// runUnpublish deletes only objects WeManageIt created for the workload:
// targets first, then the resource. Adopted objects are released, not
// deleted.
func (m *Module) runUnpublish(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var job unpublishJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	c, conn, err := m.Connect(ctx, job.ConnectionID)
	if err != nil {
		return err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	mine, err := m.managed(ctx, conn.ID, job.Workload)
	if err != nil {
		return err
	}
	order := []Managed{}
	for _, x := range mine {
		if x.Owner != "wemanageit" {
			return errors.New(x.Kind + " " + x.ExternalID + " is managed by " + x.Owner + "; remove it there")
		}
		order = append(order, x)
	}
	slices.SortFunc(order, func(a, b Managed) int { return strings.Compare(b.Kind, a.Kind) })
	for _, x := range order {
		if id, err := strconv.Atoi(x.ExternalID); err == nil && x.Kind == "resource" {
			if exception, until, contained := m.containedBy(ctx, conn.ID, id); contained {
				return errors.New("Resource " + x.ExternalID + " stays: " + containedMessage(exception, until))
			}
		}
		if x.Created {
			path := "/target/" + x.ExternalID
			if x.Kind == "resource" {
				path = "/" + p.Resources() + "/" + x.ExternalID
			}
			if err := c.Do(ctx, "DELETE", path, nil, nil); err != nil && !isStatus(err, 404) {
				return Explain("Removing "+x.Kind+" "+x.ExternalID, err)
			}
			fmt.Fprintf(out, "Removed %s %s.\n", x.Kind, x.ExternalID)
		} else {
			fmt.Fprintf(out, "Released %s %s, which WeManageIt adopted and does not delete.\n", x.Kind, x.ExternalID)
		}
		if _, err := m.DB.Exec(ctx, `DELETE FROM pangolin_managed WHERE connection_id=$1 AND kind=$2 AND external_id=$3`, conn.ID, x.Kind, x.ExternalID); err != nil {
			return err
		}
	}
	return m.sync(ctx, c, conn)
}

func (m *Module) managedList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	mine, err := m.managed(r.Context(), r.PathValue("id"), "")
	if err != nil {
		platform.Error(w, 500, "Could not load managed objects")
		return
	}
	out := []Managed{}
	for _, x := range mine {
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Managed) int {
		return strings.Compare(a.Workload+a.Kind+a.ExternalID, b.Workload+b.Kind+b.ExternalID)
	})
	platform.JSON(w, 200, out)
}
