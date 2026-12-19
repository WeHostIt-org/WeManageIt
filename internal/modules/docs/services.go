package docs

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// A page can be linked to Inventory assets (a service, a server, a
// database), and then shows on the asset's detail page. The link holds
// only the asset's ID: its name is read as each reader, so a reader who may
// not see the asset sees "not available", and the asset's page lists only
// pages the reader may read.

const maxPageServices = 50

// PageService is an asset a page is linked to, as the caller sees it.
type PageService struct {
	AssetID   string `json:"assetId"`
	Available bool   `json:"available"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
}

// ServiceInput links a page to an asset.
type ServiceInput struct {
	AssetID string `json:"assetId"`
}

// asset reads an asset as the caller: its ID, name and kind, or false.
func (m *Module) asset(ctx context.Context, r *http.Request, id string) (PageService, bool) {
	if m.API == nil || !liveRefPattern.MatchString(id) {
		return PageService{AssetID: id}, false
	}
	var a struct{ ID, Name, Kind string }
	if m.read(ctx, r, "/api/inventory/assets/"+url.PathEscape(id), &a) != nil || a.ID == "" {
		return PageService{AssetID: id}, false
	}
	return PageService{AssetID: a.ID, Available: true, Name: text(a.Name), Kind: a.Kind}, true
}

func (m *Module) pageServices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT asset_id FROM docs_page_services WHERE tenant_id=$1 AND page_id=$2 ORDER BY created_at,asset_id LIMIT $3`, tenantOf(ctx), p.ID, maxPageServices)
	if err != nil {
		fail(w, err, "Services")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Services")
		return
	}
	out := []PageService{}
	for _, id := range ids {
		s, _ := m.asset(ctx, r, id)
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) addPageService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	var in ServiceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// Only an asset the caller may see; one answer for every other.
	s, ok := m.asset(ctx, r, strings.TrimSpace(in.AssetID))
	if !ok {
		platform.Error(w, 404, "Asset not found")
		return
	}
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The page's row is locked, so two links at once count right.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM docs_pages WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, t, p.ID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM docs_page_services WHERE tenant_id=$1 AND page_id=$2`, t, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxPageServices {
			return refuse(400, "A page links to at most 50 assets")
		}
		_, err := tx.Exec(ctx, `INSERT INTO docs_page_services(tenant_id,page_id,asset_id,created_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, t, p.ID, s.AssetID, platform.CurrentUser(r).ID)
		return err
	})
	if err != nil {
		fail(w, err, "Services")
		return
	}
	platform.Audit(m.DB, r, "docs.page.service.link", p.ID+" "+s.AssetID, "success")
	platform.JSON(w, 200, s)
}

func (m *Module) removePageService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	asset := r.PathValue("asset")
	tag, err := m.DB.Exec(ctx, `DELETE FROM docs_page_services WHERE tenant_id=$1 AND page_id=$2 AND asset_id=$3`, tenantOf(ctx), p.ID, asset)
	if err != nil {
		fail(w, err, "Services")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "The page is not linked to that asset")
		return
	}
	platform.Audit(m.DB, r, "docs.page.service.unlink", p.ID+" "+asset, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// servicePages lists the pages the caller may read that are linked to an
// asset they may see.
func (m *Module) servicePages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, ok := m.asset(ctx, r, r.PathValue("asset"))
	if !ok {
		platform.Error(w, 404, "Asset not found")
		return
	}
	t := tenantOf(ctx)
	v := m.viewer(r)
	spaceRows, err := m.DB.Query(ctx, `SELECT DISTINCT p.space_id::text FROM docs_page_services l JOIN docs_pages p ON p.tenant_id=l.tenant_id AND p.id=l.page_id
 WHERE l.tenant_id=$1 AND l.asset_id=$2 AND p.deleted_at IS NULL ORDER BY 1 LIMIT $3`, t, s.AssetID, maxLinkSpaces)
	if err != nil {
		fail(w, err, "Pages")
		return
	}
	spaceIDs, err := pgx.CollectRows(spaceRows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Pages")
		return
	}
	rd := m.readableIn(ctx, v, spaceIDs)
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.space_id::text FROM docs_page_services l JOIN docs_pages p ON p.tenant_id=l.tenant_id AND p.id=l.page_id
 WHERE l.tenant_id=$1 AND l.asset_id=$2 AND p.deleted_at IS NULL AND (p.space_id=ANY($3::uuid[]) OR p.id=ANY($4::uuid[]))
 ORDER BY p.title,p.id LIMIT $5`, t, s.AssetID, rd.spaces, rd.pages, maxPageServices)
	if err != nil {
		fail(w, err, "Pages")
		return
	}
	out := []LinkedPage{}
	for rows.Next() {
		var id, space string
		if rows.Scan(&id, &space) != nil {
			continue
		}
		if wd := rd.worlds[space]; wd != nil && wd.nodes[id] != nil && wd.level(id) >= View {
			out = append(out, linkedPage(wd, id))
		}
	}
	rows.Close()
	platform.JSON(w, 200, out)
}
