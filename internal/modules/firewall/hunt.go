package firewall

// FW8: the Logs tab's hunts. A hunt filters the security event store by
// source, action, address or range, port, Server, rule, text in the HTTP
// host, path or user agent, status and period; facets count what matched
// by source, action and Server. Every filter is a fixed query parameter
// and every run is limited to the caller's readable Servers in the query,
// whoever saved the hunt.

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Limits of hunts.
const (
	huntMaxRows    = 1000
	huntExportRows = 10000
	huntsPerPerson = 100
)

// huntHours are the periods a hunt may cover.
var huntHours = []int{1, 24, 168, 720}

// HuntQuery is a hunt's filters.
type HuntQuery struct {
	Sources []string `json:"sources"`
	Actions []string `json:"actions"`
	// Address is an address or a range.
	Address string `json:"address"`
	Port    int    `json:"port"`
	// Server is a Server's ID.
	Server string `json:"server"`
	// Rule matches part of the rule, jail, scenario or signature.
	Rule string `json:"rule"`
	// Text matches part of the HTTP host, path or user agent.
	Text   string `json:"text"`
	Status int    `json:"status"`
	Hours  int    `json:"hours"`
}

// HuntResult is one page of a hunt.
type HuntResult struct {
	Events []Event `json:"events"`
	// More is true when another page follows (pass the last event's ID as
	// before).
	More   bool `json:"more"`
	Facets struct {
		Sources []NamedCount `json:"sources"`
		Actions []NamedCount `json:"actions"`
		Servers []NamedCount `json:"servers"`
	} `json:"facets"`
	Total int64 `json:"total"`
}

var actionName = func(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c == '_') {
			return false
		}
	}
	return true
}

// normalize checks a hunt's filters and fills the defaults.
func (q *HuntQuery) normalize() error {
	if q.Sources == nil {
		q.Sources = []string{}
	}
	if q.Actions == nil {
		q.Actions = []string{}
	}
	if len(q.Sources) > len(Sources) || len(q.Actions) > 20 {
		return errors.New("Too many sources or actions")
	}
	for _, s := range q.Sources {
		if !known(s) {
			return errors.New("Unknown source " + printable(s, 40))
		}
	}
	for _, a := range q.Actions {
		if !actionName(a) {
			return errors.New("Actions are lowercase words")
		}
	}
	q.Address = strings.TrimSpace(q.Address)
	if q.Address != "" {
		if _, err := parseQuery(q.Address); err != nil {
			return errors.New("Search for an address or a range")
		}
	}
	if q.Port < 0 || q.Port > 65535 {
		return errors.New("Ports are 1-65535")
	}
	if q.Server != "" && !uuidLike(q.Server) {
		return errors.New("Unknown Server")
	}
	q.Rule, q.Text = printable(strings.TrimSpace(q.Rule), 200), printable(strings.TrimSpace(q.Text), 200)
	if q.Status != 0 && (q.Status < 100 || q.Status > 599) {
		return errors.New("Statuses are 100-599")
	}
	if q.Hours == 0 {
		q.Hours = 24
	}
	if !slices.Contains(huntHours, q.Hours) {
		return errors.New("Hunts cover 1, 24, 168 or 720 hours")
	}
	return nil
}

