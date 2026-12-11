package secanalytics

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
)

// Hunting (phase SA5): ad hoc queries over the same stored records rules
// read (security events, traffic, the audit trail, file changes and logs),
// in the reader's scope, with counts over time against the period before,
// the most common values of chosen fields, exports and saved queries.
// Nothing here collects data or acts on a Server.

// Limits of a hunt.
const (
	// maxHunts is how many hunts run at once on one Core.
	maxHunts = 4
	// maxHuntsPerPerson is how many of them one person may run at once.
	maxHuntsPerPerson = 2
	// huntExportBytes is the most an export writes.
	huntExportBytes = 32 << 20
	// huntRead is the most records a hunt reads for each period.
	huntRead = 200000
	// huntTime is how long a hunt may take.
	huntTime = 20 * time.Second
	// huntExportRows is the most records an export writes.
	huntExportRows = 10000
	// maxSavedHunts is how many queries one person may keep.
	maxSavedHunts = 200
	// huntBuckets is how many points the timeline has.
	huntBuckets = 24
	// maxFacetValues is how many values a facet lists.
	maxFacetValues = 10
)

// defaultFacets are the fields a hunt counts when none are chosen.
var defaultFacets = map[string][]string{
	"events": {"srcIp", "action", "server"},
	"flows":  {"remote", "port", "process"},
	"audit":  {"actor", "action", "address"},
	"logs":   {"server", "severity", "bodyIp"},
	"fim":    {"category", "change", "server"},
}

// HuntRun is a hunt to run.
type HuntRun struct {
	Source string `json:"source"`
	// Where is a condition in the rules' language; empty matches every
	// record.
	Where string `json:"where"`
	// Hours is how far back (1-168, 24 by default).
	Hours int `json:"hours"`
	// Server narrows to one Server the reader may read.
	Server string `json:"server"`
	// Limit is how many records to list (1-500, 200 by default).
	Limit int `json:"limit"`
	// Facets are up to 3 fields whose most common values are counted.
	Facets []string `json:"facets"`
	// Compare counts the period before as well, for the timeline.
	Compare bool `json:"compare"`
}

// HuntBucket is matches in one slice of the period, and in the same slice of
// the period before when compared.
type HuntBucket struct {
	At       time.Time `json:"at"`
	Count    int       `json:"count"`
	Previous int       `json:"previous"`
}

// FacetValue is a value of a field and how many matches had it.
type FacetValue struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// HuntFacet is a field's most common values among the matches.
type HuntFacet struct {
	Field  string       `json:"field"`
	Type   string       `json:"type"`
	Values []FacetValue `json:"values"`
	// Others counts matches with another value.
	Others int `json:"others"`
}

// HuntResult is what a hunt found, on the Servers the reader may read.
type HuntResult struct {
	From    time.Time        `json:"from"`
	To      time.Time        `json:"to"`
	Scanned int              `json:"scanned"`
	Matched int              `json:"matched"`
	More    bool             `json:"more"`
	Records []EvidenceRecord `json:"records"`
	Buckets []HuntBucket     `json:"buckets"`
	// Compared says the period before was counted too.
	Compared        bool        `json:"compared"`
	PreviousMatched int         `json:"previousMatched"`
	PreviousMore    bool        `json:"previousMore"`
	Facets          []HuntFacet `json:"facets"`
	TookMs          int64       `json:"tookMs"`
	Note            string      `json:"note,omitempty"`
}

var errHuntBusy = errors.New("Four hunts are running on this Core; try again in a moment")

