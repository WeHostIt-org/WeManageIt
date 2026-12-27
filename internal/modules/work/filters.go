package work

// Saved filters, their subscriptions, and dashboards with gadgets (WK4).
// A filter or dashboard is its owner's; shares let other people open it.
// Results are always computed for the person looking, with their rights:
// sharing a filter never shares issues.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Per-person limits, counted in the database.
const (
	maxFilters       = 100
	maxDashboards    = 50
	maxSubscriptions = 20
	maxGadgets       = 20
	maxShares        = 50
)

// Share opens a filter or dashboard to everyone signed in, a group or a
// person.
type Share struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Filter is a saved WQL query.
type Filter struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	WQL         string  `json:"wql"`
	Shares      []Share `json:"shares"`
	OwnerID     string  `json:"ownerId"`
	OwnerName   string  `json:"ownerName"`
	Mine        bool    `json:"mine"`
	// View is how a project's list shows the filter, when it was saved
	// from one.
	View         *FilterView   `json:"view"`
	Subscription *Subscription `json:"subscription"`
	Version      int           `json:"version"`
	UpdatedAt    time.Time     `json:"updatedAt"`
}

// FilterInput creates or changes a filter (version for changes).
type FilterInput struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	WQL         string  `json:"wql"`
	Shares      []Share `json:"shares"`
	Version     int     `json:"version"`
	// View is left as it is when a change leaves it out.
	View *FilterView `json:"view"`
}

// FilterView is a project's list as it was saved: Query holds its filters,
// order, grouping and columns, as in the list's address.
type FilterView struct {
	Project string `json:"project"`
	Query   string `json:"query"`
}

// Subscription sends the caller a filter's results as a notification.
type Subscription struct {
	Every       string     `json:"every"`
	OnlyChanges bool       `json:"onlyChanges"`
	NextAt      time.Time  `json:"nextAt"`
	LastSentAt  *time.Time `json:"lastSentAt"`
}

func visibleTo(v Viewer, owner string, shares []Share) bool {
	if owner == v.UserID {
		return true
	}
	for _, s := range shares {
		switch s.Kind {
		case "everyone":
			return true
		case "group":
			if v.Groups[s.ID] {
				return true
			}
		case "user":
			if s.ID == v.UserID {
				return true
			}
		}
	}
	return false
}

// visibleSQL is visibleTo in SQL over alias x: $2 is the viewer, $3
// their groups.
func visibleSQL(x string) string {
	return "(" + x + ".owner_id=$2 OR " + x + ".shares @> '[{\"kind\":\"everyone\"}]' OR " + x + ".shares @> jsonb_build_array(jsonb_build_object('kind','user','id',$2::text))" +
		" OR EXISTS(SELECT 1 FROM jsonb_array_elements(" + x + ".shares) sh WHERE sh->>'kind'='group' AND sh->>'id'=ANY($3::text[])))"
}

func groupsOf(v Viewer) []string {
	out := []string{}
	for g := range v.Groups {
		out = append(out, g)
	}
	return out
}

