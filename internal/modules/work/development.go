package work

// The Development page of a project: the branches, commits, merge requests,
// builds and deployments that name its issues, and Git events that reach a
// project through a Git connection of Delivery Metrics instead of a webhook
// of its own.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV44 keeps when a reference last changed, and which Git connection a
// webhook takes its events from.
const schemaV44 = `
ALTER TABLE work_refs ADD COLUMN IF NOT EXISTS updated_at timestamptz;
ALTER TABLE work_hooks ADD COLUMN IF NOT EXISTS source_id uuid;
CREATE INDEX IF NOT EXISTS work_hooks_source ON work_hooks(source_id) WHERE source_id IS NOT NULL;
INSERT INTO module_migrations VALUES('work',44) ON CONFLICT DO NOTHING;`

// developmentPage is how many entries one answer holds.
const developmentPage = 50

// GitSource is a Git connection of Delivery Metrics.
type GitSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is gitlab or github.
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
}

// Development is a page of what the project's Git events told.
type Development struct {
	// Connected says whether the project receives Git events at all.
	Connected bool `json:"connected"`
	// Counts are the entries of each kind, whatever is searched for.
	Counts       map[string]int           `json:"counts"`
	Environments []DevelopmentEnvironment `json:"environments"`
	Items        []DevelopmentItem        `json:"items"`
	More         bool                     `json:"more"`
}

// DevelopmentEnvironment is an environment's last deployment.
type DevelopmentEnvironment struct {
	Name      string    `json:"name"`
	Succeeded bool      `json:"succeeded"`
	At        time.Time `json:"at"`
}

// DevelopmentItem is a branch, commit, merge request, build or deployment,
// with the issues it names that the caller sees.
type DevelopmentItem struct {
	Kind        string             `json:"kind"`
	Ref         string             `json:"ref"`
	Title       string             `json:"title"`
	URL         string             `json:"url"`
	State       string             `json:"state"`
	Environment string             `json:"environment"`
	UpdatedAt   time.Time          `json:"updatedAt"`
	Issues      []DevelopmentIssue `json:"issues"`
}

// DevelopmentIssue is an issue an entry names.
type DevelopmentIssue struct {
	Key        string `json:"key"`
	Summary    string `json:"summary"`
	StatusName string `json:"statusName"`
	Category   string `json:"category"`
}

// development answers a project's Development page. What names only issues
// the caller may not see is left out.
func (m *Module) development(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	q := r.URL.Query()
	kind, state, text := q.Get("kind"), q.Get("state"), strings.TrimSpace(Cut(q.Get("q"), 200))
	if kind == "" {
		kind = "merge_request"
	}
	if !slices.Contains(devKinds, kind) {
		platform.Error(w, 400, "kind is "+strings.Join(devKinds, ", "))
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	offset = min(max(offset, 0), 100000)
	out := Development{Counts: map[string]int{}, Environments: []DevelopmentEnvironment{}, Items: []DevelopmentItem{}}
	for _, k := range devKinds {
		out.Counts[k] = 0
	}
	from := ` FROM work_refs f JOIN work_issues i ON i.id=f.issue_id AND i.tenant_id=f.tenant_id
 WHERE f.tenant_id=$1 AND i.project_id::text=$2 AND i.deleted_at IS NULL AND ` + v.sees("i")
	err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 AND enabled AND kind IN('gitlab','github'))`, tenantOf(ctx), p.ID).Scan(&out.Connected)
	if err == nil {
		err = m.countKinds(ctx, from, p.ID, out.Counts)
	}
	if err != nil {
		fail(w, err, "Development")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (environment) environment,succeeded,finished_at FROM work_deployments
 WHERE tenant_id=$1 AND project_id::text=$2 AND environment<>'' ORDER BY environment,finished_at DESC LIMIT 100`, tenantOf(ctx), p.ID)
	if err == nil {
		var list []DevelopmentEnvironment
		if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[DevelopmentEnvironment]); list != nil {
			out.Environments = list
		}
	}
	if err != nil {
		fail(w, err, "Development")
		return
	}
	// An entry is one thing at one address: two repositories may both have
	// a merge request 7. Its newest reference says how it stands.
	rows, err = m.DB.Query(ctx, `SELECT g.kind,g.ref,g.title,g.url,g.state,
 COALESCE((SELECT d.environment FROM work_deployments d WHERE g.kind='deployment' AND d.tenant_id=$1 AND d.project_id::text=$2 AND d.ref=g.ref),''),g.at,
 (SELECT COALESCE(jsonb_agg(jsonb_build_object('key',i.key,'summary',i.summary,'statusName',s.name,'category',s.category) ORDER BY i.number),'[]')
  FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id=ANY(g.issues))
FROM (SELECT f.kind,f.ref,f.url,(array_agg(f.title ORDER BY COALESCE(f.updated_at,f.created_at) DESC))[1] AS title,
 (array_agg(f.state ORDER BY COALESCE(f.updated_at,f.created_at) DESC))[1] AS state,
 max(COALESCE(f.updated_at,f.created_at)) AS at,array_agg(i.id) AS issues`+from+` AND f.kind=$3
 AND ($4='' OR i.key=upper($4) OR f.title ILIKE $5 OR f.ref ILIKE $5) GROUP BY f.kind,f.ref,f.url) g
WHERE $6='' OR g.state=$6 ORDER BY g.at DESC,g.ref,g.url LIMIT $7 OFFSET $8`,
		tenantOf(ctx), p.ID, kind, text, "%"+likeEscape(text)+"%", state, developmentPage+1, offset)
	if err != nil {
		fail(w, err, "Development")
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[DevelopmentItem])
	if err != nil {
		fail(w, err, "Development")
		return
	}
	if len(list) > developmentPage {
		list, out.More = list[:developmentPage], true
	}
	if list != nil {
		out.Items = list
	}
	platform.JSON(w, 200, out)
}

