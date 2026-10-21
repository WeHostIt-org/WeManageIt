package uptime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/kuma"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// importOrder creates what others refer to first.
var importOrder = []string{"tag", "proxy", "notification", "monitor", "maintenance", "page", "incident", "domain"}

type importRun struct {
	m       *Module
	ctx     context.Context
	user    platform.User
	inv     kuma.Inventory
	plan    *kumaPlanned
	in      importRunInput
	out     io.Writer
	results map[string]ImportResult
	// ids are the WeManageIt IDs of items by key: created, updated or
	// already there.
	ids map[string]string
	// created lists monitors made by this run (for history), by Kuma ID.
	created map[string]string
}

func (m *Module) executeImport(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in importRunInput
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid saved import")
	}
	var user platform.User
	if err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1`, jobs.ExecutionID(ctx)).Scan(&user.ID, &user.Username, &user.Role); err != nil {
		return errors.New("The importing administrator is no longer available")
	}
	s, err := m.storedImport(ctx, in.ImportID)
	if err != nil {
		return errors.New("The import was deleted")
	}
	p, err := m.planImport(ctx, user, s)
	if err != nil {
		return err
	}
	run := &importRun{m: m, ctx: ctx, user: user, inv: s.inv, plan: p, in: in, out: out, results: map[string]ImportResult{}, ids: map[string]string{}, created: map[string]string{}}
	// Items already there, or made by an earlier apply, can be referred to.
	for _, it := range p.items {
		if it.ExistingID != "" {
			run.ids[it.Key] = it.ExistingID
		}
	}
	counts := map[string]int{}
	for _, kind := range importOrder {
		items := []*ImportItem{}
		for i := range p.items {
			if p.items[i].Kind == kind {
				items = append(items, &p.items[i])
			}
		}
		if kind == "monitor" {
			run.sortMonitors(items)
		}
		for _, it := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			r := run.one(it)
			run.results[it.Key] = r
			counts[r.Status]++
			if r.ID != "" {
				run.ids[it.Key] = r.ID
			}
			run.report(it, r)
		}
	}
	if in.History {
		run.history()
	}
	merged := s.results
	for k, r := range run.results {
		merged[k] = r
	}
	b, _ := json.Marshal(merged)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE uptime_imports SET results=$2,applied_at=now() WHERE id=$1`, in.ImportID, b)
	fmt.Fprintf(out, "\nCreated %d, updated %d, skipped %d, needs attention %d, failed %d.\n", counts["created"], counts["updated"], counts["skipped"], counts["attention"], counts["failed"])
	if counts["failed"] > 0 {
		return fmt.Errorf("%d item(s) could not be imported; the rest were", counts["failed"])
	}
	return nil
}

func (r *importRun) report(it *ImportItem, res ImportResult) {
	line := map[string]string{"created": "✓ Created", "updated": "↻ Updated", "skipped": "– Skipped", "attention": "! Needs attention:", "failed": "✗ Failed:"}[res.Status]
	fmt.Fprintf(r.out, "%s %s %s", line, it.Kind, it.Name)
	if res.Message != "" {
		sep := ". "
		if res.Status == "skipped" {
			sep = ": "
		}
		fmt.Fprintf(r.out, "%s%s", sep, res.Message)
	}
	fmt.Fprintln(r.out)
}

// sortMonitors puts groups before their children.
func (r *importRun) sortMonitors(items []*ImportItem) {
	depth := func(it *ImportItem) int {
		d := 0
		km := r.plan.monitors[it.Key]
		for parent := km.Parent; parent != "" && d < 50; d++ {
			parent = r.plan.monitors["monitor:"+parent].Parent
		}
		if km.Input.Type == TypeGroup {
			return d
		}
		return 100 + d
	}
	sort.SliceStable(items, func(i, j int) bool { return depth(items[i]) < depth(items[j]) })
}

