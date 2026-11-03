package costs

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/costs/summary", m.getSummary)
	mux.HandleFunc("GET /api/costs/breakdown", m.getBreakdown)
	mux.HandleFunc("GET /api/costs/trend", m.getTrend)
	mux.HandleFunc("GET /api/costs/servers/{id}", m.getServer)
	mux.HandleFunc("GET /api/costs/stacks/{id}", m.getStack)
	mux.HandleFunc("GET /api/costs/options", m.getOptions)
	mux.HandleFunc("GET /api/costs/lines", m.getLines)
	mux.HandleFunc("GET /api/costs/budgets", m.listBudgets)
	mux.HandleFunc("POST /api/costs/budgets", m.saveBudget)
	mux.HandleFunc("PUT /api/costs/budgets/{id}", m.saveBudget)
	mux.HandleFunc("POST /api/costs/budgets/{id}/archive", m.archiveBudget)
	mux.HandleFunc("GET /api/costs/manual", m.listManual)
	mux.HandleFunc("POST /api/costs/manual", m.saveManual)
	mux.HandleFunc("PUT /api/costs/manual/{id}", m.saveManual)
	mux.HandleFunc("POST /api/costs/manual/{id}/end", m.endManual)
	mux.HandleFunc("POST /api/costs/assignments", m.assign)
	mux.HandleFunc("POST /api/costs/sources/{id}/refresh", m.refreshSource)
	mux.HandleFunc("GET /api/costs/settings", m.getSettings)
	mux.HandleFunc("PUT /api/costs/settings", m.saveSettings)
}

var errManage = errors.New("This needs the Manage Costs right")

// full reports whether the request may see every cost: administrators and
// holders of Manage Costs.
func (m *Module) full(r *http.Request) *viewer {
	v := m.viewerOf(r)
	if !v.full && m.HasRight != nil {
		v.full = m.HasRight(r.Context(), v.user, "costs.manage")
	}
	return v
}

func (m *Module) prepare(w http.ResponseWriter, r *http.Request) (*viewer, Settings, time.Time, bool) {
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Cost settings")
		return nil, s, time.Time{}, false
	}
	month, err := parseMonth(r.URL.Query().Get("month"), m.now())
	if err != nil {
		platform.Error(w, 400, "Month is YYYY-MM")
		return nil, s, month, false
	}
	return m.full(r), s, month, true
}

func (m *Module) getSummary(w http.ResponseWriter, r *http.Request) {
	v, s, month, ok := m.prepare(w, r)
	if !ok {
		return
	}
	out, err := m.summary(r.Context(), v, month, s)
	if err != nil {
		platform.Error(w, 500, "Could not read costs")
		return
	}
	platform.JSON(w, 200, out)
}

// Breakdown is one dimension of a month.
type Breakdown struct {
	By         string `json:"by"`
	Month      string `json:"month"`
	Currency   string `json:"currency"`
	Rows       []Row  `json:"rows"`
	Restricted bool   `json:"restricted"`
}

