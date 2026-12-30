package firewall

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// The investigation timeline puts everything WeManageIt kept about an
// address or a Server in one order: refusals and other security events,
// intrusion detection alerts, detections, file changes, bans, rule changes,
// Cases and notes. It reads only what the caller may read, and the parts
// that belong to Cases, Detections and File Integrity come from their own
// module with its own rules (Linked).

// LinkedCase is a Case that names an address or is tied to a Server.
type LinkedCase struct {
	Number    int64     `json:"number"`
	Title     string    `json:"title"`
	Severity  string    `json:"severity"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// LinkedDetection is a detection rule's hit.
type LinkedDetection struct {
	ID            int64     `json:"id"`
	Rule          string    `json:"rule"`
	Severity      string    `json:"severity"`
	EnvironmentID string    `json:"environmentId,omitempty"`
	Server        string    `json:"server"`
	Count         int       `json:"count"`
	Open          bool      `json:"open"`
	FalsePositive bool      `json:"falsePositive"`
	LastAt        time.Time `json:"lastAt"`
}

// LinkedFileChange is a change File Integrity found.
type LinkedFileChange struct {
	ID            int64     `json:"id"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Path          string    `json:"path"`
	Change        string    `json:"change"`
	Category      string    `json:"category"`
	DuringUpdate  bool      `json:"duringUpdate"`
	DetectedAt    time.Time `json:"detectedAt"`
}

// Linked is what the security modules hold about an address or a Server.
type Linked struct {
	Cases       []LinkedCase
	Detections  []LinkedDetection
	FileChanges []LinkedFileChange
}

// LinkedQuery asks for an address or range, or for a Server.
type LinkedQuery struct {
	Address       netip.Prefix
	EnvironmentID string
	Since, Until  time.Time
	Limit         int
}

// linked reads what the other security modules hold; without them, or when
// they fail, nothing.
func (m *Module) linked(ctx context.Context, u platform.User, q LinkedQuery) Linked {
	var l Linked
	if m.Linked != nil {
		if got, err := m.Linked(ctx, u, q); err == nil {
			l = got
		}
	}
	if l.Cases == nil {
		l.Cases = []LinkedCase{}
	}
	if l.Detections == nil {
		l.Detections = []LinkedDetection{}
	}
	if l.FileChanges == nil {
		l.FileChanges = []LinkedFileChange{}
	}
	return l
}

// TimelineKinds are what a timeline holds.
var TimelineKinds = []string{"event", "alert", "detection", "file", "ban", "change", "case", "note"}

// TimelineEntry is something that happened. Security events of one kind
// within ten minutes are one entry with their count.
type TimelineEntry struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// Title says what happened, Detail what it concerned.
	Title         string `json:"title"`
	Detail        string `json:"detail,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	Server        string `json:"server,omitempty"`
	Severity      string `json:"severity,omitempty"`
	Count         int64  `json:"count"`
	// Ref is the record's own number or ID, to open it.
	Ref string `json:"ref,omitempty"`
	// Source and Action are a security event's.
	Source string `json:"source,omitempty"`
	Action string `json:"action,omitempty"`
}

// TimelineView is a page of a timeline, newest first.
type TimelineView struct {
	Query   string          `json:"query"`
	Hours   int             `json:"hours"`
	Entries []TimelineEntry `json:"entries"`
	// More is set when older entries were left out; Before asks for them.
	More   bool       `json:"more"`
	Before *time.Time `json:"before,omitempty"`
}

const timelinePage = 200

func (m *Module) timeline(w http.ResponseWriter, r *http.Request) {
	ctx, u, q := r.Context(), platform.CurrentUser(r), r.URL.Query()
	hours, err := queryHours(r)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	until := m.now().UTC()
	if b := q.Get("before"); b != "" {
		if until, err = time.Parse(time.RFC3339Nano, b); err != nil {
			platform.Error(w, 400, "before is a time")
			return
		}
	}
	kinds := TimelineKinds
	if k := q.Get("kinds"); k != "" {
		kinds = strings.Split(k, ",")
		for _, one := range kinds {
			if !slices.Contains(TimelineKinds, one) {
				platform.Error(w, 400, "Unknown kind of entry")
				return
			}
		}
	}
	lq := LinkedQuery{Since: m.now().UTC().Add(-time.Duration(hours) * time.Hour), Limit: timelinePage + 1}
	name := ""
	switch server, address := q.Get("server"), strings.TrimSpace(q.Get("address")); {
	case server != "" && address != "":
		platform.Error(w, 400, "Give an address or a Server, not both")
		return
	case server != "":
		if !uuidLike(server) || !m.visibleTo(ctx, u)(server) || m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id=$1`, server).Scan(&name) != nil {
			platform.Error(w, 404, "Server not found")
			return
		}
		lq.EnvironmentID = server
	default:
		p, err := parseQuery(address)
		if err != nil || address == "" || p.Bits() < minPrefix(p) {
			platform.Error(w, 400, "Give an address, or a range of at most a /16 (IPv4) or a /32 (IPv6)")
			return
		}
		lq.Address, name = p, displayPrefix(p)
	}
	lq.Until = until
	list, err := m.timelineEntries(ctx, u, lq, kinds)
	if err != nil {
		platform.Error(w, 500, "Reading the timeline failed")
		return
	}
	v := TimelineView{Query: name, Hours: hours, Entries: list}
	if len(list) > timelinePage {
		v.Entries, v.More = list[:timelinePage], true
		// The next page starts at the last entry's time: entries that
		// share it with this page's are read again rather than missed.
		last := v.Entries[timelinePage-1].At.Add(time.Microsecond)
		if !last.Before(until) {
			last = v.Entries[timelinePage-1].At
		}
		v.Before = &last
	}
	platform.JSON(w, 200, v)
}

