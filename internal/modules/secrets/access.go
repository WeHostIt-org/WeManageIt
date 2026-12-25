package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

// accessSchema is phase SM3: who owns a secret, who else may use, bind,
// reveal or manage it and where, and the break-glass reveal.
const accessSchema = `
ALTER TABLE secret_inventory ADD COLUMN owner_kind text NOT NULL DEFAULT '' CHECK(owner_kind IN ('','user','group','project','host_group','tenant')),
 ADD COLUMN owner_ref text NOT NULL DEFAULT '', ADD COLUMN production boolean NOT NULL DEFAULT false, ADD COLUMN broad text[] NOT NULL DEFAULT '{}';
ALTER TABLE secret_requests DROP CONSTRAINT secret_requests_kind_check, ADD CONSTRAINT secret_requests_kind_check CHECK(kind IN ('reveal','delete','production')),
 ADD COLUMN break_glass boolean NOT NULL DEFAULT false, ADD COLUMN alert_closed boolean NOT NULL DEFAULT false;
ALTER TABLE secret_settings_requests ADD COLUMN keep_production boolean NOT NULL DEFAULT false, ADD COLUMN break_glass boolean NOT NULL DEFAULT false;
CREATE TABLE secret_access_grants(
 id uuid PRIMARY KEY, secret_id uuid NOT NULL REFERENCES secret_inventory(id) ON DELETE CASCADE,
 principal_kind text NOT NULL CHECK(principal_kind IN ('user','group')), principal_id text NOT NULL, principal_name text NOT NULL,
 rights text[] NOT NULL CHECK(rights<@ARRAY['use','bind','reveal','manage'] AND cardinality(rights)>0),
 applies_kind text NOT NULL CHECK(applies_kind IN ('any','workspace','server','host_group','stack','project')), applies_ref text NOT NULL DEFAULT '', applies_name text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('waiting','active','rejected','expired','revoked')), hours integer NOT NULL DEFAULT 0,
 reason text NOT NULL DEFAULT '', created_by text NOT NULL, created_by_name text NOT NULL, approver text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz, ended_at timestamptz, ended_by text NOT NULL DEFAULT '');
CREATE INDEX secret_access_grants_secret ON secret_access_grants(secret_id,created_at DESC);
CREATE INDEX secret_access_grants_principal ON secret_access_grants(principal_kind,principal_id) WHERE state='active';
INSERT INTO module_migrations VALUES('secrets',4);`

const (
	accessWait = 24 * time.Hour
	// maxAsked is how many requests of one person wait at a time, also
	// those for a name that is none.
	maxAsked = 10
	// breakGlassOpen is how long the alert of a break-glass reveal stays.
	breakGlassOpen = 24 * time.Hour
)

