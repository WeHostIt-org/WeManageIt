// Package sections holds who sees which parts of the app: each person's
// own choice of hidden workspaces and pages, the administrator's master
// control over them (Always Shown, Always Hidden or User's Choice per
// user, per group and for the instance), and the sidebar's collapsed
// state. A section is a workspace, named by its id (observe), or a page in
// one, named workspace/page (observe/alert-rules); the web app's
// navigation (web/src/lib/sections.ts) is the catalogue.
//
// Hiding is a preference, not a permission: it changes what the app shows
// and which notifications reach someone, never what the API allows.
package sections

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Schema adds the person's preferences and the administrator's policies.
// Policies are never deleted by the app: setting a section back to User's
// Choice stores choice.
const Schema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS section_prefs jsonb NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS section_policies(scope text NOT NULL CHECK(scope IN ('instance','group','user')),scope_id text NOT NULL DEFAULT '',
 section text NOT NULL CHECK(section ~ '^[a-z0-9-]{1,60}(/[a-z0-9-]{1,60})?$'),mode text NOT NULL CHECK(mode IN ('shown','hidden','choice')),
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(scope,scope_id,section));
`

// The three administrator modes. Choice leaves it to the person.
const (
	Shown  = "shown"
	Hidden = "hidden"
	Choice = "choice"
)

var keyPattern = regexp.MustCompile(`^[a-z0-9-]{1,60}(/[a-z0-9-]{1,60})?$`)

// ValidKey says whether s names a workspace or a page in one.
func ValidKey(s string) bool { return keyPattern.MatchString(s) }

// ErrKey is returned for a section name ValidKey refuses.
var ErrKey = errors.New("Name sections as workspace or workspace/page, in lowercase letters, digits and hyphens")

// Prefs are what a person chose for themselves.
type Prefs struct {
	// Hidden lists the sections they hid.
	Hidden []string `json:"hidden"`
	// Added lists the tabs of other workspaces' pages they turned on, such
	// as infrastructure/issues: the web shows those only when asked to.
	Added []string `json:"added,omitempty"`
	// SidebarCollapsed keeps the sidebar as a rail of icons.
	SidebarCollapsed bool `json:"sidebarCollapsed"`
	// Grouped says, for each list that can group its repeats (alerts,
	// events, executions), whether they want it grouped. A list they never
	// chose for is left out.
	Grouped map[string]bool `json:"grouped,omitempty"`
	// Panes is the size, in percent, they dragged each pane of a
	// full-width page to. A pane they never resized is left out.
	Panes map[string]float64 `json:"panes,omitempty"`
	// Switcher is how they change workspaces: new (the full-screen
	// switcher), menu (the classic menu in the new header), classic (the
	// header and menu from before) or default, the instance's choice. Empty is default.
	Switcher string `json:"switcher,omitempty"`
	// PinnedAreas are the workspaces they keep at the top of the switcher,
	// by id, in their order.
	PinnedAreas []string `json:"pinnedAreas,omitempty"`
}

// Switchers are the values Switcher may have.
var Switchers = []string{"new", "menu", "classic", "default"}

// maxPinnedAreas is more than there are workspaces.
const maxPinnedAreas = 50

// pinnedAreas checks and copies a list of workspace ids, without repeats.
// nil stays nil: the list was left out.
func pinnedAreas(list []string) ([]string, error) {
	if list == nil {
		return nil, nil
	}
	out := []string{}
	for _, k := range list {
		if !ValidKey(k) || strings.Contains(k, "/") {
			return nil, errors.New("pinnedAreas names workspaces by id, such as observe")
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) > maxPinnedAreas {
		return nil, errors.New("Pin at most 50 workspaces")
	}
	return out, nil
}

// GroupedLists are the lists Grouped may name.
var GroupedLists = []string{"alerts", "events", "executions"}

// PaneNames are the panes Panes may name, as page/pane. The web app lists
// the same (web/src/lib/panes.ts).
var PaneNames = []string{
	"scripts/list", "scripts/inputs", "scripts/results", "flows/executions",
	"stacks/list", "terminals/sessions", "website-code/files",
	"work/issue",
}

// validPane says whether a pane may be saved at a size.
func validPane(name string, size float64) bool {
	return slices.Contains(PaneNames, name) && size >= 1 && size <= 99
}

// Normalize sorts and checks the hidden sections, dropping duplicates.
func (p Prefs) Normalize() (Prefs, error) {
	out := Prefs{Hidden: []string{}, SidebarCollapsed: p.SidebarCollapsed, Grouped: p.Grouped, Panes: p.Panes, Switcher: p.Switcher}
	if p.Switcher != "" && !slices.Contains(Switchers, p.Switcher) {
		return Prefs{Hidden: []string{}}, errors.New("switcher must be new, menu, classic or default")
	}
	var err error
	if out.PinnedAreas, err = pinnedAreas(p.PinnedAreas); err != nil {
		return Prefs{Hidden: []string{}}, err
	}
	for k := range p.Grouped {
		if !slices.Contains(GroupedLists, k) {
			return Prefs{Hidden: []string{}}, errors.New("grouped may name alerts, events and executions")
		}
	}
	for k, size := range p.Panes {
		if !validPane(k, size) {
			return Prefs{Hidden: []string{}}, errors.New("panes may name " + strings.Join(PaneNames, ", ") + ", each from 1 to 99 percent")
		}
	}
	for _, k := range p.Hidden {
		k = strings.TrimSpace(k)
		if !ValidKey(k) {
			return Prefs{Hidden: []string{}}, ErrKey
		}
		if !slices.Contains(out.Hidden, k) {
			out.Hidden = append(out.Hidden, k)
		}
	}
	if p.Added != nil {
		out.Added = []string{}
	}
	for _, k := range p.Added {
		if !ValidKey(k) || !strings.Contains(k, "/") {
			return Prefs{Hidden: []string{}}, ErrKey
		}
		if !slices.Contains(out.Added, k) {
			out.Added = append(out.Added, k)
		}
	}
	if len(out.Added) > 500 {
		return Prefs{Hidden: []string{}}, errors.New("Add at most 500 tabs")
	}
	sort.Strings(out.Added)
	if len(out.Hidden) > 500 {
		return Prefs{Hidden: []string{}}, errors.New("Hide at most 500 sections")
	}
	sort.Strings(out.Hidden)
	return out, nil
}

// Lock is an administrator's decision about one section for one person.
type Lock struct {
	// Mode is shown or hidden.
	Mode string `json:"mode"`
	// Source is user (set for this person), group, instance, or workspace
	// (a page inside a workspace that is Always Hidden) or page (a
	// workspace kept because a page in it is Always Shown).
	Source string `json:"source"`
	// Name names the group or groups, or the section the lock follows.
	Name string `json:"name,omitempty"`
	// Conflict says groups disagreed and the more visible choice won.
	Conflict bool `json:"conflict,omitempty"`
}

// Effective is what decides a person's view: their own choices and the
// locks that override them.
type Effective struct {
	Prefs
	Locks map[string]Lock `json:"locks"`
	// SwitcherDefault is the instance's workspace switcher: new, menu or
	// classic,
	// for people who did not choose their own.
	// Only the person's own view carries it (InstanceSwitcher).
	SwitcherDefault string `json:"switcherDefault,omitempty"`
}

// Policy is one administrator setting.
type Policy struct {
	Scope     string `json:"scope"`
	ScopeID   string `json:"scopeId"`
	ScopeName string `json:"scopeName,omitempty"`
	Section   string `json:"section"`
	Mode      string `json:"mode"`
}

// Resolve turns the policies that apply to one person (the instance's,
// their groups' and their own) into locks: their own setting beats their
// groups', which beat the instance's. When groups disagree, Always Shown
// wins and the lock says so. User's Choice at a level leaves the decision
// to the next. Then a workspace that is Always Hidden hides its pages,
// and a page that is Always Shown keeps its workspace shown.
func Resolve(policies []Policy) map[string]Lock {
	type levels struct {
		user, instance       string
		shownBy, hiddenBy    []string
		hasUser, hasInstance bool
	}
	by := map[string]*levels{}
	for _, p := range policies {
		if p.Mode != Shown && p.Mode != Hidden {
			continue
		}
		l := by[p.Section]
		if l == nil {
			l = &levels{}
			by[p.Section] = l
		}
		switch p.Scope {
		case "user":
			l.user, l.hasUser = p.Mode, true
		case "instance":
			l.instance, l.hasInstance = p.Mode, true
		case "group":
			name := p.ScopeName
			if name == "" {
				name = p.ScopeID
			}
			if p.Mode == Shown {
				l.shownBy = append(l.shownBy, name)
			} else {
				l.hiddenBy = append(l.hiddenBy, name)
			}
		}
	}
	locks := map[string]Lock{}
	for key, l := range by {
		switch {
		case l.hasUser:
			locks[key] = Lock{Mode: l.user, Source: "user"}
		case len(l.shownBy) > 0:
			sort.Strings(l.shownBy)
			locks[key] = Lock{Mode: Shown, Source: "group", Name: strings.Join(l.shownBy, ", "), Conflict: len(l.hiddenBy) > 0}
		case len(l.hiddenBy) > 0:
			sort.Strings(l.hiddenBy)
			locks[key] = Lock{Mode: Hidden, Source: "group", Name: strings.Join(l.hiddenBy, ", ")}
		case l.hasInstance:
			locks[key] = Lock{Mode: l.instance, Source: "instance"}
		}
	}
	keys := make([]string, 0, len(locks))
	for k := range locks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ws, _, page := strings.Cut(k, "/")
		if !page {
			continue
		}
		if w, ok := locks[ws]; ok && w.Mode == Hidden {
			locks[k] = Lock{Mode: Hidden, Source: "workspace", Name: ws}
			continue
		}
		if locks[k].Mode == Shown {
			if _, ok := locks[ws]; !ok {
				locks[ws] = Lock{Mode: Shown, Source: "page", Name: k}
			}
		}
	}
	return locks
}

// Visible says whether the person sees a section. A page is hidden when
// its workspace is; a lock beats the person's own choice. "" (no
// section) is always visible.
func (e Effective) Visible(key string) bool {
	if key == "" {
		return true
	}
	ws, _, page := strings.Cut(key, "/")
	if page && !e.Visible(ws) {
		return false
	}
	if l, ok := e.Locks[key]; ok {
		return l.Mode == Shown
	}
	if page {
		if l, ok := e.Locks[ws]; ok && l.Mode == Hidden {
			return false
		}
	}
	return !slices.Contains(e.Hidden, key)
}

// AlwaysHidden says whether an administrator hid the section (or its
// workspace) for the person, so the web shows "hidden by your
// administrator" instead of the page.
func (e Effective) AlwaysHidden(key string) bool {
	ws, _, _ := strings.Cut(key, "/")
	for _, k := range []string{key, ws} {
		if l, ok := e.Locks[k]; ok {
			return l.Mode == Hidden
		}
	}
	return false
}

// Querier reads from the database or a transaction.
type Querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// LoadPrefs reads a person's own choices; a missing or unreadable value
// is nothing hidden.
func LoadPrefs(ctx context.Context, q Querier, userID string) Prefs {
	var p Prefs
	var b []byte
	if q.QueryRow(ctx, `SELECT section_prefs FROM users WHERE id::text=$1`, userID).Scan(&b) == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &p)
	}
	out, err := p.Normalize()
	if err != nil {
		// Keep the valid names of an older or damaged value.
		out = Prefs{Hidden: []string{}, SidebarCollapsed: p.SidebarCollapsed}
		for _, k := range p.Hidden {
			if ValidKey(k) {
				out.Hidden = append(out.Hidden, k)
			}
		}
		for _, k := range p.Added {
			if ValidKey(k) {
				out.Added = append(out.Added, k)
			}
		}
		for _, k := range GroupedLists {
			if on, ok := p.Grouped[k]; ok {
				if out.Grouped == nil {
					out.Grouped = map[string]bool{}
				}
				out.Grouped[k] = on
			}
		}
		for k, size := range p.Panes {
			if validPane(k, size) {
				if out.Panes == nil {
					out.Panes = map[string]float64{}
				}
				out.Panes[k] = size
			}
		}
		if slices.Contains(Switchers, p.Switcher) {
			out.Switcher = p.Switcher
		}
		out.PinnedAreas, _ = pinnedAreas(p.PinnedAreas)
	}
	return out
}

const policyColumns = `SELECT p.scope,p.scope_id,COALESCE(g.name,u.username,''),p.section,p.mode FROM section_policies p
 LEFT JOIN iam_groups g ON p.scope='group' AND g.id::text=p.scope_id LEFT JOIN users u ON p.scope='user' AND u.id::text=p.scope_id `

func scanPolicies(rows pgx.Rows) ([]Policy, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Policy, error) {
		var p Policy
		return p, row.Scan(&p.Scope, &p.ScopeID, &p.ScopeName, &p.Section, &p.Mode)
	})
}

// InstanceSwitcher reads the instance's workspace switcher. It is apart from
// ForUser, which also runs inside tenants' confined work, where the general
// settings cannot be read.
func InstanceSwitcher(ctx context.Context, q Querier) string {
	var s string
	if q.QueryRow(ctx, `SELECT COALESCE(value->>'switcher','') FROM settings WHERE key='general'`).Scan(&s) == nil && (s == "menu" || s == "classic") {
		return s
	}
	return "new"
}

// ForUser reads what decides a person's view: their own choices and the
// locks of the policies that apply to them.
func ForUser(ctx context.Context, q Querier, userID string) (Effective, error) {
	e := Effective{Prefs: LoadPrefs(ctx, q, userID), Locks: map[string]Lock{}}
	rows, err := q.Query(ctx, policyColumns+`WHERE p.mode<>'choice' AND (p.scope='instance' OR (p.scope='user' AND p.scope_id=$1)
 OR (p.scope='group' AND p.scope_id IN (SELECT group_id::text FROM iam_group_members WHERE user_id::text=$1)))`, userID)
	if err != nil {
		return e, err
	}
	list, err := scanPolicies(rows)
	if err != nil {
		return e, err
	}
	e.Locks = Resolve(list)
	return e, nil
}

// Policies lists every administrator setting that still applies (not
// User's Choice, and for groups and people that still exist).
func Policies(ctx context.Context, q Querier) ([]Policy, error) {
	rows, err := q.Query(ctx, policyColumns+`WHERE p.mode<>'choice' AND (p.scope='instance' OR g.id IS NOT NULL OR u.id IS NOT NULL)
 ORDER BY p.scope,p.scope_id,p.section`)
	if err != nil {
		return nil, err
	}
	return scanPolicies(rows)
}

// eventSections maps WeManageIt's own event types to the section they
// come from. Alert types are alert.<type>. Types not listed here, such as
// account security (alert.identity) and Core's own health, belong to no
// section and are never silenced.
var eventSections = map[string]string{
	"alert.tenant_quota":                     "security-access/tenants",
	"alert.server_usage_cpu":                 "infrastructure/monitoring",
	"alert.server_usage_memory":              "infrastructure/monitoring",
	"alert.server_usage_disk":                "infrastructure/monitoring",
	"alert.server_unreachable":               "infrastructure/environments",
	"alert.container_state":                  "infrastructure/containers",
	"alert.stack_state":                      "infrastructure/compose-stacks",
	"alert.image_update":                     "infrastructure/image-updates",
	"alert.update_proposal":                  "infrastructure/update-proposals",
	"alert.swarm_health":                     "infrastructure/docker-swarm",
	"alert.proxmox_health":                   "infrastructure/proxmox",
	"alert.proxmox_guest_stopped":            "infrastructure/proxmox",
	"alert.proxmox_backup_missing":           "infrastructure/proxmox",
	"alert.proxmox_node_updates":             "infrastructure/proxmox",
	"alert.proxmox_disk_health":              "infrastructure/proxmox",
	"alert.proxmox_certificate":              "infrastructure/proxmox",
	"alert.proxmox_template_age":             "infrastructure/proxmox",
	"alert.proxmox_capacity":                 "infrastructure/proxmox",
	"alert.proxmox_snapshots":                "infrastructure/proxmox",
	"alert.proxmox_drift":                    "infrastructure/proxmox",
	"alert.vulnerability_report":             "security-access/vulnerabilities",
	"alert.backup_run":                       "backup-recovery/backups",
	"alert.backup_maintenance":               "backup-recovery/backups",
	"alert.uptime_monitor":                   "status/monitors",
	"alert.uptime_certificate":               "status/monitors",
	"alert.uptime_path":                      "status/monitors",
	"alert.uptime_core":                      "status/monitors",
	"alert.compliance":                       "security-access/compliance",
	"alert.incident_unrouted":                "incidents/incidents",
	"alert.observability_rule":               "observe/alert-rules",
	"alert.observability_datasource":         "observe/data-sources",
	"alert.observability_report":             "observe/snapshots",
	"alert.app_report":                       "automation/apps",
	"alert.network_quality":                  "observe/network-quality",
	"alert.delivery_report":                  "automation/delivery-metrics",
	"alert.analytics_report":                 "observe/web-analytics",
	"alert.application_error":                "observe/errors",
	"alert.advertising":                      "advertising/advertising-overview",
	"alert.advertising_report":               "advertising/advertising-reports",
	"alert.fail2ban":                         "security-access/fail2ban",
	"alert.crowdsec_decision_spike":          "security-access/crowdsec",
	"alert.crowdsec_protected_banned":        "security-access/crowdsec",
	"alert.crowdsec_lapi_unreachable":        "security-access/crowdsec",
	"alert.crowdsec_bouncer_stale":           "security-access/crowdsec",
	"alert.crowdsec_machine_stale":           "security-access/crowdsec",
	"alert.crowdsec_hub_updates":             "security-access/crowdsec",
	"alert.crowdsec_backup_failed":           "security-access/crowdsec",
	"alert.crowdsec_held_updates":            "security-access/crowdsec",
	"alert.crowdsec_down":                    "security-access/crowdsec",
	"alert.security_detection":               "security-access/detections",
	"alert.security_case_overdue":            "security-access/cases",
	"alert.security_secret_leak":             "security-access/secret-scanning",
	"alert.secret_expiring":                  "security-access/secrets",
	"alert.secret_stale":                     "security-access/secrets",
	"alert.secret_unused":                    "security-access/secrets",
	"alert.secret_rotation":                  "security-access/secrets",
	"alert.secret_break_glass":               "security-access/secrets",
	"alert.secret_committed":                 "security-access/secrets",
	"alert.security_report":                  "security-access/security-reports",
	"alert.firewall_exposure":                "security-access/firewall",
	"alert.network_path":                     "security-access/firewall",
	"alert.firewall_drift":                   "security-access/firewall",
	"alert.firewall_threat_match":            "security-access/firewall",
	"alert.firewall_ids":                     "security-access/firewall",
	"alert.firewall_response":                "security-access/firewall",
	"alert.database":                         "infrastructure/databases",
	"alert.change_freeze":                    "automation/change-calendar",
	"alert.cost_budget":                      "overview/cost",
	"alert.cloud_provisioning":               "infrastructure/cloud",
	"alert.ai_usage":                         "ai/ai-usage",
	"alert.ai_model_server_down":             "ai/ai-local-models",
	"alert.ai_model_gpu_memory":              "ai/ai-local-models",
	"alert.run_blocked":                      "automation",
	"alert.flow":                             "automation/flows",
	"alert.notify_source":                    "notifications/sources",
	"alert.readiness_shortfall":              "infrastructure/readiness",
	"alert.readiness_slipped":                "infrastructure/readiness",
	"alert.recovery_rpo_breach":              "backup-recovery/recovery-objectives",
	"alert.recovery_untested":                "backup-recovery/recovery-objectives",
	"alert.remote_break_glass":               "remote-access/access-requests",
	"alert.recovery_drill_failed":            "backup-recovery/recovery-drills",
	"alert.iac_drift_detected":               "iac/iac-drift",
	"update.available":                       "infrastructure/image-updates",
	"firewall.report":                        "security-access/firewall",
	"alert.network_path_private_exposed":     "security-access/firewall",
	"alert.network_path_public_not_proxied":  "security-access/firewall",
	"alert.network_path_public_no_route":     "security-access/firewall",
	"alert.network_path_docker_bypass":       "security-access/firewall",
	"alert.network_path_class_mismatch":      "security-access/firewall",
	"alert.network_path_no_outbound":         "security-access/firewall",
	"alert.network_path_proxy_target_public": "security-access/firewall",
	"alert.network_path_mesh_no_rules":       "security-access/firewall",
	"alert.network_path_mesh_route_unused":   "security-access/firewall",
	"alert.network_path_egress_mismatch":     "security-access/firewall",
	"alert.network_path_mesh_range_refused":  "security-access/firewall",
}

// eventPrefixes map the other families of event types by their prefix.
var eventPrefixes = []prefixed{
	// Proxmox Backup Server's alerts keep the retired plugin's names; it is
	// built in now.
	{"alert.plugin:wemanageit.pbs:", "backup-recovery/proxmox-backup-server"},
	{"alert.plugin:", "integrations"},
	{"job.", "automation/executions"},
	{"backup.", "backup-recovery/backups"},
	{"incident.", "incidents/incidents"},
	{"oncall.", "incidents/incidents"},
	{"stack.", "infrastructure/compose-stacks"},
	{"procedure.", "automation/procedures"},
	{"runbook.", "automation/runbooks"},
	{"approval.", "automation/approvals"},
}

// ForEvent is the section an event type comes from, or "" for none
// (events from Notifications sources, account security, Core's health).
func ForEvent(eventType string) string {
	if s, ok := eventSections[eventType]; ok {
		return s
	}
	for _, p := range eventPrefixes {
		if strings.HasPrefix(eventType, p.prefix) {
			return p.section
		}
	}
	return ""
}

// EventSections lists the mapped event types, for documentation and
// tests.
func EventSections() map[string]string {
	out := make(map[string]string, len(eventSections)+len(eventPrefixes))
	for k, v := range eventSections {
		out[k] = v
	}
	for _, p := range eventPrefixes {
		out[p.prefix+"*"] = p.section
	}
	return out
}

// Critical is the one level that reaches a person from a hidden section.
const Critical = "critical"

// Silenced says whether an event of the type and level stays away from a
// person who hid its section (or whose administrator did): every level
// but critical.
func (e Effective) Silenced(eventType, level string) bool {
	if level == Critical {
		return false
	}
	return !e.Visible(ForEvent(eventType))
}

// Silencer answers Silenced for many people, reading each person once.
type Silencer struct {
	q     Querier
	cache map[string]Effective
}

// NewSilencer reads people's sections from q as they are asked about.
func NewSilencer(q Querier) *Silencer { return &Silencer{q: q, cache: map[string]Effective{}} }

// Silenced says whether the event stays away from the person. A failure
// to read their sections delivers it.
func (s *Silencer) Silenced(ctx context.Context, userID, eventType, level string) bool {
	if userID == "" || level == Critical || ForEvent(eventType) == "" {
		return false
	}
	e, ok := s.cache[userID]
	if !ok {
		q := s.q
		// Inside a transaction, read under a savepoint, so a failed read
		// cannot spoil what the caller is writing.
		if tx, isTx := s.q.(pgx.Tx); isTx {
			sp, err := tx.Begin(ctx)
			if err != nil {
				return false
			}
			defer sp.Rollback(ctx)
			q = sp
		}
		var err error
		if e, err = ForUser(ctx, q, userID); err != nil {
			return false
		}
		s.cache[userID] = e
	}
	return e.Silenced(eventType, level)
}

// searchSections maps each search result type to the page its results
// list on. Every type Core registers has one (a test checks); plugin
// types (plugin:<id>:<type>) are Integrations.
var searchSections = map[string]string{
	"server":            "infrastructure/environments",
	"stack":             "infrastructure/compose-stacks",
	"service":           "infrastructure/compose-stacks",
	"container":         "infrastructure/containers",
	"swarm":             "infrastructure/docker-swarm",
	"asset":             "infrastructure/inventory",
	"repository":        "integrations/git-repositories",
	"registry":          "integrations/registries",
	"webhook":           "integrations/git-webhooks",
	"plugin":            "integrations/marketplace",
	"plugin-page":       "integrations",
	"checkout":          "automation/checkouts",
	"build":             "automation/image-builds",
	"builder":           "automation/build-runners",
	"sync":              "automation/resource-syncs",
	"route":             "automation/http-routes",
	"action":            "automation/actions",
	"flow":              "automation/flows",
	"app":               "automation/apps",
	"procedure":         "automation/procedures",
	"schedule":          "automation/schedules",
	"resource":          "automation/connections",
	"pipeline":          "automation/pipelines",
	"workspace":         "automation",
	"website":           "websites/sites",
	"backup-policy":     "backup-recovery/backups",
	"monitor":           "status/monitors",
	"status-page":       "status/status-pages",
	"user":              "security-access/identity-access",
	"group":             "security-access/identity-access",
	"remote-connection": "remote-access/remote-connections",
	// Kinds of the search Core answers with while the index is first built
	// (resources.Search).
	"environment": "infrastructure/environments",
	"automation":  "automation/gitops-automation",
}

// ForSearchType is the section a search result type's results belong to,
// or "" for a type no mapping names.
func ForSearchType(name string) string {
	if strings.HasPrefix(name, "plugin:") {
		return "integrations"
	}
	return searchSections[name]
}

// pageSections names the section of each page Core's summaries point to
// (Page in attention items), as the web app names them (pageAreas).
var pageSections = map[string]string{
	"Monitoring":                   "infrastructure/monitoring",
	"Servers":                      "infrastructure/servers",
	"Environments":                 "infrastructure/environments",
	"Containers":                   "infrastructure/containers",
	"Compose stacks":               "infrastructure/compose-stacks",
	"Docker Swarm":                 "infrastructure/docker-swarm",
	"Kubernetes":                   "infrastructure/kubernetes",
	"Proxmox":                      "infrastructure/proxmox",
	"Cloud":                        "infrastructure/cloud",
	"Databases":                    "infrastructure/databases",
	"Image updates":                "infrastructure/image-updates",
	"Update proposals":             "infrastructure/update-proposals",
	"Executions":                   "automation/executions",
	"Approvals":                    "automation/approvals",
	"Vulnerabilities":              "security-access/vulnerabilities",
	"Compliance":                   "security-access/compliance",
	"Deploy Policies":              "security-access/deploy-policies",
	"Fail2ban":                     "security-access/fail2ban",
	"Firewall":                     "security-access/firewall",
	"Detections":                   "security-access/detections",
	"File Integrity":               "security-access/file-integrity",
	"Cases":                        "security-access/cases",
	"Assessments":                  "security-access/assessments",
	"Hunt":                         "security-access/hunt",
	"Secret Scanning":              "security-access/secret-scanning",
	"Security Reports":             "security-access/security-reports",
	"Secrets":                      "security-access/secrets",
	"Backups":                      "backup-recovery/backups",
	"Proxmox Backup Server":        "backup-recovery/proxmox-backup-server",
	"Monitors":                     "status/monitors",
	"Incidents":                    "incidents/incidents",
	"Alert rules":                  "observe/alert-rules",
	"Data sources":                 "observe/data-sources",
	"Query Library":                "observe/query-library",
	"Network quality":              "observe/network-quality",
	"SLOs":                         "observe/slos",
	"Cost":                         "overview/cost",
	"Alerts":                       "overview/alerts",
	"Change calendar":              "automation/change-calendar",
	"Delivery metrics":             "automation/delivery-metrics",
	"CI pipelines":                 "automation/ci-pipelines",
	"Web analytics":                "observe/web-analytics",
	"Errors":                       "observe/errors",
	"Advertising overview":         "advertising/advertising-overview",
	"Advertising campaigns":        "advertising/advertising-campaigns",
	"Advertising create":           "advertising/advertising-create",
	"Advertising library":          "advertising/advertising-library",
	"Advertising research":         "advertising/advertising-research",
	"Advertising brands":           "advertising/advertising-brands",
	"Advertising queue":            "advertising/advertising-queue",
	"Advertising reports":          "advertising/advertising-reports",
	"Advertising insights":         "advertising/advertising-insights",
	"Advertising rules":            "advertising/advertising-rules",
	"Advertising connections":      "advertising/advertising-connections",
	"Business companies":           "business/business-companies",
	"Business requests":            "business/business-requests",
	"Business servers":             "business/business-servers",
	"Business incidents":           "business/business-incidents",
	"Business deals":               "business/business-deals",
	"Business follow-ups":          "business/business-follow-ups",
	"Business playbooks":           "business/business-playbooks",
	"Business reports":             "business/business-reports",
	"Business contracts":           "business/business-contracts",
	"Business quotes":              "business/business-quotes",
	"Business service catalogue":   "business/business-service-catalogue",
	"Business purchasing":          "business/business-purchasing",
	"Business stock":               "business/business-stock",
	"Business expenses":            "business/business-expenses",
	"Business invoices":            "business/business-invoices",
	"Business margin":              "business/business-margin",
	"Business budgets":             "business/business-budgets",
	"Business directory":           "business/business-directory",
	"Business my page":             "business/business-my-page",
	"Business leave":               "business/business-leave",
	"Business joining and leaving": "business/business-joining-and-leaving",
	"Business time sheets":         "business/business-time-sheets",
	"Business equipment":           "business/business-equipment",
	"Business policies and news":   "business/business-policies-and-news",
	"Business personal data":       "business/business-personal-data",
	"Recent changes":               "automation/recent-changes",
	"CrowdSec":                     "security-access/crowdsec",
	"Intrusion protection":         "security-access/intrusion-protection",
	"Readiness":                    "infrastructure/readiness",
	"Recovery":                     "backup-recovery/recovery",
	"Recovery objectives":          "backup-recovery/recovery-objectives",
	"Recovery plans":               "backup-recovery/recovery-plans",
	"Recovery runs":                "backup-recovery/recovery-runs",
	"Recovery drills":              "backup-recovery/recovery-drills",
	"Recovery reports":             "backup-recovery/recovery-reports",
	"Remote connections":           "remote-access/remote-connections",
	"Remote sessions":              "remote-access/remote-sessions",
	"Session recordings":           "remote-access/session-recordings",
	"Access requests":              "remote-access/access-requests",
	"Access policies":              "remote-access/access-policies",
	"Access reviews":               "remote-access/access-reviews",
	"IaC overview":                 "iac/iac-overview",
	"IaC projects":                 "iac/iac-projects",
	"IaC runs":                     "iac/iac-runs",
	"IaC runners":                  "iac/iac-runners",
	"IaC drift":                    "iac/iac-drift",
	"IaC resources":                "iac/iac-resources",
	"IaC policies":                 "iac/iac-policies",
	"Your work":                    "work/your-work",
	"Work projects":                "work/work-projects",
	"Issues":                       "work/issues",
	"Work boards":                  "work/work-boards",
	"Backlog":                      "work/backlog",
	"Work reports":                 "work/work-reports",
	"Work forms":                   "work/work-forms",
	"Work development":             "work/work-development",
	"Work filters":                 "work/work-filters",
	"Work dashboards":              "work/work-dashboards",
	"Work queues":                  "work/work-queues",
	"Work timeline":                "work/work-timeline",
	"Work plans":                   "work/work-plans",
	"Work calendar":                "work/work-calendar",
	"Work goals":                   "work/work-goals",
	"Work teams":                   "work/work-teams",
	"Work summary":                 "work/work-summary",
	"Work project settings":        "work/work-project-settings",
	"Work automation":              "work/work-automation",
	"Work settings":                "work/work-settings",
}

// ForPage is the section of a page Core links to by name, or "" for
// Settings and pages it does not name.
func ForPage(page string) string { return pageSections[page] }

// SearchSections and PageSections list the mappings, for tests.
func SearchSections() map[string]string { return searchSections }
func PageSections() map[string]string   { return pageSections }

// Shows says whether an item about a section, at a level, is shown to the
// person: critical items always are, like notifications.
func (e Effective) Shows(section, level string) bool {
	return level == Critical || e.Visible(section)
}

// Hides says whether the person hides anything at all, so callers can
// skip work for most people.
func (e Effective) Hides() bool { return len(e.Hidden) > 0 || len(e.Locks) > 0 }
