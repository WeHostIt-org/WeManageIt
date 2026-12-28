package docs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Importing a wiki into a space. An import is a background job in steps,
// each one short transaction, so a large wiki is read and written in
// parts and a restart carries on where it stopped:
//
//  1. reading: the source (an uploaded archive, a repository of the Git
//     integration, or the Wiki.js API with a stored Credential) is read
//     into the job's items, nothing yet written to the space;
//  2. ready: the preview says what will be created, updated or left, which
//     pages import as private and why, the secrets found, and what cannot
//     be carried over as it was;
//  3. running, once a space administrator starts it: pages are written
//     parents first, uploads with the first page that shows them;
//  4. done; undo then moves the pages the import created to the trash and
//     puts back the pages it changed.
//
// Rights are never wider than in the source: a page imports readable by
// the space's readers only when the source says guests may read it (the
// API's Guests rules); every other page (files carry no rights) gets a
// deny for everyone, so only the space's administrators see it until they
// open it. A page holding something that looks like a secret imports as
// private too, and the preview names it (the kind and line, never the
// value). Imports can be repeated: docs_import_map remembers which page
// each source path became, so a page is updated rather than duplicated,
// and a page changed here since the last import is left as it is and
// reported. Old addresses are kept as aliases where they can be, and the
// redirect map lists every old address with its new one.

// ImportInput starts reading a source (uploads use /imports/upload).
type ImportInput struct {
	SpaceID string `json:"spaceId"`
	// Source is git or api.
	Source string `json:"source"`
	// Root is the folder holding the wiki (Git and archives); Locale the
	// language folder or language to read, when the wiki has several.
	Root         string `json:"root"`
	Locale       string `json:"locale"`
	RepositoryID string `json:"repositoryId"`
	URL          string `json:"url"`
	WorkspaceID  string `json:"workspaceId"`
	CredentialID string `json:"credentialId"`
	// History brings each new page's earlier versions (API only).
	History bool `json:"history"`
}

// importOptions are kept with the job.
type importOptions struct {
	Root         string `json:"root,omitempty"`
	Locale       string `json:"locale,omitempty"`
	RepositoryID string `json:"repositoryId,omitempty"`
	URL          string `json:"url,omitempty"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	CredentialID string `json:"credentialId,omitempty"`
	History      bool   `json:"history,omitempty"`
}

// ImportCounts sum up an import.
type ImportCounts struct {
	Pages     int `json:"pages"`
	Assets    int `json:"assets"`
	Create    int `json:"create"`
	Update    int `json:"update"`
	Unchanged int `json:"unchanged"`
	Conflict  int `json:"conflict"`
	InTrash   int `json:"inTrash"`
	Private   int `json:"private"`
	Secrets   int `json:"secrets"`
	Converted int `json:"converted"`
	Folders   int `json:"folders"`
	Issues    int `json:"issues"`
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Kept      int `json:"kept"`
	Failed    int `json:"failed"`
	Undone    int `json:"undone"`
}

// ImportJob is an import as people see it.
type ImportJob struct {
	ID            string       `json:"id"`
	SpaceID       string       `json:"spaceId"`
	SpaceKey      string       `json:"spaceKey"`
	SpaceName     string       `json:"spaceName"`
	Source        string       `json:"source"`
	Label         string       `json:"label"`
	Root          string       `json:"root,omitempty"`
	Locale        string       `json:"locale,omitempty"`
	State         string       `json:"state"`
	Phase         string       `json:"phase,omitempty"`
	Done          int          `json:"done"`
	Total         int          `json:"total"`
	Counts        ImportCounts `json:"counts"`
	Notes         []string     `json:"notes"`
	Error         string       `json:"error,omitempty"`
	CreatedByName string       `json:"createdByName"`
	CreatedAt     time.Time    `json:"createdAt"`
	StartedAt     *time.Time   `json:"startedAt,omitempty"`
	FinishedAt    *time.Time   `json:"finishedAt,omitempty"`
	Items         []ImportItem `json:"items,omitempty"`
	// More is how many items are not listed (see the report).
	More int `json:"more,omitempty"`
}

// ImportItem is one page or upload of an import.
type ImportItem struct {
	Kind       string   `json:"kind"`
	SourcePath string   `json:"sourcePath"`
	Title      string   `json:"title,omitempty"`
	DocsPath   string   `json:"docsPath,omitempty"`
	Plan       string   `json:"plan"`
	Result     string   `json:"result,omitempty"`
	ResultNote string   `json:"resultNote,omitempty"`
	Private    bool     `json:"private"`
	Author     string   `json:"author,omitempty"`
	Notes      []string `json:"notes"`
	Secrets    []string `json:"secrets"`
	PageID     string   `json:"pageId,omitempty"`
	Size       int      `json:"size,omitempty"`
}

// itemMeta is what a page brings besides its text.
type itemMeta struct {
	Tags        []string `json:"tags,omitempty"`
	Author      string   `json:"author,omitempty"`
	Created     string   `json:"created,omitempty"`
	Updated     string   `json:"updated,omitempty"`
	Description string   `json:"description,omitempty"`
	Format      string   `json:"format,omitempty"`
	Published   bool     `json:"published"`
	// Folder marks a page made to hold the pages under it.
	Folder bool `json:"folder,omitempty"`
	// History is the page's earlier versions in the wiki, oldest first.
	// It is kept in its own column (docs_import_items.history), read only
	// when the page is created and cleared after, never in lists.
	History []oldVersion `json:"-"`
}

const (
	importPagesPerStep  = 25
	importAssetsPerStep = 20
	maxImportItemsShown = 1000
	// importedFiles is the source path of the page holding uploads no page
	// shows, so they are not lost.
	importedFiles = ".imported-files"
)

// importSpace is the space of an import, for its administrators only.
func (m *Module) importSpace(ctx context.Context, v Viewer, ref string) (*world, error) {
	wd, err := m.loadWorld(ctx, v, ref, false)
	if err != nil {
		return nil, err
	}
	if wd.spaceLevel() < Admin {
		if wd.spaceLevel() == None && !wd.reach {
			return nil, errNotFound
		}
		return nil, refuse(403, "Only the space's administrators may import into it")
	}
	return wd, nil
}

func (m *Module) createImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	wd, err := m.importSpace(ctx, m.viewer(r), in.SpaceID)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	opts := importOptions{Root: strings.Trim(strings.TrimSpace(in.Root), "/"), Locale: strings.TrimSpace(in.Locale)}
	if err := checkImportOptions(opts); err != nil {
		fail(w, err, "Import")
		return
	}
	label := ""
	switch in.Source {
	case "git":
		if m.GitFiles == nil {
			platform.Error(w, 409, "Git repositories are not available here")
			return
		}
		if !uuidPattern.MatchString(in.RepositoryID) || !m.mayCall(r, "GET", "/api/git/repositories/"+in.RepositoryID+"/snapshot") {
			platform.Error(w, 404, "Repository not found")
			return
		}
		opts.RepositoryID = in.RepositoryID
		label = "Git repository"
	case "api":
		if m.Credentials == nil {
			platform.Error(w, 409, "Credentials are not available here")
			return
		}
		base, err := wikiAPIBase(in.URL)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if !uuidPattern.MatchString(in.CredentialID) || in.WorkspaceID == "" || len(in.WorkspaceID) > 64 {
			platform.Error(w, 400, "Choose the workspace and the Credential holding the wiki's API key")
			return
		}
		// The person's use of the Credential is checked now and on every
		// request the import makes with it.
		use := credentials.Use{Workspace: in.WorkspaceID, UserID: platform.CurrentUser(r).ID, Credential: in.CredentialID, Flow: "Docs import"}
		if _, err := m.Credentials.Describe(ctx, use); err != nil {
			platform.Error(w, 404, "Credential not found")
			return
		}
		opts.URL, opts.WorkspaceID, opts.CredentialID, opts.History = base, in.WorkspaceID, in.CredentialID, in.History
		label = base
	default:
		platform.Error(w, 400, "source is git or api; upload an archive to /api/docs/imports/upload")
		return
	}
	job, err := m.newImport(ctx, r, wd, in.Source, label, opts, "", 0)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, job)
}

func checkImportOptions(o importOptions) error {
	if o.Root != "" {
		if _, ok := cleanSourcePath(o.Root); !ok {
			return refuse(400, "The folder is a path inside the source, such as wiki or docs/wiki")
		}
	}
	if o.Locale != "" && !localeFolder.MatchString(o.Locale) {
		return refuse(400, "The language is a code such as en or pt-br")
	}
	return nil
}

// uploadImport takes an archive: a Wiki.js Git storage folder, disk
// storage or backup, as zip, tar or tar.gz.
func (m *Module) uploadImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	wd, err := m.importSpace(ctx, m.viewer(r), q.Get("space"))
	if err != nil {
		fail(w, err, "Space")
		return
	}
	opts := importOptions{Root: strings.Trim(strings.TrimSpace(q.Get("root")), "/"), Locale: strings.TrimSpace(q.Get("locale"))}
	if err := checkImportOptions(opts); err != nil {
		fail(w, err, "Import")
		return
	}
	if r.ContentLength > importMaxArchive {
		platform.Error(w, 413, fmt.Sprintf("Archives are at most %d MB; import a large wiki from its Git repository or in parts", importMaxArchive>>20))
		return
	}
	// Refuse before the upload is read when the tenant or person is at
	// their limits already.
	t := tenantOf(ctx)
	if err := importQuota(ctx, m.DB, t, platform.CurrentUser(r).ID, "", max(r.ContentLength, 0)); err != nil {
		fail(w, err, "Import")
		return
	}
	// The archive is stored as it arrives and read entry by entry later:
	// it is never held in memory whole.
	id := platform.ID()
	size, err := m.spoolUpload(ctx, w, http.MaxBytesReader(w, r.Body, importMaxArchive+1), t, id, importMaxArchive)
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, errNotArchive) || (err == nil && size == 0):
		platform.Error(w, 415, errNotArchive.Error())
		return
	case errors.Is(err, errUploadBusy):
		platform.Error(w, 503, "Docs is receiving many uploads at once; try again shortly")
		return
	case errors.Is(err, errUploadSlow):
		platform.Error(w, 408, "The upload arrived too slowly; try again")
		return
	case errors.As(err, &tooBig) || (err != nil && err.Error() == "too large") || size > importMaxArchive:
		m.dropChunks(context.WithoutCancel(ctx), t, id)
		platform.Error(w, 413, fmt.Sprintf("Archives are at most %d MB; import a large wiki from its Git repository or in parts", importMaxArchive>>20))
		return
	case err != nil:
		fail(w, err, "Import")
		return
	}
	job, err := m.newImport(ctx, r, wd, "upload", cleanName(q.Get("name")), opts, id, size)
	if err != nil {
		m.dropChunks(context.WithoutCancel(ctx), t, id)
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, job)
}

// readArchiveHead only checks the archive is one of the kinds read.
func readArchiveHead(data []byte) (string, int, error) {
	switch {
	case len(data) > 4 && (string(data[:4]) == "PK\x03\x04" || string(data[:4]) == "PK\x05\x06"):
		return "zip", 0, nil
	case len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b:
		return "tar.gz", 0, nil
	case len(data) > 262 && string(data[257:262]) == "ustar":
		return "tar", 0, nil
	}
	return "", 0, errNotArchive
}

const (
	// maxActiveImports is how many unfinished imports (read, waiting with
	// a preview, written or undone) a tenant has at once; maxPersonImports
	// how many one person has.
	maxActiveImports = 3
	maxPersonImports = 2
	// maxImportStore is how much unfinished imports of a tenant hold.
	maxImportStore = 1 << 30
	// importUndoDays is how long a finished import can be undone; a preview
	// nobody starts expires after importReadyDays.
	importUndoDays  = 30
	importReadyDays = 3
)

// unfinished are the states of an import that holds data.
const unfinished = `('reading','ready','running','undoing')`

// clearImportData drops what an import no longer needs once it ends: the
// archive and the items' text and bytes. The report, the redirect map and
// undo need only the items' paths, results and revisions.
func clearImportData(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, t int64, id string) error {
	if _, err := q.Exec(ctx, `UPDATE docs_import_jobs SET archive=NULL WHERE tenant_id=$1 AND id=$2`, t, id); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `DELETE FROM docs_import_chunks WHERE tenant_id=$1 AND job_id=$2`, t, id); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `UPDATE docs_import_items SET body='',data=NULL,history=NULL WHERE tenant_id=$1 AND job_id=$2 AND (body<>'' OR data IS NOT NULL OR history IS NOT NULL)`, t, id)
	return err
}

// expireImports ends previews nobody started in time.
func (m *Module) expireImports(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `UPDATE docs_import_jobs SET state='cancelled',error='The preview expired; read the source again to import it',finished_at=now(),updated_at=now(),archive=NULL
 WHERE state='ready' AND updated_at<now()-make_interval(days=>$1) RETURNING tenant_id,id::text`, importReadyDays)
	if err != nil {
		return err
	}
	type job struct {
		t  int64
		id string
	}
	var list []job
	for rows.Next() {
		var j job
		if rows.Scan(&j.t, &j.id) == nil {
			list = append(list, j)
		}
	}
	rows.Close()
	for _, j := range list {
		if err := clearImportData(tenant.With(ctx, tenant.ID(j.t)), m.DB, j.t, j.id); err != nil {
			return err
		}
	}
	// Chunks of an upload that never became an import (Core stopped
	// while it arrived).
	_, err = m.DB.Exec(ctx, `DELETE FROM docs_import_chunks c WHERE created_at<now()-interval '1 hour' AND NOT EXISTS(SELECT 1 FROM docs_import_jobs j WHERE j.tenant_id=c.tenant_id AND j.id=c.job_id)`)
	return err
}

// importQuota refuses a new import when the person or the tenant has too
// many unfinished, or unfinished imports would hold too much data with
// adding more bytes. except is an upload's own job, whose stored archive
// adding already counts.
func importQuota(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, t int64, userID, except string, adding int64) error {
	var active, mine int
	var stored int64
	if err := q.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE created_by=$2),
 COALESCE(sum(octet_length(archive)),0)+COALESCE((SELECT sum(octet_length(i.body)+COALESCE(octet_length(i.data),0)) FROM docs_import_items i JOIN docs_import_jobs k ON k.tenant_id=i.tenant_id AND k.id=i.job_id WHERE i.tenant_id=$1 AND k.state IN `+unfinished+`),0)
 +COALESCE((SELECT sum(octet_length(c.data)) FROM docs_import_chunks c WHERE c.tenant_id=$1 AND c.job_id::text<>$3),0)
 FROM docs_import_jobs WHERE tenant_id=$1 AND state IN `+unfinished, t, userID, except).Scan(&active, &mine, &stored); err != nil {
		return err
	}
	switch {
	case mine >= maxPersonImports:
		return refuse(429, fmt.Sprintf("You have %s that have not finished; start, cancel or finish one first", plural(mine, "import", "imports")))
	case active >= maxActiveImports:
		return refuse(429, fmt.Sprintf("%s have not finished yet; start, cancel or finish one first", plural(active, "import", "imports")))
	case stored+adding > maxImportStore:
		return refuse(429, "Unfinished imports hold too much data; start, cancel or finish one first")
	}
	return nil
}

