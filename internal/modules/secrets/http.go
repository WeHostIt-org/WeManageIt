package secrets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

var _ = platform.AuditSecrets("POST /api/secrets", "value")

// Register adds the module's routes. They are for administrators, but for
// what people read and ask about their own access; none answers with a
// secret's value but reveal, reveal/open and break-glass.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secrets", m.list)
	mux.HandleFunc("POST /api/secrets", m.create)
	mux.HandleFunc("POST /api/secrets/scan", m.scanNow)
	mux.HandleFunc("GET /api/secrets/settings", m.getSettings)
	mux.HandleFunc("PUT /api/secrets/settings", m.saveSettings)
	mux.HandleFunc("GET /api/secrets/usages", m.usageMap)
	mux.HandleFunc("GET /api/secrets/{id}", m.get)
	mux.HandleFunc("PUT /api/secrets/{id}", m.update)
	mux.HandleFunc("GET /api/secrets/{id}/impact", m.impact)
	mux.HandleFunc("POST /api/secrets/{id}/reveal", m.reveal)
	mux.HandleFunc("POST /api/secrets/{id}/reveal/{request}/open", m.openReveal)
	mux.HandleFunc("POST /api/secrets/{id}/delete", m.remove)
	m.registerRotation(mux)
	m.registerAccess(mux)
	m.registerHandovers(mux)
	m.registerStore(mux)
	m.registerMaster(mux)
	m.registerExposure(mux)
	m.registerCommits(mux)
	m.registerFiles(mux)
	m.registerFlows(mux)
	m.registerBundle(mux)
	m.registerReports(mux)
}

// Finding is something about a secret worth acting on.
type Finding struct {
	// Kind is expired, expiring, unused, stale, shared, reused, weak or
	// broad.
	Kind  string `json:"kind"`
	Level string `json:"level"` // info, warning or critical
	Text  string `json:"text"`
}

