package docs

// The service desk's knowledge base (Work, WK6) reads a public space for
// the customer portal. Only a public space counts, and only its pages that
// no deny narrows (restricted, the same check exports and Git sync use):
// customers never see what Docs keeps from everyone who may read the space.

import (
	"context"
	"strings"
	"time"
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