// newImport starts an import. An upload's archive is stored already, as
// the chunks of job id (archiveSize bytes); other sources pass "" and 0.
func (m *Module) newImport(ctx context.Context, r *http.Request, wd *world, source, label string, opts importOptions, id string, archiveSize int64) (ImportJob, error) {
	u := platform.CurrentUser(r)
	t := tenantOf(ctx)
	if id == "" {
		id = platform.ID()
	}
	o, _ := json.Marshal(opts)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.docs.imports:' || $1::bigint::text))`, t); err != nil {
			return err
		}
		if err := importQuota(ctx, tx, t, u.ID, id, archiveSize); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO docs_import_jobs(id,tenant_id,space_id,source,label,options,created_by,created_by_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, t, wd.space.ID, source, label, o, u.ID, u.Username)
		return err
	})
	if err != nil {
		return ImportJob{}, err
	}
	platform.Audit(m.DB, r, "docs.import.create", id, "success")
	m.wakeUp()
	return m.importJob(ctx, wd, id, false)
}

const importColumns = `j.id::text,j.space_id::text,s.key,s.name,j.source,j.label,j.options,j.state,j.phase,j.cursor,j.total,j.counts,j.notes,j.error,j.created_by_name,j.created_at,j.started_at,j.finished_at`

func scanImport(row pgx.Row) (ImportJob, error) {
	var j ImportJob
	var opts, counts []byte
	if err := row.Scan(&j.ID, &j.SpaceID, &j.SpaceKey, &j.SpaceName, &j.Source, &j.Label, &opts, &j.State, &j.Phase, &j.Done, &j.Total, &counts, &j.Notes, &j.Error, &j.CreatedByName, &j.CreatedAt, &j.StartedAt, &j.FinishedAt); err != nil {
		return j, err
	}
	var o importOptions
	_ = json.Unmarshal(opts, &o)
	_ = json.Unmarshal(counts, &j.Counts)
	j.Root, j.Locale = o.Root, o.Locale
	if j.Notes == nil {
		j.Notes = []string{}
	}
	return j, nil
}

// importJob reads a job of wd's space, with its items when asked.
func (m *Module) importJob(ctx context.Context, wd *world, id string, items bool) (ImportJob, error) {
	if !uuidPattern.MatchString(id) {
		return ImportJob{}, errNotFound
	}
	t := tenantOf(ctx)
	j, err := scanImport(m.DB.QueryRow(ctx, `SELECT `+importColumns+` FROM docs_import_jobs j JOIN docs_spaces s ON s.id=j.space_id AND s.tenant_id=j.tenant_id WHERE j.tenant_id=$1 AND j.id=$2 AND j.space_id=$3`, t, id, wd.space.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, errNotFound
	}
	if err != nil || !items {
		return j, err
	}
	// Items needing attention first, then the rest in the order they run.
	rows, err := m.DB.Query(ctx, `SELECT kind,source_path,title,docs_path,plan,result,result_note,private,meta,notes,secrets,COALESCE(page_id::text,''),size FROM docs_import_items
 WHERE tenant_id=$1 AND job_id=$2 ORDER BY (cardinality(notes)>0 OR cardinality(secrets)>0 OR plan IN ('conflict','trash') OR result IN ('failed','kept')) DESC,ord,seq LIMIT $3`, t, id, maxImportItemsShown)
	if err != nil {
		return j, err
	}
	j.Items, err = pgx.CollectRows(rows, scanImportItem)
	if err != nil {
		return j, err
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2`, t, id).Scan(&n); err == nil && n > len(j.Items) {
		j.More = n - len(j.Items)
	}
	return j, nil
}

func scanImportItem(row pgx.CollectableRow) (ImportItem, error) {
	var it ImportItem
	var meta []byte
	if err := row.Scan(&it.Kind, &it.SourcePath, &it.Title, &it.DocsPath, &it.Plan, &it.Result, &it.ResultNote, &it.Private, &meta, &it.Notes, &it.Secrets, &it.PageID, &it.Size); err != nil {
		return it, err
	}
	var md itemMeta
	_ = json.Unmarshal(meta, &md)
	it.Author = md.Author
	if it.Notes == nil {
		it.Notes = []string{}
	}
	if it.Secrets == nil {
		it.Secrets = []string{}
	}
	return it, nil
}

func (m *Module) listImports(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.importSpace(ctx, m.viewer(r), r.URL.Query().Get("space"))
	if err != nil {
		fail(w, err, "Space")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+importColumns+` FROM docs_import_jobs j JOIN docs_spaces s ON s.id=j.space_id AND s.tenant_id=j.tenant_id WHERE j.tenant_id=$1 AND j.space_id=$2 ORDER BY j.created_at DESC LIMIT 50`, tenantOf(ctx), wd.space.ID)
	if err != nil {
		fail(w, err, "Imports")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ImportJob, error) { return scanImport(row) })
	if err != nil {
		fail(w, err, "Imports")
		return
	}
	platform.JSON(w, 200, out)
}

// jobSpace finds the space of an import, for its administrators.
func (m *Module) jobSpace(r *http.Request) (*world, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		return nil, errNotFound
	}
	var space string
	if err := m.DB.QueryRow(ctx, `SELECT space_id::text FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id).Scan(&space); err != nil {
		return nil, errNotFound
	}
	wd, err := m.importSpace(ctx, m.viewer(r), space)
	if err != nil {
		// Nothing about another space's imports for people who do not
		// administer it.
		return nil, errNotFound
	}
	return wd, nil
}

func (m *Module) getImport(w http.ResponseWriter, r *http.Request) {
	wd, err := m.jobSpace(r)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	j, err := m.importJob(r.Context(), wd, r.PathValue("id"), true)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 200, j)
}

