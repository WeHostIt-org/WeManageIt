package observability

// Notification policies and time intervals (docs/OBSERVABILITY.md#notification-policies),
// in Grafana's and Alertmanager's shape. A policy tree routes a firing
// alert instance, by its labels, to Alerters; a time interval says when a
// policy is muted, or the only times it is active. With no policy tree an
// alert goes to every Alerter that matches it, as before.
//
// Routing follows Alertmanager: an instance enters the root policy; at
// each level the first child policy that matches takes it, unless that
// child says continue, when the next matching child is tried too; a
// policy none of whose children match delivers it itself. A policy without
// Alerters uses its parent's. Muted (or not active) policies deliver
// nothing for now; when every policy that would deliver is muted, the
// instance waits, unraised, as under a silence.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
)

// TimeRange is a time of day, HH:MM to HH:MM (24:00 for midnight).
type TimeRange struct {
	Start string `json:"start_time"`
	End   string `json:"end_time"`
}

// TimeIntervalSpec is one Alertmanager time interval: every field given
// must match. Ranges are written a:b.
type TimeIntervalSpec struct {
	Times       []TimeRange `json:"times,omitempty"`
	Weekdays    []string    `json:"weekdays,omitempty"`
	DaysOfMonth []string    `json:"days_of_month,omitempty"`
	Months      []string    `json:"months,omitempty"`
	Years       []string    `json:"years,omitempty"`
	Location    string      `json:"location,omitempty"`
}

// TimeInterval is a named set of intervals; it is in force when any of them
// matches.
type TimeInterval struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	TimeIntervals   []TimeIntervalSpec `json:"time_intervals"`
	ProvisionedFrom string             `json:"provisionedFrom,omitempty"`
	UsedBy          int                `json:"usedBy"`
	Version         int                `json:"version"`
	UpdatedAt       time.Time          `json:"updatedAt"`
}