// huntCheck validates a hunt for a viewer and returns its scope and
// compiled condition; the status is an HTTP code for errors.
func (m *Module) huntCheck(ctx context.Context, u platform.User, in *HuntRun) (scope, pred, []pushdown, int, error) {
	if in.Hours == 0 {
		in.Hours = 24
	}
	if in.Limit <= 0 || in.Limit > 500 {
		in.Limit = 200
	}
	in.Where = strings.TrimSpace(in.Where)
	switch {
	case !contains(Sources, in.Source):
		return scope{}, nil, nil, 400, errors.New("Hunt over events, flows, audit, logs or fim")
	case in.Hours < 1 || in.Hours > 168:
		return scope{}, nil, nil, 400, errors.New("Hunt over the last 1-168 hours")
	case len(in.Facets) > 3:
		return scope{}, nil, nil, 400, errors.New("Count at most 3 fields")
	case in.Source == "audit" && !realAdmin(ctx, u):
		return scope{}, nil, nil, 403, errors.New("The audit trail is for administrators")
	case !m.available(in.Source):
		return scope{}, nil, nil, 409, errNoLogs
	}
	for _, f := range in.Facets {
		if _, ok := fieldOf(in.Source, f); !ok {
			return scope{}, nil, nil, 400, fmt.Errorf("Unknown field %s; %s records have %s", f, in.Source, fieldNames(in.Source))
		}
	}
	if len(in.Facets) == 0 {
		in.Facets = defaultFacets[in.Source]
	}
	where, node, err := CompileText(in.Source, in.Where)
	if err != nil {
		return scope{}, nil, nil, 400, fmt.Errorf("Condition: %w", err)
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return scope{}, nil, nil, 500, errors.New("Could not read your Servers")
	}
	if in.Server != "" {
		if !isUUID(in.Server) || !contains(sc.Envs, strings.ToLower(in.Server)) {
			return scope{}, nil, nil, 404, errors.New("No such Server")
		}
		sc = scope{Envs: []string{strings.ToLower(in.Server)}}
	}
	return sc, where, pushdowns(in.Source, node), 0, nil
}

var errHuntMine = fmt.Errorf("You have %d hunts running; wait for one to finish", maxHuntsPerPerson)

// huntSlot takes one of the Core's hunt slots for a person, or says why
// there is none: a person runs at most maxHuntsPerPerson at once, so one
// viewer cannot hold every slot.
func (m *Module) huntSlot(user string) (func(), error) {
	m.huntMu.Lock()
	if m.hunts == nil {
		m.hunts = make(chan struct{}, maxHunts)
	}
	if m.huntBy == nil {
		m.huntBy = map[string]int{}
	}
	if m.huntBy[user] >= maxHuntsPerPerson {
		m.huntMu.Unlock()
		return nil, errHuntMine
	}
	select {
	case m.hunts <- struct{}{}:
	default:
		m.huntMu.Unlock()
		return nil, errHuntBusy
	}
	m.huntBy[user]++
	m.huntMu.Unlock()
	return func() {
		m.huntMu.Lock()
		if m.huntBy[user]--; m.huntBy[user] <= 0 {
			delete(m.huntBy, user)
		}
		m.huntMu.Unlock()
		<-m.hunts
	}, nil
}

// huntRead reads a period of a source for a hunt.
func (m *Module) huntFetch(ctx context.Context, in HuntRun, sc scope, push []pushdown, from, to time.Time, limit int) (fetched, string, error) {
	q := read{scope: sc, From: from, To: to, Push: push, Limit: limit}
	note := ""
	if in.Source == "flows" && in.Hours > 24 {
		q.Hourly = true
		note = "Traffic over more than 24 hours is read per hour."
	}
	f, err := m.fetch(ctx, in.Source, q)
	return f, note, err
}