// one applies an item's chosen action.
func (r *importRun) one(it *ImportItem) ImportResult {
	if it.Status == "attention" {
		return ImportResult{Status: "attention", Message: strings.Join(it.Reasons, " ")}
	}
	action := it.Action
	if a, ok := r.in.Actions[it.Key]; ok && slices.Contains(it.Actions, a) {
		action = a
	}
	if action == "skip" {
		msg := "not chosen"
		if it.ExistingID != "" {
			msg = "already in WeManageIt"
		}
		return ImportResult{Status: "skipped", Message: msg, ID: it.ExistingID}
	}
	id, notes, err := r.apply(it, action == "update")
	if err != nil {
		return ImportResult{Status: "failed", Message: err.Error()}
	}
	status := "created"
	if action == "update" {
		status = "updated"
	}
	return ImportResult{Status: status, Message: strings.Join(notes, " "), ID: id}
}

// ref resolves a Kuma reference to the WeManageIt ID made or found for it.
func (r *importRun) ref(key string) string { return r.ids[key] }

func (r *importRun) version(table, id string) int {
	var v int
	_ = r.m.DB.QueryRow(r.ctx, `SELECT version FROM `+table+` WHERE id::text=$1`, id).Scan(&v)
	return v
}

func (r *importRun) apply(it *ImportItem, update bool) (string, []string, error) {
	notes := []string{}
	var saved struct {
		ID string `json:"id"`
	}
	call := func(method, path string, body any) error {
		return r.m.call(r.ctx, r.user, method, path, body, &saved)
	}
	write := func(base string, body any) error {
		if update {
			return call("PUT", base+"/"+it.ExistingID, body)
		}
		return call("POST", base, body)
	}
	switch it.Kind {
	case "tag":
		color := it.Detail
		if err := write("/api/uptime/tags", map[string]string{"name": it.Name, "color": color}); err != nil {
			return "", nil, err
		}
	case "proxy":
		px := r.plan.proxies[it.Key]
		if update {
			px.Version = r.version("uptime_proxies", it.ExistingID)
		}
		if err := write("/api/uptime/proxies", px); err != nil {
			return "", nil, err
		}
	case "notification":
		a := r.plan.alerters[it.Key]
		if update {
			a.Version = r.version("alerters", it.ExistingID)
		}
		if err := write("/api/alerters", a); err != nil {
			return "", nil, err
		}
	case "monitor":
		return r.monitor(it, update)
	case "maintenance":
		w := r.plan.windows[it.Key]
		w.MonitorIDs, notes = r.windowMonitors(it.Key)
		if update {
			w.Version = r.version("uptime_maintenance", it.ExistingID)
		}
		if err := write("/api/uptime/maintenance", w); err != nil {
			return "", nil, err
		}
	case "page":
		in := r.plan.pages[it.Key]
		in.Groups, notes = r.pageGroups(strings.TrimPrefix(it.Key, "page:"))
		if update {
			in.Version = r.version("uptime_pages", it.ExistingID)
		}
		err := write("/api/uptime/pages", in)
		if err != nil && in.CSS != "" {
			cssErr := err
			in.CSS = ""
			if err = write("/api/uptime/pages", in); err == nil {
				notes = append(notes, "Its CSS was refused ("+cssErr.Error()+") and left out.")
			}
		}
		if err != nil {
			return "", nil, err
		}
	case "incident":
		page := r.ref("page:" + strings.TrimPrefix(it.Key, "incident:"))
		if page == "" {
			return "", nil, errors.New("its status page was not imported")
		}
		in := r.plan.incidents[it.Key]
		in.PageIDs = []string{page}
		if err := call("POST", "/api/uptime/incidents", in); err != nil {
			return "", nil, err
		}
	case "domain":
		slug := ""
		for _, sp := range r.inv.StatusPages {
			for _, d := range sp.Domains {
				if strings.EqualFold(d, it.Name) || "domain:"+strings.ToLower(d) == it.Key {
					slug = strings.ToLower(sp.Config.Str("slug"))
				}
			}
		}
		page := r.ref("page:" + slug)
		if page == "" {
			return "", nil, errors.New("its status page was not imported")
		}
		if err := call("POST", "/api/uptime/pages/"+page+"/domains", map[string]string{"hostname": it.Name}); err != nil {
			return "", nil, err
		}
		notes = append(notes, "Pending until its DNS is checked.")
	default:
		return "", nil, errors.New("unknown item")
	}
	id := saved.ID
	if update && id == "" {
		id = it.ExistingID
	}
	return id, notes, nil
}

