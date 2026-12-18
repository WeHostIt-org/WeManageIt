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
	"context"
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

var importSources = []string{"gitlab", "jira_csv", "jira_json", "jira_xml", "trello", "linear_csv", "github_json"}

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
}

// ImportCount is one source value with how often it occurs and what it
// maps to.
type ImportCount struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	Email    string `json:"email,omitempty"`
	Count    int    `json:"count"`
	MappedTo string `json:"mappedTo"`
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

// newImportJob checks the project and the rate, and inserts a job.
func (m *Module) newImportJob(ctx context.Context, r *http.Request, v Viewer, projectRef, source, name, baseURL, secret string, data *ImportData) (string, error) {
	if err := importAdmin(v); err != nil {
		return "", err
	}
	if !slices.Contains(importSources, source) {
		return "", refuse(400, "Choose a source: "+strings.Join(importSources, ", "))
	}
	p, _, err := m.project(ctx, v, projectRef)
	if err != nil {
		return "", err
	}
	if p.ArchivedAt != nil {
		return "", refuse(409, "The project is archived; restore it first")
	}
	if err := m.allow(ctx, v.UserID, "import", importJobsPerMinute); err != nil {
		return "", err
	}
	state, total := "fetching", 0
	var raw []byte
	if data != nil {
		state, total = "ready", len(data.Issues)
		if raw, err = json.Marshal(data); err != nil {
			return "", err
		}
		if len(raw) > importMaxData {
			return "", refuse(413, "The export is too large to import at once; split it into smaller exports")
		}
	}
	id := platform.ID()
	sealed := ""
	if secret != "" {
		if m.Vault == nil {
			return "", refuse(503, "Core has no key to seal the token with")
		}
		sealed = m.Vault.SealFor(importSealPurpose, id, secret)
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_import_jobs(tenant_id,id,project_id,source,name,base_url,state,data,secret,total,created_by,created_by_name)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, tenantOf(ctx), id, p.ID, source, Cut(name, 300), Cut(baseURL, 500), state, nullJSON(raw), sealed, total, v.UserID, v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.import.create", p.Key, "success", nil, map[string]any{"job": id, "source": source, "name": Cut(name, 300), "issues": total})
	})
	return id, err
}

// uploadImport reads an export file (the request body) into a new job.
func (m *Module) uploadImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if err := importAdmin(v); err != nil {
		fail(w, err, "Import")
		return
	}
	q := r.URL.Query()
	source := q.Get("source")
	if source == "gitlab" || !slices.Contains(importSources, source) {
		platform.Error(w, 400, "Choose a file source: jira_csv, jira_json, jira_xml, trello, linear_csv or github_json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, importMaxBytes))
	if err != nil {
		platform.Error(w, 413, "The file is larger than 64 MB; split the export")
		return
	}
	data, err := readExport(source, body)
	if err != nil {
		platform.Error(w, 400, importMessage(err))
		return
	}
	id, err := m.newImportJob(ctx, r, v, q.Get("project"), source, cleanName(q.Get("name")), "", "", data)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	j, err := m.importJob(ctx, m.DB, id)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 201, j)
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
	src, err := newGitLabSource(in.BaseURL, in.Path, in.Token)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	id, err := m.newImportJob(ctx, r, v, in.ProjectID, "gitlab", src.path, src.base, in.Token, nil)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	bg := context.WithoutCancel(ctx)
	go m.fetchGitLab(bg, id, src)
	j, err := m.importJob(ctx, m.DB, id)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, j)
}