func (m *Module) countKinds(ctx context.Context, from, projectID string, counts map[string]int) error {
	rows, err := m.DB.Query(ctx, `SELECT f.kind,count(DISTINCT (f.ref,f.url))`+from+` AND f.kind=ANY($3) GROUP BY f.kind`, tenantOf(ctx), projectID, devKinds)
	if err != nil {
		return err
	}
	var kind string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&kind, &n}, func() error {
		counts[kind] = n
		return nil
	})
	return err
}

// gitSources are Delivery Metrics' Git connections by ID; none when that
// page is not part of this instance.
func (m *Module) gitSources(ctx context.Context) (map[string]GitSource, error) {
	out := map[string]GitSource{}
	if m.GitSources == nil {
		return out, nil
	}
	list, err := m.GitSources(ctx)
	for _, s := range list {
		if s.Kind == "gitlab" || s.Kind == "github" {
			out[s.ID] = s
		}
	}
	return out, err
}

// listGitSources answers the connections a project can take its Git events
// from. They are instance administrators' to give: a connection may carry
// the events of any repository.
func (m *Module) listGitSources(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.hookAdmin(w, r); !ok {
		return
	}
	out := []GitSource{}
	if m.viewer(r).Admin {
		sources, err := m.gitSources(r.Context())
		if err != nil {
			fail(w, err, "Git connections")
			return
		}
		for _, s := range sources {
			out = append(out, s)
		}
		slices.SortFunc(out, func(a, b GitSource) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	platform.JSON(w, 200, out)
}

// nameSources says which connection each webhook takes its events from.
func (m *Module) nameSources(ctx context.Context, list []Hook) {
	if !slices.ContainsFunc(list, func(h Hook) bool { return h.SourceID != "" }) {
		return
	}
	sources, _ := m.gitSources(ctx)
	for i := range list {
		list[i].SourceName = sources[list[i].SourceID].Name
	}
}

// GitDelivery takes a delivery that a Git connection of Delivery Metrics
// has checked, for every project that takes its events from it. event and
// delivery are the forge's own headers; a repeated delivery is taken once.
func (m *Module) GitDelivery(ctx context.Context, sourceID, event, delivery string, body []byte) {
	rows, err := m.DB.Query(ctx, `SELECT `+hookColumns+`,project_id::text FROM work_hooks WHERE tenant_id=$1 AND source_id::text=$2 AND enabled ORDER BY id LIMIT 100`, tenantOf(ctx), sourceID)
	if err != nil {
		slog.Warn("work: a Git connection's delivery was not taken", "source", sourceID, "error", err)
		return
	}
	type target struct {
		hook    Hook
		project string
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (target, error) {
		var t target
		err := row.Scan(append(t.hook.fields(), &t.project)...)
		return t, err
	})
	if err != nil {
		slog.Warn("work: a Git connection's delivery was not taken", "source", sourceID, "error", err)
		return
	}
	for _, t := range list {
		if delivery != "" && !m.firstDelivery(ctx, t.hook.ID, t.hook.Kind+":"+delivery) {
			continue
		}
		if m.allow(ctx, "hook:"+t.hook.ID, "hook", hookPerMinute) != nil {
			continue
		}
		_, answer := m.deliverHook(ctx, t.hook, t.project, event, body)
		_, _ = m.DB.Exec(ctx, `UPDATE work_hooks SET last_delivery_at=now(),last_status=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), t.hook.ID, Cut(answer, 200))
	}
}
