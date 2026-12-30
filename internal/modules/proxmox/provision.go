package proxmox

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"

	"gopkg.in/yaml.v3"
)

// Provisioning (docs/PROXMOX-PROVISIONING.md): Profiles are ordered lists
// of Steps with variables; Steps are data (an apply and a check command
// template), never shipped code. A Profile renders into one idempotent
// bootstrap script per guest (bootstrap.go), and the create wizard
// (create.go) builds guests that run it on first boot.
const provisionSchema = `
CREATE TABLE IF NOT EXISTS proxmox_steps (
 id uuid PRIMARY KEY,
 name text NOT NULL,
 kind text NOT NULL DEFAULT 'custom',
 description text NOT NULL DEFAULT '',
 params jsonb NOT NULL DEFAULT '[]',
 apply text NOT NULL DEFAULT '',
 check_command text NOT NULL DEFAULT '',
 os jsonb NOT NULL DEFAULT '[]',
 roles jsonb NOT NULL DEFAULT '[]',
 runs_on text NOT NULL DEFAULT 'guest',
 hook text NOT NULL DEFAULT '',
 template text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS proxmox_profiles (
 id uuid PRIMARY KEY,
 name text NOT NULL,
 description text NOT NULL DEFAULT '',
 includes jsonb NOT NULL DEFAULT '[]',
 variables jsonb NOT NULL DEFAULT '[]',
 steps jsonb NOT NULL DEFAULT '[]',
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS proxmox_profile_versions (
 id bigserial PRIMARY KEY,
 profile_id uuid NOT NULL,
 version integer NOT NULL,
 body jsonb NOT NULL,
 saved_by text NOT NULL DEFAULT '',
 saved_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(profile_id, version)
);
CREATE TABLE IF NOT EXISTS proxmox_provision_settings (
 id uuid PRIMARY KEY,
 naming_pattern text NOT NULL DEFAULT '',
 core_url text NOT NULL DEFAULT '',
 core_address text NOT NULL DEFAULT '',
 snippet_storage text NOT NULL DEFAULT '',
 snippet_dir text NOT NULL DEFAULT '',
 variables jsonb NOT NULL DEFAULT '[]',
 node_servers jsonb NOT NULL DEFAULT '{}',
 unmanaged_alerts boolean NOT NULL DEFAULT false,
 drift_alerts boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1
);
-- Names are unique within a tenant; settings are one row per tenant.
ALTER TABLE proxmox_steps ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE proxmox_profiles ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE proxmox_provision_settings ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE proxmox_provision_settings ADD COLUMN IF NOT EXISTS private_downloads boolean NOT NULL DEFAULT false;
ALTER TABLE proxmox_steps DROP CONSTRAINT IF EXISTS proxmox_steps_name_key;
ALTER TABLE proxmox_profiles DROP CONSTRAINT IF EXISTS proxmox_profiles_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS proxmox_steps_tenant_name ON proxmox_steps(tenant_id,name);
CREATE UNIQUE INDEX IF NOT EXISTS proxmox_profiles_tenant_name ON proxmox_profiles(tenant_id,name);
CREATE UNIQUE INDEX IF NOT EXISTS proxmox_provision_settings_tenant ON proxmox_provision_settings(tenant_id);
-- The outbound path a profile's guests should take (Network Paths).
ALTER TABLE proxmox_profiles ADD COLUMN IF NOT EXISTS egress text NOT NULL DEFAULT '';
`

// StepParam is one typed input of a Step. Type is text, number, select,
// list, checkbox (yes or no), multiselect (some of Options, separated by
// spaces) or secret; a secret's value is sealed and never shown again.
// Group is a heading over the checkboxes that share it.
type StepParam struct {
	Name     string   `json:"name" yaml:"name"`
	Label    string   `json:"label" yaml:"label"`
	Type     string   `json:"type" yaml:"type"`
	Options  []string `json:"options,omitempty" yaml:"options,omitempty"`
	Required bool     `json:"required,omitempty" yaml:"required,omitempty"`
	Default  string   `json:"default,omitempty" yaml:"default,omitempty"`
	Hint     string   `json:"hint,omitempty" yaml:"hint,omitempty"`
	Group    string   `json:"group,omitempty" yaml:"group,omitempty"`
}

// Step is one entry of the Step Library. Apply and Check are POSIX shell
// templates with {{variable}} placeholders ({{variable|q}} quotes the value
// for the shell). Check exits 0 when the step is already in place. Kind is
// typed, integration, custom or cloudinit (Apply is then cloud-config
// user-data merged into the guest's). RunsOn is guest, or core for a
// Core-side hook (Hook names it) that runs when the script is rendered.
type Step struct {
	ID          string      `json:"id" yaml:"-"`
	Name        string      `json:"name" yaml:"name"`
	Kind        string      `json:"kind" yaml:"kind"`
	Description string      `json:"description" yaml:"description,omitempty"`
	Params      []StepParam `json:"params" yaml:"params,omitempty"`
	Apply       string      `json:"apply" yaml:"apply,omitempty"`
	Check       string      `json:"check" yaml:"check,omitempty"`
	OS          []string    `json:"os" yaml:"os,omitempty"`
	Roles       []string    `json:"roles" yaml:"roles,omitempty"`
	RunsOn      string      `json:"runsOn" yaml:"runsOn,omitempty"`
	Hook        string      `json:"hook" yaml:"hook,omitempty"`
	Template    string      `json:"template" yaml:"template,omitempty"`
	Version     int         `json:"version" yaml:"-"`
	UpdatedBy   string      `json:"updatedBy" yaml:"-"`
	UpdatedAt   time.Time   `json:"updatedAt" yaml:"-"`
	// BuiltIn steps ship with WeManageIt: always in the library, never
	// edited or removed.
	BuiltIn bool `json:"builtIn,omitempty" yaml:"-"`
	// Available is false, with Reason, when the step's hook needs a module
	// that is not configured.
	Available bool   `json:"available" yaml:"-"`
	Reason    string `json:"reason,omitempty" yaml:"-"`
}

// Variable is a profile's (or the instance's) value. A secret's Value is
// empty in answers; Set says one is stored. Sealed is kept in the
// database only.
type Variable struct {
	Name   string `json:"name" yaml:"name"`
	Value  string `json:"value" yaml:"value,omitempty"`
	Secret bool   `json:"secret,omitempty" yaml:"secret,omitempty"`
	Set    bool   `json:"set,omitempty" yaml:"-"`
	Sealed string `json:"sealed,omitempty" yaml:"-"`
}

// ProfileStep is a step of a profile with its parameter values (secret
// values sealed, as variables are).
type ProfileStep struct {
	Step   string     `json:"step" yaml:"step"`
	Values []Variable `json:"values" yaml:"values,omitempty"`
}

// Profile is an ordered list of steps and variables. Includes are other
// profiles' IDs, whose steps come first.
type Profile struct {
	ID          string        `json:"id" yaml:"-"`
	Name        string        `json:"name" yaml:"name"`
	Description string        `json:"description" yaml:"description,omitempty"`
	Includes    []string      `json:"includes" yaml:"includes,omitempty"`
	Variables   []Variable    `json:"variables" yaml:"variables,omitempty"`
	Steps       []ProfileStep `json:"steps" yaml:"steps"`
	// Egress is the outbound path the profile's guests should take: uplink
	// (a bridge with a physical port) or internal, or empty for no
	// expectation. Network Paths
	// reports a guest whose path differs.
	Egress    string    `json:"egress" yaml:"egress,omitempty"`
	Version   int       `json:"version" yaml:"version"`
	UpdatedBy string    `json:"updatedBy" yaml:"-"`
	UpdatedAt time.Time `json:"updatedAt" yaml:"-"`
}