func (m *Module) getBreakdown(w http.ResponseWriter, r *http.Request) {
	v, s, month, ok := m.prepare(w, r)
	if !ok {
		return
	}
	by := r.URL.Query().Get("by")
	if by == "" {
		by = "server"
	}
	rows, err := m.breakdown(r.Context(), v, by, month, s)
	if errors.Is(err, errBadDimension) {
		platform.Error(w, 400, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read costs")
		return
	}
	platform.JSON(w, 200, Breakdown{By: by, Month: monthLabel(month), Currency: s.Currency, Rows: rows, Restricted: v.limits})
}

func (m *Module) getTrend(w http.ResponseWriter, r *http.Request) {
	v, s, _, ok := m.prepare(w, r)
	if !ok {
		return
	}
	months, _ := strconv.Atoi(r.URL.Query().Get("months"))
	if months < 1 || months > 25 {
		months = 13
	}
	by := r.URL.Query().Get("by")
	if by == "" {
		by = "provider"
	}
	out, err := m.trend(r.Context(), v, months, by, nil, s)
	if errors.Is(err, errBadDimension) {
		platform.Error(w, 400, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read costs")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getServer(w http.ResponseWriter, r *http.Request) {
	v, s, month, ok := m.prepare(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !uuidText.MatchString(id) || !v.server(id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	out, err := m.serverCost(r.Context(), v, id, month, s)
	if err != nil {
		platform.Error(w, 500, "Could not read costs")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getStack(w http.ResponseWriter, r *http.Request) {
	v, s, month, ok := m.prepare(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var server, name string
	err := m.DB.QueryRow(r.Context(), `SELECT environment_id::text,name FROM stacks WHERE id::text=$1`, id).Scan(&server, &name)
	if err != nil || !v.server(server) || (!v.full && m.CanRead != nil && !m.CanRead(r.Context(), v.user, "stack", id)) {
		platform.Error(w, 404, "Stack not found")
		return
	}
	out, err := m.stackCost(r.Context(), v, server, name, id, month, s)
	if err != nil {
		platform.Error(w, 500, "Could not read costs")
		return
	}
	platform.JSON(w, 200, out)
}

// Option is something a budget or manual cost can name.
type Option struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
	Label string `json:"label"`
}

// Options are what the Cost page's dialogs offer, as the person may see.
type Options struct {
	Currency   string   `json:"currency"`
	Currencies []string `json:"currencies"`
	Options    []Option `json:"options"`
}

func (m *Module) getOptions(w http.ResponseWriter, r *http.Request) {
	v, s, _, ok := m.prepare(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	n, err := m.names(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read Servers")
		return
	}
	out := Options{Currency: s.Currency, Currencies: []string{"EUR"}, Options: []Option{}}
	if rows, err := m.DB.Query(ctx, `SELECT DISTINCT currency FROM cost_rates WHERE currency<>'EUR' ORDER BY currency`); err == nil {
		for rows.Next() {
			var c string
			if rows.Scan(&c) == nil {
				out.Currencies = append(out.Currencies, c)
			}
		}
		rows.Close()
	}
	tags, envs := map[string]bool{}, map[string]bool{}
	for id, sv := range n.servers {
		if !v.server(id) {
			continue
		}
		out.Options = append(out.Options, Option{Kind: "server", Value: id, Label: sv.Name})
		for _, t := range sv.Tags {
			tags[t] = true
		}
		if e := environmentOf(sv.Tags, s.EnvironmentTag); e != "" {
			envs[e] = true
		}
	}
	for key := range n.stacks {
		server, name, _ := strings.Cut(key, "/")
		if v.server(server) {
			out.Options = append(out.Options, Option{Kind: "stack", Value: key, Label: name + " on " + n.server(server)})
		}
	}
	if v.full {
		for t := range tags {
			out.Options = append(out.Options, Option{Kind: "tag", Value: t, Label: t})
		}
		for e := range envs {
			out.Options = append(out.Options, Option{Kind: "environment", Value: e, Label: e})
		}
		srcs, _ := m.sources(ctx)
		provs := map[string]bool{"manual": true}
		for _, sv := range srcs {
			if sv.Kind == "plugin" {
				out.Options = append(out.Options, Option{Kind: "source", Value: sv.ID, Label: sv.Label})
			}
		}
		if rows, err := m.DB.Query(ctx, `SELECT DISTINCT CASE WHEN l.provider<>'' THEN l.provider ELSE s.plugin END FROM cost_lines l JOIN cost_sources s ON s.id=l.source_id`); err == nil {
			for rows.Next() {
				var p string
				if rows.Scan(&p) == nil {
					provs[providerOf(p)] = true
				}
			}
			rows.Close()
		}
		for p := range provs {
			out.Options = append(out.Options, Option{Kind: "provider", Value: p, Label: providerLabel(p)})
		}
		if rows, err := m.DB.Query(ctx, `SELECT key,name FROM inventory_assets WHERE kind='proxmox-node' AND state<>'removed' ORDER BY name`); err == nil {
			for rows.Next() {
				var key, name string
				if rows.Scan(&key, &name) == nil {
					out.Options = append(out.Options, Option{Kind: "proxmox-node", Value: strings.TrimPrefix(key, "proxmox-node:"), Label: name})
				}
			}
			rows.Close()
		}
	}
	platform.JSON(w, 200, out)
}

// Line is a stored cost line, for export.
type Line struct {
	Source      string `json:"source"`
	Month       string `json:"month"`
	Kind        string `json:"kind"`
	Origin      string `json:"origin"`
	Provider    string `json:"provider"`
	Ref         string `json:"ref"`
	Service     string `json:"service"`
	Description string `json:"description"`
	Amount      Money  `json:"amount"`
	Superseded  bool   `json:"superseded"`
	ServerID    string `json:"serverId"`
	Server      string `json:"server"`
	Attributed  string `json:"attributed"`
	Invoice     string `json:"invoice"`
}

func (m *Module) getLines(w http.ResponseWriter, r *http.Request) {
	v, _, month, ok := m.prepare(w, r)
	if !ok {
		return
	}
	if !v.full {
		platform.Error(w, 403, errManage.Error())
		return
	}
	ctx := r.Context()
	n, _ := m.names(ctx)
	rows, err := m.DB.Query(ctx, `SELECT s.label,to_char(l.month,'YYYY-MM'),l.kind,l.origin,l.provider,l.ref_kind,l.ref_id,l.service,l.description,l.amount::text,l.currency,l.superseded,
 COALESCE(l.server_id::text,''),l.attributed,l.invoice FROM cost_lines l JOIN cost_sources s ON s.id=l.source_id WHERE l.month=$1 ORDER BY s.label,l.service,l.description LIMIT 50000`, month)
	if err != nil {
		platform.Error(w, 500, "Could not read cost lines")
		return
	}
	defer rows.Close()
	out := []Line{}
	for rows.Next() {
		var l Line
		var refKind, refID, amount string
		if err := rows.Scan(&l.Source, &l.Month, &l.Kind, &l.Origin, &l.Provider, &refKind, &refID, &l.Service, &l.Description, &amount, &l.Amount.Currency, &l.Superseded, &l.ServerID, &l.Attributed, &l.Invoice); err != nil {
			platform.Error(w, 500, "Could not read cost lines")
			return
		}
		a, _ := parseMicros(amount)
		l.Amount.Amount = decimal(a)
		if refKind != "" {
			l.Ref = refKind + "/" + refID
		}
		l.Server = n.server(l.ServerID)
		out = append(out, l)
	}
	if r.URL.Query().Get("format") != "csv" {
		platform.JSON(w, 200, out)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="costs-`+monthLabel(month)+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Source", "Month", "Kind", "Origin", "Provider", "Resource", "Service", "Description", "Amount", "Currency", "Superseded", "Server", "Attributed", "Invoice"})
	for _, l := range out {
		_ = cw.Write(safeCells(l.Source, l.Month, l.Kind, l.Origin, l.Provider, l.Ref, l.Service, l.Description, l.Amount.Amount, l.Amount.Currency,
			strconv.FormatBool(l.Superseded), l.Server, l.Attributed, l.Invoice))
	}
	cw.Flush()
}

// safeCells keeps text a spreadsheet would run as a formula from being
// one.
func safeCells(cells ...string) []string {
	for i, c := range cells {
		if c != "" && strings.ContainsRune("=+-@\t\r", rune(c[0])) {
			if _, err := strconv.ParseFloat(c, 64); err != nil {
				cells[i] = "'" + c
			}
		}
	}
	return cells
}

// BudgetList is the budgets a person may see, with this month's state.
type BudgetList struct {
	Budgets   []BudgetState `json:"budgets"`
	Archived  []Budget      `json:"archived"`
	CanManage bool          `json:"canManage"`
}

func (m *Module) listBudgets(w http.ResponseWriter, r *http.Request) {
	v := m.full(r)
	states, err := m.budgetsFor(r.Context(), v, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read budgets")
		return
	}
	out := BudgetList{Budgets: states, Archived: []Budget{}, CanManage: v.full}
	if v.full {
		all, err := m.budgets(r.Context(), true)
		if err == nil {
			for _, b := range all {
				if b.ArchivedAt != nil {
					out.Archived = append(out.Archived, b)
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return false
	}
	return true
}

func (m *Module) changed(ctx context.Context) {
	cache.clear()
	m.publish(ctx)
}

func (m *Module) saveBudget(w http.ResponseWriter, r *http.Request) {
	var b Budget
	if !m.decode(w, r, &b) {
		return
	}
	if err := b.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	u := platform.CurrentUser(r)
	if id == "" {
		b.ID, b.Version = platform.ID(), 1
		if _, err := m.DB.Exec(ctx, `INSERT INTO cost_budgets(id,name,scope_kind,scope,amount,currency,warn_at,alert_at,on_forecast,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			b.ID, b.Name, b.ScopeKind, b.Scope, b.Amount.Amount, b.Amount.Currency, b.WarnAt, b.AlertAt, b.OnForecast, b.Enabled, u.ID); err != nil {
			platform.Error(w, 500, "Could not save the budget")
			return
		}
		audit(m, r, "cost.budget.create", b.ID)
	} else {
		tag, err := m.DB.Exec(ctx, `UPDATE cost_budgets SET name=$2,scope_kind=$3,scope=$4,amount=$5,currency=$6,warn_at=$7,alert_at=$8,on_forecast=$9,enabled=$10,version=version+1,updated_at=now()
WHERE id::text=$1 AND version=$11 AND archived_at IS NULL`, id, b.Name, b.ScopeKind, b.Scope, b.Amount.Amount, b.Amount.Currency, b.WarnAt, b.AlertAt, b.OnForecast, b.Enabled, b.Version)
		if err != nil {
			platform.Error(w, 500, "Could not save the budget")
			return
		}
		if tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The budget changed or was archived; reload it")
			return
		}
		b.ID = id
		b.Version++
		audit(m, r, "cost.budget.update", id)
	}
	m.changed(ctx)
	m.background(func() { m.checkBudgets(context.WithoutCancel(ctx)) })
	platform.JSON(w, 200, b)
}

func (m *Module) archiveBudget(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	tag, err := m.DB.Exec(ctx, `UPDATE cost_budgets SET archived_at=now(),enabled=false,version=version+1 WHERE id::text=$1 AND archived_at IS NULL`, id)
	if err != nil {
		platform.Error(w, 500, "Could not archive the budget")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Budget not found")
		return
	}
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "cost_budget:"+id+":"+monthLabel(monthStart(m.now())), "The budget was archived")
	}
	audit(m, r, "cost.budget.archive", id)
	m.changed(ctx)
	platform.JSON(w, 200, map[string]string{"id": id})
}

// Manual is a manual cost as the API shows it.
type Manual struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Category   string     `json:"category"`
	TargetKind string     `json:"targetKind"`
	Target     string     `json:"target"`
	TargetName string     `json:"targetName"`
	Amount     Money      `json:"amount"`
	Cadence    string     `json:"cadence"`
	Starts     string     `json:"starts"`
	Ends       *string    `json:"ends"`
	Split      string     `json:"split"`
	Notes      string     `json:"notes"`
	Version    int        `json:"version"`
	UpdatedAt  *time.Time `json:"updatedAt"`
}

var categories = map[string]bool{"Licence": true, "Colocation": true, "Hardware": true, "Support": true, "Hosting": true, "Other": true}

func (c *Manual) validate() error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 120 {
		return errors.New("Give the cost a name of up to 120 characters")
	}
	if !categories[c.Category] {
		return errors.New("Category is Licence, Colocation, Hardware, Support, Hosting or Other")
	}
	switch c.TargetKind {
	case "none":
		c.Target = ""
	case "server":
		if !uuidText.MatchString(c.Target) {
			return errors.New("Choose a Server")
		}
	case "stack":
		server, name, ok := strings.Cut(c.Target, "/")
		if !ok || !uuidText.MatchString(server) || name == "" {
			return errors.New("Choose a Stack")
		}
	case "tag", "proxmox-node":
		if c.Target == "" || len(c.Target) > 200 {
			return errors.New("Choose a tag or Proxmox node")
		}
	default:
		return errors.New("Target is none, server, stack, tag or proxmox-node")
	}
	n, err := parseMicros(c.Amount.Amount)
	if err != nil || n < 0 {
		return errors.New("The amount is a number of at least zero")
	}
	c.Amount.Amount = decimal(n)
	c.Amount.Currency = strings.ToUpper(c.Amount.Currency)
	if !currencyCode.MatchString(c.Amount.Currency) {
		return errors.New("Choose a three-letter currency")
	}
	if c.Cadence != "monthly" && c.Cadence != "yearly" && c.Cadence != "once" {
		return errors.New("Cadence is monthly, yearly or once")
	}
	starts, err := time.Parse("2006-01", strings.TrimSpace(c.Starts))
	if err != nil {
		return errors.New("Starts is a month, YYYY-MM")
	}
	c.Starts = starts.Format("2006-01")
	if c.Ends != nil && *c.Ends != "" {
		ends, err := time.Parse("2006-01", *c.Ends)
		if err != nil || ends.Before(starts) {
			return errors.New("Ends is a month (YYYY-MM) no earlier than Starts")
		}
		e := ends.Format("2006-01")
		c.Ends = &e
	} else {
		c.Ends = nil
	}
	if c.Split == "" {
		c.Split = "even"
	}
	if c.Split != "even" && c.Split != "cpu" && c.Split != "memory" {
		return errors.New("Split is even, cpu or memory")
	}
	if len(c.Notes) > 2000 {
		return errors.New("Notes are at most 2,000 characters")
	}
	return nil
}

func (m *Module) listManual(w http.ResponseWriter, r *http.Request) {
	v := m.full(r)
	if !v.full {
		platform.Error(w, 403, errManage.Error())
		return
	}
	ctx := r.Context()
	n, _ := m.names(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,category,target_kind,target,amount::text,currency,cadence,to_char(starts,'YYYY-MM'),to_char(ends,'YYYY-MM'),split,notes,version,updated_at
FROM cost_manual ORDER BY ends IS NOT NULL, name`)
	if err != nil {
		platform.Error(w, 500, "Could not read manual costs")
		return
	}
	defer rows.Close()
	out := []Manual{}
	for rows.Next() {
		var c Manual
		var amount string
		if err := rows.Scan(&c.ID, &c.Name, &c.Category, &c.TargetKind, &c.Target, &amount, &c.Amount.Currency, &c.Cadence, &c.Starts, &c.Ends, &c.Split, &c.Notes, &c.Version, &c.UpdatedAt); err != nil {
			platform.Error(w, 500, "Could not read manual costs")
			return
		}
		a, _ := parseMicros(amount)
		c.Amount.Amount = decimal(a)
		switch c.TargetKind {
		case "server":
			c.TargetName = n.server(c.Target)
		case "stack":
			server, name, _ := strings.Cut(c.Target, "/")
			c.TargetName = name + " on " + n.server(server)
		default:
			c.TargetName = c.Target
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveManual(w http.ResponseWriter, r *http.Request) {
	var c Manual
	if !m.decode(w, r, &c) {
		return
	}
	if err := c.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	starts := c.Starts + "-01"
	var ends any
	if c.Ends != nil {
		ends = *c.Ends + "-01"
	}
	if id == "" {
		c.ID, c.Version = platform.ID(), 1
		if _, err := m.DB.Exec(ctx, `INSERT INTO cost_manual(id,name,category,target_kind,target,amount,currency,cadence,starts,ends,split,notes,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			c.ID, c.Name, c.Category, c.TargetKind, c.Target, c.Amount.Amount, c.Amount.Currency, c.Cadence, starts, ends, c.Split, c.Notes, platform.CurrentUser(r).ID); err != nil {
			platform.Error(w, 500, "Could not save the cost")
			return
		}
		audit(m, r, "cost.manual.create", c.ID)
	} else {
		tag, err := m.DB.Exec(ctx, `UPDATE cost_manual SET name=$2,category=$3,target_kind=$4,target=$5,amount=$6,currency=$7,cadence=$8,starts=$9,ends=$10,split=$11,notes=$12,version=version+1,updated_at=now()
WHERE id::text=$1 AND version=$13`, id, c.Name, c.Category, c.TargetKind, c.Target, c.Amount.Amount, c.Amount.Currency, c.Cadence, starts, ends, c.Split, c.Notes, c.Version)
		if err != nil {
			platform.Error(w, 500, "Could not save the cost")
			return
		}
		if tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The cost changed since you opened it; reload it")
			return
		}
		c.ID = id
		c.Version++
		audit(m, r, "cost.manual.update", id)
	}
	m.changed(ctx)
	platform.JSON(w, 200, c)
}

// endManual ends a manual cost after a month (this one by default): it
// stays in the months it ran, and is never deleted.
func (m *Module) endManual(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ends string `json:"ends"`
	}
	if r.ContentLength > 0 && !m.decode(w, r, &in) {
		return
	}
	ends := monthStart(m.now())
	if in.Ends != "" {
		t, err := time.Parse("2006-01", in.Ends)
		if err != nil {
			platform.Error(w, 400, "Ends is a month, YYYY-MM")
			return
		}
		ends = t
	}
	ctx := r.Context()
	id := r.PathValue("id")
	tag, err := m.DB.Exec(ctx, `UPDATE cost_manual SET ends=GREATEST($2::date, starts),version=version+1,updated_at=now() WHERE id::text=$1`, id, ends)
	if err != nil {
		platform.Error(w, 500, "Could not end the cost")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Cost not found")
		return
	}
	audit(m, r, "cost.manual.end", id)
	m.changed(ctx)
	platform.JSON(w, 200, map[string]string{"id": id})
}

// AssignInput ties an unattached resource's costs to a Server.
type AssignInput struct {
	Ref      string `json:"ref"`
	ServerID string `json:"serverId"`
}

func (m *Module) assign(w http.ResponseWriter, r *http.Request) {
	var in AssignInput
	if !m.decode(w, r, &in) {
		return
	}
	kind, id, ok := strings.Cut(in.Ref, "/")
	if !ok || !strings.Contains(kind, ":") || id == "" || len(in.Ref) > 400 {
		platform.Error(w, 400, "Ref is <provider>:<kind>/<id>, as the unattached cost shows it")
		return
	}
	ctx := r.Context()
	if in.ServerID == "" {
		platform.Error(w, 400, "Choose a Server")
		return
	}
	var exists bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, in.ServerID).Scan(&exists); err != nil || !exists {
		platform.Error(w, 400, "Server not found")
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO cost_assignments(ref_kind,ref_id,server_id,created_by) VALUES($1,$2,$3,$4)
ON CONFLICT(ref_kind,ref_id) DO UPDATE SET server_id=$3,created_by=$4,created_at=now()`, kind, id, in.ServerID, platform.CurrentUser(r).ID); err != nil {
		platform.Error(w, 500, "Could not save the assignment")
		return
	}
	if err := m.Reattribute(ctx); err != nil {
		platform.Error(w, 500, "Could not apply the assignment")
		return
	}
	audit(m, r, "cost.assign", in.Ref)
	m.changed(ctx)
	platform.JSON(w, 200, in)
}

func (m *Module) refreshSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()
	var kind string
	if err := m.DB.QueryRow(ctx, `SELECT kind FROM cost_sources WHERE id=$1`, id).Scan(&kind); errors.Is(err, pgx.ErrNoRows) || kind != "plugin" {
		platform.Error(w, 404, "Cost source not found")
		return
	}
	if m.Lines == nil {
		platform.Error(w, 503, "Plugins are not available")
		return
	}
	err := m.ReadSource(ctx, id)
	audit(m, r, "cost.source.refresh", id)
	m.changed(ctx)
	if err != nil {
		platform.Error(w, 502, "Reading the source failed: "+err.Error())
		return
	}
	srcs, _ := m.sources(ctx)
	for _, s := range srcs {
		if s.ID == id {
			platform.JSON(w, 200, s)
			return
		}
	}
	platform.JSON(w, 200, SourceView{ID: id})
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if v := m.full(r); !v.full {
		platform.Error(w, 403, errManage.Error())
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Cost settings")
		return
	}
	platform.JSON(w, 200, s)
}

// saveSettings changes every figure (currency, rates, allocation), so it
// asks for a recent sign-in.
func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	var s Settings
	if !m.decode(w, r, &s) {
		return
	}
	s.Currency = strings.ToUpper(strings.TrimSpace(s.Currency))
	s.normalize()
	for i := range s.Overrides {
		s.Overrides[i].Currency = strings.ToUpper(strings.TrimSpace(s.Overrides[i].Currency))
	}
	if err := s.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	version := s.Version
	s.Version = 0
	raw, _ := json.Marshal(s)
	var tag interface{ RowsAffected() int64 }
	var err error
	if version == 0 {
		tag, err = m.DB.Exec(ctx, `INSERT INTO cost_settings(id,value,version) VALUES(true,$1,1) ON CONFLICT(id) DO NOTHING`, raw)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE cost_settings SET value=$1,version=version+1 WHERE version=$2`, raw, version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the Cost settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload them")
		return
	}
	audit(m, r, "cost.settings", "settings")
	m.changed(ctx)
	if s.ECB {
		m.background(func() { _ = m.fetchRates(context.WithoutCancel(ctx)) })
	}
	out, _ := m.settings(ctx)
	platform.JSON(w, 200, out)
}