// hunt runs a hunt.
func (m *Module) hunt(ctx context.Context, in HuntRun, sc scope, where pred, push []pushdown) (HuntResult, error) {
	start := time.Now()
	to := m.now()
	period := time.Duration(in.Hours) * time.Hour
	from := to.Add(-period)
	res := HuntResult{From: from, To: to, Records: []EvidenceRecord{}, Buckets: []HuntBucket{}, Facets: []HuntFacet{}}
	f, note, err := m.huntFetch(ctx, in, sc, push, from, to, huntRead)
	if err != nil {
		return res, err
	}
	res.Note, res.Scanned, res.More = note, len(f.recs), f.more
	step := period / huntBuckets
	for i := 0; i < huntBuckets; i++ {
		res.Buckets = append(res.Buckets, HuntBucket{At: from.Add(time.Duration(i) * step)})
	}
	bucketOf := func(at, base time.Time) int {
		i := int(at.Sub(base) / step)
		return min(max(i, 0), huntBuckets-1)
	}
	type tally struct {
		counts map[string]int
		typ    string
	}
	facets := make([]tally, len(in.Facets))
	for i, name := range in.Facets {
		fl, _ := fieldOf(in.Source, name)
		facets[i] = tally{counts: map[string]int{}, typ: fl.Type}
	}
	var matched []*Record
	for _, rec := range f.recs {
		if !where(rec) {
			continue
		}
		matched = append(matched, rec)
		res.Buckets[bucketOf(rec.At, from)].Count++
		for i, name := range in.Facets {
			if v := rec.text(name); v != "" {
				facets[i].counts[clip(v, 300)]++
			}
		}
	}
	res.Matched = len(matched)
	for i, name := range in.Facets {
		hf := HuntFacet{Field: name, Type: facets[i].typ, Values: []FacetValue{}}
		for v, n := range facets[i].counts {
			hf.Values = append(hf.Values, FacetValue{Value: v, Count: n})
		}
		sort.Slice(hf.Values, func(a, b int) bool {
			if hf.Values[a].Count != hf.Values[b].Count {
				return hf.Values[a].Count > hf.Values[b].Count
			}
			return hf.Values[a].Value < hf.Values[b].Value
		})
		if len(hf.Values) > maxFacetValues {
			for _, v := range hf.Values[maxFacetValues:] {
				hf.Others += v.Count
			}
			hf.Values = hf.Values[:maxFacetValues]
		}
		if contains(freeText, name) {
			for j := range hf.Values {
				hf.Values[j].Value = search.RedactText(hf.Values[j].Value)
			}
		}
		res.Facets = append(res.Facets, hf)
	}
	for i := len(matched) - 1; i >= 0 && len(res.Records) < in.Limit; i-- {
		res.Records = append(res.Records, evidenceRecord(in.Source, matched[i]))
	}
	if in.Compare {
		res.Compared = true
		prev, _, err := m.huntFetch(ctx, in, sc, push, from.Add(-period), from, huntRead)
		if err != nil {
			return res, err
		}
		res.PreviousMore = prev.more
		for _, rec := range prev.recs {
			if where(rec) {
				res.PreviousMatched++
				res.Buckets[bucketOf(rec.At, from.Add(-period))].Previous++
			}
		}
	}
	res.TookMs = time.Since(start).Milliseconds()
	return res, nil
}

// evidenceRecord is a record as a hunt lists it: its fields as text, with
// credentials in free text masked.
func evidenceRecord(source string, rec *Record) EvidenceRecord {
	f := sampleOf(rec)
	redactSample(f)
	return EvidenceRecord{Key: rec.Key, At: rec.At, EnvironmentID: rec.Env, Server: rec.Server, Title: recordTitle(source, f), Fields: f}
}

func (m *Module) registerHunt(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/hunt/run", m.runHunt)
	mux.HandleFunc("POST /api/hunt/export", m.exportHunt)
	mux.HandleFunc("GET /api/hunt/queries", m.listHunts)
	mux.HandleFunc("POST /api/hunt/queries", m.createHunt)
	mux.HandleFunc("PUT /api/hunt/queries/{id}", m.saveHunt)
	mux.HandleFunc("DELETE /api/hunt/queries/{id}", m.deleteHunt)
}