// ProvisionSettings are the instance's provisioning settings.
// NamingPattern names new guests from the same variables as steps;
// CoreURL is the address guests report to, and CoreAddress, when set, the
// IP it resolves to, for guests whose resolver does not work yet.
// NodeServers maps a node to the Server whose agent runs on it.
type ProvisionSettings struct {
	NamingPattern   string            `json:"namingPattern"`
	CoreURL         string            `json:"coreUrl"`
	CoreAddress     string            `json:"coreAddress"`
	SnippetStorage  string            `json:"snippetStorage"`
	SnippetDir      string            `json:"snippetDir"`
	Variables       []Variable        `json:"variables"`
	NodeServers     map[string]string `json:"nodeServers"`
	UnmanagedAlerts bool              `json:"unmanagedAlerts"`
	DriftAlerts     bool              `json:"driftAlerts"`
	// PrivateDownloads lets nodes download files from private addresses
	// (a local mirror); off, they download from public addresses only.
	PrivateDownloads bool `json:"privateDownloads"`
	Version          int  `json:"version"`
}

// StepHook is a Core-side hook: it asks one of Core's modules for values
// (an agent enrolment command, a mesh setup key) when a script renders.
type StepHook struct {
	Label  string
	Module string
	// Available says whether the module is configured, and why not.
	Available func(ctx context.Context) (bool, string)
	// Provides names the variables Run returns, so a dry run can stand in
	// for them rather than report them missing.
	Provides []string
	// Run returns variables for the steps after it, for guest.
	Run func(ctx context.Context, actor platform.User, guest GuestVars) (map[string]string, error)
}

// GuestVars are a guest's built-in variables.
type GuestVars struct {
	Name    string `json:"name"`
	IP      string `json:"ip"`
	VMID    int    `json:"vmid"`
	Node    string `json:"node"`
	Role    string `json:"role"`
	Cluster string `json:"cluster"`
}

var (
	stepKinds   = []string{"typed", "integration", "custom", "cloudinit"}
	paramTypes  = []string{"text", "number", "select", "list", "checkbox", "multiselect", "secret"}
	varName     = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,40}(\.[a-zA-Z][a-zA-Z0-9_]{0,40})?$`)
	placeholder = regexp.MustCompile(`\{\{\s*([a-zA-Z][a-zA-Z0-9_.]*)\s*(\|\s*q\s*)?\}\}`)
	errNoValue  = errors.New("no value")
)

// RegisterProvisioning adds the provisioning routes: the Step Library,
// profiles, bootstrap scripts (public is where guests fetch them), the
// address registry, templates and the create wizard. Set Jobs first.
func (m *Module) RegisterProvisioning(mux, public *http.ServeMux) {
	if m.Hooks == nil {
		m.Hooks = map[string]StepHook{}
	}
	if _, ok := m.Hooks["breakglass"]; !ok {
		m.Hooks["breakglass"] = m.BreakGlassHook()
	}
	m.registerProvision(mux, public)
	m.registerNotifications(mux, public)
}

func (m *Module) registerProvision(mux *http.ServeMux, public *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox-provisioning/settings", m.getProvisionSettings)
	mux.HandleFunc("PUT /api/proxmox-provisioning/settings", m.putProvisionSettings)
	mux.HandleFunc("GET /api/proxmox-provisioning/steps", m.listSteps)
	mux.HandleFunc("POST /api/proxmox-provisioning/steps", m.saveStep)
	mux.HandleFunc("PUT /api/proxmox-provisioning/steps/{step}", m.saveStep)
	mux.HandleFunc("DELETE /api/proxmox-provisioning/steps/{step}", m.removeStep)
	mux.HandleFunc("GET /api/proxmox-provisioning/step-templates", m.stepTemplates)
	mux.HandleFunc("GET /api/proxmox-provisioning/profiles", m.listProfiles)
	mux.HandleFunc("POST /api/proxmox-provisioning/profiles", m.saveProfile)
	mux.HandleFunc("PUT /api/proxmox-provisioning/profiles/{profile}", m.saveProfile)
	mux.HandleFunc("DELETE /api/proxmox-provisioning/profiles/{profile}", m.removeProfile)
	mux.HandleFunc("GET /api/proxmox-provisioning/profiles/{profile}/versions", m.profileVersions)
	mux.HandleFunc("POST /api/proxmox-provisioning/profiles/{profile}/diff", m.profileDiff)
	mux.HandleFunc("POST /api/proxmox-provisioning/profiles/{profile}/dry-run", m.profileDryRun)
	mux.HandleFunc("GET /api/proxmox-provisioning/profiles/{profile}/export", m.exportProfile)
	mux.HandleFunc("POST /api/proxmox-provisioning/import", m.importProfile)
	m.registerBootstrap(mux, public)
	m.registerAddresses(mux)
	m.registerCreate(mux)
}

func (m *Module) publishProvisioning(ctx context.Context) {
	live.Publish(ctx, m.DB, "/proxmox-provisioning")
}

// --- settings ----------------------------------------------------------------

func (m *Module) provisionSettings(ctx context.Context) (ProvisionSettings, error) {
	s := ProvisionSettings{NodeServers: map[string]string{}, Variables: []Variable{}}
	if m.DB == nil {
		return s, nil
	}
	err := m.DB.QueryRow(ctx, `SELECT naming_pattern,core_url,core_address,snippet_storage,snippet_dir,variables,node_servers,unmanaged_alerts,drift_alerts,private_downloads,version
 FROM proxmox_provision_settings WHERE tenant_id=$1`, tenantOf(ctx)).Scan(&s.NamingPattern, &s.CoreURL, &s.CoreAddress, &s.SnippetStorage, &s.SnippetDir, &s.Variables, &s.NodeServers, &s.UnmanagedAlerts, &s.DriftAlerts, &s.PrivateDownloads, &s.Version)
	if err != nil && !strings.Contains(err.Error(), "no rows") {
		return s, err
	}
	if s.Version == 0 {
		s.Version = 1
	}
	if s.NodeServers == nil {
		s.NodeServers = map[string]string{}
	}
	// Node agents keyed by node name alone move to "<cluster>/<node>".
	if m.migrateNodeServers(ctx, &s) {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_provision_settings SET node_servers=$2 WHERE tenant_id=$1`, tenantOf(ctx), s.NodeServers)
	}
	return s, nil
}

// shown hides secret values.
func shown(vars []Variable) []Variable {
	out := make([]Variable, 0, len(vars))
	for _, v := range vars {
		if v.Secret {
			v.Set, v.Value, v.Sealed = v.Sealed != "" || v.Value != "", "", ""
		}
		out = append(out, v)
	}
	return out
}

