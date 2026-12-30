package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Search This Tenant and Quick Access in the tenant view (docs/TENANTS.md,
// "Search and Quick Access"). A search asks the same lists the tenant's
// pages show, in process, as the person: each goes through the gate, the
// person's role, groups and sections, and the module's own rights, and is
// confined to the tenant as when the page asks. So search has no reader of
// its own that could answer with something the pages would not show, and
// nothing about another tenant or the platform reaches it.

// TenantSearchHit is one result.
type TenantSearchHit struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Detail says where it is or what state it is in.
	Detail string `json:"detail"`
	// Link is the address that opens it in the tenant view.
	Link string `json:"link"`
}

// TenantSearchGroup is the results of one kind.
type TenantSearchGroup struct {
	Page  string            `json:"page"`
	Label string            `json:"label"`
	Hits  []TenantSearchHit `json:"hits"`
	// More is set when more match than are shown.
	More bool `json:"more"`
}

// TenantSearchResults answers a search inside a tenant.
type TenantSearchResults struct {
	Groups []TenantSearchGroup `json:"groups"`
	// Unanswered are the kinds that could not be searched just now, such as
	// the containers of a server that is offline.
	Unanswered []string `json:"unanswered"`
}

const (
	searchHits    = 6
	searchServers = 20
	searchTime    = 4 * time.Second
)

// searchedKey marks the lists a search asks, which the gate already counted
// as one request; it holds the address the search came from.
type searchedKey struct{}

func partOfSearch(ctx context.Context) bool { return ctx.Value(searchedKey{}) != nil }

var errNotShown = errors.New("not shown")

// ask reads one of the tenant's own lists as the person of r.
func (m *Module) ask(ctx context.Context, path string, out any) error {
	// The gate confines the call again, as its own route needs.
	ctx = tenant.With(tenant.AsPlatform(ctx), tenant.Of(ctx))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://core"+path, nil)
	if err != nil {
		return err
	}
	from, _ := ctx.Value(searchedKey{}).(string)
	req.RemoteAddr = net.JoinHostPort(from, "0")
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	switch rec.Code {
	case 200:
		return json.Unmarshal(rec.Body.Bytes(), out)
	case 401, 403, 404:
		return errNotShown
	}
	return errors.New(path + " answered " + strconv.Itoa(rec.Code))
}

// Opens is whether the person of r sees a section of their tenant and may
// open path in it. The request that asks counts once, however many it asks.
func (m *Module) Opens(r *http.Request, section, path string) bool {
	a, ok := AccessOf(r.Context())
	if !ok || a.Tenant == tenant.Platform || m.API == nil {
		return false
	}
	shown, err := m.seen(tenant.AsPlatform(r.Context()), a)
	if err != nil || !slices.Contains(shown, section) {
		return false
	}
	var any json.RawMessage
	return m.ask(context.WithValue(r.Context(), searchedKey{}, platform.ClientIP(r)), path, &any) == nil
}

// searchKind is one kind of result: the section that shows it, and how to
// find it. A find that filters nothing itself leaves that to matches.
type searchKind struct {
	page, label string
	find        func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error)
}

// matches keeps the hits whose name or detail holds every word of q, those
// whose name starts with it first.
func matches(q string, all []TenantSearchHit) []TenantSearchHit {
	words, out := strings.Fields(strings.ToLower(q)), []TenantSearchHit{}
	for _, h := range all {
		hay, ok := strings.ToLower(h.Name+" "+h.Detail), true
		for _, w := range words {
			ok = ok && strings.Contains(hay, w)
		}
		if ok {
			out = append(out, h)
		}
	}
	first := func(h TenantSearchHit) int {
		if strings.HasPrefix(strings.ToLower(h.Name), strings.ToLower(q)) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b TenantSearchHit) int { return first(a) - first(b) })
	return out
}

// listed finds in one list the way matches does.
func listed[T any](path string, hit func(T) TenantSearchHit) func(*Module, context.Context, string) ([]TenantSearchHit, error) {
	return func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var rows []T
		if err := m.ask(ctx, path, &rows); err != nil {
			return nil, err
		}
		all := make([]TenantSearchHit, 0, len(rows))
		for _, x := range rows {
			all = append(all, hit(x))
		}
		return matches(q, all), nil
	}
}