// moveImport changes a job's state when it is in one of from.
func (m *Module) moveImport(w http.ResponseWriter, r *http.Request, from []string, to, action, refusal string) {
	wd, err := m.jobSpace(r)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var state string
		if err := tx.QueryRow(ctx, `SELECT state FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, t, id).Scan(&state); err != nil {
			return err
		}
		ok := false
		for _, f := range from {
			ok = ok || f == state
		}
		if !ok {
			return refuse(409, refusal)
		}
		if to == "undoing" {
			var recent bool
			if err := tx.QueryRow(ctx, `SELECT COALESCE(finished_at>now()-make_interval(days=>$3),true) FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2`, t, id, importUndoDays).Scan(&recent); err != nil {
				return err
			}
			if !recent {
				return refuse(409, fmt.Sprintf("Imports can be undone for %d days after they finish; restore or move pages by hand instead", importUndoDays))
			}
		}
		set := `state=$3,updated_at=now()`
		var args []any
		switch to {
		case "running":
			set += `,cursor=0,started_at=now(),error=''`
		case "undoing":
			// Any administrator of the space may undo an import; the undo
			// runs with their rights.
			u := platform.CurrentUser(r)
			set += `,cursor=0,error='',undo_by=$4,undo_by_name=$5`
			args = append(args, u.ID, u.Username)
		case "cancelled":
			set += `,finished_at=now(),archive=NULL`
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_import_jobs SET `+set+` WHERE tenant_id=$1 AND id=$2`, append([]any{t, id, to}, args...)...); err != nil {
			return err
		}
		if to == "cancelled" {
			return clearImportData(ctx, tx, t, id)
		}
		return nil
	})
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.Audit(m.DB, r, action, id, "success")
	m.wakeUp()
	j, err := m.importJob(ctx, wd, id, false)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 200, j)
}

func (m *Module) startImport(w http.ResponseWriter, r *http.Request) {
	m.moveImport(w, r, []string{"ready"}, "running", "docs.import.start", "Only an import whose preview is ready can start")
}

func (m *Module) cancelImport(w http.ResponseWriter, r *http.Request) {
	m.moveImport(w, r, []string{"reading", "ready", "running"}, "cancelled", "docs.import.cancel", "This import has finished; undo it instead")
}

func (m *Module) undoImport(w http.ResponseWriter, r *http.Request) {
	m.moveImport(w, r, []string{"done", "failed", "cancelled"}, "undoing", "docs.import.undo", "Only a finished import can be undone")
}

// csvCell keeps a cell from being read as a formula by a spreadsheet.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func writeCSV(w http.ResponseWriter, name string, header []string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	c := csv.NewWriter(w)
	_ = c.Write(header)
	for _, r := range rows {
		for i := range r {
			r[i] = csvCell(r[i])
		}
		_ = c.Write(r)
	}
	c.Flush()
}

// importReport is every item of an import as CSV.
func (m *Module) importReport(w http.ResponseWriter, r *http.Request) {
	wd, err := m.jobSpace(r)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT kind,source_path,title,docs_path,plan,result,result_note,private,meta,notes,secrets,COALESCE(page_id::text,''),size FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 ORDER BY ord,seq`, tenantOf(ctx), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Import")
		return
	}
	items, err := pgx.CollectRows(rows, scanImportItem)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	out := make([][]string, 0, len(items))
	for _, it := range items {
		rights := "Space readers"
		if it.Private {
			rights = "Private"
		}
		if it.Kind == "asset" {
			rights = "As its page"
		}
		out = append(out, []string{it.Kind, it.SourcePath, it.Title, it.DocsPath, it.Plan, it.Result, it.ResultNote, rights, it.Author, strings.Join(it.Notes, "; "), strings.Join(it.Secrets, "; ")})
	}
	_ = wd
	writeCSV(w, "import-report.csv", []string{"Kind", "Source Path", "Title", "Docs Path", "Plan", "Result", "Result Note", "Rights", "Author", "Notes", "Secrets Found"}, out)
}

// importRedirects is the map from the wiki's old addresses to the pages'
// new ones, for the web server that took the old wiki's address.
func (m *Module) importRedirects(w http.ResponseWriter, r *http.Request) {
	wd, err := m.jobSpace(r)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	ctx := r.Context()
	var opts []byte
	_ = m.DB.QueryRow(ctx, `SELECT options FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), r.PathValue("id")).Scan(&opts)
	var o importOptions
	_ = json.Unmarshal(opts, &o)
	rows, err := m.DB.Query(ctx, `SELECT source_path,COALESCE(NULLIF(placed,''),docs_path),alias FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND docs_path<>'' AND source_path NOT LIKE '.%' ORDER BY ord`, tenantOf(ctx), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Import")
		return
	}
	var out [][]string
	for rows.Next() {
		var src, dst, alias string
		if rows.Scan(&src, &dst, &alias) != nil {
			continue
		}
		old := "/" + src
		if o.Locale != "" {
			old = "/" + o.Locale + "/" + src
		}
		kept := "No"
		if alias != "" {
			kept = "Yes"
		}
		out = append(out, []string{old, "/" + dst, "#docs/" + wd.space.Key + "/" + dst, kept})
	}
	rows.Close()
	writeCSV(w, "redirect-map.csv", []string{"Old Address", "Path in Space", "Docs Address", "Old Path Kept As Alias"}, out)
}

// --- Background steps ---------------------------------------------------

// importRow is a job as the background steps need it.
type importRow struct {
	id, space, source, state, phase string
	t                               int64
	opts                            importOptions
	queue                           []byte
	cursor, total                   int
	createdBy, createdByName        string
	undoBy, undoByName              string
	notes                           []string
}