// Secret is one inventory entry: metadata, never a value.
type Secret struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	SourceLabel string `json:"sourceLabel"`
	Ref         string `json:"ref"`
	Name        string `json:"name"`
	WorkspaceID string `json:"workspaceId"`
	Backend     string `json:"backend"`
	Detail      string `json:"detail"`
	// Reference: the value lives in a backend; Detail is its address.
	Reference bool `json:"reference"`
	// Managed: Core created the value there, or administrators let it change
	// it. Without that it only reads it.
	Managed     bool   `json:"managed"`
	Owner       string `json:"owner"`
	Purpose     string `json:"purpose"`
	Sensitivity string `json:"sensitivity"`
	// OwnerKind is user, group, project, host_group (a server tag) or
	// tenant, with its ID in OwnerRef; empty when Owner is only text.
	OwnerKind string `json:"ownerKind"`
	OwnerRef  string `json:"ownerRef"`
	// Production: the settings can ask for a second administrator for
	// these only.
	Production bool `json:"production"`
	// ExpiresAt is the earlier of the source's own expiry and ExpiresOn,
	// which a person set.
	ExpiresAt  *time.Time `json:"expiresAt"`
	ExpiresOn  *time.Time `json:"expiresOn"`
	CreatedAt  *time.Time `json:"createdAt"`
	ChangedAt  *time.Time `json:"changedAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	FirstSeen  time.Time  `json:"firstSeen"`
	SeenAt     time.Time  `json:"seenAt"`
	Gone       bool       `json:"gone"`
	Version    int        `json:"version"`
	Uses       int        `json:"uses"`
	Servers    int        `json:"servers"`
	// Tracked: the usage map covers this source, so no uses means none.
	Tracked   bool      `json:"tracked"`
	CanReveal bool      `json:"canReveal"`
	CanRotate bool      `json:"canRotate"`
	CanDelete bool      `json:"canDelete"`
	Findings  []Finding `json:"findings"`

	reused []string
	weak   string
	broad  []string
}

// Inventory is the Secrets page's list.
type Inventory struct {
	Items     []Secret   `json:"items"`
	ScannedAt *time.Time `json:"scannedAt"`
	// Sources are the labels of the sources in the list.
	Sources map[string]string `json:"sources"`
}

const secretColumns = `s.id::text,s.source,s.ref,s.name,s.workspace_id,s.backend,s.detail,s.reference,s.owner,s.purpose,s.sensitivity,s.expires_on,s.source_expires_at,
 s.created_at,s.changed_at,s.last_used_at,s.first_seen,s.seen_at,s.gone_at IS NOT NULL,s.version,
 (SELECT count(*) FROM secret_usages u WHERE u.secret_id=s.id),(SELECT count(DISTINCT u.server_id) FROM secret_usages u WHERE u.secret_id=s.id AND u.server_id<>''),
 COALESCE((SELECT min(f.weak) FROM secret_fingerprints f WHERE f.secret_id=s.id AND f.weak<>''),''),
 COALESCE((SELECT array_agg(DISTINCT CASE WHEN o.source<>'shared' OR o.reference THEN '-' WHEN o.production THEN 'p' ELSE 's' END||o.name) FROM secret_fingerprints f JOIN secret_fingerprints g ON g.fingerprint=f.fingerprint AND g.secret_id<>f.secret_id
  JOIN secret_inventory o ON o.id=g.secret_id AND o.gone_at IS NULL WHERE f.secret_id=s.id),'{}'),
 s.owner_kind,s.owner_ref,s.production,s.broad||ARRAY(SELECT g.principal_name||' may '||CASE WHEN 'bind'=ANY(g.rights) THEN 'bind' ELSE 'use' END||' it anywhere, with no end' FROM secret_access_grants g
  WHERE g.secret_id=s.id AND g.state='active' AND g.principal_kind='group' AND g.applies_kind='any' AND g.expires_at IS NULL AND g.rights&&ARRAY['use','bind'] ORDER BY 1),
 s.reference AND s.kept<>''`

func scanSecret(ctx context.Context, row pgx.Row, s Settings, now time.Time) (Secret, error) {
	var x Secret
	var own *time.Time
	if err := row.Scan(&x.ID, &x.Source, &x.Ref, &x.Name, &x.WorkspaceID, &x.Backend, &x.Detail, &x.Reference, &x.Owner, &x.Purpose, &x.Sensitivity, &x.ExpiresOn, &own,
		&x.CreatedAt, &x.ChangedAt, &x.LastUsedAt, &x.FirstSeen, &x.SeenAt, &x.Gone, &x.Version, &x.Uses, &x.Servers, &x.weak, &x.reused,
		&x.OwnerKind, &x.OwnerRef, &x.Production, &x.broad, &x.Managed); err != nil {
		return x, err
	}
	x.SourceLabel, x.Tracked = sourceLabel(x.Source), trackedSource(x.Source)
	x.ExpiresAt = x.ExpiresOn
	if own != nil && (x.ExpiresAt == nil || own.Before(*x.ExpiresAt)) {
		x.ExpiresAt = own
	}
	plain := x.Source == SourceShared && !x.Reference && !x.Gone
	x.CanReveal, x.CanDelete = plain, x.Source == SourceShared && !x.Gone
	x.CanRotate = canRotate(x)
	x.reused = reusedNames(ctx, x, s)
	x.Findings = findings(x, s, now)
	return x, nil
}

// mayAlone says whether whoever asks could reveal a secret Core holds
// without anybody else's agreement.
func mayAlone(ctx context.Context, s Settings, production bool) bool {
	return !s.SecondApprover && !(production && s.ProductionApprover) && platform.ContextUser(ctx).Role == "admin" && notOwn(ctx) == ""
}

// reusedNames words the secrets with the same value as x, each marked p or
// s for a production or other secret Core could reveal, and - for the rest.
// That two values are equal says something about both, so a name is told
// only to an administrator who could reveal both alone, and nobody else
// hears of it: how many there are would say it of a secret they may not
// reveal.
func reusedNames(ctx context.Context, x Secret, s Settings) []string {
	may := x.CanReveal && mayAlone(ctx, s, x.Production)
	names := []string{}
	for _, n := range x.reused {
		if may && n[0] != '-' && mayAlone(ctx, s, n[0] == 'p') {
			names = append(names, n[1:])
		}
	}
	slices.Sort(names)
	if more := len(names) - 3; more > 0 {
		names = []string{strings.Join(names[:3], ", ") + fmt.Sprintf(" and %d more", more)}
	}
	return names
}
func latest(ts ...*time.Time) *time.Time {
	var out *time.Time
	for _, t := range ts {
		if t != nil && (out == nil || t.After(*out)) {
			out = t
		}
	}
	return out
}

func days(d time.Duration) int { return int(d.Hours() / 24) }

// findings judges one secret against the settings.
func findings(x Secret, s Settings, now time.Time) []Finding {
	out := []Finding{}
	if x.Gone {
		return out
	}
	add := func(kind, level, text string) { out = append(out, Finding{kind, level, text}) }
	if x.ExpiresAt != nil {
		switch left := x.ExpiresAt.Sub(now); {
		case left <= 0:
			add("expired", "critical", "Expired")
		case left <= time.Duration(s.ExpiringDays)*24*time.Hour:
			add("expiring", "warning", fmt.Sprintf("Expires in %d days", days(left)))
		}
	}
	if x.weak != "" {
		add("weak", "warning", x.weak)
	}
	if len(x.reused) > 0 {
		add("reused", "warning", "Same value as "+strings.Join(x.reused, ", "))
	}
	if len(x.broad) > 0 {
		more := ""
		if len(x.broad) > 3 {
			x.broad, more = x.broad[:3], fmt.Sprintf(". %d more", len(x.broad)-3)
		}
		add("broad", "info", strings.Join(x.broad, ". ")+more)
	}
	if x.Uses > s.MaxConsumers {
		add("shared", "warning", fmt.Sprintf("Used by %d consumers", x.Uses))
	}
	// Age counts from the last change Core knows of, or from when it first
	// saw the secret; it never claims more than it saw.
	if since := latest(x.ChangedAt, x.CreatedAt); since == nil || now.Sub(*since) >= time.Duration(s.StaleDays)*24*time.Hour {
		if since == nil {
			since = &x.FirstSeen
		}
		if age := now.Sub(*since); age >= time.Duration(s.StaleDays)*24*time.Hour {
			add("stale", "warning", fmt.Sprintf("Not changed for %d days", days(age)))
		}
	}
	if x.Uses == 0 && (x.Tracked || x.LastUsedAt != nil) {
		since := latest(x.LastUsedAt, x.CreatedAt, x.ChangedAt)
		if since == nil {
			since = &x.FirstSeen
		}
		if age := now.Sub(*since); age >= time.Duration(s.UnusedDays)*24*time.Hour {
			add("unused", "info", fmt.Sprintf("Nothing used it for %d days", days(age)))
		}
	}
	return out
}

// Inventory reads the list; gone includes secrets that no longer exist.
func (m *Module) Inventory(ctx context.Context, gone bool) (Inventory, error) {
	out := Inventory{Items: []Secret{}, Sources: map[string]string{}}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT `+secretColumns+` FROM secret_inventory s WHERE $1 OR s.gone_at IS NULL ORDER BY lower(s.name),s.source,s.id`, gone)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	now := m.now()
	for rows.Next() {
		x, err := scanSecret(ctx, rows, s, now)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, x)
		out.Sources[x.Source] = x.SourceLabel
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	err = m.DB.QueryRow(ctx, `SELECT max(seen_at) FROM secret_inventory`).Scan(&out.ScannedAt)
	return out, err
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out, err := m.Inventory(r.Context(), r.URL.Query().Get("gone") == "true")
	if err != nil {
		platform.Error(w, 500, "Could not load secrets")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) one(ctx context.Context, id string) (Secret, error) {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return Secret{}, err
	}
	return scanSecret(ctx, m.DB.QueryRow(ctx, `SELECT `+secretColumns+` FROM secret_inventory s WHERE s.id::text=$1`, id), s, m.now())
}