// sealVars checks variables, seals new secret values and keeps a saved
// secret when its value is empty.
func (m *Module) sealVars(in, old []Variable, what string) ([]Variable, error) {
	if len(in) > 200 {
		return nil, fmt.Errorf("%s: keep to 200 variables", what)
	}
	kept := map[string]Variable{}
	for _, v := range old {
		kept[v.Name] = v
	}
	seen := map[string]bool{}
	out := []Variable{}
	for _, v := range in {
		v.Name = strings.TrimSpace(v.Name)
		switch {
		case !varName.MatchString(v.Name) || strings.HasPrefix(v.Name, "guest.") || v.Name == "node" || v.Name == "role" || strings.HasPrefix(v.Name, "profile."):
			return nil, fmt.Errorf("%s: %q is not a variable name (letters, digits and _, or a.b; guest.*, node, role and profile.* are built in)", what, v.Name)
		case seen[v.Name]:
			return nil, fmt.Errorf("%s: %s is given twice", what, v.Name)
		case len(v.Value) > 16<<10:
			return nil, fmt.Errorf("%s: %s is longer than 16 KiB", what, v.Name)
		}
		seen[v.Name] = true
		v.Set = false
		if v.Secret {
			switch {
			case v.Value != "":
				v.Sealed, v.Value = m.Vault.Seal(v.Value), ""
			case kept[v.Name].Secret:
				v.Sealed = kept[v.Name].Sealed
			default:
				v.Sealed = ""
			}
		} else {
			v.Sealed = ""
		}
		out = append(out, v)
	}
	return out, nil
}

func (m *Module) getProvisionSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.provisionSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the provisioning settings")
		return
	}
	s.Variables = shown(s.Variables)
	platform.JSON(w, 200, s)
}

func (m *Module) putProvisionSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProvisionSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx := r.Context()
	old, err := m.provisionSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the provisioning settings")
		return
	}
	if in.Version != old.Version {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	in.CoreURL = strings.TrimRight(strings.TrimSpace(in.CoreURL), "/")
	in.CoreAddress = strings.TrimSpace(in.CoreAddress)
	switch {
	case in.CoreURL != "" && !strings.HasPrefix(in.CoreURL, "https://"):
		platform.Error(w, 400, "Guests report to Core over HTTPS: give an https:// address")
		return
	case in.CoreAddress != "" && !validIP(in.CoreAddress):
		platform.Error(w, 400, "Give Core's address as an IP address")
		return
	case len(in.NamingPattern) > 120:
		platform.Error(w, 400, "Keep the naming pattern under 120 characters")
		return
	case in.SnippetStorage != "" && !storageName.MatchString(in.SnippetStorage):
		platform.Error(w, 400, "Name the snippet storage as Proxmox does")
		return
	case in.SnippetDir != "" && (!strings.HasPrefix(in.SnippetDir, "/") || strings.ContainsAny(in.SnippetDir, " '\"`$;\\\n")):
		platform.Error(w, 400, "Give the snippet directory as an absolute path, such as /var/lib/vz/snippets")
		return
	}
	if in.NodeServers == nil {
		in.NodeServers = map[string]string{}
	}
	mapped := map[string]bool{}
	for key, server := range in.NodeServers {
		cluster, node, ok := strings.Cut(key, "/")
		if !ok || !uuidLike.MatchString(cluster) || !nodeName.MatchString(node) || (server != "" && !uuidLike.MatchString(server)) {
			platform.Error(w, 400, "Map each cluster node to a Server")
			return
		}
		if server == "" {
			delete(in.NodeServers, key)
			continue
		}
		if mapped[server] {
			platform.Error(w, 400, "Map each node to its own Server")
			return
		}
		mapped[server] = true
	}
	vars, err := m.sealVars(in.Variables, old.Variables, "Instance defaults")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE proxmox_provision_settings SET naming_pattern=$1,core_url=$2,core_address=$3,snippet_storage=$4,snippet_dir=$5,variables=$6,node_servers=$7,unmanaged_alerts=$8,drift_alerts=$9,version=version+1,private_downloads=$12 WHERE version=$10 AND tenant_id=$11`,
		in.NamingPattern, in.CoreURL, in.CoreAddress, in.SnippetStorage, in.SnippetDir, vars, in.NodeServers, in.UnmanagedAlerts, in.DriftAlerts, in.Version, tenantOf(ctx), in.PrivateDownloads)
	if err == nil && tag.RowsAffected() == 0 {
		_, err = m.DB.Exec(ctx, `INSERT INTO proxmox_provision_settings(id,naming_pattern,core_url,core_address,snippet_storage,snippet_dir,variables,node_servers,unmanaged_alerts,drift_alerts,version,tenant_id,private_downloads)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,2,$11,$12 WHERE NOT EXISTS (SELECT 1 FROM proxmox_provision_settings WHERE tenant_id=$11)`, platform.ID(), in.NamingPattern, in.CoreURL, in.CoreAddress, in.SnippetStorage, in.SnippetDir, vars, in.NodeServers, in.UnmanagedAlerts, in.DriftAlerts, tenantOf(ctx), in.PrivateDownloads)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the provisioning settings")
		return
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.settings", "settings", "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]any{"version": in.Version + 1})
}

var (
	storageName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,62}$`)
	nodeName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,62}$`)
	uuidLike    = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
)

// --- steps -------------------------------------------------------------------

const stepColumns = `id::text,name,kind,description,params,apply,check_command,os,roles,runs_on,hook,template,version,updated_by,updated_at`

func scanStep(row interface{ Scan(...any) error }) (Step, error) {
	var s Step
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Description, &s.Params, &s.Apply, &s.Check, &s.OS, &s.Roles, &s.RunsOn, &s.Hook, &s.Template, &s.Version, &s.UpdatedBy, &s.UpdatedAt)
	return s, err
}

func (m *Module) steps(ctx context.Context) ([]Step, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+stepColumns+` FROM proxmox_steps ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for _, s := range builtinSteps {
		s.Available = true
		out = append(out, s)
	}
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		s.Available, s.Reason = m.stepAvailable(ctx, s)
		out = append(out, s)
	}
	return out, rows.Err()
}

// stepAvailable says whether a step's hook can run.
func (m *Module) stepAvailable(ctx context.Context, s Step) (bool, string) {
	if s.Hook == "" {
		return true, ""
	}
	h, ok := m.Hooks[s.Hook]
	if !ok {
		return false, "Core has no hook " + s.Hook
	}
	if h.Available != nil {
		if ok, why := h.Available(ctx); !ok {
			return false, why
		}
	}
	return true, ""
}

func (m *Module) listSteps(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.steps(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the steps")
		return
	}
	platform.JSON(w, 200, list)
}

