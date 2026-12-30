package connresources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"wemanageit/internal/modules/credentials"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// Resource is a connection resource as members read it: secret fields are
// listed in Secrets but their values are never returned.
type Resource struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId"`
	FolderID    *string        `json:"folderId"`
	Folder      string         `json:"folder"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Type        string         `json:"type"`
	Value       map[string]any `json:"value"`
	// Secrets are the secret fields that hold a value.
	Secrets   []string  `json:"secrets"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
	// Access is what the caller may do: read, use (in runs) or edit.
	Access string `json:"access"`
}

// Input creates or updates a resource. Secret fields left out keep their
// stored value; Clear empties them.
type Input struct {
	WorkspaceID string         `json:"workspaceId"`
	FolderID    *string        `json:"folderId"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Type        string         `json:"type"`
	Value       map[string]any `json:"value"`
	Clear       []string       `json:"clear"`
	Version     int            `json:"version"`
}

// TestResult is the outcome of a connection test.
type TestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	// Milliseconds is how long the check took.
	Milliseconds int64 `json:"milliseconds"`
}

// References inside resource values. They are whole strings: $var:NAME
// is a Shared configuration value, $res:name another resource of the
// workspace.
const (
	varPrefix = "$var:"
	resPrefix = "$res:"
)

var (
	resourceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
	sharedName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

const maxValue = 64 << 10

const resourceColumns = `r.id::text,r.workspace_id::text,r.folder_id::text,COALESCE(f.name,''),r.name,r.description,r.type,r.value,r.version,r.updated_at,r.updated_by`
const resourceFrom = ` FROM connection_resources r LEFT JOIN workspace_folders f ON f.id=r.folder_id `

// stored is a resource row with its sealed value.
type stored struct {
	Resource
	raw map[string]any
}

func scanResource(row pgx.Row) (stored, error) {
	var s stored
	var raw []byte
	err := row.Scan(&s.ID, &s.WorkspaceID, &s.FolderID, &s.Folder, &s.Name, &s.Description, &s.Type, &raw, &s.Version, &s.UpdatedAt, &s.UpdatedBy)
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(raw, &s.raw); err != nil {
		return s, err
	}
	if s.raw == nil {
		s.raw = map[string]any{}
	}
	s.Value, s.Secrets = map[string]any{}, []string{}
	for k, v := range s.raw {
		if _, ok := sealedValue(v); ok {
			s.Secrets = append(s.Secrets, k)
		} else {
			s.Value[k] = v
		}
	}
	slices.Sort(s.Secrets)
	return s, nil
}

// sealedValue reports whether a stored field is sealed ({"$sealed": …}).
func sealedValue(v any) (string, bool) {
	o, ok := v.(map[string]any)
	if !ok || len(o) != 1 {
		return "", false
	}
	s, ok := o["$sealed"].(string)
	return s, ok
}

func accessName(level int) string {
	switch {
	case level >= 3:
		return "edit"
	case level == 2:
		return "use"
	}
	return "read"
}

// level is what a user may do with a resource: 0 nothing, 1 read, 2 use,
// 3 edit.
func (m *Module) level(ctx context.Context, u platform.User, id string) int {
	level, _ := workspaces.ItemLevel(ctx, m.DB, u, "resource", id)
	return level
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	workspace := q.Get("workspaceId")
	if workspace == "" {
		workspace = workspaces.DefaultID
	}
	if _, ok := m.member(w, r, workspace); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+resourceColumns+resourceFrom+`WHERE r.workspace_id::text=$1 AND ($2='' OR r.type=$2) ORDER BY r.name`, workspace, q.Get("type"))
	if err != nil {
		platform.Error(w, 500, "Could not load resources")
		return
	}
	list := []stored{}
	for rows.Next() {
		s, err := scanResource(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read resources")
			return
		}
		list = append(list, s)
	}
	rows.Close()
	u := workspaces.Caller(r.Context())
	out := []Resource{}
	for _, s := range list {
		if level := m.level(r.Context(), u, s.ID); level > 0 {
			s.Access = accessName(level)
			out = append(out, s.Resource)
		}
	}
	platform.JSON(w, 200, out)
}

// load reads a resource the caller may see; 404 otherwise.
func (m *Module) load(w http.ResponseWriter, r *http.Request, id string) (stored, int, bool) {
	s, err := scanResource(m.DB.QueryRow(r.Context(), `SELECT `+resourceColumns+resourceFrom+`WHERE r.id::text=$1`, id))
	level := 0
	if err == nil {
		level = m.level(r.Context(), workspaces.Caller(r.Context()), s.ID)
	}
	if err != nil || level == 0 {
		platform.Error(w, 404, "Resource not found")
		return s, 0, false
	}
	s.Access = accessName(level)
	return s, level, true
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if s, _, ok := m.load(w, r, r.PathValue("id")); ok {
		platform.JSON(w, 200, s.Resource)
	}
}

// prepare checks an input against its type and returns the value to
// store, sealing secret fields with the workspace key. Secret fields not
// given keep their stored value.
func (m *Module) prepare(ctx context.Context, u platform.User, in Input, previous map[string]any) (map[string]any, string, error) {
	t, err := m.typeOf(ctx, in.WorkspaceID, in.Type)
	if err != nil {
		return nil, "", err
	}
	secrets := SecretFields(t.Schema)
	if in.Value == nil {
		in.Value = map[string]any{}
	}
	for k := range in.Value {
		if _, ok := t.Schema.Properties[k]; !ok {
			return nil, "", fmt.Errorf("%s is not a field of %s resources", k, t.Title)
		}
	}
	mayUse := func(name string) bool {
		return ownAdmin(ctx, u) || len(workspaces.MayUseSharedValues(ctx, m.DB, in.WorkspaceID, []string{name})) == 0
	}
	mayRead := func(backend, key string) bool { return m.backendAllowed(ctx, u, in.WorkspaceID, backend, key) }
	// What the schema checks: given values, and stored secrets as kept.
	check := map[string]any{}
	for k, v := range in.Value {
		if s, ok := v.(string); ok && isReference(s) {
			if t.Schema.Properties[k].Type != "string" {
				return nil, "", fmt.Errorf("%s: references fill text fields only", k)
			}
			if secretref.Is(s) {
				if err := secretref.Allowed(ctx, m.DB, ownAdmin(ctx, u), in.WorkspaceID, s); err != nil {
					return nil, "", fmt.Errorf("%s: %w", k, err)
				}
			} else if err := checkReference(s, mayUse, mayRead); err != nil {
				return nil, "", fmt.Errorf("%s: %w", k, err)
			}
			check[k] = placeholder(t.Schema.Properties[k])
			continue
		}
		check[k] = v
	}
	for _, k := range secrets {
		if _, given := in.Value[k]; given {
			if s, _ := in.Value[k].(string); s == "" {
				delete(in.Value, k)
				delete(check, k)
			}
		}
		if _, given := in.Value[k]; !given && !slices.Contains(in.Clear, k) {
			if _, ok := sealedValue(previous[k]); ok {
				check[k] = placeholder(t.Schema.Properties[k])
			}
		}
	}
	applied, err := t.Schema.Apply(check)
	if err != nil {
		return nil, "", err
	}
	if err = checkSignIn(in.Type, applied); err != nil {
		return nil, "", err
	}
	key, print, err := m.key(ctx, in.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	out := map[string]any{}
	for k, v := range applied {
		given, ok := in.Value[k]
		switch {
		case slices.Contains(secrets, k) && ok:
			out[k] = map[string]any{"$sealed": key.Seal(fmt.Sprint(given))}
		case slices.Contains(secrets, k):
			out[k] = previous[k]
		case ok && isReference(fmt.Sprint(given)):
			out[k] = given
		default:
			out[k] = v
		}
	}
	if in.Type == "entra_id" {
		if err = checkEntra(ownAdmin(ctx, u), out, previous); err != nil {
			return nil, "", err
		}
	}
	if raw, _ := json.Marshal(out); len(raw) > maxValue {
		return nil, "", errors.New("Keep the resource under 64 KiB")
	}
	return out, print, nil
}

func isReference(s string) bool {
	return strings.HasPrefix(s, varPrefix) || strings.HasPrefix(s, resPrefix) || strings.HasPrefix(s, secretPrefix) || secretref.Is(s)
}

// checkReference checks a reference's form, and that the caller may bind
// the Shared configuration value it names: administrators bind any, and
// workspace members only those an administrator allowed for the workspace
// (workspaces.MayUseSharedValues), as for Action bindings.
func checkReference(s string, mayUse func(name string) bool, mayRead func(backend, key string) bool) error {
	if strings.HasPrefix(s, secretPrefix) {
		backend, key, ok := splitSecret(s)
		if !ok {
			return errors.New("name a backend and a key: $secret:backend/key")
		}
		if !mayRead(backend, key) {
			return errors.New("secret backend " + backend + " does not exist or does not serve this workspace")
		}
		return nil
	}
	if name, ok := strings.CutPrefix(s, varPrefix); ok {
		if !sharedName.MatchString(name) {
			return errors.New("name a Shared configuration value: $var:NAME")
		}
		if !mayUse(name) {
			return errors.New("Shared configuration value " + name + " is not allowed in this workspace; an administrator allows it under Workspace settings")
		}
		return nil
	}
	if name, ok := strings.CutPrefix(s, resPrefix); ok && !resourceName.MatchString(name) {
		return errors.New("name a resource of this workspace: $res:name")
	}
	return nil
}

// placeholder stands in for a referenced or kept value when checking, so
// required fields count as filled.
func placeholder(p *actions.Schema) any {
	if len(p.Enum) > 0 {
		return p.Enum[0]
	}
	if s, ok := p.Default.(string); ok {
		return s
	}
	return "kept"
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u := workspaces.Caller(r.Context())
	id := r.PathValue("id")
	var previous stored
	if id != "" {
		var level int
		var ok bool
		if previous, level, ok = m.load(w, r, id); !ok {
			return
		}
		if level < 3 {
			platform.Error(w, 403, "You may use this resource but not edit it")
			return
		}
		in.WorkspaceID = previous.WorkspaceID
		if in.Type == "" {
			in.Type = previous.Type
		}
	} else {
		if in.WorkspaceID == "" {
			in.WorkspaceID = workspaces.DefaultID
		}
		role, ok := m.member(w, r, in.WorkspaceID)
		if !ok {
			return
		}
		if !develops(role) {
			platform.Error(w, 403, "Workspace developers and admins create resources")
			return
		}
	}
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case !resourceName.MatchString(in.Name):
		platform.Error(w, 400, "Name the resource with 1–80 letters, digits, dots, dashes and underscores")
		return
	case utf8.RuneCountInString(in.Description) > 500:
		platform.Error(w, 400, "Keep the description to 500 characters")
		return
	}
	if in.FolderID != nil && *in.FolderID == "" {
		in.FolderID = nil
	}
	if in.FolderID != nil {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_folders WHERE id::text=$1 AND workspace_id::text=$2)`, *in.FolderID, in.WorkspaceID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Choose a folder of this workspace")
			return
		}
	}
	keep := previous.raw
	if previous.Type != in.Type {
		keep = nil
	}
	value, print, err := m.prepare(ctx, u, in, keep)
	if err == nil && IsCredentialType(in.Type) {
		err = checkCredential(credentialKind(in.Type), value, in.Value, u.Role == "admin" && !workspaces.Delegated(ctx))
		if err == nil {
			err = checkPluginValues(in.Type, value)
		}
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(value)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Resource storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	// Sealed with the key a rotation may just have replaced: refuse, rather
	// than store values no key opens.
	var current string
	if err = tx.QueryRow(ctx, `SELECT fingerprint FROM workspace_keys WHERE workspace_id::text=$1 FOR SHARE`, in.WorkspaceID).Scan(&current); err != nil || current != print {
		platform.Error(w, 409, "The workspace key was rotated while you saved; save again")
		return
	}
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO connection_resources(id,workspace_id,folder_id,name,description,type,value,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.WorkspaceID, in.FolderID, in.Name, in.Description, in.Type, raw, u.Username)
	} else {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `UPDATE connection_resources SET folder_id=$2,name=$3,description=$4,type=$5,value=$6,version=version+1,updated_at=now(),updated_by=$7 WHERE id::text=$1 AND version=$8`,
			id, in.FolderID, in.Name, in.Description, in.Type, raw, u.Username, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone changed this resource; reload it")
			return
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "A resource named "+in.Name+" already exists in this workspace")
		return
	}
	// Node resources (databases, object storage, mail, brokers) are noted
	// too: Flow nodes reach private networks only with one an administrator
	// saved (credentials.Resource.AdminSaved).
	if isCredential := IsCredentialType(in.Type) || IsCredentialType(previous.Type); err == nil &&
		(isCredential || IsNodeResourceType(in.Type) || IsNodeResourceType(previous.Type)) {
		err = noteSaved(ctx, tx, id, u.Role == "admin" && !workspaces.Delegated(ctx),
			isCredential && (previous.Type != in.Type || credentialKind(in.Type) == "oauth2" && oauthChanged(keep, value, in.Value) || exchanges(in.Type)))
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the resource")
		return
	}
	// The audit record names the fields, never their values.
	fieldsChanged := []string{}
	for k := range in.Value {
		fieldsChanged = append(fieldsChanged, k)
	}
	slices.Sort(fieldsChanged)
	if err = platform.AuditTx(ctx, tx, r, "resource.save", id, "success", nil, map[string]any{"name": in.Name, "type": in.Type, "fields": fieldsChanged, "cleared": in.Clear}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the resource")
		return
	}
	if s, _, ok := m.load(w, r, id); ok {
		platform.JSON(w, 200, s.Resource)
	}
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	s, level, ok := m.load(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if level < 3 {
		platform.Error(w, 403, "You may use this resource but not delete it")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Resource storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if m.Trash != nil {
		if err = m.Trash(ctx, tx, "resource", s.ID, workspaces.Caller(r.Context()).Username); err != nil {
			platform.Error(w, 500, "Could not move the resource to the trash")
			return
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM connection_resources WHERE id::text=$1`, s.ID); err != nil {
		platform.Error(w, 500, "Could not delete the resource")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "resource.delete", s.ID, "success", map[string]string{"name": s.Name}, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not delete the resource")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Exists reports whether a workspace has a resource of that name.
func (m *Module) Exists(ctx context.Context, workspace, name string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM connection_resources WHERE workspace_id::text=$1 AND name=$2)`, workspace, name).Scan(&ok)
	return ok
}

// TypeOf is the type of a workspace's resource, or "" when it has none of
// that name.
func (m *Module) TypeOf(ctx context.Context, workspace, name string) string {
	var kind string
	_ = m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE workspace_id::text=$1 AND name=$2`, workspace, name).Scan(&kind)
	return kind
}

// databaseTypes are the types that can borrow a short-lived account.
var databaseTypes = []string{"postgresql", "mysql", "mssql"}

// checkSignIn checks that a database resource says how it signs in: a
// user, or for dynamic a backend and a role and a connection that checks
// the server's certificate.
func checkSignIn(kind string, v map[string]any) error {
	switch {
	case !slices.Contains(databaseTypes, kind):
		return nil
	case text(v, "auth") != "dynamic":
		if text(v, "user") == "" {
			return errors.New("User is required")
		}
		return nil
	case text(v, "backend") == "" || !roleRe.MatchString(strings.Trim(text(v, "role"), "/")):
		return errors.New("For a dynamic account, give the secrets backend and the database role as <mount>/<role>")
	case !verified(kind, v):
		return errVerified
	}
	return nil
}

// maxDepth bounds references between resources.
const maxDepth = 5

// Resolve opens a resource for a run: its fields with secrets decrypted
// and references followed, as user, who needs use access to every
// resource involved. Secret values are hidden in job's output.
func (m *Module) Resolve(ctx context.Context, workspace string, u platform.User, job, name string) (map[string]any, string, error) {
	return m.resolveOpen(ctx, workspace, u, job, name, nil)
}

// resolveOpen is resolve for every caller outside a model call: Actions,
// scripts, Procedures, plugins and references. AI provider Credentials
// are refused there, so their keys only ever reach a model call that the
// AI policy allowed (Do, with credentials.PurposeAIModel).
func (m *Module) resolveOpen(ctx context.Context, workspace string, u platform.User, job, name string, seen []string) (map[string]any, string, error) {
	var typ string
	if m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE workspace_id::text=$1 AND name=$2`, workspace, name).Scan(&typ) == nil && credentials.IsAIType(typ) {
		return nil, "", credentials.AIRefusal(name)
	}
	return m.resolve(ctx, workspace, u, job, name, seen)
}

func (m *Module) resolve(ctx context.Context, workspace string, u platform.User, job, name string, seen []string) (map[string]any, string, error) {
	if slices.Contains(seen, name) {
		return nil, "", fmt.Errorf("Resource %s refers to itself through %s", name, strings.Join(seen, " → "))
	}
	if len(seen) >= maxDepth {
		return nil, "", errors.New("Resources refer to each other too deeply")
	}
	s, err := scanResource(m.DB.QueryRow(ctx, `SELECT `+resourceColumns+resourceFrom+`WHERE r.workspace_id::text=$1 AND r.name=$2`, workspace, name))
	if err != nil {
		return nil, "", fmt.Errorf("No connection resource %s in this workspace", name)
	}
	switch level := m.level(ctx, u, s.ID); {
	case level == 0:
		return nil, "", fmt.Errorf("No connection resource %s in this workspace", name)
	case level < 2:
		return nil, "", fmt.Errorf("%s may read resource %s but not use it", u.Username, name)
	}
	ctx = given(ctx, s, len(seen) == 0)
	if err = sharedvalues.Handover(ctx, handedOver(s)...); err != nil {
		return nil, "", fmt.Errorf("Resource %s: %w", name, err)
	}
	key, _, err := m.key(ctx, workspace)
	if err != nil {
		return nil, "", err
	}
	out := map[string]any{}
	var masks []string
	for k, v := range s.raw {
		secret := false
		if sealed, ok := sealedValue(v); ok {
			text, err := key.Open(sealed)
			if err != nil {
				return nil, "", fmt.Errorf("Could not decrypt %s of resource %s", k, name)
			}
			v, secret = text, true
		}
		if text, ok := v.(string); ok && isReference(text) {
			resolved, isSecret, err := m.reference(ctx, workspace, u, job, text, append(seen, name))
			if err != nil {
				return nil, "", fmt.Errorf("%s of resource %s: %w", k, name, err)
			}
			v, secret = resolved, secret || isSecret
		}
		if text, ok := v.(string); ok && secret {
			masks = append(masks, text)
		}
		if id, ok := v.(map[string]any); ok && k == "identity" && slices.Contains(databaseTypes, s.Type) {
			// Only an entra_id resource has been through checkEntra. A type
			// that somebody made may have a field of the same name.
			named, _ := s.raw[k].(string)
			var typ string
			if m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE workspace_id::text=$1 AND name=$2`, workspace, strings.TrimPrefix(named, resPrefix)).Scan(&typ) != nil || typ != "entra_id" {
				delete(id, "allowPrivate")
			}
		}
		out[k] = v
	}
	if text(out, "auth") == "dynamic" && slices.Contains(databaseTypes, s.Type) {
		if out, err = m.borrow(ctx, s, job, out); err != nil {
			return nil, "", fmt.Errorf("Resource %s: %w", name, err)
		}
		masks = append(masks, text(out, "password"))
	}
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, job, masks...)
	}
	return pluginValues(s.Type, out), s.Type, nil
}

// given says what a resource's secrets are for. Without a consumer that is
// the connection the resource describes. Where the resource points to
// decides where its secrets go, so that is part of what is agreed to, and
// whoever wrote it cannot agree.
func given(ctx context.Context, s stored, outer bool) context.Context {
	if _, decided := sharedvalues.ConsumerOf(ctx); outer && !decided {
		ctx = connection(ctx, s)
	}
	open := map[string]any{}
	for k, v := range s.raw {
		if _, sealed := sealedValue(v); sealed {
			v = true
		}
		open[k] = v
	}
	return sharedvalues.Narrow(ctx, s.UpdatedBy, s.ID, s.Type, open)
}

// connection makes the connection a resource describes the consumer.
func connection(ctx context.Context, s stored) context.Context {
	return sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "connection", ID: s.ID, Name: s.Name})
}

// handedOver names what a resource holds, for sharedvalues.Handover: itself,
// and the secrets it refers to.
func handedOver(s stored) []string {
	names := []string{sharedvalues.CredentialName(s.ID)}
	for _, v := range s.raw {
		text, _ := v.(string)
		if name, ok := strings.CutPrefix(text, varPrefix); ok {
			names = append(names, name)
		} else if _, _, ok = splitSecret(text); ok || secretref.Is(text) {
			names = append(names, text)
		}
	}
	slices.Sort(names)
	return names
}

// reference follows $var: and $res: references; secret reports whether
// the value must be hidden.
func (m *Module) reference(ctx context.Context, workspace string, u platform.User, job, ref string, seen []string) (any, bool, error) {
	if name, ok := strings.CutPrefix(ref, resPrefix); ok {
		v, _, err := m.resolveOpen(ctx, workspace, u, job, name, seen)
		return v, false, err
	}
	if backend, key, ok := splitSecret(ref); ok {
		// Checked for each run too: the backend may since have stopped
		// serving the workspace.
		if !m.backendAllowed(ctx, u, workspace, backend, key) {
			return nil, false, fmt.Errorf("Secret backend %s does not serve this workspace", backend)
		}
		if err := sharedvalues.Handover(ctx, ref); err != nil {
			return nil, false, err
		}
		v, err := m.fetch(ctx, backend, key)
		return v, true, err
	}
	if secretref.Is(ref) {
		// Checked for each run too, like $secret: references.
		if err := secretref.Allowed(ctx, m.DB, ownAdmin(ctx, u), workspace, ref); err != nil {
			return nil, false, err
		}
		if err := sharedvalues.Handover(ctx, ref); err != nil {
			return nil, false, err
		}
		values, err := secretref.Resolve(ctx, m.DB, m.Vault, []string{ref})
		if err != nil {
			return nil, false, err
		}
		return values[ref], true, nil
	}
	name := strings.TrimPrefix(ref, varPrefix)
	// Checked again for each run: an administrator may since have taken the
	// value off the workspace's list.
	if !ownAdmin(ctx, u) {
		var allowed bool
		_ = m.DB.QueryRow(ctx, `SELECT $2=ANY(shared_values) FROM workspaces WHERE id::text=$1`, workspace, name).Scan(&allowed)
		if !allowed && len(sharedvalues.NotGranted(ctx, m.DB, u.ID, sharedvalues.Use, []string{name}, sharedvalues.Place{Workspace: workspace})) > 0 {
			return nil, false, fmt.Errorf("Shared configuration value %s is not allowed in this workspace", name)
		}
	}
	values, err := sharedvalues.Lookup(ctx, m.DB, m.Vault, []string{name})
	if err != nil {
		return nil, false, err
	}
	return values[name].Value, values[name].Secret, nil
}

// ResolveAs opens a resource by ID as a stored user, such as whoever
// configured a workspace's storage: their access is checked each time.
func (m *Module) ResolveAs(ctx context.Context, workspace, userID, job, resourceID string) (map[string]any, string, error) {
	u, err := m.user(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`, resourceID, workspace).Scan(&name) != nil {
		return nil, "", errors.New("The resource no longer exists")
	}
	return m.Resolve(ctx, workspace, u, job, name)
}

// ResolveArguments replaces $res:name arguments, and the inputs in picked
// (which name a resource), with the resolved resources.
func (m *Module) ResolveArguments(ctx context.Context, workspace, userID, job string, args map[string]any, picked []string) (map[string]any, error) {
	u, err := m.user(ctx, userID)
	if err != nil {
		return nil, err
	}
	var walk func(v any) (any, error)
	walk = func(v any) (any, error) {
		switch t := v.(type) {
		case string:
			if name, ok := strings.CutPrefix(t, resPrefix); ok {
				value, _, err := m.Resolve(ctx, workspace, u, job, name)
				return value, err
			}
		case map[string]any:
			out := map[string]any{}
			for k, item := range t {
				resolved, err := walk(item)
				if err != nil {
					return nil, err
				}
				out[k] = resolved
			}
			return out, nil
		case []any:
			out := make([]any, len(t))
			for i, item := range t {
				resolved, err := walk(item)
				if err != nil {
					return nil, err
				}
				out[i] = resolved
			}
			return out, nil
		}
		return v, nil
	}
	out := map[string]any{}
	for k, v := range args {
		if name, ok := v.(string); ok && slices.Contains(picked, k) && name != "" && !strings.HasPrefix(name, resPrefix) {
			v = resPrefix + name
		}
		resolved, err := walk(v)
		if err != nil {
			return nil, err
		}
		out[k] = resolved
	}
	return out, nil
}

// user loads an active account.
func (m *Module) user(ctx context.Context, id string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, id).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("The run's account is no longer active")
	}
	return u, nil
}