// PolicyMatcher is a label matcher: = != =~ !~.
type PolicyMatcher struct {
	Label string `json:"label"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// Policy is a notification policy and its children.
type Policy struct {
	// Receivers are Alerter IDs; empty uses the parent's.
	Receivers []string        `json:"receivers"`
	Matchers  []PolicyMatcher `json:"matchers"`
	Continue  bool            `json:"continue"`
	// MuteTimeIntervals and ActiveTimeIntervals name time intervals.
	MuteTimeIntervals   []string `json:"mute_time_intervals"`
	ActiveTimeIntervals []string `json:"active_time_intervals"`
	Routes              []Policy `json:"routes"`
}

// PolicyTree is the instance's policy tree.
type PolicyTree struct {
	Root            Policy    `json:"root"`
	Version         int       `json:"version"`
	ProvisionedFrom string    `json:"provisionedFrom,omitempty"`
	UpdatedBy       string    `json:"updatedBy,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// active says whether the tree routes anything; an empty tree leaves alerts
// to every matching Alerter.
func (t PolicyTree) active() bool {
	return len(t.Root.Receivers) > 0 || len(t.Root.Routes) > 0
}

// ---- Time intervals ----

var weekdayNames = map[string]int{"sunday": 0, "monday": 1, "tuesday": 2, "wednesday": 3, "thursday": 4, "friday": 5, "saturday": 6}
var monthNames = map[string]int{"january": 1, "february": 2, "march": 3, "april": 4, "may": 5, "june": 6, "july": 7, "august": 8,
	"september": 9, "october": 10, "november": 11, "december": 12}

func minutesOf(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	hh, e1 := strconv.Atoi(h)
	mm, e2 := strconv.Atoi(m)
	if !ok || e1 != nil || e2 != nil || len(m) != 2 || hh < 0 || hh > 24 || mm < 0 || mm > 59 || (hh == 24 && mm != 0) {
		return 0, fmt.Errorf("%q is not a time HH:MM", s)
	}
	return hh*60 + mm, nil
}

// span reads "a" or "a:b" with names or numbers in [lo, hi].
func span(s string, names map[string]int, lo, hi int) (int, int, error) {
	one := func(x string) (int, error) {
		x = strings.ToLower(strings.TrimSpace(x))
		if n, ok := names[x]; ok {
			return n, nil
		}
		n, err := strconv.Atoi(x)
		if err != nil || n < lo || n > hi || (lo < 0 && n == 0) {
			return 0, fmt.Errorf("%q is out of range", x)
		}
		return n, nil
	}
	a, b, isRange := strings.Cut(s, ":")
	x, err := one(a)
	if err != nil {
		return 0, 0, err
	}
	y := x
	if isRange {
		if y, err = one(b); err != nil {
			return 0, 0, err
		}
	}
	return x, y, nil
}

// checkInterval checks a time interval's syntax.
func checkInterval(s TimeIntervalSpec) error {
	for _, t := range s.Times {
		a, err := minutesOf(t.Start)
		if err != nil {
			return err
		}
		b, err := minutesOf(t.End)
		if err != nil {
			return err
		}
		if a >= b {
			return fmt.Errorf("times: %s must be before %s", t.Start, t.End)
		}
	}
	for _, w := range s.Weekdays {
		a, b, err := span(w, weekdayNames, 99, -99)
		if err != nil {
			return fmt.Errorf("weekdays: %w", err)
		}
		if a > b {
			return fmt.Errorf("weekdays: %q runs backwards", w)
		}
	}
	for _, d := range s.DaysOfMonth {
		a, b, err := span(d, nil, -31, 31)
		if err != nil {
			return fmt.Errorf("days_of_month: %w", err)
		}
		if (a > 0) != (b > 0) {
			return fmt.Errorf("days_of_month: %q mixes days from the start and the end", d)
		}
	}
	for _, mo := range s.Months {
		a, b, err := span(mo, monthNames, 1, 12)
		if err != nil {
			return fmt.Errorf("months: %w", err)
		}
		if a > b {
			return fmt.Errorf("months: %q runs backwards", mo)
		}
	}
	for _, y := range s.Years {
		if _, _, err := span(y, nil, 1970, 9999); err != nil {
			return fmt.Errorf("years: %w", err)
		}
	}
	if s.Location != "" {
		if _, err := time.LoadLocation(s.Location); err != nil {
			return fmt.Errorf("location: %q is not a time zone", s.Location)
		}
	}
	return nil
}

// within says whether v lies in any of the spans (empty: any).
func within(v int, list []string, names map[string]int, lo, hi int, fix func(int) int) bool {
	if len(list) == 0 {
		return true
	}
	for _, s := range list {
		a, b, err := span(s, names, lo, hi)
		if err != nil {
			continue
		}
		if fix != nil {
			a, b = fix(a), fix(b)
		}
		if v >= a && v <= b {
			return true
		}
	}
	return false
}

// Matches says whether t falls in the interval.
func (s TimeIntervalSpec) Matches(t time.Time) bool {
	if s.Location != "" {
		if loc, err := time.LoadLocation(s.Location); err == nil {
			t = t.In(loc)
		}
	} else {
		t = t.UTC()
	}
	if len(s.Times) > 0 {
		now := t.Hour()*60 + t.Minute()
		in := false
		for _, r := range s.Times {
			a, e1 := minutesOf(r.Start)
			b, e2 := minutesOf(r.End)
			if e1 == nil && e2 == nil && now >= a && now < b {
				in = true
			}
		}
		if !in {
			return false
		}
	}
	if !within(int(t.Weekday()), s.Weekdays, weekdayNames, 0, 6, nil) {
		return false
	}
	last := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if !within(t.Day(), s.DaysOfMonth, nil, -31, 31, func(d int) int {
		if d < 0 {
			return last + 1 + d
		}
		return d
	}) {
		return false
	}
	if !within(int(t.Month()), s.Months, monthNames, 1, 12, nil) {
		return false
	}
	return within(t.Year(), s.Years, nil, 1970, 9999, nil)
}

// inForce says whether any interval of a set matches t.
func inForce(specs []TimeIntervalSpec, t time.Time) bool {
	for _, s := range specs {
		if s.Matches(t) {
			return true
		}
	}
	return false
}

// ---- Routing ----

func (mt PolicyMatcher) matches(labels map[string]string) bool {
	v := labels[mt.Label]
	switch mt.Op {
	case "=":
		return v == mt.Value
	case "!=":
		return v != mt.Value
	case "=~", "!~":
		re, err := regexp.Compile("^(?:" + mt.Value + ")$")
		if err != nil {
			return false
		}
		return re.MatchString(v) == (mt.Op == "=~")
	}
	return false
}

func (p Policy) matches(labels map[string]string) bool {
	for _, mt := range p.Matchers {
		if !mt.matches(labels) {
			return false
		}
	}
	return true
}

// RouteMatch is a policy that takes an instance.
type RouteMatch struct {
	// Path is the policy's position: root, root.0, root.0.2.
	Path      string   `json:"path"`
	Receivers []string `json:"receivers"`
	// Muted is set when the policy's time intervals hold it back now.
	Muted bool   `json:"muted"`
	Why   string `json:"why,omitempty"`
}

// Route finds the policies that take an instance with labels at t.
func (t PolicyTree) Route(labels map[string]string, at time.Time, intervals map[string][]TimeIntervalSpec) []RouteMatch {
	var out []RouteMatch
	var walk func(p Policy, path string, receivers []string) bool
	walk = func(p Policy, path string, receivers []string) bool {
		if !p.matches(labels) {
			return false
		}
		if len(p.Receivers) > 0 {
			receivers = p.Receivers
		}
		matched := false
		for i, c := range p.Routes {
			if walk(c, path+"."+strconv.Itoa(i), receivers) {
				matched = true
				if !c.Continue {
					break
				}
			}
		}
		if !matched {
			m := RouteMatch{Path: path, Receivers: append([]string{}, receivers...)}
			for _, n := range p.MuteTimeIntervals {
				if inForce(intervals[n], at) {
					m.Muted, m.Why = true, "muted by "+n
				}
			}
			if len(p.ActiveTimeIntervals) > 0 && !m.Muted {
				on := false
				for _, n := range p.ActiveTimeIntervals {
					on = on || inForce(intervals[n], at)
				}
				if !on {
					m.Muted, m.Why = true, "outside its active times"
				}
			}
			out = append(out, m)
		}
		return true
	}
	// The root takes everything, whatever its matchers.
	root := t.Root
	root.Matchers = nil
	walk(root, "root", nil)
	return out
}

// deliver is where an instance goes now: the Alerters of the policies that
// take it and are not muted. held is set when every such policy is muted.
func deliver(matches []RouteMatch) (receivers []string, held bool) {
	held = len(matches) > 0
	for _, m := range matches {
		if m.Muted {
			continue
		}
		held = false
		for _, r := range m.Receivers {
			if !slices.Contains(receivers, r) {
				receivers = append(receivers, r)
			}
		}
	}
	return receivers, held
}

// ---- Storage, with a short cache for the evaluator ----

type policyCache struct {
	mu        sync.Mutex
	at        time.Time
	tree      PolicyTree
	intervals map[string][]TimeIntervalSpec
}

func (m *Module) loadPolicies(ctx context.Context) (PolicyTree, map[string][]TimeIntervalSpec, error) {
	var t PolicyTree
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT tree, version, provisioned_from, updated_by, updated_at FROM obs_notification_policies WHERE id=1`).
		Scan(&raw, &t.Version, &t.ProvisionedFrom, &t.UpdatedBy, &t.UpdatedAt)
	if err != nil && !notFound(err) {
		return t, nil, err
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &t.Root)
	}
	intervals := map[string][]TimeIntervalSpec{}
	rows, err := m.DB.Query(ctx, `SELECT name, intervals FROM obs_time_intervals`)
	if err != nil {
		return t, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var b []byte
		if rows.Scan(&name, &b) == nil {
			var specs []TimeIntervalSpec
			_ = json.Unmarshal(b, &specs)
			intervals[name] = specs
		}
	}
	return t, intervals, rows.Err()
}

// policies is the tree and intervals in force, read at most every 10 s.
func (m *Module) policies(ctx context.Context) (PolicyTree, map[string][]TimeIntervalSpec) {
	c := &m.policy
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < 10*time.Second && c.intervals != nil {
		return c.tree, c.intervals
	}
	t, iv, err := m.loadPolicies(ctx)
	if err != nil {
		return c.tree, c.intervals
	}
	c.tree, c.intervals, c.at = t, iv, time.Now()
	return t, iv
}

func (m *Module) forgetPolicies() {
	m.policy.mu.Lock()
	m.policy.at = time.Time{}
	m.policy.mu.Unlock()
}

// routeAlert is the policy decision for a firing instance: the Alerters to
// send to (nil: every matching Alerter, as without policies), and whether
// it is held back by time intervals for now.
func (m *Module) routeAlert(ctx context.Context, labels map[string]string, now time.Time) ([]string, bool) {
	t, iv := m.policies(ctx)
	if !t.active() {
		return nil, false
	}
	return deliver(t.Route(labels, now, iv))
}

// ---- API ----

func (m *Module) registerPolicies(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/policies", m.getPolicies)
	mux.HandleFunc("PUT /api/observe/policies", m.putPolicies)
	mux.HandleFunc("POST /api/observe/policies/test", m.testPolicies)
	mux.HandleFunc("GET /api/observe/time-intervals", m.listIntervals)
	mux.HandleFunc("POST /api/observe/time-intervals", m.saveInterval)
	mux.HandleFunc("PUT /api/observe/time-intervals/{id}", m.saveInterval)
	mux.HandleFunc("DELETE /api/observe/time-intervals/{id}", m.deleteInterval)
}

// canWritePolicies: administrators and operators (and those with the
// observability.write right, which the route match grants).
func canWritePolicies(w http.ResponseWriter, r *http.Request) bool {
	switch user(r).Role {
	case "admin", "operator":
		return true
	}
	platform.Error(w, 403, "Only operators and administrators change notification policies")
	return false
}

var policyLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// checkPolicy checks a tree: matchers, receivers, intervals that exist,
// and its size.
func checkPolicy(p Policy, depth int, intervals map[string]bool, count *int) string {
	*count++
	if depth > 10 || *count > 500 {
		return "A policy tree may be 10 levels deep and hold 500 policies"
	}
	for _, mt := range p.Matchers {
		if !policyLabel.MatchString(mt.Label) {
			return fmt.Sprintf("matcher label %q is not a label name", mt.Label)
		}
		switch mt.Op {
		case "=", "!=":
		case "=~", "!~":
			if _, err := regexp.Compile(mt.Value); err != nil {
				return fmt.Sprintf("matcher %s%s%q: not a regular expression", mt.Label, mt.Op, mt.Value)
			}
		default:
			return "matcher operators are =, !=, =~ and !~"
		}
	}
	for _, r := range p.Receivers {
		if _, err := uuid.Parse(r); err != nil {
			return fmt.Sprintf("receiver %q is not an Alerter ID", r)
		}
	}
	for _, n := range append(append([]string{}, p.MuteTimeIntervals...), p.ActiveTimeIntervals...) {
		if !intervals[n] {
			return fmt.Sprintf("there is no time interval %q", n)
		}
	}
	for _, c := range p.Routes {
		if msg := checkPolicy(c, depth+1, intervals, count); msg != "" {
			return msg
		}
	}
	return ""
}

func (m *Module) getPolicies(w http.ResponseWriter, r *http.Request) {
	t, _, err := m.loadPolicies(r.Context())
	if err != nil {
		platform.Error(w, 500, "The policies could not be read")
		return
	}
	if t.Root.Routes == nil {
		t.Root.Routes = []Policy{}
	}
	platform.JSON(w, 200, t)
}

func (m *Module) putPolicies(w http.ResponseWriter, r *http.Request) {
	if !canWritePolicies(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var in PolicyTree
	if !platform.Decode(w, r, &in) {
		return
	}
	cur, iv, err := m.loadPolicies(r.Context())
	if err != nil {
		platform.Error(w, 500, "The policies could not be read")
		return
	}
	if cur.ProvisionedFrom != "" {
		platform.Error(w, 409, "The policy tree is provisioned from "+cur.ProvisionedFrom+"; change it there")
		return
	}
	names := map[string]bool{}
	for n := range iv {
		names[n] = true
	}
	if len(in.Root.Matchers) > 0 {
		platform.Error(w, 400, "The root policy takes every alert; it has no matchers")
		return
	}
	if len(in.Root.MuteTimeIntervals) > 0 || len(in.Root.ActiveTimeIntervals) > 0 {
		platform.Error(w, 400, "Time intervals go on child policies, not the root")
		return
	}
	n := 0
	if msg := checkPolicy(in.Root, 0, names, &n); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if err := m.storePolicies(r.Context(), in.Root, in.Version, user(r).Username, ""); err != nil {
		if err == errConflict {
			platform.Error(w, 409, "The policies changed elsewhere; reload and try again")
			return
		}
		platform.Error(w, 500, "The policies could not be saved")
		return
	}
	m.audit(r, "observability.policies.update", "observability:policies", "success", map[string]any{"policies": n})
	t, _, _ := m.loadPolicies(r.Context())
	platform.JSON(w, 200, t)
}

// storePolicies saves the tree when version is the current one (0 for a
// first save).
func (m *Module) storePolicies(ctx context.Context, root Policy, version int, by, provisioned string) error {
	b, _ := json.Marshal(root)
	tag, err := m.DB.Exec(ctx, `INSERT INTO obs_notification_policies(id, tree, version, updated_by, provisioned_from, updated_at) VALUES(1,$1,1,$2,$4,now())
		ON CONFLICT(id) DO UPDATE SET tree=$1, version=obs_notification_policies.version+1, updated_by=$2, provisioned_from=$4, updated_at=now()
		WHERE obs_notification_policies.version=$3 OR $3 < 0`, b, by, version, provisioned)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errConflict
	}
	m.forgetPolicies()
	m.publishNow("/observe/policies")
	return nil
}

// PolicyTest asks where an alert with these labels would go.
type PolicyTest struct {
	Labels map[string]string `json:"labels"`
	At     *time.Time        `json:"at"`
}

func (m *Module) testPolicies(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in PolicyTest
	if !platform.Decode(w, r, &in) {
		return
	}
	t, iv, err := m.loadPolicies(r.Context())
	if err != nil {
		platform.Error(w, 500, "The policies could not be read")
		return
	}
	at := time.Now()
	if in.At != nil {
		at = *in.At
	}
	matches := t.Route(in.Labels, at, iv)
	receivers, held := deliver(matches)
	if !t.active() {
		matches, receivers, held = []RouteMatch{}, nil, false
	}
	if receivers == nil {
		receivers = []string{}
	}
	platform.JSON(w, 200, map[string]any{"active": t.active(), "matches": matches, "receivers": receivers, "held": held})
}

func (m *Module) listIntervals(w http.ResponseWriter, r *http.Request) {
	t, _, _ := m.loadPolicies(r.Context())
	used := map[string]int{}
	var count func(p Policy)
	count = func(p Policy) {
		for _, n := range append(append([]string{}, p.MuteTimeIntervals...), p.ActiveTimeIntervals...) {
			used[n]++
		}
		for _, c := range p.Routes {
			count(c)
		}
	}
	count(t.Root)
	rows, err := m.DB.Query(r.Context(), `SELECT id::text, name, intervals, provisioned_from, version, updated_at FROM obs_time_intervals ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "The time intervals could not be read")
		return
	}
	defer rows.Close()
	out := []TimeInterval{}
	for rows.Next() {
		var ti TimeInterval
		var b []byte
		if rows.Scan(&ti.ID, &ti.Name, &b, &ti.ProvisionedFrom, &ti.Version, &ti.UpdatedAt) == nil {
			_ = json.Unmarshal(b, &ti.TimeIntervals)
			ti.UsedBy = used[ti.Name]
			out = append(out, ti)
		}
	}
	platform.JSON(w, 200, out)
}

