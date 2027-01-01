package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Contributions put API 3 plugins outside their own page: container
// panels, an Identity & access tab, a panel on a person, alert types, Procedure steps,
// Resource Sync tables, vulnerability ingress evidence and containment.
// Core's modules reach them through the adapters below, so none of them
// knows any plugin.

// Contribution is a place an installed plugin adds to, for the browser.
type Contribution struct {
	Plugin string `json:"plugin"`
	Name   string `json:"name"`
	// Kind is containerPanel, identityTab, personPanel, procedureStep, syncKind,
	// containment, alert, flowStep, event, publish, mesh, siteRoute,
	// network, secretRotator, signOn or workCustomer.
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Label string `json:"label"`
	// Fields are what a containment or Flow step asks for; Outputs what a
	// Flow step returns or an event carries (API 4).
	Fields      []pluginkit.Field  `json:"fields,omitempty"`
	Outputs     []pluginkit.Output `json:"outputs,omitempty"`
	Description string             `json:"description,omitempty"`
	// Level is the alert an event raises, if any.
	Level       string          `json:"level,omitempty"`
	Connections []ConnectionRef `json:"connections"`
}

// ConnectionRef names a connection; ID is "" for a plugin with one.
type ConnectionRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (m *Module) registerContributions(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/contributions", m.listContributions)
	m.registerTools(mux)
	mux.HandleFunc("POST /api/plugins/{id}/identity-tab", m.identityTab)
	mux.HandleFunc("POST /api/plugins/{id}/person-panel", m.personPanel)
	// Under /api/environments/{id}, so the server's own access rules apply.
	mux.HandleFunc("POST /api/environments/{id}/plugin-panels/{plugin}", m.containerPanel)
}

// extended lists installed API 3 plugins with their configured
// connections.
func (m *Module) extended(ctx context.Context) ([]Installed, map[string][]ConnectionRef, error) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := []Installed{}
	conns := map[string][]ConnectionRef{}
	for _, p := range list {
		if p.Manifest.API < 3 || (p.Manifest.Contributes == nil && len(p.Manifest.Events) == 0) {
			continue
		}
		if p.Manifest.Contributes == nil {
			// Events alone (API 4): the adapters below find nothing else.
			p.Manifest.Contributes = &pluginkit.Contributes{}
		}
		refs := []ConnectionRef{}
		if p.Manifest.Connection.Multiple {
			named, _, err := m.Connections(ctx, &p)
			if err != nil {
				return nil, nil, err
			}
			for _, c := range named {
				if c.Configured {
					refs = append(refs, ConnectionRef{ID: c.ID, Name: c.Name})
				}
			}
		} else if p.Configured {
			refs = append(refs, ConnectionRef{Name: p.Manifest.Name})
		}
		out = append(out, p)
		conns[p.ID] = refs
	}
	return out, conns, nil
}