// huntFromURL reads a hunt's filters from a query string.
func huntFromURL(v map[string][]string) (HuntQuery, error) {
	get := func(k string) string {
		if len(v[k]) > 0 {
			return v[k][0]
		}
		return ""
	}
	list := func(k string) []string {
		out := []string{}
		for _, s := range strings.Split(get(k), ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	q := HuntQuery{Sources: list("sources"), Actions: list("actions"), Address: get("address"), Server: get("server"), Rule: get("rule"), Text: get("text")}
	var err error
	for k, p := range map[string]*int{"port": &q.Port, "status": &q.Status, "hours": &q.Hours} {
		if s := get(k); s != "" {
			if *p, err = strconv.Atoi(s); err != nil {
				return q, errors.New(k + " is a number")
			}
		}
	}
	return q, q.normalize()
}

// huntWhere is the WHERE clause every hunt query shares, over sec_events
// s; its parameters are huntArgs.
const huntWhere = `(s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL))
 AND (cardinality($3::text[])=0 OR s.source=ANY($3)) AND (cardinality($4::text[])=0 OR s.action=ANY($4))
 AND ($5::cidr IS NULL OR s.src_ip <<= $5::cidr OR s.src_ip >>= $5::cidr OR s.dst_ip <<= $5::cidr)
 AND ($6=0 OR s.port=$6) AND ($7='' OR s.environment_id::text=$7)
 AND ($8='' OR position(lower($8) in lower(s.rule))>0)
 AND ($9='' OR position(lower($9) in lower(s.host))>0 OR position(lower($9) in lower(s.path))>0 OR position(lower($9) in lower(s.user_agent))>0)
 AND ($10=0 OR s.status=$10) AND s.at >= $11`

func (m *Module) huntArgs(sc scope, q HuntQuery) []any {
	var prefix *string
	if q.Address != "" {
		if p, err := parseQuery(q.Address); err == nil {
			s := p.String()
			prefix = &s
		}
	}
	return []any{sc.envs, sc.all, q.Sources, q.Actions, prefix, q.Port, q.Server, q.Rule, q.Text, q.Status, m.now().Add(-time.Duration(q.Hours) * time.Hour)}
}

// Hunts run at most huntsPerPersonNow at once for one person and
// huntsNow in all, each query for at most huntStatementTimeout.
const (
	huntsPerPersonNow    = 2
	huntsNow             = 8
	huntStatementTimeout = "20s"
)

// errHuntBusy is a hunt over the concurrency limits.
var errHuntBusy = errors.New("Too many hunts are running; try again in a moment")

// huntSlot takes a running hunt's place, or says the limits are reached;
// release gives it back.
func (m *Module) huntSlot(user string) (release func(), ok bool) {
	m.huntMu.Lock()
	defer m.huntMu.Unlock()
	if m.huntRunning == nil {
		m.huntRunning = map[string]int{}
	}
	if m.huntRunning[user] >= huntsPerPersonNow || m.huntTotal >= huntsNow {
		return nil, false
	}
	m.huntRunning[user]++
	m.huntTotal++
	return func() {
		m.huntMu.Lock()
		defer m.huntMu.Unlock()
		if m.huntRunning[user]--; m.huntRunning[user] <= 0 {
			delete(m.huntRunning, user)
		}
		m.huntTotal--
	}, true
}

// runHunt runs a hunt as u: newest first, limit events after before. It
// takes a place among the running hunts and runs in a read-only
// transaction whose statements time out.
func (m *Module) runHunt(ctx context.Context, u platform.User, q HuntQuery, before int64, limit int, facets bool) (HuntResult, error) {
	res := HuntResult{Events: []Event{}}
	res.Facets.Sources, res.Facets.Actions, res.Facets.Servers = []NamedCount{}, []NamedCount{}, []NamedCount{}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return res, err
	}
	if q.Server != "" && !slices.Contains(sc.envs, q.Server) {
		return res, errNotReadable
	}
	release, ok := m.huntSlot(u.ID)
	if !ok {
		return res, errHuntBusy
	}
	defer release()
	tx, err := m.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+huntStatementTimeout+`'`); err != nil {
		return res, err
	}
	args := m.huntArgs(sc, q)
	rows, err := tx.Query(ctx, `SELECT s.id,s.at,s.source,s.action,COALESCE(host(s.src_ip),''),COALESCE(host(s.dst_ip),''),s.ip_truncated,COALESCE(s.port,0),s.proto,s.rule,
 COALESCE(s.environment_id::text,''),COALESCE(e.name,''),s.geo,COALESCE(s.asn,0),s.as_org,s.weight,s.host,s.method,s.path,COALESCE(s.status,0),s.user_agent
 FROM sec_events s LEFT JOIN environments e ON e.id=s.environment_id WHERE `+huntWhere+`
 AND ($12=0 OR (s.at,s.id) < (SELECT b.at,b.id FROM sec_events b WHERE b.id=$12)) ORDER BY s.at DESC,s.id DESC LIMIT $13`, append(args, before, limit+1)...)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.At, &e.Source, &e.Action, &e.SrcIP, &e.DstIP, &e.Truncated, &e.Port, &e.Proto, &e.Rule, &e.EnvironmentID, &e.Server, &e.Geo, &e.ASN, &e.ASOrg, &e.Weight, &e.Host, &e.Method, &e.Path, &e.Status, &e.UserAgent); err != nil {
			rows.Close()
			return res, err
		}
		if e.Truncated {
			if p, err := TruncatedPrefix(e.SrcIP); err == nil && e.SrcIP != "" {
				e.SrcIP = p.String()
			}
			if p, err := TruncatedPrefix(e.DstIP); err == nil && e.DstIP != "" {
				e.DstIP = p.String()
			}
		}
		res.Events = append(res.Events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	if len(res.Events) > limit {
		res.Events, res.More = res.Events[:limit], true
	}
	if !facets {
		return res, nil
	}
	facet := func(col string, into *[]NamedCount) error {
		rows, err := tx.Query(ctx, `SELECT `+col+`,sum(s.weight) FROM sec_events s LEFT JOIN environments e ON e.id=s.environment_id WHERE `+huntWhere+` GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 50`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c NamedCount
			if err := rows.Scan(&c.Name, &c.Count); err != nil {
				return err
			}
			*into = append(*into, c)
		}
		return rows.Err()
	}
	for col, into := range map[string]*[]NamedCount{"s.source": &res.Facets.Sources, "s.action": &res.Facets.Actions, "COALESCE(e.name,'Cloudflare')": &res.Facets.Servers} {
		if err := facet(col, into); err != nil {
			return res, err
		}
	}
	for _, c := range res.Facets.Sources {
		res.Total += c.Count
	}
	return res, nil
}