// lockPerson serialises one person's creations, so a per-person limit
// counted in the transaction holds under concurrent requests.
func lockPerson(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('work-person:'||$1::bigint::text||':'||$2::text))`, tenantOf(ctx), userID)
	return err
}

func checkShares(in []Share) ([]Share, error) {
	if len(in) > maxShares {
		return nil, refuse(400, fmt.Sprintf("Share with at most %d people and groups", maxShares))
	}
	out := []Share{}
	for _, s := range in {
		switch s.Kind {
		case "everyone":
			s.ID = ""
		case "group", "user":
			if !uuidPattern.MatchString(s.ID) {
				return nil, refuse(400, "A share names a group or person by ID")
			}
		default:
			return nil, refuse(400, "A share's kind is everyone, group or user")
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out, nil
}

const filterColumns = `f.id::text,f.name,f.description,f.wql,f.shares,f.owner_id,f.owner_name,f.version,f.updated_at,f.view`

func scanFilter(row pgx.Row) (Filter, error) {
	var f Filter
	var shares []byte
	if err := row.Scan(&f.ID, &f.Name, &f.Description, &f.WQL, &shares, &f.OwnerID, &f.OwnerName, &f.Version, &f.UpdatedAt, &f.View); err != nil {
		return f, err
	}
	_ = json.Unmarshal(shares, &f.Shares)
	if f.Shares == nil {
		f.Shares = []Share{}
	}
	return f, nil
}

// filter finds a filter the viewer may open; others are not found.
func (m *Module) filter(ctx context.Context, v Viewer, id string) (Filter, error) {
	if !uuidPattern.MatchString(id) {
		return Filter{}, errNotFound
	}
	f, err := scanFilter(m.DB.QueryRow(ctx, `SELECT `+filterColumns+` FROM work_filters f WHERE f.tenant_id=$1 AND f.id::text=$2`, tenantOf(ctx), id))
	if err != nil || !visibleTo(v, f.OwnerID, f.Shares) {
		return Filter{}, errNotFound
	}
	f.Mine = f.OwnerID == v.UserID
	if !f.Mine {
		// Who else it is shared with is the owner's business.
		f.Shares = []Share{}
	}
	m.subscriptionOf(ctx, v, &f)
	return f, nil
}

func (m *Module) subscriptionOf(ctx context.Context, v Viewer, f *Filter) {
	var s Subscription
	if m.DB.QueryRow(ctx, `SELECT every,only_changes,next_at,last_sent_at FROM work_filter_subscriptions WHERE tenant_id=$1 AND filter_id::text=$2 AND user_id=$3`,
		tenantOf(ctx), f.ID, v.UserID).Scan(&s.Every, &s.OnlyChanges, &s.NextAt, &s.LastSentAt) == nil {
		f.Subscription = &s
	}
}

func (m *Module) listFilters(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	rows, err := m.DB.Query(ctx, `SELECT `+filterColumns+` FROM work_filters f WHERE f.tenant_id=$1 AND `+visibleSQL("f")+` ORDER BY lower(f.name) LIMIT 1000`, tenantOf(ctx), v.UserID, groupsOf(v))
	if err != nil {
		fail(w, err, "Filters")
		return
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Filter, error) { return scanFilter(row) })
	if err != nil {
		fail(w, err, "Filters")
		return
	}
	out := []Filter{}
	for _, f := range all {
		if visibleTo(v, f.OwnerID, f.Shares) {
			f.Mine = f.OwnerID == v.UserID
			if !f.Mine {
				f.Shares = []Share{}
			}
			m.subscriptionOf(ctx, v, &f)
			out = append(out, f)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getFilter(w http.ResponseWriter, r *http.Request) {
	f, err := m.filter(r.Context(), m.viewer(r), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	platform.JSON(w, 200, f)
}

func filterInput(in FilterInput) (FilterInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "A filter needs a name")
	}
	if in.Description, err = line(in.Description, 500, "description"); err != nil {
		return in, err
	}
	if _, err := ParseWQL(in.WQL); err != nil {
		return in, refuse(400, "The query does not parse: "+err.Error())
	}
	if in.View != nil {
		in.View.Project = strings.ToUpper(strings.TrimSpace(in.View.Project))
		if !projectKeyPat.MatchString(in.View.Project) || len(in.View.Query) > 4000 {
			return in, refuse(400, "A view names a project's key and its list, up to 4,000 characters")
		}
	}
	if in.Shares, err = checkShares(in.Shares); err != nil {
		return in, err
	}
	return in, nil
}

func (m *Module) createFilter(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in FilterInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := filterInput(in)
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockPerson(ctx, tx, v.UserID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_filters WHERE tenant_id=$1 AND owner_id=$2`, tenantOf(ctx), v.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= maxFilters {
			return refuse(409, fmt.Sprintf("You have %d filters, the most allowed; remove one first", maxFilters))
		}
		shares, _ := json.Marshal(in.Shares)
		if _, err := tx.Exec(ctx, `INSERT INTO work_filters(tenant_id,id,owner_id,owner_name,name,description,wql,shares,view) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			tenantOf(ctx), id, v.UserID, v.Name, in.Name, in.Description, in.WQL, shares, in.View); err != nil {
			if isUnique(err) {
				return refuse(409, "You have a filter with that name")
			}
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.filter.create", in.Name, "success", nil, map[string]any{"shares": len(in.Shares)})
	})
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	f, _ := m.filter(ctx, v, id)
	platform.JSON(w, 201, f)
}

func (m *Module) updateFilter(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	f, err := m.filter(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	if !f.Mine {
		platform.Error(w, 403, "Only the filter's owner changes it")
		return
	}
	var in FilterInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = filterInput(in); err != nil {
		fail(w, err, "Filter")
		return
	}
	shares, _ := json.Marshal(in.Shares)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_filters SET name=$3,description=$4,wql=$5,shares=$6,view=COALESCE($8,view),version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$7`,
			tenantOf(ctx), f.ID, in.Name, in.Description, in.WQL, shares, in.Version, in.View)
		if err != nil {
			if isUnique(err) {
				return refuse(409, "You have a filter with that name")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this filter; reload it and try again")
		}
		// Subscriptions stay: each send checks the subscriber may still
		// open the filter (directly, through a group or everyone) and ends
		// the subscription when they may not.
		return platform.AuditTx(ctx, tx, r, "work.filter.update", in.Name, "success", map[string]any{"name": f.Name, "shares": len(f.Shares)}, map[string]any{"name": in.Name, "shares": len(in.Shares)})
	})
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	f, _ = m.filter(ctx, v, f.ID)
	platform.JSON(w, 200, f)
}