func dots(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

func either(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

var searchKinds = []searchKind{
	{"servers", "Servers", listed("/api/tenant/servers", func(s TenantServer) TenantSearchHit {
		return TenantSearchHit{ID: s.ID, Name: s.Name, Detail: either(s.Online, "Online", "Offline"), Link: "#tenant/servers?server=" + s.ID}
	})},
	{"servers", "Containers", findContainers},
	{"stacks", "Stacks", listed("/api/tenant/stacks", func(s TenantStack) TenantSearchHit {
		return TenantSearchHit{ID: s.ID, Name: s.Name, Detail: dots(s.ServerName, strings.Join(s.Services, ", ")), Link: "#tenant/stacks"}
	})},
	{"secrets", "Secrets", func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var l struct {
			Items []struct{ ID, Name, Purpose string }
		}
		if err := m.ask(ctx, "/api/tenant/secrets", &l); err != nil {
			return nil, err
		}
		all := []TenantSearchHit{}
		for _, s := range l.Items {
			all = append(all, TenantSearchHit{ID: s.ID, Name: s.Name, Detail: s.Purpose, Link: "#tenant/secrets"})
		}
		return matches(q, all), nil
	}},
	{"docs", "Docs", func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var l []struct{ PageID, SpaceKey, SpaceName, Path, Title string }
		if err := m.ask(ctx, "/api/docs/search?q="+url.QueryEscape(q), &l); err != nil {
			return nil, err
		}
		out := []TenantSearchHit{}
		for _, p := range l {
			out = append(out, TenantSearchHit{ID: p.PageID, Name: p.Title, Detail: p.SpaceName, Link: "#docs/" + url.PathEscape(p.SpaceKey) + "/" + url.PathEscape(p.PageID)})
		}
		return out, nil
	}},
	{"runbooks", "Runbooks", listed("/api/runbooks", func(b struct{ ID, Name, Description string }) TenantSearchHit {
		return TenantSearchHit{ID: b.ID, Name: b.Name, Detail: b.Description, Link: "#runbook/" + b.ID}
	})},
	{"oncall", "Incidents", func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var l struct {
			Items []struct {
				ID, Title, State string
				Number           int64
			}
		}
		if err := m.ask(ctx, "/api/incidents?state=all&limit=20&q="+url.QueryEscape(q), &l); err != nil {
			return nil, err
		}
		out := []TenantSearchHit{}
		for _, i := range l.Items {
			n := strconv.FormatInt(i.Number, 10)
			out = append(out, TenantSearchHit{ID: i.ID, Name: i.Title, Detail: dots("INC-"+n, titled(i.State)), Link: "#incident/" + n})
		}
		return out, nil
	}},
	{"oncall", "On-Call Schedules", listed("/api/oncall/schedules", func(s struct{ ID, Name string }) TenantSearchHit {
		return TenantSearchHit{ID: s.ID, Name: s.Name, Link: "#On-call"}
	})},
	{"errors", "Errors", func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var l struct {
			Items []struct{ ID, Project, Title, Status string }
		}
		if err := m.ask(ctx, "/api/errors/issues?status=all&days=90&limit=20&q="+url.QueryEscape(q), &l); err != nil {
			return nil, err
		}
		out := []TenantSearchHit{}
		for _, i := range l.Items {
			out = append(out, TenantSearchHit{ID: i.ID, Name: i.Title, Detail: dots(i.Project, titled(i.Status)), Link: "#Errors?issue=" + url.QueryEscape(i.ID)})
		}
		return out, nil
	}},
	{"web-analytics", "Web Analytics Sites", func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var l struct {
			Sites []struct {
				ID, Name string
				Domains  []string
			}
		}
		if err := m.ask(ctx, "/api/web-analytics/sites", &l); err != nil {
			return nil, err
		}
		all := []TenantSearchHit{}
		for _, s := range l.Sites {
			all = append(all, TenantSearchHit{ID: s.ID, Name: s.Name, Detail: strings.Join(s.Domains, ", "), Link: "#tenant/web-analytics"})
		}
		return matches(q, all), nil
	}},
	{"network", "Network", func(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
		var l []map[string]any
		if err := m.ask(ctx, "/api/ipam/search?q="+url.QueryEscape(q), &l); err != nil {
			return nil, err
		}
		out := []TenantSearchHit{}
		for _, o := range l {
			s := func(k string) string { v, _ := o[k].(string); return v }
			out = append(out, TenantSearchHit{ID: s("id"), Name: s("name"), Detail: s("where"), Link: "#tenant/network"})
		}
		return out, nil
	}},
	{"members", "Members", listed("/api/tenant/members", func(p struct {
		UserID, Username, DisplayName, Email, RemovedAt string
	}) TenantSearchHit {
		if p.RemovedAt != "" {
			return TenantSearchHit{}
		}
		name := p.DisplayName
		if name == "" {
			name = p.Username
		}
		return TenantSearchHit{ID: p.UserID, Name: name, Detail: dots(p.Username, p.Email), Link: "#tenant/members"}
	})},
}

func titled(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// findContainers asks each of the tenant's servers that is online.
func findContainers(m *Module, ctx context.Context, q string) ([]TenantSearchHit, error) {
	var servers []TenantServer
	if err := m.ask(ctx, "/api/tenant/servers", &servers); err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	all, failed := []TenantSearchHit{}, error(nil)
	for i, s := range servers {
		if !s.Online || i >= searchServers {
			mu.Lock()
			failed = errors.New("not every server was asked")
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			var l []struct{ ID, Name, Image, State string }
			err := m.ask(ctx, "/api/tenant/servers/"+s.ID+"/containers", &l)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed = err
				return
			}
			for _, c := range l {
				all = append(all, TenantSearchHit{ID: c.ID, Name: c.Name, Detail: dots(s.Name, c.Image, titled(c.State)), Link: "#tenant/servers?server=" + s.ID})
			}
		})
	}
	wg.Wait()
	slices.SortFunc(all, func(a, b TenantSearchHit) int { return strings.Compare(a.Name+a.Detail, b.Name+b.Detail) })
	return matches(q, all), failed
}