// Contributions lists what installed plugins add outside their pages.
func (m *Module) Contributions(ctx context.Context) ([]Contribution, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []Contribution{}
	for _, p := range list {
		c := p.Manifest.Contributes
		add := func(kind, id, label string, fields []pluginkit.Field) {
			out = append(out, Contribution{Plugin: p.ID, Name: p.Manifest.Name, Kind: kind, ID: id, Label: label, Fields: fields, Connections: conns[p.ID]})
		}
		if c.ContainerPanel != nil {
			add("containerPanel", "", c.ContainerPanel.Label, nil)
		}
		if c.IdentityTab != nil {
			add("identityTab", "", c.IdentityTab.Label, nil)
		}
		if x := p.Manifest.PersonPanel(); x != nil {
			add("personPanel", "", x.Label, nil)
			// Only the instance's own: a workspace's connection must not
			// speak about people to administrators.
			if out[len(out)-1].Connections, err = m.instanceConnections(ctx, &p); err != nil {
				return nil, err
			}
		}
		if c.WorkIssuePanel != nil && p.Manifest.API >= 13 {
			add("workIssuePanel", "", c.WorkIssuePanel.Label, nil)
		}
		if p.Manifest.API >= 16 {
			for _, f := range c.WorkFieldTypes {
				add("workFieldType", f.ID, f.Label, nil)
			}
			if c.WorkCardBadges != nil {
				add("workCardBadges", "", c.WorkCardBadges.Label, nil)
			}
			for _, g := range c.WorkGadgets {
				add("workGadget", g.ID, g.Label, nil)
			}
			for _, f := range c.WorkRequestForms {
				add("workRequestForm", f.ID, f.Label, f.Fields)
			}
		}
		for _, s := range c.ProcedureSteps {
			add("procedureStep", "plugin:"+p.ID+":"+s.ID, s.Label, nil)
		}
		for _, k := range c.SyncKinds {
			add("syncKind", k.Kind, k.Label, nil)
		}
		if c.Containment != nil {
			add("containment", "", c.Containment.Label, c.Containment.Fields)
		}
		if c.Publish != nil && p.Manifest.API >= 14 {
			add("publish", "", c.Publish.Label, nil)
		}
		if c.Mesh != nil && p.Manifest.API >= 14 {
			add("mesh", "", "Mesh peers, routes and groups", nil)
		}
		if c.SiteRoute != nil && p.Manifest.API >= 17 {
			add("siteRoute", "", c.SiteRoute.Label, nil)
		}
		if c.Network != nil && p.Manifest.API >= 22 {
			add("network", "", c.Network.Label, nil)
		}
		if x := p.Manifest.SignOn(); x != nil {
			add("signOn", "", x.Label, nil)
		}
		if x := p.Manifest.WorkCustomer(); x != nil {
			add("workCustomer", "", x.Label, nil)
		}
		for _, r := range p.Manifest.SecretRotators() {
			add("secretRotator", pluginkit.NotifyKind(p.ID, r.ID), r.Label, nil)
		}
		for _, a := range c.Alerts {
			add("alert", AlertType(p.ID, a.Type), a.Label, nil)
		}
		// API 4: Flow steps, events for triggers, and the alerts events raise.
		for _, s := range c.FlowSteps {
			add("flowStep", "plugin:"+p.ID+":"+s.ID, s.Label, s.Inputs)
			out[len(out)-1].Outputs, out[len(out)-1].Description = s.Outputs, s.Description
		}
		for _, e := range p.Manifest.Events {
			add("event", e.ID, e.Label, nil)
			out[len(out)-1].Outputs = e.Fields
			if e.Alert != nil {
				out[len(out)-1].Level = e.Alert.Describe()
				add("alert", AlertType(p.ID, e.ID), e.Label, nil)
			}
		}
	}
	return out, nil
}

// AlertType is the alert type of a plugin's declared type.
func AlertType(plugin, kind string) string { return "plugin:" + plugin + ":" + kind }

func (m *Module) listContributions(w http.ResponseWriter, r *http.Request) {
	out, err := m.Contributions(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load plugin contributions")
		return
	}
	if platform.CurrentUser(r).Role != "admin" {
		// Others see only container panels and Work extensions, the places
		// they can use.
		kept := []Contribution{}
		for _, c := range out {
			if c.Kind == "containerPanel" || strings.HasPrefix(c.Kind, "work") {
				kept = append(kept, publicContribution(c))
			}
		}
		out = kept
	}
	platform.JSON(w, 200, out)
}

// publicContribution is what non-administrators see of a contribution:
// connections by ID only, numbered rather than named, and no form
// definitions (the support portal reads a desk's forms from its desk).
func publicContribution(c Contribution) Contribution {
	conns := make([]ConnectionRef, len(c.Connections))
	for i, x := range c.Connections {
		conns[i] = ConnectionRef{ID: x.ID, Name: fmt.Sprintf("Connection %d", i+1)}
	}
	c.Connections = conns
	if c.Kind == "workRequestForm" {
		c.Fields = nil
	}
	return c
}

