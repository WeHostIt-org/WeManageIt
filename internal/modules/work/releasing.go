package work

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// This file releases versions: what is still open in one, moving it on,
// merging versions, and releases that span projects.

// schemaV30 keeps how a linked merge request or pipeline stands, and adds
// releases of several projects' versions.
const schemaV30 = `
ALTER TABLE work_refs ADD COLUMN IF NOT EXISTS state text NOT NULL DEFAULT '' CHECK(state IN ('','open','merged','closed','running','succeeded','failed'));
CREATE TABLE IF NOT EXISTS work_releases(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 release_date date,
 released_at timestamptz,
 archived boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS work_release_versions(
 release_id uuid NOT NULL REFERENCES work_releases(id) ON DELETE RESTRICT,
 version_id uuid NOT NULL REFERENCES work_versions(id) ON DELETE RESTRICT,
 PRIMARY KEY(release_id,version_id));
CREATE INDEX IF NOT EXISTS work_release_versions_version ON work_release_versions(version_id);
INSERT INTO module_migrations VALUES('work',30) ON CONFLICT DO NOTHING;`

var refStates = []string{"", "open", "merged", "closed", "running", "succeeded", "failed"}

// ReleaseCheck is what to look at before a version is released.
type ReleaseCheck struct {
	// Open counts the issues not done; Issues are the first 50 the person
	// may see.
	Open   int            `json:"open"`
	Issues []ReleaseIssue `json:"issues"`
	// MergeRequests are linked ones still open; Pipelines are the latest of
	// an issue that failed.
	MergeRequests []ReleaseRef `json:"mergeRequests"`
	Pipelines     []ReleaseRef `json:"pipelines"`
}

// ReleaseIssue is an issue of the version that is not done.
type ReleaseIssue struct {
	Key        string `json:"key"`
	Summary    string `json:"summary"`
	StatusName string `json:"statusName"`
}

// ReleaseRef is a merge request or pipeline that stands in the way.
type ReleaseRef struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ReleaseInput releases a version. moveTo is where its open issues go:
// another unreleased version of the project, none (out of the version) or
// empty (they stay).
type ReleaseInput struct {
	Date   string `json:"date"`
	MoveTo string `json:"moveTo"`
}

// MergeVersionInput merges a version into another one.
type MergeVersionInput struct {
	Into string `json:"into"`
}

// VersionMoved says how many issues the person sees changed.
type VersionMoved struct {
	Issues int `json:"issues"`
}

