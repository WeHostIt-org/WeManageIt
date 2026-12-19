package firewall

// Network Paths (docs/NETWORK-PATHS.md): for every Server's listening
// sockets, how they are reached, compared across three layers.
//
//   - Declared: an intent (public, private, mesh, internal) set on a
//     service (Server, protocol and port), a Server or a Server tag.
//   - Configured: the proxy routes plugins report (Ingress), Traefik
//     routers in container labels, the ports people expect, and Docker's
//     published ports.
//   - Observed: the agents' listening sockets and interface addresses,
//     where each agent connects from, and what the external scan found.
//
// Each socket gets a class: proxy-public (a proxy route without
// authentication), proxy-auth (with authentication), mesh (bound to an
// address in the mesh ranges), direct (a public address of the Server's
// own), tunnel (loopback, where only a local tunnel agent or proxy reaches
// it) or internal. Findings come from the difference; each is a
// network_path alert until it clears or someone accepts it with a reason.
// Proxmox guests add their egress (GuestEgress). Nothing is hard-coded:
// the mesh and extra private ranges are settings, and a missing source is
// named as such. Nothing here changes a Server.

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

const schemaPaths = `
CREATE TABLE fw_path_intents(
 id uuid PRIMARY KEY, scope text NOT NULL CHECK(scope IN ('service','server','tag')), target text NOT NULL,
 intent text NOT NULL CHECK(intent IN ('public','private','mesh','internal')), note text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), UNIQUE(scope,target));
CREATE TABLE fw_path_settings(id bigserial PRIMARY KEY, settings jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE fw_path_findings(
 id uuid PRIMARY KEY, key text NOT NULL UNIQUE, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 kind text NOT NULL, title text NOT NULL, detail text NOT NULL DEFAULT '',
 status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','accepted','resolved')), reason text NOT NULL DEFAULT '',
 accepted_by text NOT NULL DEFAULT '', accepted_at timestamptz, first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL);
INSERT INTO module_migrations VALUES('firewall',11);`

// schemaPathsReview (PX6 review): findings can be stale (their Server or
// source gave no complete data) and acceptances expire and remember what
// was accepted; both unique keys include the tenant.
const schemaPathsReview = `
ALTER TABLE fw_path_findings ADD COLUMN stale boolean NOT NULL DEFAULT false;
ALTER TABLE fw_path_findings ADD COLUMN accept_until timestamptz;
ALTER TABLE fw_path_findings ADD COLUMN accepted_detail text NOT NULL DEFAULT '';
ALTER TABLE fw_path_findings ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE fw_path_intents ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE fw_path_findings DROP CONSTRAINT IF EXISTS fw_path_findings_key_key;
ALTER TABLE fw_path_intents DROP CONSTRAINT IF EXISTS fw_path_intents_scope_target_key;
CREATE UNIQUE INDEX fw_path_findings_tenant_key ON fw_path_findings(tenant_id,key);
CREATE UNIQUE INDEX fw_path_intents_tenant_target ON fw_path_intents(tenant_id,scope,target);
INSERT INTO module_migrations VALUES('firewall',12);`

// Path classes.
const (
	ClassProxyPublic = "proxy-public"
	ClassProxyAuth   = "proxy-auth"
	ClassMesh        = "mesh"
	ClassDirect      = "direct"
	ClassTunnel      = "tunnel"
	ClassInternal    = "internal"
)

// PathSettings: MeshRanges are the mesh VPN's address ranges (a socket
// bound there, or an agent connecting from there, is "mesh");
// PrivateRanges are more ranges that never count as public.
type PathSettings struct {
	MeshRanges    []string `json:"meshRanges"`
	PrivateRanges []string `json:"privateRanges"`
	// Alerts is off until an administrator turns it on, so enabling or
	// upgrading never floods the alert list with one alert per guest.
	Alerts bool `json:"alerts"`
	// AcceptDays is how long an acceptance lasts (1 to 730 days).
	AcceptDays int `json:"acceptDays"`
	// ApprovedMeshRanges are, per mesh plugin connection, the set of ranges
	// an administrator approved; a plugin's ranges count as mesh only while
	// it reports exactly that set (review PX7 2).
	ApprovedMeshRanges map[string][]string `json:"approvedMeshRanges"`
	Version            int                 `json:"version"`
}

const (
	defaultAcceptDays = 90
	maxIntents        = 2000
	// recheckCoolDown is the pause between two Check Now requests.
	recheckCoolDown = time.Minute
)

