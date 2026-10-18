package backuppolicies

import (
	"context"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Coverage is which resources of each server backups protect: the server
// itself, its Docker volumes and its containers, each with the policies
// that cover it, its latest successful copy and latest passed restore
// test. StaleHours and VerifyDays are the limits used.
type Coverage struct {
	Servers    []ServerCoverage `json:"servers"`
	Totals     map[string]int   `json:"totals"`
	StaleHours int              `json:"staleHours"`
	VerifyDays int              `json:"verifyDays"`
}

// ServerCoverage is one server's resources; Error says why its containers
// and volumes could not be listed (such as the server being offline).
type ServerCoverage struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Error     string            `json:"error,omitempty"`
	Resources []CoveredResource `json:"resources"`
}

// CoveredResource is a host, volume or container and its protection:
// protected (copied within StaleHours and restore-tested within
// VerifyDays), unverified (copied, not tested recently), stale (covered,
// not copied recently), unprotected (no policy covers it) or stateless (a
// container with no data mounts).
type CoveredResource struct {
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	Detail       string     `json:"detail"`
	Status       string     `json:"status"`
	Reason       string     `json:"reason"`
	Policies     []string   `json:"policies"`
	LastCopy     *time.Time `json:"lastCopy"`
	LastVerified *time.Time `json:"lastVerified"`
}

// coverageKey is a policy's source (and volume) in the catalog.
type coverageKey struct{ policy, source, volume string }

// covering is the part of a policy that covers a resource.
type covering struct {
	policy Policy
	key    coverageKey
}

func newer(a, b *time.Time) *time.Time {
	if a == nil || (b != nil && b.After(*a)) {
		return b
	}
	return a
}

