package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
	_ "wemanageit/internal/telemetry/sources/all"
)

// Datasource is a data source as the API shows it: credentials only as
// has-flags.
type Datasource struct {
	ID               string               `json:"id"`
	UID              string               `json:"uid"`
	Kind             string               `json:"kind"`
	Name             string               `json:"name"`
	URL              string               `json:"url"`
	Settings         map[string]any       `json:"settings"`
	Secrets          map[string]bool      `json:"secrets"`
	AllowPrivate     bool                 `json:"allowPrivate"`
	ViaAgent         string               `json:"viaAgent"`
	IsDefault        bool                 `json:"isDefault"`
	WorkspaceID      string               `json:"workspaceId"`
	PluginID         string               `json:"pluginId"`
	PluginConnection string               `json:"pluginConnection"`
	Groups           []string             `json:"groups"`
	Users            []string             `json:"users"`
	Health           Health               `json:"health"`
	Provisioned      string               `json:"provisionedFrom"`
	Builtin          bool                 `json:"builtin"`
	QueryLanguage    string               `json:"queryLanguage"`
	Capabilities     sources.Capabilities `json:"capabilities"`
	Version          int                  `json:"version"`
	CanEdit          bool                 `json:"canEdit"`
}

// Health is the last health check.
type Health struct {
	OK       *bool      `json:"ok"`
	Error    string     `json:"error"`
	At       *time.Time `json:"at"`
	Failures int        `json:"failures"`
}

// DatasourceInput creates or replaces a data source. An empty secret value
// keeps the stored one; null removes it.
type DatasourceInput struct {
	Name             string             `json:"name"`
	Kind             string             `json:"kind"`
	URL              string             `json:"url"`
	Settings         map[string]any     `json:"settings"`
	Secrets          map[string]*string `json:"secrets"`
	AllowPrivate     bool               `json:"allowPrivate"`
	ViaAgent         string             `json:"viaAgent"`
	IsDefault        bool               `json:"isDefault"`
	WorkspaceID      string             `json:"workspaceId"`
	PluginID         string             `json:"pluginId"`
	PluginConnection string             `json:"pluginConnection"`
	Groups           []string           `json:"groups"`
	Users            []string           `json:"users"`
	Version          int                `json:"version"`
}

const sealPurpose = "observability.datasource"

var nameRe = regexp.MustCompile(`^[\pL\pN][\pL\pN _.()/-]{0,79}$`)

func builtinDatasources() []Datasource {
	var out []Datasource
	for _, uid := range []string{query.UIDMetrics, query.UIDLogs, query.UIDTraces, query.UIDInventory, query.UIDAnnotations} {
		k, _ := sources.Lookup(uid)
		out = append(out, Datasource{ID: uid, UID: uid, Kind: uid, Name: productName(k.Name), Builtin: true, QueryLanguage: k.QueryLanguage,
			Capabilities: k.Caps, Settings: map[string]any{}, Secrets: map[string]bool{}, IsDefault: uid == query.UIDMetrics})
	}
	return out
}

type storedSource struct {
	Datasource
	sealed map[string]string
}