// deleteFilter removes the caller's own saved filter and its
// subscriptions (a saved query, not a document).
func (m *Module) deleteFilter(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	f, err := m.filter(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	if !f.Mine {
		platform.Error(w, 403, "Only the filter's owner removes it")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM work_filter_subscriptions WHERE tenant_id=$1 AND filter_id::text=$2`, tenantOf(ctx), f.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_marks WHERE tenant_id=$1 AND kind='filter' AND item_id::text=$2`, tenantOf(ctx), f.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_filters WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), f.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.filter.delete", f.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	w.WriteHeader(204)
}

// SubscriptionInput subscribes the caller to a filter.
type SubscriptionInput struct {
	Every       string `json:"every"`
	OnlyChanges bool   `json:"onlyChanges"`
}

var everyDuration = map[string]time.Duration{"hour": time.Hour, "day": 24 * time.Hour, "week": 7 * 24 * time.Hour}

func (m *Module) subscribe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	f, err := m.filter(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	var in SubscriptionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	d, ok := everyDuration[in.Every]
	if !ok {
		platform.Error(w, 400, "every is hour, day or week")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockPerson(ctx, tx, v.UserID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_filter_subscriptions WHERE tenant_id=$1 AND user_id=$2 AND filter_id::text<>$3`, tenantOf(ctx), v.UserID, f.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxSubscriptions {
			return refuse(409, fmt.Sprintf("You have %d subscriptions, the most allowed", maxSubscriptions))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_filter_subscriptions(tenant_id,filter_id,user_id,every,only_changes,next_at) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id,filter_id,user_id) DO UPDATE SET every=$4,only_changes=$5,next_at=$6`, tenantOf(ctx), f.ID, v.UserID, in.Every, in.OnlyChanges, m.now().Add(d)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.filter.subscribe", f.Name, "success", nil, map[string]any{"every": in.Every})
	})
	if err != nil {
		fail(w, err, "Subscription")
		return
	}
	f, _ = m.filter(ctx, v, f.ID)
	platform.JSON(w, 200, f)
}

func (m *Module) unsubscribe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	f, err := m.filter(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Filter")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM work_filter_subscriptions WHERE tenant_id=$1 AND filter_id::text=$2 AND user_id=$3`, tenantOf(ctx), f.ID, v.UserID); err != nil {
		fail(w, err, "Subscription")
		return
	}
	platform.Audit(m.DB, r, "work.filter.unsubscribe", f.Name, "success")
	w.WriteHeader(204)
}

// SweepSubscriptions sends the filters people subscribed to that are due:
// each run as the person now, after checking they still may open it.
func (m *Module) SweepSubscriptions(ctx context.Context) {
	type due struct {
		t           int64
		id          int64
		filter      string
		user, every string
		only        bool
		last        int
	}
	rows, err := m.DB.Query(ctx, `SELECT tenant_id,id,filter_id::text,user_id,every,only_changes,last_count FROM work_filter_subscriptions WHERE next_at<=now() ORDER BY next_at LIMIT 100`)
	if err != nil {
		slog.Warn("work: reading subscriptions failed", "error", err)
		return
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.t, &d.id, &d.filter, &d.user, &d.every, &d.only, &d.last) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		tctx := tenant.With(ctx, tenant.ID(d.t))
		next := m.now().Add(everyDuration[d.every])
		count := d.last
		sctx, cancel := context.WithTimeout(tctx, 30*time.Second)
		gone, err := m.sendSubscription(sctx, d.filter, d.user, d.only, &count)
		cancel()
		if err != nil {
			slog.Warn("work: subscription not sent", "error", err)
		}
		if gone {
			// The person left, or may no longer open the filter.
			_, _ = m.DB.Exec(tctx, `DELETE FROM work_filter_subscriptions WHERE tenant_id=$1 AND id=$2`, d.t, d.id)
			continue
		}
		_, _ = m.DB.Exec(tctx, `UPDATE work_filter_subscriptions SET next_at=$3,last_count=$4,last_sent_at=now() WHERE tenant_id=$1 AND id=$2`, d.t, d.id, next, count)
	}
}

// sendSubscription runs a filter as its subscriber, who must still be
// an active member of the tenant (with their tenant role) and able to open
// the filter; gone says they are not, and the subscription ends.
func (m *Module) sendSubscription(ctx context.Context, filterID, userID string, onlyChanges bool, count *int) (gone bool, err error) {
	if m.Inbox == nil && m.Deliver == nil {
		return false, nil
	}
	u, ok := m.principal(ctx, userID)
	if !ok {
		return true, nil
	}
	v := m.viewerOf(ctx, u)
	f, err := m.filter(ctx, v, filterID)
	if err != nil {
		return true, nil
	}
	s, err := m.scopeOf(ctx, nil, v)
	if err != nil {
		return false, err
	}
	c, err := m.run(ctx, s, f.WQL)
	if err != nil {
		return false, nil
	}
	page, err := m.searchPage(ctx, c, 0, 10)
	if err != nil {
		return false, err
	}
	changed := page.Total != *count
	*count = page.Total
	if onlyChanges && !changed {
		return false, nil
	}
	var b strings.Builder
	for _, x := range page.Items {
		fmt.Fprintf(&b, "%s %s\n", x.Key, Cut(x.Summary, 120))
	}
	if page.Total > len(page.Items) {
		fmt.Fprintf(&b, "and %d more\n", page.Total-len(page.Items))
	}
	return false, m.notify(ctx, Notice{UserID: v.UserID, Kind: "filter", Title: Cut(fmt.Sprintf("%s: %d issues", f.Name, page.Total), 200), Body: b.String(), Link: "#Work filters?filter=" + f.ID})
}

