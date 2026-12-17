package recovery

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Facts are one collection of what protects each service in scope, as
// Core found it (facts.go). Pages judge them again on every read against
// the current objectives and settings (Judge), so a changed objective
// shows at once; the facts themselves change only when collected again.
type Facts struct {
	CollectedAt time.Time `json:"collectedAt"`
	// Inventory says whether the inventory had been collected: without it
	// only Servers are known.
	Inventory bool `json:"inventory"`
	// Problems are parts of the collection that failed; the services they
	// concern are marked unknown.
	Problems []string       `json:"problems"`
	Services []ServiceFacts `json:"services"`
	// Locations are the places copies are kept, other than the machine
	// they protect.
	Locations []Location `json:"locations"`
}

// Service states as collected.
const (
	// Known: the parts of the service's data and what copies each are
	// known (a part may have nothing copying it).
	Known = "known"
	// Unknown: Core could not tell (a server offline, a source that failed
	// to read); never judged as protected.
	Unknown = "unknown"
	// Stateless: the service keeps no data to back up.
	Stateless = "stateless"
	// Excluded: an administrator took the service out of scope.
	Excluded = "excluded"
)

// ServiceFacts are the facts about one service.
type ServiceFacts struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// AssetID is the service's inventory asset, "" when the inventory has
	// none (Servers in editions without the inventory).
	AssetID string `json:"assetId,omitempty"`
	// PermKind and PermID name the permission that guards the service.
	PermKind string `json:"permKind"`
	PermID   string `json:"permId"`
	// ServerID is the Server the service runs on, when known.
	ServerID string `json:"serverId,omitempty"`
	// Site and Criticality are set on the inventory asset.
	Site        string `json:"site,omitempty"`
	Criticality int    `json:"criticality,omitempty"`
	State       string `json:"state"`
	// Why says why the state is unknown or stateless.
	Why   string      `json:"why,omitempty"`
	Parts []PartFacts `json:"parts"`
	// DependsOn lists the services this one needs running first, from the
	// service map, by key.
	DependsOn []string `json:"dependsOn,omitempty"`
}

// PartFacts is one piece of a service's data and what copies it.
type PartFacts struct {
	Name    string        `json:"name"`
	Streams []StreamFacts `json:"streams"`
}

// StreamFacts is one thing that copies a part: a backup policy's source,
// a Proxmox guest's backups or a Kubernetes protection plan.
type StreamFacts struct {
	// Source is policy, proxmox or kubernetes; ID and Name identify the
	// policy, the guest or the plan; Detail is the policy's source.
	Source string `json:"source"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	// PermKind and PermID guard the stream's name: a person who may not
	// open it sees that something protects the service, not what.
	PermKind string `json:"permKind"`
	PermID   string `json:"permId"`
	// LastVerified is the latest evidence the data comes back: a passed
	// restore test, a successful verification or restore. Evidence names
	// its kind.
	LastVerified *time.Time `json:"lastVerified,omitempty"`
	Evidence     string     `json:"evidence,omitempty"`
	// Copies are the latest successful copy in each place that holds one.
	Copies []CopyFacts `json:"copies"`
}

// CopyFacts is a stream's latest successful copy in one place.
type CopyFacts struct {
	// Location identifies the place: a repository's ID, a Proxmox storage
	// or a cluster's snapshot class. Name and Kind describe it.
	Location string    `json:"location"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	At       time.Time `json:"at"`
	// SameMachine says the copy is kept on the machine it protects (a
	// local repository, a volume snapshot in the same cluster).
	SameMachine bool `json:"sameMachine,omitempty"`
}