func (m *Module) runHunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in HuntRun
	if !decode(w, r, maxBody, &in) {
		return
	}
	sc, where, push, code, err := m.huntCheck(ctx, u, &in)
	if err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	release, err := m.huntSlot(u.ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	c, cancel := context.WithTimeout(ctx, huntTime)
	defer cancel()
	res, err := m.hunt(c, in, sc, where, push)
	if err != nil {
		if c.Err() != nil {
			platform.Error(w, 504, "The hunt took longer than 20 seconds; hunt over fewer hours, one Server or a narrower condition")
			return
		}
		platform.Error(w, 500, "Could not run the hunt: "+err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

// csvCell keeps a value from being read as a formula by spreadsheets.
// Spreadsheets skip leading spaces before reading a formula, and some read
// a full-width equals sign as one.
func csvCell(s string) string {
	t := strings.TrimLeft(s, "  ")
	if t != "" && (strings.ContainsRune("=+-@\t\r\n", rune(t[0])) || strings.HasPrefix(t, "＝")) {
		return "'" + s
	}
	return s
}

func (m *Module) exportHunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		platform.Error(w, 400, "format is csv or json")
		return
	}
	var in HuntRun
	if !decode(w, r, maxBody, &in) {
		return
	}
	sc, where, push, code, err := m.huntCheck(ctx, u, &in)
	if err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	release, err := m.huntSlot(u.ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	c, cancel := context.WithTimeout(ctx, huntTime)
	defer cancel()
	to := m.now()
	f, _, err := m.huntFetch(c, in, sc, push, to.Add(-time.Duration(in.Hours)*time.Hour), to, huntRead)
	if err != nil {
		if c.Err() != nil {
			platform.Error(w, 504, "The export took longer than 20 seconds; export fewer hours, one Server or a narrower condition")
			return
		}
		platform.Error(w, 500, "Could not export the hunt")
		return
	}
	out := []EvidenceRecord{}
	for i := len(f.recs) - 1; i >= 0 && len(out) < huntExportRows; i-- {
		if where(f.recs[i]) {
			out = append(out, evidenceRecord(in.Source, f.recs[i]))
		}
	}
	platform.Audit(m.DB, r, "hunt.export", in.Source+" "+clip(search.RedactText(in.Where), 300), "success")
	name := fmt.Sprintf("hunt-%s-%s.%s", in.Source, to.UTC().Format("20060102-1504"), format)
	h := w.Header()
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	// The file is written as it is made, and stops at huntExportBytes.
	lw := &limitWriter{w: w, left: huntExportBytes}
	if format == "json" {
		h.Set("Content-Type", "application/json")
		_, _ = lw.Write([]byte("["))
		for i, rec := range out {
			b, _ := json.Marshal(rec)
			if i > 0 {
				b = append([]byte(","), b...)
			}
			if !lw.fits(len(b) + 1) {
				break
			}
			_, _ = lw.Write(b)
		}
		_, _ = w.Write([]byte("]\n"))
		return
	}
	cols := map[string]bool{}
	for _, rec := range out {
		for k := range rec.Fields {
			if k != "at" && k != "server" {
				cols[k] = true
			}
		}
	}
	names := make([]string, 0, len(cols))
	for k := range cols {
		names = append(names, k)
	}
	sort.Strings(names)
	if len(names) > 40 {
		names = names[:40]
	}
	h.Set("Content-Type", "text/csv; charset=utf-8")
	var b bytes.Buffer
	cw := csv.NewWriter(&b)
	head := []string{"at", "server"}
	for _, k := range names {
		head = append(head, csvCell(k))
	}
	_ = cw.Write(head)
	for _, rec := range out {
		row := []string{rec.At.UTC().Format(time.RFC3339), csvCell(rec.Server)}
		for _, k := range names {
			row = append(row, csvCell(rec.Fields[k]))
		}
		_ = cw.Write(row)
		cw.Flush()
		if !lw.fits(b.Len()) {
			break
		}
		_, _ = lw.Write(b.Bytes())
		b.Reset()
	}
	cw.Flush()
	if b.Len() > 0 && lw.fits(b.Len()) {
		_, _ = lw.Write(b.Bytes())
	}
}

// limitWriter writes up to left bytes.
type limitWriter struct {
	w    io.Writer
	left int
}

// fits says whether n more bytes may be written.
func (l *limitWriter) fits(n int) bool { return n <= l.left }

func (l *limitWriter) Write(p []byte) (int, error) {
	if len(p) > l.left {
		return 0, io.ErrShortWrite
	}
	l.left -= len(p)
	return l.w.Write(p)
}

// HuntQueryInput is a hunt kept to run again.
type HuntQueryInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	Where       string   `json:"where"`
	Hours       int      `json:"hours"`
	Server      string   `json:"server"`
	Facets      []string `json:"facets"`
	// Shared shows the query to everyone who may hunt (it still runs over
	// each reader's own Servers); sharing needs the Detection Rules right
	// or an administrator.
	Shared  bool `json:"shared"`
	Version int  `json:"version"`
}

// HuntQuery is a saved query as a reader sees it.
type HuntQuery struct {
	HuntQueryInput
	ID        string     `json:"id"`
	Owner     string     `json:"owner"`
	Mine      bool       `json:"mine"`
	CanEdit   bool       `json:"canEdit"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
}

func (m *Module) checkHuntInput(ctx context.Context, u platform.User, in *HuntQueryInput) (int, error) {
	in.Name, in.Description, in.Where = strings.TrimSpace(in.Name), strings.TrimSpace(search0(in.Description)), strings.TrimSpace(in.Where)
	if in.Facets == nil {
		in.Facets = []string{}
	}
	switch {
	case !nameOK.MatchString(in.Name):
		return 400, errors.New("A query has a name of up to 200 characters")
	case len(in.Description) > 2000:
		return 400, errors.New("A description is at most 2,000 characters")
	case in.Shared && !m.canManage(ctx, u):
		return 403, errors.New("Sharing a query needs the Detection Rules right or an administrator")
	}
	run := HuntRun{Source: in.Source, Where: in.Where, Hours: in.Hours, Facets: in.Facets}
	if in.Hours == 0 {
		in.Hours = 24
	}
	if !contains(Sources, in.Source) {
		return 400, errors.New("Hunt over events, flows, audit, logs or fim")
	}
	if in.Source == "audit" && !realAdmin(ctx, u) {
		return 403, errors.New("The audit trail is for administrators")
	}
	if in.Hours < 1 || in.Hours > 168 || len(in.Facets) > 3 {
		return 400, errors.New("A query looks back 1-168 hours and counts at most 3 fields")
	}
	for _, f := range in.Facets {
		if _, ok := fieldOf(in.Source, f); !ok {
			return 400, fmt.Errorf("Unknown field %s", f)
		}
	}
	if in.Server != "" && !isUUID(in.Server) {
		return 400, errors.New("No such Server")
	}
	n, err := Parse(run.Where)
	if err == nil {
		_, err = Compile(in.Source, n)
	}
	if err != nil {
		return 400, fmt.Errorf("Condition: %w", err)
	}
	in.Description = redactNote(in.Description)
	return 0, nil
}

func (m *Module) readHunts(ctx context.Context, u platform.User, id string) ([]HuntQuery, error) {
	admin := realAdmin(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,source,condition,hours,server,facets,shared,owner_id,owner_name,version,created_at,updated_at,last_run_at
 FROM hunt_queries WHERE (owner_id=$1 OR shared) AND ($2 OR source<>'audit') AND ($3='' OR id::text=$3) ORDER BY owner_id=$1 DESC, lower(name) LIMIT 1000`, u.ID, admin, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HuntQuery{}
	for rows.Next() {
		var q HuntQuery
		var facets []byte
		var owner string
		if err := rows.Scan(&q.ID, &q.Name, &q.Description, &q.Source, &q.Where, &q.Hours, &q.Server, &facets, &q.Shared, &owner, &q.Owner, &q.Version, &q.CreatedAt, &q.UpdatedAt, &q.LastRunAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(facets, &q.Facets)
		if q.Facets == nil {
			q.Facets = []string{}
		}
		q.Mine = owner == u.ID
		q.CanEdit = q.Mine || admin
		out = append(out, q)
	}
	return out, rows.Err()
}

func (m *Module) listHunts(w http.ResponseWriter, r *http.Request) {
	list, err := m.readHunts(r.Context(), platform.CurrentUser(r), "")
	if err != nil {
		platform.Error(w, 500, "Could not read saved queries")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createHunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in HuntQueryInput
	if !decode(w, r, maxBody, &in) {
		return
	}
	if code, err := m.checkHuntInput(ctx, u, &in); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM hunt_queries WHERE owner_id=$1`, u.ID).Scan(&n); err != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	if n >= maxSavedHunts {
		platform.Error(w, 409, fmt.Sprintf("You keep %d queries, the most one person may; delete one first", maxSavedHunts))
		return
	}
	id, now := platform.ID(), m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO hunt_queries(id,name,description,source,condition,hours,server,facets,shared,owner_id,owner_name,created_at,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12)`, id, in.Name, in.Description, in.Source, in.Where, in.Hours, strings.ToLower(in.Server), mustJSON(in.Facets), in.Shared, u.ID, actor(u), now); err != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "hunt.query.create", id, "success", nil, map[string]any{"name": in.Name, "source": in.Source, "shared": in.Shared}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	list, err := m.readHunts(ctx, u, id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "Could not read the query")
		return
	}
	platform.JSON(w, 201, list[0])
}

// editableHunt reads a query the person may change.
func (m *Module) editableHunt(w http.ResponseWriter, r *http.Request) (HuntQuery, bool) {
	id := r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "No such query")
		return HuntQuery{}, false
	}
	list, err := m.readHunts(r.Context(), platform.CurrentUser(r), id)
	if err != nil {
		platform.Error(w, 500, "Could not read the query")
		return HuntQuery{}, false
	}
	if len(list) == 0 {
		platform.Error(w, 404, "No such query")
		return HuntQuery{}, false
	}
	if !list[0].CanEdit {
		platform.Error(w, 403, "Only its owner or an administrator may change a shared query")
		return HuntQuery{}, false
	}
	return list[0], true
}

