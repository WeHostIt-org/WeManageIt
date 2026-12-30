package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// A tenant's workloads (TN5 part four, docs/TENANTS.md "Stacks" and
// "Containers"). Members read their own Stacks; Operators, Admins and
// Owners start, stop, restart, remove and create their own containers and
// inline Compose Stacks on the servers offered to the tenant. Every write
// is checked here (the tenant role, support access, suspension, the
// server's offer, ownership, the plan's caps and the Change Calendar) and
// then reaches the server only through the agents module's one gate, which
// prepares and checks it against the workload policy; the agent checks it
// once more and resolves every object it names to one of the tenant's.
//
// A Stack is the tenant's when its row says so (stacks.tenant_id), its
// name is the tenant's project name (t<tenant>-<name>), and it is a plain
// inline Compose file: no settings (bundles, host files, Git, commands,
// environment, bindings) and no repository or webhook. Anything else
// answers "Stack not found", as a Stack that does not exist does.

var (
	errStackNotFound     = errors.New("Stack not found")
	errContainerNotFound = errors.New("Container not found")
	// errNoAgent is a server offered to the tenant whose agent cannot be
	// reached for it.
	errNoAgent = errors.New("This server's agent is not connected")
)

// shortStack is a Stack or container name as a tenant writes it.
var shortStack = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}$`)

// containerRef is a container's full ID, as the tenant's list shows it.
var containerRef = regexp.MustCompile(`^[0-9a-f]{64}$`)

// TenantStack is one of a tenant's Stacks, as its members see it.
type TenantStack struct {
	ID         string    `json:"id"`
	ServerID   string    `json:"serverId"`
	ServerName string    `json:"serverName"`
	Name       string    `json:"name"`
	Updated    time.Time `json:"updated"`
	Version    int       `json:"version"`
	Services   []string  `json:"services"`
	// Definition is the Compose file as the tenant wrote it (one Stack
	// only, not the list).
	Definition string `json:"definition,omitempty"`
}

// StackInput creates or changes a Stack.
type StackInput struct {
	ServerID   string `json:"serverId"`
	Name       string `json:"name"`
	Definition string `json:"definition"`
	// Version is the Stack's version when changing it.
	Version int `json:"version"`
}

// RemoveInput confirms a removal.
type RemoveInput struct {
	// Confirm is the name typed to confirm.
	Confirm string `json:"confirm"`
	// Volumes removes the tenant's own named volumes too.
	Volumes bool `json:"volumes"`
}

// WorkResult is what a tenant's write did.
type WorkResult struct {
	ID       string `json:"id,omitempty"`
	Version  int    `json:"version,omitempty"`
	Deployed bool   `json:"deployed"`
	// Error is set when the change was saved but did not run.
	Error string `json:"error,omitempty"`
	// Output is what Compose printed.
	Output         string   `json:"output,omitempty"`
	RemovedVolumes []string `json:"removedVolumes"`
	KeptVolumes    []string `json:"keptVolumes"`
}

// ContainerInput creates a container. The simple fields build a container
// Core writes itself; Engine instead sends a Docker Engine API container
// configuration as it is (names in it are full names, t<tenant>-<name>),
// which the workload policy checks field by field.
type ContainerInput struct {
	Name     string          `json:"name"`
	Image    string          `json:"image"`
	MemoryMB int64           `json:"memoryMb"`
	CPUs     float64         `json:"cpus"`
	Pids     int64           `json:"pids"`
	Ports    []PortInput     `json:"ports"`
	Env      []string        `json:"env"`
	Command  []string        `json:"command"`
	Restart  string          `json:"restart"`
	Network  string          `json:"network"`
	Volumes  []VolumeInput   `json:"volumes"`
	Engine   json.RawMessage `json:"engine,omitempty"`
}

// PortInput publishes a container port on the server.
type PortInput struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Proto     string `json:"proto"`
}

// VolumeInput mounts one of the tenant's named volumes.
type VolumeInput struct {
	Name     string `json:"name"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

// writer is inTenant for a tenant's writes: an Operator, Admin or Owner,
// not through support access, in a tenant that is not suspended. The gate
// refuses all of these first; this holds even for a route opened with the
// wrong minimum.
func writer(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := inTenant(w, r)
	if !ok {
		return a, false
	}
	switch {
	case a.Support != nil:
		platform.Error(w, 403, "Support access is read-only")
	case a.Status == "suspended":
		platform.JSON(w, 403, map[string]any{"error": suspendedNotice, "suspended": true})
	case roleRank(a.Role) < roleRank("operator"):
		platform.Error(w, 403, "Your role in this tenant does not allow this")
	default:
		return a, true
	}
	return a, false
}

// offered reports whether server id is offered to tenant t; it answers
// 404 "Server not found" for every other ID.
func (m *Module) offered(w http.ResponseWriter, r *http.Request, t tenant.ID, id string) bool {
	if !serverID.MatchString(id) {
		platform.Error(w, 404, errServerNotFound.Error())
		return false
	}
	list, err := m.offeredServers(r.Context(), t, id)
	if err != nil {
		platform.Error(w, 500, "Could not load your servers")
		return false
	}
	if len(list) == 0 {
		platform.Error(w, 404, errServerNotFound.Error())
		return false
	}
	return true
}

