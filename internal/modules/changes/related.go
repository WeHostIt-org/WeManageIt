package changes

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// What Changed relates changes to a problem: those shortly before it, on
// the same object or near it on the service map. Being near in time and on
// the map makes a change worth a look; it never makes it the cause, and
// nothing here says so.

// RelatedChange is a change near a problem.
type RelatedChange struct {
	Change
	// Distance is how many steps away on the service map it was: 0 for the
	// same object, -1 for a change to everything (Core itself).
	Distance int `json:"distance"`
	// MinutesBefore is how long before the moment it was.
	MinutesBefore int `json:"minutesBefore"`
	// Why says both in words.
	Why   string `json:"why"`
	score float64
}

// Related is the answer to what changed before a moment.
type Related struct {
	At      time.Time       `json:"at"`
	Minutes int             `json:"minutes"`
	Changes []RelatedChange `json:"changes"`
	// Hidden counts near changes the person may not read, Others the
	// changes in the same time elsewhere that they may.
	Hidden int `json:"hidden"`
	Others int `json:"others"`
	// Mapped says whether the service map knows the object; without it only
	// changes to the object itself count.
	Mapped bool `json:"mapped"`
	// Truncated says there were more changes than one read covers.
	Truncated bool `json:"truncated"`
}

// closeness weighs a distance on the service map.
var closeness = map[int]float64{0: 1, 1: 0.7, 2: 0.45, 3: 0.25, 4: 0.15, -1: 0.2}

// score ranks a change by distance first and time second, each from 0 to
// 1; a failed change comes a little sooner.
func score(distance int, before, lookback time.Duration, state string) float64 {
	near := 1 - float64(before)/float64(lookback)
	near = min(max(near, 0), 1)
	s := 0.6*closeness[distance] + 0.4*near
	if state == "failed" {
		s += 0.05
	}
	return s
}

func why(distance int, before time.Duration) string {
	when := "at the same time"
	if n := int(before.Minutes()); n == 1 {
		when = "1 minute before"
	} else if n > 1 {
		when = fmt.Sprintf("%d minutes before", n)
	}
	switch distance {
	case -1:
		return "Applies to everything, " + when
	case 0:
		return "On this object, " + when
	case 1:
		return "1 step away on the service map, " + when
	}
	return fmt.Sprintf("%d steps away on the service map, %s", distance, when)
}

// places are the objects that place a change on the map: the narrowest it
// names, so a Stack's deploy is about the Stack rather than its Server.
func places(c Change) []Object {
	narrow := slices.DeleteFunc(slices.Clone(c.Objects), func(o Object) bool { return o.Kind == "server" })
	if len(narrow) > 0 {
		return narrow
	}
	return c.Objects
}

// related ranks what changed in the time before at near the objects.
func (m *Module) related(ctx context.Context, rd *reader, objects []Object, at time.Time, s TimelineSettings, limit int) (Related, error) {
	lookback := time.Duration(s.LookbackMinutes) * time.Minute
	out := Related{At: at, Minutes: s.LookbackMinutes, Changes: []RelatedChange{}}
	keys := make([]string, len(objects))
	near := map[string]int{}
	for i, o := range objects {
		keys[i] = o.key()
		near[o.key()] = 0
	}
	if m.Map != nil {
		found, err := m.Map.Nearby(ctx, keys, s.Depth)
		if err != nil {
			return out, err
		}
		out.Mapped = len(found) > 0
		for k, d := range found {
			if have, ok := near[k]; !ok || d < have {
				near[k] = d
			}
		}
	}
	list, cut, err := m.collect(ctx, at.Add(-lookback), at, 1000)
	if err != nil {
		return out, err
	}
	out.Truncated = !cut.IsZero()
	for _, c := range list {
		distance, ok := 0, false
		for _, o := range places(c.Change) {
			if d, found := near[o.key()]; found && (!ok || d < distance) {
				distance, ok = d, true
			}
		}
		if c.asset != "" {
			if d, found := near["asset:"+c.asset]; found && (!ok || d < distance) {
				distance, ok = d, true
			}
		}
		if !ok && c.Action == "upgrade.core" {
			distance, ok = -1, true
		}
		switch reads := rd.reads(c); {
		case !ok && reads:
			out.Others++
			continue
		case !ok:
			continue
		case !reads:
			out.Hidden++
			continue
		}
		before := at.Sub(c.At)
		out.Changes = append(out.Changes, RelatedChange{Change: c.Change, Distance: distance, MinutesBefore: int(before.Minutes()), Why: why(distance, before),
			score: score(distance, before, lookback, c.State)})
	}
	slices.SortStableFunc(out.Changes, func(a, b RelatedChange) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return b.At.Compare(a.At)
	})
	if len(out.Changes) > limit {
		out.Others += len(out.Changes) - limit
		out.Changes = out.Changes[:limit]
	}
	refs := make([]*Change, len(out.Changes))
	for i := range out.Changes {
		refs[i] = &out.Changes[i].Change
	}
	return out, m.clean(ctx, refs)
}

