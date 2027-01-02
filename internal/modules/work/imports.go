package work

// Imports (WK8) bring issues from other trackers into a Work project:
// GitLab issues (read from GitLab's API), Jira (CSV, JSON or XML search
// exports), Trello (board JSON), Linear (CSV) and GitHub issues (JSON).
//
// An import is a job in three steps. The source is read into a neutral
// data set (ImportData) and kept on the job. A dry run checks the data
// against a mapping of people, statuses, types, fields and milestones and
// reports what would happen, writing nothing. The run then creates the
// issues, as the administrator who runs it, keeping the source's dates,
// comments (always internal), labels, milestones, parents, merge request
// links and, from GitLab, attachments. Each source item's old key and
// address are kept, so old links resolve to the new issue.
//
// Only Work administrators import. Source text is hostile: every value is
// bounded and stored as text. A GitLab token is sealed on the job and
// erased when the job ends; it is never returned or logged. Imports send
// no notices and fire no Flows.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

const schemaV13 = `
CREATE TABLE work_import_jobs(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 source text NOT NULL CHECK(source IN ('gitlab','jira_csv','jira_json','jira_xml','trello','linear_csv','github_json')),
 name text NOT NULL DEFAULT '' CHECK(length(name)<=300),
 base_url text NOT NULL DEFAULT '' CHECK(length(base_url)<=500),
 state text NOT NULL CHECK(state IN ('fetching','ready','running','done','failed','cancelled')),
 data jsonb,
 mapping jsonb NOT NULL DEFAULT '{}',
 checked jsonb,
 report jsonb NOT NULL DEFAULT '{}',
 secret text NOT NULL DEFAULT '',
 total integer NOT NULL DEFAULT 0,
 done integer NOT NULL DEFAULT 0,
 message text NOT NULL DEFAULT '' CHECK(length(message)<=1000),
 created_by text NOT NULL DEFAULT '',
 created_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 finished_at timestamptz);
CREATE TABLE work_import_refs(
 id bigserial PRIMARY KEY,
 job_id uuid NOT NULL REFERENCES work_import_jobs(id) ON DELETE RESTRICT,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 source text NOT NULL,
 ref text NOT NULL CHECK(length(ref) BETWEEN 1 AND 300),
 url text NOT NULL DEFAULT '' CHECK(length(url)<=2000),
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 created_at timestamptz NOT NULL DEFAULT now());`

const indexesV13 = `
CREATE INDEX work_import_jobs_project ON work_import_jobs(tenant_id,project_id,created_at);
CREATE UNIQUE INDEX work_import_refs_job ON work_import_refs(tenant_id,job_id,ref);
CREATE INDEX work_import_refs_ref ON work_import_refs(tenant_id,lower(ref));
CREATE INDEX work_import_refs_url ON work_import_refs(tenant_id,url) WHERE url<>'';
INSERT INTO module_migrations VALUES('work',13);`

// Import bounds.
const (
	importMaxBytes       = 64 << 20  // an uploaded export
	importMaxData        = 200 << 20 // the data set as stored JSON
	importMaxIssues      = 20000
	importMaxComments    = 500 // per issue
	importMaxAttachments = 50  // per issue
	importMaxFile        = 25 << 20
	importMaxFiles       = 2 << 30 // copied per job
	importStale          = 10 * time.Minute
	importJobsPerMinute  = 6
	importSealPurpose    = "work.import.token"
	importProblemsMax    = 200
)

var importSources = []string{"gitlab", "jira", "jira_csv", "jira_json", "jira_xml", "trello", "linear_csv", "github_json"}

// ImportUser is a person in the source.
type ImportUser struct {
	Ref   string `json:"ref"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

// ImportComment is a comment in the source.
type ImportComment struct {
	Author  ImportUser `json:"author"`
	Body    string     `json:"body"`
	Created time.Time  `json:"created"`
}

// ImportAttachment is a file of the source item: copied when the source
// lets Core read it (GitLab, with the token), otherwise linked.
type ImportAttachment struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size,omitempty"`
}

