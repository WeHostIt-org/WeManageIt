package deliverymetrics

import (
	"slices"
	"strconv"
	"testing"
	"time"
)

var monday = time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)

func at(hours float64) time.Time { return monday.Add(time.Duration(hours * float64(time.Hour))) }

type maker struct{ n int }

// deploy is a successful production deployment of service a, committed two
// hours earlier.
func (m *maker) deploy(hours float64, commit string, change ...func(*Deployment)) Deployment {
	m.n++
	c := at(hours - 2)
	d := Deployment{ID: "d" + strconv.Itoa(m.n), ServiceID: "a", Service: "a", Environment: "production", Kind: "compose.deploy", Label: "Deploy a", At: at(hours), State: "succeeded",
		Commit: commit, CommittedAt: &c, refs: refs{"stack-a", "server-1"}}
	for _, f := range change {
		f(&d)
	}
	return d
}

func incident(id string, opened, ended float64, stacks ...string) Incident {
	e := at(ended)
	s := e.Sub(at(opened)).Seconds()
	return Incident{ID: id, Severity: 2, OpenedAt: at(opened), RestoredAt: &e, RestoreSeconds: &s, stacks: stacks}
}

func whole() Filter { return Filter{From: at(-240), To: at(480)} }

func reasons(list []Deployment) map[string][]string {
	out := map[string][]string{}
	for _, x := range list {
		out[x.ID] = x.Failures
	}
	return out
}

func TestRollbacksAndHotfixes(t *testing.T) {
	var m maker
	list := []Deployment{
		m.deploy(0, "c1"),
		m.deploy(10, "c2"), // d2: rolled back by d3
		m.deploy(12, "c1"), // d3: an older commit again
		m.deploy(13, "c1"), // d4: the same commit, no change at all
		m.deploy(20, "c3"), // d5: followed by a hotfix
		m.deploy(22, "c4", func(d *Deployment) { d.Label = "Hotfix: totals" }),
		m.deploy(30, "c5", func(d *Deployment) { d.State = "failed" }),
	}
	d := DefaultDefinitions()
	classify(d, list, nil, nil)
	got := reasons(list)
	want := map[string][]string{"d1": {}, "d2": {"rollback"}, "d3": {}, "d4": {}, "d5": {"hotfix"}, "d6": {}, "d7": {"failed"}}
	for id, w := range want {
		if !slices.Equal(got[id], w) {
			t.Errorf("%s: %v, want %v", id, got[id], w)
		}
	}
	s := summarize(d, list, nil, whole())
	// A repeated commit and a failed deployment have no lead time; the
	// failed one is no deployment either, but it is a failed change.
	if s.Deployments != 6 || s.Lead.Count != 4 || *s.Lead.Value != 7200 || s.Failure.Count != 7 || s.Failed != 3 {
		t.Fatalf("%+v", s)
	}
	// Each reason can be turned off.
	d.Rollbacks, d.Hotfixes, d.FailedDeploys = false, false, false
	classify(d, list, nil, nil)
	if s = summarize(d, list, nil, whole()); s.Failed != 0 || *s.Failure.Value != 0 {
		t.Fatalf("%+v", s)
	}
}