// importBatch does one step of one import. Each step locks its job, so
// several Core nodes never work on the same import at once.
func (m *Module) importBatch(ctx context.Context) (int, error) {
	worked := 0
	if err := m.expireImports(ctx); err != nil {
		return 0, err
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var j importRow
		var opts []byte
		err := tx.QueryRow(ctx, `SELECT id::text,tenant_id,space_id::text,source,state,phase,options,queue,cursor,total,created_by,created_by_name,notes,undo_by,undo_by_name FROM docs_import_jobs
 WHERE state IN ('reading','running','undoing') ORDER BY updated_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&j.id, &j.t, &j.space, &j.source, &j.state, &j.phase, &opts, &j.queue, &j.cursor, &j.total, &j.createdBy, &j.createdByName, &j.notes, &j.undoBy, &j.undoByName)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_ = json.Unmarshal(opts, &j.opts)
		worked = 1
		jctx := tenant.With(ctx, tenant.ID(j.t))
		// Each step runs in a savepoint: a failure fails the job, never the
		// lock or the other jobs.
		err = pgx.BeginFunc(jctx, tx, func(sp pgx.Tx) error {
			switch j.state {
			case "reading":
				return m.readStep(jctx, sp, &j)
			case "running":
				return m.runStep(jctx, sp, &j)
			default:
				return m.undoStep(jctx, sp, &j)
			}
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			msg := err.Error()
			var he httpError
			if !errors.As(err, &he) && !isPlainMessage(err) {
				slog.Warn("docs import failed", "job", j.id, "error", err)
				msg = "The import stopped on an error; see Core's log"
			}
			if _, err = tx.Exec(ctx, `UPDATE docs_import_jobs SET state='failed',error=$3,finished_at=now(),updated_at=now(),archive=NULL WHERE tenant_id=$1 AND id=$2`, j.t, j.id, cutBytes(msg, 500)); err != nil {
				return err
			}
			return clearImportData(jctx, tx, j.t, j.id)
		}
		return nil
	})
	return worked, err
}

// plainError is an error whose text people may read.
type plainError struct{ msg string }

func (e plainError) Error() string { return e.msg }

func plain(format string, a ...any) error { return plainError{fmt.Sprintf(format, a...)} }

func isPlainMessage(err error) bool {
	var p plainError
	return errors.As(err, &p)
}

// importer is the person who started the import, as Docs decides rights:
// their administration of the space is checked again at every step.
func (m *Module) importer(ctx context.Context, q querier, j *importRow) (*world, error) {
	v := Viewer{UserID: j.createdBy, Groups: map[string]bool{}}
	var role string
	if err := q.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active'`, j.createdBy).Scan(&role); err != nil {
		return nil, plain("%s, who started the import, is no longer an active user", j.createdByName)
	}
	v.Admin = role == "admin"
	rows, err := q.Query(ctx, `SELECT group_id::text FROM iam_group_members WHERE tenant_id=$1 AND user_id::text=$2`, tenantOf(ctx), j.createdBy)
	if err == nil {
		for rows.Next() {
			var g string
			if rows.Scan(&g) == nil {
				v.Groups[g] = true
			}
		}
		rows.Close()
	}
	wd, err := m.loadWorldWith(ctx, q, v, j.space, false)
	if err != nil {
		return nil, plain("The space was moved to the trash")
	}
	if wd.spaceLevel() < Admin {
		return nil, plain("%s no longer administers the space", j.createdByName)
	}
	return wd, nil
}

// readStep reads the source into the job's items.
func (m *Module) readStep(ctx context.Context, tx pgx.Tx, j *importRow) error {
	if _, err := m.importer(ctx, tx, j); err != nil {
		return err
	}
	if j.phase == "plan" {
		return m.planImport(ctx, tx, j)
	}
	switch j.source {
	case "upload":
		ra, size, ok, err := storedArchive(ctx, tx, j.t, j.id)
		if err != nil {
			return err
		}
		if !ok {
			// An import uploaded before archives were stored in chunks.
			var data []byte
			if err := tx.QueryRow(ctx, `SELECT archive FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2`, j.t, j.id).Scan(&data); err != nil {
				return err
			}
			ra, size = bytes.NewReader(data), int64(len(data))
		}
		// Each file is stored as an item as it is read, and let go.
		err = m.storeStream(ctx, tx, j, func(visit func(srcFile) error) ([]string, error) {
			notes, err := streamArchive(ra, size, defaultImportLimits, visit)
			if err != nil && !isPlainMessage(err) && !errors.Is(err, errNotArchive) && !strings.HasPrefix(err.Error(), "The archive") {
				return nil, err
			}
			if err != nil {
				return nil, plain("%s", err.Error())
			}
			return notes, nil
		})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM docs_import_chunks WHERE tenant_id=$1 AND job_id=$2`, j.t, j.id)
		return err
	case "git":
		files, skipped, err := m.GitFiles(ctx, j.opts.RepositoryID, j.opts.Root, defaultImportLimits.File, defaultImportLimits.Files)
		if err != nil {
			return plain("The repository could not be read: %s", err.Error())
		}
		var list []srcFile
		var notes []string
		for name, data := range files {
			p, ok := cleanSourcePath(name)
			if !ok {
				notes = append(notes, "Skipped a file whose name could not be read: "+printable(name))
				continue
			}
			list = append(list, srcFile{Path: p, Data: data})
		}
		sort.Slice(list, func(a, b int) bool { return list[a].Path < list[b].Path })
		if len(skipped) > 0 {
			notes = append(notes, fmt.Sprintf("Skipped %s larger than %d MB: %s", plural(len(skipped), "file", "files"), defaultImportLimits.File>>20, strings.Join(firstN(skipped, 5), ", ")))
		}
		notes = append(notes, "Links (symlinks) and submodules in the repository are never followed; repository hooks never run")
		// The repository was read from its folder already.
		j.opts.Root = ""
		return m.storeStream(ctx, tx, j, func(visit func(srcFile) error) ([]string, error) {
			for i := range list {
				if err := visit(list[i]); err != nil {
					return nil, err
				}
				list[i].Data = nil
			}
			return notes, nil
		})
	case "api":
		return m.readAPI(ctx, tx, j)
	}
	return plain("Unknown source")
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string{}, s[:n]...), fmt.Sprintf("and %d more", len(s)-n))
	}
	return s
}

// storeStream keeps the pages and uploads of a file source as items, as
// read emits them one at a time: a file's bytes are let go once sent, so
// an import holds a few MB however large its source. read returns its own
// notes.
func (m *Module) storeStream(ctx context.Context, tx pgx.Tx, j *importRow, read func(visit func(srcFile) error) ([]string, error)) error {
	sorter := newWikiSorter(j.opts.Root, j.opts.Locale)
	seq, pages := 0, 0
	// Uploads go in batches of at most importBatch bytes.
	batch := &pgx.Batch{}
	var held int
	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		err := tx.SendBatch(ctx, batch).Close()
		batch, held = &pgx.Batch{}, 0
		return err
	}
	notes, err := read(func(f srcFile) error {
		page, asset := sorter.sort(f)
		switch {
		case page != nil:
			seq++
			pages++
			return insertPageItem(ctx, tx, j, seq, *page)
		case asset != nil:
			seq++
			batch.Queue(`INSERT INTO docs_import_items(job_id,tenant_id,seq,kind,source_path,data,size,hash) VALUES($1,$2,$3,'asset',$4,$5,$6,$7)`,
				j.id, j.t, seq, asset.Path, asset.Data, len(asset.Data), hashOf(string(asset.Data)))
			held += len(asset.Data)
			if batch.Len() >= 50 || held >= importBatch {
				return flush()
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	notes = append(notes, sorter.notes()...)
	notes = append(notes, "Files carry no rights: every page imports as private, for the space's administrators, until you open it up")
	if pages == 0 {
		return plain("No pages were found (Markdown .md or HTML .html files); check the folder and language")
	}
	_, err = tx.Exec(ctx, `UPDATE docs_import_jobs SET phase='plan',archive=NULL,notes=$3,updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, notes)
	return err
}

// importBatch is the most upload bytes an import sends at once.
const importBatch = 8 << 20

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

func insertPageItem(ctx context.Context, tx pgx.Tx, j *importRow, seq int, p sourcePage) error {
	meta, _ := json.Marshal(itemMeta{Tags: p.Tags, Author: p.Author, Created: p.Created, Updated: p.Updated, Description: p.Description, Format: p.Format, Published: p.Published})
	var history []byte
	historyBytes := 0
	if len(p.History) > 0 {
		history, _ = json.Marshal(p.History)
		historyBytes = len(history)
	}
	secrets := secretFindings(p.Body)
	notes := append([]string{}, p.Notes...)
	if !p.Published {
		notes = append(notes, "Not published in the source; imports as private")
	}
	if p.Description != "" {
		notes = append(notes, "Its description is kept in the first version's note")
	}
	title := strings.TrimSpace(p.Title)
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
		notes = append(notes, "Title shortened to 200 characters")
	}
	if secrets == nil {
		secrets = []string{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO docs_import_items(job_id,tenant_id,seq,kind,source_path,title,body,size,hash,meta,notes,secrets,public,history,history_bytes) VALUES($1,$2,$3,'page',$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		j.id, j.t, seq, p.Path, title, p.Body, len(p.Body), hashOf(title+"\x00"+strings.Join(p.Tags, ",")+"\x00"+p.Body), meta, notes, secrets, p.Public && p.Published, history, historyBytes)
	return err
}

// apiQueue is what an API import still has to read.
type apiQueue struct {
	Pages  []apiListed `json:"pages,omitempty"`
	Assets []apiAsset  `json:"assets,omitempty"`
}

// readAPI reads the wiki through its API in steps: the list, the pages
// a few at a time, the uploads' list, then the uploads a few at a time.
func (m *Module) readAPI(ctx context.Context, tx pgx.Tx, j *importRow) error {
	if m.Credentials == nil {
		return plain("Credentials are not available here")
	}
	use := credentials.Use{Workspace: j.opts.WorkspaceID, UserID: j.createdBy, Credential: j.opts.CredentialID, Flow: "Docs import", Node: j.id}
	api := wikiAPI{base: j.opts.URL, use: use, svc: m.Credentials}
	var q apiQueue
	_ = json.Unmarshal(j.queue, &q)
	var err error
	defer func() { m.Credentials.Done(context.WithoutCancel(ctx), use, err) }()
	save := func(phase string, cursor, total int, notes []string) error {
		b, _ := json.Marshal(q)
		_, e := tx.Exec(ctx, `UPDATE docs_import_jobs SET phase=$3,queue=$4,cursor=$5,total=$6,notes=$7,updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, phase, b, cursor, total, notes)
		return e
	}
	switch j.phase {
	case "":
		var notes []string
		q.Pages, notes, err = api.apiList(ctx, j.opts.Locale)
		if err != nil {
			return plain("%s", err.Error())
		}
		if len(q.Pages) == 0 {
			return plain("The wiki has no pages in this language")
		}
		return save("pages", 0, len(q.Pages), notes)
	case "pages":
		end := min(j.cursor+importPagesPerStep, len(q.Pages))
		for i := j.cursor; i < end; i++ {
			var p sourcePage
			p, err = api.apiPage(ctx, q.Pages[i])
			if err != nil {
				return plain("Reading %s: %s", printable(q.Pages[i].Path), err.Error())
			}
			if j.opts.History {
				// All pages' earlier versions together stay within
				// maxImportHistoryBytes per import.
				var used int64
				if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(history_bytes),0) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2`, j.t, j.id).Scan(&used); err != nil {
					return err
				}
				var notes []string
				p.History, notes, err = api.apiHistory(ctx, q.Pages[i].ID, int(max(0, maxImportHistoryBytes-used)))
				if err != nil {
					return plain("Reading the history of %s: %s", printable(q.Pages[i].Path), err.Error())
				}
				p.Notes = append(p.Notes, notes...)
				if len(p.History) > 0 {
					p.Notes = append(p.Notes, fmt.Sprintf("Brings %s when it is created here", plural(len(p.History), "earlier version", "earlier versions")))
				}
			}
			if err = insertPageItem(ctx, tx, j, i+1, p); err != nil {
				return err
			}
		}
		if end < len(q.Pages) {
			return save("pages", end, len(q.Pages), j.notes)
		}
		q.Assets, err = api.apiAssets(ctx)
		if err != nil {
			return plain("Listing the uploads: %s", err.Error())
		}
		base := len(q.Pages)
		q.Pages = nil
		_ = base
		return save("assets", 0, len(q.Assets), j.notes)
	case "assets":
		var n int
		if e := tx.QueryRow(ctx, `SELECT COALESCE(max(seq),0) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2`, j.t, j.id).Scan(&n); e != nil {
			return e
		}
		end := min(j.cursor+importAssetsPerStep, len(q.Assets))
		var skipped []string
		for i := j.cursor; i < end; i++ {
			a := q.Assets[i]
			if a.Size > defaultImportLimits.File {
				skipped = append(skipped, a.Path)
				continue
			}
			var data []byte
			data, err = api.apiDownload(ctx, a.Path)
			if err != nil {
				return plain("Reading the upload %s: %s", printable(a.Path), err.Error())
			}
			n++
			if _, e := tx.Exec(ctx, `INSERT INTO docs_import_items(job_id,tenant_id,seq,kind,source_path,data,size,hash) VALUES($1,$2,$3,'asset',$4,$5,$6,$7)`,
				j.id, j.t, n, a.Path, data, len(data), hashOf(string(data))); e != nil {
				return e
			}
		}
		notes := j.notes
		if len(skipped) > 0 {
			notes = append(notes, fmt.Sprintf("Skipped %s larger than %d MB: %s", plural(len(skipped), "upload", "uploads"), defaultImportLimits.File>>20, strings.Join(firstN(skipped, 5), ", ")))
		}
		if end < len(q.Assets) {
			return save("assets", end, len(q.Assets), notes)
		}
		q.Assets = nil
		return save("plan", 0, 0, notes)
	}
	return plain("Unknown step")
}

// planned is an item as planning needs it.
type planned struct {
	seq          int
	kind, source string
	hash         string
	public       bool
	secrets      int
	docsPath     string
	notes        []string
}

// docsPathOf turns a source path into a Docs path: one slug a part, no
// deeper than pages nest (the rest joined into the last part).
func docsPathOf(p string) (string, bool) {
	segs := docsSegments(p)
	if len(segs) == 0 {
		return "home", false
	}
	flat := false
	if len(segs) > maxDepth {
		last := strings.Join(segs[maxDepth-1:], "-")
		if len(last) > 80 {
			last = strings.Trim(last[:80], "-")
		}
		segs = append(segs[:maxDepth-1], last)
		flat = true
	}
	return strings.Join(segs, "/"), flat
}