// load reads the secret a request names, or answers it.
func (m *Module) load(w http.ResponseWriter, r *http.Request) (Secret, bool) {
	x, err := m.one(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Secret not found")
		return x, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the secret")
		return x, false
	}
	return x, true
}

// Detail is one secret with what uses it and its latest requests.
type Detail struct {
	Secret   Secret    `json:"secret"`
	Usages   []Usage   `json:"usages"`
	Requests []Request `json:"requests"`
	// SecondApprover and HideSeconds are the settings a reveal follows.
	SecondApprover bool `json:"secondApprover"`
	HideSeconds    int  `json:"hideSeconds"`
	// BreakGlass: it may be revealed at once in an emergency.
	BreakGlass bool `json:"breakGlass"`
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	admin := platform.CurrentUser(r).Role == "admin"
	if admin && !reader(w, r) {
		return
	}
	if !admin {
		if _, ok := m.holder(w, r, "manage"); !ok {
			return
		}
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if !admin {
		// It names other secrets.
		x.Findings = slices.DeleteFunc(x.Findings, func(f Finding) bool { return f.Kind == "reused" })
	}
	out := Detail{Secret: x}
	s, err := m.settings(ctx, m.DB)
	if err == nil {
		out.SecondApprover, out.HideSeconds, out.BreakGlass = s.needsSecond(x), s.HideSeconds, s.BreakGlass && s.needsSecond(x)
		out.Usages, err = m.usagesOf(ctx, m.DB, x.ID)
	}
	out.Requests = []Request{}
	if err == nil && admin {
		out.Requests, err = m.requests(ctx, x.ID, platform.CurrentUser(r).ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the secret")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) scanNow(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	if err := m.Scan(r.Context()); err != nil {
		platform.Error(w, 500, "The scan did not finish: a source could not be read. The last inventory is kept.")
		return
	}
	platform.Audit(m.DB, r, "secret.scan", "inventory", "success")
	m.list(w, r)
}

// Edge is one line of the usage map.
type Edge struct {
	SecretID   string `json:"secretId"`
	SecretName string `json:"secretName"`
	Source     string `json:"source"`
	Usage      Usage  `json:"usage"`
}

func (m *Module) usageMap(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT s.id::text,s.name,s.source,u.kind,u.ref,u.name,u.server_id,COALESCE(e.name,''),u.detail
 FROM secret_usages u JOIN secret_inventory s ON s.id=u.secret_id AND s.gone_at IS NULL LEFT JOIN environments e ON e.id::text=u.server_id
 WHERE ($1='' OR u.server_id=$1) ORDER BY lower(s.name),s.id,u.kind,lower(u.name),u.ref`, r.URL.Query().Get("server"))
	if err != nil {
		platform.Error(w, 500, "Could not load the usage map")
		return
	}
	defer rows.Close()
	out := []Edge{}
	for rows.Next() {
		var e Edge
		if rows.Scan(&e.SecretID, &e.SecretName, &e.Source, &e.Usage.Kind, &e.Usage.Ref, &e.Usage.Name, &e.Usage.ServerID, &e.Usage.Server, &e.Usage.Detail) != nil {
			platform.Error(w, 500, "Could not load the usage map")
			return
		}
		e.Usage.Redeploy = copies(e.Usage.Kind)
		out = append(out, e)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the usage map")
		return
	}
	platform.JSON(w, 200, out)
}

// UpdateInput is what people record about a secret. With OwnerKind set,
// OwnerRef says who and Owner is their name. Reason is needed to take the
// production mark off.
type UpdateInput struct {
	Owner       string     `json:"owner"`
	OwnerKind   string     `json:"ownerKind"`
	OwnerRef    string     `json:"ownerRef"`
	Purpose     string     `json:"purpose"`
	Sensitivity string     `json:"sensitivity"`
	Production  bool       `json:"production"`
	ExpiresOn   *time.Time `json:"expiresOn"`
	Version     int        `json:"version"`
	Reason      string     `json:"reason,omitempty"`
}

func (in *UpdateInput) check() error {
	in.Owner, in.Purpose = strings.TrimSpace(in.Owner), strings.TrimSpace(in.Purpose)
	in.Sensitivity = or(in.Sensitivity, "normal")
	switch {
	case len(in.Owner) > 100 || len(in.Purpose) > 500 || strings.ContainsAny(in.Owner, "\r\n\x00") || strings.ContainsRune(in.Purpose, 0):
		return errors.New("An owner is at most 100 characters and a purpose at most 500")
	case !slices.Contains([]string{"low", "normal", "high", "critical"}, in.Sensitivity):
		return errors.New("Sensitivity is low, normal, high or critical")
	}
	return nil
}

// checkOwner names the owner an input refers to.
func (m *Module) checkOwner(ctx context.Context, in *UpdateInput) error {
	if in.OwnerKind == "" {
		in.OwnerRef = ""
		return nil
	}
	if !slices.Contains([]string{"user", "group", "project", "host_group", "tenant"}, in.OwnerKind) || in.OwnerRef == auth.EveryoneID {
		return errors.New("A secret belongs to a person, a group, a project, a host group or a tenant")
	}
	name, ok := m.choice(ctx, in.OwnerKind, in.OwnerRef)
	if !ok {
		return errors.New("Choose an existing owner")
	}
	in.Owner = name
	if len(name) > 100 {
		in.Owner = strings.ToValidUTF8(name[:100], "")
	}
	return nil
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	admin, ok := m.holder(w, r, "manage")
	if !ok {
		return
	}
	var in UpdateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	before, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	err := in.check()
	switch {
	case err != nil:
	case !admin && (in.Production != before.Production || in.OwnerKind != before.OwnerKind || in.OwnerRef != before.OwnerRef || in.Owner != before.Owner):
		platform.Error(w, 403, "Only administrators change a secret's owner and the production mark")
		return
	case in.OwnerKind != before.OwnerKind || in.OwnerRef != before.OwnerRef:
		err = m.checkOwner(ctx, &in)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Where production secrets need a second administrator, one alone
	// could take the mark off first. That needs the second one too.
	unmark, reason := false, ""
	if before.Production && !in.Production {
		s, err := m.settings(ctx, m.DB)
		if err != nil {
			platform.Error(w, 500, "Could not save the secret's details")
			return
		}
		if unmark = strictness(s) > 0; unmark {
			if reason, err = checkReason(in.Reason); err != nil {
				platform.Error(w, 400, err.Error())
				return
			}
			if !m.stepUp(w, r) {
				return
			}
			in.Production = true
		}
	}
	in.Reason = ""
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE secret_inventory SET owner=$2,purpose=$3,sensitivity=$4,expires_on=$5,version=version+1,updated_at=now(),updated_by=$6,owner_kind=$8,owner_ref=$9,production=$10 WHERE id::text=$1 AND version=$7`,
			before.ID, in.Owner, in.Purpose, in.Sensitivity, in.ExpiresOn, u.Username, in.Version, in.OwnerKind, in.OwnerRef, in.Production)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errConflict
		}
		return platform.AuditTx(ctx, tx, r, "secret.update", before.Source+"/"+before.Name, "success",
			UpdateInput{Owner: before.Owner, OwnerKind: before.OwnerKind, OwnerRef: before.OwnerRef, Purpose: before.Purpose, Sensitivity: before.Sensitivity, Production: before.Production, ExpiresOn: before.ExpiresOn, Version: before.Version}, in)
	})
	switch {
	case errors.Is(err, errConflict):
		platform.Error(w, 409, "This secret changed since you opened it. Reload it and try again.")
		return
	case err != nil:
		platform.Error(w, 500, "Could not save the secret's details")
		return
	}
	status := 200
	if unmark {
		waits, err := m.askUnmark(ctx, r, before, reason)
		if errors.Is(err, errPending) {
			platform.Error(w, 409, err.Error())
			return
		}
		if errors.Is(err, errNobody) {
			notAsked(w, err)
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not ask for approval. The secret stays marked as production.")
			return
		}
		if waits {
			status = 202
		}
	}
	if x, ok := m.load(w, r); ok {
		if !admin {
			x.Findings = slices.DeleteFunc(x.Findings, func(f Finding) bool { return f.Kind == "reused" })
		}
		platform.JSON(w, status, x)
	}
}