// timelineEntries reads one page and one entry more, newest first.
func (m *Module) timelineEntries(ctx context.Context, u platform.User, q LinkedQuery, kinds []string) ([]TimelineEntry, error) {
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return nil, err
	}
	out := []TimelineEntry{}
	want := func(k string) bool { return slices.Contains(kinds, k) }
	add := func(e TimelineEntry) {
		if !e.At.Before(q.Since) && e.At.Before(q.Until) {
			out = append(out, e)
		}
	}
	// read runs one of the module's own queries. Its first four arguments
	// are the Servers, whether events without one count, and the time; the
	// fifth is the address (or null) and the sixth the Server (or empty).
	var cidr *string
	if q.Address.IsValid() {
		s := q.Address.String()
		cidr = &s
	}
	read := func(sql string, fill func(e *TimelineEntry, a, b, c, d string)) error {
		rows, err := m.DB.Query(ctx, sql, sc.envs, sc.all, q.Since, q.Until, cidr, q.EnvironmentID, q.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e TimelineEntry
			var a, b, c, d string
			if err := rows.Scan(&e.At, &e.EnvironmentID, &e.Server, &e.Count, &e.Ref, &a, &b, &c, &d); err != nil {
				return err
			}
			fill(&e, a, b, c, d)
			add(e)
		}
		return rows.Err()
	}
	const where = ` AND ($5::cidr IS NULL OR %s) AND ($6='' OR %s)`
	if want("event") {
		if err := read(`SELECT max(s.at),COALESCE(s.environment_id::text,''),COALESCE(e.name,''),sum(s.weight),'',s.source,s.action,s.rule,
 CASE WHEN $5::cidr IS NULL THEN count(DISTINCT s.src_ip)::text ELSE COALESCE(string_agg(DISTINCT s.port::text,', ') FILTER (WHERE s.port>0),'') END
 FROM sec_events s LEFT JOIN environments e ON e.id=s.environment_id
 WHERE (s.environment_id::text=ANY($1) OR ($2 AND s.environment_id IS NULL)) AND s.at>=$3 AND s.at<$4 AND ($5::cidr IS NULL OR NOT s.ip_truncated)`+
			fmt.Sprintf(where, `s.src_ip <<= $5::cidr`, `s.environment_id::text=$6`)+`
 GROUP BY s.environment_id,e.name,s.source,s.action,s.rule,date_bin('10 minutes',s.at,'2000-01-01') ORDER BY 1 DESC LIMIT $7`,
			func(e *TimelineEntry, source, action, rule, extra string) {
				e.Kind, e.Source, e.Action, e.Title, e.Detail = "event", source, action, rule, extra
			}); err != nil {
			return nil, err
		}
	}
	if want("alert") {
		if err := read(`SELECT a.at,a.environment_id::text,e.name,1::bigint,a.id::text,a.signature,a.severity::text,
 CASE WHEN a.ip_truncated THEN COALESCE(a.src_ip::text,'') ELSE COALESCE(host(a.src_ip),'') END,CASE WHEN a.ip_truncated THEN COALESCE(a.dst_ip::text,'') ELSE COALESCE(host(a.dst_ip),'') END
 FROM sec_ids_alerts a JOIN environments e ON e.id=a.environment_id
 WHERE a.environment_id::text=ANY($1) AND ($2 OR NOT $2) AND a.at>=$3 AND a.at<$4 AND ($5::cidr IS NULL OR NOT a.ip_truncated)`+
			fmt.Sprintf(where, `(a.src_ip <<= $5::cidr OR a.dst_ip <<= $5::cidr)`, `a.environment_id::text=$6`)+` ORDER BY a.at DESC LIMIT $7`,
			func(e *TimelineEntry, signature, severity, src, dst string) {
				e.Kind, e.Title, e.Detail = "alert", signature, src+" to "+dst
				e.Severity = map[string]string{"1": "high", "2": "medium"}[severity]
				if e.Severity == "" {
					e.Severity = "low"
				}
			}); err != nil {
			return nil, err
		}
	}
	if want("ban") {
		if err := read(`SELECT r.created_at,'','',1::bigint,r.id::text,r.rule_name,r.state,CASE WHEN r.ip_truncated THEN r.address::text ELSE host(r.address) END,''
 FROM fw_active_responses r WHERE ($2 OR (cardinality(r.environment_ids)>0 AND r.environment_ids <@ $1::text[]::uuid[])) AND r.created_at>=$3 AND r.created_at<$4`+
			fmt.Sprintf(where, `(r.address <<= $5::cidr OR r.address >>= $5::cidr)`, `$6=ANY(r.environment_ids::text[])`)+` ORDER BY r.created_at DESC LIMIT $7`,
			func(e *TimelineEntry, rule, state, address, _ string) {
				e.Kind, e.Title, e.Detail, e.Action = "ban", rule, address, state
			}); err != nil {
			return nil, err
		}
	}
	if want("change") && q.EnvironmentID != "" {
		if err := read(`SELECT x.at,x.env,e.name,1::bigint,x.id,x.kind,x.state,x.name,x.by FROM (
  SELECT created_at at,environment_id::text env,id::text,'firewall' kind,state,ruleset_name name,requested_by_name by FROM fw_rule_applications
  UNION ALL SELECT created_at,environment_id::text,id::text,'ids',state,ruleset_name,requested_by_name FROM fw_ids_changes) x JOIN environments e ON e.id::text=x.env
 WHERE x.env=ANY($1) AND ($2 OR NOT $2) AND x.at>=$3 AND x.at<$4 AND $5::cidr IS NULL AND x.env=$6 ORDER BY x.at DESC LIMIT $7`,
			func(e *TimelineEntry, kind, state, name, by string) {
				e.Kind, e.Source, e.Action, e.Title, e.Detail = "change", kind, state, name, by
			}); err != nil {
			return nil, err
		}
	}
	if want("note") && q.Address.IsValid() && m.mayInvestigate(ctx, u) {
		notes, err := m.notesFor(ctx, u, q.Address)
		if err != nil {
			return nil, err
		}
		for _, n := range notes {
			add(TimelineEntry{At: n.CreatedAt, Kind: "note", Title: n.Text, Detail: n.Author, Ref: n.ID, Count: 1})
		}
	}
	if want("detection") || want("file") || want("case") {
		l := m.linked(ctx, u, q)
		for _, d := range l.Detections {
			if want("detection") {
				add(TimelineEntry{At: d.LastAt, Kind: "detection", Title: d.Rule, EnvironmentID: d.EnvironmentID, Server: d.Server, Severity: d.Severity, Count: int64(d.Count), Ref: fmt.Sprint(d.ID)})
			}
		}
		for _, c := range l.FileChanges {
			if want("file") {
				add(TimelineEntry{At: c.DetectedAt, Kind: "file", Title: c.Path, Action: c.Change, Source: c.Category, EnvironmentID: c.EnvironmentID, Server: c.Server, Count: 1, Ref: fmt.Sprint(c.ID)})
			}
		}
		for _, c := range l.Cases {
			if want("case") {
				add(TimelineEntry{At: c.CreatedAt, Kind: "case", Title: c.Title, Severity: c.Severity, Action: c.Status, Count: 1, Ref: fmt.Sprint(c.Number)})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b TimelineEntry) int { return b.At.Compare(a.At) })
	return out[:min(len(out), timelinePage+1)], nil
}