// parseObject reads "kind:id" as a question names an object: a server
// (or environment), stack, container (<Server ID>/<name>), another
// permission kind, or an inventory asset by ID.
func parseObject(v string) (Object, bool) {
	if id, ok := strings.CutPrefix(v, "asset:"); ok {
		return Object{Kind: "asset", ID: strings.ToLower(id)}, uuidPattern.MatchString(id)
	}
	return objectOf(v)
}

const maxObjects = 20

func (m *Module) relatedChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx := r.Context()
	names := q["object"]
	if len(names) == 0 || len(names) > maxObjects {
		platform.Error(w, 400, "Name 1 to 20 objects as object=<kind>:<ID>")
		return
	}
	rd := m.readerOf(r)
	var objects []Object
	for _, v := range names {
		o, ok := parseObject(v)
		if !ok {
			platform.Error(w, 400, "object is <kind>:<ID>, such as stack:<Stack ID>, container:<Server ID>/<name> or asset:<asset ID>")
			return
		}
		if rd.object(o) {
			objects = append(objects, o)
		}
	}
	if len(objects) == 0 {
		platform.Error(w, 404, "Object not found")
		return
	}
	s := m.timelineSettings(ctx)
	if v := q.Get("minutes"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 1440 {
			platform.Error(w, 400, "minutes is from 5 to 1440")
			return
		}
		s.LookbackMinutes = n
	}
	at := m.now()
	if v := q.Get("at"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			platform.Error(w, 400, "at is an RFC 3339 time")
			return
		}
		at = t
	}
	limit := 10
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 50 {
			platform.Error(w, 400, "limit is from 1 to 50")
			return
		}
		limit = n
	}
	out, err := m.related(ctx, rd, objects, at, s, limit)
	if err != nil {
		platform.Error(w, 500, "Could not load changes")
		return
	}
	platform.JSON(w, 200, out)
}

// Top is the changes a notification about the objects mentions, when the
// settings add them: up to their count, in words. userID is the person it
// goes to, who gets only what they may read; empty for a shared channel,
// which gets only changes to Servers, Stacks and other resources, never
// those only administrators read. Nothing when it cannot be told.
func (m *Module) Top(ctx context.Context, userID string, objects []string, at time.Time) []string {
	s := m.timelineSettings(ctx)
	if !s.Notify {
		return nil
	}
	rd := &reader{known: map[string]bool{}, reach: func(string, string) bool { return true }, asset: func(string) bool { return true }}
	if userID != "" {
		if m.FeedUser == nil || m.CanRead == nil {
			return nil
		}
		u, ok := m.FeedUser(ctx, userID)
		if !ok {
			return nil
		}
		rd.user, rd.trail = u, u.Role == "admin"
		rd.reach = func(kind, id string) bool { return m.CanRead(ctx, u.ID, kind, id) }
		rd.asset = m.assetsOf(ctx, u)
	}
	var list []Object
	for _, v := range objects {
		if o, ok := parseObject(v); ok && len(list) < maxObjects && rd.object(o) {
			list = append(list, o)
		}
	}
	if len(list) == 0 {
		return nil
	}
	rel, err := m.related(ctx, rd, list, at, s, s.NotifyCount)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, c := range rel.Changes {
		out = append(out, c.Summary+" ("+strings.ToLower(c.Why[:1])+c.Why[1:]+")")
	}
	return out
}
