package pluginkit

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Plugin API 3 lets a plugin extend Core: background schedules, a start-up
// handler, public hooks, host functions beyond its own storage, and places
// outside its page (contributions). See docs/design/plugin-api-3.md.

// Schedule runs a read or job handler on an interval, per connection.
type Schedule struct {
	Handler string `json:"handler"`
	// Every is a Go duration from 1m to 24h, such as 15m.
	Every string `json:"every"`
}

// Interval is the schedule's interval, or zero when it is not valid.
func (s Schedule) Interval() time.Duration {
	d, err := time.ParseDuration(s.Every)
	if err != nil || d < time.Minute || d > 24*time.Hour {
		return 0
	}
	return d
}

// Hook is public ingress: POST /hooks/plugins/<plugin>/<hook>/<connection>/
// <key> calls Handler with the request's body and headers. Core checks the
// connection's hook key first; the handler may check the caller further.
// A hook run acts for nobody: it gets no WeManageIt credentials and none of
// the host functions in HookHost unless the hook asks for them below, which
// the install review shows.
type Hook struct {
	ID      string `json:"id"`
	Handler string `json:"handler"`
	// Authorization passes the request's Authorization header to the
	// handler, for a service that signs in with its own token.
	Authorization bool `json:"authorization,omitempty"`
	// Host names the HookHost groups the hook may use; each needs the
	// matching entry in the manifest's host, except secrets.
	Host []string `json:"host,omitempty"`
	// ActAs "installer" runs the hook as the administrator who installed
	// the plugin, while they still are one, so ctx.wmi and relayed hosts
	// work.
	ActAs string `json:"actAs,omitempty"`
}

// HookHost are the host function groups a hook must ask for, with the
// manifest host entry each needs ("" for none).
var HookHost = map[string]string{"secrets": "", "identity": "identity.read", "containers": "containers", "backups": "backups.restore"}