func (m *Module) releaseCheck(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := m.owning(r, "work_versions", id, "versions")
	if err != nil {
		fail(w, err, "Version")
		return
	}
	v, t := m.viewer(r), tenantOf(ctx)
	out := ReleaseCheck{Issues: []ReleaseIssue{}, MergeRequests: []ReleaseRef{}, Pipelines: []ReleaseRef{}}
	from := ` FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND $3::uuid=ANY(i.fix_version_ids) AND i.deleted_at IS NULL`
	if err = m.DB.QueryRow(ctx, `SELECT count(*)`+from+` AND s.category<>'done' AND `+v.sees("i"), t, p.ID, id).Scan(&out.Open); err != nil {
		fail(w, err, "Version")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT i.key,i.summary,s.name`+from+` AND s.category<>'done' AND `+v.sees("i")+` ORDER BY i.number LIMIT 50`, t, p.ID, id)
	if err == nil {
		out.Issues, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReleaseIssue])
	}
	if err != nil {
		fail(w, err, "Version")
		return
	}
	for _, q := range []struct {
		into *[]ReleaseRef
		sql  string
	}{
		{&out.MergeRequests, ` AND r.kind='merge_request' AND r.state='open'`},
		{&out.Pipelines, ` AND r.kind='pipeline' AND r.state='failed' AND NOT EXISTS(SELECT 1 FROM work_refs n WHERE n.tenant_id=r.tenant_id AND n.issue_id=r.issue_id AND n.kind='pipeline' AND (n.created_at,n.ref)>(r.created_at,r.ref))`},
	} {
		rows, err := m.DB.Query(ctx, `SELECT i.key,r.title,r.url FROM work_refs r JOIN work_issues i ON i.id=r.issue_id AND i.tenant_id=r.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND $3::uuid=ANY(i.fix_version_ids) AND i.deleted_at IS NULL AND `+v.sees("i")+q.sql+` ORDER BY i.number,r.ref LIMIT 50`, t, p.ID, id)
		if err == nil {
			*q.into, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReleaseRef])
		}
		if err != nil {
			fail(w, err, "Version")
			return
		}
	}
	if out.Issues == nil {
		out.Issues = []ReleaseIssue{}
	}
	if out.MergeRequests == nil {
		out.MergeRequests = []ReleaseRef{}
	}
	if out.Pipelines == nil {
		out.Pipelines = []ReleaseRef{}
	}
	platform.JSON(w, 200, out)
}

// swapVersionTx takes a version off issues of the project, and puts
// another one on unless into is empty, with a line in each history. cond
// narrows the issues i (with their status s). Issues the person may not see
// change too, since the version goes; the second number says how many, for
// the audit log only.
func swapVersionTx(ctx context.Context, tx pgx.Tx, v Viewer, projectID, column, id, into, cond string) (int, int, error) {
	field := map[string]string{"fix_version_ids": "fixVersions", "affected_version_ids": "affectedVersions"}[column]
	rows, err := tx.Query(ctx, `SELECT i.id::text,i.`+column+`::text[],`+v.sees("i")+` FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND $3::uuid=ANY(i.`+column+`) AND i.deleted_at IS NULL`+cond+` ORDER BY i.number FOR UPDATE OF i`, tenantOf(ctx), projectID, id)
	if err != nil {
		return 0, 0, err
	}
	type row struct {
		id   string
		list []string
		seen bool
	}
	var list []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.list, &x.seen); err != nil {
			rows.Close()
			return 0, 0, err
		}
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	hidden := 0
	for _, x := range list {
		if !x.seen {
			hidden++
		}
		next := []string{}
		for _, one := range x.list {
			if one == id {
				one = into
			}
			if one != "" && !slices.Contains(next, one) {
				next = append(next, one)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET `+column+`=$3::uuid[],revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, next); err != nil {
			return 0, 0, err
		}
		if err := historyTx(ctx, tx, x.id, v, field, strings.Join(x.list, ", "), strings.Join(next, ", ")); err != nil {
			return 0, 0, err
		}
	}
	return len(list) - hidden, hidden, nil
}

// openVersion checks a version of the project that issues may move to.
func (m *Module) openVersion(ctx context.Context, p projectRow, id, not string) error {
	var ok bool
	if !uuidPattern.MatchString(id) || id == not ||
		m.DB.QueryRow(ctx, `SELECT true FROM work_versions WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3 AND NOT released AND NOT archived`, tenantOf(ctx), id, p.ID).Scan(&ok) != nil {
		return refuse(400, "Choose another version of this project that is not released")
	}
	return nil
}

func (m *Module) releaseVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := m.owning(r, "work_versions", id, "versions")
	if err != nil {
		fail(w, err, "Version")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	var in ReleaseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Date == "" {
		in.Date = m.now().UTC().Format("2006-01-02")
	} else if _, ok := parseDay(in.Date); !ok {
		platform.Error(w, 400, "Dates are written 2006-01-02, between 1970 and 2200")
		return
	}
	into := in.MoveTo
	if into == "none" {
		into = ""
	} else if into != "" {
		if err := m.openVersion(ctx, p, into, id); err != nil {
			fail(w, err, "Version")
			return
		}
	}
	v, moved, hidden := m.viewer(r), 0, 0
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_versions SET released=true,release_date=$3::date,start_date=CASE WHEN start_date>$3::date THEN NULL ELSE start_date END WHERE tenant_id=$1 AND id::text=$2 AND NOT released`, tenantOf(ctx), id, in.Date)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "The version is released already")
		}
		if in.MoveTo != "" {
			if moved, hidden, err = swapVersionTx(ctx, tx, v, p.ID, "fix_version_ids", id, into, " AND s.category<>'done'"); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.version.release", id, "success", nil, map[string]any{"date": in.Date, "moveTo": in.MoveTo, "issues": moved, "hiddenIssues": hidden})
	})
	if err != nil {
		fail(w, err, "Version")
		return
	}
	m.emitVersion(ctx, id, "released", v.Name)
	platform.JSON(w, 200, VersionMoved{Issues: moved})
}