// askUnmark asks another administrator to agree that a secret is not
// production. With nobody else to ask it is done, and everybody is told.
func (m *Module) askUnmark(ctx context.Context, r *http.Request, x Secret, reason string) (waits bool, err error) {
	u := platform.CurrentUser(r)
	var asked bool
	if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND kind='person' AND status='active' AND id::text<>$1),
 EXISTS(SELECT 1 FROM secret_requests WHERE secret_id::text=$2 AND kind='production' AND state='waiting' AND created_at>$3)`, u.ID, x.ID, m.now().Add(-accessWait)).Scan(&waits, &asked); err != nil {
		return false, err
	}
	resource := x.Source + "/" + x.Name
	if asked {
		return false, errPending
	}
	if waits {
		return true, m.ask(ctx, r, x, platform.ID(), "production", reason, "The secret "+x.Name+" is not production", "One administrator alone may then reveal it, unless every reveal needs a second one.", "secret.production.request", resource, "")
	}
	return false, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE secret_inventory SET production=false,version=version+1 WHERE id::text=$1`, x.ID); err != nil {
			return err
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.production.unapproved", resource, "success", nil, map[string]any{"reason": reason}); err != nil {
			return err
		}
		return tellAdmins(ctx, tx, "The secret "+x.Name+" is no longer marked as production", u.Username+" took the mark off without an approval, because there was no other active administrator. Reason: "+reason, "#Secrets?secret="+x.ID)
	})
}

