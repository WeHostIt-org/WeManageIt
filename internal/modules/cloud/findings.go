package cloud

import (
	"context"
	"net/http"
	"sort"
	"time"

	"wemanageit/internal/platform"
)

// Housekeeping (CP5): servers that are billed but may not be needed. These
// are findings to read, never changes: WeManageIt does not stop, resize or
// destroy anything because of them. Acting on one is a person's decision,
// through the guarded changes (or the provider's console for servers
// WeManageIt did not create).

// Idle thresholds: a server is idle when its average CPU stays below
// idleAverage and every reading below idlePeak, over readings that span at
// least idleSpan (the newest monitoring.UsagePerServer readings).
const (
	idleAverage = 5.0
	idlePeak    = 20.0
	idleSpan    = 12 * time.Hour
	idleLook    = 7 * 24 * time.Hour
)

// Resources unused this long, and snapshots older than snapshotOld, are
// findings.
const (
	unusedFor   = 24 * time.Hour
	snapshotOld = 90 * 24 * time.Hour
)

// Finding is one billed server or resource that may not be needed.
type Finding struct {
	// Kind: unmanaged (found in the account with no agent: not in the
	// Inventory), unknown (tagged as WeManageIt's but no record here proves
	// it), not_enrolled (created by WeManageIt; its agent never enrolled or
	// its outcome is unknown), stopped (off, still billed by the provider)
	// or idle (hardly used); and for resources volume_unused,
	// ip_unused and snapshot_old. ResourceID is set for those: asking to
	// delete one goes through Approvals.
	Kind       string `json:"kind"`
	ServerID   string `json:"serverId"`
	ResourceID string `json:"resourceId"`
	Name       string `json:"name"`
	Connection string `json:"connection"`
	ExternalID string `json:"externalId"`
	ServerKind string `json:"serverKind"`
	Status     string `json:"status"`
	Type       string `json:"type"`
	Location   string `json:"location"`
	Monthly    string `json:"monthly"`
	Currency   string `json:"currency"`
	Reason     string `json:"reason"`
}

// Findings are the housekeeping findings with their estimated monthly cost
// per currency.
type Findings struct {
	Findings    []Finding         `json:"findings"`
	Monthly     map[string]string `json:"monthly"`
	Restricted  bool              `json:"restricted"`
	GeneratedAt time.Time         `json:"generatedAt"`
}

