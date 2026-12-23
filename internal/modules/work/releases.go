package work

// Releases (WK5): a version's release notes are made from its resolved
// issues the reader may browse, grouped by issue type; versions with a
// release date are planned releases on the Change Calendar.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ReleaseNotes is a version's notes as Markdown.
type ReleaseNotes struct {
	Version  string `json:"version"`
	Project  string `json:"project"`
	Issues   int    `json:"issues"`
	Markdown string `json:"markdown"`
}

// maxNoteIssues is how many issues one set of notes lists.
const maxNoteIssues = 1000

func (m *Module) releaseNotes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	var projectID, name string
	var date *time.Time
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT project_id::text,name,release_date FROM work_versions WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).
		Scan(&projectID, &name, &date) != nil {
		fail(w, errNotFound, "Version")
		return
	}
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, projectID)
	if err != nil {
		fail(w, errNotFound, "Version")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT t.name,i.key,i.summary FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND $3::uuid=ANY(i.fix_version_ids) AND i.deleted_at IS NULL AND s.category='done' AND `+v.sees("i")+`
 ORDER BY t.level DESC,t.position,i.number LIMIT $4`, tenantOf(ctx), p.ID, id, maxNoteIssues)
	if err != nil {
		fail(w, err, "Release notes")
		return
	}
	defer rows.Close()
	var b strings.Builder
	title := p.Key + " " + name
	if date != nil {
		title += " (" + date.Format("2006-01-02") + ")"
	}
	fmt.Fprintf(&b, "# %s\n", mdText(title))
	group, n := "", 0
	for rows.Next() {
		var typ, key, summary string
		if rows.Scan(&typ, &key, &summary) != nil {
			continue
		}
		if typ != group {
			group = typ
			fmt.Fprintf(&b, "\n## %s\n\n", mdText(typ))
		}
		fmt.Fprintf(&b, "- %s %s\n", key, mdText(Cut(summary, 300)))
		n++
	}
	if n == 0 {
		b.WriteString("\nNo resolved issues have this fix version yet.\n")
	}
	platform.JSON(w, 200, ReleaseNotes{Version: name, Project: p.Key, Issues: n, Markdown: b.String()})
}

// mdText keeps text from reading as Markdown markup or HTML.
func mdText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_[]<>#|!~", r) {
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Release is an unreleased version with a release date: a planned change.
type Release struct {
	ID, Project, Name, ProjectID string
	At                           time.Time
}

// PlannedReleases lists unreleased versions due in [from, to), for the
// Change Calendar (where only administrators see changes of no Server or
// Stack).
func (m *Module) PlannedReleases(ctx context.Context, from, to time.Time) ([]Release, error) {
	rows, err := m.DB.Query(ctx, `SELECT v.id::text,p.key,v.name,p.id::text,v.release_date FROM work_versions v JOIN work_projects p ON p.id=v.project_id AND p.tenant_id=v.tenant_id
 WHERE v.tenant_id=$1 AND NOT v.released AND NOT v.archived AND p.archived_at IS NULL AND v.release_date>=$2::date AND v.release_date<$3::date ORDER BY v.release_date LIMIT 500`,
		int64(tenant.Of(ctx)), from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Release
	for rows.Next() {
		var x Release
		if err := rows.Scan(&x.ID, &x.Project, &x.Name, &x.ProjectID, &x.At); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