// Access lets a person or a group use, bind, reveal or manage one secret,
// everywhere or at one place, for ever or for a time.
type Access struct {
	ID            string `json:"id"`
	SecretID      string `json:"secretId"`
	SecretName    string `json:"secretName"`
	PrincipalKind string `json:"principalKind"` // user or group
	PrincipalID   string `json:"principalId"`
	PrincipalName string `json:"principalName"`
	// Rights are use, bind, reveal and manage. Bind includes use; neither
	// shows the value.
	Rights []string `json:"rights"`
	// AppliesKind is any, workspace, server, host_group (a server tag),
	// stack (server ID/name) or project.
	AppliesKind string     `json:"appliesKind"`
	AppliesRef  string     `json:"appliesRef"`
	AppliesName string     `json:"appliesName"`
	State       string     `json:"state"` // waiting, active, rejected, expired or revoked
	Reason      string     `json:"reason"`
	CreatedBy   string     `json:"createdBy"`
	Approver    string     `json:"approver"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	EndedAt     *time.Time `json:"endedAt"`
	EndedBy     string     `json:"endedBy"`
	// Pending are Servers and Stacks that joined the host group or project
	// after the access was given: it does not count there yet.
	Pending []PendingTarget `json:"pending"`

	asked string
}

// accessColumns need the time as $1.
const accessColumns = `g.id::text,COALESCE(g.secret_id::text,''),COALESCE(s.name,g.asked_name),g.principal_kind,g.principal_id,g.principal_name,g.rights,g.applies_kind,g.applies_ref,g.applies_name,
 CASE WHEN g.state='active' AND g.expires_at<=$1 OR g.state='waiting' AND g.created_at<=$1-interval '24 hours' THEN 'expired' ELSE g.state END,
 g.reason,g.created_by_name,g.approver,g.created_at,g.expires_at,CASE WHEN g.secret_id IS NULL AND g.ended_at IS NULL AND g.created_at<=$1-interval '24 hours' THEN g.created_at+interval '24 hours' ELSE g.ended_at END,g.ended_by,g.asked_name`

func (m *Module) accesses(ctx context.Context, where string, args ...any) ([]Access, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+accessColumns+` FROM secret_access_grants g LEFT JOIN secret_inventory s ON s.id=g.secret_id WHERE `+where+` ORDER BY g.created_at DESC,g.id LIMIT 500`, append([]any{m.now()}, args...)...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Access, error) {
		var a Access
		err := row.Scan(&a.ID, &a.SecretID, &a.SecretName, &a.PrincipalKind, &a.PrincipalID, &a.PrincipalName, &a.Rights, &a.AppliesKind, &a.AppliesRef, &a.AppliesName, &a.State,
			&a.Reason, &a.CreatedBy, &a.Approver, &a.CreatedAt, &a.ExpiresAt, &a.EndedAt, &a.EndedBy, &a.asked)
		a.Pending = []PendingTarget{}
		return a, err
	})
	if out == nil {
		out = []Access{}
	}
	all := tenant.AsPlatform(ctx)
	now := map[string][]string{}
	for i, a := range out {
		if err != nil || a.State != "active" || !groups(a.AppliesKind) {
			continue
		}
		key := a.AppliesKind + ":" + a.AppliesRef
		if _, ok := now[key]; !ok {
			if now[key], err = m.joined(all, a.AppliesKind, a.AppliesRef); err != nil {
				return nil, err
			}
		}
		var waiting []string
		if _, waiting, err = m.split(all, "grant", a.ID, now[key]); err == nil {
			out[i].Pending = m.targetNamed(all, waiting)
		}
	}
	return out, err
}

// principals are the ones a user acts as, as grants name them. A failed
// lookup gives the shorter list, which only takes access away.
func principals(ctx context.Context, db sharedvalues.DB, userID string) []string {
	out := []string{"user:" + userID, "group:" + auth.EveryoneID}
	rows, err := db.Query(ctx, `SELECT 'group:'||group_id::text FROM iam_group_members WHERE user_id::text=$1`, userID)
	if err != nil {
		return out
	}
	list, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	return append(out, list...)
}

// places are the Applies To entries that cover a place.
func places(ctx context.Context, db sharedvalues.DB, at sharedvalues.Place, groupTags string) []string {
	out := []string{"any:"}
	if at.Workspace != "" {
		out = append(out, "workspace:"+at.Workspace)
	}
	if at.Server == "" {
		return out
	}
	out = append(out, "server:"+at.Server)
	if at.Stack != "" {
		out = append(out, "stack:"+at.Server+"/"+at.Stack)
	}
	var tags []string
	if db.QueryRow(ctx, `SELECT tags FROM environments WHERE id::text=$1`, at.Server).Scan(&tags) == nil {
		for _, t := range tags {
			if t = strings.ToLower(t); strings.HasPrefix(t, strings.ToLower(groupTags)) {
				out = append(out, "host_group:"+t)
			}
		}
	}
	rows, err := db.Query(ctx, `SELECT DISTINCT a.project_id::text FROM inventory_attributes a JOIN inventory_assets i ON i.id=a.asset_id
 WHERE a.project_id IS NOT NULL AND i.state<>'removed' AND (i.perm_kind='server' AND i.perm_id=$1 OR $2<>'' AND i.perm_kind='stack' AND i.perm_id=$2)`, at.Server, at.StackID)
	if err != nil {
		return out
	}
	list, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, p := range list {
		out = append(out, "project:"+p)
	}
	return out
}

// notGranted answers sharedvalues.NotGranted: the names a person has no
// grant for at a place. A name with no entry in the inventory has none.
func (m *Module) notGranted(ctx context.Context, db sharedvalues.DB, userID, right string, names []string, at sharedvalues.Place) []string {
	rights := []string{right}
	if right == sharedvalues.Use {
		rights = append(rights, sharedvalues.Bind)
	}
	s, err := m.settings(ctx, db)
	if err != nil {
		slog.Warn("Secrets: the settings could not be read", "error", err)
		return names
	}
	if right == sharedvalues.Bind && !s.BindNeedsGrant {
		return nil
	}
	var granted []string
	err = db.QueryRow(ctx, `SELECT COALESCE(array_agg(DISTINCT s.ref),'{}') FROM secret_access_grants g JOIN secret_inventory s ON s.id=g.secret_id AND s.gone_at IS NULL
 WHERE s.source IN ('shared','reference') AND s.ref=ANY($1) AND g.state='active' AND (g.expires_at IS NULL OR g.expires_at>$2) AND g.rights&&$3
 AND g.principal_kind||':'||g.principal_id=ANY($4) AND g.applies_kind||':'||g.applies_ref=ANY($5)
 AND (g.applies_kind NOT IN ('host_group','project') OR EXISTS(SELECT 1 FROM secret_targets t WHERE t.kind='grant' AND t.ref=g.id AND t.target IN ('server:'||$6::text,'stack:'||$7::text)))`,
		names, m.now(), rights, principals(ctx, db, userID), places(ctx, db, at, s.HostGroupTags), at.Server, at.StackID).Scan(&granted)
	if err != nil {
		slog.Warn("Secrets: grants could not be read", "error", err)
		return names
	}
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(granted, n) })
}

// holds says whether a person has a right over the secret itself.
func (m *Module) holds(ctx context.Context, userID, secret, right string) bool {
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM secret_access_grants g JOIN secret_inventory s ON s.id=g.secret_id AND s.gone_at IS NULL WHERE g.secret_id::text=$1 AND g.state='active'
 AND (g.expires_at IS NULL OR g.expires_at>$2) AND $3=ANY(g.rights) AND g.principal_kind||':'||g.principal_id=ANY($4))`, secret, m.now(), right, principals(ctx, m.DB, userID)).Scan(&ok)
	return err == nil && ok
}

