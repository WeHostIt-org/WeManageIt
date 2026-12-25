package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The change timeline is one read-only view of what changed, over the
// records other modules already keep: the change ledger, the audit trail,
// the inventory's history, backup and restore executions, upgrades and the
// change events plugins report. It copies nothing, and it never reads an
// audit entry's details, so a value (or a secret) that changed is not in
// it: it says that something changed, what, when and by whom.

// Areas group changes by what they touch, in the order the UI shows them.
var Areas = []string{AreaDeployments, AreaRestarts, AreaUpgrades, AreaAutomation, AreaFirewall, AreaSecrets, AreaBackups, AreaCloud, AreaAccess, AreaMonitoring, AreaSettings, AreaInventory, AreaPlugins, AreaOther}

const (
	AreaDeployments = "deployments"
	AreaRestarts    = "restarts"
	AreaUpgrades    = "upgrades"
	AreaAutomation  = "automation"
	AreaFirewall    = "firewall"
	AreaSecrets     = "secrets"
	AreaBackups     = "backups"
	AreaCloud       = "cloud"
	AreaAccess      = "access"
	AreaMonitoring  = "monitoring"
	AreaSettings    = "settings"
	AreaInventory   = "inventory"
	AreaPlugins     = "plugins"
	AreaOther       = "other"
)

// areaOf places a change by its action or execution kind.
var areaPrefix = map[string]string{
	"stack": AreaDeployments, "stacks": AreaDeployments, "compose": AreaDeployments, "swarm": AreaDeployments, "git": AreaDeployments, "gitops": AreaDeployments,
	"kubernetes": AreaDeployments, "container": AreaDeployments, "containers": AreaDeployments, "app": AreaDeployments, "template": AreaDeployments,
	"import": AreaDeployments, "workload": AreaDeployments, "website": AreaDeployments, "delivery": AreaDeployments, "promotion": AreaDeployments,
	"image": AreaUpgrades, "image-updates": AreaUpgrades, "update": AreaUpgrades, "updates": AreaUpgrades, "versions": AreaUpgrades, "host": AreaUpgrades,
	"flow": AreaAutomation, "action": AreaAutomation, "actions": AreaAutomation, "procedure": AreaAutomation, "runbook": AreaAutomation, "schedule": AreaAutomation,
	"trigger": AreaAutomation, "pipeline": AreaAutomation, "edge": AreaAutomation, "workspace": AreaAutomation, "vulnerability": AreaAutomation, "compliance": AreaAutomation,
	"firewall": AreaFirewall, "fail2ban": AreaFirewall, "crowdsec": AreaFirewall, "route": AreaFirewall, "network": AreaFirewall, "domain": AreaFirewall, "tls": AreaFirewall,
	"secret": AreaSecrets, "secrets": AreaSecrets, "credential": AreaSecrets, "credentials": AreaSecrets, "certificate": AreaSecrets, "ssh": AreaSecrets, "vault": AreaSecrets,
	"backup": AreaBackups, "backupjob": AreaBackups, "recovery": AreaBackups, "restore": AreaBackups,
	"cloud": AreaCloud, "proxmox": AreaCloud, "iac": AreaCloud, "aci": AreaCloud,
	"user": AreaAccess, "iam": AreaAccess, "auth": AreaAccess, "remote": AreaAccess, "agent": AreaAccess, "teleport": AreaAccess, "terminal": AreaAccess,
	"uptime": AreaMonitoring, "observability": AreaMonitoring, "alert": AreaMonitoring, "alerter": AreaMonitoring, "incident": AreaMonitoring, "oncall": AreaMonitoring, "notify": AreaMonitoring,
	"settings": AreaSettings, "audit": AreaSettings, "jobs": AreaSettings, "environment": AreaSettings, "instance": AreaSettings, "push": AreaSettings, "search": AreaSettings,
	"inventory": AreaInventory, "plugin": AreaPlugins,
}

var restartVerbs = []string{"start", "stop", "restart", "reboot", "pause", "unpause", "kill", "down", "scale", "wake"}