// planImport decides, for every page, where it goes and what importing it
// will do, and adds the folder pages a path needs. The job is then ready.
func (m *Module) planImport(ctx context.Context, tx pgx.Tx, j *importRow) error {
	rows, err := tx.Query(ctx, `SELECT seq,kind,source_path,hash,public,cardinality(secrets) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 ORDER BY seq`, j.t, j.id)
	if err != nil {
		return err
	}
	var items []*planned
	for rows.Next() {
		p := &planned{}
		if err := rows.Scan(&p.seq, &p.kind, &p.source, &p.hash, &p.public, &p.secrets); err != nil {
			rows.Close()
			return err
		}
		items = append(items, p)
	}
	rows.Close()
	// Docs paths: one per page, made unique; folders for missing parents.
	taken := map[string]string{}
	bySource := map[string]*planned{}
	maxSeq := 0
	for _, it := range items {
		maxSeq = max(maxSeq, it.seq)
		if it.kind != "page" {
			continue
		}
		bySource[it.source] = it
	}
	var pages []*planned
	for _, it := range items {
		if it.kind == "page" {
			pages = append(pages, it)
		}
	}
	sort.Slice(pages, func(a, b int) bool { return pages[a].source < pages[b].source })
	for _, it := range pages {
		dp, flat := docsPathOf(it.source)
		if flat {
			it.notes = append(it.notes, fmt.Sprintf("Pages nest at most %d deep here: the deeper parts are joined into its address", maxDepth))
		}
		if other, ok := taken[dp]; ok {
			base := dp
			for i := 2; ; i++ {
				dp = fmt.Sprintf("%s-%d", base, i)
				if _, ok := taken[dp]; !ok {
					break
				}
			}
			it.notes = append(it.notes, fmt.Sprintf("Its address %s is also that of %s; this page is at %s", base, other, dp))
		}
		taken[dp] = it.source
		it.docsPath = dp
	}
	// A folder page for every missing parent.
	parents := map[string]bool{}
	for dp := range taken {
		segs := strings.Split(dp, "/")
		for i := 1; i < len(segs); i++ {
			parents[strings.Join(segs[:i], "/")] = true
		}
	}
	var folders []string
	for p := range parents {
		if _, ok := taken[p]; !ok {
			folders = append(folders, p)
		}
	}
	sort.Strings(folders)
	for _, f := range folders {
		maxSeq++
		meta, _ := json.Marshal(itemMeta{Folder: true, Published: true})
		src := ".folder/" + f
		if _, err := tx.Exec(ctx, `INSERT INTO docs_import_items(job_id,tenant_id,seq,kind,source_path,title,body,hash,meta,notes,secrets,public) VALUES($1,$2,$3,'page',$4,$5,'',$6,$7,$8,'{}',false)`,
			j.id, j.t, maxSeq, src, titleFromPath(f), hashOf(f), meta, []string{"Made to hold the pages under it: the source has no page at this address"}); err != nil {
			return err
		}
		it := &planned{seq: maxSeq, kind: "page", source: src, hash: hashOf(f), docsPath: f}
		pages = append(pages, it)
		taken[f] = src
	}
	// What each page will do, from what earlier imports left.
	type mapped struct {
		page     string
		hash     string
		revision int
		current  int
		deleted  bool
	}
	known := map[string]mapped{}
	mrows, err := tx.Query(ctx, `SELECT m.source_path,COALESCE(m.page_id::text,''),m.hash,m.revision,COALESCE(p.revision,0),COALESCE(p.deleted_at IS NOT NULL,true) FROM docs_import_map m LEFT JOIN docs_pages p ON p.tenant_id=m.tenant_id AND p.id=m.page_id
 WHERE m.tenant_id=$1 AND m.space_id=$2 AND m.kind='page'`, j.t, j.space)
	if err != nil {
		return err
	}
	for mrows.Next() {
		var src string
		var mp mapped
		if err := mrows.Scan(&src, &mp.page, &mp.hash, &mp.revision, &mp.current, &mp.deleted); err != nil {
			mrows.Close()
			return err
		}
		known[src] = mp
	}
	mrows.Close()
	// Run order: parents before children.
	sort.SliceStable(pages, func(a, b int) bool {
		da, db := strings.Count(pages[a].docsPath, "/"), strings.Count(pages[b].docsPath, "/")
		if da != db {
			return da < db
		}
		return pages[a].docsPath < pages[b].docsPath
	})
	var c ImportCounts
	privateAt := map[string]bool{}
	// A folder page holds nothing of its own: it is readable only when a
	// page under it is.
	publicUnder := map[string]bool{}
	for _, it := range pages {
		if strings.HasPrefix(it.source, ".folder/") || !it.public || it.secrets > 0 {
			continue
		}
		segs := strings.Split(it.docsPath, "/")
		for k := 1; k < len(segs); k++ {
			publicUnder[strings.Join(segs[:k], "/")] = true
		}
	}
	for i, it := range pages {
		plan := "create"
		if mp, ok := known[it.source]; ok {
			switch {
			case mp.deleted:
				plan = "trash"
			case mp.hash == it.hash:
				plan = "unchanged"
			case mp.current != mp.revision:
				plan = "conflict"
			default:
				plan = "update"
			}
		}
		private := !it.public || it.secrets > 0
		if strings.HasPrefix(it.source, ".folder/") {
			private = !publicUnder[it.docsPath]
		}
		privateAt[it.docsPath] = private
		switch plan {
		case "create":
			c.Create++
		case "update":
			c.Update++
		case "unchanged":
			c.Unchanged++
		case "conflict":
			c.Conflict++
		case "trash":
			c.InTrash++
		}
		if private {
			c.Private++
		}
		if it.secrets > 0 {
			c.Secrets++
		}
		if !strings.HasPrefix(it.source, ".folder/") {
			c.Pages++
		} else {
			c.Folders++
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET ord=$3,docs_path=$4,plan=$5,private=$6,notes=notes||$7::text[] WHERE tenant_id=$1 AND job_id=$2 AND seq=$8`,
			j.t, j.id, i+1, it.docsPath, plan, private, nonNil(it.notes), it.seq); err != nil {
			return err
		}
	}
	// A folder above a private page stays private when every page under it
	// is: it then holds nothing the space's readers may see.
	ord := len(pages)
	for _, it := range items {
		if it.kind != "asset" {
			continue
		}
		ord++
		c.Assets++
		if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET ord=$3,plan='create' WHERE tenant_id=$1 AND job_id=$2 AND seq=$4`, j.t, j.id, ord, it.seq); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE meta->>'format'='html') FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2`, j.t, j.id).Scan(&c.Converted); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND (cardinality(notes)>0 OR cardinality(secrets)>0 OR plan IN ('conflict','trash'))`, j.t, j.id).Scan(&c.Issues); err != nil {
		return err
	}
	counts, _ := json.Marshal(c)
	_, err = tx.Exec(ctx, `UPDATE docs_import_jobs SET state='ready',phase='',cursor=0,total=$3,counts=$4,queue='[]',updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, ord, counts)
	return err
}

// plural is n with the word for one or for more.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// runItem is an item as the run needs it.
type runItem struct {
	seq, ord           int
	kind, source       string
	title, body        string
	data               []byte
	hash               string
	meta               itemMeta
	docsPath, plan     string
	private            bool
	pageID, attachment string
}

// runStep writes the next few items to the space.
func (m *Module) runStep(ctx context.Context, tx pgx.Tx, j *importRow) error {
	wd, err := m.importer(ctx, tx, j)
	if err != nil {
		return err
	}
	if err := lockSpace(ctx, tx, j.space); err != nil {
		return err
	}
	// The tree again, under the lock.
	if wd, err = m.loadWorldWith(ctx, tx, wd.v, j.space, false); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT seq,ord,kind,source_path,title,body,data,hash,meta,docs_path,plan,private,COALESCE(page_id::text,''),COALESCE(attachment_id::text,''),COALESCE(history,'[]') FROM docs_import_items
 WHERE tenant_id=$1 AND job_id=$2 AND ord>$3 ORDER BY ord LIMIT $4`, j.t, j.id, j.cursor, importPagesPerStep)
	if err != nil {
		return err
	}
	var batch []*runItem
	for rows.Next() {
		it := &runItem{}
		var meta, history []byte
		if err := rows.Scan(&it.seq, &it.ord, &it.kind, &it.source, &it.title, &it.body, &it.data, &it.hash, &meta, &it.docsPath, &it.plan, &it.private, &it.pageID, &it.attachment, &history); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal(meta, &it.meta)
		_ = json.Unmarshal(history, &it.meta.History)
		batch = append(batch, it)
	}
	rows.Close()
	if len(batch) == 0 {
		return m.finishImport(ctx, tx, j, wd)
	}
	st := m.settingsOrDefault(ctx)
	r := &importRun{m: m, tx: tx, j: j, wd: wd, st: st}
	for _, it := range batch {
		var result, note string
		// Each item in its own savepoint: one that cannot be imported is
		// reported and the rest go on.
		saved := r.wd
		err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
			r.tx = sp
			var err error
			if it.kind == "asset" {
				// Uploads no page showed are kept on one page, so nothing is
				// lost; those already taken with a page are done.
				var done string
				if e := sp.QueryRow(ctx, `SELECT result FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND seq=$3`, j.t, j.id, it.seq).Scan(&done); e != nil {
					return e
				}
				switch {
				case done == "created" || done == "unchanged":
					result, note = done, "Kept with the first page that shows it"
				case done == "failed":
					var n string
					_ = sp.QueryRow(ctx, `SELECT result_note FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND seq=$3`, j.t, j.id, it.seq).Scan(&n)
					result, note = "failed", n
				default:
					result, note, err = r.looseAsset(ctx, it)
				}
			} else {
				result, note, err = r.page(ctx, it)
			}
			return err
		})
		r.tx = tx
		if err != nil {
			var he httpError
			var fr fileRefusal
			if !errors.As(err, &he) && !errors.As(err, &fr) && !isPlainMessage(err) {
				return err
			}
			result, note = "failed", "Not imported: "+err.Error()
			// What the savepoint undid is undone in memory too.
			if r.wd, err = m.loadWorldWith(ctx, tx, saved.v, j.space, false); err != nil {
				return err
			}
		}
		// Done with this item, whatever its result: its earlier versions go.
		if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET result=$3,result_note=$4,history=NULL WHERE tenant_id=$1 AND job_id=$2 AND seq=$5`, j.t, j.id, result, cutBytes(note, 500), it.seq); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE docs_import_jobs SET cursor=$3,updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, batch[len(batch)-1].ord)
	return err
}

// importRun is one step's work on a space.
type importRun struct {
	m  *Module
	tx pgx.Tx
	j  *importRow
	wd *world
	st Settings
}

// pageAt is the live page at a Docs path.
func (r *importRun) pageAt(p string) string { return livePageAt(r.wd, p) }

// page writes one page.
func (r *importRun) page(ctx context.Context, it *runItem) (string, string, error) {
	tx, j, wd := r.tx, r.j, r.wd
	t := j.t
	var mp struct {
		page     string
		hash     string
		revision int
	}
	err := tx.QueryRow(ctx, `SELECT COALESCE(page_id::text,''),hash,revision FROM docs_import_map WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3`, t, j.space, it.source).Scan(&mp.page, &mp.hash, &mp.revision)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	// The text with its links pointing at the imported pages and uploads,
	// once the page exists (uploads are stored with it).
	content := func(page string) (string, string, error) {
		it.pageID = page
		body, assetNotes, err := r.links(ctx, it)
		if err != nil {
			return "", "", err
		}
		if err := r.m.checkContent(ctx, cleanTitle(it.title), body); err != nil {
			return "", "", plain("%s; raise the page limit in Docs settings and import again", err.Error())
		}
		return body, strings.Join(assetNotes, "; "), nil
	}
	tags, tagNotes := importTags(it.meta.Tags)
	note := strings.Join(tagNotes, "; ")
	if mp.page != "" {
		n := wd.nodes[mp.page]
		switch {
		case n == nil || n.Deleted:
			return "kept", "In the trash here; restore it and import again to update it", nil
		case mp.hash == it.hash:
			r.mapItem(ctx, it, mp.page, "")
			if err := r.keepPrivate(ctx, it, mp.page); err != nil {
				return "", "", err
			}
			return "unchanged", note, r.placedAt(ctx, it, mp.page)
		}
		body, linkNote, err := content(mp.page)
		if err != nil {
			return "", "", err
		}
		note = joinNote(note, linkNote)
		var cur int
		var oldTags []string
		if err := tx.QueryRow(ctx, `SELECT revision,tags FROM docs_pages WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, t, mp.page).Scan(&cur, &oldTags); err != nil {
			return "", "", err
		}
		if cur != mp.revision {
			r.mapItem(ctx, it, mp.page, "")
			if err := r.keepPrivate(ctx, it, mp.page); err != nil {
				return "", "", err
			}
			return "kept", "Changed here since the last import; kept as it is here", r.placedAt(ctx, it, mp.page)
		}
		// Private in the source now: the deny comes in the same
		// transaction as the text, before anyone may read it.
		if err := r.keepPrivate(ctx, it, mp.page); err != nil {
			return "", "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET title=$3,body=$4,tags=$5,revision=revision+1,updated_by=$6,updated_by_name=$7,updated_at=now() WHERE tenant_id=$1 AND id=$2`,
			t, mp.page, cleanTitle(it.title), body, tags, j.createdBy, j.createdByName); err != nil {
			return "", "", err
		}
		var slug string
		if err := tx.QueryRow(ctx, `SELECT slug FROM docs_pages WHERE tenant_id=$1 AND id=$2`, t, mp.page).Scan(&slug); err != nil {
			return "", "", err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'edit',$4,$5,$6,$7,$8,$9)`,
			mp.page, t, cur+1, cleanTitle(it.title), slug, body, "Imported again from Wiki.js", j.createdBy, j.createdByName); err != nil {
			return "", "", err
		}
		if err := indexPage(ctx, tx, t, mp.page); err != nil {
			return "", "", err
		}
		if err := refreshLinks(ctx, tx, t, j.space, mp.page, body); err != nil {
			return "", "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET page_id=$3,prev_revision=$4,new_revision=$5,placed=$7,prev_tags=$8 WHERE tenant_id=$1 AND job_id=$2 AND seq=$6`, t, j.id, mp.page, cur, cur+1, it.seq, wd.path(mp.page), nonNil(oldTags)); err != nil {
			return "", "", err
		}
		r.mapItem(ctx, it, mp.page, "")
		if _, err := tx.Exec(ctx, `UPDATE docs_import_map SET revision=$4 WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3`, t, j.space, it.source, cur+1); err != nil {
			return "", "", err
		}
		return "updated", note, nil
	}
	// A new page, under its parent.
	segs := strings.Split(it.docsPath, "/")
	parent := ""
	if len(segs) > 1 {
		up := strings.Join(segs[:len(segs)-1], "/")
		// The page this import made (or found) for the address above, which
		// may have landed elsewhere; else the page living there.
		err := tx.QueryRow(ctx, `SELECT page_id::text FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND docs_path=$3 AND page_id IS NOT NULL`, t, j.id, up).Scan(&parent)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", "", err
		}
		if n := wd.nodes[parent]; n == nil || n.Deleted {
			parent = r.pageAt(up)
		}
		if parent == "" {
			return "failed", "The page above it could not be imported", nil
		}
	}
	slug := segs[len(segs)-1]
	at := ""
	if wd.slugTaken(parent, slug, "") {
		// Another page lives at this address already: this one goes beside
		// it.
		slug = wd.freeSlug(parent, slug, "")
		at = "Its address was taken by an existing page; imported beside it as " + slug
	}
	if len(segs) > maxDepth {
		return "failed", fmt.Sprintf("Pages nest at most %d deep", maxDepth), nil
	}
	id := platform.ID()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	title := cleanTitle(it.title)
	if _, err := tx.Exec(ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body,tags,created_by,created_by_name,updated_by,updated_by_name)
 VALUES($1,$2,$3,$4,(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$2 AND space_id=$3 AND parent_id IS NOT DISTINCT FROM $4::uuid AND deleted_at IS NULL),$5,$6,'',$7,$8,$9,$8,$9)`,
		id, t, j.space, parentArg, slug, title, tags, j.createdBy, j.createdByName); err != nil {
		return "", "", err
	}
	body, linkNote, err := content(id)
	if err != nil {
		return "", "", err
	}
	note = joinNote(note, linkNote)
	if _, err := tx.Exec(ctx, `UPDATE docs_pages SET body=$3 WHERE tenant_id=$1 AND id=$2`, t, id, body); err != nil {
		return "", "", err
	}
	// The wiki's earlier versions come first, as they were, then the text
	// now.
	rev, err := r.oldVersions(ctx, it, id, slug)
	if err != nil {
		return "", "", err
	}
	if len(it.meta.History) > 0 {
		// The versions are the page's revisions now: the import keeps no
		// copy (history_bytes stays, for the import's limit).
		if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET history=NULL WHERE tenant_id=$1 AND job_id=$2 AND seq=$3`, t, r.j.id, it.seq); err != nil {
			return "", "", err
		}
	}
	kind := "create"
	if rev > 1 {
		kind = "edit"
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET revision=$3 WHERE tenant_id=$1 AND id=$2`, t, id, rev); err != nil {
			return "", "", err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$9,$10,$3,$4,$5,$6,$7,$8)`,
		id, t, title, slug, body, cutBytes(versionNote(it.meta), 300), j.createdBy, j.createdByName, rev, kind); err != nil {
		return "", "", err
	}
	if err := indexPage(ctx, tx, t, id); err != nil {
		return "", "", err
	}
	if err := refreshLinks(ctx, tx, t, j.space, id, body); err != nil {
		return "", "", err
	}
	wd.nodes[id] = &node{ID: id, ParentID: parent, Slug: slug, Title: title}
	wd.reset()
	// Rights never wider than the source's: a deny for everyone, unless a
	// page above already holds one.
	if err := r.keepPrivate(ctx, it, id); err != nil {
		return "", "", err
	}
	// The old address, as an alias when it is not the new one and can be.
	alias := ""
	if !strings.HasPrefix(it.source, ".") {
		old := strings.ToLower(strings.Trim(it.source, "/"))
		if old != wd.path(id) {
			if clean, err := cleanAliasPath(old); err == nil && livePageAt(wd, clean) == "" {
				tag, err := tx.Exec(ctx, `INSERT INTO docs_redirects(space_id,tenant_id,path,page_id,alias) VALUES($1,$2,$3,$4,true) ON CONFLICT DO NOTHING`, j.space, t, clean, id)
				if err != nil {
					return "", "", err
				}
				if tag.RowsAffected() == 1 {
					alias = clean
				}
			}
			if alias == "" {
				note = joinNote(note, "Its old address cannot be an alias here (not lowercase letters, digits and hyphens, or taken); it is in the redirect map")
			}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET page_id=$3,new_revision=$7,alias=$4,placed=$5 WHERE tenant_id=$1 AND job_id=$2 AND seq=$6`, t, j.id, id, alias, wd.path(id), it.seq, rev); err != nil {
		return "", "", err
	}
	r.mapItem(ctx, it, id, "")
	if _, err := tx.Exec(ctx, `UPDATE docs_import_map SET revision=$4 WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3`, t, j.space, it.source, rev); err != nil {
		return "", "", err
	}
	// The wiki's home page becomes the space's home when it has none.
	if it.source == "home" {
		_, _ = tx.Exec(ctx, `UPDATE docs_spaces SET home_page_id=$3 WHERE tenant_id=$1 AND id=$2 AND home_page_id IS NULL`, t, j.space, id)
	}
	return "created", joinNote(at, note), nil
}

// oldVersions writes a new page's earlier versions from the wiki as its
// first revisions, oldest first, with links between imported pages
// pointing at them as in the text now (other links are left as they
// were). It returns the revision the page's text now takes.
func (r *importRun) oldVersions(ctx context.Context, it *runItem, page, slug string) (int, error) {
	rev := 1
	targets := map[string]string{}
	for _, v := range it.meta.History {
		var refs []string
		rewriteLinks(v.Body, r.j.opts.Locale, func(p string) (string, bool) {
			refs = append(refs, p)
			return "", false
		})
		for _, p := range refs {
			if _, done := targets[p]; done {
				continue
			}
			var docsPath string
			err := r.tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(placed,''),docs_path) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND (source_path=$3 OR lower(source_path)=lower($3)) AND docs_path<>'' ORDER BY source_path=$3 DESC LIMIT 1`, r.j.t, r.j.id, p).Scan(&docsPath)
			switch {
			case err == nil:
				targets[p] = "/" + docsPath
			case errors.Is(err, pgx.ErrNoRows):
				targets[p] = ""
			default:
				return 0, err
			}
		}
		body := rewriteLinks(v.Body, r.j.opts.Locale, func(p string) (string, bool) {
			to := targets[p]
			return to, to != ""
		})
		title := cleanTitle(v.Title)
		if title == "" {
			title = cleanTitle(it.title)
		}
		if r.m.checkContent(ctx, title, body) != nil {
			continue
		}
		kind := "edit"
		if rev == 1 {
			kind = "create"
		}
		// Authors from the wiki are names only, marked apart from people
		// here (author_id stays empty).
		author := "Wiki.js"
		if v.Author != "" {
			author = cutBytes("Wiki.js: "+v.Author, 130)
		}
		if _, err := r.tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'',$9,$10)`,
			page, r.j.t, rev, kind, title, slug, body, "Earlier version imported from Wiki.js", author, oldVersionTime(v.Date)); err != nil {
			return 0, err
		}
		rev++
	}
	return rev, nil
}

// placedAt records the page an item stands for when the import leaves it.
func (r *importRun) placedAt(ctx context.Context, it *runItem, page string) error {
	_, err := r.tx.Exec(ctx, `UPDATE docs_import_items SET page_id=$3,placed=$4 WHERE tenant_id=$1 AND job_id=$2 AND seq=$5`, r.j.t, r.j.id, page, r.wd.path(page), it.seq)
	return err
}

func joinNote(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}

func cleanTitle(t string) string {
	t = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, t))
	if r := []rune(t); len(r) > 200 {
		t = string(r[:200])
	}
	if t == "" {
		return "Untitled"
	}
	return t
}

// versionNote records where an imported page came from.
func versionNote(md itemMeta) string {
	if md.Folder {
		return "Made by the import to hold the pages under it"
	}
	parts := []string{"Imported from Wiki.js"}
	if md.Author != "" {
		parts = append(parts, "author "+md.Author)
	}
	if md.Created != "" {
		parts = append(parts, "created "+md.Created)
	}
	if md.Description != "" {
		parts = append(parts, "description: "+md.Description)
	}
	return strings.Join(parts, "; ")
}

// importTags keeps the tags Docs can hold and names the others.
func importTags(in []string) ([]string, []string) {
	var ok []string
	var bad []string
	for _, t := range in {
		if c, err := cleanTags([]string{t}); err == nil {
			ok = append(ok, c...)
		} else {
			bad = append(bad, printable(t))
		}
	}
	ok, _ = cleanTags(ok)
	if ok == nil {
		ok = []string{}
	}
	var notes []string
	if len(ok) > maxTags {
		notes = append(notes, fmt.Sprintf("Kept the first %d tags", maxTags))
		ok = ok[:maxTags]
	}
	if len(bad) > 0 {
		notes = append(notes, "Left tags Docs cannot hold: "+strings.Join(bad, ", "))
	}
	return ok, notes
}

// keepPrivate sets a deny for everyone on a page the source holds private
// (or whose text holds a secret), unless the page or one above it denies
// everyone already: an import never leaves such a page readable, whether
// it creates, updates or leaves it.
func (r *importRun) keepPrivate(ctx context.Context, it *runItem, page string) error {
	if !it.private || r.deniedAbove(page) {
		return nil
	}
	rule := Rule{ID: platform.ID(), PageID: page, PrincipalKind: "everyone", Access: "deny"}
	if _, err := r.tx.Exec(ctx, `INSERT INTO docs_permissions(id,tenant_id,space_id,page_id,principal_kind,principal_id,principal_name,access,created_by) VALUES($1,$2,$3,$4,'everyone','','Everyone','deny',$5)`,
		rule.ID, r.j.t, r.j.space, page, r.j.createdByName); err != nil {
		return err
	}
	r.wd.rules = append(r.wd.rules, rule)
	r.wd.prepare()
	r.wd.reset()
	return nil
}

// deniedAbove says a page at or above parent denies everyone already.
func (r *importRun) deniedAbove(parent string) bool {
	for id := parent; id != ""; {
		for _, rule := range r.wd.byPage[id] {
			if rule.PrincipalKind == "everyone" && rule.Access == "deny" {
				return true
			}
		}
		n := r.wd.nodes[id]
		if n == nil {
			break
		}
		id = n.ParentID
	}
	return false
}

// mapItem remembers which page or upload a source path became.
func (r *importRun) mapItem(ctx context.Context, it *runItem, page, attachment string) {
	var p, a any
	if page != "" {
		p = page
	}
	if attachment != "" {
		a = attachment
	}
	_, _ = r.tx.Exec(ctx, `INSERT INTO docs_import_map(space_id,tenant_id,kind,source_path,page_id,attachment_id,hash,job_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(tenant_id,space_id,kind,source_path) DO UPDATE SET page_id=EXCLUDED.page_id,attachment_id=EXCLUDED.attachment_id,hash=EXCLUDED.hash,job_id=EXCLUDED.job_id,updated_at=now()`,
		r.j.space, r.j.t, it.kind, it.source, p, a, it.hash, r.j.id)
}

// links points a page's links at the imported pages and uploads, taking
// each upload it shows with it the first time.
func (r *importRun) links(ctx context.Context, it *runItem) (string, []string, error) {
	var refs []string
	rewriteLinks(it.body, r.j.opts.Locale, func(p string) (string, bool) {
		refs = append(refs, p)
		return "", false
	})
	targets := map[string]string{}
	var notes []string
	for _, p := range refs {
		if _, done := targets[p]; done {
			continue
		}
		var docsPath string
		err := r.tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(placed,''),docs_path) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND (source_path=$3 OR lower(source_path)=lower($3)) AND docs_path<>'' ORDER BY source_path=$3 DESC LIMIT 1`, r.j.t, r.j.id, p).Scan(&docsPath)
		if err == nil {
			targets[p] = "/" + docsPath
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}
		url, note, err := r.asset(ctx, it, p)
		if err != nil {
			return "", nil, err
		}
		if note != "" {
			notes = append(notes, note)
		}
		if url != "" {
			targets[p] = url
		}
	}
	body := rewriteLinks(it.body, r.j.opts.Locale, func(p string) (string, bool) {
		to, ok := targets[p]
		return to, ok
	})
	return body, notes, nil
}