// Contributes are the places outside its page a plugin adds to.
type Contributes struct {
	// Alerts are alert types the plugin raises through ctx.alerts.
	Alerts []AlertType `json:"alerts,omitempty"`
	// ContainerPanel is a panel on every container, and IdentityTab a tab
	// under Identity & access; both are drawn from a view handler.
	ContainerPanel *Panel `json:"containerPanel,omitempty"`
	IdentityTab    *Panel `json:"identityTab,omitempty"`
	// PersonPanel is a panel on a person's page there (API 28, api28.go).
	PersonPanel *Panel `json:"personPanel,omitempty"`
	// WorkIssuePanel is a panel on every Work issue (API 13): its read
	// handler runs for the person looking, with the issue's key, project,
	// type, status, labels and summary, never its description or comments.
	WorkIssuePanel *Panel `json:"workIssuePanel,omitempty"`
	// API 16 (api16.go): Work custom field types, board card badges,
	// dashboard gadgets and request-type forms.
	WorkFieldTypes   []WorkFieldType   `json:"workFieldTypes,omitempty"`
	WorkCardBadges   *WorkCardBadges   `json:"workCardBadges,omitempty"`
	WorkGadgets      []WorkGadget      `json:"workGadgets,omitempty"`
	WorkRequestForms []WorkRequestForm `json:"workRequestForms,omitempty"`
	// ProcedureSteps are step types Procedures can run.
	ProcedureSteps []ProcedureStep `json:"procedureSteps,omitempty"`
	// SyncKinds are tables a Resource Sync can declare, such as
	// [[pangolin_blueprint]].
	SyncKinds []SyncKind `json:"syncKinds,omitempty"`
	// Exposure feeds vulnerability priorities with ingress evidence.
	Exposure *Exposure `json:"exposure,omitempty"`
	// Containment restricts access to a workload while a vulnerability
	// mitigation lasts.
	Containment *Containment `json:"containment,omitempty"`
	// Cutover lets recovery plans change DNS records or routes, and show a
	// maintenance page, through the plugin (API 12, docs/RECOVERY.md#cutover).
	Cutover *Cutover `json:"cutover,omitempty"`
	// Publish and Mesh feed Network Paths (API 14, api14.go).
	Publish *Publish `json:"publish,omitempty"`
	Mesh    *Mesh    `json:"mesh,omitempty"`
	// FlowSteps are steps Flows can run, with typed inputs and outputs
	// (API 4, see api4.go).
	FlowSteps []FlowStep `json:"flowSteps,omitempty"`
	// FlowTemplates are Flow templates the plugin ships (API 17, api17.go).
	FlowTemplates []FlowTemplateRef `json:"flowTemplates,omitempty"`
	// SiteRoute sends a Docs public site's own host name to WeManageIt
	// through the plugin (API 17, siteroute.go).
	SiteRoute *SiteRoute `json:"siteRoute,omitempty"`
	// Network lists DHCP leases and keeps DNS records for the network
	// inventory (API 22, network.go).
	Network *Network `json:"network,omitempty"`
	// SecretRotators rotate tokens a provider issues, for Secrets
	// Management (API 23, api23.go).
	SecretRotators []SecretRotator `json:"secretRotators,omitempty"`
	// SignOn registers apps with an identity provider (API 24, signon.go).
	SignOn *SignOn `json:"signOn,omitempty"`
	// WorkCustomer tells agents about a request's customer (API 24,
	// workcustomer.go).
	WorkCustomer *WorkCustomer `json:"workCustomer,omitempty"`
	// QuietTimes says when Servers are to be left alone (API 26, api26.go).
	QuietTimes *QuietTimes `json:"quietTimes,omitempty"`
	// Tools are read handlers the assistant, MCP clients and the CLI may
	// run by name (API 20, tools.go).
	Tools []Tool `json:"tools,omitempty"`
	// Apps are applications the plugin manages and knows the releases of,
	// such as Mailcow, so a release that fixes vulnerability findings can
	// be offered (API 5).
	Apps []App `json:"apps,omitempty"`
	// Images are the images the plugin's own deployment runs, so a catalog
	// version that runs other images can fix their findings (API 5).
	Images []PluginImage `json:"images,omitempty"`
	// API 6 (see api6.go): assets and relations for the inventory,
	// provisioners for Core's editors, import providers, and compliance
	// fact collectors, checks and benchmarks.
	Assets               *AssetsContribution   `json:"assets,omitempty"`
	Provisioners         []Provisioner         `json:"provisioners,omitempty"`
	Imports              []ImportProvider      `json:"imports,omitempty"`
	ComplianceFacts      []ComplianceFact      `json:"complianceFacts,omitempty"`
	ComplianceChecks     []ComplianceCheck     `json:"complianceChecks,omitempty"`
	ComplianceBenchmarks []ComplianceBenchmark `json:"complianceBenchmarks,omitempty"`
	// Search are types the plugin makes searchable in Core's search
	// (search.go).
	Search []SearchType `json:"search,omitempty"`
	// Costs sends cost lines to the Cost view (API 6, api6.go).
	Costs *CostsContribution `json:"costs,omitempty"`
	// Notify adds event types, sources, Channel providers and templates to
	// Notifications (API 8, api8.go).
	Notify *Notify `json:"notify,omitempty"`
}

// App is an application a plugin manages. Core matches it to Compose
// projects whose name matches Project and where a service's image matches
// one of Images (path patterns such as ghcr.io/mailcow/*). Releases, a read
// handler given {environmentId, project, services: {service: image}},
// answers {version, releases: [{version, date, security, url, notes,
// images: {service: reference}}]}. A release is applied by Update, a
// contributed Procedure step run with {target, version}, or without one by
// changing the services' images in the saved stack or its Git repository.
type App struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Project  string   `json:"project"`
	Images   []string `json:"images"`
	Releases string   `json:"releases"`
	Update   string   `json:"update,omitempty"`
}

// PluginImage is an image a plugin's deployment runs as a service.
type PluginImage struct {
	Service   string `json:"service"`
	Reference string `json:"reference"`
}

// AlertType is an alert type a plugin raises.
type AlertType struct {
	Type  string `json:"type"`
	Label string `json:"label"`
}

// Panel is a contributed screen drawn from a view handler's blocks.
type Panel struct {
	Label  string `json:"label"`
	Source string `json:"source"`
}

// ProcedureStep is a step type: Targets lists what it can run on, and Run
// (a job handler) runs it with {target}.
type ProcedureStep struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Targets string `json:"targets"`
	Run     string `json:"run"`
}

// SyncKind is a Resource Sync table. Plan reads a declaration and says
// what applying would do; Apply applies it as a job; Release stops owning
// what a removed declaration owned.
type SyncKind struct {
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	Plan    string `json:"plan"`
	Apply   string `json:"apply"`
	Release string `json:"release"`
}

// Exposure is a read handler returning {workloads, incomplete}.
type Exposure struct {
	Source string `json:"source"`
}