func areaOf(action, class string) string {
	verb := action[strings.LastIndexByte(action, '.')+1:]
	prefix, _, _ := strings.Cut(action, ".")
	area := areaPrefix[prefix]
	switch {
	case class == Restores:
		return AreaBackups
	case class == Updates:
		return AreaUpgrades
	case class == Runbooks || class == Automation || class == Remediation:
		return AreaAutomation
	case (area == AreaDeployments || area == AreaCloud) && slices.Contains(restartVerbs, verb):
		return AreaRestarts
	case (verb == "settings" || strings.HasSuffix(action, ".settings.save")) && area != AreaSecrets && area != AreaFirewall && area != AreaAccess:
		return AreaSettings
	case area != "":
		return area
	case class == Deploys:
		return AreaDeployments
	}
	return AreaOther
}

// Object is something a change touched, or that a question is about: a
// server, stack, container (<Server ID>/<name>), another permission kind,
// or an inventory asset.
type Object struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (o Object) key() string { return o.Kind + ":" + o.ID }

// Change is one change, by reference to the record it was read from.
type Change struct {
	// ID is <source>:<the record's ID>.
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Source is ledger, audit, inventory, execution, upgrade or plugin.
	Source string `json:"source"`
	Area   string `json:"area"`
	// Action is the audit action, execution kind or event type.
	Action  string   `json:"action"`
	Summary string   `json:"summary"`
	Objects []Object `json:"objects"`
	Actor   string   `json:"actor"`
	Origin  string   `json:"origin,omitempty"`
	// State is succeeded, failed, running or empty when not known.
	State      string     `json:"state"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// JobID is the execution, for a link.
	JobID string `json:"jobId,omitempty"`
}

// record is a change with what decides who may read it.
type record struct {
	Change
	actorID string
	// asset is the inventory asset an inventory change is about.
	asset string
	// staff changes are read by administrators and people who may read the
	// audit trail only, whatever their objects are.
	staff bool
}

// Map is the inventory's service map, as the timeline uses it.
type Map interface {
	// Nearby lists the assets within depth steps of the named ones, by
	// asset key, with how many steps away each is (0 for themselves).
	Nearby(ctx context.Context, keys []string, depth int) (map[string]int, error)
	// ReadableBy decides which assets a person may read.
	ReadableBy(ctx context.Context, u platform.User) func(assetID string) bool
}

// reader decides what one person sees. Every answer goes through it.
type reader struct {
	user platform.User
	// trail reads every change: administrators, and people who may read
	// the audit trail.
	trail bool
	reach platform.Reach
	asset func(id string) bool
	known map[string]bool
}

// readerOf is the reader of the person making r.
func (m *Module) readerOf(r *http.Request) *reader {
	u := platform.CurrentUser(r)
	rd := &reader{user: u, trail: u.Role == "admin" || (m.Permits != nil && m.Permits(r, "GET", "/api/audit")), reach: platform.Reaching(r, "read"), known: map[string]bool{}}
	rd.asset = m.assetsOf(r.Context(), u)
	return rd
}

// assetsOf reads what u may see of the inventory once, when first asked.
func (m *Module) assetsOf(ctx context.Context, u platform.User) func(string) bool {
	var has func(string) bool
	return func(id string) bool {
		if m.Map == nil {
			return false
		}
		if has == nil {
			has = m.Map.ReadableBy(ctx, u)
		}
		return has(id)
	}
}

// scopedKinds are the permission kinds an object may have besides servers,
// stacks and containers.
var scopedKinds = []string{"swarm", "registry", "backup-policy", "uptime-monitor", "status-page", "procedure", "repository", "build", "checkout", "database"}

// object reports whether the person may read o.
func (rd *reader) object(o Object) bool {
	if rd.trail && o.Kind != "asset" {
		return true
	}
	k := o.key()
	if v, ok := rd.known[k]; ok {
		return v
	}
	ok := false
	switch {
	case o.Kind == "server" || o.Kind == "stack":
		ok = rd.reach != nil && rd.reach(o.Kind, o.ID)
	case o.Kind == "container":
		env, _, _ := strings.Cut(o.ID, "/")
		ok = rd.reach != nil && rd.reach("server", env)
	case o.Kind == "asset":
		ok = rd.asset != nil && rd.asset(o.ID)
	case slices.Contains(scopedKinds, o.Kind):
		ok = rd.reach != nil && rd.reach(o.Kind, o.ID)
	}
	rd.known[k] = ok
	return ok
}

// reads reports whether the person may read a change: all of what it
// touched. A change that names nothing is for the audit trail's readers
// and whoever made it.
func (rd *reader) reads(c record) bool {
	if rd.trail || (c.actorID != "" && c.actorID == rd.user.ID) {
		return true
	}
	if c.staff {
		return false
	}
	if c.asset != "" {
		return rd.object(Object{Kind: "asset", ID: c.asset})
	}
	if len(c.Objects) == 0 {
		return false
	}
	for _, o := range c.Objects {
		if !rd.object(o) {
			return false
		}
	}
	return true
}

// objectOf reads an audit entry's resource ("stack:<id>").
func objectOf(resource string) (Object, bool) {
	kind, id, ok := strings.Cut(resource, ":")
	if !ok || id == "" || len(id) > 300 {
		return Object{}, false
	}
	switch kind {
	case "environment", "host":
		kind = "server"
	case "container":
		// Other resources of a container name neither its Server nor it.
		if env, name, ok := strings.Cut(id, "/"); !ok || !uuidPattern.MatchString(env) || name == "" {
			return Object{}, false
		}
		return Object{Kind: kind, ID: id}, true
	}
	if kind == "server" || kind == "stack" || slices.Contains(scopedKinds, kind) {
		if !uuidPattern.MatchString(id) {
			return Object{}, false
		}
		return Object{Kind: kind, ID: strings.ToLower(id)}, true
	}
	return Object{}, false
}

// auditObject is what an audit entry is about. Some modules name only the
// ID, and their action says of what.
func auditObject(action, resource string) (Object, bool) {
	if uuidPattern.MatchString(resource) {
		switch prefix, _, _ := strings.Cut(action, "."); prefix {
		case "stack":
			return Object{Kind: "stack", ID: strings.ToLower(resource)}, true
		case "environment":
			return Object{Kind: "server", ID: strings.ToLower(resource)}, true
		}
	}
	return objectOf(resource)
}

// notChanges are the audit actions that change nothing (by their last
// word), and those another source of the timeline already has.
const notChanges = `action !~ '[._-](view|viewed|read|reveal|export|download|preview|test|check|search|list|open|request|listen|signin|csv|ics|tgz|yaml|plan|verify|dryrun|step-up|watch|unwatch|refused)$'
 AND action !~ '^(auth\.(log|session\.)|change\.(allowed|warned|blocked|approved|overridden|deferred|skipped)$)'
 AND action NOT IN ('auth.sso','auth.register','auth.desktop.approve','auth.suspicious','auth.backchannel-logout','auth.elevation.expire','plugin.event','update.available',
 'schedule.occurrence','flow.binary.sweep','audit.head')
 AND outcome NOT IN ('denied','refused','rejected','blocked','skipped','forbidden')`

// AuditQuery reads a tenant's change and identity entries, never their
// details. Its category test is the audit_changes index's.
const AuditQuery = `SELECT id::text,created_at,actor,actor_id,action,resource,outcome FROM audit
 WHERE category IN ('','change','identity') AND created_at>=$1 AND created_at<=$2 AND tenant_id=$3 AND ` + notChanges + `
 ORDER BY created_at DESC,id DESC LIMIT $4`

// auditIndex keeps the timeline fast on a large trail: most entries are
// requests, which it leaves out (entries without a category are changes
// from before categories, or written without one). Built concurrently, so
// the trail keeps taking writes.
const auditIndex = `CREATE INDEX CONCURRENTLY IF NOT EXISTS audit_changes ON audit(created_at DESC,id DESC) WHERE category IN ('','change','identity')`

// past turns an action's last word into what happened.
var past = map[string]string{"create": "created", "add": "added", "save": "saved", "update": "updated", "delete": "deleted", "remove": "removed", "deploy": "deployed", "redeploy": "redeployed",
	"start": "started", "stop": "stopped", "restart": "restarted", "reboot": "rebooted", "pause": "paused", "resume": "resumed", "apply": "applied", "approve": "approved", "archive": "archived",
	"restore": "restored", "revoke": "revoked", "rotate": "rotated", "import": "imported", "publish": "published", "unpublish": "unpublished", "enable": "turned on", "disable": "turned off", "install": "installed",
	"uninstall": "uninstalled", "upgrade": "upgraded", "rollback": "rolled back", "move": "moved", "rename": "renamed", "run": "run", "cancel": "cancelled", "grant": "granted", "reject": "rejected",
	"ban": "banned", "lock": "locked", "unlock": "unlocked", "sync": "synchronised", "refresh": "refreshed", "accept": "accepted", "confirm": "confirmed", "configure": "configured", "settings": "settings changed",
	"change": "changed", "set": "set", "replace": "replaced", "destroy": "destroyed", "prune": "pruned", "purge": "purged", "resolve": "resolved", "connect": "connected", "disconnect": "disconnected",
	"link": "linked", "unlink": "unlinked", "attach": "attached", "detach": "detached", "merge": "merged", "split": "split", "release": "released", "forget": "forgotten", "renew": "renewed", "scale": "scaled"}

// sentence says an action in words: "firewall.rule.create" is "Firewall
// rule created".
func sentence(action string) string {
	words := strings.Split(action, ".")
	last := words[len(words)-1]
	if p, ok := past[last]; ok && len(words) > 1 {
		words[len(words)-1] = p
	}
	s := strings.NewReplacer("-", " ", "_", " ").Replace(strings.Join(words, " "))
	if s == "" {
		return "Changed"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func stateOf(outcome string) string {
	switch o := strings.ToLower(outcome); {
	case o == "failed" || o == "error" || o == "failure" || strings.HasPrefix(o, "failed"):
		return "failed"
	case o == "started" || o == "running" || o == "pending" || o == "queued":
		return "running"
	case o == "cancelled":
		return "cancelled"
	case o == "":
		return ""
	}
	return "succeeded"
}

// batch is what one source has in [from, to], newest first; more says it
// has older ones there that the limit left out.
type batch struct {
	list []record
	more bool
}

func (m *Module) rows(ctx context.Context, limit int, query string, args []any, scan func(pgx.Rows) (record, error)) (batch, error) {
	m.SourceReads.Add(1)
	rows, err := m.DB.Query(ctx, query, append(args, limit+1)...)
	if err != nil {
		return batch{}, err
	}
	defer rows.Close()
	b := batch{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return batch{}, err
		}
		if len(b.list) == limit {
			b.more = true
			break
		}
		b.list = append(b.list, c)
	}
	return b, rows.Err()
}

func (m *Module) fromLedger(ctx context.Context, from, to time.Time, id tenant.ID, limit int) (batch, error) {
	return m.rows(ctx, limit, `SELECT e.id::text,e.at,e.kind,e.class,e.label,e.servers::text[],e.stacks::text[],e.actor,COALESCE(e.actor_id::text,''),e.origin,COALESCE(e.job_id::text,''),
 COALESCE(NULLIF(e.state,''),j.state,''),COALESCE(e.finished_at,j.finished_at) FROM change_events e LEFT JOIN jobs j ON j.id=e.job_id
 WHERE e.at>=$1 AND e.at<=$2 AND e.tenant_id=$3 AND e.decision IN ('allowed','warned','approved','overridden') ORDER BY e.at DESC,e.id DESC LIMIT $4`,
		[]any{from, to, int64(id)}, func(rows pgx.Rows) (record, error) {
			var c record
			var class, label string
			var servers, stacks []string
			err := rows.Scan(&c.ID, &c.At, &c.Action, &class, &label, &servers, &stacks, &c.Actor, &c.actorID, &c.Origin, &c.JobID, &c.State, &c.FinishedAt)
			c.ID, c.Source, c.Area = "ledger:"+c.ID, "ledger", areaOf(c.Action, class)
			c.State = stateOf(c.State)
			c.Summary = sentence(c.Action)
			if label != "" && label != c.Action {
				c.Summary += ": " + label
			}
			for _, s := range stacks {
				c.Objects = append(c.Objects, Object{Kind: "stack", ID: s})
			}
			for _, s := range servers {
				c.Objects = append(c.Objects, Object{Kind: "server", ID: s})
			}
			return c, err
		})
}

func (m *Module) fromAudit(ctx context.Context, from, to time.Time, id tenant.ID, limit int) (batch, error) {
	return m.rows(ctx, limit, AuditQuery, []any{from, to, int64(id)}, func(rows pgx.Rows) (record, error) {
		var c record
		var resource, outcome string
		err := rows.Scan(&c.ID, &c.At, &c.Actor, &c.actorID, &c.Action, &resource, &outcome)
		c.ID, c.Source, c.Area, c.Summary, c.State = "audit:"+c.ID, "audit", areaOf(c.Action, ""), sentence(c.Action), stateOf(outcome)
		if o, ok := auditObject(c.Action, resource); ok {
			c.Objects = []Object{o}
		} else {
			c.staff = true
		}
		// Secrets and access are the trail's readers' business, also when
		// they are about a Server someone may read.
		if c.Area == AreaSecrets || c.Area == AreaAccess {
			c.staff = true
		}
		return c, err
	})
}

var assetWords = map[string]string{"created": "%s added", "removed": "%s removed", "restored": "%s is back"}

func (m *Module) fromInventory(ctx context.Context, from, to time.Time, id tenant.ID, limit int) (batch, error) {
	// People's inventory changes are in the audit trail; these are what
	// collection saw appear, go and come back. It also records "restored"
	// for an asset one collection missed: that one never went.
	return m.rows(ctx, limit, `SELECT c.id::text,c.at,c.change,c.actor,a.id::text,a.key,a.kind,a.name FROM inventory_changes c JOIN inventory_assets a ON a.id=c.asset_id
 WHERE c.at>=$1 AND c.at<=$2 AND c.tenant_id=$3 AND c.actor_kind<>'user' AND (c.change IN ('created','removed') OR c.change='restored' AND
  (SELECT p.change FROM inventory_changes p WHERE p.asset_id=c.asset_id AND p.id<c.id AND p.change IN ('created','removed','restored') ORDER BY p.id DESC LIMIT 1)='removed') ORDER BY c.at DESC,c.id DESC LIMIT $4`,
		[]any{from, to, int64(id)}, func(rows pgx.Rows) (record, error) {
			var c record
			var change, key, kind, name string
			err := rows.Scan(&c.ID, &c.At, &change, &c.Actor, &c.asset, &key, &kind, &name)
			c.ID, c.Source, c.Area, c.Action, c.State = "inventory:"+c.ID, "inventory", AreaInventory, "inventory."+change, "succeeded"
			word := strings.ReplaceAll(kind, "-", " ")
			if word != "" {
				word = strings.ToUpper(word[:1]) + word[1:]
			}
			c.Summary = fmt.Sprintf(assetWords[change], word+" "+name)
			o := Object{Kind: "asset", ID: c.asset, Name: name}
			if k, id, ok := strings.Cut(key, ":"); ok && (k == "server" || k == "stack" || k == "container") {
				o.Kind, o.ID = k, id
			}
			c.Objects = []Object{o}
			return c, err
		})
}

// fromExecutions reads backups: executions the ledger leaves out, because
// freeze windows do not hold them.
func (m *Module) fromExecutions(ctx context.Context, from, to time.Time, id tenant.ID, limit int) (batch, error) {
	return m.rows(ctx, limit, `SELECT id::text,created_at,kind,label,resource,actor,actor_id::text,state,finished_at FROM jobs
 WHERE created_at>=$1 AND created_at<=$2 AND tenant_id=$3 AND kind IN ('backup.run','backup.maintenance','proxmox.backup','proxmox.backup-job','kubernetes.snapshot','database.backup')
 ORDER BY created_at DESC,sequence DESC LIMIT $4`, []any{from, to, int64(id)}, func(rows pgx.Rows) (record, error) {
		var c record
		var label, resource string
		err := rows.Scan(&c.JobID, &c.At, &c.Action, &label, &resource, &c.Actor, &c.actorID, &c.State, &c.FinishedAt)
		c.ID, c.Source, c.Area, c.State = "execution:"+c.JobID, "execution", AreaBackups, stateOf(c.State)
		c.Summary = sentence(c.Action)
		if label != "" {
			c.Summary += ": " + label
		}
		if o, ok := objectOf(resource); ok {
			c.Objects = []Object{o}
		}
		return c, err
	})
}

func (m *Module) fromUpgrades(ctx context.Context, from, to time.Time, id tenant.ID, limit int) (batch, error) {
	if id != tenant.Platform {
		return batch{}, nil // this install's own upgrades
	}
	return m.rows(ctx, limit, `SELECT id::text,started_at,kind,target,name,from_version,to_version,status,requested_by,finished_at FROM version_upgrades
 WHERE started_at>=$1 AND started_at<=$2 ORDER BY started_at DESC,id DESC LIMIT $3`, []any{from, to}, func(rows pgx.Rows) (record, error) {
		var c record
		var kind, target, name, was, is, status string
		err := rows.Scan(&c.ID, &c.At, &kind, &target, &name, &was, &is, &status, &c.Actor, &c.FinishedAt)
		c.ID, c.Source, c.Area, c.Action, c.State = "upgrade:"+c.ID, "upgrade", AreaUpgrades, "upgrade."+kind, stateOf(status)
		c.Summary = "Core upgraded"
		if kind == "agent" {
			c.Summary = "Agent upgraded"
			if name != "" {
				c.Summary += " on " + name
			}
			if uuidPattern.MatchString(target) {
				c.Objects = []Object{{Kind: "server", ID: strings.ToLower(target)}}
			}
		}
		if is != "" {
			c.Summary += " to " + is
			if was != "" {
				c.Summary += " (from " + was + ")"
			}
		}
		return c, err
	})
}

func (m *Module) fromPlugins(ctx context.Context, from, to time.Time, id tenant.ID, limit int) (batch, error) {
	return m.rows(ctx, limit, `SELECT id::text,at,plugin,type,title,change_area,change_object,change_actor FROM plugin_events
 WHERE at>=$1 AND at<=$2 AND tenant_id=$3 AND change_area<>'' ORDER BY at DESC,id DESC LIMIT $4`, []any{from, to, int64(id)}, func(rows pgx.Rows) (record, error) {
		var c record
		var plugin, typ, title, object string
		err := rows.Scan(&c.ID, &c.At, &plugin, &typ, &title, &c.Area, &object, &c.Actor)
		c.ID, c.Source, c.Action, c.Summary, c.State = "plugin:"+c.ID, "plugin", plugin+"."+typ, title, "succeeded"
		if c.Actor == "" {
			c.Actor = plugin
		} else {
			c.Actor = plugin + ": " + c.Actor
		}
		if !slices.Contains(Areas, c.Area) {
			c.Area = AreaPlugins
		}
		if o, ok := objectOf(object); ok {
			c.Objects = []Object{o}
		}
		return c, err
	})
}

// sameChange is how far apart the ledger's and the audit trail's records
// of one change may be.
const sameChange = 10 * time.Second

// collect merges every source's changes in [from, to], newest first. Older
// than the returned time, a source left some out: changes before it are
// not complete and are not returned (zero when everything is there). Each
// source is one query, bounded by limit.
func (m *Module) collect(ctx context.Context, from, to time.Time, limit int) ([]record, time.Time, error) {
	id := tenant.Of(ctx)
	var out []record
	var cut time.Time
	for _, source := range []func(context.Context, time.Time, time.Time, tenant.ID, int) (batch, error){m.fromLedger, m.fromAudit, m.fromInventory, m.fromExecutions, m.fromUpgrades, m.fromPlugins} {
		b, err := source(ctx, from, to, id, limit)
		if err != nil {
			return nil, cut, err
		}
		if b.more {
			if at := b.list[len(b.list)-1].At; at.After(cut) {
				cut = at
			}
		}
		out = append(out, b.list...)
	}
	// The ledger's record of a change says more than its audit entry.
	ledger := map[string][]record{}
	for _, c := range out {
		if c.Source != "audit" && c.Source != "inventory" {
			for _, o := range c.Objects {
				ledger[o.key()] = append(ledger[o.key()], c)
			}
		}
	}
	out = slices.DeleteFunc(out, func(c record) bool {
		if c.At.Before(cut) {
			return true
		}
		if c.Source != "audit" || len(c.Objects) == 0 {
			return false
		}
		return slices.ContainsFunc(ledger[c.Objects[0].key()], func(l record) bool {
			return l.Area == c.Area && (l.actorID == c.actorID || c.actorID == "" && l.Actor == c.Actor) && l.At.Sub(c.At).Abs() <= sameChange
		})
	})
	slices.SortStableFunc(out, newestFirst)
	return out, cut, nil
}

func newestFirst(a, b record) int {
	if n := b.At.Compare(a.At); n != 0 {
		return n
	}
	return strings.Compare(b.ID, a.ID)
}

// clean finishes changes for reading: object names, and free text without
// anything that looks like a credential.
func (m *Module) clean(ctx context.Context, list []*Change) error {
	ids := map[string][]string{}
	for _, c := range list {
		for _, o := range c.Objects {
			switch o.Kind {
			case "server", "stack":
				ids[o.Kind] = append(ids[o.Kind], o.ID)
			case "container":
				env, _, _ := strings.Cut(o.ID, "/")
				ids["server"] = append(ids["server"], env)
			}
		}
	}
	names := map[string]string{}
	for kind, query := range map[string]string{"server": `SELECT id::text,name FROM environments WHERE id::text=ANY($1)`, "stack": `SELECT id::text,name FROM stacks WHERE id::text=ANY($1)`} {
		if len(ids[kind]) == 0 {
			continue
		}
		slices.Sort(ids[kind])
		rows, err := m.DB.Query(ctx, query, slices.Compact(ids[kind]))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, name string
			if err = rows.Scan(&id, &name); err != nil {
				rows.Close()
				return err
			}
			names[kind+":"+id] = name
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	for _, c := range list {
		if c.Objects == nil {
			c.Objects = []Object{}
		}
		for i := range c.Objects {
			o := &c.Objects[i]
			if o.Name == "" {
				o.Name = names[o.key()]
			}
			if o.Kind == "container" && o.Name == "" {
				_, o.Name, _ = strings.Cut(o.ID, "/")
			}
		}
		c.Summary = search.RedactText(c.Summary)
		if len(c.Summary) > 300 {
			c.Summary = strings.ToValidUTF8(c.Summary[:300], "") + "…"
		}
	}
	return nil
}

// Page is a page of the timeline.
type Page struct {
	Changes []Change `json:"changes"`
	// Hidden counts the changes in this page's time that the person may
	// not read. Only without filters, which could otherwise be used to ask
	// what they are.
	Hidden int `json:"hidden"`
	// Next continues with older changes (before); empty at the end.
	Next string    `json:"next"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

type timelineFilter struct {
	areas               []string
	server, stack, name string
	actor, text         string
	limit               int
	from, to            time.Time
	beforeID            string
}

func (f timelineFilter) plain() bool {
	return len(f.areas) == 0 && f.server == "" && f.stack == "" && f.name == "" && f.actor == "" && f.text == ""
}

func (f timelineFilter) keeps(c Change) bool {
	if len(f.areas) > 0 && !slices.Contains(f.areas, c.Area) {
		return false
	}
	if f.actor != "" && !strings.Contains(strings.ToLower(c.Actor), f.actor) {
		return false
	}
	if f.text != "" && !strings.Contains(strings.ToLower(c.Summary+" "+c.Action), f.text) &&
		!slices.ContainsFunc(c.Objects, func(o Object) bool { return strings.Contains(strings.ToLower(o.Name), f.text) }) {
		return false
	}
	if f.server != "" && !slices.ContainsFunc(c.Objects, func(o Object) bool {
		return o.Kind == "server" && o.ID == f.server || o.Kind == "container" && strings.HasPrefix(o.ID, f.server+"/")
	}) {
		return false
	}
	if f.stack == "" && f.name == "" {
		return true
	}
	return slices.ContainsFunc(c.Objects, func(o Object) bool {
		return f.stack != "" && o.Kind == "stack" && (o.ID == f.stack || strings.EqualFold(o.Name, f.stack)) ||
			f.name != "" && o.Kind == "container" && strings.EqualFold(o.Name, f.name)
	})
}

const (
	// perSource bounds each source's query of one round, and rounds how
	// many rounds one page reads: at most 6 sources × 5 rounds.
	perSource = 400
	rounds    = 5
	// MaxReads is the most source queries one page makes.
	MaxReads = 6 * rounds
)

func timelineFilterOf(r *http.Request, now time.Time) (timelineFilter, error) {
	q := r.URL.Query()
	f := timelineFilter{limit: 100, actor: strings.ToLower(strings.TrimSpace(q.Get("actor"))), text: strings.ToLower(strings.TrimSpace(q.Get("q"))),
		server: strings.ToLower(q.Get("server")), stack: strings.ToLower(q.Get("stack")), name: q.Get("container")}
	if len(f.actor) > 200 || len(f.text) > 200 || len(f.stack) > 200 || len(f.name) > 200 {
		return f, errors.New("Filters hold up to 200 characters")
	}
	if f.server != "" && !uuidPattern.MatchString(f.server) {
		return f, errors.New("server is a Server ID")
	}
	for _, a := range strings.Split(q.Get("areas"), ",") {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if !slices.Contains(Areas, a) {
			return f, errors.New("areas are " + strings.Join(Areas, ", "))
		}
		f.areas = append(f.areas, a)
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			return f, errors.New("limit is from 1 to 500")
		}
		f.limit = n
	}
	at := func(name string, def time.Time) (time.Time, error) {
		v := q.Get(name)
		if v == "" {
			return def, nil
		}
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return t, nil
		}
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return t, errors.New(name + " is a date or an RFC 3339 time")
		}
		return t, nil
	}
	var err error
	if f.to, err = at("to", now); err != nil {
		return f, err
	}
	if f.from, err = at("from", f.to.Add(-24*time.Hour)); err != nil {
		return f, err
	}
	if !f.to.After(f.from) || f.to.Sub(f.from) > maxRange {
		return f, errors.New("Choose a range of up to 92 days that ends after it starts")
	}
	if v := q.Get("before"); v != "" {
		when, id, _ := strings.Cut(v, "|")
		t, err := time.Parse(time.RFC3339Nano, when)
		if err != nil || len(id) > 100 {
			return f, errors.New("before is the next of the page before")
		}
		if t.Before(f.to) {
			f.to = t
		}
		f.beforeID = id
	}
	return f, nil
}

