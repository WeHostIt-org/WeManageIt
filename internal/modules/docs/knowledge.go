package docs

// The service desk's knowledge base (Work, WK6) reads a public space for
// the customer portal. Only a public space counts, and only its pages that
// no deny narrows (restricted, the same check exports and Git sync use):
// customers never see what Docs keeps from everyone who may read the space.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Article is a page published to the portal.
type Article struct {
	ID        string
	Title     string
	Excerpt   string
	Body      string
	UpdatedAt time.Time
}

// portalReader is who the portal reads as: anyone signed in, with no rights
// of their own, so a public space's pages are readable and nothing more.
var portalReader = Viewer{UserID: "work.desk.portal", Groups: map[string]bool{}}

// KnowledgeSpace answers a space's ID for its key (or ID), and whether it
// is public.
func (m *Module) KnowledgeSpace(ctx context.Context, ref string) (string, bool, error) {
	w, err := m.loadWorld(ctx, portalReader, ref, false)
	if err != nil {
		return "", false, err
	}
	return w.space.ID, w.space.Visibility == "public", nil
}

// KnowledgeSearch finds up to limit published pages of a public space whose
// title or text holds q (every page, newest first, for an empty q).
func (m *Module) KnowledgeSearch(ctx context.Context, spaceID, q string, limit int) ([]Article, error) {
	w, err := m.loadWorld(ctx, portalReader, spaceID, false)
	if err != nil || w.space.Visibility != "public" {
		return []Article{}, err
	}
	q = strings.TrimSpace(q)
	rows, err := m.DB.Query(ctx, `SELECT id::text,title,left(body,400),updated_at FROM docs_pages WHERE tenant_id=$1 AND space_id::text=$2 AND deleted_at IS NULL
 AND ($3='' OR title ILIKE '%'||$3||'%' OR body ILIKE '%'||$3||'%') ORDER BY (title ILIKE '%'||$3||'%') DESC,updated_at DESC LIMIT 200`, tenantOf(ctx), w.space.ID, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Article{}
	for rows.Next() {
		var a Article
		if err := rows.Scan(&a.ID, &a.Title, &a.Excerpt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		if w.restricted(a.ID) {
			continue
		}
		a.Excerpt = excerpt(a.Excerpt)
		out = append(out, a)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// KnowledgeArticle reads one published page of a public space.
func (m *Module) KnowledgeArticle(ctx context.Context, spaceID, pageID string) (Article, error) {
	w, err := m.loadWorld(ctx, portalReader, spaceID, false)
	if err != nil {
		return Article{}, err
	}
	if w.space.Visibility != "public" || w.restricted(pageID) {
		return Article{}, errNotFound
	}
	var a Article
	err = m.DB.QueryRow(ctx, `SELECT id::text,title,body,updated_at FROM docs_pages WHERE tenant_id=$1 AND space_id::text=$2 AND id::text=$3 AND deleted_at IS NULL`,
		tenantOf(ctx), w.space.ID, pageID).Scan(&a.ID, &a.Title, &a.Body, &a.UpdatedAt)
	if err != nil {
		return Article{}, errNotFound
	}
	a.Excerpt = excerpt(a.Body)
	return a, nil
}

// excerpt is a page's opening as plain words.
func excerpt(body string) string {
	s := strings.Join(strings.Fields(strings.NewReplacer("#", " ", "*", " ", "`", " ", ">", " ", "|", " ").Replace(body)), " ")
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// draftsSlug is the page article drafts from requests wait under. A deny
// for everyone on it keeps them from the portal, public sites, exports and
// everyone but the space's administrators until one of them moves a draft
// out (publishes it).
const draftsSlug = "article-drafts-from-requests"

// KnowledgeDraft saves an article drafted from a resolved request in a
// space the person may add pages to, under the space's restricted Article
// Drafts From Requests page, and answers the new page's ID.
func (m *Module) KnowledgeDraft(ctx context.Context, r *http.Request, spaceID, title, body string) (string, error) {
	v := m.viewer(r)
	wd, err := m.loadWorld(ctx, v, spaceID, false)
	if err != nil {
		return "", err
	}
	if wd.spaceLevel() < Edit {
		return "", refuse(403, "You may not add pages to the knowledge base space")
	}
	title = strings.TrimSpace(title)
	if err := m.checkContent(ctx, title, body); err != nil {
		return "", err
	}
	u := platform.CurrentUser(r)
	t := tenantOf(ctx)
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		var parent string
		err := tx.QueryRow(ctx, `SELECT id::text FROM docs_pages WHERE tenant_id=$1 AND space_id=$2 AND parent_id IS NULL AND slug=$3 AND deleted_at IS NULL`, t, wd.space.ID, draftsSlug).Scan(&parent)
		if err != nil {
			parent = platform.ID()
			if _, err := tx.Exec(ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body,created_by,created_by_name,updated_by,updated_by_name)
 VALUES($1,$2,$3,NULL,(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$2 AND space_id=$3 AND parent_id IS NULL AND deleted_at IS NULL),$4,'Article Drafts From Requests',
 'Drafts made from resolved service desk requests. Only space administrators see them; move a reviewed draft out of here to publish it.','','WeManageIt','','WeManageIt')`,
				parent, t, wd.space.ID, draftsSlug); err != nil {
				return err
			}
			if err := indexPage(ctx, tx, t, parent); err != nil {
				return err
			}
		}
		// The deny is checked on every draft, so a removed one comes back.
		if _, err := tx.Exec(ctx, `INSERT INTO docs_permissions(id,tenant_id,space_id,page_id,principal_kind,principal_id,principal_name,access,created_by)
 SELECT $1,$2,$3,$4,'everyone','','Everyone','deny','WeManageIt' WHERE NOT EXISTS(SELECT 1 FROM docs_permissions WHERE tenant_id=$2 AND page_id=$4 AND principal_kind='everyone' AND access='deny')`,
			platform.ID(), t, wd.space.ID, parent); err != nil {
			return err
		}
		slug := Slugify(title, 70) + "-" + id[:8]
		if _, err := tx.Exec(ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body,created_by,created_by_name,updated_by,updated_by_name)
 VALUES($1,$2,$3,$4,(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$2 AND space_id=$3 AND parent_id=$4 AND deleted_at IS NULL),$5,$6,$7,$8,$9,$8,$9)`,
			id, t, wd.space.ID, parent, slug, title, body, u.ID, u.Username); err != nil {
			return err
		}
		if err := indexPage(ctx, tx, t, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,author_id,author_name) VALUES($1,$2,1,'create',$3,$4,$5,$6,$7)`, id, t, title, slug, body, u.ID, u.Username); err != nil {
			return err
		}
		return refreshLinks(ctx, tx, t, wd.space.ID, id, body)
	})
	if err != nil {
		return "", err
	}
	platform.Audit(m.DB, r, "docs.page.create", id, "success")
	return id, nil
}

// Refusal answers the message of an error Docs means people to read (a
// refused request), and false for any other error.
func Refusal(err error) (string, bool) {
	var he httpError
	if errors.As(err, &he) {
		return he.message, true
	}
	return "", false
}