// checkStep checks a step as given.
func checkStep(s *Step) error {
	s.Name = strings.TrimSpace(s.Name)
	if s.RunsOn == "" {
		s.RunsOn = "guest"
	}
	if s.Params == nil {
		s.Params = []StepParam{}
	}
	if s.OS == nil {
		s.OS = []string{}
	}
	if s.Roles == nil {
		s.Roles = []string{}
	}
	switch {
	case s.Name == "" || len(s.Name) > 80:
		return errors.New("Name the step with up to 80 characters")
	case isBuiltin(s.Name):
		return errors.New("A step's name cannot start with " + builtinPrefix)
	case !slices.Contains(stepKinds, s.Kind):
		return errors.New("A step is typed, integration, custom or cloudinit")
	case s.RunsOn != "guest" && s.RunsOn != "core":
		return errors.New("A step runs on the guest, or in Core as a hook")
	case s.RunsOn == "core" && s.Hook == "":
		return errors.New("A step that runs in Core names its hook")
	case s.RunsOn == "guest" && s.Apply == "" && s.Kind != "cloudinit":
		return errors.New("Give the step's apply command")
	case len(s.Apply) > 64<<10 || len(s.Check) > 16<<10 || len(s.Description) > 2000:
		return errors.New("Keep apply under 64 KiB, check under 16 KiB and the description under 2,000 characters")
	case len(s.Params) > 40:
		return errors.New("Keep to 40 parameters")
	}
	for _, role := range s.Roles {
		if role != "qemu" && role != "lxc" {
			return errors.New("Roles are qemu (virtual machines) and lxc (containers)")
		}
	}
	for _, o := range s.OS {
		if !nodeName.MatchString(o) {
			return errors.New("Name each OS, such as debian")
		}
	}
	seen := map[string]bool{}
	for i := range s.Params {
		p := &s.Params[i]
		p.Name = strings.TrimSpace(p.Name)
		if !varName.MatchString(p.Name) || strings.Contains(p.Name, ".") || seen[p.Name] {
			return fmt.Errorf("Parameter %q needs a unique name of letters, digits and _", p.Name)
		}
		seen[p.Name] = true
		if p.Type == "" {
			p.Type = "text"
		}
		if !slices.Contains(paramTypes, p.Type) {
			return fmt.Errorf("Parameter %s: a type is text, number, select, list, checkbox, multiselect or secret", p.Name)
		}
		if (p.Type == "select" || p.Type == "multiselect") && len(p.Options) == 0 {
			return fmt.Errorf("Parameter %s: give the %s's options", p.Name, p.Type)
		}
		if p.Type == "multiselect" {
			for _, o := range p.Options {
				if o == "" || strings.ContainsAny(o, " ,\t\n") {
					return fmt.Errorf("Parameter %s: a multiselect's options are single words", p.Name)
				}
			}
		}
		if p.Type == "secret" && p.Default != "" {
			return fmt.Errorf("Parameter %s: a secret has no default", p.Name)
		}
	}
	return nil
}

// stepBody and profileBody are a step and a profile as the editors send
// them: they echo the read-only updatedAt back, empty for a new one, which
// is not a time. It is taken and ignored; the server sets it.
type stepBody struct {
	Step
	UpdatedAt any `json:"updatedAt"`
}

type profileBody struct {
	Profile
	UpdatedAt any `json:"updatedAt"`
}

func (m *Module) saveStep(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var body stepBody
	if !platform.Decode(w, r, &body) {
		return
	}
	in := body.Step
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if err := checkStep(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := r.PathValue("step")
	if isBuiltin(id) {
		platform.Error(w, 400, "This step is part of WeManageIt and cannot be changed; add a step of your own instead")
		return
	}
	if err := m.cloudInitSecrets(in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var err error
	var before Step
	if id != "" {
		if before, err = scanStep(m.DB.QueryRow(ctx, `SELECT `+stepColumns+` FROM proxmox_steps WHERE id::text=$1`, id)); err != nil {
			platform.Error(w, 404, "Step not found")
			return
		}
	}
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO proxmox_steps(id,name,kind,description,params,apply,check_command,os,roles,runs_on,hook,template,updated_by,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, id, in.Name, in.Kind, in.Description, in.Params, in.Apply, in.Check, in.OS, in.Roles, in.RunsOn, in.Hook, in.Template, u.Username, m.now())
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(ctx, `UPDATE proxmox_steps SET name=$2,kind=$3,description=$4,params=$5,apply=$6,check_command=$7,os=$8,roles=$9,runs_on=$10,hook=$11,
 version=version+1,updated_by=$12,updated_at=$13 WHERE id::text=$1 AND version=$14`, id, in.Name, in.Kind, in.Description, in.Params, in.Apply, in.Check, in.OS, in.Roles, in.RunsOn, in.Hook, u.Username, m.now(), in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The step changed since you opened it, or is gone; reload and try again")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			platform.Error(w, 409, "Another step is named "+in.Name)
			return
		}
		platform.Error(w, 500, "Could not save the step")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.provisioning.step.save", id, "success", map[string]any{"step": in.Name, "diff": auditDiff(stepText(before), stepText(in))}))
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeStep(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("step")
	if isBuiltin(id) {
		platform.Error(w, 400, "This step is part of WeManageIt and cannot be removed")
		return
	}
	var users []string
	rows, err := m.DB.Query(ctx, `SELECT name FROM proxmox_profiles p WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(p.steps) e WHERE e->>'step'=$1) ORDER BY name`, id)
	if err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				users = append(users, n)
			}
		}
		rows.Close()
	}
	if len(users) > 0 {
		platform.Error(w, 409, "Profiles use this step: "+strings.Join(users, ", ")+". Remove it from them first")
		return
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM proxmox_steps WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Step not found")
		return
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.step.delete", id, "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// --- profiles ----------------------------------------------------------------

const profileColumns = `id::text,name,description,includes,variables,steps,version,updated_by,updated_at,egress`

func scanProfile(row interface{ Scan(...any) error }) (Profile, error) {
	var p Profile
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Includes, &p.Variables, &p.Steps, &p.Version, &p.UpdatedBy, &p.UpdatedAt, &p.Egress)
	if p.Includes == nil {
		p.Includes = []string{}
	}
	return p, err
}

func (m *Module) profile(ctx context.Context, id string) (Profile, error) {
	return scanProfile(m.DB.QueryRow(ctx, `SELECT `+profileColumns+` FROM proxmox_profiles WHERE id::text=$1 OR name=$1 ORDER BY id::text=$1 DESC LIMIT 1`, id))
}

// public hides a profile's secrets.
func (p Profile) public() Profile {
	p.Variables = shown(p.Variables)
	steps := make([]ProfileStep, 0, len(p.Steps))
	for _, s := range p.Steps {
		s.Values = shown(s.Values)
		steps = append(steps, s)
	}
	p.Steps = steps
	return p
}

func (m *Module) listProfiles(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+profileColumns+` FROM proxmox_profiles ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load the profiles")
		return
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load the profiles")
			return
		}
		out = append(out, p.public())
	}
	platform.JSON(w, 200, out)
}

// checkProfile checks a profile's steps and includes and seals its secrets.
func (m *Module) checkProfile(ctx context.Context, in *Profile, old Profile) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return errors.New("Name the profile with up to 80 characters")
	}
	if len(in.Steps) > 100 || len(in.Includes) > 10 {
		return errors.New("Keep to 100 steps and 10 included profiles")
	}
	switch in.Egress {
	case "", "uplink", "internal":
	default:
		return errors.New("The outbound path is uplink or internal, or none")
	}
	if in.Includes == nil {
		in.Includes = []string{}
	}
	for _, inc := range in.Includes {
		if inc == old.ID && old.ID != "" {
			return errors.New("A profile cannot include itself")
		}
		if _, err := m.profile(ctx, inc); err != nil {
			return fmt.Errorf("There is no profile %q to include", inc)
		}
	}
	vars, err := m.sealVars(in.Variables, old.Variables, "Variables")
	if err != nil {
		return err
	}
	in.Variables = vars
	library, err := m.steps(ctx)
	if err != nil {
		return err
	}
	byID := map[string]Step{}
	for _, s := range library {
		byID[s.ID] = s
	}
	oldValues := map[int][]Variable{}
	for i, s := range old.Steps {
		oldValues[i] = s.Values
	}
	for i := range in.Steps {
		ps := &in.Steps[i]
		s, ok := byID[ps.Step]
		if !ok {
			return fmt.Errorf("Step %d is not in the Step Library", i+1)
		}
		types, options := map[string]string{}, map[string][]string{}
		for _, p := range s.Params {
			types[p.Name], options[p.Name] = p.Type, p.Options
		}
		for j := range ps.Values {
			t, ok := types[ps.Values[j].Name]
			if !ok {
				return fmt.Errorf("%s has no parameter %s", s.Name, ps.Values[j].Name)
			}
			ps.Values[j].Secret = t == "secret"
			if v := ps.Values[j].Value; !strings.HasPrefix(v, "{{") {
				if t == "checkbox" && v != "" && v != "yes" && v != "no" {
					return fmt.Errorf("%s: %s is yes or no", s.Name, ps.Values[j].Name)
				}
				if t == "multiselect" {
					for _, w := range strings.Fields(v) {
						if !slices.Contains(options[ps.Values[j].Name], w) {
							return fmt.Errorf("%s: %s has no option %q", s.Name, ps.Values[j].Name, w)
						}
					}
				}
			}
			if t == "number" && ps.Values[j].Value != "" && !strings.HasPrefix(ps.Values[j].Value, "{{") {
				if _, err := strconv.ParseFloat(ps.Values[j].Value, 64); err != nil {
					return fmt.Errorf("%s: %s is a number", s.Name, ps.Values[j].Name)
				}
			}
		}
		prev := []Variable{}
		if i < len(old.Steps) && old.Steps[i].Step == ps.Step {
			prev = oldValues[i]
		}
		values, err := m.sealVars(ps.Values, prev, s.Name)
		if err != nil {
			return err
		}
		ps.Values = values
	}
	if old.ID != "" {
		if err := m.includeCycle(ctx, old.ID, in.Includes, map[string]bool{}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) includeCycle(ctx context.Context, self string, includes []string, seen map[string]bool) error {
	for _, inc := range includes {
		p, err := m.profile(ctx, inc)
		if err != nil {
			continue
		}
		if p.ID == self {
			return errors.New("Including that profile would include this one again")
		}
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		if err := m.includeCycle(ctx, self, p.Includes, seen); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) saveProfile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var body profileBody
	if !platform.Decode(w, r, &body) {
		return
	}
	in := body.Profile
	// Saving a profile changes what new guests run: it needs a recent
	// sign-in.
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	id, err := m.storeProfile(r.Context(), platform.CurrentUser(r), r.PathValue("profile"), in)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not save the profile")
		}
		return
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.profile.save", id, "success")
	m.publishProvisioning(r.Context())
	platform.JSON(w, 200, map[string]string{"id": id})
}

type provisionError struct {
	status int
	msg    string
}

func (e *provisionError) Error() string { return e.msg }

// storeProfile saves a profile (id empty adds one) and keeps the version.
func (m *Module) storeProfile(ctx context.Context, u platform.User, id string, in Profile) (string, error) {
	old := Profile{}
	if id != "" {
		var err error
		if old, err = m.profile(ctx, id); err != nil || old.ID != id {
			return "", &provisionError{404, "Profile not found"}
		}
		if in.Version != old.Version {
			return "", &provisionError{409, "The profile changed since you opened it; reload and try again"}
		}
	}
	if err := m.checkProfile(ctx, &in, old); err != nil {
		return "", &provisionError{400, err.Error()}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	version := 1
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO proxmox_profiles(id,name,description,includes,variables,steps,version,updated_by,updated_at,egress) VALUES($1,$2,$3,$4,$5,$6,1,$7,$8,$9)`,
			id, in.Name, in.Description, in.Includes, in.Variables, in.Steps, u.Username, m.now(), in.Egress)
	} else {
		version = old.Version + 1
		_, err = tx.Exec(ctx, `UPDATE proxmox_profiles SET name=$2,description=$3,includes=$4,variables=$5,steps=$6,version=$7,updated_by=$8,updated_at=$9,egress=$10 WHERE id::text=$1`,
			id, in.Name, in.Description, in.Includes, in.Variables, in.Steps, version, u.Username, m.now(), in.Egress)
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			return "", &provisionError{409, "Another profile is named " + in.Name}
		}
		return "", err
	}
	in.ID, in.Version = id, version
	if _, err = tx.Exec(ctx, `INSERT INTO proxmox_profile_versions(profile_id,version,body,saved_by,saved_at) VALUES($1,$2,$3,$4,$5)`, id, version, in, u.Username, m.now()); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

