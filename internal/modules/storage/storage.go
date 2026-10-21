// Package storage gives each automation workspace object storage for
// large files: a connection resource (Amazon S3 or an S3-compatible store,
// Azure Blob Storage or Google Cloud Storage) chosen by a workspace admin.
// Runs, apps and people store and read files there by key and pass them
// on as file references ({"s3": key}); Core records which run wrote and
// read each object, so stored files are tracked as assets. The resource's
// credentials stay on Core: files are streamed through it.
//
// Viewers browse and download, operators and developers (and runs) upload,
// developers and workspace admins delete, and workspace admins choose the
// storage. See docs/AUTOMATION-STORAGE.md.
package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/objectstore"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE workspace_storage(workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 resource_id uuid NOT NULL REFERENCES connection_resources(id) ON DELETE CASCADE,prefix text NOT NULL DEFAULT '',
 configured_by uuid NOT NULL,configured_by_name text NOT NULL,configured_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE storage_assets(workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,key text NOT NULL,
 size bigint NOT NULL DEFAULT 0,content_type text NOT NULL DEFAULT '',written_by text NOT NULL DEFAULT '',written_job uuid,written_at timestamptz,
 reads integer NOT NULL DEFAULT 0,read_job uuid,read_at timestamptz,PRIMARY KEY(workspace_id,key));
INSERT INTO module_migrations VALUES('storage',1);`

// MaxUpload bounds one file sent through Core.
const MaxUpload = 512 << 20

// Kinds are the resource types that can be workspace storage.
var Kinds = []string{"s3", "azure_blob", "gcs"}

// Config is a workspace's storage.
type Config struct {
	Configured bool   `json:"configured"`
	ResourceID string `json:"resourceId"`
	Resource   string `json:"resource"`
	Type       string `json:"type"`
	// Prefix is where the workspace's files go in the bucket.
	Prefix       string     `json:"prefix"`
	ConfiguredBy string     `json:"configuredBy"`
	ConfiguredAt *time.Time `json:"configuredAt"`
	// Error says why the storage cannot be used now, such as the
	// configuring person having lost access to the resource.
	Error string `json:"error,omitempty"`
}

// ConfigInput chooses a workspace's storage.
type ConfigInput struct {
	ResourceID string `json:"resourceId"`
	Prefix     string `json:"prefix"`
}

// Object is a stored file with what WeManageIt knows of its history.
type Object struct {
	objectstore.Object
	WrittenBy  string     `json:"writtenBy"`
	WrittenJob *string    `json:"writtenJob"`
	WrittenAt  *time.Time `json:"writtenAt"`
	Reads      int        `json:"reads"`
	ReadJob    *string    `json:"readJob"`
	ReadAt     *time.Time `json:"readAt"`
}

// Listing is a page of objects.
type Listing struct {
	Objects []Object `json:"objects"`
	Next    string   `json:"next"`
}

// FileRef is how a file is passed between runs, flows and apps.
type FileRef struct {
	S3          string `json:"s3"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
}

type Module struct {
	DB        *pgxpool.Pool
	Resources *connresources.Module
	// HTTP reaches the stores; nil uses the default client.
	HTTP *http.Client
}

func New(ctx context.Context, db *pgxpool.Pool, resources *connresources.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.storage.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='storage' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Resources: resources}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces/{id}/storage", m.config)
	mux.HandleFunc("PUT /api/workspaces/{id}/storage", m.configure)
	mux.HandleFunc("DELETE /api/workspaces/{id}/storage", m.unconfigure)
	mux.HandleFunc("GET /api/workspaces/{id}/storage/objects", m.list)
	mux.HandleFunc("GET /api/workspaces/{id}/storage/file", m.download)
	mux.HandleFunc("PUT /api/workspaces/{id}/storage/file", m.upload)
	mux.HandleFunc("DELETE /api/workspaces/{id}/storage/file", m.remove)
}