// policyRefused is a refusal by the workload policy, in Core or (as text) from
// the agent.
func policyRefused(err error) bool {
	return err != nil && (workload.IsRefused(err) || strings.HasPrefix(err.Error(), "Not allowed inside a tenant: "))
}

// work answers an error from the agents module or the agent: a policy
// refusal is the tenant's to fix (400), an object the agent does not find
// as the tenant's is missing (404), and anything else is the server's.
func work(w http.ResponseWriter, err error) {
	var ce *capError
	var missing *secretMissing
	switch {
	case errors.As(err, &missing):
		platform.Error(w, 400, err.Error())
	case errors.As(err, &ce):
		platform.JSON(w, 409, map[string]any{"error": ce.Message, "quota": platform.QuotaHit{Kind: ce.Kind, Limit: ce.Limit, Message: ce.Message}})
	case errors.Is(err, errPullsBusy), errors.Is(err, errPullsMany):
		platform.Error(w, 409, err.Error())
	case policyRefused(err):
		// The agent's own refusals arrive as text.
		platform.Error(w, 400, err.Error())
	case errors.Is(err, errContainerNotFound), strings.Contains(err.Error(), "No such container"):
		platform.Error(w, 404, errContainerNotFound.Error())
	case err.Error() == errServerNotFound.Error():
		platform.Error(w, 502, errNoAgent.Error())
	default:
		platform.Error(w, 502, err.Error())
	}
}

// docker sends one Docker request as tenant t and decodes a JSON answer
// into out (when set). A Docker error status is returned as its message.
func (m *Module) docker(ctx context.Context, t tenant.ID, server, method, p string, body any, out any) (int, error) {
	if m.TenantDocker == nil {
		return 0, errNoAgent
	}
	var raw []byte
	switch b := body.(type) {
	case nil:
	case []byte:
		raw = b
	case json.RawMessage:
		raw = b
	default:
		raw, _ = json.Marshal(b)
	}
	status, data, err := m.TenantDocker(tenant.With(ctx, t), server, method, p, raw)
	if err != nil {
		return 0, err
	}
	if status >= 400 {
		var e struct{ Message string }
		_ = json.Unmarshal(data, &e)
		if e.Message == "" {
			e.Message = "The server refused the request (" + strconv.Itoa(status) + ")"
		}
		return status, errors.New(e.Message)
	}
	if out != nil && len(data) > 0 {
		if json.Unmarshal(data, out) != nil {
			return status, errors.New("The server's answer could not be read")
		}
	}
	return status, nil
}

// ownContainer is one of the tenant's containers on a server.
type ownContainer struct {
	ID      string
	Name    string
	Project string
	State   string
}

// ownContainers lists tenant t's containers on server, running or not,
// owned by label and name together (workload.OwnerOf).
func (m *Module) ownContainers(ctx context.Context, t tenant.ID, server string) ([]ownContainer, error) {
	var list []struct {
		ID     string `json:"Id"`
		Names  []string
		State  string
		Labels map[string]string
	}
	if _, err := m.docker(ctx, t, server, "GET", "/containers/json?all=true", nil, &list); err != nil {
		return nil, err
	}
	out := []ownContainer{}
	for _, c := range list {
		if len(c.Names) == 0 || workload.OwnerOf(c.Labels[workload.Label], c.Names[0]) != int64(t) {
			continue
		}
		out = append(out, ownContainer{ID: c.ID, Name: strings.TrimPrefix(c.Names[0], "/"), Project: c.Labels["com.docker.compose.project"], State: c.State})
	}
	return out, nil
}

// ownContainer finds tenant t's container id on server, checked in Core
// before the agent checks it again.
func (m *Module) ownContainer(ctx context.Context, t tenant.ID, server, id string) (ownContainer, error) {
	if !containerRef.MatchString(id) {
		return ownContainer{}, errContainerNotFound
	}
	list, err := m.ownContainers(ctx, t, server)
	if err != nil {
		return ownContainer{}, err
	}
	for _, c := range list {
		if c.ID == id {
			return c, nil
		}
	}
	return ownContainer{}, errContainerNotFound
}

// changeAllowed asks the Change Calendar (when this Core has one).
func (m *Module) changeAllowed(ctx context.Context, kind, server, label string) error {
	if m.ChangeAllowed == nil {
		return nil
	}
	return m.ChangeAllowed(tenant.AsPlatform(ctx), kind, server, label)
}

// audit records a tenant's change in the platform's trail and the
// tenant's own.
func (m *Module) audit(r *http.Request, t tenant.ID, action, resource string, err error, details map[string]any) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
		if details == nil {
			details = map[string]any{}
		}
		details["error"] = err.Error()
	}
	e := platform.Entry(r, action, resource, outcome, details)
	e.Category = "change"
	_ = both(tenant.AsPlatform(r.Context()), m.DB, t, e)
}

// ---- Stacks ----

const stackColumns = `s.id::text,s.environment_id::text,e.name,s.name,s.updated_at,s.version,s.definition`