func (m *Module) removeProfile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("profile")
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM proxmox_profiles WHERE includes ? $1`, id).Scan(&n)
	if n > 0 {
		platform.Error(w, 409, "Other profiles include this one; remove it from them first")
		return
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM proxmox_profiles WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Profile not found")
		return
	}
	// Its versions stay: guests built from it still name the version.
	platform.Audit(m.DB, r, "proxmox.provisioning.profile.delete", id, "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ProfileVersion is a saved version of a profile.
type ProfileVersion struct {
	Version int       `json:"version"`
	SavedBy string    `json:"savedBy"`
	SavedAt time.Time `json:"savedAt"`
	Profile Profile   `json:"profile"`
}

func (m *Module) profileVersions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,saved_by,saved_at,body FROM proxmox_profile_versions WHERE profile_id::text=$1 ORDER BY version DESC LIMIT 50`, r.PathValue("profile"))
	if err != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	defer rows.Close()
	out := []ProfileVersion{}
	for rows.Next() {
		var v ProfileVersion
		if rows.Scan(&v.Version, &v.SavedBy, &v.SavedAt, &v.Profile) == nil {
			v.Profile = v.Profile.public()
			out = append(out, v)
		}
	}
	platform.JSON(w, 200, out)
}

// ProfileDiff is what saving a profile would change, line by line, with
// secrets masked.
type ProfileDiff struct {
	Lines []DiffLine `json:"lines"`
}

// DiffLine is one line of a diff: Op is " ", "+" or "-".
type DiffLine struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

func (m *Module) profileDiff(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var body profileBody
	if !platform.Decode(w, r, &body) {
		return
	}
	in := body.Profile
	old, err := m.profile(r.Context(), r.PathValue("profile"))
	if err != nil {
		platform.Error(w, 404, "Profile not found")
		return
	}
	for i := range in.Variables {
		if in.Variables[i].Secret && in.Variables[i].Value != "" {
			in.Variables[i].Value = "(changed)"
		}
	}
	platform.JSON(w, 200, ProfileDiff{Lines: diffLines(profileYAML(old.public()), profileYAML(in.public()))})
}

func profileYAML(p Profile) string {
	for i := range p.Variables {
		if p.Variables[i].Secret {
			p.Variables[i].Value = "********"
		}
	}
	for i := range p.Steps {
		for j := range p.Steps[i].Values {
			if p.Steps[i].Values[j].Secret {
				p.Steps[i].Values[j].Value = "********"
			}
		}
	}
	b, _ := yaml.Marshal(p)
	return string(b)
}

