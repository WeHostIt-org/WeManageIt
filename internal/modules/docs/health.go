package docs

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Page health (DW6): a space's report of pages that need care, cut to the
// pages the caller may read. Inventory and Runbooks are read through
// Core's API as the caller, so a host or runbook they may not see counts
// as unknown (for hosts) or as leading nowhere (for runbooks), never more.

const (
	healthPages     = 5000
	healthBody      = 200000
	healthList      = 200
	healthSoonDays  = 14
	healthRunbooks  = 100
	healthHostNames = 600
	minHostName     = 4
)

// HealthPage is a page in a health report; Detail says why it is there.
type HealthPage struct {
	PageID    string    `json:"pageId"`
	Title     string    `json:"title"`
	Path      string    `json:"path"`
	OwnerName string    `json:"ownerName,omitempty"`
	ReviewBy  string    `json:"reviewBy,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	Detail    string    `json:"detail,omitempty"`
}

// HealthReport is a space's page health for the caller. Overdue pages
// passed their review-by date; DueSoon reach it within 14 days. Orphaned
// pages have no page above or below them and no page the caller can read
// links to them (the home page never is). Decommissioned pages name a
// host Inventory lists as removed, retired or disposed; DeadRunbooks hold
// a Runbook block that leads to no runbook the caller can open.
// Inventory says hosts were checked (Inventory answered).
type HealthReport struct {
	Pages          int          `json:"pages"`
	Overdue        []HealthPage `json:"overdue"`
	DueSoon        []HealthPage `json:"dueSoon"`
	Ownerless      []HealthPage `json:"ownerless"`
	Orphaned       []HealthPage `json:"orphaned"`
	Decommissioned []HealthPage `json:"decommissioned"`
	DeadRunbooks   []HealthPage `json:"deadRunbooks"`
	Inventory      bool         `json:"inventory"`
}

type healthRow struct {
	id, owner, ownerName, reviewBy, body string
	updated                              time.Time
}

func (m *Module) spaceHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, err := m.loadWorld(ctx, v, r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,owner_id,owner_name,COALESCE(review_by::text,''),updated_at,left(body,$3) FROM docs_pages
 WHERE tenant_id=$1 AND space_id=$2 AND deleted_at IS NULL ORDER BY title,id LIMIT $4`, t, wd.space.ID, healthBody, healthPages)
	if err != nil {
		fail(w, err, "Pages")
		return
	}
	var pages []healthRow
	for rows.Next() {
		var p healthRow
		if err := rows.Scan(&p.id, &p.owner, &p.ownerName, &p.reviewBy, &p.updated, &p.body); err != nil {
			rows.Close()
			fail(w, err, "Pages")
			return
		}
		if wd.level(p.id) >= View {
			pages = append(pages, p)
		}
	}
	rows.Close()
	rep := HealthReport{Pages: len(pages), Overdue: []HealthPage{}, DueSoon: []HealthPage{}, Ownerless: []HealthPage{}, Orphaned: []HealthPage{},
		Decommissioned: []HealthPage{}, DeadRunbooks: []HealthPage{}}
	item := func(p healthRow, detail string) HealthPage {
		return HealthPage{PageID: p.id, Title: wd.nodes[p.id].Title, Path: wd.shownPath(p.id), OwnerName: p.ownerName, ReviewBy: p.reviewBy, UpdatedAt: p.updated, Detail: detail}
	}
	add := func(list *[]HealthPage, h HealthPage) {
		if len(*list) < healthList {
			*list = append(*list, h)
		}
	}
	today := m.now().UTC().Format("2006-01-02")
	soon := m.now().UTC().AddDate(0, 0, healthSoonDays).Format("2006-01-02")
	for _, p := range pages {
		switch {
		case p.reviewBy != "" && p.reviewBy < today:
			add(&rep.Overdue, item(p, "Review was due "+p.reviewBy))
		case p.reviewBy != "" && p.reviewBy <= soon:
			add(&rep.DueSoon, item(p, "Review is due "+p.reviewBy))
		}
		if p.owner == "" {
			add(&rep.Ownerless, item(p, ""))
		}
	}
	// Reviews: the longest overdue first.
	for _, l := range [][]HealthPage{rep.Overdue, rep.DueSoon} {
		sort.SliceStable(l, func(i, j int) bool { return l[i].ReviewBy < l[j].ReviewBy })
	}
	// Orphans: links from pages the caller may read, as they resolve now.
	linked := map[string]bool{}
	if lrows, err := m.DB.Query(ctx, `SELECT page_id::text,href FROM docs_links WHERE tenant_id=$1 AND space_id=$2 LIMIT $3`, t, wd.space.ID, maxLinkRows); err == nil {
		type link struct{ page, href string }
		var links []link
		for lrows.Next() {
			var l link
			if lrows.Scan(&l.page, &l.href) == nil {
				links = append(links, l)
			}
		}
		lrows.Close()
		lw := m.newLinkWorlds(ctx, v)
		lw.worlds[wd.space.ID], lw.worlds[wd.space.Key] = wd, wd
		for _, l := range links {
			if n := wd.nodes[l.page]; n == nil || n.Deleted || wd.level(l.page) < View {
				continue
			}
			if tw, to := lw.target(wd, l.page, l.href); tw == wd && to != l.page {
				linked[to] = true
			}
		}
	}
	kids := wd.children()
	for _, p := range pages {
		live := 0
		for _, k := range kids[p.id] {
			if n := wd.nodes[k]; n != nil && !n.Deleted {
				live++
			}
		}
		if p.id != wd.space.HomePageID && wd.nodes[p.id].ParentID == "" && live == 0 && !linked[p.id] {
			add(&rep.Orphaned, item(p, "No page links here"))
		}
	}
	if m.API != nil {
		hosts, ok := m.retiredHosts(r)
		rep.Inventory = ok
		for _, p := range pages {
			if found := mentioned(p.body, hosts); len(found) > 0 {
				add(&rep.Decommissioned, item(p, "Mentions "+strings.Join(found, ", ")))
			}
		}
		m.deadRunbooks(r, pages, func(p healthRow, ref string) {
			add(&rep.DeadRunbooks, item(p, "Runbook "+ref+" is not available"))
		})
	}
	platform.JSON(w, 200, rep)
}