// page reads one page of the timeline as rd sees it.
func (m *Module) page(ctx context.Context, rd *reader, f timelineFilter) (Page, error) {
	p := Page{Changes: []Change{}, From: f.from, To: f.to}
	to, beforeID := f.to, f.beforeID
	for range rounds {
		list, cut, err := m.collect(ctx, f.from, to, perSource)
		if err != nil {
			return p, err
		}
		if beforeID != "" {
			list = slices.DeleteFunc(list, func(c record) bool { return c.At.Equal(to) && c.ID >= beforeID })
		}
		refs := make([]*Change, len(list))
		for i := range list {
			refs[i] = &list[i].Change
		}
		if err = m.clean(ctx, refs); err != nil {
			return p, err
		}
		for _, c := range list {
			if len(p.Changes) == f.limit {
				last := p.Changes[f.limit-1]
				p.Next = last.At.Format(time.RFC3339Nano) + "|" + last.ID
				return p, nil
			}
			if !rd.reads(c) {
				if f.plain() {
					p.Hidden++
				}
				continue
			}
			if f.keeps(c.Change) {
				p.Changes = append(p.Changes, c.Change)
			}
		}
		p.Next = ""
		if cut.IsZero() {
			return p, nil
		}
		// Go on before the last complete moment. A moment that holds more
		// than one round reads is passed, so a page always moves on.
		if to, beforeID = cut.Add(-time.Microsecond), ""; to.Before(f.from) {
			return p, nil
		}
		p.Next = to.Format(time.RFC3339Nano) + "|"
	}
	return p, nil
}