// ImportLink is a development link, such as a merge request.
type ImportLink struct {
	Kind  string `json:"kind"`
	Ref   string `json:"ref"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ImportIssue is one source item, in neutral form.
type ImportIssue struct {
	Ref         string             `json:"ref"`
	Number      int64              `json:"number,omitempty"`
	URL         string             `json:"url,omitempty"`
	Type        string             `json:"type"`
	Status      string             `json:"status"`
	Closed      bool               `json:"closed"`
	Summary     string             `json:"summary"`
	Description string             `json:"description"`
	Priority    string             `json:"priority,omitempty"`
	Labels      []string           `json:"labels,omitempty"`
	Reporter    ImportUser         `json:"reporter"`
	Assignee    ImportUser         `json:"assignee"`
	Created     time.Time          `json:"created"`
	Updated     time.Time          `json:"updated"`
	Resolved    *time.Time         `json:"resolved,omitempty"`
	Due         string             `json:"due,omitempty"`
	Milestone   string             `json:"milestone,omitempty"`
	Parent      string             `json:"parent,omitempty"`
	Comments    []ImportComment    `json:"comments,omitempty"`
	Attachments []ImportAttachment `json:"attachments,omitempty"`
	Links       []ImportLink       `json:"links,omitempty"`
	Fields      map[string]string  `json:"fields,omitempty"`
	// Worklogs, Watchers and Relations (links to other items of the same
	// import, other than the parent) are imported when the mapping keeps
	// them (WK10).
	Worklogs  []ImportWorklog  `json:"worklogs,omitempty"`
	Watchers  []ImportUser     `json:"watchers,omitempty"`
	Relations []ImportRelation `json:"relations,omitempty"`
}

// ImportWorklog is time logged on a source item.
type ImportWorklog struct {
	Author  ImportUser `json:"author"`
	Minutes int        `json:"minutes"`
	Started time.Time  `json:"started"`
	Comment string     `json:"comment,omitempty"`
}

// ImportRelation links a source item to another: Kind names the link as
// the source does (a link type's name or one of its directions, such as
// Blocks or is blocked by); Target is the other item's reference.
type ImportRelation struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// ImportMilestone is a milestone, cycle or fix version of the source.
type ImportMilestone struct {
	Name   string `json:"name"`
	Start  string `json:"start,omitempty"`
	Due    string `json:"due,omitempty"`
	Closed bool   `json:"closed,omitempty"`
}

// ImportData is a source read into neutral form.
type ImportData struct {
	Issues     []ImportIssue     `json:"issues"`
	Milestones []ImportMilestone `json:"milestones"`
	// Problems are what the reader skipped or could not read.
	Problems []string `json:"problems"`
	// ctx stops a read that is cancelled or runs out of time.
	ctx context.Context
}

// ImportMapping says what the source's people, statuses, types, extra
// fields and milestones become.
type ImportMapping struct {
	// Users maps a source person (ImportUser.Ref) to a Work person; a
	// missing or empty one leaves the issue unassigned and names the
	// person in text.
	Users map[string]string `json:"users"`
	// Statuses maps a source status to a Work status; a status outside
	// the issue type's workflow falls back to its first status, or its
	// first done status for closed items.
	Statuses map[string]string `json:"statuses"`
	// Types maps a source type to a Work issue type of the project; the
	// default is the project's first type.
	Types map[string]string `json:"types"`
	// Fields maps an extra source field to a custom field ID, to
	// "description" (added to the description) or to "" (left out).
	Fields map[string]string `json:"fields"`
	// Milestones is version, sprint, label or ignore.
	Milestones string `json:"milestones"`
	// BoardID is the scrum board that gets the sprints.
	BoardID string `json:"boardId"`
	// KeepNumbers gives issues the source's numbers (ABC-12 becomes
	// KEY-12), allowed when the project has no issues and the numbers do
	// not repeat.
	KeepNumbers bool `json:"keepNumbers"`
	// Attachments copies files the source lets Core read.
	Attachments bool `json:"attachments"`
	// Again makes a second copy of the items an earlier import already
	// made; they are skipped otherwise.
	Again bool `json:"again"`
}

// ImportCount is one source value with how often it occurs and what it
// maps to.
type ImportCount struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	Email    string `json:"email,omitempty"`
	Count    int    `json:"count"`
	MappedTo string `json:"mappedTo"`
	// Suggested is a person whose email matches, for the administrator to
	// confirm; it is not used until it is chosen in the mapping.
	Suggested     string `json:"suggested,omitempty"`
	SuggestedName string `json:"suggestedName,omitempty"`
}

// ImportReport is a dry run's or a run's account of an import.
type ImportReport struct {
	Issues      int           `json:"issues"`
	Comments    int           `json:"comments"`
	Attachments int           `json:"attachments"`
	Links       int           `json:"links"`
	Milestones  int           `json:"milestones"`
	Users       []ImportCount `json:"users"`
	Statuses    []ImportCount `json:"statuses"`
	Types       []ImportCount `json:"types"`
	Fields      []ImportCount `json:"fields"`
	// KeepNumbers says whether the source's numbers can be kept.
	KeepNumbers bool `json:"keepNumbers"`
	// Sample shows the first items and the keys they get.
	Sample []ImportSample `json:"sample"`
	// Problems are what will be, or was, skipped or changed.
	Problems []string `json:"problems"`
	// Existing counts the items an earlier import made that are still in
	// Work, in the projects ExistingIn names (by key).
	Existing   int      `json:"existing"`
	ExistingIn []string `json:"existingIn"`
	// Created, Skipped and Copied count a run's results.
	Created int `json:"created"`
	Skipped int `json:"skipped"`
	Copied  int `json:"copied"`
}

// ImportSample is one item of a dry run.
type ImportSample struct {
	Ref     string `json:"ref"`
	Summary string `json:"summary"`
	Key     string `json:"key"`
	Type    string `json:"type"`
	Status  string `json:"status"`
}

// ImportJob is an import as the administrator sees it.
type ImportJob struct {
	ID            string        `json:"id"`
	ProjectID     string        `json:"projectId"`
	ProjectKey    string        `json:"projectKey"`
	Source        string        `json:"source"`
	Name          string        `json:"name"`
	State         string        `json:"state"`
	Total         int           `json:"total"`
	Done          int           `json:"done"`
	Message       string        `json:"message"`
	Mapping       ImportMapping `json:"mapping"`
	Checked       bool          `json:"checked"`
	Report        ImportReport  `json:"report"`
	CreatedBy     string        `json:"createdBy"`
	CreatedByName string        `json:"createdByName"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`
	FinishedAt    *time.Time    `json:"finishedAt"`
}

// ImportGitLabInput reads a GitLab project's issues through its API.
type ImportGitLabInput struct {
	ProjectID string `json:"projectId"`
	BaseURL   string `json:"baseUrl"`
	Path      string `json:"path"`
	Token     string `json:"token"`
	// AllowPrivate lets the import reach a GitLab on a private address
	// (never loopback, link-local or Core's own addresses).
	AllowPrivate bool `json:"allowPrivate"`
}

func importAdmin(v Viewer) error {
	if !v.Admin {
		return refuse(403, "Only administrators import issues")
	}
	return nil
}

func (m *Module) importJob(ctx context.Context, q querier, id string) (ImportJob, error) {
	var j ImportJob
	var mapping, report []byte
	if !uuidPattern.MatchString(id) {
		return j, errNotFound
	}
	err := q.QueryRow(ctx, `SELECT j.id::text,j.project_id::text,p.key,j.source,j.name,j.state,j.total,j.done,j.message,j.mapping,j.checked IS NOT NULL,j.report,
 j.created_by,j.created_by_name,j.created_at,j.updated_at,j.finished_at
 FROM work_import_jobs j JOIN work_projects p ON p.id=j.project_id AND p.tenant_id=j.tenant_id WHERE j.tenant_id=$1 AND j.id::text=$2`, tenantOf(ctx), id).
		Scan(&j.ID, &j.ProjectID, &j.ProjectKey, &j.Source, &j.Name, &j.State, &j.Total, &j.Done, &j.Message, &mapping, &j.Checked, &report,
			&j.CreatedBy, &j.CreatedByName, &j.CreatedAt, &j.UpdatedAt, &j.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, errNotFound
	}
	if err != nil {
		return j, err
	}
	_ = json.Unmarshal(mapping, &j.Mapping)
	_ = json.Unmarshal(report, &j.Report)
	if (j.State == "fetching" || j.State == "running") && m.now().Sub(j.UpdatedAt) > importStale {
		// A Core that stopped mid-job left it: running it again resumes.
		j.State = "failed"
		j.Message = "The import stopped before it finished; run it again to continue where it stopped."
	}
	return j, nil
}

func (m *Module) listImports(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := importAdmin(m.viewer(r)); err != nil {
		fail(w, err, "Imports")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_import_jobs WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 100`, tenantOf(ctx))
	if err != nil {
		fail(w, err, "Imports")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Imports")
		return
	}
	out := []ImportJob{}
	for _, id := range ids {
		j, err := m.importJob(ctx, m.DB, id)
		if err != nil {
			fail(w, err, "Imports")
			return
		}
		j.Report.Sample, j.Report.Users, j.Report.Statuses, j.Report.Types, j.Report.Fields = nil, nil, nil, nil, nil
		out = append(out, j)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := importAdmin(m.viewer(r)); err != nil {
		fail(w, err, "Import")
		return
	}
	j, err := m.importJob(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 200, j)
}

// importTarget checks who imports into which project and the rate, before
// anything is read.
func (m *Module) importTarget(ctx context.Context, v Viewer, projectRef, source string) (projectRow, error) {
	if err := importAdmin(v); err != nil {
		return projectRow{}, err
	}
	if !slices.Contains(importSources, source) {
		return projectRow{}, refuse(400, "Choose a source: "+strings.Join(importSources, ", "))
	}
	p, _, err := m.project(ctx, v, projectRef)
	if err != nil {
		return p, err
	}
	if p.ArchivedAt != nil {
		return p, refuse(409, "The project is archived; restore it first")
	}
	if err := m.allow(ctx, v.UserID, "import", importJobsPerMinute); err != nil {
		return p, err
	}
	return p, nil
}

// newImportJob inserts a job that is reading its source.
func (m *Module) newImportJob(ctx context.Context, r *http.Request, v Viewer, p projectRow, source, name, baseURL, secret string, allowPrivate bool) (string, error) {
	id := platform.ID()
	sealed := ""
	if secret != "" {
		if m.Vault == nil {
			return "", refuse(503, "Core has no key to seal the token with")
		}
		sealed = m.Vault.SealFor(importSealPurpose, id, secret)
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_import_jobs(tenant_id,id,project_id,source,name,base_url,state,secret,allow_private,created_by,created_by_name)
 VALUES($1,$2,$3,$4,$5,$6,'fetching',$7,$8,$9,$10)`, tenantOf(ctx), id, p.ID, source, Cut(name, 300), Cut(baseURL, 500), sealed, allowPrivate, v.UserID, v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.import.create", p.Key, "success", nil, map[string]any{"job": id, "source": source, "name": Cut(name, 300), "allowPrivate": allowPrivate})
	})
	return id, err
}

// storeImport keeps what a read found, unless the job was cancelled; a
// failed read keeps no token.
func (m *Module) storeImport(ctx context.Context, id string, data *ImportData, err error) {
	t := tenantOf(ctx)
	bg := context.WithoutCancel(ctx)
	if err == nil {
		var raw []byte
		if raw, err = json.Marshal(data); err == nil && len(raw) > importMaxData {
			err = refuse(413, "The source has too much to import at once; split it")
		}
		if err == nil {
			_, err = m.DB.Exec(bg, `UPDATE work_import_jobs SET state='ready',data=$3,total=$4,message='',updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='fetching'`, t, id, raw, len(data.Issues))
		}
	}
	if err != nil {
		_, _ = m.DB.Exec(bg, `UPDATE work_import_jobs SET state='failed',secret='',message=$3,updated_at=now(),finished_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='fetching'`, t, id, Cut(importMessage(err), 1000))
	}
}

// liveSource says a source is read through its API, files included.
func liveSource(source string) bool { return source == "gitlab" || source == "jira" }

// uploadImport takes an export file (the request body) and reads it in the
// background: the rate and a transfer slot are taken before the body is.
func (m *Module) uploadImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	q := r.URL.Query()
	source := q.Get("source")
	if liveSource(source) || !slices.Contains(importSources, source) {
		platform.Error(w, 400, "Choose a file source: jira_csv, jira_json, jira_xml, trello, linear_csv or github_json")
		return
	}
	p, err := m.importTarget(ctx, v, q.Get("project"), source)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	release, err := takeSlot(ctx, importSlots, 5*time.Second)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, importMaxBytes))
	if err != nil {
		release()
		platform.Error(w, 413, "The file is larger than 64 MB; split the export")
		return
	}
	id, err := m.newImportJob(ctx, r, v, p, source, cleanName(q.Get("name")), "", "", false)
	if err != nil {
		release()
		fail(w, err, "Import")
		return
	}
	go func() {
		defer release()
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), importParseTime)
		defer cancel()
		defer watchJob(id, cancel)()
		data, err := readExport(rctx, source, body)
		m.storeImport(rctx, id, data, err)
	}()
	j, err := m.importJob(ctx, m.DB, id)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, j)
}

// gitlabImport starts reading a GitLab project; the job is ready when the
// read finishes.
func (m *Module) gitlabImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in ImportGitLabInput
	if !platform.Decode(w, r, &in) {
		return
	}
	src, err := newGitLabSource(in.BaseURL, in.Path, in.Token, in.AllowPrivate)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	p, err := m.importTarget(ctx, v, in.ProjectID, "gitlab")
	if err != nil {
		fail(w, err, "Import")
		return
	}
	id, err := m.newImportJob(ctx, r, v, p, "gitlab", src.path, src.base, in.Token, in.AllowPrivate)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	go m.fetchSource(context.WithoutCancel(ctx), id, src)
	j, err := m.importJob(ctx, m.DB, id)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, j)
}

// fetchSource reads a source into its job, waiting its turn.
func (m *Module) fetchSource(ctx context.Context, id string, src importSource) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	defer watchJob(id, cancel)()
	release, err := takeSlot(ctx, importSlots, time.Hour)
	if err != nil {
		m.storeImport(ctx, id, nil, err)
		return
	}
	defer release()
	t := tenantOf(ctx)
	beat := func(n int) {
		tag, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET total=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='fetching'`, t, id, n)
		if err == nil && tag.RowsAffected() == 0 {
			cancel() // closed meanwhile
		}
	}
	data, err := src.read(ctx, beat)
	m.storeImport(ctx, id, data, err)
}