func (r *importRun) monitor(it *ImportItem, update bool) (string, []string, error) {
	km := r.plan.monitors[it.Key]
	in := km.Input
	notes := []string{}
	if km.Parent != "" {
		if id := r.ref("monitor:" + km.Parent); id != "" {
			in.ParentID = &id
		} else {
			notes = append(notes, "Its group was not imported; it is at the top level.")
		}
	}
	if km.Proxy != "" {
		if id := r.ref("proxy:" + km.Proxy); id != "" {
			in.ProxyID = &id
		} else {
			notes = append(notes, "Its proxy was not imported; it connects directly.")
		}
	}
	in.Alerters = []string{}
	for _, n := range km.Notifications {
		if id := r.ref("notification:" + n); id != "" {
			in.Alerters = append(in.Alerters, id)
		} else {
			name := n
			for _, o := range r.inv.Notifications {
				if o.ID() == n {
					name = o.Str("name")
				}
			}
			notes = append(notes, "Its notification "+name+" was not imported.")
		}
	}
	in.Tags = []Tagged{}
	for _, t := range km.Tags {
		if id := r.ref("tag:" + strings.ToLower(strings.TrimSpace(t.Name))); id != "" {
			in.Tags = append(in.Tags, Tagged{ID: id, Value: t.Value})
		}
	}
	if r.in.Paused && !update {
		paused := false
		in.Active = &paused
	}
	var saved Monitor
	var err error
	if update {
		in.Version = r.version("uptime_monitors", it.ExistingID)
		err = r.m.call(r.ctx, r.user, "PUT", "/api/uptime/monitors/"+it.ExistingID, in, &saved)
	} else {
		err = r.m.call(r.ctx, r.user, "POST", "/api/uptime/monitors", in, &saved)
	}
	if err != nil {
		return "", nil, err
	}
	if km.PushToken != "" && in.Type == TypePush && len(km.PushToken) < minKumaPushToken {
		// Kuma lets people pick short tokens; WeManageIt's are 32
		// characters. A short one could be guessed, so it is not kept.
		notes = append(notes, fmt.Sprintf("Kuma's push token is shorter than %d characters, so a new one was made: rotate it to see it, and update the service that pushes.", minKumaPushToken))
	} else if km.PushToken != "" && in.Type == TypePush {
		tag, err := r.m.DB.Exec(r.ctx, `UPDATE uptime_monitors SET push_token_digest=$2 WHERE id=$1 AND NOT EXISTS(SELECT 1 FROM uptime_monitors WHERE push_token_digest=$2 AND id<>$1)`,
			saved.ID, tokenDigest(km.PushToken))
		if err != nil || tag.RowsAffected() == 0 {
			notes = append(notes, "Kuma's push token is used by another monitor; a new token was made (rotate it to see it).")
		} else {
			notes = append(notes, "Kuma's push token is kept.")
		}
		r.m.sched.reload(saved.ID)
	}
	if !update {
		r.created[strings.TrimPrefix(it.Key, "monitor:")] = saved.ID
	}
	return saved.ID, notes, nil
}

// pageMonitors lists the Kuma monitor IDs on a Kuma status page.
func (r *importRun) pageMonitors(kumaPageID string) []string {
	out := []string{}
	for _, sp := range r.inv.StatusPages {
		if sp.Config.ID() != kumaPageID {
			continue
		}
		for _, g := range sp.Groups {
			for _, m := range g.Monitors {
				out = append(out, m.ID)
			}
		}
	}
	return out
}