// value returns a resolved resource to a running Action, through its run
// token (wmi.getResource). Browser sessions and API keys are refused: a
// resource's secrets reach only the runs that use them.
func (m *Module) value(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "wmia_") {
		platform.Error(w, 403, "Resources are resolved by running Actions, with their run token")
		return
	}
	sum := sha256.Sum256([]byte(token))
	var job string
	if err := m.DB.QueryRow(r.Context(), `SELECT job_id::text FROM action_tokens WHERE digest=$1`, hex.EncodeToString(sum[:])).Scan(&job); err != nil {
		platform.Error(w, 401, "Action credentials expired with their run")
		return
	}
	// A run resolves its own workspace's resources only: naming another
	// workspace would hand one workspace's code another's secrets (M-2).
	q := r.URL.Query()
	workspace := m.jobWorkspace(r.Context(), job)
	if named := q.Get("workspaceId"); named != "" && !strings.EqualFold(named, workspace) {
		platform.Error(w, 403, "A run resolves only its own workspace's resources")
		return
	}
	// It is given to the run's code, whoever calls with its token.
	c, ok := sharedvalues.RunConsumer(r.Context(), job)
	if !ok {
		c = sharedvalues.Consumer{Kind: "run", ID: job, Name: job, Job: job}
	}
	value, kind, err := m.Resolve(sharedvalues.WithConsumer(r.Context(), c), workspace, workspaces.Caller(r.Context()), job, q.Get("name"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.Audit(m.DB, r, "resource.use", workspace+"/"+q.Get("name"), "success")
	platform.JSON(w, 200, map[string]any{"name": q.Get("name"), "type": kind, "value": value})
}

// JobWorkspace is the workspace a run belongs to (see jobWorkspace).
func (m *Module) JobWorkspace(ctx context.Context, job string) string {
	return m.jobWorkspace(ctx, job)
}

// jobWorkspace is the workspace a run belongs to: its Action's, or its
// Flow's or app's for inline scripts, through its parents.
func (m *Module) jobWorkspace(ctx context.Context, job string) string {
	var workspace string
	if m.DB.QueryRow(ctx, `WITH RECURSIVE chain(id,resource,parent_id,depth) AS (
 SELECT id,resource,parent_id,0 FROM jobs WHERE id::text=$1
 UNION ALL SELECT j.id,j.resource,j.parent_id,c.depth+1 FROM jobs j JOIN chain c ON j.id=c.parent_id WHERE c.depth<8)
 SELECT COALESCE((SELECT a.workspace_id::text FROM chain c JOIN actions a ON c.resource='action:'||a.id ORDER BY c.depth LIMIT 1),
  (SELECT f.workspace_id::text FROM chain c JOIN flows f ON split_part(c.resource,'#',1)='flow:'||f.id ORDER BY c.depth LIMIT 1),
  (SELECT p.workspace_id::text FROM chain c JOIN apps p ON c.resource LIKE 'app:'||p.id||'%' ORDER BY c.depth LIMIT 1))`, job).Scan(&workspace) != nil || workspace == "" {
		return workspaces.DefaultID
	}
	return workspace
}