// pathCovers reports whether a policy path covers p: p is the path or
// below it.
func pathCovers(source, p string) bool {
	source, p = strings.TrimRight(strings.ReplaceAll(source, `\`, "/"), "/"), strings.ReplaceAll(p, `\`, "/")
	return strings.EqualFold(source, p) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(source)+"/") || source == ""
}

func (m *Module) coverage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	c := Coverage{Servers: []ServerCoverage{}, Totals: map[string]int{}, StaleHours: 48, VerifyDays: 30}
	for name, dst := range map[string]*int{"staleHours": &c.StaleHours, "verifyDays": &c.VerifyDays} {
		if v := r.URL.Query().Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 8760 {
				platform.Error(w, 400, name+" is 1–8760")
				return
			}
			*dst = n
		}
	}
	// Latest copies and passed restore tests, by policy source and volume.
	copies, verified := map[coverageKey]*time.Time{}, map[coverageKey]*time.Time{}
	rows, err := m.DB.Query(ctx, `SELECT policy_id::text,source,volume,max(time) FROM backup_snapshots WHERE policy_id IS NOT NULL AND provenance='backup' GROUP BY 1,2,3`)
	if err != nil {
		platform.Error(w, 500, "Could not load coverage")
		return
	}
	for rows.Next() {
		var k coverageKey
		var at time.Time
		if rows.Scan(&k.policy, &k.source, &k.volume, &at) == nil {
			copies[k] = &at
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT s.policy_id::text,s.source,s.volume,max(t.finished_at) FROM backup_restore_tests t JOIN backup_snapshots s ON s.id=t.snapshot_id
 WHERE t.status='passed' AND s.policy_id IS NOT NULL GROUP BY 1,2,3`)
	if err != nil {
		platform.Error(w, 500, "Could not load coverage")
		return
	}
	for rows.Next() {
		var k coverageKey
		var at time.Time
		if rows.Scan(&k.policy, &k.source, &k.volume, &at) == nil {
			verified[k] = &at
		}
	}
	rows.Close()
	// Enabled policies by server.
	rows, err = m.DB.Query(ctx, `SELECT `+policyColumns+` WHERE p.enabled ORDER BY p.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load coverage")
		return
	}
	policies := map[string][]Policy{}
	for rows.Next() {
		p, _, err := m.scanPolicy(rows)
		if err == nil {
			policies[p.EnvironmentID] = append(policies[p.EnvironmentID], p)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE endpoint LIKE 'agent://%' AND kind='docker' ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load coverage")
		return
	}
	type server struct{ id, name string }
	servers := []server{}
	for rows.Next() {
		var s server
		if rows.Scan(&s.id, &s.name) == nil {
			servers = append(servers, s)
		}
	}
	rows.Close()
	now := time.Now()
	judge := func(res *CoveredResource, covers []covering) {
		names := []string{}
		for _, cv := range covers {
			if !slices.Contains(names, cv.policy.Name) {
				names = append(names, cv.policy.Name)
			}
			res.LastCopy = newer(res.LastCopy, copies[cv.key])
			res.LastVerified = newer(res.LastVerified, verified[cv.key])
		}
		res.Policies = names
		switch {
		case len(covers) == 0:
			res.Status, res.Reason = "unprotected", "No enabled policy backs it up"
		case res.LastCopy == nil:
			res.Status, res.Reason = "stale", "Never backed up successfully"
		case now.Sub(*res.LastCopy) > time.Duration(c.StaleHours)*time.Hour:
			res.Status, res.Reason = "stale", "Last backed up "+res.LastCopy.UTC().Format("2006-01-02 15:04")+" UTC"
		case res.LastVerified == nil || now.Sub(*res.LastVerified) > time.Duration(c.VerifyDays)*24*time.Hour:
			res.Status, res.Reason = "unverified", "No passed restore test in "+strconv.Itoa(c.VerifyDays)+" days"
		default:
			res.Status = "protected"
		}
	}
	for _, s := range servers {
		sc := ServerCoverage{ID: s.id, Name: s.name, Resources: []CoveredResource{}}
		mine := policies[s.id]
		// The server itself: anything a policy backs up from it.
		host := CoveredResource{Kind: "host", Name: s.name, Detail: "Files backed up from the server"}
		hostCovers := []covering{}
		for _, p := range mine {
			for _, src := range p.Sources {
				if src.Kind == "path" || src.Kind == "command" || src.Kind == "machine" {
					hostCovers = append(hostCovers, covering{p, coverageKey{p.ID, src.Name, ""}})
				}
			}
		}
		judge(&host, hostCovers)
		sc.Resources = append(sc.Resources, host)
		var volumes, containers []map[string]any
		if m.Inventory == nil {
			sc.Error = "Container inventory is unavailable"
		} else {
			listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			containers, volumes, err = m.Inventory(listCtx, s.id)
			cancel()
			if err != nil {
				sc.Error = "Could not list its containers and volumes: " + err.Error()
			}
		}
		// A volume is covered by its volume source, an every-volume source
		// that does not skip it, or a path source over its data.
		volumeCovers := map[string][]covering{}
		mountpoints := map[string]string{}
		for _, v := range volumes {
			name, _ := v["Name"].(string)
			mountpoint, _ := v["Mountpoint"].(string)
			mountpoints[name] = mountpoint
			for _, p := range mine {
				for _, src := range p.Sources {
					switch {
					case src.Kind == "volume" && src.Volume == name,
						src.Kind == "volumes" && !slices.Contains(src.Skip, name):
						volumeCovers[name] = append(volumeCovers[name], covering{p, coverageKey{p.ID, src.Name, name}})
					case src.Kind == "machine" && src.Mode != "block",
						src.Kind == "path" && mountpoint != "" && slices.ContainsFunc(src.Paths, func(sp string) bool { return pathCovers(sp, mountpoint) }):
						volumeCovers[name] = append(volumeCovers[name], covering{p, coverageKey{p.ID, src.Name, ""}})
					}
				}
			}
		}
		volumeNames := []string{}
		for name := range mountpoints {
			volumeNames = append(volumeNames, name)
		}
		sort.Strings(volumeNames)
		for _, name := range volumeNames {
			res := CoveredResource{Kind: "volume", Name: name, Detail: mountpoints[name]}
			judge(&res, volumeCovers[name])
			sc.Resources = append(sc.Resources, res)
		}
		// A container is as protected as the data it mounts.
		for _, ct := range containers {
			names, _ := ct["Names"].([]any)
			name := ""
			if len(names) > 0 {
				name, _ = names[0].(string)
			}
			res := CoveredResource{Kind: "container", Name: strings.TrimPrefix(name, "/")}
			image, _ := ct["Image"].(string)
			res.Detail = image
			mounts, _ := ct["Mounts"].([]any)
			// Each data mount is judged on its own; the container is as
			// protected as its weakest.
			parts := []CoveredResource{}
			uncovered := []string{}
			data := 0
			for _, raw := range mounts {
				mt, _ := raw.(map[string]any)
				kind, _ := mt["Type"].(string)
				source, _ := mt["Source"].(string)
				volume, _ := mt["Name"].(string)
				destination, _ := mt["Destination"].(string)
				if (kind != "volume" && kind != "bind") || destination == "/var/run/docker.sock" {
					continue
				}
				data++
				var these []covering
				if kind == "volume" {
					these = slices.Clone(volumeCovers[volume])
				} else {
					for _, p := range mine {
						for _, src := range p.Sources {
							if (src.Kind == "path" && slices.ContainsFunc(src.Paths, func(sp string) bool { return pathCovers(sp, source) })) || (src.Kind == "machine" && src.Mode != "block") {
								these = append(these, covering{p, coverageKey{p.ID, src.Name, ""}})
							}
						}
					}
				}
				// A container source copies all of its container's data.
				for _, p := range mine {
					for _, src := range p.Sources {
						if src.Kind == "container" && src.Container == res.Name {
							these = append(these, covering{p, coverageKey{p.ID, src.Name, ""}})
						}
					}
				}
				if len(these) == 0 {
					uncovered = append(uncovered, path.Clean(destination))
				}
				part := CoveredResource{Name: path.Clean(destination)}
				judge(&part, these)
				parts = append(parts, part)
			}
			if data == 0 {
				res.Status, res.Reason, res.Policies = "stateless", "No volumes or bind mounts to back up", []string{}
			} else {
				worst(&res, parts)
				if len(uncovered) > 0 {
					res.Reason = "Not backed up: " + strings.Join(uncovered, ", ")
				}
			}
			sc.Resources = append(sc.Resources, res)
		}
		for _, res := range sc.Resources {
			c.Totals[res.Status]++
		}
		c.Servers = append(c.Servers, sc)
	}
	platform.JSON(w, 200, c)
}

// rank orders protection from worst to best.
var rank = map[string]int{"unprotected": 0, "stale": 1, "unverified": 2, "protected": 3}

// worst makes res as protected as the weakest of its parts: their worst
// status, oldest latest copy and oldest latest test, and every policy.
func worst(res *CoveredResource, parts []CoveredResource) {
	res.Policies = []string{}
	for i, p := range parts {
		for _, name := range p.Policies {
			if !slices.Contains(res.Policies, name) {
				res.Policies = append(res.Policies, name)
			}
		}
		if i == 0 || rank[p.Status] < rank[res.Status] {
			res.Status, res.Reason = p.Status, p.Name+": "+p.Reason
		}
		if i == 0 {
			res.LastCopy, res.LastVerified = p.LastCopy, p.LastVerified
			continue
		}
		if p.LastCopy == nil || (res.LastCopy != nil && p.LastCopy.Before(*res.LastCopy)) {
			res.LastCopy = p.LastCopy
		}
		if p.LastVerified == nil || (res.LastVerified != nil && p.LastVerified.Before(*res.LastVerified)) {
			res.LastVerified = p.LastVerified
		}
	}
	if res.Status == "protected" {
		res.Reason = ""
	}
}