func (m *Module) loadSources(ctx context.Context, where string, args ...any) ([]storedSource, error) {
	rows, err := m.DB.Query(ctx, `SELECT d.id::text, d.uid, d.kind, d.name, d.url, d.settings, d.sealed, d.allow_private, coalesce(d.via_agent::text,''), d.is_default,
		coalesce(d.workspace_id::text,''), d.plugin_id, d.plugin_connection, d.health_ok, d.health_error, d.health_at, d.health_failures, d.provisioned_from, d.version,
		coalesce((SELECT array_agg(principal_id::text) FROM obs_datasource_access a WHERE a.datasource_id=d.id AND principal_kind='group'),'{}'),
		coalesce((SELECT array_agg(principal_id::text) FROM obs_datasource_access a WHERE a.datasource_id=d.id AND principal_kind='user'),'{}')
		FROM obs_datasources d `+where+` ORDER BY d.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedSource
	for rows.Next() {
		var s storedSource
		var settings, sealed []byte
		if err := rows.Scan(&s.ID, &s.UID, &s.Kind, &s.Name, &s.URL, &settings, &sealed, &s.AllowPrivate, &s.ViaAgent, &s.IsDefault, &s.WorkspaceID,
			&s.PluginID, &s.PluginConnection, &s.Health.OK, &s.Health.Error, &s.Health.At, &s.Health.Failures, &s.Provisioned, &s.Version, &s.Groups, &s.Users); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(settings, &s.Settings)
		_ = json.Unmarshal(sealed, &s.sealed)
		if s.Settings == nil {
			s.Settings = map[string]any{}
		}
		s.Secrets = map[string]bool{}
		for k := range s.sealed {
			s.Secrets[k] = true
		}
		if k, ok := sources.Lookup(s.Kind); ok {
			s.QueryLanguage, s.Capabilities = k.QueryLanguage, k.Caps
		}
		sort.Strings(s.Groups)
		sort.Strings(s.Users)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) source(ctx context.Context, uidOrID string) (*storedSource, error) {
	list, err := m.loadSources(ctx, `WHERE d.uid=$1 OR d.id::text=$1`, uidOrID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errNotFound
	}
	return &list[0], nil
}

// canQuery reports whether the caller may query a stored source: admins
// always; otherwise the source's access list (empty means everyone with
// observability read) and its workspace.
func (m *Module) canQuery(ctx context.Context, u platform.User, s *storedSource) bool {
	if u.Role == "admin" {
		return true
	}
	if s.WorkspaceID != "" {
		var member bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2)`, s.WorkspaceID, u.ID).Scan(&member); err != nil || !member {
			return false
		}
	}
	if len(s.Groups) == 0 && len(s.Users) == 0 {
		return true
	}
	for _, id := range s.Users {
		if id == u.ID {
			return true
		}
	}
	if len(s.Groups) > 0 {
		var ok bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_group_members WHERE user_id::text=$1 AND group_id::text = ANY($2))`, u.ID, s.Groups).Scan(&ok); err == nil && ok {
			return true
		}
	}
	return false
}

// open builds (or reuses) a ready source with secrets opened.
func (m *Module) open(ctx context.Context, s *storedSource) (sources.Source, error) {
	m.mu.Lock()
	if c, ok := m.srcCache[s.ID]; ok && c.version == s.Version && s.PluginID == "" {
		m.mu.Unlock()
		return c.src, nil
	}
	m.mu.Unlock()
	secrets := map[string]string{}
	for k, v := range s.sealed {
		plain, _, err := m.Vault.OpenFor(sealPurpose+"."+k, s.ID, v)
		if err != nil {
			return nil, fmt.Errorf("the stored %s of %s cannot be opened; enter it again", k, s.Name)
		}
		secrets[k] = plain
	}
	if s.PluginID != "" {
		if err := m.pluginSecrets(ctx, s, secrets); err != nil {
			return nil, err
		}
	}
	cfg := sources.Config{UID: s.UID, Kind: s.Kind, Name: s.Name, URL: s.URL, Settings: s.Settings, Secrets: secrets,
		AllowPrivate: s.AllowPrivate, ViaAgent: s.ViaAgent}
	deps := sources.Deps{HTTP: guard.Client, Agent: m.AgentHTTP}
	if m.ShareRead != nil {
		id, uid := s.ID, s.UID
		// Files are read as the account that added the data source, as it
		// is when read (a revoked grant stops the source).
		deps.Files = func(ctx context.Context, share, path string, max int64) ([]byte, error) {
			var by string
			if err := m.DB.QueryRow(ctx, `SELECT coalesce(created_by,'') FROM obs_datasources WHERE id::text=$1`, id).Scan(&by); err != nil || by == "" {
				return nil, errors.New("the account that added this data source is not known, so its share cannot be read")
			}
			return m.ShareRead(ctx, by, share, path, "observe:"+uid, max)
		}
	}
	src, err := sources.Open(cfg, deps)
	if err != nil {
		return nil, sources.Error(err)
	}
	if s.PluginID == "" {
		m.mu.Lock()
		old, had := m.srcCache[s.ID]
		m.srcCache[s.ID] = cachedSource{s.Version, src}
		m.mu.Unlock()
		// A replaced source may hold a temporary file (SQLite); a query
		// still using it fails once and the next one opens the new copy.
		if c, ok := old.src.(io.Closer); had && ok {
			_ = c.Close()
		}
	}
	return src, nil
}

// pluginSecrets fills credential fields from a linked plugin connection at
// query time (§7.5). The value never enters obs_datasources.
func (m *Module) pluginSecrets(ctx context.Context, s *storedSource, into map[string]string) error {
	if m.PluginSecret == nil {
		return errors.New("Connection unavailable: plugin credentials need plugin API 6")
	}
	k, _ := sources.Lookup(s.Kind)
	for _, field := range k.SecretFields {
		v, err := m.PluginSecret(ctx, s.PluginID, s.PluginConnection, s.Kind, field)
		if err != nil {
			return errors.New("Connection unavailable: " + guard.Scrub(err.Error()))
		}
		if v != "" {
			into[field] = v
		}
	}
	return nil
}

func (m *Module) registerDatasources(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/datasource-kinds", m.kinds)
	mux.HandleFunc("GET /api/observe/datasources", m.listSources)
	mux.HandleFunc("POST /api/observe/datasources", m.createSource)
	mux.HandleFunc("GET /api/observe/datasources/{uid}", m.getSource)
	mux.HandleFunc("PUT /api/observe/datasources/{uid}", m.updateSource)
	mux.HandleFunc("DELETE /api/observe/datasources/{uid}", m.deleteSource)
	mux.HandleFunc("POST /api/observe/datasources/{uid}/test", m.testSource)
	mux.HandleFunc("GET /api/observe/datasources/{uid}/metadata", m.metadata)
}

func (m *Module) kinds(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, sources.Kinds())
}

func (m *Module) listSources(w http.ResponseWriter, r *http.Request) {
	list, err := m.loadSources(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Data sources could not be read")
		return
	}
	u := user(r)
	out := m.builtins(r.Context())
	for i := range list {
		if !m.canQuery(r.Context(), u, &list[i]) {
			continue
		}
		d := list[i].Datasource
		d.CanEdit = u.Role == "admin" && d.Provisioned == ""
		if u.Role != "admin" {
			d.URL, d.Groups, d.Users = "", nil, nil // where it points is the admin's business
		}
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSource(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	for _, b := range m.builtins(r.Context()) {
		if b.UID == uid {
			platform.JSON(w, 200, b)
			return
		}
	}
	s, err := m.source(r.Context(), uid)
	if err != nil || !m.canQuery(r.Context(), user(r), s) {
		platform.Error(w, 404, "Data source not found")
		return
	}
	d := s.Datasource
	d.CanEdit = isAdmin(r) && d.Provisioned == ""
	if !isAdmin(r) {
		d.URL, d.Groups, d.Users = "", nil, nil
	}
	platform.JSON(w, 200, d)
}

func (m *Module) validate(ctx context.Context, in *DatasourceInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) {
		return errors.New("name: 1–80 letters, digits, spaces and . _ - ( ) /")
	}
	k, ok := sources.Lookup(in.Kind)
	if !ok || k.Builtin {
		return fmt.Errorf("kind %q is not a data source you can add", in.Kind)
	}
	if k.URLRequired || in.URL != "" {
		if err := guard.ValidURL(in.URL); err != nil {
			return fmt.Errorf("url: %v", err)
		}
	}
	allowed := map[string]bool{}
	for _, f := range k.SecretFields {
		allowed[f] = true
	}
	for name := range in.Secrets {
		if !allowed[name] {
			return fmt.Errorf("secrets: %s is not a credential field of %s", name, k.Name)
		}
	}
	// Secret-looking values do not belong in plain settings.
	for key, v := range in.Settings {
		if s, ok := v.(string); ok && (allowed[key] || strings.HasPrefix(s, "wmi_")) {
			return fmt.Errorf("settings: %s must be sent as a secret", key)
		}
	}
	if b, _ := json.Marshal(in.Settings); len(b) > 64<<10 {
		return errors.New("settings: at most 64 KiB")
	}
	if in.PluginID != "" && !k.PluginCredentials {
		return fmt.Errorf("%s cannot use a plugin connection's credentials", k.Name)
	}
	if in.ViaAgent != "" {
		if _, err := uuid.Parse(in.ViaAgent); err != nil {
			return errors.New("viaAgent: a server ID")
		}
	}
	return nil
}

// sensitiveChange reports whether a change needs step-up: credentials,
// private network access, agent routing or a plugin link.
func sensitiveChange(old *storedSource, in DatasourceInput) bool {
	for _, v := range in.Secrets {
		if v == nil || *v != "" {
			return true
		}
	}
	if old == nil {
		return in.AllowPrivate || in.ViaAgent != "" || in.PluginID != ""
	}
	return in.AllowPrivate != old.AllowPrivate || in.ViaAgent != old.ViaAgent || in.PluginID != old.PluginID || in.PluginConnection != old.PluginConnection
}

func (m *Module) requireObsAdmin(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin")
}

func (m *Module) createSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in DatasourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.validate(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if sensitiveChange(nil, in) && !m.stepUp(w, r) {
		return
	}
	if in.PluginID != "" && !m.linkAllowed(r, in) {
		platform.Error(w, 403, "You may not use that plugin connection")
		return
	}
	id := uuid.NewString()
	sealed := map[string]string{}
	for k, v := range in.Secrets {
		if v != nil && *v != "" {
			sealed[k] = m.Vault.SealFor(sealPurpose+"."+k, id, *v)
		}
	}
	uid := slug(in.Name)
	err := pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) error {
		settings, _ := json.Marshal(nonNil(in.Settings))
		sb, _ := json.Marshal(sealed)
		if in.IsDefault {
			if _, err := tx.Exec(r.Context(), `UPDATE obs_datasources SET is_default=false`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO obs_datasources(id,uid,kind,name,url,settings,sealed,allow_private,via_agent,is_default,workspace_id,plugin_id,plugin_connection,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,'')::uuid,$10,nullif($11,'')::uuid,$12,$13,$14)`,
			id, uid, in.Kind, in.Name, in.URL, settings, sb, in.AllowPrivate, in.ViaAgent, in.IsDefault, in.WorkspaceID, in.PluginID, in.PluginConnection, user(r).Username); err != nil {
			return err
		}
		return setAccess(r.Context(), tx, id, in.Groups, in.Users)
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			platform.Error(w, 409, "A data source with that name exists")
			return
		}
		platform.Error(w, 500, "The data source could not be saved")
		return
	}
	m.audit(r, "observability.datasource.create", "datasource:"+uid, "success", sourceAudit(in, nil))
	s, _ := m.source(r.Context(), id)
	platform.JSON(w, 201, s.Datasource)
}

