package recovery

import (
	"fmt"
	"maps"
	"net/http"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

var kindWords = map[string]string{"server": "Server", "stack": "Stack", "database": "Database", "proxmox-guest": "Proxmox Guest", "k8s-namespace": "Namespace"}

func kindWord(kind string) string {
	if w := kindWords[kind]; w != "" {
		return w
	}
	return "Service"
}

// minutes words an objective: 0 is not set.
func minutes(n int) string {
	switch {
	case n == 0:
		return "not set"
	case n%1440 == 0:
		return fmt.Sprintf("%d d", n/1440)
	case n%60 == 0:
		return fmt.Sprintf("%d h", n/60)
	}
	return fmt.Sprintf("%d min", n)
}

// reviewObjectives answers with what a change of objectives would do to
// each service, judged with the facts of the last collection: it takes the
// body of the change and saves nothing.
func (m *Module) reviewObjectives(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Changing recovery objectives needs the Recovery manage right")
		return
	}
	var in ObjectivesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	facts, current, ok := m.checkObjectives(w, r, in)
	if !ok {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB, int64(tenant.Of(ctx)))
	if err != nil {
		platform.Error(w, 500, "Could not review the objectives")
		return
	}
	next := maps.Clone(current)
	stale := 0
	for _, it := range in.Items {
		cur := current[it.ServiceKey]
		if cur.Version != it.Version {
			stale++
		}
		next[it.ServiceKey] = Objective{ServiceKey: it.ServiceKey, RTOMinutes: it.RTOMinutes, RPOMinutes: it.RPOMinutes, Site: strings.TrimSpace(it.Site),
			Notes: it.Notes, Excluded: it.Excluded, Version: cur.Version + 1}
	}
	see := m.seer(r)
	judge := func(objs map[string]Objective) (map[string]Judged, Readiness) {
		list, ready, _ := judged(facts, objs, s.rules(), m.now(), see)
		out := map[string]Judged{}
		for _, j := range list {
			out[j.Key] = j
		}
		return out, ready
	}
	before, was := judge(current)
	after, will := judge(next)
	names := map[string]string{}
	for _, f := range facts.Services {
		if f.Kind == "server" && see.Service(f) {
			names[f.ServerID] = f.Name
		}
	}

	out := platform.Review{Action: "Save Objectives"}
	out.Fact("Services", fmt.Sprint(len(in.Items)))
	if was.Score != nil && will.Score != nil {
		out.Fact("Readiness", fmt.Sprintf("%.0f now, %.0f after", *was.Score, *will.Score))
	}
	breached, unprotected, excluded := 0, 0, 0
	for _, it := range in.Items {
		b, a := before[it.ServiceKey], after[it.ServiceKey]
		cur := current[it.ServiceKey]
		detail := []string{}
		if it.RPOMinutes != cur.RPOMinutes {
			detail = append(detail, "RPO "+minutes(cur.RPOMinutes)+" to "+minutes(it.RPOMinutes))
		}
		if it.RTOMinutes != cur.RTOMinutes {
			detail = append(detail, "RTO "+minutes(cur.RTOMinutes)+" to "+minutes(it.RTOMinutes))
		}
		if site := strings.TrimSpace(it.Site); site != cur.Site {
			detail = append(detail, "Site "+orUnset(cur.Site)+" to "+orUnset(site))
		}
		if it.Notes != cur.Notes {
			detail = append(detail, "Notes changed")
		}
		switch {
		case it.Excluded && !cur.Excluded:
			detail = append(detail, "Excluded from readiness")
			excluded++
		case !it.Excluded && cur.Excluded:
			detail = append(detail, "Counted in readiness again")
		}
		effect := "change"
		if len(detail) == 0 {
			effect, detail = "skip", []string{"No change"}
		}
		if policies := protectors(a); policies != "" {
			detail = append(detail, "Backed up by "+policies)
		} else if a.Protection == "none" {
			detail = append(detail, "Nothing backs it up")
			unprotected++
		}
		if a.RPOStatus == "breached" && b.RPOStatus != "breached" {
			detail = append(detail, "Its newest copy is too old for the new RPO")
			breached++
		}
		where := names[a.ServerID]
		if where == a.Name {
			where = ""
		}
		out.Change(platform.ReviewChange{Name: a.Name, Kind: kindWord(a.Kind), Effect: effect, Detail: strings.Join(detail, ". "), Where: where})
	}
	if stale > 0 {
		out.Check("Unchanged since you opened them", platform.CheckUnmet, "Someone else changed the objectives of a service; reload and try again")
	} else {
		out.Check("Unchanged since you opened them", platform.CheckMet, "")
	}
	if breached > 0 {
		out.Check("Copies meet the RPO", platform.CheckWarning, count(breached, "service misses", "services miss")+" the new RPO at once")
	} else {
		out.Check("Copies meet the RPO", platform.CheckMet, "")
	}
	if unprotected > 0 {
		out.Check("Services are backed up", platform.CheckWarning, count(unprotected, "service has", "services have")+" no backup policy")
	}
	if breached > 0 && s.AlertRPO {
		out.Effect("Missed RPOs raise alerts at the next evaluation")
	}
	if excluded > 0 {
		out.Effect(count(excluded, "service is", "services are") + " no longer judged, and raises no recovery alerts")
	}
	out.Effect("Backup policies and their schedules do not change")
	out.Uses("Permission", "Recovery manage", "Objectives")
	platform.SendReview(w, out)
}

func orUnset(s string) string {
	if s == "" {
		return "not set"
	}
	return s
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// protectors names what copies a service's data, leaving out what the
// person may not open.
func protectors(j Judged) string {
	list, hidden := []string{}, 0
	for _, p := range j.Protectors {
		if p.Hidden || p.Name == "" {
			hidden++
			continue
		}
		list = append(list, p.Name)
	}
	if hidden > 0 {
		list = append(list, count(hidden, "policy you may not open", "policies you may not open"))
	}
	return strings.Join(list, ", ")
}