// person is the request's user when it is a signed-in person's own: no AI
// client, service account or guest, no raised role and no tenant's view.
func (m *Module) person(w http.ResponseWriter, r *http.Request) (platform.User, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	_, ai := platform.AIPrincipalFrom(ctx)
	_, raised := platform.DelegationFrom(ctx)
	if u.ID == "" || ai || raised || platform.RaisedWithoutGrant(ctx) || tenant.Of(ctx) != tenant.Platform {
		platform.Error(w, 403, "This needs a person's own sign-in")
		return u, false
	}
	var human bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind='person' AND status='active' AND role<>'guest')`, u.ID).Scan(&human); err != nil || !human {
		platform.Error(w, 403, "This needs a person's own sign-in")
		return u, false
	}
	return u, true
}

// holder requires an administrator in their own right, or a person who was
// granted a right over the secret the request names.
func (m *Module) holder(w http.ResponseWriter, r *http.Request, right string) (admin, ok bool) {
	if platform.CurrentUser(r).Role == "admin" {
		return true, ownAdmin(w, r)
	}
	if notOwn(r.Context()) == "" && tenant.Of(r.Context()) == tenant.Platform && m.holds(r.Context(), platform.CurrentUser(r).ID, r.PathValue("id"), right) {
		return false, true
	}
	return false, ownAdmin(w, r)
}

func (m *Module) registerAccess(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-access", m.listAccess)
	mux.HandleFunc("POST /api/secret-targets", m.approveTargets)
	mux.HandleFunc("GET /api/secret-access/choices", m.accessChoices)
	mux.HandleFunc("GET /api/secret-access/mine", m.myAccess)
	mux.HandleFunc("POST /api/secret-access/requests", m.askAccess)
	mux.HandleFunc("DELETE /api/secret-access/{grant}", m.revokeAccess)
	mux.HandleFunc("GET /api/secrets/{id}/access", m.secretAccess)
	mux.HandleFunc("POST /api/secrets/{id}/access", m.grantAccess)
	mux.HandleFunc("POST /api/secrets/{id}/break-glass", m.breakGlass)
}

func (m *Module) listAccess(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out, err := m.accesses(r.Context(), `g.secret_id IS NOT NULL AND (g.state IN ('waiting','active') OR g.ended_at>$1-interval '30 days')`)
	if err != nil {
		platform.Error(w, 500, "Could not load who has access")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) secretAccess(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	out, err := m.accesses(r.Context(), `g.secret_id::text=$2`, x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load who has access")
		return
	}
	platform.JSON(w, 200, out)
}

// Choice is something a grant or an owner can name.
type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Choices fill the forms that grant access and set an owner.
type Choices struct {
	Users      []Choice `json:"users"`
	Groups     []Choice `json:"groups"`
	Workspaces []Choice `json:"workspaces"`
	Servers    []Choice `json:"servers"`
	HostGroups []Choice `json:"hostGroups"`
	Stacks     []Choice `json:"stacks"`
	Projects   []Choice `json:"projects"`
	Tenants    []Choice `json:"tenants"`
}

// choiceSQL lists each kind; tenants' own Servers and Stacks are left out.
var choiceSQL = map[string]string{
	"user":       `SELECT id::text,username FROM users WHERE kind='person' AND status='active' ORDER BY lower(username)`,
	"group":      `SELECT id::text,name FROM iam_groups ORDER BY NOT everyone,lower(name)`,
	"workspace":  `SELECT id::text,name FROM workspaces ORDER BY lower(name)`,
	"server":     `SELECT id::text,name FROM environments WHERE kind<>'kubernetes' AND tenant_id=1 ORDER BY lower(name)`,
	"host_group": `SELECT DISTINCT lower(t),lower(t) FROM environments e,unnest(e.tags) t WHERE e.tenant_id=1 ORDER BY 1`,
	"stack":      `SELECT s.environment_id::text||'/'||s.name,s.name||' on '||e.name FROM stacks s JOIN environments e ON e.id=s.environment_id WHERE e.tenant_id=1 ORDER BY lower(s.name),lower(e.name)`,
	"project":    `SELECT id::text,name FROM inventory_projects ORDER BY lower(name)`,
	"tenant":     `SELECT id::text,name FROM tenants WHERE id<>1 AND status<>'archived' ORDER BY lower(name)`,
}

func (m *Module) choices(ctx context.Context, kind string) []Choice {
	out := []Choice{}
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), choiceSQL[kind])
	if err != nil {
		return out
	}
	if list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Choice, err error) { return c, row.Scan(&c.ID, &c.Name) }); err == nil {
		out = append(out, list...)
	}
	if kind == "host_group" {
		s, err := m.settings(tenant.AsPlatform(ctx), m.DB)
		out = slices.DeleteFunc(out, func(c Choice) bool { return err != nil || !strings.HasPrefix(c.ID, strings.ToLower(s.HostGroupTags)) })
	}
	return out
}

// choice is the name of an existing one.
func (m *Module) choice(ctx context.Context, kind, id string) (string, bool) {
	list := m.choices(ctx, kind)
	i := slices.IndexFunc(list, func(c Choice) bool { return c.ID == id })
	if i < 0 {
		return "", false
	}
	return list[i].Name, true
}

func (m *Module) accessChoices(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	c := func(kind string) []Choice { return m.choices(r.Context(), kind) }
	platform.JSON(w, 200, Choices{c("user"), c("group"), c("workspace"), c("server"), c("host_group"), c("stack"), c("project"), c("tenant")})
}

// AccessInput grants access. ExpiresAt is optional.
type AccessInput struct {
	PrincipalKind string     `json:"principalKind"`
	PrincipalID   string     `json:"principalId"`
	Rights        []string   `json:"rights"`
	AppliesKind   string     `json:"appliesKind"`
	AppliesRef    string     `json:"appliesRef"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	Reason        string     `json:"reason"`
}