// role is the caller's own role in the workspace; 404 when they have none.
func (m *Module) role(w http.ResponseWriter, r *http.Request) (string, bool) {
	ws := r.PathValue("id")
	if !workspaces.Exists(r.Context(), m.DB, ws) {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	role := workspaces.Role(r.Context(), m.DB, ws, workspaces.Caller(r.Context()))
	if role == "" {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	return role, true
}

func rank(role string) int {
	return map[string]int{"viewer": 1, "operator": 2, "developer": 3, "admin": 4, "owner": 5}[role]
}

func (m *Module) load(ctx context.Context, workspace string) (Config, string, error) {
	var c Config
	var at time.Time
	var userID string
	err := m.DB.QueryRow(ctx, `SELECT s.resource_id::text,r.name,r.type,s.prefix,s.configured_by_name,s.configured_at,s.configured_by::text
 FROM workspace_storage s JOIN connection_resources r ON r.id=s.resource_id WHERE s.workspace_id::text=$1`, workspace).
		Scan(&c.ResourceID, &c.Resource, &c.Type, &c.Prefix, &c.ConfiguredBy, &at, &userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, "", nil
	}
	c.Configured, c.ConfiguredAt = err == nil, &at
	return c, userID, err
}

// open connects to a workspace's store, as whoever configured it.
func (m *Module) open(ctx context.Context, workspace, job string) (objectstore.Store, Config, error) {
	c, userID, err := m.load(ctx, workspace)
	if err != nil {
		return nil, c, errors.New("Could not load the workspace's storage")
	}
	if !c.Configured {
		return nil, c, errors.New("This workspace has no object storage; a workspace admin chooses one under Data & connections → Storage")
	}
	value, kind, err := m.Resources.ResolveAs(ctx, workspace, userID, job, c.ResourceID)
	if err != nil {
		return nil, c, fmt.Errorf("The storage resource %s cannot be used: %w", c.Resource, err)
	}
	store, err := Store(kind, value, m.HTTP)
	return store, c, err
}

// Store connects to a storage resource's bucket or container.
func Store(kind string, v map[string]any, client *http.Client) (objectstore.Store, error) {
	text := func(k string) string { s, _ := v[k].(string); return strings.TrimSpace(s) }
	switch kind {
	case "s3":
		c := connresources.S3Client(v)
		c.HTTP = client
		return objectstore.S3{Client: c}, nil
	case "azure_blob":
		return objectstore.Azure{Account: text("accountName"), Key: text("accountKey"), Container: text("container"), Endpoint: text("endpoint"), HTTP: client}, nil
	case "gcs":
		return objectstore.GCS{Bucket: text("bucket"), Key: text("serviceAccountKey"), Endpoint: text("endpoint"), HTTP: client}, nil
	}
	return nil, errors.New(kind + " resources are not object storage")
}

func (m *Module) config(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.role(w, r); !ok {
		return
	}
	c, userID, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the workspace's storage")
		return
	}
	if c.Configured {
		if _, _, err := m.Resources.ResolveAs(r.Context(), r.PathValue("id"), userID, "", c.ResourceID); err != nil {
			c.Error = err.Error()
		}
	}
	platform.JSON(w, 200, c)
}

var prefixPattern = func(s string) bool {
	return len(s) <= 200 && !strings.Contains(s, "..") && !strings.HasPrefix(s, "/") && !strings.ContainsAny(s, "\\\x00")
}

func (m *Module) configure(w http.ResponseWriter, r *http.Request) {
	role, ok := m.role(w, r)
	if !ok {
		return
	}
	if rank(role) < rank("admin") {
		platform.Error(w, 403, "Workspace admins choose the workspace's storage")
		return
	}
	var in ConfigInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Prefix = strings.Trim(strings.TrimSpace(in.Prefix), "/")
	if !prefixPattern(in.Prefix) {
		platform.Error(w, 400, "The prefix is a relative path of up to 200 characters, without ..")
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	u := workspaces.Caller(ctx)
	// The storage runs as whoever chooses it, so they must be able to use
	// the resource themselves.
	value, kind, err := m.Resources.ResolveAs(ctx, ws, u.ID, "", in.ResourceID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err = Store(kind, value, m.HTTP); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO workspace_storage(workspace_id,resource_id,prefix,configured_by,configured_by_name) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(workspace_id) DO UPDATE SET resource_id=$2,prefix=$3,configured_by=$4,configured_by_name=$5,configured_at=now()`, ws, in.ResourceID, in.Prefix, u.ID, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the storage")
		return
	}
	platform.Audit(m.DB, r, "workspace.storage.configure", ws, "success")
	m.config(w, r)
}

func (m *Module) unconfigure(w http.ResponseWriter, r *http.Request) {
	role, ok := m.role(w, r)
	if !ok {
		return
	}
	if rank(role) < rank("admin") {
		platform.Error(w, 403, "Workspace admins choose the workspace's storage")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM workspace_storage WHERE workspace_id::text=$1`, r.PathValue("id"))
	platform.Audit(m.DB, r, "workspace.storage.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, Config{})
}

// cleanKey checks a key: a relative path without "..", up to 1024 bytes.
func cleanKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 1024 || strings.HasPrefix(key, "/") || strings.ContainsAny(key, "\\\x00") {
		return "", errors.New("A key is a relative path of up to 1024 bytes")
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("A key has no empty, . or .. parts")
		}
	}
	return key, nil
}

func full(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "/" + key
}

// runJob is the run a request comes from, when made with a run token.
func (m *Module) runJob(r *http.Request) *string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "wmia_") {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	var job string
	if m.DB.QueryRow(r.Context(), `SELECT job_id::text FROM action_tokens WHERE digest=$1`, hex.EncodeToString(sum[:])).Scan(&job) != nil {
		return nil
	}
	return &job
}