// errNotReadable is a Server the caller may not read.
var errNotReadable = errors.New("You may not read this Server")

func (m *Module) hunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	v := r.URL.Query()
	q, err := huntFromURL(v)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	format := v.Get("format")
	if format != "" && format != "json" && format != "csv" {
		platform.Error(w, 400, "format is json or csv")
		return
	}
	limit, _ := strconv.Atoi(v.Get("limit"))
	if limit <= 0 || limit > huntMaxRows {
		limit = 200
	}
	before, _ := strconv.ParseInt(v.Get("before"), 10, 64)
	if format != "" {
		limit, before = huntExportRows, 0
	}
	res, err := m.runHunt(ctx, u, q, before, limit, format == "")
	if errors.Is(err, errNotReadable) {
		platform.Error(w, 403, err.Error())
		return
	}
	if errors.Is(err, errHuntBusy) {
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 429, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Running the hunt failed")
		return
	}
	if format == "" {
		platform.JSON(w, 200, res)
		return
	}
	name := safeFileName("firewall-hunt-" + m.now().UTC().Format("20060102-150405"))
	var body []byte
	var rows int
	ctype := "application/json"
	if format == "json" {
		body, rows = eventsJSON(res.Events, huntExportBytes)
	} else {
		body, rows = eventsCSVCapped(res.Events, huntExportBytes)
		ctype = "text/csv; charset=utf-8"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.hunt.export", "firewall", "success", map[string]any{"format": format, "rows": rows, "cut": rows < len(res.Events), "query": q}))
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.`+format+`"`)
	if rows < len(res.Events) {
		w.Header().Set("X-WMI-Export-Truncated", strconv.Itoa(rows))
	}
	_, _ = w.Write(body)
}

// huntExportBytes caps one export, whatever its rows hold.
const huntExportBytes = 16 << 20

// eventsCSV writes events as CSV, every cell guarded against formulas.
func eventsCSV(list []Event) []byte {
	b, _ := eventsCSVCapped(list, 0)
	return b
}