// PanelInput is a contributed panel's input.
type PanelInput struct {
	Connection string         `json:"connection,omitempty"`
	Args       map[string]any `json:"args"`
}

// panelArg is a container panel's argument name; panelContainer a
// container's name.
var (
	panelArg       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)
	panelContainer = regexp.MustCompile(`^/?[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

// checkPanelArgs keeps a container panel's arguments to a few short
// scalars, with the container named as containers are.
func checkPanelArgs(args map[string]any) error {
	if len(args) > 20 {
		return errors.New("A panel takes up to 20 arguments")
	}
	for k, v := range args {
		if !panelArg.MatchString(k) {
			return fmt.Errorf("%q is not a panel argument", k)
		}
		switch x := v.(type) {
		case string:
			if len(x) > 512 || (k == "container" && !panelContainer.MatchString(x)) {
				return fmt.Errorf("%s is not valid", k)
			}
		case float64, bool, nil:
		default:
			return fmt.Errorf("%s must be text, a number or true or false", k)
		}
	}
	return nil
}

// containerPanel draws a plugin's panel for one container. Anyone who may
// read the server's containers may read it: it runs for them, so its read
// handler cannot change anything (host.go), and the panel's actions are
// handler calls, which need an administrator.
func (m *Module) containerPanel(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	var in PanelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkPanelArgs(in.Args); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	env := r.PathValue("id")
	if m.Host.Environment != nil {
		if err := m.Host.Environment(r.Context(), env); err != nil {
			platform.Error(w, 404, "Environment unavailable")
			return
		}
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("plugin"))
	if err != nil || p.Manifest.API < 3 || p.Manifest.Contributes == nil || p.Manifest.Contributes.ContainerPanel == nil {
		platform.Error(w, 404, "This plugin adds no container panel")
		return
	}
	args := in.Args
	if args == nil {
		args = map[string]any{}
	}
	args["environmentId"] = env
	m.panel(w, r, &p, p.Manifest.Contributes.ContainerPanel.Source, in.Connection, args)
}

func (m *Module) identityTab(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PanelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil || p.Manifest.API < 3 || p.Manifest.Contributes == nil || p.Manifest.Contributes.IdentityTab == nil {
		platform.Error(w, 404, "This plugin adds no identity tab")
		return
	}
	m.panel(w, r, &p, p.Manifest.Contributes.IdentityTab.Source, in.Connection, in.Args)
}

// PersonPanelInput names the person whose page is open.
type PersonPanelInput struct {
	Connection string `json:"connection,omitempty"`
	UserID     string `json:"userId"`
}

// personPanel draws what a plugin adds to one person's page (API 28), for
// administrators. The handler gets the person's ID and nothing else.
func (m *Module) personPanel(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PersonPanelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil || p.Manifest.PersonPanel() == nil {
		platform.Error(w, 404, "This plugin adds no panel to people")
		return
	}
	conns, err := m.instanceConnections(r.Context(), &p)
	if err != nil {
		platform.Error(w, 500, "Could not load the plugin's connections")
		return
	}
	if !slices.ContainsFunc(conns, func(c ConnectionRef) bool { return c.ID == in.Connection }) {
		platform.Error(w, 404, "Connection not found")
		return
	}
	var known bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`, in.UserID).Scan(&known); err != nil {
		platform.Error(w, 500, "Could not load the person")
		return
	}
	if !known {
		platform.Error(w, 404, "User not found")
		return
	}
	m.panel(w, r, &p, p.Manifest.PersonPanel().Source, in.Connection, map[string]any{"userId": in.UserID})
}

func (m *Module) panel(w http.ResponseWriter, r *http.Request, p *Installed, source, conn string, args map[string]any) {
	u := platform.CurrentUser(r)
	ctx := withInvocation(r.Context(), invocation{Connection: conn, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}})
	res, err := m.Run(ctx, p.ID, source, args)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if u.Role != "admin" {
		// The handler's logs are for administrators.
		res.Logs = ""
	}
	platform.JSON(w, 200, res)
}