// Containment is a network-access mitigation: Fields are asked for when
// the mitigation is requested, Validate checks them, Apply restricts
// access when the mitigation is approved and Release restores it.
type Containment struct {
	Label    string  `json:"label"`
	Fields   []Field `json:"fields"`
	Validate string  `json:"validate"`
	Apply    string  `json:"apply"`
	Release  string  `json:"release"`
}

// Cutover is how a recovery plan switches traffic through the plugin, such
// as DNS records at a DNS host or routes at a reverse proxy. Records, a
// read handler, lists what may be switched: {zones: [{id, name, records:
// [{id, type, name, content, ttl, outside}]}]}, where outside says public
// DNS shows content as it is, so Core can check the change from outside.
// Apply, a write handler, is given {key, changes: [{zone, id, type, name,
// from, to, ttl}]} and changes exactly those records, each only while it
// still holds from; it answers {results: [{id, ok, content, ttl, error}]}.
// Maintenance, an optional write handler, is given {key, on, records:
// [{zone, id, name}]} and puts a maintenance page in front of those
// records, or takes it away. Core calls them only for records a plan
// names; key is the same for a retry, so a plugin can answer it once.
type Cutover struct {
	Label       string `json:"label"`
	Records     string `json:"records"`
	Apply       string `json:"apply"`
	Maintenance string `json:"maintenance,omitempty"`
}

// HostFunctions are what a plugin may ask for in "host", with how the
// install review describes each.
var HostFunctions = map[string]string{
	"alerts":          "Raise and resolve its alerts through your Alerters",
	"audit":           "Write entries to the audit log",
	"backups.restore": "Read and run reviewed backup restore plans",
	"servers.read":    "Read how the Servers chosen under Quiet Times are doing: name, load, disk, open alerts, last backup and quiet time",
	"backups.read":    "Read which servers, volumes and containers backups protect, with their last copy and restore test",
	"containers":      "Deploy, replace and remove containers on servers, as the administrator using it",
	"exposure":        "Tell vulnerability priorities how workloads are reached",
	"search":          "Add documents to Core's search, seen only by those its search types allow",
	"identity.read":   "Read people, their status, identity-provider subjects and groups",
	"identity.roles":  "Grant and revoke viewer or operator roles (never administrator)",
	"logs":            "Write log lines to the Observability log store, labelled with the plugin and connection",
	"metrics":         "Write metric samples to the Observability metric store, labelled with the plugin and connection",
	"files":           "Read, and with its own right write, files in the folders its connection names on a server, through that server's agent",
	"legacy":          "Read its settings from an earlier WeManageIt that had it built in, and recreate its connections",
}

// connectionFieldTypes are setup-only field types (API 3): a CA
// certificate the handlers trust, and the name of a shared value Core
// resolves.
var connectionFieldTypes = map[string]bool{"certificate": true, "sharedValue": true}

// HostAllowed says whether the plugin declared a host function.
func (m *Manifest) HostAllowed(name string) bool {
	return contains(m.Host, name)
}

// Grants lists what the plugin may do, one key each, sorted: operations
// (operation:<name>), host functions (host:<name>), egress
// (egress:<entry>), and hooks with what each asks for (hook:<id>,
// hook:<id>:authorization, hook:<id>:host:<group>, hook:<id>:actAs:<who>).
// An update that adds a key needs the administrator's consent; the web
// client lists them the same way (Marketplace.tsx).
func (m *Manifest) Grants() []string {
	out := []string{}
	for _, o := range m.Operations() {
		out = append(out, "operation:"+o)
	}
	for _, h := range m.Host {
		out = append(out, "host:"+h)
	}
	for _, e := range m.Egress {
		out = append(out, "egress:"+e)
	}
	for _, h := range m.Hooks {
		out = append(out, "hook:"+h.ID)
		if h.Authorization {
			out = append(out, "hook:"+h.ID+":authorization")
		}
		for _, g := range h.Host {
			out = append(out, "hook:"+h.ID+":host:"+g)
		}
		if h.ActAs != "" {
			out = append(out, "hook:"+h.ID+":actAs:"+h.ActAs)
		}
	}
	out = append(out, m.grants6()...)
	out = append(out, m.grantsCore()...)
	out = append(out, m.grants7()...)
	out = append(out, m.grants11()...)
	out = append(out, m.grants12()...)
	out = append(out, m.grants14()...)
	out = append(out, m.grants15()...)
	out = append(out, m.grants16()...)
	out = append(out, m.grants17()...)
	out = append(out, m.grants23()...)
	out = append(out, m.grants24()...)
	out = append(out, m.grants25()...)
	out = append(out, m.grants26()...)
	out = append(out, m.grants28()...)
	out = append(out, m.folderGrants()...)
	out = append(out, m.toolGrants()...)
	out = append(out, m.grants22()...)
	out = append(out, m.tenancyGrants()...)
	out = append(out, m.defaultGrants()...)
	sort.Strings(out)
	return out
}