var rightNames = []string{"use", "bind", "reveal", "manage"}

// checkAccess checks rights and where they apply, and names the place.
func (m *Module) checkAccess(ctx context.Context, x Secret, rights []string, kind, ref string) (list []string, name string, err error) {
	for _, n := range rightNames {
		if slices.Contains(rights, n) {
			list = append(list, n)
		}
	}
	itself := slices.Contains(list, "reveal") || slices.Contains(list, "manage")
	switch {
	case x.Gone || x.Source != SourceShared && x.Source != SourceReference:
		return nil, "", errors.New("Give access to a Credential, a key or an account where it is kept")
	case len(list) == 0 || len(list) != len(rights):
		return nil, "", errors.New("Choose one or more of use, bind, reveal and manage")
	case kind == "any" && ref == "":
		return list, "", nil
	case itself:
		return nil, "", errors.New("Reveal and manage are about the secret itself: they apply anywhere")
	case !slices.Contains([]string{"workspace", "server", "host_group", "stack", "project"}, kind):
		return nil, "", errors.New("Choose where this applies")
	}
	name, ok := m.choice(ctx, kind, ref)
	if !ok {
		return nil, "", errors.New("Choose an existing place this applies to")
	}
	return list, name, nil
}

func (m *Module) grantAccess(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in AccessInput
	if !platform.Decode(w, r, &in) {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	rights, place, err := m.checkAccess(ctx, x, in.Rights, in.AppliesKind, in.AppliesRef)
	who, known := "", false
	if in.PrincipalKind == "user" || in.PrincipalKind == "group" {
		who, known = m.choice(ctx, in.PrincipalKind, in.PrincipalID)
	}
	in.Reason = strings.TrimSpace(in.Reason)
	switch {
	case err != nil:
	case !known:
		err = errors.New("Choose an active person or a group")
	case in.PrincipalID == auth.EveryoneID && slices.ContainsFunc(rights, func(s string) bool { return s == "reveal" || s == "manage" }):
		err = errors.New("Everyone cannot be allowed to reveal or manage a secret")
	case in.ExpiresAt != nil && !in.ExpiresAt.After(m.now()):
		err = errors.New("Choose an end in the future")
	case len(in.Reason) > 500 || strings.ContainsRune(in.Reason, 0):
		err = errors.New("A reason is at most 500 characters")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if slices.Contains(rights, "reveal") && !m.stepUp(w, r) {
		return
	}
	var now []string
	if groups(in.AppliesKind) {
		if now, err = m.joined(tenant.AsPlatform(ctx), in.AppliesKind, in.AppliesRef); err != nil {
			platform.Error(w, 500, "Could not save the access")
			return
		}
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_access_grants(id,secret_id,principal_kind,principal_id,principal_name,rights,applies_kind,applies_ref,applies_name,state,reason,created_by,created_by_name,created_at,expires_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,'active',$10,$11,$12,$13,$14)`, id, x.ID, in.PrincipalKind, in.PrincipalID, who, rights, in.AppliesKind, in.AppliesRef, place, in.Reason, u.ID, u.Username, m.now(), in.ExpiresAt); err != nil {
			return err
		}
		if err := recordTargets(ctx, tx, "grant", id, now, u.ID, ""); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.access.grant", x.Source+"/"+x.Name, "success", nil,
			map[string]any{"grant": id, "to": in.PrincipalKind + ":" + who, "rights": rights, "appliesKind": in.AppliesKind, "applies": place, "expiresAt": in.ExpiresAt, "reason": in.Reason})
	})
	if err != nil {
		platform.Error(w, 500, "Could not save the access")
		return
	}
	m.answerAccess(w, r, id, 201)
}

// veil hides from somebody who asked for access whether there is a secret
// of the name they typed, until they have it.
func (a *Access) veil() {
	if a.asked != "" && a.State != "active" {
		a.SecretID, a.SecretName = "", a.asked
	}
}

func (m *Module) answerAccess(w http.ResponseWriter, r *http.Request, id string, status int) {
	list, err := m.accesses(r.Context(), `g.id::text=$2`, id)
	if err != nil || len(list) != 1 {
		platform.Error(w, 500, "Could not load the access")
		return
	}
	if platform.CurrentUser(r).Role != "admin" {
		list[0].veil()
	}
	platform.JSON(w, status, list[0])
}

// revokeAccess ends a grant or withdraws a request. Administrators end any
// and people what they asked for themselves.
func (m *Module) revokeAccess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("grant")
	mine := ""
	if platform.CurrentUser(r).Role == "admin" {
		if !ownAdmin(w, r) {
			return
		}
	} else {
		u, ok := m.person(w, r)
		if !ok {
			return
		}
		mine = u.ID
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name, who string
		if err := tx.QueryRow(ctx, `UPDATE secret_access_grants g SET state='revoked',ended_at=$2,ended_by=$3 FROM secret_access_grants o LEFT JOIN secret_inventory s ON s.id=o.secret_id WHERE o.id=g.id AND g.id::text=$1 AND g.state IN ('waiting','active')
 AND ($4='' OR g.principal_kind='user' AND g.principal_id=$4) RETURNING COALESCE(s.source||'/'||s.name,'shared/'||g.asked_name),g.principal_kind||':'||g.principal_name`, id, m.now(), platform.CurrentUser(r).Username, mine).Scan(&name, &who); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.access.revoke", name, "success", nil, map[string]any{"grant": id, "from": who})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "This access has ended already")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not end the access")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// MyAccess is what the caller was granted and asked for, and the reveals
// they may open.
type MyAccess struct {
	Access  []Access   `json:"access"`
	Reveals []MyReveal `json:"reveals"`
	// Reveal: people with the reveal right may ask for a value.
	Reveal bool `json:"reveal"`
	// MaxHours is the longest a request may ask for.
	MaxHours int `json:"maxHours"`
}

// MyReveal is a reveal the caller asked for.
type MyReveal struct {
	SecretID   string  `json:"secretId"`
	SecretName string  `json:"secretName"`
	Request    Request `json:"request"`
}

func (m *Module) myAccess(w http.ResponseWriter, r *http.Request) {
	u, ok := m.person(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := MyAccess{Reveals: []MyReveal{}}
	s, err := m.settings(ctx, m.DB)
	if err == nil {
		out.Reveal, out.MaxHours = s.GrantedReveals, s.AccessHours
		out.Access, err = m.accesses(ctx, `(s.gone_at IS NULL OR g.asked_name<>'' AND g.state<>'active') AND (g.principal_kind||':'||g.principal_id=ANY($2) AND g.state='active' OR g.principal_kind='user' AND g.principal_id=$3)`, principals(ctx, m.DB, u.ID), u.ID)
	}
	for i := range out.Access {
		out.Access[i].veil()
	}
	if err == nil {
		var rows pgx.Rows
		rows, err = m.DB.Query(ctx, `SELECT s.id::text,s.name,`+requestColumns+` FROM secret_requests q JOIN secret_inventory s ON s.id=q.secret_id WHERE q.kind='reveal' AND q.user_id=$2 ORDER BY q.created_at DESC LIMIT 20`, m.now(), u.ID)
		if err == nil {
			var list []MyReveal
			list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x MyReveal, err error) {
				return x, row.Scan(append([]any{&x.SecretID, &x.SecretName}, x.Request.fields()...)...)
			})
			out.Reveals = append(out.Reveals, list...)
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not load your access")
		return
	}
	platform.JSON(w, 200, out)
}

// AccessRequest asks an administrator for access to a secret by name, for
// a limited time.
type AccessRequest struct {
	Name        string   `json:"name"`
	Rights      []string `json:"rights"`
	AppliesKind string   `json:"appliesKind"`
	AppliesRef  string   `json:"appliesRef"`
	Hours       int      `json:"hours"`
	Reason      string   `json:"reason"`
}

func (m *Module) askAccess(w http.ResponseWriter, r *http.Request) {
	u, ok := m.person(w, r)
	if !ok {
		return
	}
	if m.Limited != nil && m.Limited("secret-access:"+u.ID) {
		platform.Error(w, 429, "Too many requests. Try again in a minute.")
		return
	}
	var in AccessRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB)
	if err != nil || m.ApprovalOpen == nil || m.ApprovalRehearse == nil {
		platform.Error(w, 500, "Could not ask for access")
		return
	}
	reason, err := checkReason(in.Reason)
	if err == nil && (in.Hours < 1 || in.Hours > s.AccessHours) {
		err = fmt.Errorf("Ask for 1 to %d hours", s.AccessHours)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 300 {
		platform.Error(w, 400, "Name the secret")
		return
	}
	// What is wrong with the request itself is said before anything about
	// the secret is known.
	rights, place, err := m.checkAccess(ctx, Secret{Source: SourceShared}, in.Rights, in.AppliesKind, in.AppliesRef)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, err := scanSecret(ctx, m.DB.QueryRow(ctx, `SELECT `+secretColumns+` FROM secret_inventory s WHERE s.source IN ('shared','reference') AND s.ref=$1 AND s.gone_at IS NULL`, name), s, m.now())
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		platform.Error(w, 500, "Could not ask for access")
		return
	}
	if missing && u.Role == "admin" {
		// Administrators have the list.
		platform.Error(w, 404, "There is no secret of this name")
		return
	}
	// Others do not hear whether there is one: the answer and their list are
	// the same, and nobody is asked for a name that is none.
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var waiting int
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || $1))`, ":wmi.secrets.ask:"+u.ID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM secret_access_grants WHERE created_by=$1 AND state='waiting' AND created_at>$2::timestamptz-interval '24 hours'`, u.ID, m.now()).Scan(&waiting); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO secret_access_grants(id,secret_id,principal_kind,principal_id,principal_name,rights,applies_kind,applies_ref,applies_name,state,hours,reason,created_by,created_by_name,created_at,asked_name)
 SELECT $1,NULLIF($2,'')::uuid,'user',$3,$4,$5,$6,$7,$8,'waiting',$9,$10,$3,$4,$11,$12 WHERE NOT EXISTS(SELECT 1 FROM secret_access_grants WHERE (secret_id=NULLIF($2,'')::uuid OR asked_name=$12) AND created_by=$3 AND state='waiting' AND created_at>$11::timestamptz-interval '24 hours')`,
			id, x.ID, u.ID, u.Username, rights, in.AppliesKind, in.AppliesRef, place, in.Hours, reason, m.now(), name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errPending
		}
		if waiting >= maxAsked {
			return errAsked
		}
		resource, outcome := x.Source+"/"+x.Name, "success"
		if missing {
			resource, outcome = SourceShared+"/"+name, "failure"
		}
		return platform.AuditTx(ctx, tx, r, "secret.access.request", resource, outcome, nil, map[string]any{"grant": id, "rights": rights, "appliesKind": in.AppliesKind, "applies": place, "hours": in.Hours, "reason": reason})
	})
	if errors.Is(err, errPending) {
		platform.Error(w, 409, "You already asked for access to this secret. Wait for the answer.")
		return
	}
	if errors.Is(err, errAsked) {
		platform.Error(w, 429, fmt.Sprintf("%d of your requests are waiting. Wait for the answers, or withdraw one.", maxAsked))
		return
	}
	if err == nil {
		where := "anywhere"
		if place != "" {
			where = "on " + place
		}
		q := approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: id, Key: "access", SourceID: x.ID, SourceName: x.Name, Title: "Access to the secret " + x.Name + " for " + u.Username,
			Description: fmt.Sprintf("%s may then %s it %s for %d hours.\n\nReason: %s", u.Username, strings.Join(rights, ", "), where, in.Hours, reason),
			RequireAuth: true, DisallowSelf: true, Roles: []string{"admin"}, Timeout: accessWait, StartedBy: u, StepUp: true}
		// The answer takes as long for a name that is none.
		if missing {
			err = m.ApprovalRehearse(ctx, q)
		} else {
			_, err = m.ApprovalOpen(ctx, q)
		}
		if err != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE secret_access_grants SET state='expired',ended_at=now() WHERE id::text=$1`, id)
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not ask for access")
		return
	}
	m.answerAccess(w, r, id, 202)
}

// accessAnswered starts the time a person asked for once an administrator
// agreed.
func (m *Module) accessAnswered(ctx context.Context, a approvals.Approval) {
	state := "rejected"
	switch a.State {
	case "approved":
		if _, err := m.activeAdmin(ctx, a.ResponderID); err == nil {
			state = "active"
		}
	case "expired", "cancelled":
		state = "expired"
	}
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var user, name, kind, ref string
		if err := tx.QueryRow(ctx, `UPDATE secret_access_grants g SET state=$2,approver=$3,expires_at=CASE WHEN $2='active' THEN $4::timestamptz+make_interval(hours=>g.hours) END,ended_at=CASE WHEN $2<>'active' THEN $4::timestamptz END
 FROM secret_inventory s WHERE s.id=g.secret_id AND g.id::text=$1 AND g.state='waiting' AND g.created_by<>$5 RETURNING g.created_by,s.name,g.applies_kind,g.applies_ref`, a.RunID, state, a.Responder, m.now(), a.ResponderID).Scan(&user, &name, &kind, &ref); err != nil {
			return err
		}
		if state == "active" && groups(kind) {
			now, err := m.joined(ctx, kind, ref)
			if err == nil {
				err = recordTargets(ctx, tx, "grant", a.RunID, now, a.ResponderID, "")
			}
			if err != nil {
				return err
			}
		}
		title := map[string]string{"active": "You have access to the secret " + name, "rejected": "Access to the secret " + name + " was not approved"}[state]
		if title == "" {
			return nil
		}
		if err := tell(ctx, tx, []string{user}, tenant.Platform.String(), title, a.Responder+" answered your request.", accessLink); err != nil {
			return err
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: a.Responder, Action: "secret.access." + state, Resource: SourceShared + "/" + name, Outcome: "success", Category: "change", Details: map[string]any{"grant": a.RunID}})
	})
}

const accessLink = "#Secrets?tab=mine"

// tell puts a notice in people's inboxes.
func tell(ctx context.Context, tx pgx.Tx, users []string, tenantID, title, body, link string) error {
	if len(users) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id)
 SELECT u.id,0,'event',$2,$3,$4,'warning','Secrets',$5::bigint FROM users u WHERE u.id::text=ANY($1)`, users, title, body, link, tenantID); err != nil {
		return err
	}
	return live.Publish(ctx, tx, "/notifications")
}