// An event that arrives after later ones changes the numbers as if it had
// come in time.
func TestLateEvents(t *testing.T) {
	var m maker
	d := DefaultDefinitions()
	a, b, c := m.deploy(0, "c1"), m.deploy(10, "c2"), m.deploy(12, "c1")
	late := []Deployment{c, a, b}
	classify(d, late, nil, nil)
	if got := reasons(late); !slices.Equal(got["d2"], []string{"rollback"}) {
		t.Fatal(got)
	}
	without := []Deployment{a, c}
	classify(d, without, nil, nil)
	if s := summarize(d, without, nil, whole()); s.Failed != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestIncidents(t *testing.T) {
	var m maker
	d := DefaultDefinitions()
	other := func(x *Deployment) {
		x.ServiceID, x.Service, x.refs = "b", "b", refs{"stack-b", "server-1"}
	}
	list := []Deployment{m.deploy(0, "c1"), m.deploy(10, "c2"), m.deploy(11, "b1", other)}
	incidents := []Incident{
		// Two at once: both are restored, and one deployment is to blame.
		incident("i1", 12, 14, "stack-a"), incident("i2", 13, 19, "stack-a"),
		// It names only the server: the last deployment on it.
		incident("i3", 14, 15),
		// Too late to be the deployment's.
		incident("i4", 80, 90, "stack-a"),
		// Before every deployment.
		incident("i5", -5, -4, "stack-a"),
	}
	incidents[2].servers = []string{"server-1"}
	classify(d, list, incidents, []outage{{"stack-a", at(0.1)}, {"stack-a", at(3)}})
	got := reasons(list)
	if !slices.Equal(got["d1"], []string{"unhealthy"}) || !slices.Equal(got["d2"], []string{"incident"}) || !slices.Equal(got["d3"], []string{"incident"}) {
		t.Fatal(got)
	}
	by := map[string]string{}
	for _, i := range incidents {
		by[i.ID] = i.DeploymentID
	}
	if by["i1"] != "d2" || by["i2"] != "d2" || by["i3"] != "d3" || by["i4"] != "" || by["i5"] != "" {
		t.Fatal(by)
	}
	s := summarize(d, list, incidents, whole())
	if s.Incidents != 5 || *s.Restore.Value != 2*hour || s.Failed != 3 {
		t.Fatalf("%+v", s)
	}
	d.OnlyAfterDeploy = true
	if s = summarize(d, list, incidents, whole()); s.Incidents != 3 {
		t.Fatalf("%+v", s)
	}
	// An incident nothing is known about is in the whole, not in a part.
	d.OnlyAfterDeploy = false
	f := whole()
	f.Service = "a"
	if s = summarize(d, list, incidents, f); s.Incidents != 2 || s.Deployments != 2 {
		t.Fatalf("%+v", s)
	}
}

// Every number is the size, the share or the median of its own list.
func TestDrillDownAddsUp(t *testing.T) {
	var m maker
	d := DefaultDefinitions()
	list := []Deployment{}
	for i := range 200 {
		list = append(list, m.deploy(float64(i)*1.7, "c"+strconv.Itoa(i%60), func(x *Deployment) {
			x.ServiceID = []string{"a", "b", "c"}[i%3]
			x.Environment = []string{"production", "staging"}[i%2]
			if i%7 == 0 {
				x.State = "failed"
			}
			if i%11 == 0 {
				x.CommittedAt = nil
			}
		}))
	}
	incidents := []Incident{}
	for i := range 40 {
		incidents = append(incidents, incident("i"+strconv.Itoa(i), float64(i)*8, float64(i)*8+3, "stack-a"))
	}
	classify(d, list, incidents, nil)
	for _, f := range []Filter{whole(), {From: at(0), To: at(100), Service: "a"}, {From: at(0), To: at(100), Environment: "staging"}, {From: at(50), To: at(51)}} {
		s := summarize(d, list, incidents, f)
		all, failed := deployed(d, list, f, ""), deployed(d, list, f, "failed")
		if s.Deployments != len(deployed(d, list, f, Frequency)) || s.Lead.Count != len(deployed(d, list, f, LeadTime)) || s.Failure.Count != len(all) || s.Failed != len(failed) || s.Incidents != len(restored(d, incidents, f, false)) {
			t.Fatalf("%+v: %+v", f, s)
		}
		_, points := trend(d, list, incidents, f)
		n, bad, ended := 0, 0, 0
		for _, p := range points {
			n, bad, ended = n+p.Deployments, bad+p.Failed, ended+p.Incidents
		}
		if n != s.Deployments || bad != s.Failed || ended != s.Incidents {
			t.Fatalf("the trend has %d, %d and %d, the summary %+v", n, bad, ended, s)
		}
	}
	if all := deployed(d, list, whole(), ""); slices.ContainsFunc(all, func(x Deployment) bool { return x.Environment != "production" }) {
		t.Fatal("only production counts when no environment is chosen")
	}
}

// Days begin at midnight where the settings say, also when clocks change.
func TestTimeZones(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	from := time.Date(2026, 3, 28, 0, 0, 0, 0, berlin)
	f := Filter{From: from, To: time.Date(2026, 3, 31, 0, 0, 0, 0, berlin)}
	unit, parts := steps(f, berlin)
	if unit != "day" || len(parts) != 3 || parts[1].To.Sub(parts[1].From) != 23*time.Hour || !parts[2].To.Equal(f.To) {
		t.Fatal(unit, parts)
	}
	// 22:30 UTC on Sunday is already Monday there.
	var m maker
	list := []Deployment{m.deploy(0, "c1", func(d *Deployment) { d.At = time.Date(2026, 3, 29, 22, 30, 0, 0, time.UTC) })}
	d := DefaultDefinitions()
	classify(d, list, nil, nil)
	d.Timezone = "Europe/Berlin"
	if _, points := trend(d, list, nil, f); points[1].Deployments != 0 || points[2].Deployments != 1 {
		t.Fatalf("%+v", points)
	}
	d.Timezone = "UTC"
	if _, points := trend(d, list, nil, f); points[len(points)-1].Deployments != 0 {
		t.Fatalf("%+v", points)
	}
	if unit, parts = steps(Filter{From: monday, To: monday.AddDate(0, 0, 90)}, time.UTC); unit != "week" || parts[1].From.Weekday() != time.Monday {
		t.Fatal(unit, parts[1])
	}
	if unit, parts = steps(Filter{From: monday, To: monday.AddDate(1, 0, 0)}, time.UTC); unit != "month" || len(parts) != 13 || parts[1].From.Day() != 1 {
		t.Fatal(unit, len(parts))
	}
}

func TestBandsAndSpread(t *testing.T) {
	v := func(x float64, n int) Metric { return Metric{Value: &x, Count: n} }
	for _, c := range []struct {
		metric, band string
		m            Metric
	}{{Frequency, "top", v(3, 90)}, {Frequency, "medium", v(0.1, 9)}, {Frequency, "low", v(0.01, 9)}, {LeadTime, "high", v(3*day, 9)}, {Failure, "low", v(0.5, 10)},
		{Failure, "top", v(0, 10)}, {Restore, "top", v(600, 5)}, {Restore, "", v(600, 4)}, {Restore, "", Metric{}}} {
		if got := band(c.metric, c.m); got != c.band {
			t.Errorf("%s %+v: %q", c.metric, c.m, got)
		}
	}
	d := distribution([]float64{10 * day, 60, 2 * hour, 3 * hour, 40 * day})
	if *d.P50 != 3*hour || *d.Max != 40*day || d.Buckets[0].Count != 1 || d.Buckets[1].Count != 2 || d.Buckets[6].Count != 1 {
		t.Fatalf("%+v", d)
	}
}