// importMessage is an error as a person may read it: refusals and source
// errors as they are, anything else in general terms.
func importMessage(err error) string {
	var h httpError
	if errors.As(err, &h) {
		return h.message
	}
	var s sourceError
	if errors.As(err, &s) {
		return s.Error()
	}
	return "The import failed; see Core's log"
}

// loadImport reads a job's data and the project.
func (m *Module) loadImport(ctx context.Context, v Viewer, id string) (ImportJob, *ImportData, projectRow, error) {
	j, err := m.importJob(ctx, m.DB, id)
	if err != nil {
		return j, nil, projectRow{}, err
	}
	p, _, err := m.project(ctx, v, j.ProjectID)
	if err != nil {
		return j, nil, p, err
	}
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT data FROM work_import_jobs WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&raw); err != nil {
		return j, nil, p, err
	}
	if raw == nil {
		if j.State == "fetching" {
			return j, nil, p, refuse(409, "The import has no data yet; wait until the source is read")
		}
		return j, nil, p, refuse(409, "The import no longer keeps the source (it was closed, or kept longer than Work Settings allow); start a new import")
	}
	var d ImportData
	if err := json.Unmarshal(raw, &d); err != nil {
		return j, nil, p, err
	}
	return j, &d, p, nil
}

// checkImport is the dry run: it saves the mapping and reports.
func (m *Module) checkImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := importAdmin(v); err != nil {
		fail(w, err, "Import")
		return
	}
	var in ImportMapping
	if !platform.Decode(w, r, &in) {
		return
	}
	j, data, p, err := m.loadImport(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Import")
		return
	}
	if j.State != "ready" && j.State != "failed" {
		platform.Error(w, 409, "Only a ready or stopped import is checked")
		return
	}
	plan, err := m.planImport(ctx, p, j, data, in)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	mapping, _ := json.Marshal(plan.mapping)
	report, _ := json.Marshal(plan.report)
	if _, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET mapping=$3,checked=$3,report=$4,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), j.ID, mapping, report); err != nil {
		fail(w, err, "Import")
		return
	}
	j, err = m.importJob(ctx, m.DB, j.ID)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 200, j)
}