// diffLines is a line diff by longest common subsequence.
func diffLines(a, b string) []DiffLine {
	x, y := strings.Split(strings.TrimRight(a, "\n"), "\n"), strings.Split(strings.TrimRight(b, "\n"), "\n")
	if len(x)*len(y) > 4_000_000 {
		return []DiffLine{{Op: "-", Text: "(too long to compare)"}}
	}
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	out := []DiffLine{}
	i, j := 0, 0
	for i < len(x) && j < len(y) {
		switch {
		case x[i] == y[j]:
			out = append(out, DiffLine{" ", x[i]})
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, DiffLine{"-", x[i]})
			i++
		default:
			out = append(out, DiffLine{"+", y[j]})
			j++
		}
	}
	for ; i < len(x); i++ {
		out = append(out, DiffLine{"-", x[i]})
	}
	for ; j < len(y); j++ {
		out = append(out, DiffLine{"+", y[j]})
	}
	return out
}

// --- export and import --------------------------------------------------------

// ProfileExport is a profile as YAML, with the steps it uses, so it can
// live in Git. Secret values are never exported.
type ProfileExport struct {
	Profile Profile `yaml:"profile"`
	Steps   []Step  `yaml:"steps"`
}

func (m *Module) exportProfile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	p, err := m.profile(ctx, r.PathValue("profile"))
	if err != nil {
		platform.Error(w, 404, "Profile not found")
		return
	}
	library, _ := m.steps(ctx)
	byID := map[string]Step{}
	for _, s := range library {
		byID[s.ID] = s
	}
	out := ProfileExport{Profile: p.public(), Steps: []Step{}}
	used := map[string]bool{}
	for i, ps := range out.Profile.Steps {
		if isBuiltin(ps.Step) {
			// Every WeManageIt has it: the ID stays, with no copy of the step.
			continue
		}
		s := byID[ps.Step]
		out.Profile.Steps[i].Step = s.Name
		if !used[s.Name] {
			used[s.Name] = true
			out.Steps = append(out.Steps, s)
		}
	}
	includes := []string{}
	for _, inc := range p.Includes {
		if ip, err := m.profile(ctx, inc); err == nil {
			includes = append(includes, ip.Name)
		}
	}
	out.Profile.Includes = includes
	b, err := yaml.Marshal(out)
	if err != nil {
		platform.Error(w, 500, "Could not export the profile")
		return
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.profile.export", p.ID, "success")
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", `attachment; filename="profile.yaml"`)
	_, _ = w.Write(b)
}

// ProfileImport is YAML from an export. Steps whose names exist keep the
// library's version unless Replace is set.
// ProfileImport imports an exported profile. With Replace, steps of the
// same name are replaced: Preview answers what would change, and Versions
// (step name to the version the preview showed) must match each step that
// changes, so nothing reviewed is replaced by something else.
type ProfileImport struct {
	YAML     string         `json:"yaml"`
	Replace  bool           `json:"replace"`
	Preview  bool           `json:"preview"`
	Versions map[string]int `json:"versions"`
}

// ImportChange is a step an import replaces.
type ImportChange struct {
	Step    string     `json:"step"`
	Version int        `json:"version"`
	Diff    []DiffLine `json:"diff"`
}

// stepText is a step's definition as text, for diffs.
func stepText(s Step) string {
	if s.Name == "" && s.Apply == "" {
		return ""
	}
	b, _ := yaml.Marshal(map[string]any{"name": s.Name, "kind": s.Kind, "description": s.Description, "params": s.Params, "apply": s.Apply, "check": s.Check,
		"os": s.OS, "roles": s.Roles, "runsOn": s.RunsOn, "hook": s.Hook})
	return string(b)
}

// auditDiff is a diff of the changed lines only, capped for the audit log.
func auditDiff(a, b string) []DiffLine {
	out := []DiffLine{}
	for _, d := range diffLines(a, b) {
		if d.Op != " " && d.Op != "" {
			out = append(out, DiffLine{Op: d.Op, Text: truncate(d.Text, 300)})
		}
		if len(out) >= 200 {
			break
		}
	}
	return out
}

func (m *Module) importProfile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProfileImport
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if len(in.YAML) > 1<<20 {
		platform.Error(w, 400, "Keep the YAML under 1 MiB")
		return
	}
	var x ProfileExport
	if err := yaml.Unmarshal([]byte(in.YAML), &x); err != nil || x.Profile.Name == "" {
		platform.Error(w, 400, "That is not a profile exported from WeManageIt")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	library, _ := m.steps(ctx)
	byName := map[string]Step{}
	for _, s := range library {
		if s.BuiltIn {
			byName[s.ID] = s
			continue
		}
		byName[s.Name] = s
	}
	changes := []ImportChange{}
	for i := range x.Steps {
		s := &x.Steps[i]
		if err := checkStep(s); err != nil {
			platform.Error(w, 400, s.Name+": "+err.Error())
			return
		}
		if err := m.cloudInitSecrets(*s); err != nil {
			platform.Error(w, 400, s.Name+": "+err.Error())
			return
		}
		if have, ok := byName[s.Name]; ok && in.Replace {
			if d := auditDiff(stepText(have), stepText(*s)); len(d) > 0 {
				changes = append(changes, ImportChange{Step: s.Name, Version: have.Version, Diff: d})
			}
		}
	}
	if in.Preview {
		platform.JSON(w, 200, map[string]any{"changes": changes})
		return
	}
	for _, ch := range changes {
		if v, ok := in.Versions[ch.Step]; !ok || v != ch.Version {
			platform.Error(w, 409, "Step "+ch.Step+" would be replaced but was not reviewed at its current version "+strconv.Itoa(ch.Version)+"; preview the import again")
			return
		}
	}
	for _, s := range x.Steps {
		if have, ok := byName[s.Name]; ok {
			if in.Replace {
				var diff []DiffLine
				for _, ch := range changes {
					if ch.Step == s.Name {
						diff = ch.Diff
					}
				}
				if diff == nil {
					continue
				}
				tag, err := m.DB.Exec(ctx, `UPDATE proxmox_steps SET kind=$2,description=$3,params=$4,apply=$5,check_command=$6,os=$7,roles=$8,runs_on=$9,hook=$10,version=version+1,updated_by=$11,updated_at=$12 WHERE id::text=$1 AND version=$13`,
					have.ID, s.Kind, s.Description, s.Params, s.Apply, s.Check, s.OS, s.Roles, s.RunsOn, s.Hook, u.Username, m.now(), have.Version)
				if err != nil || tag.RowsAffected() == 0 {
					platform.Error(w, 409, "Step "+s.Name+" changed during the import; preview it again")
					return
				}
				_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.provisioning.step.save", have.ID, "success", map[string]any{"step": s.Name, "import": true, "diff": diff}))
			}
			continue
		}
		s.ID = platform.ID()
		if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_steps(id,name,kind,description,params,apply,check_command,os,roles,runs_on,hook,template,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			s.ID, s.Name, s.Kind, s.Description, s.Params, s.Apply, s.Check, s.OS, s.Roles, s.RunsOn, s.Hook, s.Template, u.Username, m.now()); err != nil {
			platform.Error(w, 500, "Could not add step "+s.Name)
			return
		}
		byName[s.Name] = s
	}
	p := x.Profile
	for i := range p.Steps {
		s, ok := byName[p.Steps[i].Step]
		if !ok {
			platform.Error(w, 400, "The YAML uses step "+p.Steps[i].Step+" without including it")
			return
		}
		p.Steps[i].Step = s.ID
	}
	includes := []string{}
	for _, name := range p.Includes {
		ip, err := m.profile(ctx, name)
		if err != nil {
			platform.Error(w, 400, "Import profile "+name+" first: this one includes it")
			return
		}
		includes = append(includes, ip.ID)
	}
	p.Includes = includes
	id, version := "", 0
	if have, err := m.profile(ctx, p.Name); err == nil && have.Name == p.Name {
		id, version = have.ID, have.Version
		// Secrets are not exported: keep the saved ones.
		p.Version = version
	}
	saved, err := m.storeProfile(ctx, u, id, p)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not import the profile")
		}
		return
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.profile.import", saved, "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]string{"id": saved})
}

