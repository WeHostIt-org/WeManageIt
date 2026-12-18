package docs

import (
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Page health (DW6): a space's report of pages that need care, cut to the
// pages the caller may read. Inventory and Runbooks are read through
// Core's API as the caller, so a host or runbook they may not see counts
// as unknown (for hosts) or as leading nowhere (for runbooks), never more.
// Pages are read one row at a time: a page the caller may not read is
// passed over before its text is looked at, and no page's text is kept.
// What could not be checked is said in the report (Unchecked).

const (
	healthPages     = 2000
	healthBody      = 100000
	healthList      = 100
	healthSoonDays  = 14
	healthRunbooks  = 50
	healthHostNames = 500
	healthHostPage  = 250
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
// Inventory says every Inventory query answered and every host it named
// was checked; Unchecked says what was not checked, and why.
type HealthReport struct {
	Pages          int          `json:"pages"`
	Overdue        []HealthPage `json:"overdue"`
	DueSoon        []HealthPage `json:"dueSoon"`
	Ownerless      []HealthPage `json:"ownerless"`
	Orphaned       []HealthPage `json:"orphaned"`
	Decommissioned []HealthPage `json:"decommissioned"`
	DeadRunbooks   []HealthPage `json:"deadRunbooks"`
	Inventory      bool         `json:"inventory"`
	Unchecked      []string     `json:"unchecked"`
}

// afterHealthWorld runs between reading the tree and the pages (tests: a
// page made meanwhile).
var afterHealthWorld = func() {}

type healthRow struct {
	id, owner, ownerName, reviewBy string
	updated                        time.Time
	runbooks                       []string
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
	if ok, err := m.hit(ctx, m.DB, "health:"+v.UserID, healthRate, time.Minute); err != nil {
		fail(w, err, "Space")
		return
	} else if !ok {
		platform.Error(w, 429, "Page Health was asked for too often; wait a minute")
		return
	}
	rep := HealthReport{Overdue: []HealthPage{}, DueSoon: []HealthPage{}, Ownerless: []HealthPage{}, Orphaned: []HealthPage{},
		Decommissioned: []HealthPage{}, DeadRunbooks: []HealthPage{}, Unchecked: []string{}}
	// Hosts first, so each page's text is looked at once, as it is read.
	var hosts *regexp.Regexp
	if m.API != nil {
		var names []string
		names, rep.Inventory, rep.Unchecked = m.retiredHosts(r)
		hosts = hostPattern(names)
	}
	item := func(p healthRow, detail string) HealthPage {
		return HealthPage{PageID: p.id, Title: wd.nodes[p.id].Title, Path: wd.shownPath(p.id), OwnerName: p.ownerName, ReviewBy: p.reviewBy, UpdatedAt: p.updated, Detail: detail}
	}
	add := func(list *[]HealthPage, h HealthPage) {
		if len(*list) < healthList {
			*list = append(*list, h)
		}
	}
	afterHealthWorld()
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,owner_id,owner_name,COALESCE(review_by::text,''),updated_at,left(body,$3) FROM docs_pages
 WHERE tenant_id=$1 AND space_id=$2 AND deleted_at IS NULL ORDER BY title,id LIMIT $4`, t, wd.space.ID, healthBody, healthPages+1)
	if err != nil {
		fail(w, err, "Pages")
		return
	}
	var pages []healthRow
	read := 0
	for rows.Next() {
		read++
		if read > healthPages {
			rep.Unchecked = append(rep.Unchecked, "Only the first 2000 pages of the space were checked")
			break
		}
		var p healthRow
		var body string
		if err := rows.Scan(&p.id, &p.owner, &p.ownerName, &p.reviewBy, &p.updated, &body); err != nil {
			rows.Close()
			fail(w, err, "Pages")
			return
		}
		// A page made after the tree was read, or one the caller may not
		// read, is passed over before its text is looked at.
		if n := wd.nodes[p.id]; n == nil || n.Deleted || wd.level(p.id) < View {
			continue
		}
		if hosts != nil {
			if found := mentioned(body, hosts); len(found) > 0 {
				add(&rep.Decommissioned, item(p, "Mentions "+strings.Join(found, ", ")))
			}
		}
		for _, b := range liveBlocks(body) {
			if b.Kind == "runbook" {
				p.runbooks = append(p.runbooks, b.Ref)
			}
		}
		pages = append(pages, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		fail(w, err, "Pages")
		return
	}
	rep.Pages = len(pages)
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
		if !m.deadRunbooks(r, pages, func(p healthRow, ref string) {
			add(&rep.DeadRunbooks, item(p, "Runbook "+ref+" is not available"))
		}) {
			rep.Unchecked = append(rep.Unchecked, "Only the first 50 runbooks named in pages were checked")
		}
	}
	platform.JSON(w, 200, rep)
}

// retiredHosts are the names of assets Inventory lists, for the caller,
// as removed from their source or with a lifecycle of retired or disposed,
// read page by page. complete is true only when every query answered and
// every name was kept; unchecked says what was not.
func (m *Module) retiredHosts(r *http.Request) (names []string, complete bool, unchecked []string) {
	seen := map[string]bool{}
	complete = true
	unchecked = []string{}
	queries := []struct{ q, what string }{
		{"state=removed", "removed assets"},
		{"state=any&lifecycle=retired", "retired assets"},
		{"state=any&lifecycle=disposed", "disposed assets"},
	}
	full := false
	for _, q := range queries {
		for offset := 0; ; offset += healthHostPage {
			var page struct {
				Items []struct {
					Name string `json:"name"`
				} `json:"items"`
				Total int `json:"total"`
			}
			if m.read(r.Context(), r, "/api/inventory/assets?limit="+strconv.Itoa(healthHostPage)+"&offset="+strconv.Itoa(offset)+"&"+q.q, &page) != nil {
				complete = false
				unchecked = append(unchecked, "Inventory did not answer for "+q.what+", so pages naming them were not checked")
				break
			}
			for _, it := range page.Items {
				n := strings.ToLower(strings.TrimSpace(it.Name))
				if len(n) < minHostName || seen[n] {
					continue
				}
				if len(names) >= healthHostNames {
					full = true
					break
				}
				seen[n] = true
				names = append(names, n)
			}
			if full || len(page.Items) < healthHostPage {
				break
			}
		}
	}
	if full {
		complete = false
		unchecked = append(unchecked, "Only the first 500 decommissioned host names were checked")
	}
	sort.Strings(names)
	return names, complete, unchecked
}

// hostPattern is one pattern for all names, each as a whole word.
func hostPattern(names []string) *regexp.Regexp {
	if len(names) == 0 {
		return nil
	}
	// Longer names first, so a name is not cut short by a shorter one.
	list := append([]string(nil), names...)
	sort.SliceStable(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	quoted := make([]string, len(list))
	for i, n := range list {
		quoted[i] = regexp.QuoteMeta(n)
	}
	return regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])(` + strings.Join(quoted, "|") + `)(?:[^a-z0-9_-]|$)`)
}

// mentioned are the names (at most five) that body holds as whole words.
func mentioned(body string, re *regexp.Regexp) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		n := strings.ToLower(m[1])
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
			if len(out) >= 5 {
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// deadRunbooks reports pages with a Runbook block the caller cannot open
// (missing, or hidden from them: the same answer either way). It says
// false when some runbooks were left unchecked.
func (m *Module) deadRunbooks(r *http.Request, pages []healthRow, report func(healthRow, string)) bool {
	known := map[string]bool{}
	checked, all := 0, true
	for _, p := range pages {
		for _, ref := range p.runbooks {
			ok, seen := known[ref]
			if !seen {
				if checked >= healthRunbooks {
					all = false
					continue
				}
				checked++
				var rb struct {
					ID string `json:"id"`
				}
				ok = m.read(r.Context(), r, "/api/runbooks/"+url.PathEscape(ref), &rb) == nil
				known[ref] = ok
			}
			if !ok {
				report(p, ref)
				break
			}
		}
	}
	return all
}