// WorkIssuePanel runs a plugin's Work issue panel for the person of r;
// Work checks they may browse the issue first and gives the arguments.
// It answers as containerPanel does: the handler's result, or 404 when
// the plugin adds no issue panel.
func (m *Module) WorkIssuePanel(w http.ResponseWriter, r *http.Request, plugin, conn string, args map[string]any) {
	p, _, err := m.Plugin(r.Context(), plugin)
	if err != nil || p.Manifest.API < 13 || p.Manifest.Contributes == nil || p.Manifest.Contributes.WorkIssuePanel == nil {
		platform.Error(w, 404, "This plugin adds no issue panel")
		return
	}
	m.panel(w, r, &p, p.Manifest.Contributes.WorkIssuePanel.Source, conn, args)
}

// background runs a handler for Core itself: no caller, no page.
func (m *Module) runFor(ctx context.Context, p *Installed, conn, handler string, args map[string]any, out io.Writer) (json.RawMessage, error) {
	res, err := m.Run(withInvocation(ctx, invocation{Connection: conn, Log: out, ForCore: true}), p.ID, handler, args)
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	return res.Result, nil
}

// Ingress is how a workload is reached through a plugin's ingress, as
// vulnerability priorities take it.
type Ingress struct {
	Level  string     `json:"level"`
	Detail string     `json:"detail"`
	Source string     `json:"source"`
	AsOf   *time.Time `json:"asOf"`
	Stale  bool       `json:"stale"`
	// Target is the address the proxy sends to and Tunnel whether it
	// reaches the workload through a tunnel agent (optional, for Network
	// Paths).
	Target string `json:"target,omitempty"`
	Tunnel bool   `json:"tunnel,omitempty"`
}

var ingressRank = map[string]int{"unauthenticated": 3, "authenticated": 2, "private": 1}

// Exposure merges every contributed exposure source: for each workload
// (server-ID/container, or server-ID/#host) the most exposed way in, and
// the servers whose evidence is incomplete, with why. A source that fails
// is reported, and the others still count.
func (m *Module) Exposure(ctx context.Context) (map[string]Ingress, map[string]string, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, nil, err
	}
	workloads, incomplete := map[string]Ingress{}, map[string]string{}
	var failures []string
	for i := range list {
		p := &list[i]
		x := p.Manifest.Contributes.Exposure
		if x == nil {
			continue
		}
		for _, c := range conns[p.ID] {
			raw, err := m.runFor(ctx, p, c.ID, x.Source, nil, nil)
			if err != nil {
				failures = append(failures, p.Manifest.Name+" ("+c.Name+"): "+err.Error())
				continue
			}
			var ev struct {
				Workloads  map[string]Ingress `json:"workloads"`
				Incomplete map[string]string  `json:"incomplete"`
			}
			if err := json.Unmarshal(raw, &ev); err != nil {
				failures = append(failures, p.Manifest.Name+": its exposure evidence is not valid")
				continue
			}
			for k, in := range ev.Workloads {
				if _, ok := ingressRank[in.Level]; !ok {
					continue
				}
				if old, ok := workloads[k]; !ok || ingressRank[in.Level] > ingressRank[old.Level] {
					workloads[k] = in
				}
			}
			for k, why := range ev.Incomplete {
				if incomplete[k] == "" {
					incomplete[k] = why
				}
			}
		}
	}
	if len(failures) > 0 {
		return workloads, incomplete, errors.New(strings.Join(failures, "; "))
	}
	return workloads, incomplete, nil
}

// containmentSpec is what a mitigation stores: the plugin, its
// connection and the values its fields asked for.
type containmentSpec struct {
	Plugin     string         `json:"plugin"`
	Connection string         `json:"connection"`
	Values     map[string]any `json:"values"`
}