func sourceAudit(in DatasourceInput, old *storedSource) map[string]any {
	changed := []string{}
	for k, v := range in.Secrets {
		if v == nil {
			changed = append(changed, k+" removed")
		} else if *v != "" {
			changed = append(changed, k+" set")
		}
	}
	sort.Strings(changed)
	d := map[string]any{"kind": in.Kind, "name": in.Name, "allowPrivate": in.AllowPrivate, "viaAgent": in.ViaAgent, "credentials": changed}
	if in.PluginID != "" {
		d["pluginConnection"] = in.PluginID + "/" + in.PluginConnection
	}
	if old != nil && old.URL != in.URL {
		d["urlChanged"] = true
	}
	return d
}

func (m *Module) linkAllowed(r *http.Request, in DatasourceInput) bool {
	if m.PluginCanUse == nil || m.PluginSecret == nil {
		return false
	}
	return m.PluginCanUse(r.Context(), user(r).ID, in.PluginID, in.PluginConnection)
}

func setAccess(ctx context.Context, tx pgx.Tx, id string, groups, users []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM obs_datasource_access WHERE datasource_id=$1`, id); err != nil {
		return err
	}
	for _, g := range groups {
		if _, err := uuid.Parse(g); err != nil {
			return fmt.Errorf("groups: %q is not an ID", g)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO obs_datasource_access VALUES($1,'group',$2) ON CONFLICT DO NOTHING`, id, g); err != nil {
			return err
		}
	}
	for _, u := range users {
		if _, err := uuid.Parse(u); err != nil {
			return fmt.Errorf("users: %q is not an ID", u)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO obs_datasource_access VALUES($1,'user',$2) ON CONFLICT DO NOTHING`, id, u); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) updateSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	old, err := m.source(r.Context(), r.PathValue("uid"))
	if err != nil {
		platform.Error(w, 404, "Data source not found")
		return
	}
	if old.Provisioned != "" {
		platform.Error(w, 409, "This data source is provisioned from "+old.Provisioned+"; change it there")
		return
	}
	var in DatasourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Kind = old.Kind
	if err := m.validate(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if sensitiveChange(old, in) && !m.stepUp(w, r) {
		return
	}
	if in.PluginID != "" && (in.PluginID != old.PluginID || in.PluginConnection != old.PluginConnection) && !m.linkAllowed(r, in) {
		platform.Error(w, 403, "You may not use that plugin connection")
		return
	}
	sealed := map[string]string{}
	for k, v := range old.sealed {
		sealed[k] = v
	}
	for k, v := range in.Secrets {
		switch {
		case v == nil:
			delete(sealed, k)
		case *v != "":
			sealed[k] = m.Vault.SealFor(sealPurpose+"."+k, old.ID, *v)
		}
	}
	var tag pgconnTag
	err = pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) error {
		settings, _ := json.Marshal(nonNil(in.Settings))
		sb, _ := json.Marshal(sealed)
		if in.IsDefault {
			if _, err := tx.Exec(r.Context(), `UPDATE obs_datasources SET is_default=false WHERE id<>$1`, old.ID); err != nil {
				return err
			}
		}
		ct, err := tx.Exec(r.Context(), `UPDATE obs_datasources SET name=$2,url=$3,settings=$4,sealed=$5,allow_private=$6,via_agent=nullif($7,'')::uuid,is_default=$8,
			workspace_id=nullif($9,'')::uuid,plugin_id=$10,plugin_connection=$11,updated_at=now(),version=version+1 WHERE id=$1 AND version=$12`,
			old.ID, in.Name, in.URL, settings, sb, in.AllowPrivate, in.ViaAgent, in.IsDefault, in.WorkspaceID, in.PluginID, in.PluginConnection, in.Version)
		if err != nil {
			return err
		}
		tag.rows = ct.RowsAffected()
		if tag.rows == 0 {
			return nil
		}
		return setAccess(r.Context(), tx, old.ID, in.Groups, in.Users)
	})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if tag.rows == 0 {
		platform.Error(w, 409, "The data source changed elsewhere; reload and try again")
		return
	}
	m.audit(r, "observability.datasource.update", "datasource:"+old.UID, "success", sourceAudit(in, old))
	s, _ := m.source(r.Context(), old.ID)
	platform.JSON(w, 200, s.Datasource)
}

type pgconnTag struct{ rows int64 }

func (m *Module) deleteSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	s, err := m.source(r.Context(), r.PathValue("uid"))
	if err != nil {
		platform.Error(w, 404, "Data source not found")
		return
	}
	if s.Provisioned != "" {
		platform.Error(w, 409, "This data source is provisioned from "+s.Provisioned+"; remove it there")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM obs_datasources WHERE id=$1`, s.ID); err != nil {
		platform.Error(w, 500, "The data source could not be deleted")
		return
	}
	m.mu.Lock()
	delete(m.srcCache, s.ID)
	m.mu.Unlock()
	m.audit(r, "observability.datasource.delete", "datasource:"+s.UID, "success", map[string]any{"name": s.Name, "kind": s.Kind})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) testSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	s, err := m.source(r.Context(), r.PathValue("uid"))
	if err != nil {
		platform.Error(w, 404, "Data source not found")
		return
	}
	res := m.check(r.Context(), s)
	platform.JSON(w, 200, res)
}

