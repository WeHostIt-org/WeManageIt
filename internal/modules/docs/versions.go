package docs

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// PageVersion is one saved version of a page.
type PageVersion struct {
	Revision   int       `json:"revision"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Slug       string    `json:"slug"`
	Body       string    `json:"body,omitempty"`
	Note       string    `json:"note"`
	AuthorName string    `json:"authorName"`
	CreatedAt  time.Time `json:"createdAt"`
	Size       int       `json:"size"`
}

// RestoreInput restores an old version: baseRevision is the revision the
// person was looking at, so a restore never overwrites a newer save.
type RestoreInput struct {
	BaseRevision int `json:"baseRevision"`
}

// DraftInput is an autosaved draft.
type DraftInput struct {
	Title        string `json:"title"`
	Body         string `json:"body"`
	BaseRevision int    `json:"baseRevision"`
}

// Draft is the caller's autosaved draft of a page.
type Draft struct {
	Title        string    `json:"title"`
	Body         string    `json:"body"`
	BaseRevision int       `json:"baseRevision"`
	SavedAt      time.Time `json:"savedAt"`
}

func (m *Module) versions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT revision,kind,title,slug,'',note,author_name,created_at,octet_length(body) FROM docs_page_versions WHERE tenant_id=$1 AND page_id=$2 ORDER BY revision DESC LIMIT 500`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Versions")
		return
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PageVersion])
	if err != nil {
		fail(w, err, "Versions")
		return
	}
	if out == nil {
		out = []PageVersion{}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) version(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	rev, err := strconv.Atoi(r.PathValue("revision"))
	if err != nil || rev < 1 {
		platform.Error(w, 404, "Version not found")
		return
	}
	var v PageVersion
	err = m.DB.QueryRow(ctx, `SELECT revision,kind,title,slug,body,note,author_name,created_at,octet_length(body) FROM docs_page_versions WHERE tenant_id=$1 AND page_id=$2 AND revision=$3`, tenantOf(ctx), p.ID, rev).
		Scan(&v.Revision, &v.Kind, &v.Title, &v.Slug, &v.Body, &v.Note, &v.AuthorName, &v.CreatedAt, &v.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Version not found")
		return
	}
	if err != nil {
		fail(w, err, "Version")
		return
	}
	platform.JSON(w, 200, v)
}

// restoreVersion makes an old version's title and text the page's newest
// version; the versions in between are kept.
func (m *Module) restoreVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	rev, err := strconv.Atoi(r.PathValue("revision"))
	if err != nil || rev < 1 {
		platform.Error(w, 404, "Version not found")
		return
	}
	var in RestoreInput
	if !platform.Decode(w, r, &in) {
		return
	}
	t := tenantOf(ctx)
	u := platform.CurrentUser(r)
	var current Page
	conflict, missing := false, false
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		cur, err := scanPage(tx.QueryRow(ctx, `SELECT `+pageColumns+` FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, t, p.ID))
		if err != nil {
			return err
		}
		if cur.Revision != in.BaseRevision {
			current, conflict = cur, true
			return nil
		}
		var title, body string
		if err := tx.QueryRow(ctx, `SELECT title,body FROM docs_page_versions WHERE tenant_id=$1 AND page_id=$2 AND revision=$3`, t, p.ID, rev).Scan(&title, &body); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				missing = true
				return nil
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET title=$3,body=$4,revision=revision+1,updated_by=$5,updated_by_name=$6,updated_at=now() WHERE tenant_id=$1 AND id=$2`, t, p.ID, title, body, u.ID, u.Username); err != nil {
			return err
		}
		if err := indexPage(ctx, tx, t, p.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'restore',$4,$5,$6,$7,$8,$9)`,
			p.ID, t, cur.Revision+1, title, cur.Slug, body, fmt.Sprintf("Restored version %d", rev), u.ID, u.Username)
		if err != nil {
			return err
		}
		return refreshLinks(ctx, tx, t, p.SpaceID, p.ID, body)
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if missing {
		platform.Error(w, 404, "Version not found")
		return
	}
	if conflict {
		wd.fill(&current)
		platform.JSON(w, 409, Conflict{Error: fmt.Sprintf("%s saved this page since you opened it (revision %d); reload before restoring", current.UpdatedByName, current.Revision), Code: "conflict", Current: current})
		return
	}
	platform.Audit(m.DB, r, "docs.page.restore-version", p.ID, "success")
	_, p, err = m.pageWorld(ctx, v, p.ID, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) getDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	_, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	var d Draft
	err = m.DB.QueryRow(ctx, `SELECT title,body,base_revision,saved_at FROM docs_drafts WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3`, tenantOf(ctx), p.ID, v.UserID).Scan(&d.Title, &d.Body, &d.BaseRevision, &d.SavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "No draft")
		return
	}
	if err != nil {
		fail(w, err, "Draft")
		return
	}
	platform.JSON(w, 200, d)
}

// putDraft autosaves the caller's draft of a page. Drafts are the caller's
// own: nobody else reads them, and saving the page replaces them.
func (m *Module) putDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	_, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash")
		return
	}
	var in DraftInput
	if !m.decodePage(w, r, &in) {
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = p.Title
	}
	if err := m.checkContent(ctx, title, in.Body); err != nil {
		fail(w, err, "Draft")
		return
	}
	var d Draft
	err = m.DB.QueryRow(ctx, `INSERT INTO docs_drafts(page_id,tenant_id,user_id,title,body,base_revision) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(page_id,user_id) DO UPDATE SET title=EXCLUDED.title,body=EXCLUDED.body,base_revision=EXCLUDED.base_revision,saved_at=now()
 RETURNING title,body,base_revision,saved_at`, p.ID, tenantOf(ctx), v.UserID, title, in.Body, in.BaseRevision).Scan(&d.Title, &d.Body, &d.BaseRevision, &d.SavedAt)
	if err != nil {
		fail(w, err, "Draft")
		return
	}
	platform.JSON(w, 200, d)
}

// deleteDraft discards the caller's own unsaved draft (the page and its
// versions are untouched).
func (m *Module) deleteDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	_, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM docs_drafts WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3`, tenantOf(ctx), p.ID, v.UserID); err != nil {
		fail(w, err, "Draft")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
