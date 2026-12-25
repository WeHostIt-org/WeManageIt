package deliverymetrics

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"
)

// Deployment is one finished deployment of a service to an environment.
type Deployment struct {
	ID          string `json:"id"`
	ServiceID   string `json:"serviceId"`
	Service     string `json:"service"`
	Team        string `json:"team"`
	Environment string `json:"environment"`
	// Source is core for WeManageIt's own deployments, otherwise the name
	// of the webhook source, or api.
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	// At is when it finished.
	At          time.Time  `json:"at"`
	State       string     `json:"state"`
	Commit      string     `json:"commit"`
	CommittedAt *time.Time `json:"committedAt"`
	URL         string     `json:"url"`
	JobID       string     `json:"jobId"`
	Rollback    bool       `json:"rollback"`
	Hotfix      bool       `json:"hotfix"`
	// Repeat is a commit this service already had there, so it brought no
	// new change and has no lead time.
	Repeat bool `json:"repeat"`
	// LeadSeconds is from the commit to the end of the deployment.
	LeadSeconds *float64 `json:"leadSeconds"`
	// Failures are the reasons it counts as a failed change: failed,
	// rollback, hotfix, incident or unhealthy.
	Failures []string `json:"failures"`

	refs refs
}

// refs are what a service runs on, to match incidents and alerts.
type refs struct{ stack, server string }

// Incident is an incident on a measured service.
type Incident struct {
	ID       string `json:"id"`
	Number   int64  `json:"number"`
	Title    string `json:"title"`
	Severity int    `json:"severity"`
	// ServiceID is empty for an incident no service is known for.
	ServiceID   string     `json:"serviceId"`
	Service     string     `json:"service"`
	Team        string     `json:"team"`
	Environment string     `json:"environment"`
	OpenedAt    time.Time  `json:"openedAt"`
	RestoredAt  *time.Time `json:"restoredAt"`
	// RestoreSeconds is from the start of the incident to its end.
	RestoreSeconds *float64 `json:"restoreSeconds"`
	// DeploymentID is the deployment it is counted against.
	DeploymentID string `json:"deploymentId"`

	stacks, servers []string
}

// Definitions say what the four numbers mean.
type Definitions struct {
	// Kinds are the execution kinds that count as deployments.
	Kinds []string `json:"kinds"`
	// Production are the environment names whose deployments count when no
	// environment is chosen. Untagged is the environment of a service
	// without one.
	Production []string `json:"production"`
	Untagged   string   `json:"untagged"`
	// What makes a deployment a failed change.
	FailedDeploys   bool `json:"failedDeploys"`
	Rollbacks       bool `json:"rollbacks"`
	Hotfixes        bool `json:"hotfixes"`
	IncidentHours   int  `json:"incidentHours"`
	UnhealthyMinute int  `json:"unhealthyMinutes"`
	// RollbackWords and HotfixWords mark a deployment by its title.
	RollbackWords []string `json:"rollbackWords"`
	HotfixWords   []string `json:"hotfixWords"`
	// Severity is the least severe incident that counts, 1 to 4. Restored
	// is resolved, or mitigated for an incident that was.
	Severity int    `json:"severity"`
	Restored string `json:"restored"`
	// OnlyAfterDeploy limits time to restore to incidents counted against
	// a deployment.
	OnlyAfterDeploy bool `json:"onlyAfterDeploy"`
	// Timezone is where days, weeks and months begin.
	Timezone string `json:"timezone"`
}

// DefaultDefinitions are generic ones, listed in docs/DELIVERY-METRICS.md.
func DefaultDefinitions() Definitions {
	return Definitions{
		Kinds:      []string{"compose.create", "compose.deploy", "git.deploy", "swarm.stack.deploy", "gitops.apply", "gitops.reconcile", "template.kubernetes", "container.replace", "updates.apply"},
		Production: []string{"production", "prod", "live"}, Untagged: "production",
		FailedDeploys: true, Rollbacks: true, Hotfixes: true, IncidentHours: 24, UnhealthyMinute: 15,
		RollbackWords: []string{"rollback", "roll back", "revert"}, HotfixWords: []string{"hotfix", "hot fix"},
		Severity: 4, Restored: "resolved", Timezone: "UTC",
	}
}

func (d Definitions) location() *time.Location {
	if l, err := time.LoadLocation(d.Timezone); err == nil {
		return l
	}
	return time.UTC
}

func mentions(text string, words []string) bool {
	text = strings.ToLower(text)
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, strings.ToLower(w)) })
}

// outage is an alert that a stack was unhealthy, or an incident's start.
type outage struct {
	stack string
	at    time.Time
}

