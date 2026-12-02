// Package imports brings a Komodo or Portainer installation into
// WeManageIt. An import reads the source once (through its API, or Komodo
// resource TOML), keeps what it found encrypted, and shows a plan: every
// server to map to a WeManageIt environment and every resource with its
// status. Applying the selected items runs as an execution that creates
// them through WeManageIt's own API as the importing administrator, so the
// usual validation, encryption and audit records apply. Existing resources
// are never changed.
package imports

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/migrate"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// API is Core's API router, called in-process as the administrator who
	// applies the import.
	API http.Handler
	// CreateContainer creates a container immediately (containers.Module.CreateNow).
	CreateContainer func(ctx context.Context, environmentID string, in containers.CreateInput, out io.Writer) (string, error)
	// CreateUser creates a disabled account (auth.Module.ImportUser).
	CreateUser func(ctx context.Context, actor platform.User, username, role string) (string, error)
	// Recent requires a recent browser sign-in before accounts are imported.
	Recent func(w http.ResponseWriter, r *http.Request) bool
	// Client reads the source; tests replace it.
	Client *http.Client
}

// Source is what to read: Komodo through its API (address, key and
// secret) or resource TOML files, or Portainer through its API (address and
// access token). Credentials are used once and not stored.
type Source struct {
	Source  string `json:"source"`
	Address string `json:"address"`
	Key     string `json:"key,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Token   string `json:"token,omitempty"`
	Files   []File `json:"files,omitempty"`
}

type File struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Server is a source server or environment and the WeManageIt environment
// it maps to.
type Server struct {
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Connection    string   `json:"connection"`
	Tags          []string `json:"tags"`
	EnvironmentID string   `json:"environmentId"`
	Environment   string   `json:"environment"`
}

// Item is one importable resource and what applying it would do.
type Item struct {
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Server string `json:"server,omitempty"`
	// Status is new, exists, unmapped or unsupported.
	Status   string   `json:"status"`
	Detail   string   `json:"detail"`
	Notes    []string `json:"notes"`
	Selected bool     `json:"selected"`
	Result   *Result  `json:"result,omitempty"`
}

// Result is what applying an item did: created, skipped or failed.
type Result struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	ID      string `json:"id,omitempty"`
}

// Import is a scanned source and its plan.
type Import struct {
	ID        string     `json:"id"`
	Source    string     `json:"source"`
	Address   string     `json:"address"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	Version   int        `json:"version"`
	JobID     string     `json:"jobId"`
	AppliedAt *time.Time `json:"appliedAt"`
	Servers   []Server   `json:"servers"`
	Items     []Item     `json:"items"`
	Notes     []string   `json:"notes"`
}

// Summary is an import in the list.
type Summary struct {
	ID        string     `json:"id"`
	Source    string     `json:"source"`
	Address   string     `json:"address"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	AppliedAt *time.Time `json:"appliedAt"`
	Items     int        `json:"items"`
}

// Mapping chooses environments for source servers ("" leaves one unmapped).
type Mapping struct {
	Servers map[string]string `json:"servers"`
	Version int               `json:"version"`
}

// Apply selects items by key. Deploy starts containers and deploys stacks
// that ran at the source, when the target environment does not already run
// them.
type Apply struct {
	Items   []string `json:"items"`
	Deploy  bool     `json:"deploy"`
	Version int      `json:"version"`
}

type run struct {
	ImportID string   `json:"importId"`
	Items    []string `json:"items"`
	Deploy   bool     `json:"deploy"`
}

const schema = `CREATE TABLE imports(id uuid PRIMARY KEY,source text NOT NULL CHECK(source IN ('komodo','portainer')),address text NOT NULL DEFAULT '',
 inventory text NOT NULL,mapping jsonb NOT NULL DEFAULT '{}',results jsonb NOT NULL DEFAULT '{}',job_id uuid,version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),applied_at timestamptz);`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.imports.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='imports' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('imports',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, Jobs: queue}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("import.apply", m.execute)
	mux.HandleFunc("GET /api/imports", m.list)
	mux.HandleFunc("POST /api/imports", m.scan)
	mux.HandleFunc("GET /api/imports/{id}", m.get)
	mux.HandleFunc("PUT /api/imports/{id}/mapping", m.mapping)
	mux.HandleFunc("POST /api/imports/{id}/apply", m.apply)
	mux.HandleFunc("DELETE /api/imports/{id}", m.remove)
}

func (m *Module) client() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// read reads a source into an inventory.
func (m *Module) read(ctx context.Context, in Source) (migrate.Inventory, error) {
	switch in.Source {
	case "komodo":
		if len(in.Files) > 0 {
			files := map[string][]byte{}
			total := 0
			for _, f := range in.Files {
				total += len(f.Content)
				files[f.Name] = []byte(f.Content)
			}
			if total > 16<<20 {
				return migrate.Inventory{}, errors.New("Upload at most 16 MiB of TOML")
			}
			return migrate.KomodoFiles(files)
		}
		if in.Key == "" || in.Secret == "" {
			return migrate.Inventory{}, errors.New("Enter a Komodo API key and secret, or upload resource TOML")
		}
		return migrate.KomodoClient{HTTP: m.client(), Address: in.Address, Key: in.Key, Secret: in.Secret}.Inventory(ctx)
	case "portainer":
		if in.Token == "" {
			return migrate.Inventory{}, errors.New("Enter a Portainer access token")
		}
		return migrate.PortainerClient{HTTP: m.client(), Address: in.Address, Token: in.Token}.Inventory(ctx)
	}
	return migrate.Inventory{}, errors.New("Choose Komodo or Portainer")
}

func (m *Module) scan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Source
	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Address = strings.TrimRight(strings.TrimSpace(in.Address), "/")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	inv, err := m.read(ctx, in)
	if err != nil {
		platform.Audit(m.DB, r, "import.scan", in.Source, "failed")
		slog.ErrorContext(r.Context(), "Import: reading the source failed", "source", in.Source, "error", err, "request_id", platform.RequestID(r.Context()))
		// 400, not 502: proxies such as Cloudflare replace 502 responses with
		// their own page, hiding why the source could not be read.
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Address == "" {
		inv.Address = "uploaded files"
	}
	raw, _ := json.Marshal(inv)
	id := platform.ID()
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO imports(id,source,address,inventory,created_by) VALUES($1,$2,$3,$4,$5)`, id, in.Source, inv.Address, m.Vault.Seal(string(raw)), platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the import")
		return
	}
	platform.Audit(m.DB, r, "import.scan", id, "success")
	out, err := m.load(r.Context(), r, id)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