func (m *Module) findings(ctx context.Context, readable []string) (Findings, error) {
	list, err := m.servers(ctx, ServerFilter{}, readable)
	if err != nil {
		return Findings{}, err
	}
	now := m.now().UTC()
	out := Findings{Findings: []Finding{}, Monthly: map[string]string{}, Restricted: readable != nil, GeneratedAt: now}
	// Readings for the servers linked to Servers, for idle.
	var envs []string
	for _, s := range list {
		if s.EnvironmentID != "" && s.Status == "running" {
			envs = append(envs, s.EnvironmentID)
		}
	}
	var usage map[string][]Sample
	if len(envs) > 0 && m.Samples != nil {
		usage, _ = m.Samples(ctx, envs, now.Add(-idleLook))
	}
	totals := map[string]int64{}
	for _, s := range list {
		f := Finding{ServerID: s.ID, Name: s.Name, Connection: s.Connection, ExternalID: s.ExternalID, ServerKind: s.Kind, Status: s.Status,
			Type: s.Type, Location: s.Location, Monthly: s.Monthly, Currency: s.Currency}
		switch {
		case s.Kind == "unmanaged" && s.State == "present":
			f.Kind, f.Reason = "unmanaged", "Found in the account with no WeManageIt agent, so it is not in the Inventory"
			if len(s.Tags) == 0 {
				f.Reason += ", and it has no tags that say whose it is"
			}
		case s.Kind == "unknown" && s.State != "destroying":
			f.Kind, f.Reason = "unknown", "Tagged as WeManageIt's, but no record here proves it"
		case s.Kind == "managed" && (s.State == "enrol_failed" || s.State == "lost"):
			f.Kind, f.Reason = "not_enrolled", "Created by WeManageIt; its agent never enrolled"
			if s.State == "lost" {
				f.Reason = "Created by WeManageIt; the create's outcome is unknown and it may exist"
			}
		case s.Status == "off":
			f.Kind, f.Reason = "stopped", "Stopped; the provider still bills a stopped server"
		case s.EnvironmentID != "" && s.Status == "running":
			if why := idle(usage[s.EnvironmentID], now); why != "" {
				f.Kind, f.Reason = "idle", why
			}
		}
		if f.Kind == "" {
			continue
		}
		out.Findings = append(out.Findings, f)
		mo, _ := parseMicros(s.Monthly)
		totals[s.Currency] += mo
	}
	where, args := "", []any{}
	if readable != nil {
		where, args = ` AND s.environment_id::text = ANY($1)`, []any{readable}
	}
	things, err := m.resources(ctx, where, args...)
	if err != nil {
		return Findings{}, err
	}
	for _, x := range things {
		f := Finding{ResourceID: x.ID, ServerID: x.ServerID, Name: firstNonEmpty(x.Name, x.ExternalID), Connection: x.Connection, ExternalID: x.ExternalID, ServerKind: x.Kind, Status: x.Status,
			Location: x.Location, Monthly: x.Monthly, Currency: x.Currency}
		idle := x.UnusedSince != nil && now.Sub(*x.UnusedSince) >= unusedFor
		switch {
		case x.Kind == "volume" && idle:
			f.Kind, f.Reason = "volume_unused", "No server has used this volume since "+x.UnusedSince.Format("2 Jan 2006")
		case x.Kind == "ip" && idle:
			f.Kind, f.Reason = "ip_unused", "No server has used this address since "+x.UnusedSince.Format("2 Jan 2006")
		case x.Kind == "snapshot" && x.Created != nil && now.Sub(*x.Created) >= snapshotOld:
			f.Kind, f.Reason = "snapshot_old", "Taken "+itoa(int(now.Sub(*x.Created).Hours()/24))+" days ago"
			if x.ServerName != "" {
				f.Reason += ", of " + x.ServerName
			}
		default:
			continue
		}
		out.Findings = append(out.Findings, f)
		mo, _ := parseMicros(x.Monthly)
		totals[x.Currency] += mo
	}
	for c, v := range totals {
		out.Monthly[c] = formatMicros(v)
	}
	rank := map[string]int{"unknown": 0, "not_enrolled": 1, "unmanaged": 2, "stopped": 3, "idle": 4, "volume_unused": 5, "ip_unused": 6, "snapshot_old": 7}
	sort.SliceStable(out.Findings, func(i, j int) bool { return rank[out.Findings[i].Kind] < rank[out.Findings[j].Kind] })
	return out, nil
}

// idle says why a server's readings show it hardly used, or "".
func idle(samples []Sample, now time.Time) string {
	var sum, peak float64
	var n int
	first, last := now, time.Time{}
	for _, x := range samples {
		if x.At.After(now) || x.CPU < 0 || x.CPU > 100 {
			continue
		}
		sum += x.CPU
		n++
		if x.CPU > peak {
			peak = x.CPU
		}
		if x.At.Before(first) {
			first = x.At
		}
		if x.At.After(last) {
			last = x.At
		}
	}
	if n == 0 || last.Sub(first) < idleSpan || now.Sub(last) > time.Hour {
		return ""
	}
	avg := sum / float64(n)
	if avg >= idleAverage || peak >= idlePeak {
		return ""
	}
	return "CPU averaged " + trimFloat(avg) + "% and never passed " + trimFloat(peak) + "% over the last " + itoa(int(last.Sub(first).Round(time.Hour).Hours())) + " hours"
}

func trimFloat(v float64) string {
	n := int(v*10 + 0.5)
	s := itoa(n / 10)
	if n%10 != 0 {
		s += "." + itoa(n%10)
	}
	return s
}

func (m *Module) listFindings(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	out, err := m.findings(r.Context(), m.readable(r.Context(), v))
	if err != nil {
		platform.Error(w, 500, "Could not read the cloud servers")
		return
	}
	platform.JSON(w, 200, out)
}