// check runs a health check and records it.
func (m *Module) check(ctx context.Context, s *storedSource) Health {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	src, err := m.open(ctx, s)
	if err == nil {
		err = src.Health(ctx)
	}
	ok := err == nil
	msg := ""
	if err != nil {
		msg = sources.Error(err).Error()
	}
	now := time.Now()
	_, _ = m.DB.Exec(context.Background(), `UPDATE obs_datasources SET health_ok=$2, health_error=$3, health_at=$4,
		health_failures=CASE WHEN $2 THEN 0 ELSE health_failures+1 END WHERE id=$1`, s.ID, ok, msg, now)
	failures := 0
	if !ok {
		failures = s.Health.Failures + 1
	}
	if failures == 3 && m.Raise != nil {
		_ = m.Raise(context.Background(), Event{Key: "obs:datasource:" + s.ID, Type: "observability_datasource", Level: "warning",
			Message: fmt.Sprintf("Data source %s failed its last three health checks: %s", s.Name, msg)})
	}
	if ok && s.Health.Failures >= 3 && m.Resolve != nil {
		_ = m.Resolve(context.Background(), "obs:datasource:"+s.ID, "Data source "+s.Name+" is healthy again")
	}
	// The list shows health; it changes rarely, and checks run every few
	// minutes, so only a change is published.
	if s.Health.OK == nil || *s.Health.OK != ok || s.Health.Error != msg {
		m.publishSoon("/observe/datasources/" + s.UID)
	}
	return Health{OK: &ok, Error: msg, At: &now, Failures: failures}
}