// owners are the people behind a secret's owner: a person, a group's
// members, the members of the group that owns a project, or a tenant's
// Owners. A host group has none.
func (m *Module) owners(ctx context.Context, q querier, x Secret) (users []string, tenantID string, err error) {
	tenantID = tenant.Platform.String()
	sql, ref := "", x.OwnerRef
	switch x.OwnerKind {
	case "":
		// Written as text: a username, or just a name for people.
		sql, ref = `SELECT id::text FROM users WHERE username=$1 AND kind='person' AND status<>'deleted'`, x.Owner
	case "user":
		sql = `SELECT id::text FROM users WHERE id::text=$1 AND kind='person' AND status<>'deleted'`
	case "group":
		sql = `SELECT user_id::text FROM iam_group_members WHERE group_id::text=$1`
	case "project":
		sql = `SELECT g.user_id::text FROM iam_group_members g JOIN inventory_projects p ON p.owner_group=g.group_id WHERE p.id::text=$1`
	case "tenant":
		tenantID = x.OwnerRef
		sql = `SELECT user_id::text FROM tenant_members WHERE tenant_id::text=$1 AND role='owner'`
	default:
		return nil, tenantID, nil
	}
	if ref == "" {
		return nil, tenantID, nil
	}
	rows, err := q.Query(ctx, sql, ref)
	if err != nil {
		return nil, tenantID, err
	}
	users, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return users, tenantID, err
}