func (m *Module) fetchGitLab(ctx context.Context, id string, src *gitlabSource) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	t := tenantOf(ctx)
	beat := func(n int) {
		_, _ = m.DB.Exec(ctx, `UPDATE work_import_jobs SET total=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='fetching'`, t, id, n)
	}
	data, err := src.read(ctx, beat)
	if err == nil {
		var raw []byte
		if raw, err = json.Marshal(data); err == nil && len(raw) > importMaxData {
			err = refuse(413, "The project has too much to import at once")
		}
		if err == nil {
			_, err = m.DB.Exec(ctx, `UPDATE work_import_jobs SET state='ready',data=$3,total=$4,message='',updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='fetching'`, t, id, raw, len(data.Issues))
		}
	}
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE work_import_jobs SET state='failed',secret='',message=$3,updated_at=now(),finished_at=now() WHERE tenant_id=$1 AND id::text=$2`, t, id, Cut(importMessage(err), 1000))
	}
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
		return j, nil, p, refuse(409, "The import has no data yet; wait until the source is read")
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
	// One run at a time: the claim moves a ready (or stopped) job only.
	tag, err := m.DB.Exec(ctx, `UPDATE work_import_jobs SET state='running',message='',updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND checked IS NOT NULL
 AND (state IN ('ready','failed') OR (state IN ('running','fetching') AND updated_at<now()-make_interval(secs=>$3)))`, tenantOf(ctx), j.ID, importStale.Seconds())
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
	go m.executeImport(context.WithoutCancel(ctx), ar, v, p, j, data, plan)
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
	if j.State == "running" {
		platform.Error(w, 409, "The import is running; wait until it finishes")
		return
	}
	state := j.State
	if state == "ready" || state == "fetching" || state == "failed" {
		state = "cancelled"
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_import_jobs SET state=$3,data=NULL,secret='',updated_at=now(),finished_at=COALESCE(finished_at,now()) WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), j.ID, state); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.import.close", j.ProjectKey, "success", nil, map[string]any{"job": j.ID, "state": state})
	})
	if err != nil {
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
	board    string
}

func (m *Module) planImport(ctx context.Context, p projectRow, j ImportJob, d *ImportData, in ImportMapping) (*importPlan, error) {
	t := tenantOf(ctx)
	pl := &importPlan{types: map[string]string{}, typeName: map[string]string{}, statuses: map[string]map[string]string{}, initial: map[string]string{},
		done: map[string]string{}, statName: map[string]string{}, users: map[string]string{}, userName: map[string]string{}, fields: map[string]Field{}, toText: map[string]bool{}}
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
	if in.Attachments && j.Source != "gitlab" {
		in.Attachments = false
	}
	// Issue types of the project.
	rows, err := m.DB.Query(ctx, `SELECT t.id::text,t.name FROM work_issue_types t WHERE t.tenant_id=$1 AND NOT t.archived
 AND (cardinality($2::uuid[])=0 OR t.id=ANY($2::uuid[])) ORDER BY t.position,lower(t.name)`, t, p.IssueTypeIDs)
	if err != nil {
		return nil, err
	}
	var typeIDs []string
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		typeIDs = append(typeIDs, id)
		pl.typeName[id] = name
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
	// Each type's workflow.
	for _, id := range typeIDs {
		wf, err := workflowOf(ctx, m.DB, p.ID, id)
		if err != nil {
			return nil, err
		}
		def, err := definition(ctx, m.DB, wf)
		if err != nil {
			return nil, err
		}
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
	suggest := func(u ImportUser) string {
		for _, x := range plist {
			if (u.Email != "" && strings.EqualFold(x.email, u.Email)) || (u.Ref != "" && strings.EqualFold(x.username, u.Ref)) {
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
		to, set := in.Users[ref]
		if !set {
			to = suggest(ImportUser{Ref: ref, Email: c.Email})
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
			if to != "" && slices.Contains(mapKeys(pl.statuses[id]), src) {
				continue
			}
			wf, _ := workflowOf(ctx, m.DB, p.ID, id)
			def, _ := definition(ctx, m.DB, wf)
			if to != "" && slices.Contains(def.Statuses, to) {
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
	for i, x := range d.Issues {
		if i >= 10 {
			break
		}
		n := next + int64(i)
		if in.KeepNumbers {
			n = x.Number
		}
		ty := pl.types[x.Type]
		rep.Sample = append(rep.Sample, ImportSample{Ref: x.Ref, Summary: Cut(x.Summary, 120), Key: p.Key + "-" + strconv.FormatInt(n, 10), Type: pl.typeName[ty], Status: pl.statName[pl.statusFor(ty, x)]})
	}
	if j.Source != "gitlab" && rep.Attachments > 0 {
		problem("Attachments of this source are linked from the description, not copied.")
	} else if !in.Attachments && rep.Attachments > 0 {
		problem("Attachments are linked from the description, not copied: choose Copy Attachments to copy them.")
	}
	pl.mapping = in
	return pl, nil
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
// an earlier run of the job already made.
func (m *Module) executeImport(ctx context.Context, r *http.Request, v Viewer, p projectRow, j ImportJob, d *ImportData, pl *importPlan) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	t := tenantOf(ctx)
	rep := pl.report
	rep.Created, rep.Skipped, rep.Copied = 0, 0, 0
	problem := func(s string) {
		if len(rep.Problems) < importProblemsMax {
			rep.Problems = append(rep.Problems, s)
		}
	}
	var src *gitlabSource
	if j.Source == "gitlab" && pl.mapping.Attachments {
		var sealed, base string
		if err := m.DB.QueryRow(ctx, `SELECT secret,base_url FROM work_import_jobs WHERE tenant_id=$1 AND id::text=$2`, t, j.ID).Scan(&sealed, &base); err == nil && sealed != "" && m.Vault != nil {
			if token, _, err := m.Vault.OpenFor(importSealPurpose, j.ID, sealed); err == nil {
				src, _ = newGitLabSource(base, j.Name, token)
			}
		}
		if src == nil {
			problem("Attachments were not copied: the GitLab token is no longer kept; they are linked instead.")
		}
	}
	done := map[string]string{}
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
	if s, err := m.settings(ctx); err == nil {
		allowed = func(name string) bool {
			ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
			return ext != "" && slices.Contains(s.AttachmentTypes, ext) && !slices.Contains(blockedTypes, ext)
		}
	}
	finish := func(state, msg string) {
		report, _ := json.Marshal(rep)
		bg := context.WithoutCancel(ctx)
		_ = pgx.BeginFunc(bg, m.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(bg, `UPDATE work_import_jobs SET state=$3,message=$4,report=$5,done=$6,secret=CASE WHEN $3='done' THEN '' ELSE secret END,
 updated_at=now(),finished_at=CASE WHEN $3='done' THEN now() ELSE finished_at END WHERE tenant_id=$1 AND id::text=$2`, t, j.ID, state, Cut(msg, 1000), report, len(done)); err != nil {
				return err
			}
			return platform.AuditTx(bg, tx, r, "work.import.finish", p.Key, map[bool]string{true: "success", false: "failure"}[state == "done"], nil,
				map[string]any{"job": j.ID, "created": rep.Created, "skipped": rep.Skipped, "copied": rep.Copied})
		})
	}
	for i, x := range d.Issues {
		if ctx.Err() != nil {
			finish("failed", "The import ran out of time; run it again to continue where it stopped.")
			return
		}
		if done[x.Ref] != "" {
			rep.Skipped++
			continue
		}
		var files []importFile
		if src != nil {
			for _, a := range x.Attachments {
				if copied >= importMaxFiles {
					problem("The attachment limit for one import was reached; later files are linked.")
					break
				}
				if !allowed(a.Name) {
					problem(fmt.Sprintf("%s: %s was linked, not copied (its file type is not allowed).", Cut(x.Ref, 80), Cut(a.Name, 80)))
					continue
				}
				f, err := src.download(ctx, a)
				if err != nil {
					problem(fmt.Sprintf("%s: %s was linked, not copied (%s).", Cut(x.Ref, 80), Cut(a.Name, 80), importMessage(err)))
					continue
				}
				copied += int64(len(f.data))
				files = append(files, f)
			}
		}
		var id string
		err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			var err error
			id, err = m.importIssueTx(ctx, tx, v, p, j, pl, x, files, versions, sprints)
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
		rep.Copied += len(files)
		if i%20 == 0 {
			_, _ = m.DB.Exec(ctx, `UPDATE work_import_jobs SET done=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, t, j.ID, len(done))
		}
	}
	// Parents, once every item exists.
	for _, x := range d.Issues {
		if x.Parent == "" || done[x.Ref] == "" {
			continue
		}
		parent := done[x.Parent]
		if parent == "" {
			problem(fmt.Sprintf("%s: its parent %s was not imported.", Cut(x.Ref, 80), Cut(x.Parent, 80)))
			continue
		}
		if _, err := m.DB.Exec(ctx, `UPDATE work_issues SET parent_id=$3::uuid WHERE tenant_id=$1 AND id::text=$2 AND parent_id IS NULL AND id<>$3::uuid`, t, done[x.Ref], parent); err != nil {
			problem(fmt.Sprintf("%s: its parent could not be set.", Cut(x.Ref, 80)))
		}
	}
	finish("done", "")
}