// eventsCSVCapped writes events as CSV and stops before a row would take
// the output past limit bytes (0 for none); it says how many rows it kept.
func eventsCSVCapped(list []Event, limit int) ([]byte, int) {
	var b bytes.Buffer
	cw := csv.NewWriter(&b)
	_ = cw.Write([]string{"Time", "Source", "Action", "Source Address", "Destination", "Port", "Protocol", "Rule", "Server", "Country", "ASN", "Weight", "Host", "Method", "Path", "Status", "User Agent"})
	cw.Flush()
	kept := 0
	var line bytes.Buffer
	lw := csv.NewWriter(&line)
	for _, e := range list {
		row := []string{e.At.UTC().Format(time.RFC3339), e.Source, e.Action, e.SrcIP, e.DstIP, itoa0(e.Port), e.Proto, e.Rule, e.Server, e.Geo, strconv.FormatInt(e.ASN, 10),
			strconv.Itoa(e.Weight), e.Host, e.Method, e.Path, itoa0(e.Status), e.UserAgent}
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		line.Reset()
		_ = lw.Write(row)
		lw.Flush()
		if limit > 0 && b.Len()+line.Len() > limit {
			break
		}
		b.Write(line.Bytes())
		kept++
	}
	return b.Bytes(), kept
}

// eventsJSON writes events as a JSON array, stopping before an event would
// take the output past limit bytes; it says how many it kept.
func eventsJSON(list []Event, limit int) ([]byte, int) {
	var b bytes.Buffer
	b.WriteByte('[')
	kept := 0
	for _, e := range list {
		one, err := json.Marshal(e)
		if err != nil {
			continue
		}
		if b.Len()+len(one)+2 > limit {
			break
		}
		if kept > 0 {
			b.WriteByte(',')
		}
		b.Write(one)
		kept++
	}
	b.WriteString("]\n")
	return b.Bytes(), kept
}

func itoa0(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// csvSafe stops a spreadsheet from reading a cell as a formula. Leading
// spaces (non-breaking ones included), control and invisible formatting
// characters are skipped before looking, since spreadsheets skip them too,
// and the full-width and small forms of = + - @ count as well.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	if s[0] == '\t' || s[0] == '\r' || s[0] == '\n' {
		return "'" + s
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		switch r {
		case '=', '+', '-', '@', '|', '\uFF1D', '\uFF0B', '\uFF0D', '\uFF20', '\uFE66', '\uFE62', '\uFE63', '\uFF5C':
			return "'" + s
		}
		return s
	}
	return s
}

// Hunt is a saved hunt.
type Hunt struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Query       HuntQuery `json:"query"`
	// Shared hunts are listed for everyone who sees the Firewall; each
	// runs them with their own access.
	Shared    bool      `json:"shared"`
	OwnerID   string    `json:"ownerId"`
	Owner     string    `json:"owner"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Mine      bool      `json:"mine"`
}

// HuntInput is a hunt to save.
type HuntInput struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Query       HuntQuery `json:"query"`
	Shared      bool      `json:"shared"`
	Version     int       `json:"version"`
}

func (in *HuntInput) check() error {
	in.Name = printable(strings.TrimSpace(in.Name), 120)
	in.Description = printable(strings.TrimSpace(in.Description), 500)
	if in.Name == "" {
		return errors.New("Name the hunt")
	}
	return in.Query.normalize()
}

const huntColumns = `id::text,name,description,query,shared,owner_id,owner_name,version,created_at,updated_at`

func scanHunt(row pgx.Row, u platform.User) (Hunt, error) {
	var h Hunt
	var q []byte
	if err := row.Scan(&h.ID, &h.Name, &h.Description, &q, &h.Shared, &h.OwnerID, &h.Owner, &h.Version, &h.CreatedAt, &h.UpdatedAt); err != nil {
		return h, err
	}
	_ = json.Unmarshal(q, &h.Query)
	_ = h.Query.normalize()
	h.Mine = h.OwnerID == u.ID
	return h, nil
}

// hunts lists the person's own hunts and the shared ones.
func (m *Module) hunts(ctx context.Context, u platform.User) ([]Hunt, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+huntColumns+` FROM fw_hunts WHERE archived_at IS NULL AND (owner_id=$1 OR shared) ORDER BY lower(name) LIMIT 500`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hunt{}
	for rows.Next() {
		h, err := scanHunt(rows, u)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (m *Module) listHunts(w http.ResponseWriter, r *http.Request) {
	list, err := m.hunts(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Reading the hunts failed")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createHunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in HuntInput
	if err := decodeLimited(w, r, &in, 16<<10); err != nil {
		platform.Error(w, 400, "Invalid hunt")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Shared && !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Sharing a hunt needs the Firewall Investigations right")
		return
	}
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_hunts WHERE owner_id=$1 AND archived_at IS NULL`, u.ID).Scan(&n)
	if n >= huntsPerPerson {
		platform.Error(w, 409, "Archive a hunt first: each person keeps at most 100")
		return
	}
	q, _ := json.Marshal(in.Query)
	now := m.now().UTC()
	id := platform.ID()
	h, err := scanHunt(m.DB.QueryRow(ctx, `INSERT INTO fw_hunts(id,name,description,query,shared,owner_id,owner_name,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8) RETURNING `+huntColumns,
		id, in.Name, in.Description, q, in.Shared, u.ID, u.Username, now), u)
	if err != nil {
		platform.Error(w, 500, "Saving the hunt failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.hunt.create", id, "success", map[string]any{"name": in.Name, "shared": in.Shared}))
	live.Publish(ctx, m.DB, "/firewall/hunts")
	platform.JSON(w, 201, h)
}