// Dashboards.

// Gadget is one panel of a dashboard.
type Gadget struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	FilterID string `json:"filterId"`
	WQL      string `json:"wql"`
	Field    string `json:"field"`
	YField   string `json:"yField"`
	Chart    string `json:"chart"`
	Days     int    `json:"days"`
	BoardID  string `json:"boardId"`
	Limit    int    `json:"limit"`
	// Plugin (plugin/gadget) and Project name a plugin gadget's source.
	Plugin  string `json:"plugin,omitempty"`
	Project string `json:"project,omitempty"`
	// Column is the column of the dashboard's layout it stands in, from 0.
	Column int `json:"column"`
	// Text is a Text gadget's Markdown; Links are a Quick Links gadget's.
	Text  string       `json:"text,omitempty"`
	Links []GadgetLink `json:"links,omitempty"`
}

// GadgetKinds are the gadgets a dashboard may hold.
var GadgetKinds = []string{"stats", "results", "table", "created-resolved", "burndown", "assigned", "activity", "sla", "health", "sprint-health", "days-remaining", "time-in-status", "resolution-time", "workload", "text", "links", "plugin"}

// gadgetFields are the fields statistics and tables group by.
var gadgetFields = map[string]string{
	"status": "s.name", "statusCategory": "s.category", "priority": "i.priority", "type": "t.name", "resolution": "NULLIF(i.resolution,'')",
	"assignee": "NULLIF(i.assignee_name,'')", "size": "NULLIF(i.size,'')",
	"project":  "(SELECT p.key FROM work_projects p WHERE p.tenant_id=i.tenant_id AND p.id=i.project_id)",
	"labels":   "lab",
	"reporter": "NULLIF(i.reporter_name,'')",
	"sprint":   "(SELECT o.name FROM work_sprints o WHERE o.tenant_id=i.tenant_id AND o.id=i.sprint_id)",
}