// seen are the sections the person sees.
func (m *Module) seen(ctx context.Context, a Access) ([]string, error) {
	hidden, err := roleHidden(ctx, m.DB, a.Tenant)
	if err != nil {
		return nil, err
	}
	return visibleSections(a, hidden[a.Role]), nil
}

// OwnSearch finds things by name in the tenant.
func (m *Module) OwnSearch(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := utf8.RuneCountInString(q); n < 2 || n > 100 {
		platform.Error(w, 400, "Search for 2 to 100 characters")
		return
	}
	shown, err := m.seen(r.Context(), a)
	if err != nil || m.API == nil {
		platform.Error(w, 503, "Search is not available just now")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), searchedKey{}, platform.ClientIP(r)), searchTime)
	defer cancel()
	type answer struct {
		hits []TenantSearchHit
		err  error
	}
	answers := make([]answer, len(searchKinds))
	var wg sync.WaitGroup
	for i, k := range searchKinds {
		if !slices.Contains(shown, "tenant/"+k.page) {
			answers[i].err = errNotShown
			continue
		}
		wg.Go(func() { answers[i].hits, answers[i].err = k.find(m, ctx, q) })
	}
	wg.Wait()
	out := TenantSearchResults{Groups: []TenantSearchGroup{}, Unanswered: []string{}}
	for i, k := range searchKinds {
		if errors.Is(answers[i].err, errNotShown) {
			continue
		}
		if answers[i].err != nil {
			out.Unanswered = append(out.Unanswered, k.label)
		}
		if hits := answers[i].hits; len(hits) > 0 {
			out.Groups = append(out.Groups, TenantSearchGroup{Page: k.page, Label: k.label, Hits: hits[:min(len(hits), searchHits)], More: len(hits) > searchHits})
		}
	}
	platform.JSON(w, 200, out)
}

// quickTable keeps each member's Quick Access pages in each tenant.
const quickTable = `
CREATE TABLE IF NOT EXISTS tenant_quick_access(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 pages text[] NOT NULL DEFAULT '{}' CHECK(cardinality(pages)<=50),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,user_id));`

// TenantQuickAccess is a member's favourite pages in a tenant, in order.
type TenantQuickAccess struct {
	Pages []string `json:"pages"`
}

func (m *Module) quickPages(ctx context.Context, a Access, user string) (TenantQuickAccess, error) {
	out := TenantQuickAccess{}
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT pages FROM tenant_quick_access WHERE tenant_id=$1 AND user_id::text=$2`, int64(a.Tenant), user).Scan(&out.Pages)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return out, err
	}
	shown, err := m.seen(ctx, a)
	if err != nil {
		return out, err
	}
	// A page the person no longer sees keeps its place but is left out.
	out.Pages = slices.DeleteFunc(append([]string{}, out.Pages...), func(p string) bool { return !slices.Contains(shown, sectionOfPage(p)) })
	return out, nil
}

// sectionOfPage is the section that shows a page of the tenant view:
// Metrics is part of Logs, and Welcome is everyone's.
func sectionOfPage(p string) string {
	switch p {
	case "metrics":
		return "tenant/logs"
	case "welcome":
		return "tenant/overview"
	}
	return "tenant/" + p
}

// GetQuickAccess is the member's own Quick Access in the tenant.
func (m *Module) GetQuickAccess(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	out, err := m.quickPages(r.Context(), a, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load Quick Access")
		return
	}
	platform.JSON(w, 200, out)
}

// PutQuickAccess replaces it.
func (m *Module) PutQuickAccess(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok || !writable(w, a) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var in TenantQuickAccess
	if !platform.Decode(w, r, &in) {
		return
	}
	pages := []string{}
	for _, p := range in.Pages {
		if _, ok := sectionOf(sectionOfPage(p)); !ok {
			platform.Error(w, 400, "Unknown page")
			return
		}
		if !slices.Contains(pages, p) {
			pages = append(pages, p)
		}
	}
	user := platform.CurrentUser(r).ID
	if _, err := m.DB.Exec(tenant.AsPlatform(r.Context()), `INSERT INTO tenant_quick_access(tenant_id,user_id,pages) VALUES($1,$2::uuid,$3)
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET pages=$3,updated_at=now()`, int64(a.Tenant), user, pages); err != nil {
		platform.Error(w, 500, "Could not save Quick Access")
		return
	}
	out, err := m.quickPages(r.Context(), a, user)
	if err != nil {
		platform.Error(w, 500, "Could not load Quick Access")
		return
	}
	platform.JSON(w, 200, out)
}