// runImport runs a checked import in the background.
func (m *Module) runImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := importAdmin(v); err != nil {
		fail(w, err, "Import")
		return
	}
	j, data, p, err := m.loadImport(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Import")
		return
	}
	if !j.Checked {
		platform.Error(w, 409, "Check the import first (dry run)")
		return
	}
	plan, err := m.planImport(ctx, p, j, data, j.Mapping)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	// One run at a time: the claim moves a ready (or stopped) job only,
	// or one whose runner stopped beating, and gives it a new lease; a run
	// that loses its lease stops at its next heartbeat.
	lease := platform.ID()
	tag, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET state='running',lease=$4,message='',updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND checked IS NOT NULL AND data IS NOT NULL
 AND (state IN ('ready','failed') OR (state='running' AND updated_at<now()-make_interval(secs=>$3)))`, tenantOf(ctx), j.ID, importStale.Seconds(), lease)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The import is running or finished")
		return
	}
	platform.Audit(m.DB, r, "work.import.run", p.Key, "success")
	ar := r.Clone(context.WithoutCancel(ctx))
	ar.Body = http.NoBody
	go m.executeImport(context.WithoutCancel(ctx), ar, v, p, j, data, plan, lease)
	j, err = m.importJob(ctx, m.DB, j.ID)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, j)
}

// cancelImport stops a job that has not run, or erases a finished job's
// stored data and token; the issues it made stay.
func (m *Module) cancelImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := importAdmin(v); err != nil {
		fail(w, err, "Import")
		return
	}
	j, err := m.importJob(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Import")
		return
	}
	// A read or run in progress is cancelled: it stops (on any Core) at
	// its next heartbeat; issues it made stay.
	state := j.State
	if state != "done" {
		state = "cancelled"
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_import_jobs SET state=$3,data=NULL,secret='',lease='',updated_at=now(),finished_at=COALESCE(finished_at,now()) WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), j.ID, state); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.import.close", j.ProjectKey, "success", nil, map[string]any{"job": j.ID, "state": state})
	})
	if err != nil {
		fail(w, err, "Import")
		return
	}
	stopJob(j.ID)
	j, err = m.importJob(ctx, m.DB, j.ID)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 200, j)
}

// importPlan is a mapping checked against the project.
type importPlan struct {
	mapping  ImportMapping
	report   ImportReport
	types    map[string]string // source type → type ID
	typeName map[string]string
	// statuses is per type ID: source status → status ID.
	statuses map[string]map[string]string
	initial  map[string]string // type ID → workflow's first status
	done     map[string]string // type ID → workflow's first done status
	statName map[string]string
	users    map[string]string // source ref → user ID
	userName map[string]string // user ID → name
	fields   map[string]Field  // source field → custom field
	toText   map[string]bool   // source fields added to the description
	level    map[string]int    // type ID → level, for parents
	board    string
	existing map[string]string // source ref → issue an earlier import made
}

func (m *Module) planImport(ctx context.Context, p projectRow, j ImportJob, d *ImportData, in ImportMapping) (*importPlan, error) {
	t := tenantOf(ctx)
	pl := &importPlan{types: map[string]string{}, typeName: map[string]string{}, statuses: map[string]map[string]string{}, initial: map[string]string{},
		done: map[string]string{}, statName: map[string]string{}, users: map[string]string{}, userName: map[string]string{}, fields: map[string]Field{}, toText: map[string]bool{}, level: map[string]int{}}
	rep := &pl.report
	rep.Problems = append([]string{}, d.Problems...)
	problem := func(s string) {
		if len(rep.Problems) < importProblemsMax {
			rep.Problems = append(rep.Problems, s)
		}
	}
	if in.Milestones == "" {
		in.Milestones = "version"
	}
	if !slices.Contains([]string{"version", "sprint", "label", "ignore"}, in.Milestones) {
		return nil, refuse(400, "milestones must be version, sprint, label or ignore")
	}
	if in.Users == nil {
		in.Users = map[string]string{}
	}
	if in.Statuses == nil {
		in.Statuses = map[string]string{}
	}
	if in.Types == nil {
		in.Types = map[string]string{}
	}
	if in.Fields == nil {
		in.Fields = map[string]string{}
	}
	if in.Attachments && !liveSource(j.Source) {
		in.Attachments = false
	}
	// Issue types of the project.
	rows, err := m.DB.Query(ctx, `SELECT t.id::text,t.name,t.level FROM work_issue_types t WHERE t.tenant_id=$1 AND NOT t.archived
 AND (cardinality($2::uuid[])=0 OR t.id=ANY($2::uuid[])) ORDER BY t.position,lower(t.name)`, t, p.IssueTypeIDs)
	if err != nil {
		return nil, err
	}
	var typeIDs []string
	for rows.Next() {
		var id, name string
		var level int
		if err := rows.Scan(&id, &name, &level); err != nil {
			rows.Close()
			return nil, err
		}
		typeIDs = append(typeIDs, id)
		pl.typeName[id] = name
		pl.level[id] = level
	}
	rows.Close()
	if len(typeIDs) == 0 {
		return nil, refuse(409, "The project has no issue types")
	}
	// Statuses, by name and category.
	type status struct{ id, name, category string }
	rows, err = m.DB.Query(ctx, `SELECT id::text,name,category FROM work_statuses WHERE tenant_id=$1`, t)
	if err != nil {
		return nil, err
	}
	statuses := map[string]status{}
	for rows.Next() {
		var s status
		if err := rows.Scan(&s.id, &s.name, &s.category); err != nil {
			rows.Close()
			return nil, err
		}
		statuses[s.id] = s
		pl.statName[s.id] = s.name
	}
	rows.Close()
	// Each type's workflow, read once.
	defs := map[string]Definition{}
	for _, id := range typeIDs {
		wf, err := workflowOf(ctx, m.DB, p.ID, id)
		if err != nil {
			return nil, err
		}
		def, err := projectDefinition(ctx, m.DB, p.ID, wf)
		if err != nil {
			return nil, err
		}
		defs[id] = def
		pl.initial[id] = def.Initial
		pl.statuses[id] = map[string]string{}
		for _, s := range def.Statuses {
			if pl.done[id] == "" && statuses[s].category == "done" {
				pl.done[id] = s
			}
		}
		if pl.done[id] == "" {
			pl.done[id] = def.Initial
		}
		for src, to := range in.Statuses {
			if slices.Contains(def.Statuses, to) {
				pl.statuses[id][src] = to
			}
		}
	}
	// People of the tenant, to check and suggest.
	type person struct{ id, username, email, name string }
	rows, err = m.DB.Query(ctx, `SELECT u.id::text,u.username,COALESCE(to_jsonb(u)->>'email',''),COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username) FROM users u
 WHERE u.status='active' AND COALESCE(to_jsonb(u)->>'kind','person')='person' AND `+memberOf+` LIMIT 20000`, t)
	if err != nil {
		return nil, err
	}
	people := map[string]person{}
	var plist []person
	for rows.Next() {
		var x person
		if err := rows.Scan(&x.id, &x.username, &x.email, &x.name); err != nil {
			rows.Close()
			return nil, err
		}
		people[x.id] = x
		plist = append(plist, x)
	}
	rows.Close()
	// A person is suggested only by an email the source gives that matches
	// a person's email here (set by an administrator or from a verified
	// sign-in); a username alone is never enough. Suggestions are not used
	// until the administrator chooses them.
	suggest := func(u ImportUser) string {
		if strings.TrimSpace(u.Email) == "" {
			return ""
		}
		for _, x := range plist {
			if x.email != "" && strings.EqualFold(x.email, strings.TrimSpace(u.Email)) {
				return x.id
			}
		}
		return ""
	}
	// Custom fields.
	fields, err := m.fields(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]Field{}
	for _, f := range fields {
		byID[f.ID] = f
	}
	if in.Milestones == "sprint" {
		var kind string
		if !uuidPattern.MatchString(in.BoardID) || m.DB.QueryRow(ctx, `SELECT kind FROM work_boards WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, t, in.BoardID, p.ID).Scan(&kind) != nil || kind != "scrum" {
			return nil, refuse(400, "Choose a scrum board of the project for the sprints")
		}
		pl.board = in.BoardID
	}
	// Count what the data holds.
	users := map[string]*ImportCount{}
	statusCount := map[string]*ImportCount{}
	typeCount := map[string]*ImportCount{}
	fieldCount := map[string]*ImportCount{}
	countUser := func(u ImportUser) {
		if u.Ref == "" {
			return
		}
		c := users[u.Ref]
		if c == nil {
			c = &ImportCount{Ref: u.Ref, Name: u.Name, Email: u.Email}
			users[u.Ref] = c
		}
		c.Count++
	}
	numbers := map[int64]bool{}
	rep.KeepNumbers = true
	for _, x := range d.Issues {
		rep.Issues++
		rep.Comments += len(x.Comments)
		rep.Attachments += len(x.Attachments)
		rep.Links += len(x.Links)
		countUser(x.Reporter)
		countUser(x.Assignee)
		for _, c := range x.Comments {
			countUser(c.Author)
		}
		// Work-log authors and watchers are mapped like everyone else.
		for _, wl := range x.Worklogs {
			countUser(wl.Author)
		}
		for _, wu := range x.Watchers {
			countUser(wu)
		}
		for _, k := range []struct {
			m map[string]*ImportCount
			v string
		}{{statusCount, x.Status}, {typeCount, x.Type}} {
			if k.m[k.v] == nil {
				k.m[k.v] = &ImportCount{Ref: k.v, Name: k.v}
			}
			k.m[k.v].Count++
		}
		for f := range x.Fields {
			if fieldCount[f] == nil {
				fieldCount[f] = &ImportCount{Ref: f, Name: f}
			}
			fieldCount[f].Count++
		}
		if x.Number <= 0 || numbers[x.Number] {
			rep.KeepNumbers = false
		}
		numbers[x.Number] = true
	}
	rep.Milestones = len(d.Milestones)
	if pl.existing, rep.ExistingIn, err = m.importedBefore(ctx, j, d); err != nil {
		return nil, err
	}
	rep.Existing = len(pl.existing)
	skip := func(x ImportIssue) bool { return !in.Again && pl.existing[x.Ref] != "" }
	var issues int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID).Scan(&issues); err != nil {
		return nil, err
	}
	if issues > 0 {
		rep.KeepNumbers = false
	}
	if in.KeepNumbers && !rep.KeepNumbers {
		in.KeepNumbers = false
		problem("The source's numbers cannot be kept: the project already has issues, or the numbers are missing or repeat. Issues get new numbers.")
	}
	// Resolve the mapping, filling in suggestions for what it leaves out.
	for ref, c := range users {
		to := in.Users[ref]
		if s := suggest(ImportUser{Ref: ref, Email: c.Email}); s != "" {
			c.Suggested, c.SuggestedName = s, people[s].name
		}
		if _, ok := people[to]; !ok {
			to = ""
		}
		in.Users[ref] = to
		c.MappedTo = to
		if to != "" {
			pl.users[ref] = to
			pl.userName[to] = people[to].name
		}
	}
	for src, c := range typeCount {
		to := in.Types[src]
		if pl.typeName[to] == "" {
			to = ""
			for _, id := range typeIDs {
				if strings.EqualFold(pl.typeName[id], src) {
					to = id
				}
			}
			if to == "" {
				to = typeIDs[0]
			}
		}
		in.Types[src] = to
		pl.types[src] = to
		c.MappedTo = to
	}
	for src, c := range statusCount {
		to, set := in.Statuses[src]
		if !set || statuses[to].id == "" {
			to = ""
			for _, s := range statuses {
				if strings.EqualFold(s.name, src) {
					to = s.id
				}
			}
		}
		in.Statuses[src] = to
		c.MappedTo = to
		for _, id := range typeIDs {
			if to == "" || pl.statuses[id][src] != "" {
				continue
			}
			if slices.Contains(defs[id].Statuses, to) {
				pl.statuses[id][src] = to
			}
		}
	}
	for src, c := range fieldCount {
		to, set := in.Fields[src]
		if !set {
			to = "description"
		}
		switch {
		case to == "" || to == "description":
		case byID[to].ID != "" && slices.Contains([]string{"text", "longtext", "url", "number", "date", "label"}, byID[to].Type):
			pl.fields[src] = byID[to]
		default:
			problem(fmt.Sprintf("The field %s cannot go into that custom field (text, long text, URL, number, date or label fields only); it is added to the description.", Cut(src, 80)))
			to = "description"
		}
		if to == "description" {
			pl.toText[src] = true
		}
		in.Fields[src] = to
		c.MappedTo = to
	}
	for ref := range in.Users {
		if users[ref] == nil {
			delete(in.Users, ref)
		}
	}
	for _, k := range []map[string]string{in.Statuses, in.Types, in.Fields} {
		for ref := range k {
			if (k == nil) || (statusCount[ref] == nil && typeCount[ref] == nil && fieldCount[ref] == nil) {
				delete(k, ref)
			}
		}
	}
	list := func(c map[string]*ImportCount) []ImportCount {
		out := make([]ImportCount, 0, len(c))
		for _, x := range c {
			out = append(out, *x)
		}
		sort.Slice(out, func(a, b int) bool {
			if out[a].Count != out[b].Count {
				return out[a].Count > out[b].Count
			}
			return out[a].Ref < out[b].Ref
		})
		return out
	}
	rep.Users, rep.Statuses, rep.Types, rep.Fields = list(users), list(statusCount), list(typeCount), list(fieldCount)
	for ref, c := range users {
		if c.MappedTo == "" {
			problem(fmt.Sprintf("%s is not matched to a person: their items are unassigned and their name is kept in text.", Cut(nonEmpty(users[ref].Name, ref), 80)))
		}
	}
	// A sample of the keys.
	next := int64(0)
	if err := m.DB.QueryRow(ctx, `SELECT next_number FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, t, p.ID).Scan(&next); err != nil {
		return nil, err
	}
	for _, x := range d.Issues {
		if len(rep.Sample) >= 10 {
			break
		}
		if skip(x) {
			continue
		}
		n := next + int64(len(rep.Sample))
		if in.KeepNumbers {
			n = x.Number
		}
		ty := pl.types[x.Type]
		rep.Sample = append(rep.Sample, ImportSample{Ref: x.Ref, Summary: Cut(x.Summary, 120), Key: p.Key + "-" + strconv.FormatInt(n, 10), Type: pl.typeName[ty], Status: pl.statName[pl.statusFor(ty, x)]})
	}
	if !liveSource(j.Source) && rep.Attachments > 0 {
		problem("Attachments of this source are linked from the description, not copied.")
	} else if !in.Attachments && rep.Attachments > 0 {
		problem("Attachments are linked from the description, not copied: choose Copy Attachments to copy them.")
	}
	pl.mapping = in
	return pl, nil
}

// importedBefore finds the source's items that another import made and that
// are still in Work (not in the trash), with the keys of their projects. An
// address says which item it was; without one, in files, the reference has to
// come from the same kind of source and the title has to be the same.
func (m *Module) importedBefore(ctx context.Context, j ImportJob, d *ImportData) (map[string]string, []string, error) {
	refs, urls, titles := make([]string, len(d.Issues)), make([]string, len(d.Issues)), make([]string, len(d.Issues))
	for i, x := range d.Issues {
		refs[i], urls[i], titles[i] = Cut(x.Ref, 300), Cut(importURL(x.URL), 2000), strings.ToLower(x.Summary)
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (x.n) x.n,i.id::text,p.key FROM unnest($3::text[],$4::text[],$5::text[]) WITH ORDINALITY x(ref,url,title,n)
 JOIN work_import_refs r ON r.tenant_id=$1 AND r.job_id::text<>$2 AND (x.url<>'' AND r.url=x.url OR x.url='' AND r.url='' AND r.source=$6 AND lower(r.ref)=lower(x.ref))
 JOIN work_issues i ON i.id=r.issue_id AND i.tenant_id=r.tenant_id AND i.deleted_at IS NULL AND (x.url<>'' OR lower(i.summary)=x.title)
 JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id ORDER BY x.n,i.project_id::text<>$7,r.id`, tenantOf(ctx), j.ID, refs, urls, titles, j.Source, j.ProjectID)
	if err != nil {
		return nil, nil, err
	}
	out, in := map[string]string{}, []string{}
	var n int
	var id, key string
	_, err = pgx.ForEachRow(rows, []any{&n, &id, &key}, func() error {
		out[d.Issues[n-1].Ref] = id
		if !slices.Contains(in, key) {
			in = append(in, key)
		}
		return nil
	})
	slices.Sort(in)
	return out, in, err
}

