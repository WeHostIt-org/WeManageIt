package readiness

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// A check's state for one service.
const (
	Pass = "pass"
	Fail = "fail"
	// Unknown: Core could not tell. It counts as not met, so a score never
	// reads better than what is known.
	Unknown = "unknown"
	// NotApplicable: the check has nothing to say about the service, and
	// is left out of its score.
	NotApplicable = "not-applicable"
	// Exempt: someone took the service out of the check until a day, with
	// a reason. It is left out of the score.
	Exempt = "exempt"
	// Hidden is what a person sees who may not read the check's source.
	Hidden = "hidden"
)

// Facts are what one collection found out about a service: counts and
// times only, never the names of what they are about, so a card can be
// shown to anyone who may see the service. They are judged again on every
// read against the current settings and exemptions.
type Facts struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	Name      string `json:"name"`
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName"`
	// Tier is the service's criticality, 1 (most critical) to 4; 0 is not
	// set.
	Tier    int    `json:"tier"`
	Stage   string `json:"stage"`
	Project string `json:"project"`
	// Parts is how many things of the inventory make it up.
	Parts int `json:"parts"`

	Monitors       int `json:"monitors"`
	PausedMonitors int `json:"pausedMonitors"`
	RoutedMonitors int `json:"routedMonitors"`
	AlertingSLOs   int `json:"alertingSlos"`
	Escalations    int `json:"escalations"`
	SLOs           int `json:"slos"`
	Runbooks       int `json:"runbooks"`
	Docs           int `json:"docs"`
	OnCall         int `json:"onCall"`

	// Data are the pieces of the service that may hold data.
	Data []DataFacts `json:"data"`

	Units     int `json:"units"`
	Limited   int `json:"limited"`
	NoLimit   int `json:"noLimit"`
	Healthy   int `json:"healthChecked"`
	Unhealthy int `json:"noHealthCheck"`

	// Images are the running containers whose image a scan could cover,
	// Scanned those one did, Critical the open critical findings.
	Images   int `json:"images"`
	Scanned  int `json:"scanned"`
	Critical int `json:"critical"`

	Servers        int `json:"servers"`
	ServersChecked int `json:"serversChecked"`
	Exposures      int `json:"exposures"`

	Certificates        int        `json:"certificates"`
	InvalidCertificates int        `json:"invalidCertificates"`
	FirstExpiry         *time.Time `json:"firstExpiry"`

	// Secrets is nil while nothing manages secrets.
	Secrets *SecretFacts `json:"secrets"`
	// Off are the checks this installation cannot make, because the
	// feature they read is not served.
	Off []string `json:"off"`
}

// DataFacts is one piece of a service's data. State is known, stateless,
// none (no backup), partial or unknown.
type DataFacts struct {
	State      string     `json:"state"`
	LastCopy   *time.Time `json:"lastCopy"`
	LastTested *time.Time `json:"lastTested"`
}

// SecretFacts counts a service's secrets and those due for rotation.
type SecretFacts struct {
	Total   int `json:"total"`
	Overdue int `json:"overdue"`
}

// verdict is a check's answer: its state and one sentence saying why.
type verdict struct {
	state, detail string
}

// check is one built-in rule.
type check struct {
	Key, Name, Group, Description string
	// Fix says what to do about it; Link is where, with {id} for the
	// service's asset.
	Fix, Link string
	Weight    int
	judge     func(f Facts, s Settings, now time.Time) verdict
}

const day = 24 * time.Hour

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func hasHave(n int) string {
	if n == 1 {
		return "has"
	}
	return "have"
}

func some(n int, one, many, none string) verdict {
	if n > 0 {
		return verdict{Pass, plural(n, one, many)}
	}
	return verdict{Fail, none}
}