func jobID(j *string) string {
	if j == nil {
		return ""
	}
	return *j
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.role(w, r); !ok {
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	store, c, err := m.open(ctx, ws, jobID(m.runJob(r)))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	q := r.URL.Query()
	prefix := strings.TrimLeft(q.Get("prefix"), "/")
	if strings.Contains(prefix, "..") {
		platform.Error(w, 400, "The prefix has no .. parts")
		return
	}
	base := ""
	if c.Prefix != "" {
		base = c.Prefix + "/"
	}
	limit := 200
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 1000 {
		limit = n
	}
	list, next, err := store.List(ctx, base+prefix, q.Get("page"), limit)
	if err != nil {
		platform.Error(w, 502, "The store refused the listing: "+err.Error())
		return
	}
	out := Listing{Objects: []Object{}, Next: next}
	keys := []string{}
	for _, o := range list {
		o.Key = strings.TrimPrefix(o.Key, base)
		out.Objects = append(out.Objects, Object{Object: o})
		keys = append(keys, o.Key)
	}
	rows, err := m.DB.Query(ctx, `SELECT key,written_by,written_job::text,written_at,reads,read_job::text,read_at FROM storage_assets WHERE workspace_id::text=$1 AND key=ANY($2)`, ws, keys)
	if err == nil {
		known := map[string]Object{}
		for rows.Next() {
			var o Object
			if rows.Scan(&o.Key, &o.WrittenBy, &o.WrittenJob, &o.WrittenAt, &o.Reads, &o.ReadJob, &o.ReadAt) == nil {
				known[o.Key] = o
			}
		}
		rows.Close()
		for i, o := range out.Objects {
			if k, ok := known[o.Key]; ok {
				k.Object = o.Object
				out.Objects[i] = k
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.role(w, r); !ok {
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	key, err := cleanKey(r.URL.Query().Get("key"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	job := m.runJob(r)
	store, c, err := m.open(ctx, ws, jobID(job))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	body, o, err := store.Get(ctx, full(c.Prefix, key))
	if errors.Is(err, objectstore.ErrNotFound) {
		platform.Error(w, 404, "No file "+key+" in this workspace's storage")
		return
	}
	if err != nil {
		platform.Error(w, 502, "The store refused the read: "+err.Error())
		return
	}
	defer body.Close()
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO storage_assets(workspace_id,key,reads,read_job,read_at) VALUES($1,$2,1,$3,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET reads=storage_assets.reads+1,read_job=$3,read_at=now()`, ws, key, job)
	// Files are served as downloads, never rendered with the app's origin.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(key)}))
	if o.ContentType != "" {
		w.Header().Set("X-WMI-Content-Type", o.ContentType)
	}
	if o.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(o.Size, 10))
	}
	_, _ = io.Copy(w, body)
}

func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	role, ok := m.role(w, r)
	if !ok {
		return
	}
	if rank(role) < rank("operator") {
		platform.Error(w, 403, "Operators, developers and workspace admins upload files")
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	key, err := cleanKey(r.URL.Query().Get("key"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if r.ContentLength > MaxUpload {
		platform.Error(w, 413, "Files sent through Core are at most 512 MiB")
		return
	}
	job := m.runJob(r)
	store, c, err := m.open(ctx, ws, jobID(job))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	body := http.MaxBytesReader(w, r.Body, MaxUpload)
	size := r.ContentLength
	if size < 0 {
		// Stores need the length up front: read bodies sent without one.
		data, err := io.ReadAll(body)
		if err != nil {
			platform.Error(w, 413, "Files sent through Core are at most 512 MiB")
			return
		}
		size = int64(len(data))
		body = io.NopCloser(bytes.NewReader(data))
	}
	if err = store.Put(ctx, full(c.Prefix, key), body, size, contentType); err != nil {
		platform.Error(w, 502, "The store refused the file: "+err.Error())
		return
	}
	u := workspaces.Caller(ctx)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO storage_assets(workspace_id,key,size,content_type,written_by,written_job,written_at) VALUES($1,$2,$3,$4,$5,$6,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET size=$3,content_type=$4,written_by=$5,written_job=$6,written_at=now()`, ws, key, size, contentType, u.Username, job)
	platform.Audit(m.DB, r, "workspace.storage.write", ws+"/"+key, "success")
	platform.JSON(w, 200, FileRef{S3: key, Size: size, ContentType: contentType})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	role, ok := m.role(w, r)
	if !ok {
		return
	}
	if rank(role) < rank("developer") {
		platform.Error(w, 403, "Developers and workspace admins delete files")
		return
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	key, err := cleanKey(r.URL.Query().Get("key"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	store, c, err := m.open(ctx, ws, jobID(m.runJob(r)))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if err = store.Delete(ctx, full(c.Prefix, key)); err != nil {
		platform.Error(w, 502, "The store refused the deletion: "+err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM storage_assets WHERE workspace_id::text=$1 AND key=$2`, ws, key)
	platform.Audit(m.DB, r, "workspace.storage.delete", ws+"/"+key, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