// statusFor is the status an item gets on a type.
func (pl *importPlan) statusFor(typeID string, x ImportIssue) string {
	if s := pl.statuses[typeID][x.Status]; s != "" {
		return s
	}
	if x.Closed {
		return pl.done[typeID]
	}
	return pl.initial[typeID]
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// executeImport creates the issues, one transaction each, skipping items
// an earlier run of the job already made. It beats per item and per file
// copied while it holds its lease; a lost lease (the import was closed, or
// another run took it over) stops it without writing its end.
func (m *Module) executeImport(ctx context.Context, r *http.Request, v Viewer, p projectRow, j ImportJob, d *ImportData, pl *importPlan, lease string) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	defer watchJob(j.ID, cancel)()
	t := tenantOf(ctx)
	rep := pl.report
	rep.Created, rep.Skipped, rep.Copied = 0, 0, 0
	problem := func(s string) {
		if len(rep.Problems) < importProblemsMax {
			rep.Problems = append(rep.Problems, s)
		}
	}
	done := map[string]string{}
	// What an earlier import made stays as it is: new items may have it as
	// their parent or link to it, and it is not changed otherwise.
	before := map[string]string{}
	if !pl.mapping.Again {
		before = pl.existing
	}
	passed := 0
	madeOf := func(ref string) string { return cmp.Or(done[ref], before[ref]) }
	beat := func() bool {
		tag, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET done=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='running' AND lease=$4`, t, j.ID, len(done)+passed, lease)
		if err != nil || tag.RowsAffected() == 0 {
			cancel()
			return false
		}
		return true
	}
	var src importSource
	if liveSource(j.Source) && pl.mapping.Attachments {
		var sealed, base string
		var private bool
		if err := m.DB.QueryRow(ctx, `SELECT secret,base_url,allow_private FROM work_import_jobs WHERE tenant_id=$1 AND id::text=$2`, t, j.ID).Scan(&sealed, &base, &private); err == nil && sealed != "" && m.Vault != nil {
			if token, _, err := m.Vault.OpenFor(importSealPurpose, j.ID, sealed); err == nil {
				if s, err := sourceOf(j.Source, base, j.Name, token, private); err == nil {
					src = s
				}
			}
		}
		if src == nil {
			problem("Attachments were not copied: the token is no longer kept; they are linked instead.")
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT ref,issue_id::text FROM work_import_refs WHERE tenant_id=$1 AND job_id::text=$2`, t, j.ID)
	if err == nil {
		for rows.Next() {
			var ref, id string
			if rows.Scan(&ref, &id) == nil {
				done[ref] = id
			}
		}
		rows.Close()
	}
	versions, sprints := map[string]string{}, map[string]string{}
	var copied int64
	allowed := func(string) bool { return false }
	maxFile := int64(importMaxFile)
	if s, err := m.settings(ctx); err == nil {
		allowed = func(name string) bool {
			ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
			return ext != "" && slices.Contains(s.AttachmentTypes, ext) && !slices.Contains(blockedTypes, ext)
		}
		maxFile = min(maxFile, int64(s.MaxAttachmentMb)<<20)
	}
	finish := func(state, msg string) {
		report, _ := json.Marshal(rep)
		bg := context.WithoutCancel(ctx)
		_ = pgx.BeginFunc(bg, m.DB, func(tx pgx.Tx) error {
			// Only the run holding the lease ends the job: a closed job stays
			// closed. The token goes whatever the end.
			tag, err := tx.Exec(bg, `UPDATE work_import_jobs SET state=$3,message=$4,report=$5,done=$6,secret='',lease='',
 updated_at=now(),finished_at=CASE WHEN $3='done' THEN now() ELSE finished_at END WHERE tenant_id=$1 AND id::text=$2 AND state='running' AND lease=$7`, t, j.ID, state, Cut(msg, 1000), report, len(done)+passed, lease)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			return platform.AuditTx(bg, tx, r, "work.import.finish", p.Key, map[bool]string{true: "success", false: "failure"}[state == "done"], nil,
				map[string]any{"job": j.ID, "created": rep.Created, "skipped": rep.Skipped, "copied": rep.Copied})
		})
	}
	for _, x := range d.Issues {
		if !beat() {
			return
		}
		if ctx.Err() != nil {
			finish("failed", "The import ran out of time; run it again to continue where it stopped.")
			return
		}
		if done[x.Ref] != "" {
			rep.Skipped++
			continue
		}
		if before[x.Ref] != "" {
			rep.Skipped++
			passed++
			continue
		}
		// Files copied are those of an allowed type while the job's total
		// lasts; the others are linked in the description.
		var tryCopy []ImportAttachment
		if src != nil {
			for _, a := range x.Attachments {
				switch {
				case copied >= importMaxFiles:
					problem("The attachment limit for one import was reached; later files are linked.")
				case !allowed(a.Name):
					problem(fmt.Sprintf("%s: %s was linked, not copied (its file type is not allowed).", Cut(x.Ref, 80), Cut(a.Name, 80)))
				default:
					tryCopy = append(tryCopy, a)
					continue
				}
			}
		}
		var id string
		err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			var err error
			id, err = m.importIssueTx(ctx, tx, v, p, j, pl, x, tryCopy, versions, sprints)
			return err
		})
		if err != nil {
			slog.Warn("work: import item failed", "job", j.ID, "ref", Cut(x.Ref, 80), "error", err)
			problem(fmt.Sprintf("%s was not imported: %s", Cut(x.Ref, 80), importMessage(err)))
			if pl.mapping.KeepNumbers {
				finish("failed", "An issue could not be kept at its number; the import stopped. See the problems.")
				return
			}
			continue
		}
		done[x.Ref] = id
		rep.Created++
		// Copies, one at a time, each streamed into its own transaction.
		var notCopied []string
		for _, a := range tryCopy {
			n, err := m.copyAttachment(ctx, src, v, id, a, maxFile, beat)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				problem(fmt.Sprintf("%s: %s was linked, not copied (%s).", Cut(x.Ref, 80), Cut(a.Name, 80), importMessage(err)))
				notCopied = append(notCopied, "- "+Cut(a.Name, 200)+": "+Cut(a.URL, 2000))
				continue
			}
			copied += n
			rep.Copied++
		}
		if len(notCopied) > 0 {
			_, _ = m.DB.Exec(ctx, `UPDATE work_issues SET description=left(description||$3,65536) WHERE tenant_id=$1 AND id::text=$2`, t, id, "\n\nAttachments not copied:\n"+strings.Join(notCopied, "\n"))
		}
	}
	// Parents, once every item exists, through the same rules as an edit:
	// the same project, not in the trash, one level above.
	for _, x := range d.Issues {
		if x.Parent == "" || done[x.Ref] == "" {
			continue
		}
		parent := madeOf(x.Parent)
		if parent == "" {
			problem(fmt.Sprintf("%s: its parent %s was not imported, so it has none.", Cut(x.Ref, 80), Cut(x.Parent, 80)))
			continue
		}
		if err := m.importParent(ctx, p, pl, done[x.Ref], parent); err != nil {
			problem(fmt.Sprintf("%s: its parent %s was skipped (%s).", Cut(x.Ref, 80), Cut(x.Parent, 80), importMessage(err)))
		}
	}
	m.importRelations(ctx, v, p, d, done, madeOf, pl, problem)
	if !beat() {
		return
	}
	finish("done", "")
}