// Intent is a declared intent.
type Intent struct {
	ID        string    `json:"id"`
	Scope     string    `json:"scope"`
	Target    string    `json:"target"`
	Intent    string    `json:"intent"`
	Note      string    `json:"note"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// PathRow is one socket's path.
type PathRow struct {
	EnvironmentID string     `json:"environmentId"`
	Server        string     `json:"server"`
	Proto         string     `json:"proto"`
	Port          int        `json:"port"`
	Address       string     `json:"address"`
	Process       string     `json:"process,omitempty"`
	Container     string     `json:"container,omitempty"`
	Class         string     `json:"class"`
	Auth          string     `json:"auth"`
	Firewall      string     `json:"firewall"`
	Declared      string     `json:"declared"`
	DeclaredBy    string     `json:"declaredBy"`
	Configured    []string   `json:"configured"`
	Observed      []string   `json:"observed"`
	Findings      []string   `json:"findings"`
	LastSeen      *time.Time `json:"lastSeen"`
	// LastTraffic is the latest inbound traffic the traffic sampler saw
	// on the port; nil when none was seen or traffic is not collected.
	LastTraffic *time.Time `json:"lastTraffic"`
}

// EgressRow is how a Server or a Proxmox guest reaches out.
type EgressRow struct {
	Kind          string `json:"kind"`
	EnvironmentID string `json:"environmentId,omitempty"`
	Name          string `json:"name"`
	Path          string `json:"path"`
	Detail        string `json:"detail"`
	// Findings are a guest's findings (egress_mismatch); key identifies it.
	Findings []string `json:"findings,omitempty"`
	key      string
}

// GuestEgress is a Proxmox guest's way out: "uplink" (a bridge with a
// physical port), "internal" (only bridges without one) or "unknown".
type GuestEgress struct {
	Cluster, Name, Node, EnvironmentID string
	VMID                               int
	Bridges                            []string
	Egress                             string
	Firewall                           bool
	// Expected is the outbound path the guest's profile asks for (uplink
	// or internal), and Profile that profile; empty without one.
	Expected, Profile string
}

// PathSource says what a source can show.
type PathSource struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Note      string `json:"note"`
}

// PathFinding is a finding as stored.
type PathFinding struct {
	ID            string     `json:"id"`
	EnvironmentID string     `json:"environmentId"`
	Kind          string     `json:"kind"`
	Title         string     `json:"title"`
	Detail        string     `json:"detail"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason"`
	AcceptedBy    string     `json:"acceptedBy"`
	AcceptedAt    *time.Time `json:"acceptedAt"`
	// AcceptUntil is when an acceptance runs out and the finding reopens.
	AcceptUntil *time.Time `json:"acceptUntil"`
	// Stale: the Server or source gave no complete data in the last round,
	// so the finding is kept as it was.
	Stale     bool      `json:"stale"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
}

// PathsView is the Network Paths page.
type PathsView struct {
	Paths     []PathRow     `json:"paths"`
	Egress    []EgressRow   `json:"egress"`
	Mesh      []MeshRow     `json:"mesh"`
	Findings  []PathFinding `json:"findings"`
	Intents   []Intent      `json:"intents"`
	Sources   []PathSource  `json:"sources"`
	Settings  PathSettings  `json:"settings"`
	MayReview bool          `json:"mayReview"`
	// PluginRanges are the mesh ranges plugins reported, with whether
	// they are approved and what was refused (administrators only).
	PluginRanges []PluginRanges `json:"pluginRanges"`
	// LayersAt is when the plugins and traffic were last read; nil before
	// the first evaluation.
	LayersAt *time.Time `json:"layersAt"`
}

var intents = map[string]bool{"public": true, "private": true, "mesh": true, "internal": true}

func (m *Module) registerPaths(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/firewall/paths", m.pathsView)
	mux.HandleFunc("GET /api/firewall/paths/settings", m.getPathSettings)
	mux.HandleFunc("PUT /api/firewall/paths/settings", m.putPathSettings)
	mux.HandleFunc("POST /api/firewall/paths/intents", m.saveIntent)
	mux.HandleFunc("DELETE /api/firewall/paths/intents/{id}", m.deleteIntent)
	mux.HandleFunc("POST /api/firewall/paths/findings/{id}", m.reviewPathFinding)
}

func (m *Module) pathSettings(ctx context.Context) PathSettings {
	s := PathSettings{MeshRanges: []string{}, PrivateRanges: []string{}, AcceptDays: defaultAcceptDays}
	var raw []byte
	var v int
	if m.DB.QueryRow(ctx, `SELECT settings,version FROM fw_path_settings ORDER BY id LIMIT 1`).Scan(&raw, &v) == nil {
		_ = json.Unmarshal(raw, &s)
		s.Version = v
	}
	if s.MeshRanges == nil {
		s.MeshRanges = []string{}
	}
	if s.PrivateRanges == nil {
		s.PrivateRanges = []string{}
	}
	if s.AcceptDays < 1 {
		s.AcceptDays = defaultAcceptDays
	}
	if s.ApprovedMeshRanges == nil {
		s.ApprovedMeshRanges = map[string][]string{}
	}
	return s
}

// cleanApproved checks the approved plugin mesh ranges: each must be one
// a plugin may report as mesh (meshRangeRefusal), at most meshRangeLimit
// per source and 50 sources.
func cleanApproved(in *PathSettings) string {
	if in.ApprovedMeshRanges == nil {
		in.ApprovedMeshRanges = map[string][]string{}
	}
	if len(in.ApprovedMeshRanges) > 50 {
		return "Approve the ranges of at most 50 mesh sources"
	}
	for source, list := range in.ApprovedMeshRanges {
		if source == "" || len(source) > 120 || len(list) > meshRangeLimit {
			return fmt.Sprintf("Approve at most %d ranges per mesh source", meshRangeLimit)
		}
		clean := []string{}
		for _, r := range list {
			p, err := netip.ParsePrefix(strings.TrimSpace(r))
			if err != nil {
				return r + " is not a range"
			}
			if why := meshRangeRefusal(p); why != "" {
				return p.Masked().String() + ": " + why
			}
			if s := p.Masked().String(); !slices.Contains(clean, s) {
				clean = append(clean, s)
			}
		}
		sort.Strings(clean)
		if len(clean) == 0 {
			delete(in.ApprovedMeshRanges, source)
			continue
		}
		in.ApprovedMeshRanges[source] = clean
	}
	return ""
}

func parseRanges(list []string) ([]netip.Prefix, error) {
	out := []netip.Prefix{}
	for _, r := range list {
		p, err := netip.ParsePrefix(strings.TrimSpace(r))
		if err != nil {
			return nil, errors.New(r + " is not a range such as 10.0.0.0/24")
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func (m *Module) getPathSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.pathSettings(r.Context()))
}

func (m *Module) putPathSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PathSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.MeshRanges == nil {
		in.MeshRanges = []string{}
	}
	if in.PrivateRanges == nil {
		in.PrivateRanges = []string{}
	}
	if len(in.MeshRanges)+len(in.PrivateRanges) > 100 {
		platform.Error(w, 400, "At most 100 ranges")
		return
	}
	if in.AcceptDays == 0 {
		in.AcceptDays = defaultAcceptDays
	}
	if in.AcceptDays < 1 || in.AcceptDays > 730 {
		platform.Error(w, 400, "Acceptances last 1 to 730 days")
		return
	}
	for _, l := range [][]string{in.MeshRanges, in.PrivateRanges} {
		if _, err := parseRanges(l); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	// Leaving approvedMeshRanges out keeps the approvals as they are.
	keepApproved := in.ApprovedMeshRanges == nil
	if msg := cleanApproved(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	ctx := r.Context()
	old := m.pathSettings(ctx)
	if in.Version != old.Version {
		platform.Error(w, 409, "Someone else changed these settings; reload them")
		return
	}
	if keepApproved {
		in.ApprovedMeshRanges = old.ApprovedMeshRanges
	}
	in.Version = 0
	raw, _ := json.Marshal(in)
	var err error
	if old.Version == 0 {
		_, err = m.DB.Exec(ctx, `INSERT INTO fw_path_settings(settings) VALUES($1)`, raw)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(ctx, `UPDATE fw_path_settings SET settings=$1,version=version+1,updated_at=now() WHERE id=(SELECT min(id) FROM fw_path_settings) AND version=$2`, raw, old.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone else changed these settings; reload them")
			return
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "firewall.paths.settings", "paths", "success", old, in)
	m.kickPaths()
	platform.JSON(w, 200, m.pathSettings(ctx))
}

func (m *Module) readIntents(ctx context.Context) ([]Intent, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,scope,target,intent,note,updated_by,updated_at FROM fw_path_intents ORDER BY scope,target`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Intent{}
	for rows.Next() {
		var i Intent
		if err := rows.Scan(&i.ID, &i.Scope, &i.Target, &i.Intent, &i.Note, &i.UpdatedBy, &i.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// tagIntent is the intent a Server's tags give it (the first tag by name
// that has one), or "".
func (m *Module) tagIntent(ctx context.Context, env string) string {
	var tags []string
	if m.DB.QueryRow(ctx, `SELECT COALESCE(tags,'{}') FROM environments WHERE id::text=$1`, env).Scan(&tags) != nil {
		return ""
	}
	all, err := m.readIntents(ctx)
	if err != nil {
		return ""
	}
	in := pathInput{intents: map[string]Intent{}, tags: map[string][]string{env: tags}}
	for _, i := range all {
		in.intents[i.Scope+":"+i.Target] = i
	}
	if i, by := in.declaredByTag(env); by != "" {
		return i
	}
	return ""
}

// serviceTarget is a service intent's target: "<server>/<proto>/<port>".
func serviceTarget(env, proto string, port int) string {
	return env + "/" + proto + "/" + strconv.Itoa(port)
}

func (m *Module) saveIntent(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayReview(ctx, u) {
		platform.Error(w, 403, "Declaring intents needs the Exposure Review right")
		return
	}
	var in Intent
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	in.Target = strings.ToLower(strings.TrimSpace(in.Target))
	if !intents[in.Intent] || len(in.Note) > 200 {
		platform.Error(w, 400, "Choose public, private, mesh or internal, with a note of at most 200 characters")
		return
	}
	switch in.Scope {
	case "service":
		parts := strings.Split(in.Target, "/")
		port, err := strconv.Atoi(parts[len(parts)-1])
		if len(parts) != 3 || !uuidLike(parts[0]) || parts[1] != "tcp" && parts[1] != "udp" || err != nil || port < 1 || port > 65535 {
			platform.Error(w, 400, "A service is a Server, tcp or udp, and a port")
			return
		}
		fallthrough
	case "server":
		env, _, _ := strings.Cut(in.Target, "/")
		if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
			platform.Error(w, 404, "Server not found")
			return
		}
		if !m.canWrite(ctx, u, env) {
			platform.Error(w, 403, "Declaring an intent needs write access to the Server")
			return
		}
	case "tag":
		if u.Role != "admin" || in.Target == "" || len(in.Target) > 100 || strings.ContainsAny(in.Target, "\r\n") {
			platform.Error(w, 400, "Tag intents are for administrators, with a tag name")
			return
		}
	default:
		platform.Error(w, 400, "Declare for a service, a Server or a tag")
		return
	}
	var before Intent
	exists := m.DB.QueryRow(ctx, `SELECT intent,note FROM fw_path_intents WHERE scope=$1 AND target=$2`, in.Scope, in.Target).Scan(&before.Intent, &before.Note) == nil
	if !exists {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_path_intents`).Scan(&n); err != nil || n >= maxIntents {
			platform.Error(w, 400, fmt.Sprintf("At most %d intents; remove some first", maxIntents))
			return
		}
	}
	// Turning a Server or service public against an administrator's tag
	// intent needs a reason, as accepting a finding does.
	if in.Scope != "tag" && in.Intent == "public" && len(in.Note) < 5 {
		env, _, _ := strings.Cut(in.Target, "/")
		if tag := m.tagIntent(ctx, env); tag != "" && tag != "public" {
			platform.Error(w, 400, "A tag intent from an administrator says "+tag+"; give a note of 5 to 200 characters to declare it public")
			return
		}
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO fw_path_intents(id,scope,target,intent,note,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,now())
 ON CONFLICT(tenant_id,scope,target) DO UPDATE SET intent=EXCLUDED.intent,note=EXCLUDED.note,updated_by=EXCLUDED.updated_by,updated_at=now()`,
		uuid.NewString(), in.Scope, in.Target, in.Intent, in.Note, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the intent")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "firewall.paths.intent", in.Scope+":"+in.Target, "success", before, in)
	m.kickPaths()
	list, _ := m.readIntents(ctx)
	platform.JSON(w, 200, list)
}

// MayDeclare says whether a person may declare intents for another
// module's step (Proxmox's Expose): the Exposure Review right, held by the
// person themselves rather than through a raised request, and write
// access to the Server when it is known.
func (m *Module) MayDeclare(ctx context.Context, u platform.User, env string) bool {
	if m.HasRight == nil || !m.HasRight(ctx, u.ID, ExposureRight) {
		return false
	}
	return env == "" || m.CanWrite == nil || m.CanWrite(ctx, u.ID, env)
}

// DeclareIntent records an intent another module's step chose, for a
// service (env/proto/port) or a whole Server (port 0). The caller checked
// MayDeclare when the person asked. keep leaves an intent someone already
// declared as it is (an internal default never overwrites a choice, nor
// does a step applied after the person asked). It reports whether the
// intent now says exactly what was declared, by whom and with what note:
// false when keep left someone else's in place. Audited as
// firewall.paths.intent, by the person who asked.
func (m *Module) DeclareIntent(ctx context.Context, by, byID, env, proto string, port int, intent, note string, keep bool) (bool, error) {
	if !intents[intent] || !uuidLike(env) {
		return false, errors.New("Invalid intent")
	}
	scope, target := "server", strings.ToLower(env)
	if port > 0 {
		if proto != "tcp" && proto != "udp" || port > 65535 {
			return false, errors.New("Invalid service")
		}
		scope, target = "service", serviceTarget(strings.ToLower(env), proto, port)
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_path_intents`).Scan(&n); err != nil {
		return false, err
	}
	note = clip(strings.TrimSpace(note), 200)
	var before Intent
	var beforeBy string
	exists := m.DB.QueryRow(ctx, `SELECT intent,note,updated_by FROM fw_path_intents WHERE scope=$1 AND target=$2`, scope, target).Scan(&before.Intent, &before.Note, &beforeBy) == nil
	if exists && keep {
		return before.Intent == intent && before.Note == note && beforeBy == by, nil
	}
	if !exists && n >= maxIntents {
		return false, fmt.Errorf("at most %d intents", maxIntents)
	}
	conflict := `DO UPDATE SET intent=EXCLUDED.intent,note=EXCLUDED.note,updated_by=EXCLUDED.updated_by,updated_at=now()`
	if keep {
		// One declared since the check above stays too.
		conflict = `DO NOTHING`
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO fw_path_intents(id,scope,target,intent,note,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,now())
 ON CONFLICT(tenant_id,scope,target) `+conflict, uuid.NewString(), scope, target, intent, note, by)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	after := Intent{Scope: scope, Target: target, Intent: intent, Note: note}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by, ActorID: byID, Action: "firewall.paths.intent", Resource: scope + ":" + target, Outcome: "success",
		Details: map[string]any{"before": before, "after": after}})
	m.kickPaths()
	return true, nil
}

// WithdrawIntent removes an intent another module's step declared, for a
// service (env/proto/port) or a whole Server (port 0), when it still says
// what that step declared: an intent someone changed since is theirs and
// stays: only a row whose intent, note and updated_by are still exactly
// what declaredBy declared with note goes. It reports whether one was
// removed. The caller checked the person's rights, and that nothing else
// it knows of still declares the same. Audited as
// firewall.paths.intent.remove, by the person.
func (m *Module) WithdrawIntent(ctx context.Context, by, byID, env, proto string, port int, intent, note, declaredBy string) (bool, error) {
	if !intents[intent] || !uuidLike(env) {
		return false, errors.New("Invalid intent")
	}
	scope, target := "server", strings.ToLower(env)
	if port > 0 {
		if proto != "tcp" && proto != "udp" || port > 65535 {
			return false, errors.New("Invalid service")
		}
		scope, target = "service", serviceTarget(strings.ToLower(env), proto, port)
	}
	var before Intent
	err := m.DB.QueryRow(ctx, `DELETE FROM fw_path_intents WHERE scope=$1 AND target=$2 AND intent=$3 AND note=$4 AND updated_by=$5 RETURNING scope,target,intent,note`,
		scope, target, intent, clip(strings.TrimSpace(note), 200), declaredBy).
		Scan(&before.Scope, &before.Target, &before.Intent, &before.Note)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by, ActorID: byID, Action: "firewall.paths.intent.remove", Resource: scope + ":" + target, Outcome: "success",
		Details: map[string]any{"before": before, "after": nil}})
	m.kickPaths()
	return true, nil
}

