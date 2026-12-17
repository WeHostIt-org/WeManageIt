package recovery

import (
	"math"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time { t := now.Add(-d); return &t }

func copyAt(loc string, d time.Duration) CopyFacts {
	return CopyFacts{Location: loc, Name: loc, Kind: "restic", At: now.Add(-d)}
}

func stream(tested *time.Time, copies ...CopyFacts) StreamFacts {
	return StreamFacts{Source: "policy", ID: "p1", Name: "Nightly", PermKind: "backup-policy", PermID: "p1", LastVerified: tested, Copies: copies}
}

func service(parts ...PartFacts) ServiceFacts {
	return ServiceFacts{Key: "stack:s1", Kind: "stack", Name: "Shop", State: Known, Parts: parts}
}

var rules = Rules{TestDays: 30, LocationSites: map[string]string{"r1": "north", "r2": "south"}, StaleAfter: 90 * time.Minute}

func codes(j Judged) map[string]int {
	out := map[string]int{}
	for _, f := range j.Findings {
		out[f.Code] = f.Points
	}
	return out
}

func objective(rpo int) *Objective {
	return &Objective{ServiceKey: "stack:s1", RPOMinutes: rpo, RTOMinutes: 60, Site: "north"}
}

func TestFullyReadyServiceKeepsEveryPoint(t *testing.T) {
	s := service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(48*time.Hour), copyAt("r1", time.Hour), copyAt("r2", 2*time.Hour))}})
	j := Judge(s, objective(240), rules, now.Add(-time.Minute), now)
	if j.Score != 100 || len(j.Findings) != 0 {
		t.Fatalf("want a full score, got %d %+v", j.Score, j.Findings)
	}
	if j.Protection != "protected" || j.RPOStatus != "met" || j.TestStatus != "tested" || j.SiteStatus != "offsite" || j.Copies != 2 {
		t.Fatalf("unexpected judgement %+v", j)
	}
	if j.RTOStatus != "not-measured" {
		t.Fatalf("RTO is only measured by drills, got %q", j.RTOStatus)
	}
}

func TestUnknownNeverReadsAsFine(t *testing.T) {
	s := service()
	s.State, s.Why = Unknown, "Server offline"
	j := Judge(s, objective(60), rules, now, now)
	if j.Score != 0 || j.Protection != Unknown || j.RPOStatus != "unknown" || j.TestStatus != "unknown" {
		t.Fatalf("unknown must take every point, got %+v", j)
	}
	if codes(j)[FindUnknown] != 100 {
		t.Fatalf("the unknown finding explains the loss: %+v", j.Findings)
	}
	// Stale facts make a protected service unknown too.
	ok := service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}})
	j = Judge(ok, objective(240), rules, now.Add(-3*time.Hour), now)
	if j.Protection != Unknown || j.Score != 0 {
		t.Fatalf("stale facts must read as unknown, got %+v", j)
	}
}

func TestNoBackupAndPartial(t *testing.T) {
	j := Judge(service(PartFacts{Name: "data", Streams: []StreamFacts{}}), objective(60), rules, now, now)
	if j.Protection != "none" || j.Score != 0 || codes(j)[FindNoBackup] != 100 {
		t.Fatalf("no backup must take every point, got %+v", j)
	}
	if j.RPOStatus != "breached" {
		t.Fatalf("nothing to restore breaches the RPO, got %q", j.RPOStatus)
	}
	// No parts at all (nothing known to keep) is not protected either.
	if j := Judge(service(), nil, rules, now, now); j.Protection != "none" || j.Score != 0 {
		t.Fatalf("a service with no known data is not protected, got %+v", j)
	}
	p := service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}}, PartFacts{Name: "uploads", Streams: []StreamFacts{}})
	j = Judge(p, objective(240), rules, now, now)
	if j.Protection != "partial" || codes(j)[FindPartial] != 70 {
		t.Fatalf("partial coverage, got %+v", j)
	}
	if j.Copies != 0 {
		t.Fatalf("a part with no copy makes the fewest copies zero, got %d", j.Copies)
	}
}