// importMaxWorklogs bounds the worklogs kept of one item.
const importMaxWorklogs = 500

// importRelations adds, once every item exists, the links between items
// of the import (other than parents) and the watchers mapped to people
// who may browse the project. A link to an item outside the import is
// noted as a problem.
func (m *Module) importRelations(ctx context.Context, v Viewer, p projectRow, d *ImportData, done map[string]string, madeOf func(string) string, pl *importPlan, problem func(string)) {
	t := tenantOf(ctx)
	type linkType struct{ id, name, outward, inward string }
	var types []linkType
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name,outward,inward FROM work_link_types WHERE tenant_id=$1 AND NOT archived`, t); err == nil {
		for rows.Next() {
			var lt linkType
			if rows.Scan(&lt.id, &lt.name, &lt.outward, &lt.inward) == nil {
				types = append(types, lt)
			}
		}
		rows.Close()
	}
	// kindOf finds the link type a source's name means, and whether it
	// reads from the other side.
	kindOf := func(kind string) (string, bool) {
		reverse := strings.HasPrefix(kind, "<")
		kind = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(kind, "<")))
		for _, lt := range types {
			switch kind {
			case strings.ToLower(lt.name), strings.ToLower(lt.outward):
				return lt.id, reverse
			case strings.ToLower(lt.inward):
				return lt.id, !reverse
			}
		}
		return "", false
	}
	browse := map[string]bool{}
	for _, x := range d.Issues {
		id := done[x.Ref]
		if id == "" || ctx.Err() != nil {
			continue
		}
		for _, rel := range x.Relations {
			other := madeOf(rel.Target)
			typeID, reverse := kindOf(rel.Kind)
			switch {
			case other == "":
				problem(fmt.Sprintf("%s: its link to %s was skipped (that item is not in this import).", Cut(x.Ref, 80), Cut(rel.Target, 80)))
				continue
			case typeID == "":
				problem(fmt.Sprintf("%s: its link %q to %s was skipped (no link type of that name).", Cut(x.Ref, 80), Cut(strings.TrimPrefix(rel.Kind, "<"), 60), Cut(rel.Target, 80)))
				continue
			case other == id:
				continue
			}
			source, target := id, other
			if reverse {
				source, target = other, id
			}
			_, _ = m.DB.Exec(ctx, `INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) VALUES($1,$2,$3::uuid,$4::uuid,$5::uuid,$6) ON CONFLICT DO NOTHING`,
				t, platform.ID(), typeID, source, target, v.UserID)
		}
		for _, w := range x.Watchers {
			uid := pl.users[w.Ref]
			if uid == "" {
				continue
			}
			ok, seen := browse[uid]
			if !seen {
				ok = m.CanBrowseProject(ctx, uid, p.ID)
				browse[uid] = ok
			}
			if ok {
				_, _ = m.DB.Exec(ctx, `INSERT INTO work_watchers(tenant_id,issue_id,user_id) VALUES($1,$2::uuid,$3) ON CONFLICT DO NOTHING`, t, id, uid)
			}
		}
	}
}

// importParent sets an imported issue's parent when the hierarchy allows it.
func (m *Module) importParent(ctx context.Context, p projectRow, pl *importPlan, child, parent string) error {
	var typeID string
	var current *string
	if err := m.DB.QueryRow(ctx, `SELECT type_id::text,parent_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), child).Scan(&typeID, &current); err != nil {
		return err
	}
	if current != nil {
		return nil
	}
	id, err := m.checkParent(ctx, Viewer{}, p, parent, pl.level[typeID], child)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE work_issues SET parent_id=$3::uuid WHERE tenant_id=$1 AND id::text=$2 AND parent_id IS NULL`, tenantOf(ctx), child, id)
	return err
}

// copyAttachment streams one file of the source into an attachment of the
// issue, under a transfer slot and the size limit, in its own transaction.
func (m *Module) copyAttachment(ctx context.Context, src importSource, v Viewer, issueID string, a ImportAttachment, maxFile int64, beat func() bool) (int64, error) {
	release, err := takeSlot(ctx, importDownloads, 10*time.Minute)
	if err != nil {
		return 0, err
	}
	defer release()
	name, body, err := src.open(ctx, a)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var size int64
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		size, err = m.importFileTx(ctx, tx, v, issueID, name, io.LimitReader(body, maxFile+1), maxFile, beat)
		return err
	})
	return size, err
}

// importFileTx stores a file read from r in chunks, with its type sniffed
// from the first bytes; past max it is refused.
func (m *Module) importFileTx(ctx context.Context, tx pgx.Tx, v Viewer, issueID, name string, r io.Reader, max int64, beat func() bool) (int64, error) {
	t := tenantOf(ctx)
	id := platform.ID()
	h := sha256.New()
	buf := make([]byte, chunkSize)
	var size int64
	ctype := ""
	for n := 0; ; n++ {
		k, err := io.ReadFull(r, buf)
		if k > 0 {
			if size += int64(k); size > max {
				return 0, badSource("larger than the size Work Settings allow")
			}
			if ctype == "" {
				ctype = sniff(buf[:k])
			}
			h.Write(buf[:k])
			if _, err := tx.Exec(ctx, `INSERT INTO work_attachment_chunks(tenant_id,attachment_id,n,data) VALUES($1,$2,$3,$4)`, t, id, n, buf[:k]); err != nil {
				return 0, err
			}
			if n%16 == 15 && beat != nil && !beat() {
				return 0, context.Canceled
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return 0, badSource("the file could not be read")
		}
	}
	if ctype == "" {
		ctype = sniff(nil)
	}
	_, err := tx.Exec(ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256,created_by,created_by_name,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,now())`,
		t, id, issueID, name, ctype, size, hex.EncodeToString(h.Sum(nil)), v.UserID, v.Name)
	return size, err
}

