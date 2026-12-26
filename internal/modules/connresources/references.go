package connresources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
)

// bao:// references (internal/secretref) as the reference picker uses
// them: which backend they read, the names under a folder, the key names
// of a secret, a resolve test and New Secret. None of these ever answers
// with a value. Instance administrators acting as themselves may use the
// whole default backend; workspace admins and developers only through a
// workspace the backend serves, within its path prefix.

// ReferenceBackend is the default backend as the picker shows it.
type ReferenceBackend struct {
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Managed   bool   `json:"managed"`
	// Prefix limits what the workspace may read, when set.
	Prefix string `json:"prefix,omitempty"`
}

// ReferenceFolder is a folder's contents: subfolders and secrets.
type ReferenceFolder struct {
	Path    string   `json:"path"`
	Folders []string `json:"folders"`
	Secrets []string `json:"secrets"`
}

// ReferenceKeys are a secret's key names.
type ReferenceKeys struct {
	Path      string    `json:"path"`
	Keys      []string  `json:"keys"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ReferenceTest asks to resolve a reference for a workspace.
type ReferenceTest struct {
	Reference   string `json:"reference"`
	WorkspaceID string `json:"workspaceId"`
}

// NewSecret creates a secret in the default backend: Path is
// <mount>/<path>, Data its keys and values. It never overwrites.
type NewSecret struct {
	Path        string            `json:"path"`
	Data        map[string]string `json:"data"`
	WorkspaceID string            `json:"workspaceId"`
}

// NewSecretResult is the reference to the created secret.
type NewSecretResult struct {
	Reference string `json:"reference"`
	Version   int    `json:"version"`
}

// The values of a new secret never reach the audit trail.
var _ = platform.AuditSecrets("POST /api/secret-references", "data.*")

func (m *Module) registerReferences(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-references/backend", m.referenceBackend)
	mux.HandleFunc("GET /api/secret-references/browse", m.browseReferences)
	mux.HandleFunc("GET /api/secret-references/keys", m.referenceKeys)
	mux.HandleFunc("POST /api/secret-references/test", m.testReference)
	mux.HandleFunc("POST /api/secret-references", m.createSecret)
}

// referenceScope answers whether the caller may use references, and with
// which path prefix ("" for any): administrators acting as themselves
// always; others for a workspace they develop in that the default
// backend serves.
func (m *Module) referenceScope(w http.ResponseWriter, r *http.Request, workspace string) (admin bool, prefix string, ok bool) {
	ctx := r.Context()
	u := workspaces.Caller(ctx)
	if u.Role == "admin" && !workspaces.Delegated(ctx) {
		return true, "", true
	}
	if workspace == "" || !workspaces.Exists(ctx, m.DB, workspace) || !workspaces.CallerDevelops(ctx, m.DB, workspace) {
		platform.Error(w, 403, "Workspace admins and developers use OpenBao references in their workspace")
		return false, "", false
	}
	info, err := secretref.Default(ctx, m.DB)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return false, "", false
	}
	if err := secretref.Allowed(ctx, m.DB, false, workspace, secretref.Prefix+"x/x"); err != nil && !strings.Contains(err.Error(), "only references under") {
		platform.Error(w, 403, err.Error())
		return false, "", false
	}
	return false, strings.Trim(info.Prefixes[workspace], "/"), true
}

// within reports whether location (<mount>/<path>) is under prefix.
func within(location, prefix string) bool {
	location = strings.Trim(location, "/")
	return prefix == "" || location == prefix || strings.HasPrefix(location, prefix+"/")
}

func (m *Module) referenceBackend(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	workspace := r.URL.Query().Get("workspaceId")
	u := workspaces.Caller(ctx)
	if !(u.Role == "admin" && !workspaces.Delegated(ctx)) && (workspace == "" || workspaces.CallerRole(ctx, m.DB, workspace) == "") {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	info, err := secretref.Default(ctx, m.DB)
	if err != nil {
		platform.JSON(w, 200, ReferenceBackend{Message: err.Error()})
		return
	}
	var kind string
	_ = m.DB.QueryRow(ctx, `SELECT kind FROM secret_backends WHERE id::text=$1`, info.ID).Scan(&kind)
	out := ReferenceBackend{Available: true, Name: info.Name, Kind: kind, Managed: info.Managed}
	if !(u.Role == "admin" && !workspaces.Delegated(ctx)) {
		if err := secretref.Allowed(ctx, m.DB, false, workspace, secretref.Prefix+"x/x"); err != nil && !strings.Contains(err.Error(), "only references under") {
			out.Available, out.Message = false, err.Error()
		}
		out.Prefix = strings.Trim(info.Prefixes[workspace], "/")
	}
	platform.JSON(w, 200, out)
}

// splitLocation reads <mount>[/<path>].
func splitLocation(s string) (string, string, error) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	mount, path, _ := strings.Cut(s, "/")
	if mount == "" {
		return "", "", errors.New("Name the mount, such as secret")
	}
	if _, err := secretref.Parse(secretref.Prefix + mount + "/x"); err != nil {
		return "", "", err
	}
	if path != "" {
		if _, err := secretref.Parse(secretref.Prefix + mount + "/" + path); err != nil {
			return "", "", err
		}
	}
	return mount, path, nil
}

func (m *Module) openDefault(w http.ResponseWriter, ctx context.Context) (*secretref.Client, bool) {
	c, _, err := secretref.Open(ctx, m.DB, m.Vault)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return nil, false
	}
	if m.BackendClient != nil {
		c.HTTP = m.BackendClient
	}
	return c, true
}

func (m *Module) browseReferences(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, prefix, ok := m.referenceScope(w, r, q.Get("workspaceId"))
	if !ok {
		return
	}
	location := q.Get("path")
	if location == "" {
		location = "secret"
		if prefix != "" {
			location = prefix
		}
	}
	mount, path, err := splitLocation(location)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// A workspace with a prefix browses below it, and the folders above it
	// on the way there.
	full := strings.Trim(mount+"/"+path, "/")
	if !within(full, prefix) && !strings.HasPrefix(prefix+"/", full+"/") {
		platform.Error(w, 403, "This workspace may read only references under bao://"+prefix+"/")
		return
	}
	c, ok := m.openDefault(w, r.Context())
	if !ok {
		return
	}
	names, err := c.List(r.Context(), mount, path)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := ReferenceFolder{Path: full, Folders: []string{}, Secrets: []string{}}
	for _, n := range names {
		child := full + "/" + strings.TrimSuffix(n, "/")
		if !within(child, prefix) && !strings.HasPrefix(prefix+"/", child+"/") {
			continue
		}
		if strings.HasSuffix(n, "/") {
			out.Folders = append(out.Folders, strings.TrimSuffix(n, "/"))
		} else if within(child, prefix) {
			out.Secrets = append(out.Secrets, n)
		}
	}
	platform.JSON(w, 200, out)
}

// referenceKeys reads a secret in Core to answer with its key names; the
// values stay in Core.
func (m *Module) referenceKeys(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, prefix, ok := m.referenceScope(w, r, q.Get("workspaceId"))
	if !ok {
		return
	}
	mount, path, err := splitLocation(q.Get("path"))
	if err != nil || path == "" {
		platform.Error(w, 400, "Name the secret as <mount>/<path>")
		return
	}
	if !within(mount+"/"+path, prefix) {
		platform.Error(w, 403, "This workspace may read only references under bao://"+prefix+"/")
		return
	}
	c, ok := m.openDefault(w, r.Context())
	if !ok {
		return
	}
	data, meta, err := c.Read(r.Context(), mount, path)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, ReferenceKeys{Path: mount + "/" + path, Keys: secretref.Keys(data), Version: meta.Version, UpdatedAt: meta.UpdatedAt})
}

func (m *Module) testReference(w http.ResponseWriter, r *http.Request) {
	var in ReferenceTest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var admin, ok bool
	if ref, err := secretref.Parse(in.Reference); err == nil && ref.Kind != "" {
		// Allowed checks the backend it names, not the default one.
		admin = workspaces.Caller(ctx).Role == "admin" && !workspaces.Delegated(ctx)
		ok = admin || in.WorkspaceID != "" && workspaces.Exists(ctx, m.DB, in.WorkspaceID) && workspaces.CallerDevelops(ctx, m.DB, in.WorkspaceID)
		if !ok {
			platform.Error(w, 403, "Workspace admins and developers use secret references in their workspace")
		}
	} else {
		admin, _, ok = m.referenceScope(w, r, in.WorkspaceID)
	}
	if !ok {
		return
	}
	if err := secretref.Allowed(ctx, m.DB, admin, in.WorkspaceID, in.Reference); err != nil {
		platform.JSON(w, 200, secretref.TestResult{Message: err.Error()})
		return
	}
	out := secretref.Test(ctx, m.DB, m.Vault, in.Reference)
	outcome := "success"
	if !out.OK {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "secret.reference.test", strings.TrimSpace(in.Reference), outcome)
	platform.JSON(w, 200, out)
}

func (m *Module) createSecret(w http.ResponseWriter, r *http.Request) {
	var in NewSecret
	if !platform.Decode(w, r, &in) {
		return
	}
	_, prefix, ok := m.referenceScope(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	mount, path, err := splitLocation(in.Path)
	if err != nil || path == "" {
		platform.Error(w, 400, "Name the new secret as <mount>/<path>, such as secret/web/db")
		return
	}
	if !within(mount+"/"+path, prefix) {
		platform.Error(w, 403, "This workspace may write only under bao://"+prefix+"/")
		return
	}
	if len(in.Data) == 0 || len(in.Data) > 32 {
		platform.Error(w, 400, "Give the secret 1–32 keys")
		return
	}
	first := ""
	for k, v := range in.Data {
		if _, err := secretref.Parse(secretref.Prefix + "m/p#" + k); err != nil || k == "" {
			platform.Error(w, 400, "Name keys with letters, digits, _ . and -")
			return
		}
		if len(v) > 64<<10 {
			platform.Error(w, 400, "Keep each value under 64 KiB")
			return
		}
		if first == "" || k < first {
			first = k
		}
	}
	if _, ok := in.Data[secretref.DefaultKey]; ok {
		first = secretref.DefaultKey
	}
	c, ok := m.openDefault(w, r.Context())
	if !ok {
		return
	}
	ref := secretref.Ref{Mount: mount, Path: path, Key: first}
	release, err := secretref.Lock(r.Context(), m.DB, c.B.ID, ref, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer release()
	meta, err := c.Create(r.Context(), mount, path, in.Data)
	if err != nil {
		platform.Audit(m.DB, r, "secret.reference.create", ref.Location(), "failed")
		text := err.Error()
		if !secretref.Refused(err) {
			text = strings.TrimRight(text, ". ") + ". The secret may have been written all the same: look at " + ref.Location() + " before you try again."
		}
		platform.Error(w, 409, text)
		return
	}
	platform.Audit(m.DB, r, "secret.reference.create", ref.Location(), "success")
	platform.JSON(w, 201, NewSecretResult{Reference: ref.String(), Version: meta.Version})
}