func TestRPOUsesTheStalestPart(t *testing.T) {
	s := service(
		PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", 30*time.Minute), copyAt("r2", 30*time.Minute))}},
		PartFacts{Name: "files", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", 10*time.Hour), copyAt("r2", 9*time.Hour))}},
	)
	j := Judge(s, objective(240), rules, now, now)
	if j.RPOStatus != "breached" || codes(j)[FindRPOBreach] != 40 {
		t.Fatalf("the stalest part decides the RPO, got %+v", j)
	}
	if j.DataAgeMinutes == nil || *j.DataAgeMinutes != 9*60 {
		t.Fatalf("data age is the stalest part's newest copy, got %v", j.DataAgeMinutes)
	}
	// A part covered but never copied: no copy to restore.
	s = service(PartFacts{Name: "db", Streams: []StreamFacts{stream(nil)}})
	j = Judge(s, objective(240), rules, now, now)
	if codes(j)[FindNeverCopied] == 0 || j.LastCopy != nil || j.RPOStatus != "breached" {
		t.Fatalf("never copied, got %+v", j)
	}
}

func TestNoObjectiveCostsPoints(t *testing.T) {
	s := service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}})
	o := objective(0)
	j := Judge(s, o, rules, now, now)
	if j.RPOStatus != "not-set" || codes(j)[FindNoObjective] != 15 || j.Score != 85 {
		t.Fatalf("no RPO, got %+v", j)
	}
	if j := Judge(s, nil, rules, now, now); j.RTOStatus != "not-set" || j.RPOStatus != "not-set" {
		t.Fatalf("no objective at all, got %+v", j)
	}
}

func TestRestoreEvidence(t *testing.T) {
	// No evidence on one part: never tested.
	s := service(
		PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}},
		PartFacts{Name: "files", Streams: []StreamFacts{stream(nil, copyAt("r1", time.Hour), copyAt("r2", time.Hour))}},
	)
	j := Judge(s, objective(240), rules, now, now)
	if j.TestStatus != "never" || codes(j)[FindUntested] != 30 || j.LastTested != nil {
		t.Fatalf("every part needs its own evidence, got %+v", j)
	}
	// Evidence older than the limit.
	s = service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(40*24*time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}})
	j = Judge(s, objective(240), rules, now, now)
	if j.TestStatus != "stale" || codes(j)[FindTestStale] != 15 {
		t.Fatalf("old evidence, got %+v", j)
	}
}

func TestCopiesAndSites(t *testing.T) {
	// One copy, at another site.
	s := service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r2", time.Hour))}})
	j := Judge(s, objective(240), rules, now, now)
	if codes(j)[FindSingleCopy] != 15 || j.SiteStatus != "offsite" {
		t.Fatalf("single offsite copy, got %+v", j)
	}
	// Two copies, both at the service's own site.
	r := rules
	r.LocationSites = map[string]string{"r1": "north", "r3": "north"}
	s = service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r3", time.Hour))}})
	j = Judge(s, objective(240), r, now, now)
	if j.SiteStatus != "same-site" || codes(j)[FindSameSite] != 15 {
		t.Fatalf("same site, got %+v", j)
	}
	// A copy on the machine itself counts as the service's own site.
	local := CopyFacts{Location: "l1", Kind: "local", At: now.Add(-time.Hour), SameMachine: true}
	s = service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), local)}})
	j = Judge(s, objective(240), rules, now, now)
	if j.SiteStatus != "same-site" {
		t.Fatalf("a local copy is at the same site, got %+v", j)
	}
	// Copies whose site is not known are not offsite.
	s = service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("x1", time.Hour), copyAt("x2", time.Hour))}})
	j = Judge(s, objective(240), rules, now, now)
	if j.SiteStatus != "unknown" || codes(j)[FindSiteUnknown] != 5 {
		t.Fatalf("unknown site, got %+v", j)
	}
	// Without the service's site, nothing can be offsite.
	o := objective(240)
	o.Site = ""
	s = service(PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}})
	j = Judge(s, o, rules, now, now)
	if j.SiteStatus != "unknown" {
		t.Fatalf("no service site, got %+v", j)
	}
	// Offsite only when every part has a copy elsewhere.
	s = service(
		PartFacts{Name: "db", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}},
		PartFacts{Name: "files", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour))}},
	)
	j = Judge(s, objective(240), rules, now, now)
	if j.SiteStatus != "same-site" || j.Copies != 1 {
		t.Fatalf("the weakest part decides, got %+v", j)
	}
}