// importIssueTx creates one issue with its comments, links, files and the
// record of its old key.
func (m *Module) importIssueTx(ctx context.Context, tx pgx.Tx, v Viewer, p projectRow, j ImportJob, pl *importPlan, x ImportIssue, copies []ImportAttachment, versions, sprints map[string]string) (string, error) {
	t := tenantOf(ctx)
	typeID := pl.types[x.Type]
	status := pl.statusFor(typeID, x)
	wf, err := workflowOf(ctx, tx, p.ID, typeID)
	if err != nil {
		return "", err
	}
	var number int64
	if pl.mapping.KeepNumbers {
		number = x.Number
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET next_number=GREATEST(next_number,$3+1) WHERE tenant_id=$1 AND id::text=$2`, t, p.ID, number); err != nil {
			return "", err
		}
	} else if err := tx.QueryRow(ctx, `UPDATE work_projects SET next_number=next_number+1 WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL RETURNING next_number-1`, t, p.ID).Scan(&number); err != nil {
		return "", refuse(409, "The project is archived")
	}
	key := p.Key + "-" + strconv.FormatInt(number, 10)
	if pl.mapping.KeepNumbers {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND number=$3)`, t, p.ID, number).Scan(&taken); err != nil || taken {
			return "", refuse(409, key+" is taken")
		}
	}
	summary := Cut(strings.TrimSpace(strings.Join(strings.Fields(x.Summary), " ")), 255)
	if summary == "" {
		summary = "(No summary) " + Cut(x.Ref, 200)
	}
	// The description keeps what has no place of its own.
	var b strings.Builder
	b.WriteString(x.Description)
	var extra []string
	user := func(u ImportUser) (string, string) {
		if id := pl.users[u.Ref]; id != "" {
			return id, pl.userName[id]
		}
		return "", ""
	}
	reporterID, reporterName := user(x.Reporter)
	if reporterID == "" {
		reporterID, reporterName = v.UserID, v.Name
		if x.Reporter.Ref != "" {
			extra = append(extra, "Reported by: "+nonEmpty(x.Reporter.Name, x.Reporter.Ref))
		}
	}
	assigneeID, assigneeName := user(x.Assignee)
	if assigneeID == "" && x.Assignee.Ref != "" {
		extra = append(extra, "Assigned in the source to: "+nonEmpty(x.Assignee.Name, x.Assignee.Ref))
	}
	labels := []string{}
	for _, l := range x.Labels {
		if l = labelText(l); l != "" && !slices.Contains(labels, l) && len(labels) < 20 {
			labels = append(labels, l)
		}
	}
	versionIDs := []string{}
	var sprintID *string
	if ms := strings.TrimSpace(x.Milestone); ms != "" {
		switch pl.mapping.Milestones {
		case "version":
			id, err := m.importVersionTx(ctx, tx, p, ms, versions)
			if err != nil {
				return "", err
			}
			versionIDs = append(versionIDs, id)
		case "sprint":
			id, err := m.importSprintTx(ctx, tx, v, p, pl.board, ms, sprints)
			if err != nil {
				return "", err
			}
			sprintID = &id
		case "label":
			if l := labelText(ms); l != "" && !slices.Contains(labels, l) && len(labels) < 20 {
				labels = append(labels, l)
			}
		}
	}
	var fieldKeys []string
	for f := range x.Fields {
		fieldKeys = append(fieldKeys, f)
	}
	sort.Strings(fieldKeys)
	type value struct {
		f Field
		s *stored
	}
	var values []value
	for _, f := range fieldKeys {
		val := strings.TrimSpace(x.Fields[f])
		if val == "" {
			continue
		}
		if def, ok := pl.fields[f]; ok {
			var raw []byte
			if def.Type == "number" {
				n, err := strconv.ParseFloat(val, 64)
				if err == nil {
					raw, _ = json.Marshal(n)
				}
			} else if def.Type == "label" {
				raw, _ = json.Marshal([]string{labelText(val)})
			} else if def.Type == "date" {
				raw, _ = json.Marshal(importDay(val))
			} else {
				raw, _ = json.Marshal(val)
			}
			if s, err := def.normalize(raw); err == nil && s != nil && len(s.refs) == 0 {
				values = append(values, value{def, s})
				continue
			}
		}
		if pl.toText[f] || pl.fields[f].ID != "" {
			extra = append(extra, Cut(f, 80)+": "+Cut(val, 2000))
		}
	}
	var links []string
	for _, a := range x.Attachments {
		// Files to be copied are added after the issue; the rest are linked.
		if !slices.Contains(copies, a) && a.URL != "" {
			links = append(links, "- "+Cut(a.Name, 200)+": "+Cut(a.URL, 2000))
		}
	}
	if x.URL != "" {
		extra = append(extra, "Imported from: "+Cut(x.URL, 2000))
	} else {
		extra = append(extra, "Imported from: "+Cut(x.Ref, 300))
	}
	if len(extra) > 0 {
		b.WriteString("\n\n---\n")
		b.WriteString(strings.Join(extra, "\n"))
	}
	if len(links) > 0 {
		b.WriteString("\n\nAttachments in the source:\n")
		b.WriteString(strings.Join(links, "\n"))
	}
	description := Cut(b.String(), 65536)
	created := importTime(x.Created, m.now())
	updated := importTime(x.Updated, created)
	var resolved *time.Time
	var category string
	if err := tx.QueryRow(ctx, `SELECT category FROM work_statuses WHERE tenant_id=$1 AND id::text=$2`, t, status).Scan(&category); err != nil {
		return "", err
	}
	resolution := ""
	if category == "done" {
		resolution = "done"
		at := updated
		if x.Resolved != nil {
			at = importTime(*x.Resolved, updated)
		}
		resolved = &at
	}
	priority := importPriority(x.Priority)
	var due *string
	if d := importDay(x.Due); d != "" {
		due = &d
	}
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO work_issues(tenant_id,id,project_id,number,key,type_id,summary,description,status_id,workflow_id,resolution,priority,reporter_id,reporter_name,
 assignee_id,assignee_name,labels,fix_version_ids,due_date,sprint_id,created_at,updated_at,resolved_at,search)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18::uuid[],$19::date,$20::uuid,$21,$22,$23,
 setweight(to_tsvector('simple',$5||' '||$7),'A')||setweight(to_tsvector('simple',left($8,100000)),'C'))`,
		t, id, p.ID, number, key, typeID, summary, description, status, wf, resolution, priority, reporterID, reporterName,
		assigneeID, assigneeName, labels, versionIDs, due, sprintID, created, updated, resolved); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_status_log(tenant_id,issue_id,project_id,from_status,to_status,at) VALUES($1,$2,$3,NULL,$4,$5)`, t, id, p.ID, status, created); err != nil {
		return "", err
	}
	if err := rankLastTx(ctx, tx, p.ID, id); err != nil {
		return "", err
	}
	for _, val := range values {
		if _, err := tx.Exec(ctx, `INSERT INTO work_field_values(tenant_id,issue_id,field_id,value,text_value,num_value,date_value) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			t, id, val.f.ID, val.s.value, val.s.text, val.s.num, val.s.date); err != nil {
			return "", err
		}
	}
	for n, c := range x.Comments {
		if n >= importMaxComments {
			break
		}
		body := strings.TrimSpace(c.Body)
		if body == "" {
			continue
		}
		// An imported comment is the importer's, marked with its source
		// author, whatever the mapping: no one here is made to have written
		// it. It is internal: the source's audience is not known, so
		// customers never see it.
		author := nonEmpty(c.Author.Name, nonEmpty(c.Author.Ref, "Unknown"))
		if mapped, name := user(c.Author); mapped != "" {
			author = name
		}
		authorName := Cut(author, 120) + " (imported by " + Cut(v.Name, 60) + ")"
		if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name,created_at) VALUES($1,$2,$3,$4,'internal',$5,$6,$7)`,
			t, platform.ID(), id, Cut(body, 65536), v.UserID, Cut(authorName, 200), importTime(c.Created, created)); err != nil {
			return "", err
		}
	}
	// Worklogs are the importer's, marked with their source author like
	// comments, so no one here is made to have logged time; the issue's
	// time spent counts them.
	spent := 0
	for _, w := range x.Worklogs {
		if w.Minutes < 1 || w.Minutes > 100000 {
			continue
		}
		author := nonEmpty(w.Author.Name, nonEmpty(w.Author.Ref, "Unknown"))
		if mapped, name := user(w.Author); mapped != "" {
			author = name
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_worklogs(tenant_id,id,issue_id,user_id,user_name,minutes,started_at,note) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			t, platform.ID(), id, v.UserID, Cut(Cut(author, 120)+" (imported by "+Cut(v.Name, 60)+")", 200), w.Minutes, importTime(w.Started, created), Cut(w.Comment, 2000)); err != nil {
			return "", err
		}
		spent += w.Minutes
	}
	if spent > 0 {
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET time_spent=LEAST(time_spent+$3,10000000) WHERE tenant_id=$1 AND id=$2`, t, id, spent); err != nil {
			return "", err
		}
	}
	for _, l := range x.Links {
		if l.Kind != "merge_request" || l.Ref == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_refs(tenant_id,issue_id,kind,ref,title,url,created_by) VALUES($1,$2,'merge_request',$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			t, id, Cut(l.Ref, 300), Cut(l.Title, 300), Cut(importURL(l.URL), 2000), v.UserID); err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_import_refs(tenant_id,job_id,project_id,source,ref,url,issue_id) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		t, j.ID, p.ID, j.Source, Cut(x.Ref, 300), Cut(importURL(x.URL), 2000), id); err != nil {
		return "", err
	}
	if err := historyTx(ctx, tx, id, v, "created", "", key); err != nil {
		return "", err
	}
	return id, historyTx(ctx, tx, id, v, "imported", "", "Imported by "+Cut(v.Name, 60)+" from "+Cut(x.Ref, 300))
}

func (m *Module) importVersionTx(ctx context.Context, tx pgx.Tx, p projectRow, name string, cache map[string]string) (string, error) {
	name = Cut(strings.TrimSpace(name), 80)
	if id := cache[strings.ToLower(name)]; id != "" {
		return id, nil
	}
	t := tenantOf(ctx)
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM work_versions WHERE tenant_id=$1 AND project_id::text=$2 AND lower(name)=lower($3) LIMIT 1`, t, p.ID, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO work_versions(tenant_id,id,project_id,name) VALUES($1,$2,$3,$4)`, t, id, p.ID, name)
	}
	if err != nil {
		return "", err
	}
	cache[strings.ToLower(name)] = id
	return id, nil
}

func (m *Module) importSprintTx(ctx context.Context, tx pgx.Tx, v Viewer, p projectRow, board, name string, cache map[string]string) (string, error) {
	name = Cut(strings.TrimSpace(name), 80)
	if id := cache[strings.ToLower(name)]; id != "" {
		return id, nil
	}
	t := tenantOf(ctx)
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM work_sprints WHERE tenant_id=$1 AND board_id::text=$2 AND lower(name)=lower($3) LIMIT 1`, t, board, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = platform.ID()
		// Imported sprints are closed history, never started here.
		_, err = tx.Exec(ctx, `INSERT INTO work_sprints(tenant_id,id,board_id,project_id,name,state,position,created_by)
 VALUES($1,$2,$3,$4,$5,'closed',(SELECT COALESCE(max(position),0)+1 FROM work_sprints WHERE tenant_id=$1 AND board_id::text=$3),$6)`, t, id, board, p.ID, name, v.UserID)
	}
	if err != nil {
		return "", err
	}
	cache[strings.ToLower(name)] = id
	return id, nil
}