// classify marks each deployment with its lead time and the reasons it
// counts as a failed change, and each incident with the deployment it is
// counted against. deploys must reach back far enough before the range for
// rollbacks to be recognised; both lists may be in any order, so an event
// that arrives late falls where it belongs.
func classify(d Definitions, deploys []Deployment, incidents []Incident, unhealthy []outage) {
	slices.SortStableFunc(deploys, func(a, b Deployment) int { return cmp.Or(a.At.Compare(b.At), strings.Compare(a.ID, b.ID)) })
	type line struct{ service, environment string }
	fail := func(x *Deployment, why string) {
		if !slices.Contains(x.Failures, why) {
			x.Failures = append(x.Failures, why)
		}
	}
	lines := map[line][]int{}
	for i := range deploys {
		x := &deploys[i]
		x.Failures = []string{}
		x.LeadSeconds, x.Repeat = nil, false
		if x.State == "failed" && d.FailedDeploys {
			fail(x, "failed")
		}
		if x.State != "succeeded" {
			continue
		}
		key := line{x.ServiceID, x.Environment}
		before := lines[key]
		x.Rollback = x.Rollback || mentions(x.Label, d.RollbackWords)
		x.Hotfix = x.Hotfix || mentions(x.Label, d.HotfixWords)
		if x.Commit != "" {
			for n, p := range before {
				if deploys[p].Commit != x.Commit {
					continue
				}
				x.Repeat = true
				// Going back to a commit that something else has replaced.
				if n < len(before)-1 && deploys[before[len(before)-1]].Commit != x.Commit {
					x.Rollback = true
				}
			}
		}
		if len(before) > 0 {
			last := &deploys[before[len(before)-1]]
			if x.Rollback && d.Rollbacks {
				fail(last, "rollback")
			}
			if x.Hotfix && d.Hotfixes {
				fail(last, "hotfix")
			}
		}
		if x.CommittedAt != nil && !x.Repeat && !x.Rollback {
			// A clock that is a little off gives zero, one far off nothing.
			if s := x.At.Sub(*x.CommittedAt).Seconds(); s >= -300 {
				s = max(s, 0)
				x.LeadSeconds = &s
			}
		}
		lines[key] = append(before, i)
	}
	// blame is the last deployment within the window before at that fits.
	blame := func(at time.Time, window time.Duration, fits func(*Deployment) bool) *Deployment {
		n, _ := slices.BinarySearchFunc(deploys, at, func(x Deployment, t time.Time) int {
			if x.At.After(t) {
				return 1
			}
			return -1
		})
		for i := n - 1; i >= 0 && at.Sub(deploys[i].At) <= window; i-- {
			if x := &deploys[i]; x.State == "succeeded" && fits(x) {
				return x
			}
		}
		return nil
	}
	for i := range incidents {
		in := &incidents[i]
		in.DeploymentID = ""
		if d.IncidentHours <= 0 {
			continue
		}
		window := time.Duration(d.IncidentHours) * time.Hour
		// Its own stack first; a server only when it names no stack.
		x := blame(in.OpenedAt, window, func(x *Deployment) bool {
			return (in.ServiceID != "" && x.ServiceID == in.ServiceID) || slices.Contains(in.stacks, x.refs.stack)
		})
		if x == nil && len(in.stacks) == 0 {
			x = blame(in.OpenedAt, window, func(x *Deployment) bool { return x.refs.server != "" && slices.Contains(in.servers, x.refs.server) })
		}
		if x != nil {
			fail(x, "incident")
			in.DeploymentID = x.ID
			if in.ServiceID == "" {
				in.ServiceID, in.Service, in.Team, in.Environment = x.ServiceID, x.Service, x.Team, x.Environment
			}
		}
	}
	if d.UnhealthyMinute > 0 {
		for _, u := range unhealthy {
			if x := blame(u.at, time.Duration(d.UnhealthyMinute)*time.Minute, func(x *Deployment) bool { return x.refs.stack != "" && x.refs.stack == u.stack }); x != nil {
				fail(x, "unhealthy")
			}
		}
	}
}

// Filter narrows what is measured.
type Filter struct {
	From, To    time.Time
	Service     string
	Team        string
	Environment string
}

func (f Filter) in(t time.Time) bool { return !t.Before(f.From) && t.Before(f.To) }

func (f Filter) covers(d Definitions, service, team, environment string) bool {
	if (f.Service != "" && f.Service != service) || (f.Team != "" && !strings.EqualFold(f.Team, team)) {
		return false
	}
	if f.Environment != "" {
		return strings.EqualFold(f.Environment, environment)
	}
	return slices.ContainsFunc(d.Production, func(p string) bool { return strings.EqualFold(p, environment) })
}