func (m *Module) timeline(w http.ResponseWriter, r *http.Request) {
	f, err := timelineFilterOf(r, m.now())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	rd := m.readerOf(r)
	if f.server != "" && !rd.object(Object{Kind: "server", ID: f.server}) {
		platform.Error(w, 404, "Server not found")
		return
	}
	p, err := m.page(r.Context(), rd, f)
	if err != nil {
		platform.Error(w, 500, "Could not load changes")
		return
	}
	platform.JSON(w, 200, p)
}

// TimelineSettings are how the timeline relates changes to problems.
type TimelineSettings struct {
	// LookbackMinutes is how far before a problem What Changed looks.
	LookbackMinutes int `json:"lookbackMinutes"`
	// Depth is how many steps on the service map still count as near.
	Depth int `json:"depth"`
	// Notify adds the top changes to alert notifications and pages.
	Notify bool `json:"notify"`
	// NotifyCount is how many, 1 to 5.
	NotifyCount int `json:"notifyCount"`
}

func (m *Module) timelineSettings(ctx context.Context) TimelineSettings {
	s := TimelineSettings{LookbackMinutes: 120, Depth: 2, NotifyCount: 3}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='changeTimeline'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func (m *Module) getTimelineSettings(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, m.timelineSettings(r.Context()))
}

func (m *Module) saveTimelineSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TimelineSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	switch {
	case in.LookbackMinutes < 5 || in.LookbackMinutes > 1440:
		platform.Error(w, 400, "Look back from 5 minutes to 24 hours")
		return
	case in.Depth < 1 || in.Depth > 4:
		platform.Error(w, 400, "Count from 1 to 4 steps on the service map as near")
		return
	case in.NotifyCount < 1 || in.NotifyCount > 5:
		platform.Error(w, 400, "Add from 1 to 5 changes to notifications")
		return
	}
	ctx := r.Context()
	raw, _ := json.Marshal(in)
	before := m.timelineSettings(ctx)
	tx, err := m.DB.Begin(ctx)
	if err == nil {
		defer tx.Rollback(ctx)
		_, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('changeTimeline',$1) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, raw)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "change.timeline.settings", "settings:changeTimeline", "success", before, in)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "The settings could not be saved")
		return
	}
	platform.JSON(w, 200, in)
}
