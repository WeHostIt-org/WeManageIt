// Package behave holds WeManageIt's statistical and behavioural detectors:
// beaconing, DNS anomalies, blocked DNS, scanning, exfiltration, sign-in
// anomalies, odd TLS certificates, cloud audit events and syslog patterns.
//
// The same code runs in Core, over what Core already stores, and offline in
// `wmi security hunt <path>` over log files on disk. Every finding is a
// lead, not a verdict: it names its technique, explains itself in plain
// words, carries the evidence rows it rests on and says what else could
// explain it.
//
// Input is hostile: log lines are written by whoever can reach a service.
// No regular expression is run over input, every string kept is cut to a
// bound and stripped of control characters, and every map has a ceiling,
// so a flood of distinct values costs bounded memory and time.
package behave

import (
	"math"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// SchemaVersion is the version of the finding and export format.
// Exports carry it as schema_version; it changes only when a field's
// meaning changes or a field is removed.
const SchemaVersion = 1

// Evidence kinds.
const (
	KindFlow   = "flow"
	KindDNS    = "dns"
	KindAuth   = "auth"
	KindTLS    = "tls"
	KindCloud  = "cloud"
	KindSyslog = "syslog"
	// KindDestination and KindProcess are corroborating signals from flows:
	// a destination not seen before and a process not seen before.
	KindDestination = "destination"
	KindProcess     = "process"
)

// Severities.
const (
	Low    = "low"
	Medium = "medium"
	High   = "high"
)

// Flow is a connection summary: Host is the machine the record is about
// (a Server's name or ID, or the address the log was written on), Src and
// Dst the two ends, Port the destination port.
type Flow struct {
	At       time.Time
	Host     string
	Src, Dst string
	Port     int
	Proto    string
	BytesOut int64
	BytesIn  int64
	Conns    int
	Process  string
}

// DNS is one query. Blocked marks a query a DNS filter refused.
type DNS struct {
	At      time.Time
	Host    string
	Client  string
	Name    string
	RCode   string
	Blocked bool
}

// Auth is one sign-in attempt. User may be empty when the source does not
// name the account (WeManageIt's own failed sign-ins do not).
type Auth struct {
	At     time.Time
	Host   string
	User   string
	Source string
	OK     bool
}

// Cert is a TLS certificate a server presented.
type Cert struct {
	At                  time.Time
	Host                string
	Server              string
	Name                string
	Subject, Issuer     string
	NotBefore, NotAfter time.Time
}

// Cloud is a cloud audit event in the shape CloudTrail uses.
type Cloud struct {
	At      time.Time
	Account string
	Actor   string
	Root    bool
	Action  string
	Source  string
	Error   string
	// MFA is "yes", "no" or "" when the event does not say.
	MFA string
}

// Syslog is one syslog or journal message.
type Syslog struct {
	At      time.Time
	Host    string
	Program string
	Message string
}

// Input is what the detectors read.
type Input struct {
	Flows  []Flow
	DNS    []DNS
	Auth   []Auth
	Certs  []Cert
	Cloud  []Cloud
	Syslog []Syslog
	// Truncated says a read hit its limit: some records were left out.
	Truncated bool
}

// Baseline is what was normal before the window: per-host daily outbound
// bytes, known sign-in sources per account, known destinations and
// processes. Days is how many days of history it covers. Reach counts, per
// destination address, the hosts that reached it during the baseline: a
// destination many hosts reached is shared software, judged on history so
// that what happens in the window cannot make itself look shared. Partial
// says a read hit its limit: a partial baseline never corroborates.
type Baseline struct {
	Days         int
	OutBytes     map[string][]int64
	AuthSources  map[string]map[string]bool
	Destinations map[string]bool
	Processes    map[string]bool
	Reach        map[string]int
	Partial      bool
}

// CountReach fills Reach from Destinations (host|address keys).
func (b *Baseline) CountReach() {
	b.Reach = map[string]int{}
	for k := range b.Destinations {
		if _, dst, ok := strings.Cut(k, "|"); ok && dst != "" {
			b.Reach[dst]++
		}
	}
}

// Exclusions are values no finding is made about.
type Exclusions struct {
	Networks []netip.Prefix
	Domains  []string
	Hosts    []string
	Users    []string
}

// Config chooses detectors and their thresholds.
type Config struct {
	// On names the detectors that run; nil runs the default ones.
	On           map[string]bool
	BaselineDays int
	Exclude      Exclusions
	Limits       Limits
	// Covers, when set, says whether a detector runs for a host (its
	// groups): findings it would not keep are left out before any limit
	// counts them.
	Covers func(detector, host string) bool
}

// Limits bound memory and output. MaxFindings bounds a run's findings,
// shared fairly between detectors (each keeps its best first, so one noisy
// detector or one client cannot crowd out the rest); MaxPerSubject bounds
// the findings about one subject across every detector.
type Limits struct {
	MaxKeys       int
	MaxPerKey     int
	MaxEvidence   int
	MaxFindings   int
	MaxPerSubject int
}

// DefaultLimits are used for any zero field.
var DefaultLimits = Limits{MaxKeys: 50000, MaxPerKey: 2000, MaxEvidence: 20, MaxFindings: 500, MaxPerSubject: 25}

func (l Limits) norm() Limits {
	if l.MaxKeys <= 0 {
		l.MaxKeys = DefaultLimits.MaxKeys
	}
	if l.MaxPerKey <= 0 {
		l.MaxPerKey = DefaultLimits.MaxPerKey
	}
	if l.MaxEvidence <= 0 {
		l.MaxEvidence = DefaultLimits.MaxEvidence
	}
	if l.MaxFindings <= 0 {
		l.MaxFindings = DefaultLimits.MaxFindings
	}
	if l.MaxPerSubject <= 0 {
		l.MaxPerSubject = DefaultLimits.MaxPerSubject
	}
	return l
}

// Evidence is one row a finding rests on.
type Evidence struct {
	At     time.Time         `json:"at"`
	Kind   string            `json:"kind"`
	Fields map[string]string `json:"fields"`
}

// Finding is a lead from one detector about one subject.
type Finding struct {
	SchemaVersion int      `json:"schema_version"`
	Key           string   `json:"key"`
	Detector      string   `json:"detector"`
	Title         string   `json:"title"`
	Technique     string   `json:"technique"`
	Kind          string   `json:"kind"`
	Severity      string   `json:"severity"`
	Capped        bool     `json:"capped"`
	Corroborated  []string `json:"corroborated"`
	Score         float64  `json:"score"`
	Host          string   `json:"host"`
	Subject       string   `json:"subject"`
	Peer          string   `json:"peer,omitempty"`
	// Detail tells findings about the same subject and peer apart (a port,
	// a magnitude); it is part of Key.
	Detail      string     `json:"detail,omitempty"`
	Summary     string     `json:"summary"`
	Explanation string     `json:"explanation"`
	Hints       []string   `json:"hints"`
	CannotSee   string     `json:"cannotSee"`
	From        time.Time  `json:"from"`
	To          time.Time  `json:"to"`
	Count       int        `json:"count"`
	Evidence    []Evidence `json:"evidence"`
}

// Status is a detector's state in one run.
type Status struct {
	Detector string `json:"detector"`
	// State is on, off, warming (its baseline is still being learned) or
	// no_data (nothing it reads was in the window).
	State    string `json:"state"`
	Events   int    `json:"events"`
	Findings int    `json:"findings"`
}

// Result is one run's output.
type Result struct {
	SchemaVersion int       `json:"schema_version"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	Findings      []Finding `json:"findings"`
	Detectors     []Status  `json:"detectors"`
	// Truncated is set when a bound dropped input.
	Truncated bool `json:"truncated"`
}

// Clean makes a string from a log safe to keep and show: control and
// format characters become spaces, invalid UTF-8 is replaced and the
// result is cut to max bytes on a character boundary.
func Clean(s string, max int) string {
	if max <= 0 {
		max = 200
	}
	if len(s) > max*4 {
		s = s[:max*4]
	}
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			r = ' '
		}
		if b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// excluded reports whether a value is on the exclusion list.
func (c *Config) excludedAddr(s string) bool {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return false
	}
	for _, p := range c.Exclude.Networks {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

func (c *Config) excludedDomain(name string) bool {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	for _, d := range c.Exclude.Domains {
		d = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(d), "."), "*.")
		if d != "" && (name == d || strings.HasSuffix(name, "."+d)) {
			return true
		}
	}
	return false
}

func (c *Config) excludedHost(h string) bool {
	return h != "" && slices.ContainsFunc(c.Exclude.Hosts, func(x string) bool { return strings.EqualFold(x, h) })
}

func (c *Config) excludedUser(u string) bool {
	return u != "" && slices.ContainsFunc(c.Exclude.Users, func(x string) bool { return strings.EqualFold(x, u) })
}

// run is one detection pass: the input, the config and the output.
type run struct {
	cfg      Config
	lim      Limits
	base     Baseline
	from, to time.Time
	// byDetector keeps each detector's best findings, at most MaxFindings
	// each; perSubject counts findings per subject.
	byDetector map[string][]Finding
	perSubject map[string]int
	findings   []Finding
	truncated  bool
}

func (r *run) on(name string) bool {
	if r.cfg.On == nil {
		d, ok := byName[name]
		return ok && !d.OptIn
	}
	return r.cfg.On[name]
}

// better orders findings: severity, then score.
func better(a, b Finding) bool {
	if x, y := sevRank(a.Severity), sevRank(b.Severity); x != y {
		return x > y
	}
	return a.Score > b.Score
}

// add records a finding, filling in what the detector's description says.
// A finding for a host the detector does not cover is left out; past a
// subject's quota it is dropped; past the detector's own limit it replaces
// that detector's weakest finding when it is better.
func (r *run) add(f Finding) {
	if r.cfg.Covers != nil && !r.cfg.Covers(f.Detector, f.Host) {
		return
	}
	d := byName[f.Detector]
	f.SchemaVersion = SchemaVersion
	f.Title, f.Technique, f.Kind = d.Title, d.Technique, d.Kind
	f.Explanation, f.Hints, f.CannotSee = d.Explain, d.Hints, d.CannotSee
	f.Host, f.Subject, f.Peer, f.Summary = Clean(f.Host, 200), Clean(f.Subject, 255), Clean(f.Peer, 255), Clean(f.Summary, 400)
	if f.Severity == "" {
		f.Severity = d.Severity
	}
	if d.Volume && f.Severity == High {
		f.Severity, f.Capped = Medium, true
	}
	if d.Volume {
		f.Capped = true
	}
	f.Score = math.Round(f.Score*100) / 100
	if math.IsNaN(f.Score) || math.IsInf(f.Score, 0) {
		f.Score = 0
	}
	f.Detail = Clean(f.Detail, 40)
	f.Key = f.Detector + "|" + f.Host + "|" + f.Subject + "|" + f.Peer
	if f.Detail != "" {
		f.Key += "|" + f.Detail
	}
	if len(f.Evidence) > r.lim.MaxEvidence {
		f.Evidence = f.Evidence[:r.lim.MaxEvidence]
	}
	for i := range f.Evidence {
		for k, v := range f.Evidence[i].Fields {
			f.Evidence[i].Fields[k] = Clean(v, 200)
		}
	}
	if f.Corroborated == nil {
		f.Corroborated = []string{}
	}
	if r.byDetector == nil {
		r.byDetector, r.perSubject = map[string][]Finding{}, map[string]int{}
	}
	subject := f.Subject
	if subject == "" {
		subject = f.Host
	}
	if r.perSubject[subject] >= r.lim.MaxPerSubject {
		r.truncated = true
		return
	}
	list := r.byDetector[f.Detector]
	if len(list) < r.lim.MaxFindings {
		if _, ok := r.perSubject[subject]; ok || len(r.perSubject) < r.lim.MaxKeys {
			r.perSubject[subject]++
		}
		r.byDetector[f.Detector] = append(list, f)
		return
	}
	r.truncated = true
	worst := 0
	for i := range list {
		if better(list[worst], list[i]) {
			worst = i
		}
	}
	if better(f, list[worst]) {
		old := list[worst].Subject
		if old == "" {
			old = list[worst].Host
		}
		r.perSubject[old]--
		r.perSubject[subject]++
		list[worst] = f
	}
}

// pick keeps at most MaxFindings of all findings: first each detector's
// best, up to a fair share, then the best of the rest.
func (r *run) pick() {
	var all []Finding
	for _, d := range Detectors {
		all = append(all, r.byDetector[d.Name]...)
	}
	sort.SliceStable(all, func(i, j int) bool { return better(all[i], all[j]) })
	if len(all) <= r.lim.MaxFindings {
		r.findings = all
		return
	}
	r.truncated = true
	share := max(1, r.lim.MaxFindings/max(1, len(r.byDetector)))
	taken := make([]bool, len(all))
	per := map[string]int{}
	var out []Finding
	for i, f := range all {
		if per[f.Detector] < share && len(out) < r.lim.MaxFindings {
			per[f.Detector]++
			taken[i] = true
			out = append(out, f)
		}
	}
	for i, f := range all {
		if !taken[i] && len(out) < r.lim.MaxFindings {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return better(out[i], out[j]) })
	r.findings = out
}

// Run runs the chosen detectors over in, for the window from..to, against
// a baseline. It never acts on what it finds.
func Run(in Input, base Baseline, cfg Config, from, to time.Time) Result {
	r := &run{cfg: cfg, lim: cfg.Limits.norm(), base: base, from: from, to: to, truncated: in.Truncated,
		byDetector: map[string][]Finding{}, perSubject: map[string]int{}}
	if r.cfg.BaselineDays <= 0 {
		r.cfg.BaselineDays = 14
	}
	var out []Status
	for _, d := range Detectors {
		st := Status{Detector: d.Name, State: "off"}
		if r.on(d.Name) {
			st.Events = d.events(in)
			switch {
			case st.Events == 0:
				st.State = "no_data"
			case d.Baseline && r.warming():
				st.State = "warming"
			default:
				st.State = "on"
				d.run(r, in)
			}
		}
		out = append(out, st)
	}
	// Corroboration looks at every finding kept, then the limit picks the
	// best of them fairly.
	for _, d := range Detectors {
		r.findings = append(r.findings, r.byDetector[d.Name]...)
	}
	r.corroborate(in)
	r.byDetector = map[string][]Finding{}
	for _, f := range r.findings {
		r.byDetector[f.Detector] = append(r.byDetector[f.Detector], f)
	}
	r.pick()
	counts := map[string]int{}
	for _, f := range r.findings {
		counts[f.Detector]++
	}
	for i := range out {
		out[i].Findings = counts[out[i].Detector]
	}
	if r.findings == nil {
		r.findings = []Finding{}
	}
	return Result{SchemaVersion: SchemaVersion, From: from, To: to, Findings: r.findings, Detectors: out, Truncated: r.truncated}
}

// WarmupDays is how many days of history a baseline needs before the
// detectors that use it make findings: half the baseline, at least 3.
func WarmupDays(baselineDays int) int {
	return max(3, baselineDays/2)
}

func (r *run) warming() bool { return r.base.Days < WarmupDays(r.cfg.BaselineDays) }

func sevRank(s string) int {
	switch s {
	case High:
		return 3
	case Medium:
		return 2
	}
	return 1
}

// corroborate raises a finding to high only when at least two signals of
// other kinds point at the same host or address: another detector's
// finding of another kind, a destination never seen before or a process
// never seen before. Timing or volume alone never makes a finding high.
func (r *run) corroborate(in Input) {
	signals := map[string]map[string]bool{}
	note := func(entity, kind string) {
		if entity == "" {
			return
		}
		if signals[entity] == nil {
			if len(signals) >= r.lim.MaxKeys {
				return
			}
			signals[entity] = map[string]bool{}
		}
		signals[entity][kind] = true
	}
	// A finding is about its subject and peer (addresses, accounts,
	// domains); the host it was seen on is shared by everything there, so
	// it does not corroborate on its own.
	for _, f := range r.findings {
		note(f.Subject, f.Kind)
		note(f.Peer, f.Kind)
	}
	if r.base.Days >= WarmupDays(r.cfg.BaselineDays) && !r.base.Partial {
		for _, fl := range in.Flows {
			if fl.Dst != "" && r.base.Destinations != nil && !r.base.Destinations[fl.Host+"|"+fl.Dst] {
				note(fl.Host+"|"+fl.Dst, KindDestination)
			}
			if fl.Process != "" && r.base.Processes != nil && !r.base.Processes[fl.Host+"|"+fl.Process] {
				note(fl.Host+"|"+fl.Dst, KindProcess)
			}
		}
	}
	for i := range r.findings {
		f := &r.findings[i]
		other := map[string]bool{}
		for _, e := range []string{f.Subject, f.Peer, f.Host + "|" + f.Peer} {
			for k := range signals[e] {
				if k != f.Kind {
					other[k] = true
				}
			}
		}
		kinds := make([]string, 0, len(other))
		for k := range other {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		f.Corroborated = kinds
		if len(kinds) >= 2 && f.Severity == Medium {
			// Other evidence agrees: the timing-or-volume cap no longer applies.
			f.Severity, f.Capped = High, false
		}
	}
}

// counter counts distinct values per key with both bounded.
type counter struct {
	lim       Limits
	sets      map[string]map[string]int
	truncated bool
}

func newCounter(l Limits) *counter { return &counter{lim: l, sets: map[string]map[string]int{}} }

func (c *counter) add(key, value string) {
	s := c.sets[key]
	if s == nil {
		if len(c.sets) >= c.lim.MaxKeys {
			c.truncated = true
			return
		}
		s = map[string]int{}
		c.sets[key] = s
	}
	if _, ok := s[value]; !ok && len(s) >= c.lim.MaxPerKey {
		c.truncated = true
		return
	}
	s[value]++
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func meanStd(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	m := sum / float64(len(xs))
	var v float64
	for _, x := range xs {
		v += (x - m) * (x - m)
	}
	return m, math.Sqrt(v / float64(len(xs)))
}

func ev(at time.Time, kind string, kv ...string) Evidence {
	f := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		f[kv[i]] = kv[i+1]
	}
	return Evidence{At: at.UTC(), Kind: kind, Fields: f}
}