// Objective is a service's recovery objectives. Zero minutes are not set.
type Objective struct {
	ID         string `json:"id"`
	ServiceKey string `json:"serviceKey"`
	RTOMinutes int    `json:"rtoMinutes"`
	RPOMinutes int    `json:"rpoMinutes"`
	Site       string `json:"site"`
	Notes      string `json:"notes"`
	// Excluded takes the service out of scope: it is listed, never judged
	// or counted in the score.
	Excluded  bool      `json:"excluded"`
	Version   int       `json:"version"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Rules are what judging needs from the settings.
type Rules struct {
	// TestDays is how recent a restore test must be.
	TestDays int
	// LocationSites maps a place copies are kept (Location.ID) to its site.
	LocationSites map[string]string
	// StaleAfter is how old facts may be before every service reads as
	// unknown.
	StaleAfter time.Duration
}

// Finding codes, in the order points are taken.
const (
	FindUnknown     = "unknown"
	FindNoBackup    = "no_backup"
	FindPartial     = "partial"
	FindNeverCopied = "never_copied"
	FindRPOBreach   = "rpo_breach"
	FindNoObjective = "no_objective"
	FindUntested    = "untested"
	FindTestStale   = "test_stale"
	FindSingleCopy  = "single_copy"
	FindSameSite    = "same_site"
	FindSiteUnknown = "site_unknown"
)

// Deduction is what a finding takes from a service's 100 points, and the
// label the score's explanation uses.
type Deduction struct {
	Code   string
	Points int
	Label  string
}

// Deductions are every finding's points, in the order they are taken; a
// service never loses more than 100.
var Deductions = []Deduction{
	{FindUnknown, 100, "Protection unknown"},
	{FindNoBackup, 100, "No backup"},
	{FindPartial, 70, "Part of the data not backed up"},
	{FindNeverCopied, 90, "Never backed up successfully"},
	{FindRPOBreach, 40, "Last copy older than the RPO"},
	{FindNoObjective, 15, "No RPO set"},
	{FindUntested, 30, "Never restore-tested"},
	{FindTestStale, 15, "Restore test too old"},
	{FindSingleCopy, 15, "Only one copy"},
	{FindSameSite, 15, "Every copy at the same site"},
	{FindSiteUnknown, 5, "Site of a copy not known"},
}

func deductionOf(code string) Deduction {
	for _, d := range Deductions {
		if d.Code == code {
			return d
		}
	}
	return Deduction{Code: code}
}

// Finding is one reason a service is less ready than it should be, with
// the points it took.
type Finding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Points   int    `json:"points"`
}

// Judged is a service as a page shows it.
type Judged struct {
	Key         string     `json:"key"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	ServerID    string     `json:"serverId,omitempty"`
	Criticality int        `json:"criticality,omitempty"`
	Objective   *Objective `json:"objective"`
	// Protection is protected (copies exist), partial, none, unknown or
	// stateless.
	Protection string `json:"protection"`
	Why        string `json:"why,omitempty"`
	// LastCopy is the newest copy of the stalest part: how old the data
	// would be after a restore. DataAgeMinutes is how old that is now.
	LastCopy       *time.Time `json:"lastCopy"`
	DataAgeMinutes *int       `json:"dataAgeMinutes"`
	// RPOStatus is met, breached, not-set or unknown.
	RPOStatus string `json:"rpoStatus"`
	// RTOStatus is not-measured until drills measure it (phase RO4), or
	// not-set.
	RTOStatus string `json:"rtoStatus"`
	// LastTested is the oldest of the parts' latest restore evidence;
	// TestStatus is tested, stale, never, unknown or not-needed.
	LastTested *time.Time `json:"lastTested"`
	TestStatus string     `json:"testStatus"`
	// Copies is the fewest places any part is kept; Sites the sites
	// known for them; SiteStatus is offsite, same-site, unknown or
	// not-needed.
	Copies     int      `json:"copies"`
	Sites      []string `json:"sites"`
	SiteStatus string   `json:"siteStatus"`
	Site       string   `json:"site"`
	// Protectors are the policies, guests and plans that copy the data.
	Protectors []Protector `json:"protectors"`
	Findings   []Finding   `json:"findings"`
	Score      int         `json:"score"`
}