// retiredHosts are the names of assets Inventory lists, for the caller,
// as removed from their source or with a lifecycle of retired or disposed.
func (m *Module) retiredHosts(r *http.Request) ([]string, bool) {
	var names []string
	seen := map[string]bool{}
	ok := false
	for _, q := range []string{"state=removed", "state=any&lifecycle=retired", "state=any&lifecycle=disposed"} {
		var page struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
		}
		if m.read(r.Context(), r, "/api/inventory/assets?limit=200&"+q, &page) != nil {
			continue
		}
		ok = true
		for _, it := range page.Items {
			n := strings.ToLower(strings.TrimSpace(it.Name))
			if len(n) >= minHostName && !seen[n] && len(names) < healthHostNames {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	return names, ok
}

// mentioned are the names that body holds as whole words.
func mentioned(body string, names []string) []string {
	if len(names) == 0 {
		return nil
	}
	low := strings.ToLower(body)
	var out []string
	for _, n := range names {
		for i := 0; ; {
			j := strings.Index(low[i:], n)
			if j < 0 {
				break
			}
			at := i + j
			end := at + len(n)
			if (at == 0 || !hostChar(low[at-1])) && (end == len(low) || !hostChar(low[end])) {
				out = append(out, n)
				break
			}
			i = at + 1
		}
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func hostChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// deadRunbooks reports pages with a Runbook block the caller cannot open
// (missing, or hidden from them: the same answer either way).
func (m *Module) deadRunbooks(r *http.Request, pages []healthRow, report func(healthRow, string)) {
	known := map[string]bool{}
	checked := 0
	for _, p := range pages {
		for _, b := range liveBlocks(p.body) {
			if b.Kind != "runbook" {
				continue
			}
			ok, seen := known[b.Ref]
			if !seen {
				if checked >= healthRunbooks {
					continue
				}
				checked++
				var rb struct {
					ID string `json:"id"`
				}
				ok = m.read(r.Context(), r, "/api/runbooks/"+url.PathEscape(b.Ref), &rb) == nil
				known[b.Ref] = ok
			}
			if !ok {
				report(p, b.Ref)
				break
			}
		}
	}
}