// tellOwner tells the owner that somebody saw the value.
func (m *Module) tellOwner(ctx context.Context, tx pgx.Tx, s Settings, x Secret, by platform.User, title string, always bool) error {
	return m.notifyOwner(ctx, tx, s, x, by, title, by.Username+" saw its value. You are its owner. The audit trail has the reason.", always)
}

func (m *Module) notifyOwner(ctx context.Context, tx pgx.Tx, s Settings, x Secret, by platform.User, title, body string, always bool) error {
	if !s.NotifyOwner && !always {
		return nil
	}
	users, tenantID, err := m.owners(ctx, tx, x)
	if err != nil {
		return err
	}
	users = slices.DeleteFunc(users, func(id string) bool { return id == by.ID })
	return tell(ctx, tx, users, tenantID, title, body, "")
}

// breakGlass shows a value at once although it needs a second
// administrator, for an emergency. Everybody hears of it first: the audit
// trail, a critical alert, every administrator and the owner.
func (m *Module) breakGlass(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	u := platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("secret-reveal:"+u.ID) {
		platform.Error(w, 429, "Too many reveals. Try again in a minute.")
		return
	}
	var in ReasonInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB)
	switch {
	case err != nil || m.Raise == nil:
		platform.Error(w, 500, "Could not record the reveal")
		return
	case !x.CanReveal:
		platform.Error(w, 409, "Only secrets kept in Shared Configuration can be revealed here")
		return
	case !s.BreakGlass:
		platform.Error(w, 409, "Break-glass is off in the secrets settings. Ask another administrator to approve a reveal.")
		return
	case !s.needsSecond(x):
		platform.Error(w, 409, "This secret needs no second administrator. Reveal it.")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state,done_at,break_glass) VALUES($1,$2::uuid,'reveal',$3,$4,$5,'done',$6,true)`, id, x.ID, u.ID, u.Username, reason, m.now()); err != nil {
			return err
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.break_glass", SourceShared+"/"+x.Name, "success", nil, map[string]any{"reason": reason}); err != nil {
			return err
		}
		title := "Break-glass: the secret " + x.Name + " was revealed"
		if err := tellAdmins(ctx, tx, title, u.Username+" revealed it without waiting for a second administrator. Reason: "+reason, "#Secrets?secret="+x.ID); err != nil {
			return err
		}
		return m.tellOwner(ctx, tx, s, x, u, title, true)
	})
	if err == nil {
		err = m.Raise(ctx, alerts.Event{Key: alerts.SecretBreakGlass + ":" + id, Type: alerts.SecretBreakGlass, Level: "critical", ResourceKind: "secret", ResourceID: x.ID, ResourceName: x.Name,
			Title: "Break-glass reveal of " + x.Name, Message: u.Username + " revealed it without a second administrator. Check why, and rotate the secret if in doubt."})
	}
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal, so the value is not shown")
		return
	}
	m.show(w, r, x, id, s)
}

// endAccess closes the alerts of break-glass reveals after a day.
func (m *Module) endAccess(ctx context.Context) error {
	if m.Resolve == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `UPDATE secret_requests SET alert_closed=true WHERE break_glass AND NOT alert_closed AND done_at<=$1 RETURNING id::text`, m.now().Add(-breakGlassOpen))
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		err = errors.Join(err, m.Resolve(ctx, alerts.SecretBreakGlass+":"+id, "A day has passed"))
	}
	return err
}

// unnamed lists the variables a Stack gets a value for that nothing in its
// definition or settings mentions, by the name of the value.
func unnamed(definition, configuration string) map[string][]string {
	var c map[string]json.RawMessage
	var bindings map[string]string
	if definition == "" || json.Unmarshal([]byte(configuration), &c) != nil || json.Unmarshal(c["bindings"], &bindings) != nil {
		return nil
	}
	delete(c, "bindings")
	rest, _ := json.Marshal(c)
	out := map[string][]string{}
	for key, name := range bindings {
		if !strings.Contains(definition, key) && !strings.Contains(string(rest), key) {
			out[name] = append(out[name], key)
		}
	}
	return out
}