// Protector is something that copies a service's data. Hidden is true
// when the person may not open it: its name is then left out.
type Protector struct {
	Source           string `json:"source"`
	ID               string `json:"id,omitempty"`
	Name             string `json:"name,omitempty"`
	Hidden           bool   `json:"hidden,omitempty"`
	permKind, permID string
}

// Judge judges one service against its objective and the rules at now.
// It never reads a service as better than its facts: what is unknown
// stays unknown and takes every point.
func Judge(s ServiceFacts, o *Objective, r Rules, collected, now time.Time) Judged {
	j := Judged{Key: s.Key, Kind: s.Kind, Name: s.Name, ServerID: s.ServerID, Criticality: s.Criticality, Objective: o,
		Sites: []string{}, Protectors: []Protector{}, Findings: []Finding{}, Site: s.Site}
	if o != nil && o.Site != "" {
		j.Site = o.Site
	}
	j.RTOStatus = "not-set"
	if o != nil && o.RTOMinutes > 0 {
		j.RTOStatus = "not-measured"
	}
	seen := map[string]bool{}
	for _, p := range s.Parts {
		for _, st := range p.Streams {
			k := st.Source + ":" + st.ID
			if !seen[k] {
				seen[k] = true
				j.Protectors = append(j.Protectors, Protector{Source: st.Source, ID: st.ID, Name: st.Name, permKind: st.PermKind, permID: st.PermID})
			}
		}
	}
	add := func(code, severity, message string) {
		j.Findings = append(j.Findings, Finding{Code: code, Severity: severity, Message: message})
	}
	state, why := s.State, s.Why
	if o != nil && o.Excluded {
		j.Protection, j.Why = Excluded, "Taken out of scope"
		j.RPOStatus, j.TestStatus, j.SiteStatus = "not-needed", "not-needed", "not-needed"
		j.Score = 100
		return j
	}
	if r.StaleAfter > 0 && now.Sub(collected) > r.StaleAfter {
		state, why = Unknown, "Facts were last collected "+collected.UTC().Format("2006-01-02 15:04")+" UTC, too long ago to rely on"
	}
	switch state {
	case Stateless:
		j.Protection, j.Why = Stateless, why
		j.RPOStatus, j.TestStatus, j.SiteStatus = "not-needed", "not-needed", "not-needed"
		j.Score = 100
		return j
	case Known:
	default:
		j.Protection, j.Why = Unknown, why
		if j.Why == "" {
			j.Why = "Core could not tell what protects it"
		}
		j.RPOStatus, j.TestStatus, j.SiteStatus = "unknown", "unknown", "unknown"
		add(FindUnknown, "critical", j.Why)
		score(&j)
		return j
	}
	// What is not copied at all.
	var uncovered []string
	for _, p := range s.Parts {
		if len(p.Streams) == 0 {
			uncovered = append(uncovered, p.Name)
		}
	}
	switch {
	case len(s.Parts) == 0 || len(uncovered) == len(s.Parts):
		j.Protection = "none"
		add(FindNoBackup, "critical", "No backup known to WeManageIt")
	case len(uncovered) > 0:
		j.Protection = "partial"
		add(FindPartial, "critical", "Not backed up: "+strings.Join(uncovered, ", "))
	default:
		j.Protection = "protected"
	}
	// Each part is as fresh as its newest copy anywhere and as tested as
	// its latest evidence; the service is as fresh, tested and spread as
	// its weakest part.
	var last, tested *time.Time
	never := false
	copies := -1
	var untestedParts []string
	sites := map[string]bool{}
	worstSite := ""
	for _, p := range s.Parts {
		if len(p.Streams) == 0 {
			// A finding of its own already; nothing copies or tests it.
			copies = 0
			continue
		}
		pLast, pTested, places, pSites, status := partFacts(p, r, j.Site)
		for _, site := range pSites {
			sites[site] = true
		}
		if pLast == nil {
			never = true
		} else if last == nil || pLast.Before(*last) {
			last = pLast
		}
		if copies < 0 || places < copies {
			copies = places
		}
		if pTested == nil {
			untestedParts = append(untestedParts, p.Name)
		} else if tested == nil || pTested.Before(*tested) {
			tested = pTested
		}
		if siteRank[status] > siteRank[worstSite] {
			worstSite = status
		}
	}
	j.Copies = max(copies, 0)
	for site := range sites {
		j.Sites = append(j.Sites, site)
	}
	sort.Strings(j.Sites)
	if never {
		last = nil
	}
	j.LastCopy = last
	if j.Protection != "none" && never {
		add(FindNeverCopied, "critical", "Covered, but never backed up successfully")
	}
	if last != nil {
		age := int(now.Sub(*last).Minutes())
		j.DataAgeMinutes = &age
	}
	// RPO.
	switch {
	case o == nil || o.RPOMinutes == 0:
		j.RPOStatus = "not-set"
		add(FindNoObjective, "info", "No RPO is set, so the age of its copies cannot be judged")
	case last == nil:
		j.RPOStatus = "breached"
		add(FindRPOBreach, "critical", fmt.Sprintf("No copy to restore; the RPO is %s", minutesText(o.RPOMinutes)))
	case now.Sub(*last) > time.Duration(o.RPOMinutes)*time.Minute:
		j.RPOStatus = "breached"
		add(FindRPOBreach, "warning", fmt.Sprintf("Last copy %s old; the RPO is %s", minutesText(*j.DataAgeMinutes), minutesText(o.RPOMinutes)))
	default:
		j.RPOStatus = "met"
	}
	// Restore evidence: every part copied needs its own.
	limit := time.Duration(max(r.TestDays, 1)) * 24 * time.Hour
	switch {
	case j.Protection == "none":
		j.TestStatus = "never"
		tested = nil
	case len(untestedParts) > 0 || tested == nil:
		j.TestStatus = "never"
		tested = nil
		what := "Never restore-tested"
		if len(untestedParts) > 0 && len(untestedParts) < len(s.Parts) {
			what = "Never restore-tested: " + strings.Join(untestedParts, ", ")
		}
		add(FindUntested, "warning", what)
	case now.Sub(*tested) > limit:
		j.TestStatus = "stale"
		add(FindTestStale, "warning", fmt.Sprintf("Last restore evidence %s, more than %d days ago", tested.UTC().Format("2006-01-02"), r.TestDays))
	default:
		j.TestStatus = "tested"
	}
	j.LastTested = tested
	// Copies and sites, for what has copies.
	j.SiteStatus = "unknown"
	if j.Protection != "none" && !never {
		if j.Copies <= 1 {
			add(FindSingleCopy, "warning", "Only one copy is kept")
		}
		switch worstSite {
		case "same-site":
			j.SiteStatus = "same-site"
			add(FindSameSite, "warning", "Every copy of some data is kept at "+j.Site+", the service's own site")
		case "unknown":
			if j.Site == "" {
				add(FindSiteUnknown, "info", "The service's site is not set, so copies at the same site cannot be found")
			} else {
				add(FindSiteUnknown, "info", "The site of a copy is not known")
			}
		case "offsite":
			j.SiteStatus = "offsite"
		}
	}
	score(&j)
	return j
}