// unmarkProduction takes the mark off once another administrator agreed.
func (m *Module) unmarkProduction(ctx context.Context, a approvals.Approval, secret, username string) {
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `UPDATE secret_inventory SET production=false,version=version+1 WHERE id::text=$1 RETURNING source||'/'||name`, secret).Scan(&name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE secret_requests SET state='done',done_at=now() WHERE id::text=$1`, a.RunID); err != nil {
			return err
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: username, Action: "secret.production", Resource: name, Outcome: "success", Category: "change", Details: map[string]any{"production": false, "approver": a.Responder}})
	})
}

// CreateInput is a new secret for Shared Configuration, given or
// generated. Store is core, or backend to keep the value at Path
// (<mount>/<path>#<key>) in the default OpenBao or Vault backend.
type CreateInput struct {
	Name        string     `json:"name"`
	Value       string     `json:"value"`
	Generate    bool       `json:"generate"`
	Length      int        `json:"length"`
	Owner       string     `json:"owner"`
	OwnerKind   string     `json:"ownerKind"`
	OwnerRef    string     `json:"ownerRef"`
	Purpose     string     `json:"purpose"`
	Sensitivity string     `json:"sensitivity"`
	Production  bool       `json:"production"`
	ExpiresOn   *time.Time `json:"expiresOn"`
	Store       string     `json:"store,omitempty"`
	Path        string     `json:"path,omitempty"`
	// Backend is as in StoreInput.
	Backend string `json:"backend,omitempty"`
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	meta := UpdateInput{Owner: in.Owner, OwnerKind: in.OwnerKind, OwnerRef: in.OwnerRef, Purpose: in.Purpose, Sensitivity: in.Sensitivity, Production: in.Production, ExpiresOn: in.ExpiresOn}
	err := meta.check()
	if err == nil {
		err = m.checkOwner(r.Context(), &meta)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Value, err = pick(in.Value, in.Generate, in.Length); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	kept := ""
	switch in.Store {
	case "", "core":
		err = sharedvalues.StoreSecret(ctx, m.DB, m.Vault, in.Name, in.Value, u.Username, false)
	case "backend":
		if !m.stepUp(w, r) {
			return
		}
		ref, perr := m.parsePath(ctx, in.Backend, in.Path)
		if perr != nil {
			platform.Error(w, 400, perr.Error())
			return
		}
		_, t, perr := m.refStore(ctx, ref)
		if perr != nil {
			platform.Error(w, 400, perr.Error())
			return
		}
		// Not the words of a new value: agreeing to one is not agreeing to
		// the other.
		if _, ok := m.backendAgreed(w, r, "the new secret "+in.Name+" as "+ref.String()+" in "+t.place(), ""); !ok {
			return
		}
		err = m.createKept(ctx, in.Name, ref, t, in.Value, u.Username)
		t.Reference = ref.String()
		kept = t.kept()
	default:
		err = errors.New("A secret is kept in core or in the backend")
	}
	if err != nil {
		if errors.Is(err, sharedvalues.ErrExists) {
			platform.Error(w, 409, "A Shared Configuration value has this name already")
			return
		}
		platform.Error(w, 400, err.Error())
		return
	}
	id, err := m.refresh(ctx, in.Name)
	if err == nil {
		_, err = m.DB.Exec(ctx, `UPDATE secret_inventory SET owner=$2,purpose=$3,sensitivity=$4,expires_on=$5,created_at=now(),updated_at=now(),updated_by=$6,owner_kind=$7,owner_ref=$8,production=production OR $9,kept=$10 WHERE id::text=$1`,
			id, meta.Owner, meta.Purpose, meta.Sensitivity, meta.ExpiresOn, platform.CurrentUser(r).Username, meta.OwnerKind, meta.OwnerRef, meta.Production, kept)
	}
	var x Secret
	if err == nil {
		x, err = m.one(ctx, id)
	}
	if err != nil {
		platform.Error(w, 500, "The secret was saved, but the inventory was not updated. Scan again.")
		return
	}
	platform.Audit(m.DB, r, "secret.create", SourceShared+"/"+in.Name, "success")
	platform.JSON(w, 201, x)
}

// refresh reads one Shared Configuration secret into the inventory again.
func (m *Module) refresh(ctx context.Context, name string) (string, error) {
	ctx = tenant.AsPlatform(ctx)
	_, tenanted, err := m.columns(ctx)
	if err != nil {
		return "", err
	}
	list, err := m.readShared(ctx, tenanted["stack_values"])
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(f found) bool { return f.ref == name })
	if i < 0 {
		return "", errors.New("the value is gone")
	}
	var id string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		id, err = m.store(ctx, tx, list[i], m.now())
		return err
	})
	return id, err
}

// Impact is what changing, rotating or deleting a secret touches.
type Impact struct {
	Usages []Usage `json:"usages"`
	// Redeploy counts the consumers that keep a copy of the value until
	// they are deployed again; Live the ones that read it on every run.
	Redeploy int `json:"redeploy"`
	Live     int `json:"live"`
	// Fresh is false when a new scan did not finish and this is what the
	// last one saw.
	Fresh     bool      `json:"fresh"`
	ScannedAt time.Time `json:"scannedAt"`
}

// Impact scans again and lists what uses a secret.
func (m *Module) Impact(ctx context.Context, id string) (Impact, error) {
	scanCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return m.lastImpact(ctx, id, m.Scan(scanCtx) == nil)
}

// lastImpact is what the last scan saw.
func (m *Module) lastImpact(ctx context.Context, id string, fresh bool) (Impact, error) {
	out := Impact{Fresh: fresh}
	var err error
	if out.Usages, err = m.usagesOf(ctx, m.DB, id); err != nil {
		return out, err
	}
	for _, u := range out.Usages {
		if u.Redeploy {
			out.Redeploy++
		} else {
			out.Live++
		}
	}
	return out, m.DB.QueryRow(ctx, `SELECT seen_at FROM secret_inventory WHERE id::text=$1`, id).Scan(&out.ScannedAt)
}

func (m *Module) impact(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	// A scan opens every secret there is and writes the inventory. That is
	// an administrator's own to start, not an AI client's or a raised
	// role's: they get what the last one saw.
	see := m.Impact
	if notOwn(r.Context()) != "" {
		see = func(ctx context.Context, id string) (Impact, error) { return m.lastImpact(ctx, id, false) }
	}
	out, err := see(r.Context(), x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not work out what uses this secret")
		return
	}
	platform.JSON(w, 200, out)
}

// InUse refuses deleting a Shared Configuration value something uses, for
// the pages that delete one without going through this module.
func (m *Module) InUse(ctx context.Context, name string) error {
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM secret_inventory WHERE source='shared' AND ref=$1`, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// Made since the last scan, or a visible variable, which the
		// inventory does not cover.
		if id, err = m.refresh(ctx, name); err != nil {
			return nil
		}
	}
	if err != nil {
		return errors.New("Could not check what uses this value")
	}
	if rotating, err := m.rotating(ctx, m.DB, id); err != nil || rotating {
		return errors.New("This value is being rotated. Finish or settle the rotation under Secrets first.")
	}
	impact, err := m.Impact(ctx, id)
	if err != nil {
		return errors.New("Could not check what uses this value")
	}
	if len(impact.Usages) == 0 {
		return nil
	}
	names := []string{}
	for _, u := range impact.Usages {
		names = append(names, u.Name)
	}
	sort.Strings(names)
	names = slices.Compact(names)
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("%d more", len(names)-3))
	}
	return errors.New("Still used by " + strings.Join(names, ", ") + ". Remove it there first, or ask for a forced delete under Secrets.")
}