// Dashboard holds gadgets.
type Dashboard struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Shares      []Share  `json:"shares"`
	Gadgets     []Gadget `json:"gadgets"`
	// Layout is one of DashboardLayouts.
	Layout    string    `json:"layout"`
	OwnerID   string    `json:"ownerId"`
	OwnerName string    `json:"ownerName"`
	Mine      bool      `json:"mine"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// DashboardInput creates or changes a dashboard.
type DashboardInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Shares      []Share  `json:"shares"`
	Gadgets     []Gadget `json:"gadgets"`
	Layout      string   `json:"layout"`
	Version     int      `json:"version"`
}

const dashboardColumns = `d.id::text,d.name,d.description,d.shares,d.gadgets,d.layout,d.owner_id,d.owner_name,d.version,d.updated_at`

func scanDashboard(row pgx.Row) (Dashboard, error) {
	var d Dashboard
	var shares, gadgets []byte
	if err := row.Scan(&d.ID, &d.Name, &d.Description, &shares, &gadgets, &d.Layout, &d.OwnerID, &d.OwnerName, &d.Version, &d.UpdatedAt); err != nil {
		return d, err
	}
	_ = json.Unmarshal(shares, &d.Shares)
	_ = json.Unmarshal(gadgets, &d.Gadgets)
	if d.Shares == nil {
		d.Shares = []Share{}
	}
	if d.Gadgets == nil {
		d.Gadgets = []Gadget{}
	}
	return d, nil
}

func (m *Module) dashboard(ctx context.Context, v Viewer, id string) (Dashboard, error) {
	if !uuidPattern.MatchString(id) {
		return Dashboard{}, errNotFound
	}
	d, err := scanDashboard(m.DB.QueryRow(ctx, `SELECT `+dashboardColumns+` FROM work_dashboards d WHERE d.tenant_id=$1 AND d.id::text=$2`, tenantOf(ctx), id))
	if err != nil || !visibleTo(v, d.OwnerID, d.Shares) {
		return Dashboard{}, errNotFound
	}
	d.Mine = d.OwnerID == v.UserID
	if !d.Mine {
		d.Shares = []Share{}
	}
	return d, nil
}

func (m *Module) listDashboards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	rows, err := m.DB.Query(ctx, `SELECT `+dashboardColumns+` FROM work_dashboards d WHERE d.tenant_id=$1 AND `+visibleSQL("d")+` ORDER BY lower(d.name) LIMIT 1000`, tenantOf(ctx), v.UserID, groupsOf(v))
	if err != nil {
		fail(w, err, "Dashboards")
		return
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Dashboard, error) { return scanDashboard(row) })
	if err != nil {
		fail(w, err, "Dashboards")
		return
	}
	out := []Dashboard{}
	for _, d := range all {
		if visibleTo(v, d.OwnerID, d.Shares) {
			d.Mine = d.OwnerID == v.UserID
			if !d.Mine {
				d.Shares = []Share{}
			}
			out = append(out, d)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getDashboard(w http.ResponseWriter, r *http.Request) {
	d, err := m.dashboard(r.Context(), m.viewer(r), r.PathValue("id"))
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	platform.JSON(w, 200, d)
}

func dashboardInput(in DashboardInput) (DashboardInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "A dashboard needs a name")
	}
	if in.Description, err = line(in.Description, 500, "description"); err != nil {
		return in, err
	}
	if in.Shares, err = checkShares(in.Shares); err != nil {
		return in, err
	}
	if len(in.Gadgets) > maxGadgets {
		return in, refuse(400, fmt.Sprintf("A dashboard holds at most %d gadgets", maxGadgets))
	}
	if _, ok := DashboardLayouts[in.Layout]; !ok {
		return in, refuse(400, "layout is 1, 2, 3, left, right or empty")
	}
	seen := map[string]bool{}
	for i := range in.Gadgets {
		g := &in.Gadgets[i]
		if err := g.checkWords(in.Layout); err != nil {
			return in, err
		}
		if !slices.Contains(GadgetKinds, g.Kind) {
			return in, refuse(400, "A gadget's kind is "+strings.Join(GadgetKinds, ", "))
		}
		if g.ID == "" || seen[g.ID] {
			g.ID = platform.ID()
		}
		seen[g.ID] = true
		if g.Title, err = line(g.Title, 80, "title"); err != nil {
			return in, err
		}
		if g.FilterID != "" && !uuidPattern.MatchString(g.FilterID) {
			return in, refuse(400, "filterId names a saved filter")
		}
		if g.WQL != "" {
			if _, err := ParseWQL(g.WQL); err != nil {
				return in, refuse(400, "A gadget's query does not parse: "+err.Error())
			}
		}
		for _, f := range []string{g.Field, g.YField} {
			if _, ok := gadgetFields[f]; f != "" && !ok {
				return in, refuse(400, "A gadget groups by status, statusCategory, priority, type, resolution, assignee, reporter, size, project, sprint or labels")
			}
		}
		if g.Chart != "" && !slices.Contains([]string{"pie", "donut", "bar", "table", "heat"}, g.Chart) {
			return in, refuse(400, "chart is pie, donut, bar, table or heat")
		}
		if g.Days < 0 || g.Days > 180 {
			return in, refuse(400, "days is 7 to 180")
		}
		if g.Limit < 0 || g.Limit > 50 {
			return in, refuse(400, "limit is 1 to 50")
		}
		if g.BoardID != "" && !uuidPattern.MatchString(g.BoardID) {
			return in, refuse(400, "boardId names a board")
		}
		if g.Kind == "plugin" {
			g.Project = strings.ToUpper(strings.TrimSpace(g.Project))
			if !pluginRef.MatchString(g.Plugin) || !projectKeyPat.MatchString(g.Project) {
				return in, refuse(400, "A plugin gadget names its plugin and gadget (plugin/gadget) and a project key")
			}
		} else {
			g.Plugin, g.Project = "", ""
		}
	}
	if in.Gadgets == nil {
		in.Gadgets = []Gadget{}
	}
	return in, nil
}

func (m *Module) createDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in DashboardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := dashboardInput(in)
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockPerson(ctx, tx, v.UserID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_dashboards WHERE tenant_id=$1 AND owner_id=$2`, tenantOf(ctx), v.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= maxDashboards {
			return refuse(409, fmt.Sprintf("You have %d dashboards, the most allowed; remove one first", maxDashboards))
		}
		shares, _ := json.Marshal(in.Shares)
		gadgets, _ := json.Marshal(in.Gadgets)
		if _, err := tx.Exec(ctx, `INSERT INTO work_dashboards(tenant_id,id,owner_id,owner_name,name,description,shares,gadgets,layout) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			tenantOf(ctx), id, v.UserID, v.Name, in.Name, in.Description, shares, gadgets, in.Layout); err != nil {
			if isUnique(err) {
				return refuse(409, "You have a dashboard with that name")
			}
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.dashboard.create", in.Name, "success", nil, map[string]any{"gadgets": len(in.Gadgets), "shares": len(in.Shares)})
	})
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	d, _ := m.dashboard(ctx, v, id)
	platform.JSON(w, 201, d)
}

func (m *Module) updateDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	d, err := m.dashboard(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	if !d.Mine {
		platform.Error(w, 403, "Only the dashboard's owner changes it")
		return
	}
	var in DashboardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = dashboardInput(in); err != nil {
		fail(w, err, "Dashboard")
		return
	}
	shares, _ := json.Marshal(in.Shares)
	gadgets, _ := json.Marshal(in.Gadgets)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_dashboards SET name=$3,description=$4,shares=$5,gadgets=$6,layout=$8,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$7`,
			tenantOf(ctx), d.ID, in.Name, in.Description, shares, gadgets, in.Version, in.Layout)
		if err != nil {
			if isUnique(err) {
				return refuse(409, "You have a dashboard with that name")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this dashboard; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.dashboard.update", in.Name, "success", map[string]any{"gadgets": len(d.Gadgets)}, map[string]any{"gadgets": len(in.Gadgets), "shares": len(in.Shares)})
	})
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	d, _ = m.dashboard(ctx, v, d.ID)
	platform.JSON(w, 200, d)
}