func (m *Module) containment(ctx context.Context, spec json.RawMessage) (*Installed, containmentSpec, error) {
	var s containmentSpec
	if err := json.Unmarshal(spec, &s); err != nil || s.Plugin == "" {
		return nil, s, errors.New("Choose the plugin that restricts access")
	}
	p, _, err := m.Plugin(ctx, s.Plugin)
	if err != nil || p.Manifest.API < 3 || p.Manifest.Contributes == nil || p.Manifest.Contributes.Containment == nil {
		return nil, s, errors.New("That plugin cannot restrict access")
	}
	if s.Values == nil {
		s.Values = map[string]any{}
	}
	return &p, s, nil
}

// ValidateContainment checks a mitigation's containment with its plugin.
func (m *Module) ValidateContainment(ctx context.Context, spec json.RawMessage) error {
	p, s, err := m.containment(ctx, spec)
	if err != nil {
		return err
	}
	_, err = m.runFor(ctx, p, s.Connection, p.Manifest.Contributes.Containment.Validate, s.Values, nil)
	return err
}

// ApplyContainment restricts access when a mitigation is approved.
func (m *Module) ApplyContainment(ctx context.Context, exceptionID string, spec json.RawMessage, until time.Time) error {
	p, s, err := m.containment(ctx, spec)
	if err != nil {
		return err
	}
	args := map[string]any{"exceptionId": exceptionID, "until": until.UTC().Format(time.RFC3339), "values": s.Values}
	_, err = m.runFor(ctx, p, s.Connection, p.Manifest.Contributes.Containment.Apply, args, nil)
	return err
}