func (m *Module) deleteIntent(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayReview(ctx, u) {
		platform.Error(w, 403, "Declaring intents needs the Exposure Review right")
		return
	}
	var i Intent
	if err := m.DB.QueryRow(ctx, `SELECT scope,target,intent FROM fw_path_intents WHERE id::text=$1`, r.PathValue("id")).Scan(&i.Scope, &i.Target, &i.Intent); err != nil {
		platform.Error(w, 404, "Intent not found")
		return
	}
	env, _, _ := strings.Cut(i.Target, "/")
	if i.Scope == "tag" && u.Role != "admin" || i.Scope != "tag" && (!m.visibleTo(ctx, u)(env) || !m.canWrite(ctx, u, env)) {
		platform.Error(w, 403, "Removing this intent needs write access to the Server")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_path_intents WHERE id::text=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not remove the intent")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "firewall.paths.intent.remove", i.Scope+":"+i.Target, "success", i, nil)
	m.kickPaths()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// pathInput is what classification needs, apart from the facts.
type pathInput struct {
	mesh, private []netip.Prefix
	intents       map[string]Intent // scope:target
	tags          map[string][]string
	// pve is each Server's Proxmox firewall, as its guest's cards have it.
	pve map[string]string
	now time.Time
}

func inRanges(a netip.Addr, list []netip.Prefix) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// declared finds a socket's intent: the service's, else the Server's, else
// the first of its tags (by name) that has one.
func (in pathInput) declared(env, proto string, port int) (string, string) {
	if i, ok := in.intents["service:"+serviceTarget(env, proto, port)]; ok {
		return i.Intent, "service"
	}
	if i, ok := in.intents["server:"+env]; ok {
		return i.Intent, "server"
	}
	if i, by := in.declaredByTag(env); by != "" {
		return i, by
	}
	return "undeclared", ""
}

// declaredByTag is the intent of the first of a Server's tags (by name,
// case ignored) that has one.
func (in pathInput) declaredByTag(env string) (string, string) {
	tags := []string{}
	for _, t := range in.tags[env] {
		tags = append(tags, strings.ToLower(t))
	}
	sort.Strings(tags)
	for _, t := range tags {
		if i, ok := in.intents["tag:"+t]; ok {
			return i.Intent, "tag:" + t
		}
	}
	return "", ""
}

// classify gives each socket of a Server its path, and the findings.
//
// A proxy route belongs to a container, not to a port (no source says which
// port it reaches), so it only lifts a socket the outside cannot reach
// directly: one on a private, mesh or container address. A port the
// container also publishes on the host, or binds on a public address, is a
// direct path whatever routes the container has, and keeps its findings.
// Docker's published ports make rows of their own when no listening socket
// was reported for them, so a bypass shows without one.
func classify(f *facts, in pathInput) []PathRow {
	out := []PathRow{}
	publicOwned := []string{}
	for _, a := range f.owned {
		if ad, err := netip.ParseAddr(a.Address); err == nil && !inRanges(ad, in.private) && !inRanges(ad, in.mesh) {
			publicOwned = append(publicOwned, a.Address)
		}
	}
	published := map[string]agentprotocol.PublishedPort{}
	for _, p := range f.published {
		published[strings.ToLower(firstNonEmptyStr(p.Proto, "tcp"))+"/"+strconv.Itoa(p.HostPort)] = p
	}
	sockets := []agentprotocol.ListeningSocket{}
	if f.listenOK {
		sockets = append(sockets, f.sockets...)
	}
	covered := map[string]bool{}
	for _, s := range sockets {
		covered[strings.ToLower(firstNonEmptyStr(s.Proto, "tcp"))+"/"+strconv.Itoa(s.Port)] = true
	}
	synthetic := map[int]bool{}
	for _, p := range f.published {
		proto := strings.ToLower(firstNonEmptyStr(p.Proto, "tcp"))
		if p.HostPort < 1 || covered[proto+"/"+strconv.Itoa(p.HostPort)] {
			continue
		}
		covered[proto+"/"+strconv.Itoa(p.HostPort)] = true
		synthetic[len(sockets)] = true
		sockets = append(sockets, agentprotocol.ListeningSocket{Proto: proto, Address: firstNonEmptyStr(p.HostIP, "0.0.0.0"), Port: p.HostPort, Container: p.Container})
	}
	seen := map[string]bool{}
	for i, s := range sockets {
		proto := strings.ToLower(firstNonEmptyStr(s.Proto, "tcp"))
		key := proto + "/" + s.Address + "/" + strconv.Itoa(s.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		observed := "Listening on " + s.Address + ":" + strconv.Itoa(s.Port)
		if synthetic[i] {
			observed = "Docker publishes " + s.Address + ":" + strconv.Itoa(s.Port) + "; no listening socket was reported for it"
		}
		row := PathRow{EnvironmentID: f.env, Server: f.name, Proto: proto, Port: s.Port, Address: s.Address, Process: s.Process, Container: s.Container,
			Configured: []string{}, Observed: []string{observed}, Findings: []string{}, LastSeen: f.checkedAt, Auth: "none"}
		addr, err := netip.ParseAddr(s.Address)
		if err == nil {
			addr = addr.Unmap()
		}
		route, routed := f.ingress[s.Container]
		row.Configured = append(row.Configured, f.declaredPort(proto, s.Port)...)
		pub, isPublished := published[proto+"/"+strconv.Itoa(s.Port)]
		if isPublished {
			row.Configured = append(row.Configured, "Docker publishes it from "+pub.Container)
		}
		if routed {
			c := "Proxy route (" + route.Level + ") for the container: " + route.Detail
			if route.Target != "" {
				c += ", target " + clip(route.Target, 100)
			}
			if route.Tunnel {
				c += ", through a tunnel"
			}
			row.Configured = append(row.Configured, c)
		}
		for _, r := range f.routers {
			if r.Container != "" && r.Container == s.Container {
				row.Configured = append(row.Configured, "Traefik router "+r.Name+" for "+strings.Join(r.Hosts, ", "))
			}
		}
		public := err == nil && !addr.IsUnspecified() && (slices.Contains(publicOwned, addr.String()) || exposedBind(addr.String()) && !inRanges(addr, in.private) && !inRanges(addr, in.mesh))
		routedHere := false
		switch {
		case err != nil || addr.IsLoopback():
			row.Class = ClassTunnel
		case f.proxy && proto == "tcp" && (s.Port == 80 || s.Port == 443) && (addr.IsUnspecified() || len(publicOwned) > 0):
			row.Class = ClassProxyPublic
			row.Observed = append(row.Observed, "The proxy's front door")
		case addr.IsUnspecified() && len(publicOwned) > 0 || public:
			row.Class = ClassDirect
			if routed {
				row.Observed = append(row.Observed, "Reachable directly, not only through the container's proxy route")
			}
		case routed && route.Level == "unauthenticated":
			row.Class, routedHere = ClassProxyPublic, true
		case routed:
			row.Class, row.Auth, routedHere = ClassProxyAuth, route.Level, true
		case inRanges(addr, in.mesh):
			row.Class = ClassMesh
		default:
			row.Class = ClassInternal
		}
		row.Firewall = "Not scanned"
		for _, a := range publicOwned {
			if sc, ok := f.scan[a+"/"+strconv.Itoa(s.Port)]; ok {
				row.Firewall = "Scan from " + sc.Vantage + ": " + sc.State
				row.Observed = append(row.Observed, fmt.Sprintf("Scan found %s:%d %s", a, s.Port, sc.State))
			}
		}
		scanned := row.Firewall
		row.Firewall = firewallCell(scanned, f, in.pve[f.env], in.now)
		if row.Class == ClassDirect || row.Class == ClassProxyPublic {
			row.Configured = append(row.Configured, dnsConfigured(f)...)
		}
		row.Declared, row.DeclaredBy = in.declared(f.env, proto, s.Port)
		reachable := row.Class == ClassProxyPublic || row.Class == ClassDirect
		switch row.Declared {
		case "private":
			if row.Class == ClassProxyPublic || row.Class == ClassDirect {
				row.Findings = append(row.Findings, "private_exposed")
			}
		case "public":
			if row.Class == ClassDirect {
				row.Findings = append(row.Findings, "public_not_proxied")
			}
		case "mesh":
			if row.Class != ClassMesh && row.Class != ClassTunnel {
				row.Findings = append(row.Findings, "class_mismatch")
			}
		case "internal":
			if reachable || row.Class == ClassMesh || row.Class == ClassProxyAuth {
				row.Findings = append(row.Findings, "class_mismatch")
			}
		}
		if routed && proxyTargetPublic(route, in, publicOwned) {
			row.Findings = append(row.Findings, "proxy_target_public")
		}
		if row.Class == ClassDirect && row.Declared != "public" && !routedHere && strings.HasSuffix(scanned, ": open") {
			row.Findings = append(row.Findings, "public_no_route")
		}
		if isPublished && row.Class != ClassProxyPublic && publishedExposed(pub, publicOwned, in) {
			row.Findings = append(row.Findings, "docker_bypass")
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// publishedExposed reports a Docker published port the outside reaches:
// on every address while the Server has a public address of its own, or
// on one public address (the Server's own or any other).
func publishedExposed(p agentprotocol.PublishedPort, publicOwned []string, in pathInput) bool {
	if p.HostIP == "" {
		return len(publicOwned) > 0
	}
	a, err := netip.ParseAddr(p.HostIP)
	if err != nil {
		return false
	}
	a = a.Unmap()
	if a.IsUnspecified() {
		return len(publicOwned) > 0
	}
	return slices.Contains(publicOwned, a.String()) || exposedBind(a.String()) && !inRanges(a, in.private) && !inRanges(a, in.mesh)
}
func firstNonEmptyStr(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

var findingTitles = map[string]string{
	"private_exposed":     "Declared private but reachable without authentication",
	"public_not_proxied":  "Declared public but not behind the proxy",
	"public_no_route":     "Open on a public address with no proxy route",
	"docker_bypass":       "A Docker published port that bypasses the host firewall",
	"class_mismatch":      "Declared and observed paths differ",
	"no_outbound":         "A guest with no outbound path",
	"proxy_target_public": "A proxy target on a public address although a tunnel exists",
	"mesh_no_rules":       "A mesh peer, route or group with no access rules",
	"mesh_route_unused":   "A mesh route nobody used for 30 days",
	"egress_mismatch":     "A guest outbound path differs from its profile",
	"mesh_range_refused":  "A mesh range a plugin reported was refused",
}

// pathsBuild is the view computed for some facts. guestsOK and meshOK say
// the Proxmox guests and the mesh sources were read completely, so their
// findings may resolve.
type pathsBuild struct {
	paths            []PathRow
	egress           []EgressRow
	mesh             []MeshRow
	reported         []PluginRanges
	sources          []PathSource
	s                PathSettings
	guestsOK, meshOK bool
}

// buildPaths computes the view for the facts given, with the plugin and
// traffic layers l (read by the evaluation; stored for page views).
func (m *Module) buildPaths(ctx context.Context, list []*facts, l pathLayers, haveLayers bool) (b pathsBuild, err error) {
	b.s = m.pathSettings(ctx)
	in := pathInput{intents: map[string]Intent{}, tags: map[string][]string{}, pve: map[string]string{}, now: m.now()}
	if in.mesh, err = parseRanges(b.s.MeshRanges); err != nil {
		return b, err
	}
	if in.private, err = parseRanges(b.s.PrivateRanges); err != nil {
		return b, err
	}
	all, err := m.readIntents(ctx)
	if err != nil {
		return b, err
	}
	for _, i := range all {
		in.intents[i.Scope+":"+i.Target] = i
	}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(tags,'{}') FROM environments`); err == nil {
		for rows.Next() {
			var id string
			var tags []string
			if rows.Scan(&id, &tags) == nil {
				in.tags[strings.ToLower(id)] = tags
			}
		}
		rows.Close()
	}
	// Mesh plugins may report their own ranges: those an administrator
	// approved count with the settings'.
	b.mesh, b.meshOK, b.reported = l.Mesh, l.MeshOK && haveLayers, l.Reported
	meshLinks, meshAvailable := l.MeshLinks, l.MeshAvailable
	in.mesh = append(in.mesh, approvedMesh(b.reported, b.s.ApprovedMeshRanges)...)
	var guests []GuestEgress
	guestErr := errors.New("no Proxmox module")
	if m.GuestEgress != nil {
		guests, guestErr = m.GuestEgress(ctx)
		b.guestsOK = guestErr == nil
		for _, g := range guests {
			if g.EnvironmentID == "" {
				continue
			}
			in.pve[g.EnvironmentID] = pveFirewall(g)
		}
	}
	b.paths = []PathRow{}
	for _, f := range list {
		b.paths = append(b.paths, classify(f, in)...)
	}
	applyTraffic(b.paths, l.Traffic)
	b.egress = []EgressRow{}
	if m.Peers != nil {
		if peers, err := m.Peers(ctx, peerWindow); err == nil {
			agents := map[string]*facts{}
			if rows, err := m.DB.Query(ctx, `SELECT t.id,t.agent FROM (`+eligible+`) t(id,name,agent)`); err == nil {
				byEnv := map[string]*facts{}
				for _, f := range list {
					byEnv[f.env] = f
				}
				for rows.Next() {
					var env, agent string
					if rows.Scan(&env, &agent) == nil && byEnv[env] != nil {
						agents[agent] = byEnv[env]
					}
				}
				rows.Close()
			}
			for agent, p := range peers {
				f := agents[agent]
				if f == nil {
					continue
				}
				path := "direct"
				if a, err := netip.ParseAddr(p.Address); err == nil && inRanges(a.Unmap(), in.mesh) {
					path = "mesh"
				} else if err == nil && agentprotocol.ScanRefusal(a) != "" {
					path = "private"
				}
				b.egress = append(b.egress, EgressRow{Kind: "agent", EnvironmentID: f.env, Name: f.name, Path: path, Detail: "Agent connects to Core from " + p.Address})
			}
		}
	}
	b.egress = append(b.egress, cdnEgress(list)...)
	b.egress = append(b.egress, serverLinks(l.Links, list, in)...)
	visibleEnv := map[string]bool{}
	for _, f := range list {
		visibleEnv[f.env] = true
	}
	for _, e := range meshLinks {
		if visibleEnv[e.EnvironmentID] {
			b.egress = append(b.egress, e)
		}
	}
	meshNote := "Peers, routes and groups with their access rules, from mesh plugins. Ranges a plugin reports count once an administrator approves them."
	if !haveLayers {
		meshNote = "Not read yet: the first evaluation runs in the background."
	} else if !meshAvailable {
		meshNote = "No connected plugin reports mesh peers, routes or rules; set the mesh ranges below."
	} else if !b.meshOK {
		meshNote = "A mesh plugin did not answer this round; its findings stay as they were."
	}
	b.sources = []PathSource{
		{Name: "Agents", Available: len(list) > 0, Note: "Listening sockets, interface addresses, host firewall engines and where each agent connects from."},
		{Name: "Proxy routes", Available: m.Ingress != nil, Note: "Routes, their authentication and targets, from plugins that report exposure evidence."},
		{Name: "Mesh", Available: meshAvailable || len(in.mesh) > 0, Note: meshNote},
		{Name: "External scans", Available: true, Note: "Ports the external scan found open."},
		{Name: "Cloudflare DNS", Available: true, Note: "Records pointing at a Server's addresses, and the names its CDN proxies."},
		{Name: "Traffic", Available: haveLayers && l.TrafficOK, Note: "When each port last had inbound traffic, and direct links between Servers, where traffic is collected."},
		{Name: "Proxmox", Available: m.GuestEgress != nil, Note: "Guests' bridges, the Proxmox firewall on their cards and how they reach out."},
	}
	if m.GuestEgress != nil {
		if guestErr == nil {
			for _, g := range guests {
				detail := fmt.Sprintf("%s guest %d on %s, bridges %s", g.Cluster, g.VMID, g.Node, strings.Join(g.Bridges, ", "))
				if !g.Firewall {
					detail += ", Proxmox firewall flag off on its cards"
				}
				row := EgressRow{Kind: "proxmox-guest", EnvironmentID: g.EnvironmentID, Name: g.Name, Path: g.Egress, Detail: detail}
				if egressMismatch(g) {
					row.Detail += fmt.Sprintf(", profile %s expects %s", g.Profile, g.Expected)
					row.Findings = []string{"egress_mismatch"}
					row.key = fmt.Sprintf("%s:%d", g.Cluster, g.VMID)
				}
				b.egress = append(b.egress, row)
			}
		} else {
			b.sources[len(b.sources)-1].Note = "Could not read the guests this round; their findings stay as they were."
		}
	}
	sort.SliceStable(b.egress, func(i, j int) bool { return b.egress[i].Name < b.egress[j].Name })
	return b, nil
}

// noOutbound is a Proxmox guest whose bridges all lack a physical port.
// A guest whose bridges could not be read ("unknown") is not one.
func noOutbound(e EgressRow) bool { return e.Kind == "proxmox-guest" && e.Path == "internal" }

// pathRun keeps evaluations single-flight and off the request path: one
// runs at a time, and a request while one runs makes one more run after it.
type pathRun struct {
	mu             sync.Mutex
	running, again bool
}

// kickPaths evaluates the paths in the background.
func (m *Module) kickPaths() {
	if m.pathsStart() {
		go m.pathsLoop(context.Background())
	}
}

func (m *Module) pathsStart() bool {
	m.paths.mu.Lock()
	defer m.paths.mu.Unlock()
	if m.paths.running {
		m.paths.again = true
		return false
	}
	m.paths.running = true
	return true
}

func (m *Module) pathsLoop(ctx context.Context) {
	for {
		m.evaluatePaths(ctx)
		m.paths.mu.Lock()
		if !m.paths.again || ctx.Err() != nil {
			m.paths.running, m.paths.again = false, false
			m.paths.mu.Unlock()
			return
		}
		m.paths.again = false
		m.paths.mu.Unlock()
	}
}

// PathsIdle reports whether no evaluation runs or waits (for tests).
func (m *Module) PathsIdle() bool {
	m.paths.mu.Lock()
	defer m.paths.mu.Unlock()
	return !m.paths.running
}

// evaluatePaths stores the findings and raises or resolves their alerts.
// A finding that is gone resolves only when its Server's sockets (or, for
// a guest with no outbound path, the Proxmox guests) were read completely
// this round; otherwise it stays as it is and is marked stale, an
// acceptance included. An accepted finding reopens when what it shows
// changes (its class, address, intent or configuration) or when the
// acceptance expires.
func (m *Module) evaluatePaths(ctx context.Context) {
	list, err := m.gather(ctx, nil)
	if err != nil {
		return
	}
	// The plugins and traffic tables are read here, in the background,
	// and stored for page views.
	l := m.computeLayers(ctx, list)
	_ = m.storeLayers(ctx, l)
	b, err := m.buildPaths(ctx, list, l, true)
	if err != nil {
		return
	}
	paths, egress, s, guestsOK := b.paths, b.egress, b.s, b.guestsOK
	complete := map[string]bool{}
	for _, f := range list {
		if f.listenOK {
			complete[f.env] = true
		}
	}
	now := m.now().UTC()
	type draft struct{ env, server, kind, title, detail string }
	found := map[string]draft{}
	for _, p := range paths {
		for _, k := range p.Findings {
			key := k + ":" + serviceTarget(p.EnvironmentID, p.Proto, p.Port)
			found[key] = draft{p.EnvironmentID, p.Server, k, fmt.Sprintf("%s: %s %d", findingTitles[k], p.Proto, p.Port),
				fmt.Sprintf("%s:%d (%s) is %s, declared %s. %s", p.Address, p.Port, firstNonEmptyStr(p.Container, p.Process, "no process named"), p.Class, p.Declared, strings.Join(p.Configured, "; "))}
		}
	}
	for _, e := range egress {
		if noOutbound(e) {
			key := "no_outbound:" + e.Name + ":" + e.Detail
			found[key] = draft{e.EnvironmentID, e.Name, "no_outbound", findingTitles["no_outbound"] + ": " + e.Name, e.Detail + ". Declare it internal or give it a bridge with an uplink."}
		}
		for _, k := range e.Findings {
			found[k+":"+e.key] = draft{e.EnvironmentID, e.Name, k, findingTitles[k] + ": " + e.Name, e.Detail + ". Change the guest's bridges or its profile's outbound path."}
		}
	}
	for _, pr := range b.reported {
		for _, x := range pr.Refused {
			found["mesh_range_refused:"+pr.Source+":"+x.Range] = draft{"", pr.Source, "mesh_range_refused", findingTitles["mesh_range_refused"] + ": " + x.Range,
				fmt.Sprintf("%s reported %s as mesh. %s; it never counts as mesh.", pr.Source, x.Range, x.Reason)}
		}
	}
	for _, r := range b.mesh {
		for _, k := range r.Findings {
			found[k+":"+r.Source+":"+r.Kind+":"+r.ID] = draft{r.EnvironmentID, r.Name, k, fmt.Sprintf("%s: %s %s", findingTitles[k], r.Kind, r.Name),
				fmt.Sprintf("%s %s in %s: %d access rules. %s", r.Kind, r.Name, r.Source, r.Rules, r.Detail)}
		}
	}
	// Guests declared internal are meant to have no way out.
	for key, d := range found {
		if d.kind == "no_outbound" && d.env != "" {
			var intent string
			if m.DB.QueryRow(ctx, `SELECT intent FROM fw_path_intents WHERE scope='server' AND target=$1`, d.env).Scan(&intent) == nil && intent == "internal" {
				delete(found, key)
			}
		}
	}
	type stored struct{ id, env, kind string }
	existing := map[string]stored{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,key,COALESCE(environment_id::text,''),kind FROM fw_path_findings WHERE status<>'resolved'`); err == nil {
		for rows.Next() {
			var f stored
			var key string
			if rows.Scan(&f.id, &key, &f.env, &f.kind) == nil {
				existing[key] = f
			}
		}
		rows.Close()
	}
	for key, d := range found {
		var env any
		if uuidLike(d.env) {
			env = d.env
		}
		var id, status string
		if err := m.DB.QueryRow(ctx, `INSERT INTO fw_path_findings(id,key,environment_id,kind,title,detail,status,first_seen,last_seen) VALUES($1,$2,$3,$4,$5,$6,'open',$7,$7)
 ON CONFLICT(tenant_id,key) DO UPDATE SET title=EXCLUDED.title,detail=EXCLUDED.detail,last_seen=EXCLUDED.last_seen,stale=false,
 status=CASE WHEN fw_path_findings.status='resolved' THEN 'open' ELSE fw_path_findings.status END,
 first_seen=CASE WHEN fw_path_findings.status='resolved' THEN EXCLUDED.first_seen ELSE fw_path_findings.first_seen END
 RETURNING id::text,status`, uuid.NewString(), key, env, d.kind, d.title, d.detail, now).Scan(&id, &status); err != nil {
			continue
		}
		if status == "accepted" {
			// What was accepted changed, or the acceptance ran out.
			tag, err := m.DB.Exec(ctx, `UPDATE fw_path_findings SET status='open',reason='',accepted_by='',accepted_at=NULL,accept_until=NULL
 WHERE id::text=$1 AND status='accepted' AND (accepted_detail<>detail OR accept_until IS NULL OR accept_until<$2)`, id, now)
			if err == nil && tag.RowsAffected() == 1 {
				status = "open"
				_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "firewall.paths.finding.reopen", Resource: id, Outcome: "success",
					Details: map[string]any{"before": map[string]string{"status": "accepted"}, "after": map[string]string{"status": "open"}}})
			}
		}
		m.alertPath(ctx, id, d.kind, d.env, d.server, d.title, d.detail, s.Alerts && status == "open")
	}
	for key, f := range existing {
		if _, ok := found[key]; ok {
			continue
		}
		var sound bool
		switch f.kind {
		case "no_outbound", "egress_mismatch":
			sound = guestsOK
		case "mesh_no_rules", "mesh_route_unused", "mesh_range_refused":
			sound = b.meshOK
		default:
			sound = f.env != "" && complete[f.env]
		}
		if !sound {
			_, _ = m.DB.Exec(ctx, `UPDATE fw_path_findings SET stale=true WHERE id::text=$1`, f.id)
			continue
		}
		_, _ = m.DB.Exec(ctx, `UPDATE fw_path_findings SET status='resolved',stale=false WHERE id::text=$1`, f.id)
		m.alertPath(ctx, f.id, f.kind, "", "", "", "", false)
	}
}

// alertPath raises a finding as an alert of its kind's type
// (network_path_<kind>), or resolves it.
func (m *Module) alertPath(ctx context.Context, id, kind, env, server, title, detail string, open bool) {
	key := "network-path:" + id
	if !open {
		if m.Resolve != nil {
			_ = m.Resolve(ctx, key, "No longer open")
		}
		return
	}
	if m.Raise == nil {
		return
	}
	e := alerts.Event{Key: key, Type: alerts.NetworkPathType(kind), Level: "warning", Title: title + " on " + server, Message: detail, Details: map[string]string{"finding": id}}
	if uuidLike(env) {
		e.EnvironmentID, e.ResourceKind, e.ResourceID, e.ResourceName = env, "environment", env, server
	} else {
		// No Server: administrators only (alerts.AdminOnlyKinds).
		e.ResourceKind, e.ResourceName = "network-path", server
	}
	_ = m.Raise(ctx, e)
}

func (m *Module) pathFindings(ctx context.Context, visible func(string) bool) ([]PathFinding, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(environment_id::text,''),kind,title,detail,status,reason,accepted_by,accepted_at,accept_until,stale,first_seen,last_seen
 FROM fw_path_findings WHERE status<>'resolved' ORDER BY last_seen DESC LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PathFinding{}
	for rows.Next() {
		var f PathFinding
		if err := rows.Scan(&f.ID, &f.EnvironmentID, &f.Kind, &f.Title, &f.Detail, &f.Status, &f.Reason, &f.AcceptedBy, &f.AcceptedAt, &f.AcceptUntil, &f.Stale, &f.FirstSeen, &f.LastSeen); err != nil {
			return nil, err
		}
		if f.EnvironmentID != "" && !visible(f.EnvironmentID) || f.EnvironmentID == "" && !visible("") {
			continue
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (m *Module) pathsView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	visible := m.visibleTo(ctx, u)
	list, err := m.gather(ctx, visible)
	if err != nil {
		platform.Error(w, 500, "Could not read the paths")
		return
	}
	l, have := m.storedLayers(ctx)
	if !have {
		m.kickPaths()
	}
	b, err := m.buildPaths(ctx, list, l, have)
	if err != nil {
		platform.Error(w, 500, "Could not read the paths")
		return
	}
	paths, egress, sources, s := b.paths, b.egress, b.sources, b.s
	// Guests and findings without a Server are for administrators.
	admin := u.Role == "admin"
	keepEnv := func(env string) bool { return env == "" && admin || env != "" && visible(env) }
	eg := []EgressRow{}
	for _, e := range egress {
		if keepEnv(e.EnvironmentID) {
			eg = append(eg, e)
		}
	}
	findings, err := m.pathFindings(ctx, keepEnv)
	if err != nil {
		platform.Error(w, 500, "Could not read the findings")
		return
	}
	intentsList, _ := m.readIntents(ctx)
	shown := []Intent{}
	for _, i := range intentsList {
		env, _, _ := strings.Cut(i.Target, "/")
		if i.Scope == "tag" && admin || i.Scope != "tag" && visible(env) {
			shown = append(shown, i)
		}
	}
	reported := b.reported
	if !admin {
		s = PathSettings{MeshRanges: s.MeshRanges, PrivateRanges: s.PrivateRanges, Alerts: s.Alerts, AcceptDays: s.AcceptDays, ApprovedMeshRanges: map[string][]string{}}
		reported = []PluginRanges{}
	}
	mesh := []MeshRow{}
	for _, r := range b.mesh {
		if keepEnv(r.EnvironmentID) {
			mesh = append(mesh, r)
		}
	}
	view := PathsView{Paths: paths, Egress: eg, Mesh: mesh, Findings: findings, Intents: shown, Sources: sources, Settings: s, MayReview: m.mayReview(ctx, u), PluginRanges: reported}
	if have {
		at := l.At
		view.LayersAt = &at
	}
	switch r.URL.Query().Get("format") {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="network-paths.csv"`)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"server", "proto", "port", "address", "process", "container", "class", "auth", "firewall", "declared", "declared_by", "configured", "observed", "findings", "last_traffic"})
		for _, p := range paths {
			_ = cw.Write([]string{cell(p.Server), p.Proto, strconv.Itoa(p.Port), p.Address, cell(p.Process), cell(p.Container), p.Class, p.Auth, cell(p.Firewall), p.Declared, p.DeclaredBy,
				cell(strings.Join(p.Configured, "; ")), cell(strings.Join(p.Observed, "; ")), strings.Join(p.Findings, " "), lastTrafficCell(p.LastTraffic)})
		}
		cw.Flush()
		_ = platform.AuditTx(ctx, m.DB, r, "firewall.paths.export", "csv", "success", nil, map[string]int{"rows": len(paths)})
		return
	case "json":
		w.Header().Set("Content-Disposition", `attachment; filename="network-paths.json"`)
		_ = platform.AuditTx(ctx, m.DB, r, "firewall.paths.export", "json", "success", nil, map[string]int{"rows": len(paths)})
	}
	platform.JSON(w, 200, view)
}

// cell keeps a CSV cell from being read as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// reviewPathFinding accepts a finding with a reason, or reopens it.
func (m *Module) reviewPathFinding(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayReview(ctx, u) {
		platform.Error(w, 403, "Accepting findings needs the Exposure Review right")
		return
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Status != "accepted" && in.Status != "open" || in.Status == "accepted" && (len(in.Reason) < 5 || len(in.Reason) > 500) {
		platform.Error(w, 400, "Accept with a reason of 5 to 500 characters, or reopen")
		return
	}
	var f PathFinding
	var server string
	err := m.DB.QueryRow(ctx, `SELECT f.id::text,COALESCE(f.environment_id::text,''),f.kind,f.title,f.detail,f.status,COALESCE(e.name,'') FROM fw_path_findings f LEFT JOIN environments e ON e.id=f.environment_id WHERE f.id::text=$1`,
		r.PathValue("id")).Scan(&f.ID, &f.EnvironmentID, &f.Kind, &f.Title, &f.Detail, &f.Status, &server)
	// A resolved finding is history: it can be neither accepted nor reopened.
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (f.Status == "resolved" || f.EnvironmentID == "" && u.Role != "admin" || f.EnvironmentID != "" && !m.visibleTo(ctx, u)(f.EnvironmentID)) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the finding")
		return
	}
	if f.EnvironmentID != "" && !m.canWrite(ctx, u, f.EnvironmentID) {
		platform.Error(w, 403, "Accepting a finding needs write access to the Server")
		return
	}
	if in.Status == "accepted" {
		days := m.pathSettings(ctx).AcceptDays
		_, err = m.DB.Exec(ctx, `UPDATE fw_path_findings SET status='accepted',reason=$2,accepted_by=$3,accepted_at=now(),accept_until=now()+make_interval(days=>$4),accepted_detail=detail
 WHERE id::text=$1 AND status<>'resolved'`, f.ID, in.Reason, u.Username, days)
	} else {
		_, err = m.DB.Exec(ctx, `UPDATE fw_path_findings SET status='open',reason='',accepted_by='',accepted_at=NULL,accept_until=NULL WHERE id::text=$1 AND status<>'resolved'`, f.ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the finding")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "firewall.paths.finding", f.ID, "success", map[string]string{"status": f.Status}, in)
	m.alertPath(ctx, f.ID, f.Kind, f.EnvironmentID, server, f.Title, f.Detail, in.Status == "open" && m.pathSettings(ctx).Alerts)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