// Built are the built-in checks, in the order a card lists them.
var Built = []check{
	{Key: "owner", Name: "Owner", Group: "Ownership", Weight: 10,
		Description: "A team owns the service.",
		Fix:         "Set an owner team on the service.", Link: "#inventory/asset/{id}",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			if f.OwnerID == "" {
				return verdict{Fail, "No team owns it"}
			}
			return verdict{Pass, "Owned by a team"}
		}},
	{Key: "documentation", Name: "Documentation", Group: "Ownership", Weight: 5,
		Description: "A Docs page describes the service, or its inventory entry links to documentation.",
		Fix:         "Link a Docs page to the service, or add a link to it in the inventory.", Link: "#inventory/asset/{id}",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			return some(f.Docs, "page or link", "pages or links", "No Docs page or link describes it")
		}},
	{Key: "monitoring", Name: "Monitoring", Group: "Observability", Weight: 15,
		Description: "At least one active uptime monitor watches the service or a part of it.",
		Fix:         "Add a monitor for the service's address, or for one of its containers or stacks.", Link: "#Monitors",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			if f.Monitors == 0 && f.PausedMonitors > 0 {
				return verdict{Fail, "Every monitor of it is paused"}
			}
			return some(f.Monitors, "active monitor", "active monitors", "No monitor watches it")
		}},
	{Key: "alerts", Name: "Routed alerts", Group: "Observability", Weight: 10,
		Description: "Something raises alerts about the service and they reach someone: a monitor or an SLO alert with a working alerter, or an escalation policy.",
		Fix:         "Choose alerters on the service's monitor, or set an escalation policy on the service.", Link: "#Monitors",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			switch n := f.RoutedMonitors + f.AlertingSLOs; {
			case n > 0:
				return verdict{Pass, plural(n, "source of alerts reaches", "sources of alerts reach") + " someone"}
			case f.Monitors > 0 && f.Escalations > 0:
				return verdict{Pass, "Its alerts follow an escalation policy"}
			case f.Monitors > 0:
				return verdict{Fail, "Its monitors have no alerter that is on"}
			}
			return verdict{Fail, "Nothing raises alerts about it"}
		}},
	{Key: "slo", Name: "Service level", Group: "Observability", Weight: 5,
		Description: "A service level objective is defined for the service.",
		Fix:         "Create an SLO for the service.", Link: "#SLOs",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			return some(f.SLOs, "SLO", "SLOs", "No SLO is about it")
		}},
	{Key: "runbook", Name: "Runbook", Group: "Response", Weight: 10,
		Description: "A runbook says what to do when the service fails.",
		Fix:         "Attach a runbook to the service.", Link: "#inventory/asset/{id}",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			return some(f.Runbooks, "runbook", "runbooks", "No runbook is attached to it")
		}},
	{Key: "on-call", Name: "On-call", Group: "Response", Weight: 10,
		Description: "Someone is on call for the service: its owner team has an on-call schedule, or an escalation policy is set on it.",
		Fix:         "Create an on-call schedule for the owner team, or set an escalation policy on the service.", Link: "#On-call",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			switch {
			case f.OnCall > 0:
				return verdict{Pass, "Its team has " + plural(f.OnCall, "on-call schedule", "on-call schedules")}
			case f.Escalations > 0:
				return verdict{Pass, "An escalation policy is set on it"}
			case f.OwnerID == "":
				return verdict{Fail, "No team owns it, so nobody is on call"}
			}
			return verdict{Fail, "Its team has no on-call schedule"}
		}},
	{Key: "backup", Name: "Recent backup", Group: "Recovery", Weight: 15,
		Description: "All of the service's data has a successful backup within the time set in the settings. Services that keep no data are left out.",
		Fix:         "Add the service's volumes or Server to a backup policy, or repair the policy that fails.", Link: "#Backups",
		judge: func(f Facts, s Settings, now time.Time) verdict {
			total, missing, unknown, old := 0, 0, 0, 0
			for _, d := range f.Data {
				switch d.State {
				case "stateless":
					continue
				case "none", "partial":
					missing++
				case "unknown":
					unknown++
				default:
					if d.LastCopy == nil || now.Sub(*d.LastCopy) > time.Duration(s.BackupHours)*time.Hour {
						old++
					}
				}
				total++
			}
			switch {
			case total == 0:
				return verdict{NotApplicable, "It keeps no data that WeManageIt knows of"}
			case missing > 0:
				return verdict{Fail, fmt.Sprintf("%d of %s with data %s not fully backed up", missing, plural(total, "part", "parts"), isAre(missing))}
			case old > 0:
				return verdict{Fail, fmt.Sprintf("%d of %s with data %s no backup from the last %s", old, plural(total, "part", "parts"), hasHave(old), plural(s.BackupHours, "hour", "hours"))}
			case unknown > 0:
				return verdict{Unknown, fmt.Sprintf("Whether %d of %s with data %s backed up is not known", unknown, plural(total, "part", "parts"), isAre(unknown))}
			}
			return verdict{Pass, "All of its data was backed up in the last " + plural(s.BackupHours, "hour", "hours")}
		}},
	{Key: "restore-test", Name: "Restore test", Group: "Recovery", Weight: 10,
		Description: "A backup of all of the service's data was restored or verified within the time set in the settings.",
		Fix:         "Run a restore test of the backup policy, or schedule one.", Link: "#Backups",
		judge: func(f Facts, s Settings, now time.Time) verdict {
			total, never, old, unknown := 0, 0, 0, 0
			for _, d := range f.Data {
				switch {
				case d.State == "stateless":
					continue
				case d.State == "unknown":
					unknown++
				case d.LastTested == nil:
					never++
				case now.Sub(*d.LastTested) > time.Duration(s.RestoreTestDays)*day:
					old++
				}
				total++
			}
			switch {
			case total == 0:
				return verdict{NotApplicable, "It keeps no data that WeManageIt knows of"}
			case never > 0:
				return verdict{Fail, fmt.Sprintf("%d of %s with data %s never been restore-tested", never, plural(total, "part", "parts"), hasHave(never))}
			case old > 0:
				return verdict{Fail, "The last restore test is older than " + plural(s.RestoreTestDays, "day", "days")}
			case unknown > 0:
				return verdict{Unknown, "Whether its backups were tested is not known"}
			}
			return verdict{Pass, "Restore-tested in the last " + plural(s.RestoreTestDays, "day", "days")}
		}},
	{Key: "limits", Name: "Resource limits", Group: "Resilience", Weight: 5,
		Description: "Every container of the service has a memory limit, so one of them cannot take its Server down.",
		Fix:         "Set a memory limit in the Compose file or the workload.", Link: "#inventory/asset/{id}",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			return every(f.Units, f.Limited, f.NoLimit, "a memory limit")
		}},
	{Key: "health-check", Name: "Health check", Group: "Resilience", Weight: 5,
		Description: "Every container of the service has a health check.",
		Fix:         "Add a health check in the Compose file or a probe to the workload.", Link: "#inventory/asset/{id}",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			return every(f.Units, f.Healthy, f.Unhealthy, "a health check")
		}},
	{Key: "vulnerabilities", Name: "No critical vulnerabilities", Group: "Security", Weight: 15,
		Description: "The images the service runs were scanned and have no open critical vulnerability. Accepted and suppressed findings do not count.",
		Fix:         "Update the image, or decide about the finding.", Link: "#Vulnerabilities",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			switch {
			case f.Images == 0:
				return verdict{NotApplicable, "It runs no container that WeManageIt can scan"}
			case f.Critical > 0:
				return verdict{Fail, plural(f.Critical, "open critical vulnerability", "open critical vulnerabilities")}
			case f.Scanned < f.Images:
				return verdict{Unknown, fmt.Sprintf("%d of %s %s not been scanned", f.Images-f.Scanned, plural(f.Images, "image", "images"), hasHave(f.Images-f.Scanned))}
			}
			return verdict{Pass, "No open critical vulnerability"}
		}},
	{Key: "exposure", Name: "No unexpected exposure", Group: "Security", Weight: 10,
		Description: "The Servers the service runs on have no open exposure finding. Expected and suppressed ones do not count.",
		Fix:         "Close the port, or mark it as expected.", Link: "#Firewall",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			switch {
			case f.Servers == 0:
				return verdict{NotApplicable, "It runs on no Server that WeManageIt manages"}
			case f.Exposures > 0:
				return verdict{Fail, plural(f.Exposures, "open exposure finding", "open exposure findings") + " on its Servers"}
			case f.ServersChecked < f.Servers:
				return verdict{Unknown, fmt.Sprintf("%d of %s %s not been checked", f.Servers-f.ServersChecked, plural(f.Servers, "Server", "Servers"), hasHave(f.Servers-f.ServersChecked))}
			}
			return verdict{Pass, "No open exposure finding on its Servers"}
		}},
	{Key: "tls", Name: "Valid TLS", Group: "Security", Weight: 10,
		Description: "The certificates seen on the service's addresses verify and do not expire within the days set in the settings. Services without one are left out.",
		Fix:         "Renew or repair the certificate.", Link: "#Monitors",
		judge: func(f Facts, s Settings, now time.Time) verdict {
			switch {
			case f.Certificates == 0:
				return verdict{NotApplicable, "No certificate was seen on its addresses"}
			case f.InvalidCertificates > 0:
				return verdict{Fail, plural(f.InvalidCertificates, "certificate does not", "certificates do not") + " verify"}
			case f.FirstExpiry == nil:
				return verdict{Unknown, "When its certificate expires is not known"}
			case !f.FirstExpiry.After(now):
				return verdict{Fail, "A certificate expired on " + f.FirstExpiry.UTC().Format("2006-01-02")}
			case f.FirstExpiry.Before(now.Add(time.Duration(s.TLSDays) * day)):
				return verdict{Fail, "A certificate expires on " + f.FirstExpiry.UTC().Format("2006-01-02")}
			}
			return verdict{Pass, plural(f.Certificates, "certificate is", "certificates are") + " valid until " + f.FirstExpiry.UTC().Format("2006-01-02") + " or later"}
		}},
	{Key: "secrets", Name: "Secrets rotated", Group: "Security", Weight: 5,
		Description: "The service's secrets are rotated within their policy. Left out until WeManageIt manages the service's secrets.",
		Fix:         "Rotate the secrets that are due.", Link: "#inventory/asset/{id}",
		judge: func(f Facts, _ Settings, _ time.Time) verdict {
			switch {
			case f.Secrets == nil || f.Secrets.Total == 0:
				return verdict{NotApplicable, "WeManageIt manages no secret of it"}
			case f.Secrets.Overdue > 0:
				return verdict{Fail, plural(f.Secrets.Overdue, "secret is", "secrets are") + " due for rotation"}
			}
			return verdict{Pass, "Every secret is within its rotation policy"}
		}},
}