func (r *importRun) windowMonitors(key string) ([]string, []string) {
	notes := []string{}
	var o kuma.Object
	for _, w := range r.inv.Maintenance {
		if "maintenance:"+w.ID() == key {
			o = w
		}
	}
	var monitors, pages []string
	o.JSON(&monitors, "monitors")
	o.JSON(&pages, "statusPages")
	for _, p := range pages {
		monitors = append(monitors, r.pageMonitors(p)...)
	}
	ids := []string{}
	missing := 0
	for _, k := range monitors {
		id := r.ref("monitor:" + k)
		if id == "" {
			missing++
			continue
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if missing > 0 {
		notes = append(notes, fmt.Sprintf("%d of its monitors were not imported.", missing))
	}
	return ids, notes
}

func (r *importRun) pageGroups(slug string) ([]PageGroup, []string) {
	notes := []string{}
	groups := []PageGroup{}
	for _, sp := range r.inv.StatusPages {
		if !strings.EqualFold(sp.Config.Str("slug"), slug) {
			continue
		}
		missing := 0
		for _, g := range sp.Groups {
			pg := PageGroup{Name: g.Name, Monitors: []PageMonitor{}}
			seen := map[string]bool{}
			for _, gm := range g.Monitors {
				id := r.ref("monitor:" + gm.ID)
				if id == "" {
					missing++
					continue
				}
				if seen[id] {
					continue
				}
				seen[id] = true
				pg.Monitors = append(pg.Monitors, PageMonitor{MonitorID: id, ShowURL: gm.SendURL})
			}
			groups = append(groups, pg)
		}
		if missing > 0 {
			notes = append(notes, fmt.Sprintf("%d of its monitors were not imported and are left out.", missing))
		}
	}
	return groups, notes
}

// history writes the beats of monitors this run created: raw beats within
// the retention period, and minute, hour and day statistics from all of
// them.
func (r *importRun) history() {
	if len(r.inv.Beats) == 0 {
		fmt.Fprintln(r.out, "No history was read from Kuma.")
		return
	}
	retention := 14
	_ = r.m.DB.QueryRow(r.ctx, `SELECT retention_days FROM uptime_settings WHERE id=1`).Scan(&retention)
	now := r.m.now()
	keepBeats := now.AddDate(0, 0, -retention)
	keepMinutes := now.Add(-26 * time.Hour)
	total := 0
	for kumaID, id := range r.created {
		beats := r.inv.Beats[kumaID]
		if len(beats) == 0 {
			continue
		}
		rows := []beatRow{}
		stats := map[statKey]*statDelta{}
		for _, b := range beats {
			if b.Status < Down || b.Status > Maintenance || b.Time.After(now) {
				continue
			}
			row := beatRow{monitor: id, at: b.Time, status: b.Status, latency: b.Ping, message: b.Msg, vantage: "kuma", important: b.Important}
			if b.Time.After(keepBeats) {
				rows = append(rows, row)
			}
			for k, d := range beatStats(row) {
				if k.period == 'm' && k.bucket.Before(keepMinutes) {
					continue
				}
				mergeStat(stats, k, d)
			}
		}
		if err := r.m.sched.write(r.ctx, rows, map[string]stateRow{}, stats); err != nil {
			fmt.Fprintf(r.out, "✗ History of monitor %s: %v\n", id, err)
			continue
		}
		total += len(rows)
		key := "monitor:" + kumaID
		if res, ok := r.results[key]; ok {
			res.Message = strings.TrimSpace(res.Message + fmt.Sprintf(" %d beats of history imported.", len(beats)))
			r.results[key] = res
		}
	}
	fmt.Fprintf(r.out, "Imported history: %d beats kept as checks, all of them in the statistics.\n", total)
}