// asset brings an upload a page shows, once: its address afterwards.
func (r *importRun) asset(ctx context.Context, it *runItem, p string) (string, string, error) {
	t := r.j.t
	var seq int
	var att, hash string
	var data []byte
	err := r.tx.QueryRow(ctx, `SELECT seq,COALESCE(attachment_id::text,''),hash,data FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='asset' AND source_path=$3`, t, r.j.id, p).Scan(&seq, &att, &hash, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if att != "" {
		return "/api/docs/attachments/" + att, "", nil
	}
	// An earlier import's copy, when the bytes are the same and it is
	// still there.
	var prev string
	if r.tx.QueryRow(ctx, `SELECT COALESCE(m.attachment_id::text,'') FROM docs_import_map m JOIN docs_attachments a ON a.tenant_id=m.tenant_id AND a.id=m.attachment_id WHERE m.tenant_id=$1 AND m.space_id=$2 AND m.kind='asset' AND m.source_path=$3 AND m.hash=$4`, t, r.j.space, p, hash).Scan(&prev) == nil && prev != "" {
		_, _ = r.tx.Exec(ctx, `UPDATE docs_import_items SET attachment_id=$3,result='unchanged',result_note='The same file as the last import' WHERE tenant_id=$1 AND job_id=$2 AND seq=$4`, t, r.j.id, prev, seq)
		return "/api/docs/attachments/" + prev, "", nil
	}
	return r.storeAsset(ctx, seq, it.pageID, p, hash, data)
}

// storeAsset checks and stores an upload on a page.
func (r *importRun) storeAsset(ctx context.Context, seq int, page, p, hash string, data []byte) (string, string, error) {
	a, display, data, err := r.m.checkFile(ctx, r.st, cleanName(path.Base(p)), data)
	if err == nil {
		err = pgx.BeginFunc(ctx, r.tx, func(sp pgx.Tx) error {
			return storeFile(ctx, sp, r.st, r.j.space, page, &a, data, display, r.j.createdBy, r.j.createdByName)
		})
	}
	var refused fileRefusal
	var he httpError
	if errors.As(err, &refused) || errors.As(err, &he) {
		_, _ = r.tx.Exec(ctx, `UPDATE docs_import_items SET result='failed',result_note=$3,attachment_id=NULL WHERE tenant_id=$1 AND job_id=$2 AND seq=$4`, r.j.t, r.j.id, cutBytes(err.Error(), 500), seq)
		return "", fmt.Sprintf("Left %s: %s", path.Base(p), err.Error()), nil
	}
	if err != nil {
		return "", "", err
	}
	if _, err := r.tx.Exec(ctx, `UPDATE docs_import_items SET attachment_id=$3,page_id=$4,result='created' WHERE tenant_id=$1 AND job_id=$2 AND seq=$5`, r.j.t, r.j.id, a.ID, page, seq); err != nil {
		return "", "", err
	}
	r.mapItem(ctx, &runItem{kind: "asset", source: p, hash: hash}, "", a.ID)
	return "/api/docs/attachments/" + a.ID, "", nil
}

// looseAsset keeps an upload no page showed on the import's own page.
func (r *importRun) looseAsset(ctx context.Context, it *runItem) (string, string, error) {
	page, err := r.filesPage(ctx)
	if err != nil {
		return "", "", err
	}
	if page == "" {
		return "failed", "The page for uploads no page shows could not be made", nil
	}
	url, note, err := r.storeAsset(ctx, it.seq, page, it.source, it.hash, it.data)
	if err != nil {
		return "", "", err
	}
	if url == "" {
		return "failed", note, nil
	}
	// The line is a new version of the page, with its links, so undo and
	// history see it as any other change.
	line := fmt.Sprintf("\n- [%s](%s)", escapeLinkText(it.source), url)
	var rev int
	var title, slug, body string
	if err := r.tx.QueryRow(ctx, `UPDATE docs_pages SET body=body||$3,revision=revision+1,updated_by=$4,updated_by_name=$5,updated_at=now() WHERE tenant_id=$1 AND id=$2 RETURNING revision,title,slug,body`,
		r.j.t, page, line, r.j.createdBy, r.j.createdByName).Scan(&rev, &title, &slug, &body); err != nil {
		return "", "", err
	}
	if _, err := r.tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'edit',$4,$5,$6,'Imported from Wiki.js',$7,$8)`,
		page, r.j.t, rev, title, slug, body, r.j.createdBy, r.j.createdByName); err != nil {
		return "", "", err
	}
	if err := indexPage(ctx, r.tx, r.j.t, page); err != nil {
		return "", "", err
	}
	if err := refreshLinks(ctx, r.tx, r.j.t, r.j.space, page, body); err != nil {
		return "", "", err
	}
	if _, err := r.tx.Exec(ctx, `UPDATE docs_import_items SET new_revision=$4 WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND source_path=$3`, r.j.t, r.j.id, importedFiles, rev); err != nil {
		return "", "", err
	}
	if _, err := r.tx.Exec(ctx, `UPDATE docs_import_map SET revision=$4 WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3`, r.j.t, r.j.space, importedFiles, rev); err != nil {
		return "", "", err
	}
	return "created", "No page shows it; kept on the page Imported Files", nil
}

// filesPage is the private page holding uploads no page shows, made once
// per space.
//
// The page has an item of its own in the import (at place 0, which the run
// never picks up again), so the report shows it and undo covers it: a page
// the import made goes to the trash, one it added lines to gets its text
// from before back.
func (r *importRun) filesPage(ctx context.Context) (string, error) {
	var id string
	var done bool
	if err := r.tx.QueryRow(ctx, `SELECT COALESCE(page_id::text,''),true FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND source_path=$3`, r.j.t, r.j.id, importedFiles).Scan(&id, &done); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if done && id != "" {
		return id, nil
	}
	var seq int
	if !done {
		if err := r.tx.QueryRow(ctx, `INSERT INTO docs_import_items(job_id,tenant_id,seq,ord,kind,source_path,title,docs_path,plan,private)
 VALUES($1,$2,(SELECT COALESCE(max(seq),0)+1 FROM docs_import_items WHERE tenant_id=$2 AND job_id=$1),0,'page',$3,'Imported Files','imported-files','create',true) RETURNING seq`,
			r.j.id, r.j.t, importedFiles).Scan(&seq); err != nil {
			return "", err
		}
	} else if err := r.tx.QueryRow(ctx, `SELECT seq FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND source_path=$3`, r.j.t, r.j.id, importedFiles).Scan(&seq); err != nil {
		return "", err
	}
	var rev int
	err := r.tx.QueryRow(ctx, `SELECT m.page_id::text,p.revision FROM docs_import_map m JOIN docs_pages p ON p.tenant_id=m.tenant_id AND p.id=m.page_id AND p.deleted_at IS NULL WHERE m.tenant_id=$1 AND m.space_id=$2 AND m.kind='page' AND m.source_path=$3`, r.j.t, r.j.space, importedFiles).Scan(&id, &rev)
	if err == nil {
		// An earlier import's page: this one adds to it.
		_, err = r.tx.Exec(ctx, `UPDATE docs_import_items SET page_id=$3,prev_revision=$4,new_revision=$4,result='updated',result_note='Uploads no page shows were added to it',placed=$5 WHERE tenant_id=$1 AND job_id=$2 AND seq=$6`,
			r.j.t, r.j.id, id, rev, r.wd.path(id), seq)
		return id, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	it := &runItem{seq: seq, kind: "page", source: importedFiles, title: "Imported Files", body: "Uploads of the wiki that no page shows, kept so nothing is lost:\n", docsPath: "imported-files", private: true, hash: hashOf(importedFiles)}
	result, _, err := r.page(ctx, it)
	if err != nil || result != "created" {
		return "", err
	}
	if _, err := r.tx.Exec(ctx, `UPDATE docs_import_items SET result='created',result_note='Holds uploads no page shows' WHERE tenant_id=$1 AND job_id=$2 AND seq=$3`, r.j.t, r.j.id, seq); err != nil {
		return "", err
	}
	err = r.tx.QueryRow(ctx, `SELECT page_id::text FROM docs_import_map WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3`, r.j.t, r.j.space, importedFiles).Scan(&id)
	return id, err
}

// finishImport ends a run: the counts of what was done.
func (m *Module) finishImport(ctx context.Context, tx pgx.Tx, j *importRow, wd *world) error {
	var countsRaw []byte
	if err := tx.QueryRow(ctx, `SELECT counts FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2`, j.t, j.id).Scan(&countsRaw); err != nil {
		return err
	}
	var c ImportCounts
	_ = json.Unmarshal(countsRaw, &c)
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE result='created'),count(*) FILTER (WHERE result='updated'),count(*) FILTER (WHERE result='kept'),count(*) FILTER (WHERE result='failed') FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2`, j.t, j.id).
		Scan(&c.Created, &c.Updated, &c.Kept, &c.Failed); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	if _, err := tx.Exec(ctx, `UPDATE docs_import_jobs SET state='done',counts=$3,finished_at=now(),updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, b); err != nil {
		return err
	}
	if err := clearImportData(ctx, tx, j.t, j.id); err != nil {
		return err
	}
	_ = wd
	return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: j.createdByName, ActorID: j.createdBy, Action: "docs.import.finish", Resource: j.id, Outcome: "success",
		Details: map[string]int{"created": c.Created, "updated": c.Updated, "kept": c.Kept, "failed": c.Failed}})
}

// undoStep undoes a few items, children first: pages the import created
// go to the trash (when nobody changed them or added pages under them
// since), pages it updated get their earlier text back as a new version,
// and the aliases it added go.
func (m *Module) undoStep(ctx context.Context, tx pgx.Tx, j *importRow) error {
	// The undo runs as the administrator who asked for it.
	if j.undoBy != "" {
		u := *j
		u.createdBy, u.createdByName = j.undoBy, j.undoByName
		j = &u
	}
	wd, err := m.importer(ctx, tx, j)
	if err != nil {
		return err
	}
	if err := lockSpace(ctx, tx, j.space); err != nil {
		return err
	}
	if wd, err = m.loadWorldWith(ctx, tx, wd.v, j.space, false); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT seq,ord,result,COALESCE(page_id::text,''),COALESCE(prev_revision,0),COALESCE(new_revision,0),alias,source_path,prev_tags FROM docs_import_items
 WHERE tenant_id=$1 AND job_id=$2 AND kind='page' AND result IN ('created','updated') ORDER BY ord DESC LIMIT $3`, j.t, j.id, importPagesPerStep)
	if err != nil {
		return err
	}
	type undo struct {
		seq, ord      int
		result, page  string
		prev, rev     int
		alias, source string
		tags          []string
	}
	var batch []undo
	for rows.Next() {
		var u undo
		if err := rows.Scan(&u.seq, &u.ord, &u.result, &u.page, &u.prev, &u.rev, &u.alias, &u.source, &u.tags); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, u)
	}
	rows.Close()
	if len(batch) == 0 {
		var countsRaw []byte
		_ = tx.QueryRow(ctx, `SELECT counts FROM docs_import_jobs WHERE tenant_id=$1 AND id=$2`, j.t, j.id).Scan(&countsRaw)
		var c ImportCounts
		_ = json.Unmarshal(countsRaw, &c)
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM docs_import_items WHERE tenant_id=$1 AND job_id=$2 AND result='undone'`, j.t, j.id).Scan(&c.Undone)
		b, _ := json.Marshal(c)
		if _, err := tx.Exec(ctx, `UPDATE docs_import_jobs SET state='undone',counts=$3,finished_at=now(),updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, b); err != nil {
			return err
		}
		return clearImportData(ctx, tx, j.t, j.id)
	}
	batchID := platform.ID()
	for _, u := range batch {
		result, note := "undone", ""
		var cur int
		var live bool
		err := tx.QueryRow(ctx, `SELECT revision,deleted_at IS NULL FROM docs_pages WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, j.t, u.page).Scan(&cur, &live)
		switch {
		case err != nil || !live:
			result, note = "undone", "Already in the trash"
		case cur != u.rev:
			result, note = "kept", "Changed since the import; left as it is"
		case u.result == "created":
			others := false
			for _, id := range wd.subtree(u.page) {
				if n := wd.nodes[id]; id != u.page && n != nil && !n.Deleted {
					others = true
				}
			}
			if others {
				result, note = "kept", "Pages were added under it since; left as it is"
				break
			}
			if _, err := tx.Exec(ctx, `UPDATE docs_pages SET deleted_at=now(),deleted_by=$3,deleted_batch=$4,deleted_root=true WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL`, j.t, u.page, j.createdByName, batchID); err != nil {
				return err
			}
			if n := wd.nodes[u.page]; n != nil {
				n.Deleted = true
			}
			if u.alias != "" {
				if _, err := tx.Exec(ctx, `DELETE FROM docs_redirects WHERE tenant_id=$1 AND space_id=$2 AND path=$3 AND page_id=$4 AND alias`, j.t, j.space, u.alias, u.page); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `DELETE FROM docs_import_map WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3 AND page_id=$4`, j.t, j.space, u.source, u.page); err != nil {
				return err
			}
			note = "Moved to the trash"
		default:
			var title, slug, body string
			if err := tx.QueryRow(ctx, `SELECT title,slug,body FROM docs_page_versions WHERE tenant_id=$1 AND page_id=$2 AND revision=$3`, j.t, u.page, u.prev).Scan(&title, &slug, &body); err != nil {
				return err
			}
			// Tags come back too, when the import changed them.
			if _, err := tx.Exec(ctx, `UPDATE docs_pages SET title=$3,body=$4,tags=COALESCE($7::text[],tags),revision=revision+1,updated_by=$5,updated_by_name=$6,updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, u.page, title, body, j.createdBy, j.createdByName, u.tags); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'restore',$4,$5,$6,'Import undone',$7,$8)`,
				u.page, j.t, cur+1, title, slug, body, j.createdBy, j.createdByName); err != nil {
				return err
			}
			if err := indexPage(ctx, tx, j.t, u.page); err != nil {
				return err
			}
			if err := refreshLinks(ctx, tx, j.t, j.space, u.page, body); err != nil {
				return err
			}
			// The next import compares with the text from before this one.
			if _, err := tx.Exec(ctx, `UPDATE docs_import_map SET hash='',revision=$4 WHERE tenant_id=$1 AND space_id=$2 AND kind='page' AND source_path=$3`, j.t, j.space, u.source, cur+1); err != nil {
				return err
			}
			note = "Its text from before the import is back, as a new version"
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_import_items SET result=$3,result_note=$4 WHERE tenant_id=$1 AND job_id=$2 AND seq=$5`, j.t, j.id, result, note, u.seq); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE docs_import_jobs SET updated_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id)
	return err
}