// every judges a check each container has to pass on its own. What a
// definition does not say stays unknown.
func every(units, with, without int, what string) verdict {
	switch {
	case units == 0:
		return verdict{NotApplicable, "It runs no container or workload that WeManageIt knows of"}
	case without > 0:
		return verdict{Fail, fmt.Sprintf("%d of %s %s not have %s", without, plural(units, "container", "containers"), map[bool]string{true: "does", false: "do"}[without == 1], what)}
	case with < units:
		return verdict{Unknown, fmt.Sprintf("Whether %d of %s %s %s is not known", units-with, plural(units, "container", "containers"), hasHave(units-with), what)}
	}
	return verdict{Pass, map[bool]string{true: "Its container has ", false: "Every container has "}[units == 1] + what}
}

// builtin finds a built-in check.
func builtin(key string) *check {
	for i := range Built {
		if Built[i].Key == key {
			return &Built[i]
		}
	}
	return nil
}

// Result is one check on a service's card.
type Result struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Group  string `json:"group"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Weight int    `json:"weight"`
	// Fix and Link say how to close the gap; empty when there is none.
	Fix  string `json:"fix,omitempty"`
	Link string `json:"link,omitempty"`
	// Exemption is the one that applies now, or the last one, ended or
	// expired, while the check is not met.
	Exemption *Exemption `json:"exemption,omitempty"`
}

// Card is a service's scorecard.
type Card struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName"`
	Tier      int    `json:"tier"`
	Stage     string `json:"stage"`
	Project   string `json:"project"`
	Score     int    `json:"score"`
	// Level is the level it has reached, nil below the lowest; Next is the
	// one above it, with what is missing.
	Level *LevelRef  `json:"level"`
	Next  *NextLevel `json:"next"`
	// Rank is Level's place, 0 for none and 1 for the lowest.
	Rank    int      `json:"rank"`
	Met     int      `json:"met"`
	Missing int      `json:"missing"`
	Exempt  int      `json:"exempt"`
	Checks  []Result `json:"checks"`
	// Shortfalls are the rules it falls short of.
	Shortfalls  []Shortfall `json:"shortfalls"`
	CollectedAt *time.Time  `json:"collectedAt"`
	// Change is how the score moved in a week; nil without a score from
	// then.
	Change *int `json:"change"`
}