func (m *Module) deleteDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	d, err := m.dashboard(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	if !d.Mine {
		platform.Error(w, 403, "Only the dashboard's owner removes it")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM work_marks WHERE tenant_id=$1 AND kind='dashboard' AND item_id::text=$2`, tenantOf(ctx), d.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_dashboards WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), d.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.dashboard.delete", d.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	w.WriteHeader(204)
}

// GadgetData is what a gadget shows, computed for the viewer.
type GadgetData struct {
	Kind       string         `json:"kind"`
	Total      int            `json:"total"`
	Categories []string       `json:"categories"`
	Bars       []ReportBars   `json:"bars"`
	Series     []ReportSeries `json:"series"`
	Items      []IssueRow     `json:"items"`
	Rows       []string       `json:"rows"`
	Cells      [][]float64    `json:"cells"`
	Activity   []Activity     `json:"activity"`
	Assets     []AssetHealth  `json:"assets"`
	Report     *Report        `json:"report,omitempty"`
	// Sprints are the board's active ones, for the gadgets about them.
	Sprints []SprintHealth `json:"sprints"`
	Note    string         `json:"note"`
	// Caveat explains how to read the numbers shown with it.
	Caveat string `json:"caveat"`
}

// Activity is a recent change to an issue.
type Activity struct {
	Key       string    `json:"key"`
	Summary   string    `json:"summary"`
	Field     string    `json:"field"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	ActorName string    `json:"actorName"`
	At        time.Time `json:"at"`
}

// AssetHealth is an asset the issues name, as the viewer may read it.
type AssetHealth struct {
	AssetState
	Open int `json:"open"`
}

// activityFields are the changes the activity stream shows; custom field
// values, which may be restricted, are left out.
var activityFields = []string{"created", "status", "assignee", "priority", "summary", "resolution", "sprint", "trash", "restored"}

func (m *Module) gadget(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	d, err := m.dashboard(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	i := slices.IndexFunc(d.Gadgets, func(g Gadget) bool { return g.ID == r.PathValue("gadget") })
	if i < 0 {
		platform.Error(w, 404, "Gadget not found")
		return
	}
	if err := m.allow(ctx, v.UserID, "gadget", 240); err != nil {
		fail(w, err, "Gadget")
		return
	}
	g := d.Gadgets[i]
	out := GadgetData{Kind: g.Kind, Categories: []string{}, Bars: []ReportBars{}, Series: []ReportSeries{}, Items: []IssueRow{}, Rows: []string{}, Cells: [][]float64{}, Activity: []Activity{}, Assets: []AssetHealth{}, Sprints: []SprintHealth{}}
	if g.Kind == "plugin" {
		// Drawn by the plugin through pluginGadget.
		out.Note = "Drawn by a plugin."
		platform.JSON(w, 200, out)
		return
	}
	if g.isWords() {
		platform.JSON(w, 200, out)
		return
	}
	// The gadget's issues: its saved filter (when the viewer may open it),
	// its own query, or for Assigned to Me the viewer's open work.
	wql := g.WQL
	if g.FilterID != "" {
		f, err := m.filter(ctx, v, g.FilterID)
		if err != nil {
			out.Note = "This gadget's filter is not available to you."
			platform.JSON(w, 200, out)
			return
		}
		wql = f.WQL
	}
	if g.Kind == "assigned" {
		wql = "assignee = currentUser() AND statusCategory != Done ORDER BY priority, updated DESC"
	}
	s, err := m.scopeOf(ctx, r, v)
	if err != nil {
		fail(w, err, "Gadget")
		return
	}
	c, err := m.run(ctx, s, wql)
	if err != nil {
		failWQL(w, err)
		return
	}
	err = m.readQuery(ctx, func(q querier) error {
		return m.gadgetData(ctx, q, r, v, c, g, &out)
	})
	if err != nil {
		fail(w, err, "Gadget")
		return
	}
	platform.JSON(w, 200, out)
}

// gadgetData computes a gadget inside a read-only transaction.
func (m *Module) gadgetData(ctx context.Context, q querier, r *http.Request, v Viewer, c compiled, g Gadget, out *GadgetData) error {
	var err error
	switch g.Kind {
	case "results", "assigned":
		limit := g.Limit
		if limit == 0 {
			limit = 10
		}
		page, err := m.pageOf(ctx, q, c, 0, limit)
		if err != nil {
			return err
		}
		out.Items, out.Total = page.Items, page.Total
	case "stats", "table":
		err = m.gadgetCounts(ctx, q, c, g, out)
	case "created-resolved":
		err = m.gadgetCreated(ctx, q, c, g, out)
	case "sla":
		err = m.gadgetDue(ctx, q, c, out)
	case "activity":
		err = m.gadgetActivity(ctx, q, c, out)
	case "health":
		err = m.gadgetHealth(ctx, q, r, c, out)
	case "sprint-health", "days-remaining":
		err = m.gadgetSprints(ctx, q, v, g, out)
	case "time-in-status":
		err = m.gadgetTimes(ctx, q, c, g, out)
	case "resolution-time":
		err = m.gadgetResolution(ctx, q, c, g, out)
	case "workload":
		err = m.gadgetWorkload(ctx, q, c, out)
	case "burndown":
		if g.BoardID == "" {
			out.Note = "Choose a board for this gadget."
			break
		}
		var rep Report
		if m.API == nil || m.read(ctx, r, "/api/work/boards/"+url.PathEscape(g.BoardID)+"/reports/burndown", &rep) != nil {
			out.Note = "This gadget's board is not available to you."
			break
		}
		out.Report = &rep
	}
	return err
}

// fromIssues is the FROM and WHERE of a compiled query, with labels
// unnested when a gadget groups by them.
func fromIssues(c compiled, labels bool) string {
	from := rowJoins
	if labels {
		from += ` CROSS JOIN LATERAL unnest(CASE WHEN cardinality(i.labels)=0 THEN ARRAY[NULL::text] ELSE i.labels END) lab`
	}
	return from + ` WHERE ` + c.where
}

func (m *Module) gadgetCounts(ctx context.Context, q querier, c compiled, g Gadget, out *GadgetData) error {
	field := g.Field
	if field == "" {
		field = "status"
	}
	x := gadgetFields[field]
	// The total is every matching issue, not only the groups shown; an
	// issue with several labels counts once in it and once per label in
	// the groups.
	if err := q.QueryRow(ctx, `SELECT count(*)`+fromIssues(c, false), c.args...).Scan(&out.Total); err != nil {
		return err
	}
	if field == "labels" || g.YField == "labels" {
		out.Caveat = "An issue with several labels counts once under each label, so the groups add up to more than the total."
	}
	if g.Kind == "stats" || g.YField == "" {
		rows, err := q.Query(ctx, `SELECT COALESCE(`+x+`,'(none)'),count(*)`+fromIssues(c, field == "labels")+` GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 50`, c.args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		bars := ReportBars{Label: "Issues", Values: []float64{}}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				return err
			}
			out.Categories = append(out.Categories, k)
			bars.Values = append(bars.Values, float64(n))
		}
		out.Bars = []ReportBars{bars}
		return rows.Err()
	}
	y := gadgetFields[g.YField]
	if field == "labels" && g.YField == "labels" {
		return refuse(400, "Group a table by two different fields")
	}
	rows, err := q.Query(ctx, `SELECT COALESCE(`+x+`,'(none)'),COALESCE(`+y+`,'(none)'),count(*)`+fromIssues(c, field == "labels" || g.YField == "labels")+` GROUP BY 1,2 ORDER BY 1,2 LIMIT 2500`, c.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	col, row := map[string]int{}, map[string]int{}
	type cell struct {
		r, c int
		n    float64
	}
	var cells []cell
	for rows.Next() {
		var a, b string
		var n int
		if err := rows.Scan(&a, &b, &n); err != nil {
			return err
		}
		if _, ok := row[a]; !ok && len(row) < 50 {
			row[a] = len(out.Rows)
			out.Rows = append(out.Rows, a)
		}
		if _, ok := col[b]; !ok && len(col) < 50 {
			col[b] = len(out.Categories)
			out.Categories = append(out.Categories, b)
		}
		ri, rok := row[a]
		ci, cok := col[b]
		if rok && cok {
			cells = append(cells, cell{ri, ci, float64(n)})
		}
	}
	out.Cells = make([][]float64, len(out.Rows))
	for i := range out.Cells {
		out.Cells[i] = make([]float64, len(out.Categories))
	}
	for _, x := range cells {
		out.Cells[x.r][x.c] = x.n
	}
	return rows.Err()
}

func (m *Module) gadgetCreated(ctx context.Context, q querier, c compiled, g Gadget, out *GadgetData) error {
	days := g.Days
	if days < 7 {
		days = 30
	}
	end := m.now()
	start := dayOf(end).AddDate(0, 0, 1-days)
	args := append(append([]any{}, c.args...), start)
	n := len(args)
	rows, err := q.Query(ctx, fmt.Sprintf(`SELECT d,sum(created),sum(resolved) FROM (
 SELECT date_trunc('day',i.created_at AT TIME ZONE 'UTC') d,1 created,0 resolved%[1]s AND i.created_at>=$%[2]d
 UNION ALL SELECT date_trunc('day',i.resolved_at AT TIME ZONE 'UTC'),0,1%[1]s AND i.resolved_at>=$%[2]d) x GROUP BY d ORDER BY d`, fromIssues(c, false), n), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	byDay := map[string][2]float64{}
	for rows.Next() {
		var d time.Time
		var a, b float64
		if err := rows.Scan(&d, &a, &b); err != nil {
			return err
		}
		byDay[d.Format("2006-01-02")] = [2]float64{a, b}
	}
	cs := ReportSeries{Label: "Created", Points: []ReportPoint{}}
	rs := ReportSeries{Label: "Resolved", Points: []ReportPoint{}}
	for _, e := range dayEnds(start, end) {
		v := byDay[e.Format("2006-01-02")]
		cs.Points = append(cs.Points, ReportPoint{e, v[0]})
		rs.Points = append(rs.Points, ReportPoint{e, v[1]})
		out.Total += int(v[0])
	}
	out.Series = []ReportSeries{cs, rs}
	return rows.Err()
}

// gadgetDue counts open issues by their due date: the service levels
// Work keeps before service desk timers arrive.
func (m *Module) gadgetDue(ctx context.Context, q querier, c compiled, out *GadgetData) error {
	var overdue, today, week, later, none int
	if err := q.QueryRow(ctx, `SELECT count(*) FILTER (WHERE i.due_date<current_date),count(*) FILTER (WHERE i.due_date=current_date),
 count(*) FILTER (WHERE i.due_date>current_date AND i.due_date<=current_date+7),count(*) FILTER (WHERE i.due_date>current_date+7),count(*) FILTER (WHERE i.due_date IS NULL)`+
		fromIssues(c, false)+` AND s.category<>'done'`, c.args...).Scan(&overdue, &today, &week, &later, &none); err != nil {
		return err
	}
	out.Categories = []string{"Overdue", "Due Today", "Due This Week", "Due Later", "No Due Date"}
	out.Bars = []ReportBars{{Label: "Open Issues", Values: []float64{float64(overdue), float64(today), float64(week), float64(later), float64(none)}}}
	out.Total = overdue + today + week + later + none
	return nil
}

func (m *Module) gadgetActivity(ctx context.Context, q querier, c compiled, out *GadgetData) error {
	args := append(append([]any{}, c.args...), activityFields)
	rows, err := q.Query(ctx, fmt.Sprintf(`SELECT i.key,i.summary,h.field,h.from_value,h.to_value,h.actor_name,h.at FROM work_history h JOIN work_issues i ON i.id=h.issue_id AND i.tenant_id=h.tenant_id
 JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE h.tenant_id=$1 AND %s AND h.field=ANY($%d) ORDER BY h.at DESC,h.id DESC LIMIT 25`, c.where, len(args)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.Key, &a.Summary, &a.Field, &a.From, &a.To, &a.ActorName, &a.At); err != nil {
			return err
		}
		out.Activity = append(out.Activity, a)
	}
	return rows.Err()
}

// gadgetHealth shows the assets the open issues name, read as the viewer
// through the Inventory API: assets they may not read are left out.
func (m *Module) gadgetHealth(ctx context.Context, q querier, r *http.Request, c compiled, out *GadgetData) error {
	rows, err := q.Query(ctx, `SELECT r.ref,count(DISTINCT i.id) FROM work_refs r JOIN work_issues i ON i.id=r.issue_id AND i.tenant_id=r.tenant_id
 JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE r.tenant_id=$1 AND r.kind='asset' AND `+c.where+` AND s.category<>'done' GROUP BY r.ref ORDER BY 2 DESC LIMIT 50`, c.args...)
	if err != nil {
		return err
	}
	type ref struct {
		id string
		n  int
	}
	var refs []ref
	for rows.Next() {
		var x ref
		if err := rows.Scan(&x.id, &x.n); err != nil {
			rows.Close()
			return err
		}
		refs = append(refs, x)
	}
	rows.Close()
	if m.API == nil {
		out.Note = "Asset health is not available."
		return nil
	}
	for _, x := range refs {
		var a AssetState
		if m.read(ctx, r, "/api/inventory/assets/"+url.PathEscape(x.id), &a) != nil || a.ID == "" {
			continue
		}
		a.Available = true
		out.Assets = append(out.Assets, AssetHealth{AssetState: a, Open: x.n})
	}
	out.Total = len(out.Assets)
	return nil
}