func (m *Module) saveHunt(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	old, ok := m.editableHunt(w, r)
	if !ok {
		return
	}
	var in HuntQueryInput
	if !decode(w, r, maxBody, &in) {
		return
	}
	// Keeping a query shared needs no right; making it shared does.
	wasShared := old.Shared && in.Shared
	if wasShared {
		in.Shared = false
	}
	if code, err := m.checkHuntInput(ctx, u, &in); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	in.Shared = in.Shared || wasShared
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	defer tx.Rollback(ctx)
	var v int
	err = tx.QueryRow(ctx, `UPDATE hunt_queries SET name=$3,description=$4,source=$5,condition=$6,hours=$7,server=$8,facets=$9,shared=$10,version=version+1,updated_at=$11
 WHERE id::text=$1 AND version=$2 RETURNING version`, old.ID, in.Version, in.Name, in.Description, in.Source, in.Where, in.Hours, strings.ToLower(in.Server), mustJSON(in.Facets), in.Shared, m.now()).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The query changed since you opened it; reload and try again")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "hunt.query.save", old.ID, "success", map[string]any{"name": old.Name, "shared": old.Shared}, map[string]any{"name": in.Name, "shared": in.Shared, "version": v}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the query")
		return
	}
	list, err := m.readHunts(ctx, u, old.ID)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "Could not read the query")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) deleteHunt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	old, ok := m.editableHunt(w, r)
	if !ok {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not delete the query")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM hunt_queries WHERE id::text=$1`, old.ID); err != nil {
		platform.Error(w, 500, "Could not delete the query")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "hunt.query.delete", old.ID, "success", map[string]any{"name": old.Name, "source": old.Source, "where": search.RedactText(old.Where)}, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not delete the query")
		return
	}
	w.WriteHeader(204)
}