// mergeVersion puts every issue of a version in another one, and archives
// the version it emptied.
func (m *Module) mergeVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := m.owning(r, "work_versions", id, "versions")
	if err != nil {
		fail(w, err, "Version")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	var in MergeVersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.openVersion(ctx, p, in.Into, id); err != nil {
		fail(w, err, "Version")
		return
	}
	v, moved, hidden := m.viewer(r), 0, 0
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_versions SET archived=true WHERE tenant_id=$1 AND id::text=$2 AND NOT released AND NOT archived`, tenantOf(ctx), id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Only a version that is neither released nor archived merges into another")
		}
		for _, col := range []string{"fix_version_ids", "affected_version_ids"} {
			n, h, err := swapVersionTx(ctx, tx, v, p.ID, col, id, in.Into, "")
			if err != nil {
				return err
			}
			moved, hidden = moved+n, hidden+h
		}
		// Shared releases follow to the version that stays.
		if _, err := tx.Exec(ctx, `INSERT INTO work_release_versions(tenant_id,release_id,version_id) SELECT $1,release_id,$3::uuid FROM work_release_versions WHERE tenant_id=$1 AND version_id::text=$2 ON CONFLICT DO NOTHING`, tenantOf(ctx), id, in.Into); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_release_versions WHERE tenant_id=$1 AND version_id::text=$2`, tenantOf(ctx), id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.version.merge", id, "success", nil, map[string]any{"into": in.Into, "issues": moved, "hiddenIssues": hidden})
	})
	if err != nil {
		fail(w, err, "Version")
		return
	}
	platform.JSON(w, 200, VersionMoved{Issues: moved})
}

// SharedRelease is one release of several projects' versions. A person
// sees the versions of the projects they may browse.
type SharedRelease struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	ReleaseDate *string          `json:"releaseDate"`
	ReleasedAt  *time.Time       `json:"releasedAt"`
	Archived    bool             `json:"archived"`
	Version     int              `json:"version"`
	Versions    []ReleaseVersion `json:"versions"`
	// CanEdit: the caller administers every project in it.
	CanEdit bool `json:"canEdit"`
}

// ReleaseVersion is a project's version in a shared release. Open and Done
// count the issues the person may see.
type ReleaseVersion struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ProjectKey  string  `json:"projectKey"`
	ProjectName string  `json:"projectName"`
	ReleaseDate *string `json:"releaseDate"`
	Released    bool    `json:"released"`
	Open        int     `json:"open"`
	Done        int     `json:"done"`
}

// SharedReleaseInput creates or changes a shared release. release marks it
// and its versions released today; open issues stay in their versions.
type SharedReleaseInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ReleaseDate string   `json:"releaseDate"`
	VersionIDs  []string `json:"versionIds"`
	Archived    bool     `json:"archived"`
	Release     bool     `json:"release"`
	Version     int      `json:"version"`
}

// maxReleaseVersions is the most versions a shared release holds.
const maxReleaseVersions = 50