// ownHunt reads a hunt its owner (or an administrator) may change.
func (m *Module) ownHunt(w http.ResponseWriter, r *http.Request) (Hunt, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "Hunt not found")
		return Hunt{}, false
	}
	h, err := scanHunt(m.DB.QueryRow(ctx, `SELECT `+huntColumns+` FROM fw_hunts WHERE id=$1 AND archived_at IS NULL`, id), u)
	if err != nil || (!h.Mine && !h.Shared && u.Role != "admin") {
		platform.Error(w, 404, "Hunt not found")
		return Hunt{}, false
	}
	if !h.Mine && u.Role != "admin" {
		platform.Error(w, 403, "Only its owner or an administrator may change a hunt")
		return Hunt{}, false
	}
	return h, true
}

func (m *Module) saveHunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	h, ok := m.ownHunt(w, r)
	if !ok {
		return
	}
	var in HuntInput
	if err := decodeLimited(w, r, &in, 16<<10); err != nil {
		platform.Error(w, 400, "Invalid hunt")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Shared && !h.Shared && !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Sharing a hunt needs the Firewall Investigations right")
		return
	}
	q, _ := json.Marshal(in.Query)
	saved, err := scanHunt(m.DB.QueryRow(ctx, `UPDATE fw_hunts SET name=$2,description=$3,query=$4,shared=$5,version=version+1,updated_at=$6 WHERE id=$1 AND version=$7 AND archived_at IS NULL RETURNING `+huntColumns,
		h.ID, in.Name, in.Description, q, in.Shared, m.now().UTC(), in.Version), u)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The hunt changed; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Saving the hunt failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.hunt.update", h.ID, "success", map[string]any{"name": in.Name, "shared": in.Shared}))
	live.Publish(ctx, m.DB, "/firewall/hunts")
	platform.JSON(w, 200, saved)
}

func (m *Module) archiveHunt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	h, ok := m.ownHunt(w, r)
	if !ok {
		return
	}
	var used int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_report_schedules WHERE hunt_id=$1 AND archived_at IS NULL`, h.ID).Scan(&used)
	if used > 0 {
		platform.Error(w, 409, "A report schedule uses this hunt; archive the schedule first")
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE fw_hunts SET archived_at=$2 WHERE id=$1`, h.ID, m.now().UTC()); err != nil {
		platform.Error(w, 500, "Archiving the hunt failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.hunt.archive", h.ID, "success", map[string]any{"name": h.Name}))
	live.Publish(ctx, m.DB, "/firewall/hunts")
	w.WriteHeader(204)
}