type stored struct {
	inv     migrate.Inventory
	mapping map[string]string
	results map[string]Result
	version int
	jobID   string
	summary Summary
}

func (m *Module) stored(ctx context.Context, id string) (stored, error) {
	var s stored
	var sealed string
	var mapping, results []byte
	var job *string
	err := m.DB.QueryRow(ctx, `SELECT id,source,address,inventory,mapping,results,version,job_id::text,created_by,created_at,applied_at FROM imports WHERE id::text=$1`, id).
		Scan(&s.summary.ID, &s.summary.Source, &s.summary.Address, &sealed, &mapping, &results, &s.version, &job, &s.summary.CreatedBy, &s.summary.CreatedAt, &s.summary.AppliedAt)
	if err != nil {
		return s, err
	}
	if job != nil {
		s.jobID = *job
	}
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &s.inv)
	}
	if err != nil {
		return s, errors.New("Could not read the saved import")
	}
	_ = json.Unmarshal(mapping, &s.mapping)
	_ = json.Unmarshal(results, &s.results)
	if s.mapping == nil {
		s.mapping = map[string]string{}
	}
	return s, nil
}

// load builds an import's current plan.
func (m *Module) load(ctx context.Context, r *http.Request, id string) (Import, error) {
	s, err := m.stored(ctx, id)
	if err != nil {
		return Import{}, err
	}
	p, err := m.plan(ctx, platform.CurrentUser(r), s)
	if err != nil {
		return Import{}, err
	}
	out := Import{ID: s.summary.ID, Source: s.summary.Source, Address: s.summary.Address, Title: s.inv.Title, CreatedAt: s.summary.CreatedAt, CreatedBy: s.summary.CreatedBy,
		Version: s.version, JobID: s.jobID, AppliedAt: s.summary.AppliedAt, Servers: p.servers, Items: p.items, Notes: s.inv.Notes}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	return out, nil
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.load(r.Context(), r, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Import not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,source,address,created_by,created_at,applied_at,(SELECT count(*) FROM jsonb_object_keys(results)) FROM imports ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		platform.Error(w, 500, "Could not load imports")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Summary, error) {
		var s Summary
		err := row.Scan(&s.ID, &s.Source, &s.Address, &s.CreatedBy, &s.CreatedAt, &s.AppliedAt, &s.Items)
		return s, err
	})
	if err != nil {
		platform.Error(w, 500, "Could not read imports")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) mapping(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Mapping
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.stored(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Import not found")
		return
	}
	known := map[string]bool{}
	for _, srv := range s.inv.Servers {
		known[srv.Name] = true
	}
	for name, env := range in.Servers {
		if !known[name] {
			platform.Error(w, 400, "Unknown source server "+name)
			return
		}
		if env == "" {
			continue
		}
		var kind string
		if err := m.DB.QueryRow(r.Context(), `SELECT kind FROM environments WHERE id::text=$1`, env).Scan(&kind); err != nil || kind != "docker" {
			platform.Error(w, 400, "Map servers to Docker environments")
			return
		}
	}
	raw, _ := json.Marshal(in.Servers)
	tag, err := m.DB.Exec(r.Context(), `UPDATE imports SET mapping=$2,version=version+1 WHERE id::text=$1 AND version=$3`, r.PathValue("id"), raw, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The import changed; reload it and try again")
		return
	}
	out, err := m.load(r.Context(), r, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) apply(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Apply
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	s, err := m.stored(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Import not found")
		return
	}
	if s.version != in.Version {
		platform.Error(w, 409, "The import changed; reload it and review it again")
		return
	}
	if len(in.Items) == 0 || len(in.Items) > 5000 {
		platform.Error(w, 400, "Select the items to import")
		return
	}
	// Importing accounts needs a recent sign-in, checked once: a step-up
	// proof is single-use.
	if m.Recent != nil && slices.ContainsFunc(in.Items, func(key string) bool { return strings.HasPrefix(key, "user:") }) && !m.Recent(w, r) {
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "import.apply", "import:"+id, "Import from "+s.summary.Source+" ("+s.summary.Address+")", run{ImportID: id, Items: in.Items, Deploy: in.Deploy})
	if err == nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE imports SET job_id=$2 WHERE id=$1`, id, j.ID)
		platform.Audit(m.DB, r, "import.apply", id, "queued")
	}
	jobs.Accepted(w, j, err)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM imports WHERE id::text=$1 AND NOT EXISTS(SELECT 1 FROM jobs WHERE id=imports.job_id AND state IN ('pending','running'))`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Import not found, or it is being applied")
		return
	}
	platform.Audit(m.DB, r, "import.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