// --- rendering ----------------------------------------------------------------

// Resolved is a profile with its includes flattened, its steps in order
// and its variables resolved for one guest.
type Resolved struct {
	Profile Profile
	Steps   []ResolvedStep
	// Values are every variable, by name; Secrets names those whose
	// values are masked in dry runs.
	Values  map[string]string
	Secrets map[string]bool
}

// ResolvedStep is a step of a resolved profile with its values.
type ResolvedStep struct {
	Index  int               `json:"index"`
	Step   Step              `json:"step"`
	Values map[string]string `json:"-"`
	// Skip says why the step does not run for this guest (its role or a
	// hook that is not available).
	Skip string `json:"skip,omitempty"`
}

// resolve flattens a profile for a guest. Values resolve in order:
// instance defaults, then included profiles, then the profile, then the
// overrides; the built-ins (guest.*, node, role, profile.*) always win.
func (m *Module) resolve(ctx context.Context, profileID string, g GuestVars, overrides []Variable) (Resolved, error) {
	snap, err := m.snapshotProfile(ctx, profileID)
	if err != nil {
		return Resolved{}, err
	}
	return m.resolveSnapshot(ctx, snap, g, overrides)
}

// ProfileSnapshot is a profile, the profiles it includes and the steps they
// use, as they were at one moment. A plan and its bootstrap token render
// from the snapshot taken when they were made, so a later edit of a profile
// or step never changes what an approved plan runs.
type ProfileSnapshot struct {
	Root     string             `json:"root"`
	Profiles map[string]Profile `json:"profiles"`
	Steps    map[string]Step    `json:"steps"`
}