// siteRank orders a part's site status from best to worst: a part with no
// copy known to be elsewhere is unknown, and one whose every copy is known
// to be at the service's own site is the worst.
var siteRank = map[string]int{"": 0, "offsite": 1, "unknown": 2, "same-site": 3}

// partFacts reads one copied part: its newest copy, its latest restore
// evidence, how many places hold it, the sites known for them, and its
// site status (offsite when a copy is known to be at another site than
// site, same-site when every copy is known to be at site, else unknown).
func partFacts(p PartFacts, r Rules, site string) (last, tested *time.Time, places int, sites []string, status string) {
	where := map[string]bool{}
	known := map[string]bool{}
	off, unknown := false, site == ""
	for _, st := range p.Streams {
		for _, c := range st.Copies {
			at := c.At
			if last == nil || at.After(*last) {
				last = &at
			}
			where[c.Location] = true
			cs := r.LocationSites[c.Location]
			if c.SameMachine {
				cs = site
			}
			if cs == "" {
				unknown = true
				continue
			}
			known[cs] = true
			if site != "" && cs != site {
				off = true
			}
		}
		if st.LastVerified != nil && (tested == nil || st.LastVerified.After(*tested)) {
			v := *st.LastVerified
			tested = &v
		}
	}
	for s := range known {
		sites = append(sites, s)
	}
	sort.Strings(sites)
	switch {
	case off:
		status = "offsite"
	case unknown || len(where) == 0:
		status = "unknown"
	default:
		status = "same-site"
	}
	return last, tested, len(where), sites, status
}