var intervalName = regexp.MustCompile(`^[^\x00-\x1f]{1,100}$`)

func checkIntervalInput(in TimeInterval) string {
	if !intervalName.MatchString(in.Name) || strings.TrimSpace(in.Name) != in.Name {
		return "name: 1 to 100 characters, without leading or trailing spaces"
	}
	if len(in.TimeIntervals) == 0 || len(in.TimeIntervals) > 50 {
		return "time_intervals: 1 to 50 intervals"
	}
	for i, s := range in.TimeIntervals {
		if err := checkInterval(s); err != nil {
			return fmt.Sprintf("time_intervals[%d]: %s", i, err)
		}
	}
	return ""
}

func (m *Module) saveInterval(w http.ResponseWriter, r *http.Request) {
	if !canWritePolicies(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in TimeInterval
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := checkIntervalInput(in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	b, _ := json.Marshal(in.TimeIntervals)
	id := r.PathValue("id")
	if id == "" {
		id = uuid.NewString()
		if _, err := m.DB.Exec(r.Context(), `INSERT INTO obs_time_intervals(id, name, intervals) VALUES($1,$2,$3)`, id, in.Name, b); err != nil {
			platform.Error(w, 409, "A time interval with this name exists")
			return
		}
		m.audit(r, "observability.time_interval.create", "time_interval:"+id, "success", map[string]any{"name": in.Name})
	} else {
		var oldName, prov string
		if err := m.DB.QueryRow(r.Context(), `SELECT name, provisioned_from FROM obs_time_intervals WHERE id::text=$1`, id).Scan(&oldName, &prov); err != nil {
			platform.Error(w, 404, "Time interval not found")
			return
		}
		if prov != "" {
			platform.Error(w, 409, "This time interval is provisioned from "+prov+"; change it there")
			return
		}
		if oldName != in.Name {
			t, _, _ := m.loadPolicies(r.Context())
			if usesInterval(t.Root, oldName) {
				platform.Error(w, 409, "Policies use this time interval by name; change them first")
				return
			}
		}
		tag, err := m.DB.Exec(r.Context(), `UPDATE obs_time_intervals SET name=$2, intervals=$3, version=version+1, updated_at=now() WHERE id::text=$1 AND version=$4`, id, in.Name, b, in.Version)
		if err != nil {
			platform.Error(w, 409, "A time interval with this name exists")
			return
		}
		if tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The time interval changed elsewhere; reload and try again")
			return
		}
		m.audit(r, "observability.time_interval.update", "time_interval:"+id, "success", map[string]any{"name": in.Name})
	}
	m.forgetPolicies()
	m.publishNow("/observe/time-intervals")
	platform.JSON(w, 200, map[string]string{"id": id})
}

func usesInterval(p Policy, name string) bool {
	if slices.Contains(p.MuteTimeIntervals, name) || slices.Contains(p.ActiveTimeIntervals, name) {
		return true
	}
	for _, c := range p.Routes {
		if usesInterval(c, name) {
			return true
		}
	}
	return false
}

func (m *Module) deleteInterval(w http.ResponseWriter, r *http.Request) {
	if !canWritePolicies(w, r) {
		return
	}
	id := r.PathValue("id")
	var name, prov string
	if err := m.DB.QueryRow(r.Context(), `SELECT name, provisioned_from FROM obs_time_intervals WHERE id::text=$1`, id).Scan(&name, &prov); err != nil {
		platform.Error(w, 404, "Time interval not found")
		return
	}
	if prov != "" {
		platform.Error(w, 409, "This time interval is provisioned from "+prov+"; remove it there")
		return
	}
	t, _, _ := m.loadPolicies(r.Context())
	if usesInterval(t.Root, name) {
		platform.Error(w, 409, "Policies use this time interval; take it off them first")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM obs_time_intervals WHERE id::text=$1`, id); err != nil {
		platform.Error(w, 500, "The time interval could not be deleted")
		return
	}
	m.audit(r, "observability.time_interval.delete", "time_interval:"+id, "success", map[string]any{"name": name})
	m.forgetPolicies()
	m.publishNow("/observe/time-intervals")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
