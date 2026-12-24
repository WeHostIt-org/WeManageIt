package work

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// A person's own stars and visits on boards, filters and dashboards.
// Projects keep theirs in work_project_marks (layout.go).

// schemaV22 adds the marks. item_id is a board, a filter or a dashboard, so
// it names no table; a mark whose item is gone is simply not shown.
const schemaV22 = `
CREATE TABLE IF NOT EXISTS work_marks(
 user_id text NOT NULL,
 kind text NOT NULL CHECK(kind IN('board','filter','dashboard')),
 item_id uuid NOT NULL,
 starred boolean NOT NULL DEFAULT false,
 viewed_at timestamptz,
 PRIMARY KEY(user_id,kind,item_id));
INSERT INTO module_migrations VALUES('work',22) ON CONFLICT DO NOTHING;`

const (
	// maxMarks is how many marked items are answered, starred ones first.
	maxMarks = 100
	// maxStars is how many of a kind one person may star.
	maxStars = 50
)

// Mark is a board, filter or dashboard the caller starred or opened.
type Mark struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// ProjectKey is a board's project.
	ProjectKey string     `json:"projectKey"`
	Starred    bool       `json:"starred"`
	ViewedAt   *time.Time `json:"viewedAt"`
}

// markedItem finds what a mark names, when the caller may open it.
func (m *Module) markedItem(ctx context.Context, v Viewer, kind, id string) (Mark, error) {
	switch kind {
	case "board":
		b, _, _, err := m.board(ctx, v, id)
		return Mark{Kind: kind, ID: b.ID, Name: b.Name, ProjectKey: b.ProjectKey}, err
	case "filter":
		f, err := m.filter(ctx, v, id)
		return Mark{Kind: kind, ID: f.ID, Name: f.Name}, err
	case "dashboard":
		d, err := m.dashboard(ctx, v, id)
		return Mark{Kind: kind, ID: d.ID, Name: d.Name}, err
	}
	return Mark{}, errNotFound
}

// listMarks answers the caller's marks. Items they may no longer open are
// left out.
func (m *Module) listMarks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	rows, err := m.DB.Query(ctx, `SELECT kind,item_id::text,'','',starred,viewed_at FROM work_marks WHERE tenant_id=$1 AND user_id=$2 AND (starred OR viewed_at IS NOT NULL)
 ORDER BY starred DESC,viewed_at DESC NULLS LAST LIMIT $3`, tenantOf(ctx), v.UserID, maxMarks)
	if err != nil {
		fail(w, err, "Marks")
		return
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Mark])
	if err != nil {
		fail(w, err, "Marks")
		return
	}
	out := []Mark{}
	for _, k := range all {
		item, err := m.markedItem(ctx, v, k.Kind, k.ID)
		if err != nil {
			continue
		}
		item.Starred, item.ViewedAt = k.Starred, k.ViewedAt
		out = append(out, item)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) starItem(w http.ResponseWriter, r *http.Request)   { m.markItem(w, r, "star") }
func (m *Module) unstarItem(w http.ResponseWriter, r *http.Request) { m.markItem(w, r, "unstar") }
func (m *Module) visitItem(w http.ResponseWriter, r *http.Request)  { m.markItem(w, r, "visit") }

// markItem changes the caller's own mark. Nobody else sees it and nothing
// about the item changes.
func (m *Module) markItem(w http.ResponseWriter, r *http.Request, mark string) {
	ctx := r.Context()
	v := m.viewer(r)
	item, err := m.markedItem(ctx, v, r.PathValue("kind"), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Item")
		return
	}
	set := map[string]string{"star": "starred=true", "unstar": "starred=false", "visit": "viewed_at=now()"}[mark]
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if mark == "star" {
			if err := lockPerson(ctx, tx, v.UserID); err != nil {
				return err
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_marks WHERE tenant_id=$1 AND user_id=$2 AND kind=$3 AND starred AND item_id::text<>$4`, tenantOf(ctx), v.UserID, item.Kind, item.ID).Scan(&n); err != nil {
				return err
			}
			if n >= maxStars {
				return refuse(409, "You starred "+itoa(maxStars)+" of these, the most allowed; unstar one first")
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO work_marks(tenant_id,user_id,kind,item_id,starred,viewed_at) VALUES($1,$2,$3,$4,$5,CASE WHEN $6 THEN now() END)
 ON CONFLICT(tenant_id,user_id,kind,item_id) DO UPDATE SET `+set, tenantOf(ctx), v.UserID, item.Kind, item.ID, mark == "star", mark == "visit")
		return err
	})
	if err != nil {
		fail(w, err, "Item")
		return
	}
	w.WriteHeader(204)
}