type importFile struct {
	name, ctype string
	data        []byte
}

// importIssueTx creates one issue with its comments, links, files and the
// record of its old key.
func (m *Module) importIssueTx(ctx context.Context, tx pgx.Tx, v Viewer, p projectRow, j ImportJob, pl *importPlan, x ImportIssue, files []importFile, versions, sprints map[string]string) (string, error) {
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
		kept := false
		for _, f := range files {
			if f.name == cleanName(a.Name) {
				kept = true
			}
		}
		if !kept && a.URL != "" {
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
		authorID, authorName := user(c.Author)
		if authorID == "" {
			authorName = nonEmpty(c.Author.Name, nonEmpty(c.Author.Ref, "Unknown")) + " (imported)"
		}
		// Imported comments are internal: the source's audience is not
		// known, so customers never see them.
		if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name,created_at) VALUES($1,$2,$3,$4,'internal',$5,$6,$7)`,
			t, platform.ID(), id, Cut(body, 65536), authorID, Cut(authorName, 200), importTime(c.Created, created)); err != nil {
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
	for _, f := range files {
		if err := m.importFileTx(ctx, tx, v, id, f, created); err != nil {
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
	return id, historyTx(ctx, tx, id, v, "imported", "", Cut(x.Ref, 300))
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

func (m *Module) importFileTx(ctx context.Context, tx pgx.Tx, v Viewer, issueID string, f importFile, at time.Time) error {
	t := tenantOf(ctx)
	id := platform.ID()
	for n, off := 0, 0; off < len(f.data); n, off = n+1, off+chunkSize {
		end := min(off+chunkSize, len(f.data))
		if _, err := tx.Exec(ctx, `INSERT INTO work_attachment_chunks(tenant_id,attachment_id,n,data) VALUES($1,$2,$3,$4)`, t, id, n, f.data[off:end]); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256,created_by,created_by_name,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		t, id, issueID, f.name, f.ctype, len(f.data), sha256Hex(f.data), v.UserID, v.Name, at)
	return err
}

// ImportResolved is where an old issue address or key went.
type ImportResolved struct {
	Key string `json:"key"`
}

// resolveImport finds the issue an old address or key became, for
// people who may browse it; anything else is not found. With go=1 it
// redirects the browser to the issue.
func (m *Module) resolveImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	from := strings.TrimSpace(r.URL.Query().Get("from"))
	if from == "" || len(from) > 2000 {
		platform.Error(w, 400, "from must name an old issue address or key")
		return
	}
	t := tenantOf(ctx)
	var issueID string
	err := m.DB.QueryRow(ctx, `SELECT issue_id::text FROM work_import_refs WHERE tenant_id=$1 AND (($2<>'' AND url=$2) OR lower(ref)=lower($3)) ORDER BY id DESC LIMIT 1`, t, importURL(from), from).Scan(&issueID)
	if err != nil {
		fail(w, errNotFound, "Issue")
		return
	}
	x, _, _, err := m.issue(ctx, v, issueID)
	if err != nil {
		fail(w, errNotFound, "Issue")
		return
	}
	if r.URL.Query().Get("go") == "1" {
		http.Redirect(w, r, "/#work/"+x.key, http.StatusFound)
		return
	}
	platform.JSON(w, 200, ImportResolved{Key: x.key})
}

// IssuePanelInput names the plugin connection an issue panel reads.
type IssuePanelInput struct {
	Connection string `json:"connection,omitempty"`
}

// issuePanel draws a plugin's panel for an issue the caller may browse.
// The handler gets the issue's key, project, type, status, labels and
// summary: never its description, comments or fields.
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
	if len(in.Connection) > 100 {
		platform.Error(w, 400, "connection is not valid")
		return
	}
	x, p, _, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := m.allow(ctx, v.UserID, "issue-panel", issuePanelsPerMinute); err != nil {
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
	m.IssuePanel(w, r, r.PathValue("plugin"), in.Connection, map[string]any{
		"issueKey": x.key, "projectKey": p.Key, "type": typeName, "status": statusName, "labels": labels, "summary": summary,
	})
}

// issuePanelsPerMinute bounds plugin panel runs a person starts.
const issuePanelsPerMinute = 60