// extensionProblems checks what API 3 adds.
func (m *Manifest) extensionProblems(conn map[string]Field, handler func(where, name, mode string), fields func(where string, list []Field) map[string]Field, bad func(string, ...any)) {
	extended := m.Connection.Multiple || len(m.Host) > 0 || len(m.Schedules) > 0 || m.Startup != "" || m.Install != "" || len(m.Hooks) > 0 || m.Contributes != nil
	for _, f := range conn {
		extended = extended || connectionFieldTypes[f.Type]
	}
	for name, h := range m.Handlers {
		extended = extended || h.Mode == "job" || h.StepUp || h.Timeout != 0
		if h.Timeout != 0 && (h.Mode != "job" || h.Timeout < 1 || h.Timeout > 3600) {
			bad("handler %q: timeout is for job handlers, 1-3600 seconds", name)
		}
	}
	if !extended {
		return
	}
	if m.API < 3 {
		bad("multiple connections, certificate and sharedValue fields, job handlers, host, schedules, startup, hooks and contributes need api 3")
	}
	seen := map[string]bool{}
	for _, h := range m.Host {
		if _, ok := HostFunctions[h]; !ok || seen[h] {
			bad("host %q: use each of %s once", h, strings.Join(sortedKeys(HostFunctions), ", "))
		}
		if (h == "logs" || h == "metrics") && m.API < 6 {
			bad("host %q needs api 6", h)
		}
		seen[h] = true
	}
	if len(m.Schedules) > 10 {
		bad("schedules: up to 10")
	}
	for i, s := range m.Schedules {
		w := fmt.Sprintf("schedule %d", i+1)
		if h, ok := m.Handlers[s.Handler]; ok && h.Mode == "write" {
			bad("%s: handler %q must be a read or job handler", w, s.Handler)
		} else {
			handler(w, s.Handler, "")
		}
		if s.Interval() == 0 {
			bad("%s: every must be a duration from 1m to 24h, such as 15m", w)
		}
	}
	if m.Startup != "" {
		handler("startup", m.Startup, "")
	}
	if m.Install != "" {
		handler("install", m.Install, "")
	}
	hooks := map[string]bool{}
	for _, h := range m.Hooks {
		w := "hook " + strconv.Quote(h.ID)
		if !tabPattern.MatchString(h.ID) || hooks[h.ID] {
			bad("%s: ids are unique lowercase letters, digits and hyphens", w)
		}
		hooks[h.ID] = true
		handler(w, h.Handler, "")
		groups := map[string]bool{}
		for _, g := range h.Host {
			need, ok := HookHost[g]
			switch {
			case !ok || groups[g]:
				bad("%s: host lists each of %s once", w, strings.Join(sortedKeys(HookHost), ", "))
			case g == "identity" && !m.HostAllowed("identity.read") && !m.HostAllowed("identity.roles"):
				bad("%s: host %q needs identity.read or identity.roles in the manifest's host", w, g)
			case g != "identity" && need != "" && !m.HostAllowed(need):
				bad("%s: host %q needs %q in the manifest's host", w, g, need)
			}
			groups[g] = true
		}
		if h.ActAs != "" && h.ActAs != "installer" {
			bad("%s: actAs is \"installer\" or left out", w)
		}
	}
	c := m.Contributes
	if c == nil {
		return
	}
	types := map[string]bool{}
	for _, a := range c.Alerts {
		if !namePattern.MatchString(a.Type) || types[a.Type] || strings.TrimSpace(a.Label) == "" {
			bad("alert type %q: types are unique names with a label", a.Type)
		}
		types[a.Type] = true
	}
	if len(c.Alerts) > 0 && !m.HostAllowed("alerts") {
		bad("contributes.alerts: add \"alerts\" to host")
	}
	for name, p := range map[string]*Panel{"containerPanel": c.ContainerPanel, "identityTab": c.IdentityTab, "personPanel": c.PersonPanel, "workIssuePanel": c.WorkIssuePanel} {
		if p == nil {
			continue
		}
		if strings.TrimSpace(p.Label) == "" || len(p.Label) > 40 {
			bad("contributes.%s: label is required, up to 40 characters", name)
		}
		handler("contributes."+name, p.Source, "read")
	}
	steps := map[string]bool{}
	for _, s := range c.ProcedureSteps {
		w := "procedure step " + strconv.Quote(s.ID)
		if !tabPattern.MatchString(s.ID) || steps[s.ID] || strings.TrimSpace(s.Label) == "" {
			bad("%s: ids are unique lowercase letters, digits and hyphens, with a label", w)
		}
		steps[s.ID] = true
		handler(w+" targets", s.Targets, "read")
		handler(w+" run", s.Run, "job")
	}
	kinds := map[string]bool{}
	for _, k := range c.SyncKinds {
		w := "sync kind " + strconv.Quote(k.Kind)
		if !namePattern.MatchString(k.Kind) || kinds[k.Kind] || reservedSyncKinds[k.Kind] || strings.TrimSpace(k.Label) == "" {
			bad("%s: kinds are unique names, not one WeManageIt uses, with a label", w)
		}
		kinds[k.Kind] = true
		handler(w+" plan", k.Plan, "read")
		handler(w+" apply", k.Apply, "job")
		handler(w+" release", k.Release, "write")
	}
	if c.Exposure != nil {
		handler("contributes.exposure", c.Exposure.Source, "read")
		if !m.HostAllowed("exposure") {
			bad("contributes.exposure: add \"exposure\" to host")
		}
	}
	m.appProblems(c, handler, steps, bad)
	m.searchProblems(c, handler, bad)
	if x := c.Containment; x != nil {
		if strings.TrimSpace(x.Label) == "" {
			bad("contributes.containment: label is required")
		}
		fields("contributes.containment", x.Fields)
		handler("contributes.containment validate", x.Validate, "read")
		handler("contributes.containment apply", x.Apply, "write")
		handler("contributes.containment release", x.Release, "write")
	}
	if x := c.Cutover; x != nil {
		if m.API < 12 {
			bad("contributes.cutover needs api 12")
		}
		if strings.TrimSpace(x.Label) == "" || len(x.Label) > 40 {
			bad("contributes.cutover: label is required, up to 40 characters")
		}
		handler("contributes.cutover records", x.Records, "read")
		handler("contributes.cutover apply", x.Apply, "write")
		if x.Maintenance != "" {
			handler("contributes.cutover maintenance", x.Maintenance, "write")
		}
	}
}