func (m *Module) healthLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		list, err := m.loadSources(ctx, "")
		if err != nil {
			continue
		}
		for i := range list {
			m.check(ctx, &list[i])
		}
	}
}

func (m *Module) metadata(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	q := r.URL.Query()
	req := sources.MetaRequest{What: q.Get("what"), Label: q.Get("label"), Match: q.Get("match"), Search: q.Get("q"), Params: map[string]string{}}
	for k, v := range q {
		if strings.HasPrefix(k, "p.") && len(v) > 0 {
			req.Params[strings.TrimPrefix(k, "p.")] = v[0]
		}
	}
	src, scope, err := m.resolve(r, uid, req.What == "values" && uid == query.UIDLogs)
	if err != nil {
		writeErr(w, err)
		return
	}
	req.Scope = scope
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	vals, err := src.Metadata(ctx, req)
	if err != nil {
		platform.Error(w, 400, sources.Error(err).Error())
		return
	}
	if vals == nil {
		vals = []string{}
	}
	platform.JSON(w, 200, vals)
}

// errForbidden marks a source the caller may not query.
var errForbidden = errors.New("Not available to you")

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errForbidden):
		platform.Error(w, 403, "Not available to you")
	case notFound(err):
		platform.Error(w, 404, "Data source not found")
	case errors.Is(err, errBusy):
		platform.Error(w, 429, err.Error())
	default:
		platform.Error(w, 400, sources.Error(err).Error())
	}
}