// ReleaseContainment restores access when a mitigation ends. Every plugin
// with containment is told, since only the one that applied it knows it.
func (m *Module) ReleaseContainment(ctx context.Context, exceptionID, reason string) error {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return err
	}
	var failures []string
	for i := range list {
		p := &list[i]
		if p.Manifest.Contributes.Containment == nil {
			continue
		}
		for _, c := range conns[p.ID] {
			if _, err := m.runFor(ctx, p, c.ID, p.Manifest.Contributes.Containment.Release, map[string]any{"exceptionId": exceptionID, "reason": reason}, nil); err != nil {
				failures = append(failures, p.Manifest.Name+": "+err.Error())
			}
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

// ProcedureTarget is something a contributed Procedure step can run on.
type ProcedureTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is the step's action, plugin:<plugin>:<step>.
	Kind string `json:"kind"`
}

// ProcedureTargets lists every contributed step's targets. A target's ID
// carries its connection: <connection>|<target>.
func (m *Module) ProcedureTargets(ctx context.Context) ([]ProcedureTarget, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []ProcedureTarget{}
	for i := range list {
		p := &list[i]
		for _, s := range p.Manifest.Contributes.ProcedureSteps {
			for _, c := range conns[p.ID] {
				raw, err := m.runFor(ctx, p, c.ID, s.Targets, nil, nil)
				if err != nil {
					continue
				}
				var targets []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}
				_ = json.Unmarshal(raw, &targets)
				for _, t := range targets {
					name := t.Name
					if p.Manifest.Connection.Multiple {
						name += " (" + c.Name + ")"
					}
					out = append(out, ProcedureTarget{ID: c.ID + "|" + t.ID, Name: name, Kind: "plugin:" + p.ID + ":" + s.ID})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// PrepareProcedure prepares a contributed step (action plugin:<plugin>:
// <step>) on a target as a plugin.job Execution.
func (m *Module) PrepareProcedure(ctx context.Context, action, target string) (jobs.Prepared, error) {
	rest, ok := strings.CutPrefix(action, "plugin:")
	plugin, step, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 {
		return jobs.Prepared{}, fmt.Errorf("Unknown step %q", action)
	}
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil || p.Manifest.API < 3 || p.Manifest.Contributes == nil {
		return jobs.Prepared{}, fmt.Errorf("The plugin for step %q is not installed", action)
	}
	for _, s := range p.Manifest.Contributes.ProcedureSteps {
		if s.ID != step {
			continue
		}
		conn, id, _ := strings.Cut(target, "|")
		return jobs.Prepare("plugin.job", "plugin:"+p.ID, p.Manifest.Name+": "+s.Label,
			jobPayload{Plugin: p.ID, Handler: s.Run, Args: map[string]any{"target": id}, Connection: conn})
	}
	return jobs.Prepared{}, fmt.Errorf("%s has no step %q", p.Manifest.Name, step)
}

// SyncKind is a Resource Sync table a plugin declares.
type SyncKind struct {
	Kind   string
	Label  string
	Plugin *Installed
	Spec   pluginkit.SyncKind
	// Connections by name, for declarations that name one.
	Connections map[string]string
}

// SyncKinds lists the Resource Sync tables plugins declare, by kind.
func (m *Module) SyncKinds(ctx context.Context) (map[string]SyncKind, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]SyncKind{}
	for i := range list {
		p := &list[i]
		for _, k := range p.Manifest.Contributes.SyncKinds {
			byName := map[string]string{}
			for _, c := range conns[p.ID] {
				byName[c.Name] = c.ID
			}
			out[k.Kind] = SyncKind{Kind: k.Kind, Label: k.Label, Plugin: p, Spec: k, Connections: byName}
		}
	}
	return out, nil
}

// SyncPlan is what a plugin says applying a declaration would do.
type SyncPlan struct {
	// State is the declaration as the plugin normalized it; Core compares
	// its digest with what it applied last.
	State     string   `json:"state"`
	Conflicts []string `json:"conflicts"`
	Notes     []string `json:"notes"`
	// Drift is set when the service differs from what was applied, so an
	// unchanged declaration is applied again.
	Drift []string `json:"drift"`
	// ConnectionID is the connection the declaration names.
	ConnectionID string `json:"-"`
}

// connection finds the connection a declaration names.
func (k SyncKind) connection(decl map[string]any) (string, error) {
	if !k.Plugin.Manifest.Connection.Multiple {
		return "", nil
	}
	name, _ := decl["connection"].(string)
	id, ok := k.Connections[name]
	if !ok {
		return "", fmt.Errorf("connection %q is not a %s connection", name, k.Plugin.Manifest.Name)
	}
	return id, nil
}

// PlanSync asks the plugin to plan a declaration. owner names the
// declaration for ownership (sync/name).
func (m *Module) PlanSync(ctx context.Context, k SyncKind, owner string, decl map[string]any) (SyncPlan, error) {
	conn, err := k.connection(decl)
	if err != nil {
		return SyncPlan{}, err
	}
	raw, err := m.runFor(ctx, k.Plugin, conn, k.Spec.Plan, map[string]any{"owner": owner, "declaration": decl}, nil)
	if err != nil {
		return SyncPlan{}, err
	}
	var p SyncPlan
	if err := json.Unmarshal(raw, &p); err != nil || p.State == "" {
		return SyncPlan{}, errors.New(k.Plugin.Manifest.Name + " returned no plan")
	}
	p.ConnectionID = conn
	return p, nil
}

// ApplySync applies a declaration planned for connection conn, its log
// going to out.
func (m *Module) ApplySync(ctx context.Context, k SyncKind, conn, owner string, decl map[string]any, out io.Writer) error {
	_, err := m.runFor(ctx, k.Plugin, conn, k.Spec.Apply, map[string]any{"owner": owner, "declaration": decl}, out)
	return err
}

// ReleaseSync stops owning what a removed declaration owned on
// connection conn.
func (m *Module) ReleaseSync(ctx context.Context, k SyncKind, conn, owner string) error {
	_, err := m.runFor(ctx, k.Plugin, conn, k.Spec.Release, map[string]any{"owner": owner}, nil)
	return err
}