// stackWhere limits a query to tenant $1's own inline Stacks on servers
// offered to it; $2 is the tenant's name prefix.
const stackWhere = `s.tenant_id=$1 AND $1<>1 AND starts_with(s.name,$2) AND s.configuration='' AND s.repository_id IS NULL AND s.webhook_secret=''
 AND (n.mode='shared' OR (n.mode='dedicated' AND n.tenant_id=$1))`

const stackFrom = ` FROM stacks s JOIN environments e ON e.id=s.environment_id JOIN tenant_nodes n ON n.environment_id=s.environment_id WHERE `

func (m *Module) scanStack(row pgx.Row, t tenant.ID, full bool) (TenantStack, error) {
	var s TenantStack
	var sealed string
	if err := row.Scan(&s.ID, &s.ServerID, &s.ServerName, &s.Name, &s.Updated, &s.Version, &sealed); err != nil {
		return s, err
	}
	s.Name = strings.TrimPrefix(s.Name, workload.Prefix(int64(t)))
	def := ""
	if m.Open != nil {
		var err error
		if def, err = m.Open(sealed); err != nil {
			return s, err
		}
	}
	s.Services = workload.ComposeServices(workload.WithoutSecrets(def))
	if s.Services == nil {
		s.Services = []string{}
	}
	if full {
		s.Definition = def
	}
	return s, nil
}

// OwnStacks lists the tenant's Stacks.
func (m *Module) OwnStacks(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(tenant.AsPlatform(r.Context()), `SELECT `+stackColumns+stackFrom+stackWhere+` ORDER BY lower(e.name),s.name,s.id`, int64(a.Tenant), workload.Prefix(int64(a.Tenant)))
	if err != nil {
		platform.Error(w, 500, "Could not load your Stacks")
		return
	}
	defer rows.Close()
	out := []TenantStack{}
	only, limited := tenant.Servers(r.Context())
	for rows.Next() {
		s, err := m.scanStack(rows, a.Tenant, false)
		if err != nil {
			platform.Error(w, 500, "Could not load your Stacks")
			return
		}
		if limited && !slices.Contains(only, s.ServerID) {
			continue
		}
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load your Stacks")
		return
	}
	platform.JSON(w, 200, out)
}