// snapshotProfile reads a profile with its includes and steps.
func (m *Module) snapshotProfile(ctx context.Context, profileID string) (ProfileSnapshot, error) {
	snap := ProfileSnapshot{Root: profileID, Profiles: map[string]Profile{}, Steps: map[string]Step{}}
	library, err := m.steps(ctx)
	if err != nil {
		return snap, err
	}
	byID := map[string]Step{}
	for _, s := range library {
		byID[s.ID] = s
	}
	var walk func(id string, depth int) error
	walk = func(id string, depth int) error {
		if depth > 5 {
			return &provisionError{400, "Profiles include each other more than 5 deep"}
		}
		if _, ok := snap.Profiles[id]; ok {
			return nil
		}
		p, err := m.profile(ctx, id)
		if err != nil {
			if depth == 0 {
				return &provisionError{404, "Profile not found"}
			}
			return &provisionError{400, "A profile includes a profile that is gone"}
		}
		snap.Profiles[id] = p
		if depth == 0 {
			snap.Root = p.ID
		}
		for _, ps := range p.Steps {
			if s, ok := byID[ps.Step]; ok {
				snap.Steps[s.ID] = s
			}
		}
		for _, inc := range p.Includes {
			if err := walk(inc, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return snap, walk(profileID, 0)
}

// resolveSnapshot flattens a snapshot for a guest.
func (m *Module) resolveSnapshot(ctx context.Context, snap ProfileSnapshot, g GuestVars, overrides []Variable) (Resolved, error) {
	settings, err := m.provisionSettings(ctx)
	if err != nil {
		return Resolved{}, err
	}
	p, ok := snap.Profiles[snap.Root]
	if !ok {
		return Resolved{}, &provisionError{404, "Profile not found"}
	}
	byID := snap.Steps
	out := Resolved{Profile: p, Values: map[string]string{}, Secrets: map[string]bool{}}
	put := func(vars []Variable) error {
		for _, v := range vars {
			val := v.Value
			if v.Secret {
				// An empty secret leaves the value from an earlier layer.
				if v.Sealed == "" {
					continue
				}
				open, err := m.Vault.Open(v.Sealed)
				if err != nil {
					return fmt.Errorf("The secret %s cannot be read; enter it again", v.Name)
				}
				val = open
				out.Secrets[v.Name] = true
			}
			// Once a name held a secret it stays masked, whatever later
			// layers or overrides give it.
			out.Values[v.Name] = val
		}
		return nil
	}
	if err := put(settings.Variables); err != nil {
		return out, err
	}
	var walk func(p Profile, depth int) error
	walk = func(p Profile, depth int) error {
		if depth > 5 {
			return errors.New("Profiles include each other more than 5 deep")
		}
		for _, inc := range p.Includes {
			ip, ok := snap.Profiles[inc]
			if !ok {
				return fmt.Errorf("%s includes a profile that is gone", p.Name)
			}
			if err := walk(ip, depth+1); err != nil {
				return err
			}
		}
		if err := put(p.Variables); err != nil {
			return err
		}
		for _, ps := range p.Steps {
			s, ok := byID[ps.Step]
			if !ok {
				return fmt.Errorf("%s uses a step that is gone", p.Name)
			}
			values := map[string]string{}
			for _, prm := range s.Params {
				if prm.Default != "" {
					values[prm.Name] = prm.Default
				}
			}
			for _, v := range ps.Values {
				if v.Secret {
					if v.Sealed == "" {
						continue
					}
					open, err := m.Vault.Open(v.Sealed)
					if err != nil {
						return fmt.Errorf("%s: the secret %s cannot be read; enter it again", s.Name, v.Name)
					}
					values[v.Name] = open
					out.Secrets[stepKey(len(out.Steps)+1)+"."+v.Name] = true
					continue
				}
				values[v.Name] = v.Value
			}
			rs := ResolvedStep{Index: len(out.Steps) + 1, Step: s, Values: values}
			if len(s.Roles) > 0 && g.Role != "" && !slices.Contains(s.Roles, g.Role) {
				rs.Skip = "Not for " + map[string]string{"qemu": "virtual machines", "lxc": "containers"}[g.Role]
			} else if ok, why := m.stepAvailable(ctx, s); !ok {
				rs.Skip = why
			}
			out.Steps = append(out.Steps, rs)
		}
		return nil
	}
	if err := walk(p, 0); err != nil {
		return out, &provisionError{400, err.Error()}
	}
	for _, v := range overrides {
		if !varName.MatchString(v.Name) || builtinVar(v.Name) {
			return out, &provisionError{400, fmt.Sprintf("%q cannot be overridden", v.Name)}
		}
	}
	if err := put(overrides); err != nil {
		return out, err
	}
	// The wizard's values win over the steps' own values of the same name.
	for _, v := range overrides {
		val, set := out.Values[v.Name]
		if !set {
			continue
		}
		for i := range out.Steps {
			if _, own := out.Steps[i].Values[v.Name]; own {
				out.Steps[i].Values[v.Name] = val
				if out.Secrets[v.Name] {
					out.Secrets[stepKey(out.Steps[i].Index)+"."+v.Name] = true
				}
			}
		}
	}
	out.Values["guest.name"], out.Values["guest.ip"], out.Values["guest.vmid"] = g.Name, g.IP, strconv.Itoa(g.VMID)
	out.Values["node"], out.Values["role"], out.Values["guest.cluster"] = g.Node, g.Role, g.Cluster
	out.Values["profile.name"], out.Values["profile.version"] = p.Name, strconv.Itoa(p.Version)
	// A parameter's default may name the guest, such as {{guest.name}}: only
	// a default, and only from the names WeManageIt sets itself.
	builtin := map[string]string{}
	for k, v := range out.Values {
		if builtinVar(k) {
			builtin[k] = v
		}
	}
	for _, rs := range out.Steps {
		for _, prm := range rs.Step.Params {
			if prm.Default != "" && rs.Values[prm.Name] == prm.Default {
				rs.Values[prm.Name], _ = render(prm.Default, nil, builtin, nil, "", false)
			}
		}
	}
	return out, nil
}

// tenantOf is the tenant ctx acts for.
func tenantOf(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

// stepKey names a resolved step for its own secrets, by position, so two
// steps with the same name never share or clear each other's masking.
func stepKey(index int) string { return "#" + strconv.Itoa(index) }

// builtinVar reports the names WeManageIt sets itself.
func builtinVar(name string) bool {
	return strings.HasPrefix(name, "guest.") || strings.HasPrefix(name, "profile.") || name == "node" || name == "role"
}

// render fills a template's placeholders. A step's own parameters come
// first, then the profile's variables. mask shows secrets as ********.
// It returns the names that have no value.
func render(text string, own map[string]string, vars map[string]string, secrets map[string]bool, step string, mask bool) (string, []string) {
	missing := []string{}
	out := placeholder.ReplaceAllStringFunc(text, func(s string) string {
		sub := placeholder.FindStringSubmatch(s)
		name, quote := sub[1], sub[2] != ""
		val, ok := own[name]
		secret := secrets[step+"."+name]
		if !ok {
			val, ok = vars[name]
			secret = secrets[name]
		}
		if !ok {
			missing = append(missing, name)
			return s
		}
		if mask && secret {
			val = "********"
		}
		if quote {
			return shellQuote(val)
		}
		return val
	})
	sort.Strings(missing)
	return out, slices.Compact(missing)
}

// render fills one of the step's templates. An optional parameter that
// nothing gives a value is blank; a required one is missing.
func (rs ResolvedStep) render(text string, res Resolved, mask bool) (string, []string) {
	own := maps.Clone(rs.Values)
	if own == nil {
		own = map[string]string{}
	}
	for _, prm := range rs.Step.Params {
		_, set := own[prm.Name]
		if _, shared := res.Values[prm.Name]; !set && !shared && !prm.Required {
			own[prm.Name] = ""
		}
	}
	return render(text, own, res.Values, res.Secrets, stepKey(rs.Index), mask)
}

// shellQuote quotes a value for POSIX sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// GuestName applies the naming pattern.
func (m *Module) guestNameFor(ctx context.Context, explicit string, g GuestVars, profileName string) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit, nil
	}
	s, err := m.provisionSettings(ctx)
	if err != nil {
		return "", err
	}
	if s.NamingPattern == "" {
		return "", errors.New("Name the guest, or set a naming pattern in the provisioning settings")
	}
	vars := map[string]string{"guest.vmid": strconv.Itoa(g.VMID), "node": g.Node, "role": g.Role, "profile.name": profileName, "guest.cluster": g.Cluster}
	for _, v := range s.Variables {
		if !v.Secret {
			vars[v.Name] = v.Value
		}
	}
	name, missing := render(s.NamingPattern, nil, vars, nil, "", false)
	if len(missing) > 0 {
		return "", errors.New("The naming pattern uses " + strings.Join(missing, ", ") + ", which has no value here")
	}
	name = strings.ToLower(strings.Trim(hostnameJunk.ReplaceAllString(name, "-"), "-"))
	if !hostnamePattern.MatchString(name) {
		return "", fmt.Errorf("The naming pattern gave %q, which is not a host name", name)
	}
	return name, nil
}

var (
	hostnameJunk    = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
	hostnamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// DryRun is a profile rendered for a guest with its secrets masked.
type DryRun struct {
	Script  string         `json:"script"`
	Steps   []DryRunStep   `json:"steps"`
	Missing []string       `json:"missing"`
	Guest   GuestVars      `json:"guest"`
	Values  map[string]any `json:"values"`
}

// DryRunStep is one step of a dry run.
type DryRunStep struct {
	Index   int      `json:"index"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	RunsOn  string   `json:"runsOn"`
	Skip    string   `json:"skip,omitempty"`
	Missing []string `json:"missing,omitempty"`
	// AtCreate marks a Core-side step a dry run cannot run: WeManageIt runs
	// it when the guest fetches its script during the create.
	AtCreate bool `json:"atCreate,omitempty"`
}

// DryRunInput renders a profile for a guest.
type DryRunInput struct {
	Guest     GuestVars  `json:"guest"`
	Overrides []Variable `json:"overrides"`
}

func (m *Module) profileDryRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DryRunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Guest.Name == "" {
		in.Guest.Name = "example-guest"
	}
	if in.Guest.Role == "" {
		in.Guest.Role = "qemu"
	}
	d, err := m.dryRun(r.Context(), r.PathValue("profile"), in.Guest, in.Overrides)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 400, err.Error())
		}
		return
	}
	platform.JSON(w, 200, d)
}

// dryScript renders res as a dry run. Core-side steps run only when the
// guest fetches its script, so their variables are stood in for, masked,
// and the steps are marked as running at create rather than skipped.
func (m *Module) dryScript(res Resolved) (string, []DryRunStep, []string) {
	atCreate := map[int]bool{}
	for _, rs := range res.Steps {
		if rs.Step.RunsOn != "core" || rs.Skip != "" {
			continue
		}
		if h, ok := m.Hooks[rs.Step.Hook]; ok && h.Run != nil {
			atCreate[rs.Index] = true
			for _, k := range h.Provides {
				if _, set := res.Values[k]; !set {
					res.Values[k] = "set at create"
					res.Secrets[k] = true
				}
			}
		}
	}
	script, steps, missing := m.script(res, bootstrapOptions{CoreURL: "https://core.example.org", Token: "DRY-RUN"}, true)
	for i := range steps {
		if atCreate[steps[i].Index] {
			steps[i].Skip, steps[i].AtCreate = "", true
		}
	}
	return script, steps, missing
}

func (m *Module) dryRun(ctx context.Context, profileID string, g GuestVars, overrides []Variable) (DryRun, error) {
	res, err := m.resolve(ctx, profileID, g, overrides)
	if err != nil {
		return DryRun{}, err
	}
	script, steps, missing := m.dryScript(res)
	values := map[string]any{}
	for k, v := range res.Values {
		if res.Secrets[k] {
			values[k] = "********"
		} else {
			values[k] = v
		}
	}
	return DryRun{Script: script, Steps: steps, Missing: missing, Guest: g, Values: values}, nil
}