// ImportResolved is where an old issue address or key went.
type ImportResolved struct {
	Key string `json:"key"`
}

// resolveImport finds the issue an old address or key became, for
// people who may browse it; anything else is not found. Several imports
// may have kept the same old key: the newest the caller may browse wins.
// With go=1 it redirects the browser to the issue.
func (m *Module) resolveImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	from := strings.TrimSpace(r.URL.Query().Get("from"))
	if from == "" || len(from) > 2000 {
		platform.Error(w, 400, "from must name an old issue address or key")
		return
	}
	if err := m.allow(ctx, v.UserID, "import-resolve", resolvesPerMinute); err != nil {
		fail(w, err, "Issue")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT issue_id::text FROM work_import_refs WHERE tenant_id=$1 AND (($2<>'' AND url=$2) OR lower(ref)=lower($3)) ORDER BY id DESC LIMIT 20`, tenantOf(ctx), importURL(from), from)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	for _, id := range ids {
		x, _, _, err := m.issue(ctx, v, id)
		if err != nil {
			continue
		}
		if r.URL.Query().Get("go") == "1" {
			http.Redirect(w, r, "/#work/"+x.key, http.StatusFound)
			return
		}
		platform.JSON(w, 200, ImportResolved{Key: x.key})
		return
	}
	fail(w, errNotFound, "Issue")
}

// resolvesPerMinute bounds old-address lookups a person makes.
const resolvesPerMinute = 120

// IssuePanelInput names the plugin connection an issue panel reads.
type IssuePanelInput struct {
	Connection string `json:"connection,omitempty"`
}

// IssuePanels names the plugins whose panels an issue shows.
type IssuePanels struct {
	Plugins []string `json:"plugins"`
}

// PluginPanelsSetting is a project's plugin panel switch: default (on
// when everyone signed in may browse the project, off for restricted
// projects), on or off; Effective is what applies.
type PluginPanelsSetting struct {
	Mode      string `json:"mode"`
	Effective bool   `json:"effective"`
}

// panelsOn says a project shows plugin panels.
func (m *Module) panelsOn(ctx context.Context, p projectRow) (string, bool) {
	mode := "default"
	_ = m.DB.QueryRow(ctx, `SELECT plugin_panels FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID).Scan(&mode)
	switch mode {
	case "on":
		return mode, true
	case "off":
		return mode, false
	}
	open := false
	for _, r := range p.rules {
		if r.Deny {
			return mode, false
		}
		if r.PrincipalKind == "everyone" && slices.Contains(r.Permissions, "browse") {
			open = true
		}
	}
	return mode, open
}

// allowedPanels are the plugins an administrator granted a Work issue
// panel, when the project shows them.
func (m *Module) allowedPanels(ctx context.Context, p projectRow) ([]string, error) {
	if _, on := m.panelsOn(ctx, p); !on {
		return []string{}, nil
	}
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	return s.PanelPlugins, nil
}

// issuePanelList names the plugin panels an issue the caller may browse
// shows.
func (m *Module) issuePanelList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	list, err := m.allowedPanels(ctx, p)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, 200, IssuePanels{Plugins: list})
}

// getPluginPanels and putPluginPanels read and set a project's switch
// (project administrators).
func (m *Module) getPluginPanels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators see this")
		return
	}
	mode, on := m.panelsOn(ctx, p)
	platform.JSON(w, 200, PluginPanelsSetting{Mode: mode, Effective: on})
}

func (m *Module) putPluginPanels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change this")
		return
	}
	var in PluginPanelsSetting
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains([]string{"default", "on", "off"}, in.Mode) {
		platform.Error(w, 400, "mode must be default, on or off")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET plugin_panels=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID, in.Mode); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project.plugin_panels", p.Key, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Project")
		return
	}
	m.getPluginPanels(w, r)
}

// issuePanel draws a plugin's panel for an issue the caller may browse,
// when an administrator granted the plugin a panel and the project shows
// them. The handler gets the issue's key, project, type, status, labels
// and summary: never its description, comments or fields.
func (m *Module) issuePanel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if m.IssuePanel == nil {
		platform.Error(w, 404, "Plugins are not available")
		return
	}
	var in IssuePanelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	plugin := r.PathValue("plugin")
	if len(in.Connection) > 100 || len(plugin) > 100 {
		platform.Error(w, 400, "connection is not valid")
		return
	}
	x, p, _, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	allowed, err := m.allowedPanels(ctx, p)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !slices.Contains(allowed, plugin) {
		platform.Error(w, 403, "This plugin's panel is not allowed on this project's issues; an administrator grants it in Work Settings")
		return
	}
	if err := m.allow(ctx, v.UserID, "issue-panel:"+plugin, issuePanelsPerMinute); err != nil {
		fail(w, err, "Issue")
		return
	}
	var typeName, statusName, summary string
	var labels []string
	if err := m.DB.QueryRow(ctx, `SELECT t.name,s.name,i.summary,i.labels FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id
 JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`, tenantOf(ctx), x.id).Scan(&typeName, &statusName, &summary, &labels); err != nil {
		fail(w, err, "Issue")
		return
	}
	m.IssuePanel(w, r, plugin, in.Connection, map[string]any{
		"issueKey": x.key, "projectKey": p.Key, "type": typeName, "status": statusName, "labels": labels, "summary": summary,
	})
}

// issuePanelsPerMinute bounds runs of one plugin's panel a person starts.
const issuePanelsPerMinute = 60