func nonNil(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(name string) string {
	s := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if s == "" || strings.HasPrefix(s, "wmi-") {
		s = "ds-" + s
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s + "-" + uuid.NewString()[:6]
}

// LinkedTo reports whether a data source of kind uses a plugin
// connection's credentials (plugin API 6 item 18): the plugins module
// opens a shared connection secret only while one does.
func (m *Module) LinkedTo(ctx context.Context, kind, pluginID, connID string) bool {
	var linked bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM obs_datasources WHERE kind=$1 AND plugin_id=$2 AND plugin_connection=$3)`, kind, pluginID, connID).Scan(&linked)
	return err == nil && linked
}

// builtins are the built-in sources, with WeManageIt profiles while a
// Pyroscope add-on is the profile store.
func (m *Module) builtins(ctx context.Context) []Datasource {
	out := builtinDatasources()
	if _, ok := m.profileStore(ctx); ok {
		k, _ := sources.Lookup(query.UIDProfiles)
		out = append(out, Datasource{ID: query.UIDProfiles, UID: query.UIDProfiles, Kind: query.UIDProfiles, Name: productName(k.Name), Builtin: true, QueryLanguage: k.QueryLanguage,
			Capabilities: k.Caps, Settings: map[string]any{}, Secrets: map[string]bool{}})
	}
	return out
}