// The four metrics.
const (
	Frequency = "frequency"
	LeadTime  = "lead"
	Failure   = "failure"
	Restore   = "restore"
)

// deployed lists the deployments behind a metric: every number is worked
// out from exactly these, so a drill-down always adds up.
func deployed(d Definitions, all []Deployment, f Filter, metric string) []Deployment {
	out := []Deployment{}
	for _, x := range all {
		if !f.in(x.At) || !slices.Contains(d.Kinds, x.Kind) && x.Kind != External || !f.covers(d, x.ServiceID, x.Team, x.Environment) {
			continue
		}
		switch metric {
		case Frequency:
			if x.State != "succeeded" {
				continue
			}
		case LeadTime:
			if x.LeadSeconds == nil {
				continue
			}
		case "failed":
			if len(x.Failures) == 0 {
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

// restored lists the incidents behind time to restore: those that ended in
// the range. Overlapping incidents each count.
func restored(d Definitions, all []Incident, f Filter, open bool) []Incident {
	out := []Incident{}
	for _, x := range all {
		if x.Severity > d.Severity || (d.OnlyAfterDeploy && x.DeploymentID == "") {
			continue
		}
		if x.ServiceID == "" {
			// Nothing says whose it is: it counts for the whole only.
			if f.Service != "" || f.Team != "" || f.Environment != "" {
				continue
			}
		} else if !f.covers(d, x.ServiceID, x.Team, x.Environment) {
			continue
		}
		if x.RestoredAt != nil && f.in(*x.RestoredAt) || open && x.RestoredAt == nil && x.OpenedAt.Before(f.To) {
			out = append(out, x)
		}
	}
	return out
}

// Distribution is a spread of durations in seconds; an average alone hides
// the slow ones.
type Distribution struct {
	Count   int      `json:"count"`
	P50     *float64 `json:"p50"`
	P75     *float64 `json:"p75"`
	P90     *float64 `json:"p90"`
	Max     *float64 `json:"max"`
	Buckets []Bucket `json:"buckets"`
}

// Bucket counts durations up to Seconds (0 is everything longer).
type Bucket struct {
	Label   string  `json:"label"`
	Seconds float64 `json:"seconds"`
	Count   int     `json:"count"`
}

const (
	hour = 3600.0
	day  = 24 * hour
)

func distribution(values []float64) Distribution {
	d := Distribution{Count: len(values), Buckets: []Bucket{{"< 1 h", hour, 0}, {"1–4 h", 4 * hour, 0}, {"4–24 h", day, 0},
		{"1–3 d", 3 * day, 0}, {"3–7 d", 7 * day, 0}, {"7–30 d", 30 * day, 0}, {"> 30 d", 0, 0}}}
	values = slices.Sorted(slices.Values(values))
	for _, v := range values {
		for i := range d.Buckets {
			if b := &d.Buckets[i]; b.Seconds == 0 || v < b.Seconds {
				b.Count++
				break
			}
		}
	}
	d.P50, d.P75, d.P90, d.Max = percentile(values, 0.5), percentile(values, 0.75), percentile(values, 0.9), percentile(values, 1)
	return d
}

// percentile interpolates between the two nearest of sorted values.
func percentile(sorted []float64, p float64) *float64 {
	if len(sorted) == 0 {
		return nil
	}
	at := p * float64(len(sorted)-1)
	low := int(math.Floor(at))
	high := min(low+1, len(sorted)-1)
	v := sorted[low] + (sorted[high]-sorted[low])*(at-float64(low))
	return &v
}

// Metric is one of the four numbers.
type Metric struct {
	// Value is deployments a day, seconds (the median) or a share from 0
	// to 1; nil when there is nothing to work it out from.
	Value    *float64 `json:"value"`
	Previous *float64 `json:"previous"`
	// Count is how many events it is worked out from.
	Count int `json:"count"`
	// Band is the reference range the value falls in: top, high, medium or
	// low; empty for fewer than MinEvents events.
	Band string `json:"band"`
}

// MinEvents is the fewest events a band is given for.
const MinEvents = 5

// Summary holds the four metrics of some services over a range.
type Summary struct {
	Frequency Metric `json:"frequency"`
	Lead      Metric `json:"lead"`
	Failure   Metric `json:"failure"`
	Restore   Metric `json:"restore"`
	// Deployments, Failed and Incidents are the counts behind them.
	Deployments int `json:"deployments"`
	Failed      int `json:"failed"`
	Incidents   int `json:"incidents"`
}

func leads(list []Deployment) []float64 {
	out := []float64{}
	for _, x := range list {
		out = append(out, *x.LeadSeconds)
	}
	return out
}

func restores(list []Incident) []float64 {
	out := []float64{}
	for _, x := range list {
		if x.RestoreSeconds != nil {
			out = append(out, *x.RestoreSeconds)
		}
	}
	return out
}

func median(v []float64) *float64 { return percentile(slices.Sorted(slices.Values(v)), 0.5) }

func summarize(d Definitions, deploys []Deployment, incidents []Incident, f Filter) Summary {
	var s Summary
	ok, all := deployed(d, deploys, f, Frequency), deployed(d, deploys, f, "")
	days := f.To.Sub(f.From).Hours() / 24
	s.Deployments = len(ok)
	if days > 0 {
		v := float64(len(ok)) / days
		s.Frequency = Metric{Value: &v, Count: len(ok)}
	}
	l := leads(deployed(d, deploys, f, LeadTime))
	s.Lead = Metric{Value: median(l), Count: len(l)}
	for _, x := range all {
		if len(x.Failures) > 0 {
			s.Failed++
		}
	}
	s.Failure.Count = len(all)
	if len(all) > 0 {
		v := float64(s.Failed) / float64(len(all))
		s.Failure.Value = &v
	}
	r := restores(restored(d, incidents, f, false))
	s.Incidents = len(r)
	s.Restore = Metric{Value: median(r), Count: len(r)}
	s.Frequency.Band = band(Frequency, s.Frequency)
	s.Lead.Band = band(LeadTime, s.Lead)
	s.Failure.Band = band(Failure, s.Failure)
	s.Restore.Band = band(Restore, s.Restore)
	return s
}

// bands are the reference ranges, best first: the least frequency, and the
// most of the others. They are guidance (docs/DELIVERY-METRICS.md).
var bands = map[string][3]float64{
	Frequency: {1, 1.0 / 7, 1.0 / 30},
	LeadTime:  {day, 7 * day, 30 * day},
	Failure:   {0.05, 0.10, 0.15},
	Restore:   {hour, day, 7 * day},
}

func band(metric string, m Metric) string {
	if m.Value == nil || m.Count < MinEvents {
		return ""
	}
	for i, limit := range bands[metric] {
		if (metric == Frequency && *m.Value >= limit) || (metric != Frequency && *m.Value <= limit) {
			return [3]string{"top", "high", "medium"}[i]
		}
	}
	return "low"
}

// Point is a day, week or month of the trend.
type Point struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Deployments int       `json:"deployments"`
	Failed      int       `json:"failed"`
	Changes     int       `json:"changes"`
	LeadP50     *float64  `json:"leadP50"`
	RestoreP50  *float64  `json:"restoreP50"`
	Incidents   int       `json:"incidents"`
}

// steps cuts a range into days, weeks or months that begin at midnight in
// the zone, whatever its clocks do in between.
func steps(f Filter, loc *time.Location) (unit string, out []Filter) {
	days := f.To.Sub(f.From).Hours() / 24
	unit = "day"
	switch {
	case days > 190:
		unit = "month"
	case days > 35:
		unit = "week"
	}
	at := f.From.In(loc)
	y, m, d := at.Date()
	switch unit {
	case "week":
		d -= (int(at.Weekday()) + 6) % 7
	case "month":
		d = 1
	}
	for n := 0; n < 400; n++ {
		a, b := time.Date(y, m, d+n, 0, 0, 0, 0, loc), time.Date(y, m, d+n+1, 0, 0, 0, 0, loc)
		switch unit {
		case "week":
			a, b = time.Date(y, m, d+7*n, 0, 0, 0, 0, loc), time.Date(y, m, d+7*n+7, 0, 0, 0, 0, loc)
		case "month":
			a, b = time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, loc), time.Date(y, m+time.Month(n)+1, 1, 0, 0, 0, 0, loc)
		}
		if !a.Before(f.To) {
			break
		}
		g := f
		g.From, g.To = a, b
		if g.From.Before(f.From) {
			g.From = f.From
		}
		if g.To.After(f.To) {
			g.To = f.To
		}
		out = append(out, g)
	}
	return unit, out
}

func trend(d Definitions, deploys []Deployment, incidents []Incident, f Filter) (string, []Point) {
	unit, parts := steps(f, d.location())
	out := []Point{}
	for _, p := range parts {
		s := summarize(d, deploys, incidents, p)
		out = append(out, Point{p.From, p.To, s.Deployments, s.Failed, s.Failure.Count, s.Lead.Value, s.Restore.Value, s.Incidents})
	}
	return unit, out
}