var imageReference = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/@-]{0,254}$`)

// appProblems checks contributed apps and images (API 5).
func (m *Manifest) appProblems(c *Contributes, handler func(where, name, mode string), steps map[string]bool, bad func(string, ...any)) {
	if (len(c.Apps) > 0 || len(c.Images) > 0) && m.API < 5 {
		bad("contributes.apps and contributes.images need api 5")
	}
	if len(c.Apps) > 10 || len(c.Images) > 50 {
		bad("contributes: up to 10 apps and 50 images")
	}
	ids := map[string]bool{}
	for _, a := range c.Apps {
		w := "app " + strconv.Quote(a.ID)
		if !tabPattern.MatchString(a.ID) || ids[a.ID] || strings.TrimSpace(a.Label) == "" || len(a.Label) > 60 {
			bad("%s: ids are unique lowercase letters, digits and hyphens, with a label of up to 60 characters", w)
		}
		ids[a.ID] = true
		if a.Project == "" && len(a.Images) == 0 {
			bad("%s: name the Compose project or the images it runs", w)
		}
		for _, p := range a.Images {
			if _, err := path.Match(p, "x"); err != nil || p == "" || len(p) > 255 || strings.ContainsAny(p, " \t\r\n") {
				bad("%s: image pattern %q is not valid", w, p)
			}
		}
		if _, err := path.Match(a.Project, "x"); err != nil || len(a.Project) > 255 {
			bad("%s: project pattern %q is not valid", w, a.Project)
		}
		handler(w+" releases", a.Releases, "read")
		if a.Update != "" && !steps[a.Update] {
			bad("%s: update names one of its procedure steps", w)
		}
	}
	services := map[string]bool{}
	for _, i := range c.Images {
		if !tabPattern.MatchString(i.Service) || services[i.Service] || !imageReference.MatchString(i.Reference) {
			bad("image %q: services are unique lowercase names with an image reference", i.Service)
		}
		services[i.Service] = true
	}
}

// reservedSyncKinds are Resource Sync tables WeManageIt defines itself.
var reservedSyncKinds = map[string]bool{"repository": true, "deployment": true, "stack": true, "procedure": true, "action": true, "schedule": true, "variable": true, "secret": true, "template": true, "fleet": true}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