// CheckAlerts raises and resolves secret_expiring, secret_stale and
// secret_unused. Expiry is one alert per secret; the other two are one
// alert for all, so a first scan cannot flood the Alerters.
func (m *Module) CheckAlerts(ctx context.Context) error {
	if m.Raise == nil || m.Resolve == nil {
		return nil
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return err
	}
	inv, err := m.Inventory(ctx, true)
	if err != nil {
		return err
	}
	names := map[string][]string{}
	for _, x := range inv.Items {
		key, expiry := alerts.SecretExpiring+":"+x.ID, (*Finding)(nil)
		for i, f := range x.Findings {
			switch f.Kind {
			case "expired", "expiring":
				expiry = &x.Findings[i]
			case "stale", "unused":
				names[f.Kind] = append(names[f.Kind], x.Name)
			}
		}
		if expiry != nil && s.Alerts {
			err = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.SecretExpiring, Level: expiry.Level, ResourceKind: "secret", ResourceID: x.ID, ResourceName: x.Name,
				Title: "Secret " + x.Name + ": " + strings.ToLower(expiry.Text[:1]) + expiry.Text[1:], Message: x.SourceLabel + ". Rotate it, or change its expiry under Secrets."})
		} else {
			err = m.Resolve(ctx, key, "The secret no longer expires soon")
		}
		if err != nil {
			return err
		}
	}
	for _, a := range []struct{ kind, typ, title, message string }{
		{"stale", alerts.SecretStale, "not changed for %d days", "Rotate them under Secrets."},
		{"unused", alerts.SecretUnused, "not used for %d days", "Delete the ones nothing needs under Secrets."},
	} {
		list := names[a.kind]
		if len(list) == 0 || !s.Alerts {
			if err := m.Resolve(ctx, a.typ, "No secret is "+a.kind); err != nil {
				return err
			}
			continue
		}
		limit := s.StaleDays
		if a.kind == "unused" {
			limit = s.UnusedDays
		}
		count := "1 secret"
		if len(list) > 1 {
			count = fmt.Sprintf("%d secrets", len(list))
		}
		shown := list
		more := ""
		if len(shown) > 10 {
			shown, more = shown[:10], fmt.Sprintf(" and %d more", len(list)-10)
		}
		if err := m.Raise(ctx, alerts.Event{Key: a.typ, Type: a.typ, Level: "warning", Title: count + " " + fmt.Sprintf(a.title, limit), Message: strings.Join(shown, ", ") + more + ". " + a.message}); err != nil {
			return err
		}
	}
	return nil
}