// score takes each finding's points in the order of Deductions, never
// more than the service has left.
func score(j *Judged) {
	left := 100
	order := map[string]int{}
	for i, d := range Deductions {
		order[d.Code] = i
	}
	slices.SortStableFunc(j.Findings, func(a, b Finding) int { return order[a.Code] - order[b.Code] })
	for i := range j.Findings {
		p := min(deductionOf(j.Findings[i].Code).Points, left)
		j.Findings[i].Points = p
		left -= p
	}
	j.Score = left
}

// Loss is the points one finding took across the services judged.
type Loss struct {
	Code     string  `json:"code"`
	Label    string  `json:"label"`
	Points   float64 `json:"points"`
	Services int     `json:"services"`
}

// Readiness is the readiness score of the services a person can see that
// need their data back (not stateless, not taken out of scope): the
// mean of their scores, and every point lost, by finding. Score is nil
// when there is nothing to judge. The losses add up to 100 minus the
// score exactly (to one decimal).
type Readiness struct {
	Score    *float64 `json:"score"`
	Services int      `json:"services"`
	Losses   []Loss   `json:"losses"`
}

// Score computes readiness. Each loss is rounded to one decimal by the
// largest remainder, so they add up to exactly what the score lost.
func Score(js []Judged) Readiness {
	out := Readiness{Losses: []Loss{}, Services: len(js)}
	if len(js) == 0 {
		return out
	}
	lost := map[string]int{}
	count := map[string]int{}
	total := 0
	for _, j := range js {
		total += j.Score
		for _, f := range j.Findings {
			if f.Points > 0 {
				lost[f.Code] += f.Points
				count[f.Code]++
			}
		}
	}
	n := len(js)
	// Work in tenths of a point: the score lost, rounded, is shared out.
	lostTenths := int(math.Round(float64(n*100-total) * 10 / float64(n)))
	scoreValue := float64(1000-lostTenths) / 10
	out.Score = &scoreValue
	type part struct {
		code   string
		floor  int
		remain float64
	}
	parts := []part{}
	sum := 0
	for _, d := range Deductions {
		if lost[d.Code] == 0 {
			continue
		}
		exact := float64(lost[d.Code]) * 10 / float64(n)
		f := int(math.Floor(exact))
		parts = append(parts, part{d.Code, f, exact - float64(f)})
		sum += f
	}
	order := make([]int, len(parts))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return parts[order[a]].remain > parts[order[b]].remain })
	for i := 0; sum < lostTenths && i < len(order); i++ {
		parts[order[i]].floor++
		sum++
	}
	for _, p := range parts {
		out.Losses = append(out.Losses, Loss{Code: p.code, Label: deductionOf(p.code).Label, Points: float64(p.floor) / 10, Services: count[p.code]})
	}
	return out
}

// minutesText is a duration in minutes in words.
func minutesText(m int) string {
	switch {
	case m < 120:
		return fmt.Sprintf("%d min", m)
	case m < 48*60:
		return fmt.Sprintf("%d h", m/60)
	default:
		return fmt.Sprintf("%d days", m/(24*60))
	}
}