// LevelRef names a level.
type LevelRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// NextLevel is the level above a service's own: the score it needs and the
// required checks it does not meet.
type NextLevel struct {
	LevelRef
	Score  int      `json:"score"`
	Checks []string `json:"checks"`
}

// Shortfall is a rule a service falls short of.
type Shortfall struct {
	RuleID string `json:"ruleId"`
	Rule   string `json:"rule"`
	Level  string `json:"level"`
	Blocks bool   `json:"blocks"`
}

// Judge scores one service: every check that applies has a weight, and
// the score is the share of that weight that is met. exempt holds the
// service's latest exemption by check; custom the custom checks with
// their last answers.
func Judge(f Facts, s Settings, exempt map[string]Exemption, custom []Check, rules []Rule, now time.Time) Card {
	c := Card{ID: f.ID, Name: f.Name, OwnerID: f.OwnerID, OwnerName: f.OwnerName, Tier: f.Tier, Stage: f.Stage, Project: f.Project,
		Checks: []Result{}, Shortfalls: []Shortfall{}}
	total, met := 0, 0
	states := map[string]string{}
	add := func(r Result) {
		if x, ok := exempt[r.Key]; ok && (r.State == Fail || r.State == Unknown) {
			x := x
			r.Exemption = &x
			if x.Active(now) {
				r.State = Exempt
			}
		}
		states[r.Key] = r.State
		switch r.State {
		case Pass:
			c.Met++
			met += r.Weight
			total += r.Weight
			r.Fix, r.Link = "", ""
		case Fail, Unknown:
			c.Missing++
			total += r.Weight
		case Exempt:
			c.Exempt++
		case NotApplicable:
			r.Fix, r.Link = "", ""
		}
		c.Checks = append(c.Checks, r)
	}
	for _, b := range Built {
		w := s.weight(b.Key)
		if w == 0 {
			continue
		}
		v := verdict{NotApplicable, "The feature this check reads is not available here"}
		if !slices.Contains(f.Off, b.Key) {
			v = b.judge(f, s, now)
		}
		add(Result{Key: b.Key, Name: b.Name, Group: b.Group, State: v.state, Detail: v.detail, Weight: w, Fix: b.Fix, Link: linkFor(b.Link, f.ID)})
	}
	for _, x := range custom {
		if !x.Enabled {
			continue
		}
		v := x.answer(f.ID)
		add(Result{Key: x.Key(), Name: x.Name, Group: "Custom", State: v.State, Detail: v.Detail, Weight: x.Weight, Fix: x.Fix, Link: linkFor(x.Link, f.ID)})
	}
	if total > 0 {
		// Rounded down, so 100 means everything is met.
		c.Score = int(math.Floor(float64(met) / float64(total) * 100))
	}
	for i, l := range s.Levels {
		short := []string{}
		for _, k := range l.Required {
			if st := states[k]; st == Fail || st == Unknown {
				short = append(short, k)
			}
		}
		if total > 0 && c.Score >= l.Score && len(short) == 0 {
			c.Level, c.Rank, c.Next = &LevelRef{l.ID, l.Name}, i+1, nil
			continue
		}
		// Levels build on each other: the first one missed is the next.
		c.Next = &NextLevel{LevelRef: LevelRef{l.ID, l.Name}, Score: l.Score, Checks: short}
		break
	}
	for _, r := range rules {
		if !r.Enabled || !slices.Contains(r.Tiers, f.Tier) {
			continue
		}
		need := s.rank(r.LevelID)
		if need > 0 && c.Rank < need {
			c.Shortfalls = append(c.Shortfalls, Shortfall{RuleID: r.ID, Rule: r.Name, Level: s.Levels[need-1].Name, Blocks: r.Block})
		}
	}
	return c
}

// failing are the keys of the checks a card does not meet.
func (c Card) failing() []string {
	out := []string{}
	for _, r := range c.Checks {
		if r.State == Fail || r.State == Unknown {
			out = append(out, r.Key)
		}
	}
	return out
}