// ownStack loads one of tenant t's Stacks, or errStackNotFound.
func (m *Module) ownStack(ctx context.Context, t tenant.ID, id string) (TenantStack, error) {
	if !serverID.MatchString(id) {
		return TenantStack{}, errStackNotFound
	}
	s, err := m.scanStack(m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT `+stackColumns+stackFrom+stackWhere+` AND s.id::text=$3`, int64(t), workload.Prefix(int64(t)), id), t, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, errStackNotFound
	}
	if only, limited := tenant.Servers(ctx); err == nil && limited && !slices.Contains(only, s.ServerID) {
		return TenantStack{}, errStackNotFound
	}
	return s, err
}

// OwnStack reads one of the tenant's Stacks with its Compose file.
func (m *Module) OwnStack(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	s, err := m.ownStack(r.Context(), a.Tenant, r.PathValue("id"))
	if err != nil {
		stackError(w, err)
		return
	}
	platform.JSON(w, 200, s)
}

func stackError(w http.ResponseWriter, err error) {
	if errors.Is(err, errStackNotFound) {
		platform.Error(w, 404, errStackNotFound.Error())
		return
	}
	platform.Error(w, 500, "Could not load the Stack")
}

// decodeStack reads a Stack's input, at most 512 KiB.
func decodeStack(w http.ResponseWriter, r *http.Request) (StackInput, bool) {
	var in StackInput
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	if !platform.Decode(w, r, &in) {
		return in, false
	}
	if len(in.Definition) > workload.MaxComposeBytes {
		platform.Error(w, 400, "Compose files are at most 256 KB")
		return in, false
	}
	return in, true
}

// prepareStack checks a tenant's Compose file against the workload policy
// as Core will send it, and what it reserves.
func prepareStack(t tenant.ID, definition string) (workload.Footprint, error) {
	prepared, err := workload.PrepareCompose(int64(t), definition)
	if err != nil {
		return workload.Footprint{}, err
	}
	if _, err := workload.CheckCompose(int64(t), prepared); err != nil {
		return workload.Footprint{}, err
	}
	return workload.ComposeFootprint(prepared)
}

// CreateStack saves a new inline Compose Stack on one of the tenant's
// servers and deploys it.
func (m *Module) CreateStack(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	in, ok := decodeStack(w, r)
	if !ok {
		return
	}
	m.createStack(w, r, a, in)
}

// createStack is CreateStack once the input is read; an app from the
// catalog is created the same way, with the same checks (apps.go).
func (m *Module) createStack(w http.ResponseWriter, r *http.Request, a Access, in StackInput) {
	if !shortStack.MatchString(in.Name) {
		platform.Error(w, 400, "Use a Stack name of lower-case letters, digits, dashes and underscores, up to 41 characters")
		return
	}
	if !m.offered(w, r, a.Tenant, in.ServerID) {
		return
	}
	ready, err := m.ready(r.Context(), a.Tenant, in.Definition)
	if err != nil {
		work(w, err)
		return
	}
	ctx := r.Context()
	project := workload.Prefix(int64(a.Tenant)) + in.Name
	resource := "server/" + in.ServerID + "/stack/" + in.Name
	if err := m.changeAllowed(ctx, "compose.deploy", in.ServerID, project); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	if err := m.withinNetworks(ctx, a.Tenant, in.ServerID, project, ready.definition); err != nil {
		work(w, err)
		return
	}
	release, err := m.withinCaps(ctx, a.Tenant, in.ServerID, ready.need, project)
	if err != nil {
		work(w, err)
		return
	}
	defer release()
	if err := m.ensureImages(ctx, platform.CurrentUser(r).Username, a.Tenant, in.ServerID, stackImages(ready.definition), false); err != nil {
		work(w, ready.hidden(err))
		return
	}
	seal := func(s string) string { return s }
	if m.Seal != nil {
		seal = m.Seal
	}
	id := platform.ID()
	var version int
	err = m.DB.QueryRow(tenant.AsPlatform(ctx), `INSERT INTO stacks(id,environment_id,name,definition,configuration,tenant_id) VALUES($1,$2::uuid,$3,$4,'',$5) RETURNING version`,
		id, in.ServerID, project, seal(in.Definition), int64(a.Tenant)).Scan(&version)
	if err != nil {
		if strings.Contains(err.Error(), "23505") || strings.Contains(err.Error(), "duplicate key") {
			platform.Error(w, 409, "A Stack with this name exists on this server")
			return
		}
		platform.Error(w, 409, "Could not save the Stack")
		return
	}
	res := WorkResult{ID: id, Version: version, RemovedVolumes: []string{}, KeptVolumes: []string{}}
	res.Output, err = m.deployReady(ctx, a.Tenant, in.ServerID, in.Name, ready)
	m.audit(r, a.Tenant, "tenancy.stack.create", resource, err, map[string]any{"server": in.ServerID, "name": in.Name})
	if policyRefused(err) {
		// Refused by the policy on the server's state (a taken port, an
		// image that is not there): nothing ran, so nothing is kept.
		_, _ = m.DB.Exec(tenant.AsPlatform(ctx), `DELETE FROM stacks WHERE id=$1 AND tenant_id=$2`, id, int64(a.Tenant))
		work(w, err)
		return
	}
	res.Deployed = err == nil
	if err != nil {
		res.Error = err.Error()
	}
	platform.JSON(w, 201, res)
}

// deploy runs the Stack's Compose file as the tenant.
func (m *Module) deploy(ctx context.Context, t tenant.ID, server, name, definition string) (string, error) {
	if m.TenantCompose == nil {
		return "", errNoAgent
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := m.TenantCompose(tenant.With(ctx, t), server, "deploy", name, definition)
	if err != nil && err.Error() == errServerNotFound.Error() {
		err = errNoAgent
	}
	return out, err
}

// UpdateStack changes the Compose file of one of the tenant's Stacks and
// deploys it.
func (m *Module) UpdateStack(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	in, ok := decodeStack(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s, err := m.ownStack(ctx, a.Tenant, r.PathValue("id"))
	if err != nil {
		stackError(w, err)
		return
	}
	ready, err := m.ready(r.Context(), a.Tenant, in.Definition)
	if err != nil {
		work(w, err)
		return
	}
	project := workload.Prefix(int64(a.Tenant)) + s.Name
	if err := m.changeAllowed(ctx, "compose.deploy", s.ServerID, project); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	if err := m.withinNetworks(ctx, a.Tenant, s.ServerID, project, ready.definition); err != nil {
		work(w, err)
		return
	}
	release, err := m.withinCaps(ctx, a.Tenant, s.ServerID, ready.need, project)
	if err != nil {
		work(w, err)
		return
	}
	defer release()
	if err := m.ensureImages(ctx, platform.CurrentUser(r).Username, a.Tenant, s.ServerID, stackImages(ready.definition), false); err != nil {
		work(w, ready.hidden(err))
		return
	}
	seal := func(s string) string { return s }
	if m.Seal != nil {
		seal = m.Seal
	}
	var version int
	err = m.DB.QueryRow(tenant.AsPlatform(ctx), `UPDATE stacks SET definition=$3,updated_at=now(),version=version+1 WHERE id::text=$1 AND tenant_id=$2 AND version=$4 RETURNING version`,
		s.ID, int64(a.Tenant), seal(in.Definition), in.Version).Scan(&version)
	if err != nil {
		platform.Error(w, 409, "This Stack changed since you opened it. Reload it and try again.")
		return
	}
	res := WorkResult{ID: s.ID, Version: version, RemovedVolumes: []string{}, KeptVolumes: []string{}}
	res.Output, err = m.deployReady(ctx, a.Tenant, s.ServerID, s.Name, ready)
	m.audit(r, a.Tenant, "tenancy.stack.update", "server/"+s.ServerID+"/stack/"+s.Name, err, map[string]any{"server": s.ServerID, "name": s.Name})
	res.Deployed = err == nil
	if err != nil {
		res.Error = err.Error()
	}
	platform.JSON(w, 200, res)
}

// StackAction deploys, starts, stops or restarts one of the tenant's
// Stacks. Start, stop and restart act on the Stack's existing containers
// one by one, as the policy allows for each of the tenant's containers.
func (m *Module) StackAction(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	action, refresh := r.PathValue("action"), false
	switch action {
	case "deploy", "start", "stop", "restart":
	case "update":
		// Deploy, once the images its tags name now are there.
		action, refresh = "deploy", true
	default:
		platform.Error(w, 404, "Not found")
		return
	}
	ctx := r.Context()
	s, err := m.ownStack(ctx, a.Tenant, r.PathValue("id"))
	if err != nil {
		stackError(w, err)
		return
	}
	project := workload.Prefix(int64(a.Tenant)) + s.Name
	kind := "compose." + action
	if err := m.changeAllowed(ctx, kind, s.ServerID, project); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	res := WorkResult{ID: s.ID, Version: s.Version, RemovedVolumes: []string{}, KeptVolumes: []string{}}
	if action == "deploy" {
		ready, err := m.ready(ctx, a.Tenant, s.Definition)
		if err != nil {
			work(w, err)
			return
		}
		if err := m.withinNetworks(ctx, a.Tenant, s.ServerID, project, ready.definition); err != nil {
			work(w, err)
			return
		}
		release, err := m.withinCaps(ctx, a.Tenant, s.ServerID, ready.need, project)
		if err != nil {
			work(w, err)
			return
		}
		defer release()
		if err := m.ensureImages(ctx, platform.CurrentUser(r).Username, a.Tenant, s.ServerID, stackImages(ready.definition), refresh); err != nil {
			work(w, ready.hidden(err))
			return
		}
		res.Output, err = m.deployReady(ctx, a.Tenant, s.ServerID, s.Name, ready)
		m.audit(r, a.Tenant, "tenancy.stack.deploy", "server/"+s.ServerID+"/stack/"+s.Name, err, map[string]any{"server": s.ServerID, "name": s.Name})
		if err != nil {
			work(w, err)
			return
		}
		res.Deployed = true
		platform.JSON(w, 200, res)
		return
	}
	list, err := m.ownContainers(ctx, a.Tenant, s.ServerID)
	if err == nil {
		for _, c := range list {
			if c.Project != project {
				continue
			}
			if _, err = m.docker(ctx, a.Tenant, s.ServerID, "POST", "/containers/"+c.ID+"/"+action, nil, nil); err != nil {
				break
			}
		}
	}
	m.audit(r, a.Tenant, "tenancy.stack."+action, "server/"+s.ServerID+"/stack/"+s.Name, err, map[string]any{"server": s.ServerID, "name": s.Name})
	if err != nil {
		work(w, err)
		return
	}
	platform.JSON(w, 200, res)
}

// decodeRemove reads a removal's confirmation.
func decodeRemove(w http.ResponseWriter, r *http.Request) (RemoveInput, bool) {
	var in RemoveInput
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	return in, platform.Decode(w, r, &in)
}

// RemoveStack takes one of the tenant's Stacks down (its containers and
// networks), removes its own named volumes when asked, and forgets it. The
// Stack's name must be typed to confirm.
func (m *Module) RemoveStack(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	in, ok := decodeRemove(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s, err := m.ownStack(ctx, a.Tenant, r.PathValue("id"))
	if err != nil {
		stackError(w, err)
		return
	}
	if in.Confirm != s.Name {
		platform.Error(w, 400, "Type the Stack's name to confirm")
		return
	}
	project := workload.Prefix(int64(a.Tenant)) + s.Name
	if err := m.changeAllowed(ctx, "compose.down", s.ServerID, project); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	if m.TenantCompose == nil {
		work(w, errNoAgent)
		return
	}
	res := WorkResult{ID: s.ID, RemovedVolumes: []string{}, KeptVolumes: []string{}}
	downCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	res.Output, err = m.TenantCompose(tenant.With(downCtx, a.Tenant), s.ServerID, "down", s.Name, workload.WithoutSecrets(s.Definition))
	cancel()
	if err == nil && in.Volumes {
		res.RemovedVolumes, res.KeptVolumes, err = m.removeVolumes(ctx, a.Tenant, s.ServerID, func(name string, labels map[string]string) bool {
			return labels["com.docker.compose.project"] == project
		})
	}
	if err == nil {
		_, err = m.DB.Exec(tenant.AsPlatform(ctx), `DELETE FROM stacks WHERE id::text=$1 AND tenant_id=$2`, s.ID, int64(a.Tenant))
	}
	m.audit(r, a.Tenant, "tenancy.stack.remove", "server/"+s.ServerID+"/stack/"+s.Name, err,
		map[string]any{"server": s.ServerID, "name": s.Name, "removedVolumes": res.RemovedVolumes, "keptVolumes": res.KeptVolumes})
	if err != nil {
		work(w, err)
		return
	}
	platform.JSON(w, 200, res)
}

// removeVolumes removes tenant t's own named volumes on server that match
// keep: each must carry the tenant's label and name (checked here, and by
// the agent again). A volume still in use is kept. Names are answered
// without the tenant's prefix.
func (m *Module) removeVolumes(ctx context.Context, t tenant.ID, server string, match func(name string, labels map[string]string) bool) (removed, kept []string, err error) {
	removed, kept = []string{}, []string{}
	var list struct {
		Volumes []struct {
			Name   string
			Labels map[string]string
		}
	}
	if _, err := m.docker(ctx, t, server, "GET", "/volumes", nil, &list); err != nil {
		return removed, kept, err
	}
	prefix := workload.Prefix(int64(t))
	for _, v := range list.Volumes {
		if workload.OwnerOf(v.Labels[workload.Label], v.Name) != int64(t) || !match(v.Name, v.Labels) {
			continue
		}
		if _, err := m.docker(ctx, t, server, "DELETE", "/volumes/"+url.PathEscape(v.Name), nil, nil); err != nil {
			kept = append(kept, strings.TrimPrefix(v.Name, prefix))
			continue
		}
		removed = append(removed, strings.TrimPrefix(v.Name, prefix))
	}
	return removed, kept, nil
}

// ---- Containers ----

// ContainerAction starts, stops or restarts one of the tenant's
// containers.
func (m *Module) ContainerAction(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	action := r.PathValue("action")
	switch action {
	case "start", "stop", "restart":
	default:
		platform.Error(w, 404, "Not found")
		return
	}
	server := r.PathValue("id")
	if !m.offered(w, r, a.Tenant, server) {
		return
	}
	ctx := r.Context()
	c, err := m.ownContainer(ctx, a.Tenant, server, r.PathValue("container"))
	if err != nil {
		work(w, err)
		return
	}
	name := strings.TrimPrefix(c.Name, workload.Prefix(int64(a.Tenant)))
	if err := m.changeAllowed(ctx, "container."+action, server, c.Name); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	_, err = m.docker(ctx, a.Tenant, server, "POST", "/containers/"+c.ID+"/"+action, nil, nil)
	m.audit(r, a.Tenant, "tenancy.container."+action, "server/"+server+"/container/"+name, err, map[string]any{"server": server, "name": name})
	if err != nil {
		work(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// RemoveContainer removes one of the tenant's containers (stopping it
// first), and its own named volumes when asked. Its name must be typed to
// confirm.
func (m *Module) RemoveContainer(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	in, ok := decodeRemove(w, r)
	if !ok {
		return
	}
	server := r.PathValue("id")
	if !m.offered(w, r, a.Tenant, server) {
		return
	}
	ctx := r.Context()
	c, err := m.ownContainer(ctx, a.Tenant, server, r.PathValue("container"))
	if err != nil {
		work(w, err)
		return
	}
	prefix := workload.Prefix(int64(a.Tenant))
	name := strings.TrimPrefix(c.Name, prefix)
	if in.Confirm != name {
		platform.Error(w, 400, "Type the container's name to confirm")
		return
	}
	if err := m.changeAllowed(ctx, "container.remove", server, c.Name); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	// The named volumes it mounts, read before it goes.
	mounted := map[string]bool{}
	if in.Volumes {
		var inspect struct {
			Mounts []struct{ Type, Name string }
		}
		if _, err := m.docker(ctx, a.Tenant, server, "GET", "/containers/"+c.ID+"/json", nil, &inspect); err != nil {
			work(w, err)
			return
		}
		for _, mt := range inspect.Mounts {
			if mt.Type == "volume" && workload.Owns(int64(a.Tenant), mt.Name) {
				mounted[mt.Name] = true
			}
		}
	}
	res := WorkResult{RemovedVolumes: []string{}, KeptVolumes: []string{}}
	_, err = m.docker(ctx, a.Tenant, server, "DELETE", "/containers/"+c.ID+"?force=true", nil, nil)
	if err == nil && len(mounted) > 0 {
		res.RemovedVolumes, res.KeptVolumes, err = m.removeVolumes(ctx, a.Tenant, server, func(name string, _ map[string]string) bool { return mounted[name] })
	}
	m.audit(r, a.Tenant, "tenancy.container.remove", "server/"+server+"/container/"+name, err,
		map[string]any{"server": server, "name": name, "removedVolumes": res.RemovedVolumes, "keptVolumes": res.KeptVolumes})
	if err != nil {
		work(w, err)
		return
	}
	platform.JSON(w, 200, res)
}

var (
	imageRef  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+-]{0,254}$`)
	envName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}=`)
	restartOK = map[string]bool{"": true, "no": true, "always": true, "unless-stopped": true, "on-failure": true}
)

// engineBody builds the Engine API configuration of a container from the
// simple fields, with full names for the tenant's network and volumes.
func engineBody(t tenant.ID, in ContainerInput) (map[string]any, string, []string, error) {
	bad := func(s string) (map[string]any, string, []string, error) {
		return nil, "", nil, &workload.Refused{What: s}
	}
	if !imageRef.MatchString(in.Image) {
		return bad("an image name WeManageIt cannot read")
	}
	if in.MemoryMB < 4 || in.MemoryMB > 1<<20 {
		return bad("a memory limit outside 4 MiB to 1 TiB")
	}
	if in.CPUs < 0.01 || in.CPUs > 256 {
		return bad("a CPU limit outside 0.01 to 256")
	}
	if in.Pids < 1 || in.Pids > 100000 {
		return bad("a process limit outside 1 to 100000")
	}
	if !restartOK[in.Restart] {
		return bad("this restart policy")
	}
	if len(in.Ports) > 20 || len(in.Env) > 100 || len(in.Command) > 50 || len(in.Volumes) > 10 {
		return bad("this many ports, variables, arguments or volumes")
	}
	network := in.Network
	if network == "" {
		network = "default"
	}
	if !shortStack.MatchString(network) {
		return bad("this network name")
	}
	prefix := workload.Prefix(int64(t))
	h := map[string]any{
		"Memory": in.MemoryMB << 20, "NanoCpus": int64(in.CPUs * 1e9), "PidsLimit": in.Pids,
		"NetworkMode": prefix + network,
	}
	if in.Restart != "" {
		h["RestartPolicy"] = map[string]any{"Name": in.Restart}
	}
	c := map[string]any{"Image": in.Image, "HostConfig": h}
	if len(in.Env) > 0 {
		for _, e := range in.Env {
			if !envName.MatchString(e) || len(e) > 4096 {
				return bad("environment variables that are not NAME=value")
			}
		}
		c["Env"] = in.Env
	}
	if len(in.Command) > 0 {
		for _, a := range in.Command {
			if len(a) > 4096 {
				return bad("arguments longer than 4096 characters")
			}
		}
		c["Cmd"] = in.Command
	}
	if len(in.Ports) > 0 {
		exposed, bindings := map[string]any{}, map[string]any{}
		for _, p := range in.Ports {
			proto := p.Proto
			if proto == "" {
				proto = "tcp"
			}
			if (proto != "tcp" && proto != "udp") || p.Container < 1 || p.Container > 65535 || p.Host < workload.MinPort || p.Host > 65535 {
				return bad("host ports below 1024, or ports that are not ports")
			}
			key := strconv.Itoa(p.Container) + "/" + proto
			exposed[key] = map[string]any{}
			bindings[key] = append(list(bindings[key]), map[string]any{"HostPort": strconv.Itoa(p.Host)})
		}
		c["ExposedPorts"] = exposed
		h["PortBindings"] = bindings
	}
	var volumes []string
	if len(in.Volumes) > 0 {
		var mounts []any
		for _, v := range in.Volumes {
			if !shortStack.MatchString(v.Name) || !strings.HasPrefix(v.Target, "/") || path.Clean(v.Target) != v.Target || len(v.Target) > 1024 {
				return bad("volumes other than your named volumes at a clean absolute path")
			}
			mounts = append(mounts, map[string]any{"Type": "volume", "Source": prefix + v.Name, "Target": v.Target, "ReadOnly": v.ReadOnly})
			volumes = append(volumes, v.Name)
		}
		h["Mounts"] = mounts
	}
	return c, network, volumes, nil
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// CreateContainer creates one of the tenant's containers on a server from
// an image already there, and starts it.
func (m *Module) CreateContainer(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	var in ContainerInput
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if !platform.Decode(w, r, &in) {
		return
	}
	server := r.PathValue("id")
	if !shortStack.MatchString(in.Name) {
		platform.Error(w, 400, "Use a container name of lower-case letters, digits, dashes and underscores, up to 41 characters")
		return
	}
	if !m.offered(w, r, a.Tenant, server) {
		return
	}
	ctx := r.Context()
	var body any
	network, volumes := "", []string(nil)
	if len(in.Engine) > 0 {
		if in.Image != "" || in.MemoryMB != 0 || in.CPUs != 0 || in.Pids != 0 || len(in.Ports)+len(in.Env)+len(in.Command)+len(in.Volumes) > 0 || in.Network != "" || in.Restart != "" {
			platform.Error(w, 400, "Send either the simple fields or an Engine configuration, not both")
			return
		}
		body = in.Engine
	} else {
		c, n, v, err := engineBody(a.Tenant, in)
		if err != nil {
			work(w, err)
			return
		}
		body, network, volumes = c, n, v
	}
	raw, _ := json.Marshal(body)
	if len(in.Engine) > 0 {
		raw = in.Engine
	}
	// Core's own reading of what it would send, before anything is asked of
	// the server: the policy's check (the gate checks the task again), and
	// what the container reserves.
	if _, _, err := workload.Prepare(int64(a.Tenant), agentprotocol.Task{Kind: workload.KindDocker, Method: "POST", Path: "/containers/create?name=" + url.QueryEscape(in.Name), Body: raw}); err != nil {
		work(w, err)
		return
	}
	need, err := workload.ContainerFootprint(raw)
	if err != nil {
		work(w, err)
		return
	}
	resource := "server/" + server + "/container/" + in.Name
	if err := m.changeAllowed(ctx, "container.create", server, workload.Prefix(int64(a.Tenant))+in.Name); err != nil {
		platform.Error(w, 423, err.Error())
		return
	}
	release, err := m.withinCaps(ctx, a.Tenant, server, need, "")
	if err != nil {
		work(w, err)
		return
	}
	defer release()
	if err := m.ensureImages(ctx, platform.CurrentUser(r).Username, a.Tenant, server, []string{imageOf(raw)}, false); err != nil {
		work(w, err)
		return
	}
	// The simple form's network and volumes are made for the tenant when
	// missing (named and labelled by Core, checked by the policy).
	if network != "" {
		if err := m.ensure(ctx, a.Tenant, server, "network", network); err != nil {
			m.audit(r, a.Tenant, "tenancy.container.create", resource, err, map[string]any{"server": server, "name": in.Name})
			work(w, err)
			return
		}
	}
	for _, v := range volumes {
		if err := m.ensure(ctx, a.Tenant, server, "volume", v); err != nil {
			m.audit(r, a.Tenant, "tenancy.container.create", resource, err, map[string]any{"server": server, "name": in.Name})
			work(w, err)
			return
		}
	}
	var created struct {
		ID string `json:"Id"`
	}
	_, err = m.docker(ctx, a.Tenant, server, "POST", "/containers/create?name="+url.QueryEscape(in.Name), json.RawMessage(raw), &created)
	if err == nil && !containerRef.MatchString(created.ID) {
		err = errors.New("The server's answer could not be read")
	}
	if err == nil {
		if _, serr := m.docker(ctx, a.Tenant, server, "POST", "/containers/"+created.ID+"/start", nil, nil); serr != nil {
			err = errors.New("Created, but it did not start: " + serr.Error())
		}
	}
	m.audit(r, a.Tenant, "tenancy.container.create", resource, err, map[string]any{"server": server, "name": in.Name, "image": imageOf(raw)})
	if err != nil {
		work(w, err)
		return
	}
	platform.JSON(w, 201, WorkResult{ID: created.ID, Deployed: true, RemovedVolumes: []string{}, KeptVolumes: []string{}})
}

// imageOf is the image a create body names, for the audit trail.
func imageOf(raw []byte) string {
	var c struct{ Image string }
	_ = json.Unmarshal(raw, &c)
	if len(c.Image) > 255 {
		return c.Image[:255]
	}
	return c.Image
}

// maxNetworks is the most networks a tenant has on one server. Each bridge
// network takes a subnet from the Docker daemon's address pools, which the
// node's tenants and the platform share (a default daemon has about 30), so
// one tenant must not be able to take them all.
const maxNetworks = 8

// ownNetworks lists the names of tenant t's networks on server.
func (m *Module) ownNetworks(ctx context.Context, t tenant.ID, server string) ([]string, error) {
	var list []struct {
		Name   string
		Labels map[string]string
	}
	if _, err := m.docker(ctx, t, server, "GET", "/networks", nil, &list); err != nil {
		return nil, err
	}
	out := []string{}
	for _, n := range list {
		if workload.OwnerOf(n.Labels[workload.Label], n.Name) == int64(t) {
			out = append(out, n.Name)
		}
	}
	return out, nil
}

// tooManyNetworks is the refusal of a change that would pass maxNetworks.
func tooManyNetworks() error {
	return &workload.Refused{What: "more than " + strconv.Itoa(maxNetworks) + " networks on one server (remove a Stack or a network first)"}
}

// withinNetworks checks that deploying Compose project with definition
// keeps tenant t within maxNetworks on server: its other networks, and the
// ones the file uses (Compose names them project_name).
func (m *Module) withinNetworks(ctx context.Context, t tenant.ID, server, project, definition string) error {
	have, err := m.ownNetworks(ctx, t, server)
	if err != nil {
		return err
	}
	count := len(workload.ComposeNetworks(definition))
	for _, n := range have {
		if !strings.HasPrefix(n, project+"_") {
			count++
		}
	}
	if count > maxNetworks {
		return tooManyNetworks()
	}
	return nil
}

// ensure makes tenant t's network (a bridge) or volume (local) called
// short on server when it does not exist yet.
func (m *Module) ensure(ctx context.Context, t tenant.ID, server, kind, short string) error {
	full := workload.Prefix(int64(t)) + short
	switch kind {
	case "network":
		have, err := m.ownNetworks(ctx, t, server)
		if err != nil {
			return err
		}
		for _, n := range have {
			if n == full {
				return nil
			}
		}
		if len(have) >= maxNetworks {
			return tooManyNetworks()
		}
		_, err = m.docker(ctx, t, server, "POST", "/networks/create", map[string]any{"Name": short, "Driver": "bridge"}, nil)
		return err
	default:
		var list struct{ Volumes []struct{ Name string } }
		if _, err := m.docker(ctx, t, server, "GET", "/volumes", nil, &list); err != nil {
			return err
		}
		for _, v := range list.Volumes {
			if v.Name == full {
				return nil
			}
		}
		_, err := m.docker(ctx, t, server, "POST", "/volumes/create", map[string]any{"Name": short, "Driver": "local"}, nil)
		return err
	}
}