// sharedReleases reads the releases the person may see: those with a
// version of a project they may browse. id narrows to one.
func (m *Module) sharedReleases(ctx context.Context, v Viewer, id string) ([]SharedRelease, error) {
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return nil, err
	}
	seen, admin := []string{}, []string{}
	for pid, c := range cans {
		if c["browse"] {
			seen = append(seen, pid)
		}
		if c["versions"] {
			admin = append(admin, pid)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.name,r.description,to_char(r.release_date,'YYYY-MM-DD'),r.released_at,r.archived,r.version,
 NOT EXISTS(SELECT 1 FROM work_release_versions x JOIN work_versions y ON y.id=x.version_id AND y.tenant_id=x.tenant_id WHERE x.tenant_id=r.tenant_id AND x.release_id=r.id AND NOT y.project_id=ANY($3::uuid[]))
 FROM work_releases r WHERE r.tenant_id=$1 AND ($4='' OR r.id::text=$4)
 AND EXISTS(SELECT 1 FROM work_release_versions x JOIN work_versions y ON y.id=x.version_id AND y.tenant_id=x.tenant_id WHERE x.tenant_id=r.tenant_id AND x.release_id=r.id AND y.project_id=ANY($2::uuid[]))
 ORDER BY r.archived,r.released_at IS NOT NULL,r.release_date NULLS LAST,lower(r.name) LIMIT 200`, tenantOf(ctx), seen, admin, id)
	if err != nil {
		return nil, err
	}
	out := []SharedRelease{}
	for rows.Next() {
		x := SharedRelease{Versions: []ReleaseVersion{}}
		if err := rows.Scan(&x.ID, &x.Name, &x.Description, &x.ReleaseDate, &x.ReleasedAt, &x.Archived, &x.Version, &x.CanEdit); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, len(out))
	for i, x := range out {
		ids[i] = x.ID
	}
	rows, err = m.DB.Query(ctx, `SELECT x.release_id::text,y.id::text,y.name,p.key,p.name,to_char(y.release_date,'YYYY-MM-DD'),y.released,
 count(i.id) FILTER (WHERE s.category<>'done'),count(i.id) FILTER (WHERE s.category='done')
 FROM work_release_versions x JOIN work_versions y ON y.id=x.version_id AND y.tenant_id=x.tenant_id JOIN work_projects p ON p.id=y.project_id AND p.tenant_id=y.tenant_id
 LEFT JOIN work_issues i ON i.tenant_id=y.tenant_id AND i.project_id=y.project_id AND y.id=ANY(i.fix_version_ids) AND i.deleted_at IS NULL AND `+v.sees("i")+`
 LEFT JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE x.tenant_id=$1 AND x.release_id=ANY($2::uuid[]) AND y.project_id=ANY($3::uuid[]) GROUP BY x.release_id,y.id,y.name,p.key,p.name,y.release_date,y.released ORDER BY p.key,lower(y.name)`, tenantOf(ctx), ids, seen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rel string
		var x ReleaseVersion
		if err := rows.Scan(&rel, &x.ID, &x.Name, &x.ProjectKey, &x.ProjectName, &x.ReleaseDate, &x.Released, &x.Open, &x.Done); err != nil {
			return nil, err
		}
		i := slices.Index(ids, rel)
		out[i].Versions = append(out[i].Versions, x)
	}
	return out, rows.Err()
}

func (m *Module) listSharedReleases(w http.ResponseWriter, r *http.Request) {
	list, err := m.sharedReleases(r.Context(), m.viewer(r), "")
	if err != nil {
		fail(w, err, "Releases")
		return
	}
	platform.JSON(w, 200, list)
}

// putSharedRelease creates a shared release (POST) or changes one (PUT).
// The person administers every project it names, before and after.
func (m *Module) putSharedRelease(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, id := m.viewer(r), r.PathValue("id")
	if id != "" {
		list, err := m.sharedReleases(ctx, v, id)
		if err != nil || len(list) == 0 || !uuidPattern.MatchString(id) {
			fail(w, errNotFound, "Release")
			return
		}
		if !list[0].CanEdit {
			platform.Error(w, 403, "Only people who administer every project of the release change it")
			return
		}
	}
	var in SharedReleaseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err == nil && in.Name == "" {
		err = refuse(400, "Name is required")
	}
	if err == nil {
		in.Description, err = clean(in.Description, 500, "Description")
	}
	if err == nil && in.ReleaseDate != "" {
		if _, ok := parseDay(in.ReleaseDate); !ok {
			err = refuse(400, "Dates are written 2006-01-02, between 1970 and 2200")
		}
	}
	in.VersionIDs = unique(in.VersionIDs)
	if err == nil && (len(in.VersionIDs) == 0 || len(in.VersionIDs) > maxReleaseVersions) {
		err = refuse(400, "A release has 1 to 50 versions")
	}
	if err != nil {
		fail(w, err, "Release")
		return
	}
	for _, x := range in.VersionIDs {
		if _, err := m.owning(r, "work_versions", x, "versions"); err != nil {
			fail(w, err, "Version")
			return
		}
	}
	status, t := 200, tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			status, id = 201, platform.ID()
			if _, err := tx.Exec(ctx, `INSERT INTO work_releases(tenant_id,id,name,description,release_date,archived,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::date,$6,$7)`,
				t, id, in.Name, in.Description, in.ReleaseDate, in.Archived, v.UserID); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_releases SET name=$4,description=$5,release_date=NULLIF($6,'')::date,archived=$7,version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$3`,
				t, id, in.Version, in.Name, in.Description, in.ReleaseDate, in.Archived)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(409, "Someone changed this release; reload it and try again")
			}
			if _, err := tx.Exec(ctx, `DELETE FROM work_release_versions WHERE tenant_id=$1 AND release_id::text=$2`, t, id); err != nil {
				return err
			}
		}
		for _, x := range in.VersionIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO work_release_versions(tenant_id,release_id,version_id) VALUES($1,$2,$3)`, t, id, x); err != nil {
				return err
			}
		}
		if in.Release {
			today := m.now().UTC().Format("2006-01-02")
			if _, err := tx.Exec(ctx, `UPDATE work_releases SET released_at=now(),release_date=$3::date WHERE tenant_id=$1 AND id::text=$2 AND released_at IS NULL`, t, id, today); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE work_versions SET released=true,release_date=$3::date,start_date=CASE WHEN start_date>$3::date THEN NULL ELSE start_date END WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND NOT released`, t, in.VersionIDs, today); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, map[int]string{200: "work.release.update", 201: "work.release.create"}[status], id, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Release")
		return
	}
	list, err := m.sharedReleases(ctx, v, id)
	if err != nil || len(list) == 0 {
		fail(w, errNotFound, "Release")
		return
	}
	platform.JSON(w, status, list[0])
}
