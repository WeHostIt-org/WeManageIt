package notify

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// EventGroup is the events of one type about one subject: a rule and the
// resource it is about.
type EventGroup struct {
	// Key names the group; GET /api/notify/events?group=<key> lists it.
	Key     string    `json:"key"`
	Count   int       `json:"count"`
	FirstAt time.Time `json:"firstAt"`
	LastAt  time.Time `json:"lastAt"`
	// Latest is the newest event, which says how things stand.
	Latest Event `json:"latest"`
}

// EventGroupPage is a page of event groups.
type EventGroupPage struct {
	Groups []EventGroup `json:"groups"`
	// Total is how many groups all pages hold, and Matching how many events
	// they stand for.
	Total    int `json:"total"`
	Matching int `json:"matching"`
	Limit    int `json:"limit"`
	Offset   int `json:"offset"`
	// Counts, by the ID of each group's latest event, are the routes that
	// took it and its deliveries sent.
	Counts map[string]EventCount `json:"counts"`
}

// eventGroup is the SQL key of the group of event e: its source and type,
// the alert rule within the type if any, and its subject; without a
// subject, its dedup key or title.
const eventGroup = `md5(concat_ws(chr(31),e.source_id::text,e.type,COALESCE(NULLIF(e.fields->>'rule_uid',''),e.fields->>'rule',''),COALESCE(e.subject->>'environmentId',''),
 CASE WHEN COALESCE(e.subject->>'id','')<>'' OR COALESCE(e.subject->>'name','')<>'' THEN COALESCE(e.subject->>'kind','')||chr(31)||COALESCE(NULLIF(e.subject->>'id',''),e.subject->>'name')
 ELSE 'key'||chr(31)||COALESCE(NULLIF(e.dedup_key,''),e.title) END))`

// eventFilter is the events list's filter: $1 type or glob, $2 source, $3
// severity.
const eventFilter = ` NOT (e.fields ? 'personal') AND ($1='' OR e.type=$1 OR (right($1,2)='.*' AND starts_with(e.type,left($1,-1))))
 AND ($2='' OR e.source_id::text=$2) AND ($3='' OR e.severity=$3)`

const eventSubject = `COALESCE(e.subject->>'environmentId',''),COALESCE(e.subject->>'kind',''),COALESCE(e.subject->>'id','')`

// eventGroups lists events grouped by type and subject: groups whose newest
// event is not a resolution first, critical first within them, then the
// newest.
func (m *Module) eventGroups(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	q := r.URL.Query()
	severity := q.Get("severity")
	if severity != "" && severity != "info" && severity != "warning" && severity != "critical" {
		platform.Error(w, 400, "severity must be info, warning or critical")
		return
	}
	page := EventGroupPage{Groups: []EventGroup{}, Limit: 50}
	for _, p := range []struct {
		name     string
		to       *int
		low, top int
	}{{"limit", &page.Limit, 1, 200}, {"offset", &page.Offset, 0, 1_000_000}} {
		if v := q.Get(p.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < p.low || n > p.top {
				platform.Error(w, 400, p.name+" must be from "+strconv.Itoa(p.low)+" to "+strconv.Itoa(p.top))
				return
			}
			*p.to = n
		}
	}
	ctx := r.Context()
	err := pgx.BeginTxFunc(ctx, m.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return readEventGroups(ctx, tx, platform.Reaching(r, "read"), []any{q.Get("type"), q.Get("source"), severity}, &page)
	})
	if err == nil {
		latest := make([]Event, len(page.Groups))
		for i, g := range page.Groups {
			latest[i] = g.Latest
		}
		page.Counts, err = m.eventCounts(ctx, latest)
	}
	if err != nil {
		platform.Error(w, 500, "Could not read events")
		return
	}
	platform.JSON(w, 200, page)
}

func readEventGroups(ctx context.Context, tx pgx.Tx, reach platform.Reach, args []any, page *EventGroupPage) error {
	where := ` FROM notify_events e WHERE` + eventFilter
	if !platform.Everything(reach) {
		// Reach is asked once per distinct subject, and SQL keeps the rest out.
		rows, err := tx.Query(ctx, `SELECT DISTINCT `+eventSubject+where, args...)
		if err != nil {
			return err
		}
		envs, kinds, ids := []string{}, []string{}, []string{}
		var s Subject
		if _, err = pgx.ForEachRow(rows, []any{&s.EnvironmentID, &s.Kind, &s.ID}, func() error {
			if visible(Event{Subject: s}, reach) {
				envs, kinds, ids = append(envs, s.EnvironmentID), append(kinds, s.Kind), append(ids, s.ID)
			}
			return nil
		}); err != nil {
			return err
		}
		where += ` AND (` + eventSubject + `) IN (SELECT * FROM unnest($4::text[],$5::text[],$6::text[]))`
		args = append(args, envs, kinds, ids)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*),count(DISTINCT `+eventGroup+`)`+where, args...).Scan(&page.Matching, &page.Total); err != nil {
		return err
	}
	n := len(args)
	rows, err := tx.Query(ctx, `SELECT x.g,x.n,x.first,x.last,`+eventColumns+` FROM (SELECT `+eventGroup+` AS g,count(*) AS n,min(e.received_at) AS first,max(e.received_at) AS last,max(e.id) AS id`+where+` GROUP BY 1) x
 JOIN notify_events e ON e.id=x.id JOIN notify_sources s ON s.id=e.source_id
 ORDER BY (e.action='resolve'),array_position(ARRAY['critical','warning','info'],e.severity),e.id DESC LIMIT $`+strconv.Itoa(n+1)+` OFFSET $`+strconv.Itoa(n+2), append(args, page.Limit, page.Offset)...)
	if err != nil {
		return err
	}
	page.Groups, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (EventGroup, error) {
		var g EventGroup
		e := &g.Latest
		err := row.Scan(&g.Key, &g.Count, &g.FirstAt, &g.LastAt, &e.ID, &e.Type, &e.SourceID, &e.Source, &e.AlertID, &e.Severity, &e.Action, &e.Title, &e.Body, &e.Link, &e.Subject, &e.Fields, &e.DedupKey, &e.ReceivedAt)
		if e.Fields == nil {
			e.Fields = map[string]string{}
		}
		return g, err
	})
	return err
}