func TestPointsNeverExceedOneHundred(t *testing.T) {
	s := service(PartFacts{Name: "db", Streams: []StreamFacts{stream(nil)}}, PartFacts{Name: "x", Streams: []StreamFacts{}})
	j := Judge(s, nil, rules, now, now)
	total := 0
	for _, f := range j.Findings {
		total += f.Points
	}
	if total != 100 || j.Score != 0 {
		t.Fatalf("points add up to 100 at most, got %d (score %d)", total, j.Score)
	}
}

func TestExcludedAndStateless(t *testing.T) {
	o := objective(60)
	o.Excluded = true
	if j := Judge(service(), o, rules, now, now); j.Protection != Excluded || len(j.Findings) != 0 {
		t.Fatalf("excluded, got %+v", j)
	}
	s := service()
	s.State = Stateless
	if j := Judge(s, nil, rules, now, now); j.Protection != Stateless || len(j.Findings) != 0 {
		t.Fatalf("stateless, got %+v", j)
	}
}

func TestScoreExplainsEveryPoint(t *testing.T) {
	if r := Score(nil); r.Score != nil || len(r.Losses) != 0 {
		t.Fatalf("no services, no score: %+v", r)
	}
	// Three services: 100, 85 and 0 — thirds make rounding matter.
	full := Judged{Score: 100}
	noRPO := Judged{Score: 85, Findings: []Finding{{Code: FindNoObjective, Points: 15}}}
	unknown := Judged{Score: 0, Findings: []Finding{{Code: FindUnknown, Points: 100}}}
	r := Score([]Judged{full, noRPO, unknown})
	if r.Score == nil {
		t.Fatal("want a score")
	}
	sum := 0.0
	for _, l := range r.Losses {
		sum += l.Points
	}
	if math.Abs((100-*r.Score)-sum) > 1e-9 {
		t.Fatalf("losses %v add up to %v, the score lost %v", r.Losses, sum, 100-*r.Score)
	}
	if *r.Score != 61.7 {
		t.Fatalf("mean of 100, 85 and 0 is 61.7, got %v", *r.Score)
	}
	for _, n := range []int{7, 11, 13} {
		list := []Judged{}
		for i := 0; i < n; i++ {
			list = append(list, Judged{Score: 100 - 15 - 30, Findings: []Finding{{Code: FindNoObjective, Points: 15}, {Code: FindUntested, Points: 30}}})
		}
		list = append(list, unknown)
		r := Score(list)
		sum := 0.0
		for _, l := range r.Losses {
			sum += l.Points
		}
		if math.Abs((100-*r.Score)-sum) > 1e-9 {
			t.Fatalf("n=%d: losses add up to %v, score lost %v", n, sum, 100-*r.Score)
		}
	}
}

func TestJudgedFiltersAndCounts(t *testing.T) {
	f := Facts{CollectedAt: now, Services: []ServiceFacts{
		{Key: "server:a", Kind: "server", Name: "Alpha", PermKind: "server", PermID: "a", State: Known,
			Parts: []PartFacts{{Name: "files", Streams: []StreamFacts{stream(ago(time.Hour), copyAt("r1", time.Hour), copyAt("r2", time.Hour))}}}},
		{Key: "server:b", Kind: "server", Name: "Bravo", PermKind: "server", PermID: "b", State: Unknown},
		{Key: "stack:c", Kind: "stack", Name: "Charlie", PermKind: "stack", PermID: "c", State: Stateless},
	}}
	see := Seer{
		Service:   func(s ServiceFacts) bool { return s.PermID != "b" },
		Protector: func(kind, id string) bool { return false },
	}
	list, ready, counts := judged(f, map[string]Objective{}, rules, now, see)
	if len(list) != 2 || counts.Services != 2 || counts.Unknown != 0 || counts.Stateless != 1 {
		t.Fatalf("a hidden service is neither listed nor counted: %+v %+v", list, counts)
	}
	if ready.Services != 1 {
		t.Fatalf("only services that need their data back are scored, got %d", ready.Services)
	}
	for _, j := range list {
		for _, p := range j.Protectors {
			if !p.Hidden || p.Name != "" || p.ID != "" {
				t.Fatalf("a protector the person may not open is unnamed: %+v", p)
			}
		}
	}
}
