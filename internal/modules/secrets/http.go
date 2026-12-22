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
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

var _ = platform.AuditSecrets("POST /api/secrets", "value")

// Register adds the module's routes. All of them are for administrators;
// none answers with a secret's value but reveal and reveal/open.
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
}

// Finding is something about a secret worth acting on.
type Finding struct {
	// Kind is expired, expiring, unused, stale, shared, reused or weak.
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
	Reference   bool   `json:"reference"`
	Owner       string `json:"owner"`
	Purpose     string `json:"purpose"`
	Sensitivity string `json:"sensitivity"`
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
	CanDelete bool      `json:"canDelete"`
	Findings  []Finding `json:"findings"`

	reused []string
	weak   string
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
 COALESCE((SELECT array_agg(DISTINCT o.name ORDER BY o.name) FROM secret_fingerprints f JOIN secret_fingerprints g ON g.fingerprint=f.fingerprint AND g.secret_id<>f.secret_id
  JOIN secret_inventory o ON o.id=g.secret_id AND o.gone_at IS NULL WHERE f.secret_id=s.id),'{}')`

func scanSecret(row pgx.Row, s Settings, now time.Time) (Secret, error) {
	var x Secret
	var own *time.Time
	if err := row.Scan(&x.ID, &x.Source, &x.Ref, &x.Name, &x.WorkspaceID, &x.Backend, &x.Detail, &x.Reference, &x.Owner, &x.Purpose, &x.Sensitivity, &x.ExpiresOn, &own,
		&x.CreatedAt, &x.ChangedAt, &x.LastUsedAt, &x.FirstSeen, &x.SeenAt, &x.Gone, &x.Version, &x.Uses, &x.Servers, &x.weak, &x.reused); err != nil {
		return x, err
	}
	x.SourceLabel, x.Tracked = sourceLabel(x.Source), trackedSource(x.Source)
	x.ExpiresAt = x.ExpiresOn
	if own != nil && (x.ExpiresAt == nil || own.Before(*x.ExpiresAt)) {
		x.ExpiresAt = own
	}
	plain := x.Source == SourceShared && !x.Reference && !x.Gone
	x.CanReveal, x.CanDelete = plain, x.Source == SourceShared && !x.Gone
	x.Findings = findings(x, s, now)
	return x, nil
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
		names := x.reused
		more := ""
		if len(names) > 3 {
			names, more = names[:3], fmt.Sprintf(" and %d more", len(x.reused)-3)
		}
		add("reused", "warning", "Same value as "+strings.Join(names, ", ")+more)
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
		x, err := scanSecret(rows, s, now)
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
	if !platform.RequireRole(w, r, "admin") {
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
	return scanSecret(m.DB.QueryRow(ctx, `SELECT `+secretColumns+` FROM secret_inventory s WHERE s.id::text=$1`, id), s, m.now())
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
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := Detail{Secret: x}
	s, err := m.settings(ctx, m.DB)
	if err == nil {
		out.SecondApprover, out.HideSeconds = s.SecondApprover, s.HideSeconds
		out.Usages, err = m.usagesOf(ctx, m.DB, x.ID)
	}
	if err == nil {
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
	if !platform.RequireRole(w, r, "admin") {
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

// UpdateInput is what people record about a secret.
type UpdateInput struct {
	Owner       string     `json:"owner"`
	Purpose     string     `json:"purpose"`
	Sensitivity string     `json:"sensitivity"`
	ExpiresOn   *time.Time `json:"expiresOn"`
	Version     int        `json:"version"`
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

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in UpdateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	before, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE secret_inventory SET owner=$2,purpose=$3,sensitivity=$4,expires_on=$5,version=version+1,updated_at=now(),updated_by=$6 WHERE id::text=$1 AND version=$7`,
			before.ID, in.Owner, in.Purpose, in.Sensitivity, in.ExpiresOn, platform.CurrentUser(r).Username, in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errConflict
		}
		return platform.AuditTx(ctx, tx, r, "secret.update", before.Source+"/"+before.Name, "success",
			UpdateInput{before.Owner, before.Purpose, before.Sensitivity, before.ExpiresOn, before.Version}, in)
	})
	switch {
	case errors.Is(err, errConflict):
		platform.Error(w, 409, "This secret changed since you opened it. Reload it and try again.")
		return
	case err != nil:
		platform.Error(w, 500, "Could not save the secret's details")
		return
	}
	if x, ok := m.load(w, r); ok {
		platform.JSON(w, 200, x)
	}
}

// CreateInput is a new secret for Shared Configuration, given or
// generated.
type CreateInput struct {
	Name        string     `json:"name"`
	Value       string     `json:"value"`
	Generate    bool       `json:"generate"`
	Length      int        `json:"length"`
	Owner       string     `json:"owner"`
	Purpose     string     `json:"purpose"`
	Sensitivity string     `json:"sensitivity"`
	ExpiresOn   *time.Time `json:"expiresOn"`
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	meta := UpdateInput{Owner: in.Owner, Purpose: in.Purpose, Sensitivity: in.Sensitivity, ExpiresOn: in.ExpiresOn}
	if err := meta.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Generate {
		if in.Length == 0 {
			in.Length = 32
		}
		if in.Length < 16 || in.Length > 256 {
			platform.Error(w, 400, "Generate 16 to 256 characters")
			return
		}
		in.Value = generate(in.Length)
	}
	if in.Value == "" {
		platform.Error(w, 400, "Give a value, or have one generated")
		return
	}
	ctx := r.Context()
	if err := sharedvalues.StoreSecret(ctx, m.DB, m.Vault, in.Name, in.Value, platform.CurrentUser(r).Username, false); err != nil {
		if errors.Is(err, sharedvalues.ErrExists) {
			platform.Error(w, 409, "A Shared Configuration value has this name already")
			return
		}
		platform.Error(w, 400, err.Error())
		return
	}
	id, err := m.refresh(ctx, in.Name)
	if err == nil {
		_, err = m.DB.Exec(ctx, `UPDATE secret_inventory SET owner=$2,purpose=$3,sensitivity=$4,expires_on=$5,created_at=now(),updated_at=now(),updated_by=$6 WHERE id::text=$1`,
			id, meta.Owner, meta.Purpose, meta.Sensitivity, meta.ExpiresOn, platform.CurrentUser(r).Username)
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
	if !platform.RequireRole(w, r, "admin") {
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
