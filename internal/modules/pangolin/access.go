package pangolin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// Access is how a workload is reached through Pangolin: each public
// resource or private resource whose target or destination maps to it.
// The workload stays the inventory record; this is evidence about it.
type Access struct {
	Workload    string        `json:"workload"`
	Service     string        `json:"service"`
	Exposures   []Exposure    `json:"exposures"`
	Unmapped    int           `json:"unmapped"`
	Connections []AccessState `json:"connections"`
}

// AccessState is how fresh one connection's evidence is.
type AccessState struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	SyncedAt *time.Time `json:"syncedAt"`
	Stale    bool       `json:"stale"`
	Error    string     `json:"error"`
}

// Exposure is one way in: public (on a domain or a raw port) or private
// (for Pangolin clients), how access is controlled, health and where to
// manage it.
type Exposure struct {
	ConnectionID   string   `json:"connectionId"`
	Connection     string   `json:"connection"`
	Visibility     string   `json:"visibility"`
	Name           string   `json:"name"`
	Mode           string   `json:"mode"`
	Address        string   `json:"address"`
	Domain         string   `json:"domain"`
	Site           string   `json:"site"`
	SiteOnline     *bool    `json:"siteOnline"`
	Target         string   `json:"target"`
	Enabled        bool     `json:"enabled"`
	Authentication []string `json:"authentication"`
	// Unauthenticated is set for raw TCP/UDP resources, which Pangolin
	// cannot put behind its sign-in.
	Unauthenticated bool   `json:"unauthenticated"`
	Blocked         bool   `json:"blocked"`
	Health          string `json:"health"`
	Mapping         string `json:"mapping"`
	Via             string `json:"via"`
	OpenURL         string `json:"openUrl"`
	// Managed names the workload WeManageIt published this resource for,
	// and Owner who owns its configuration.
	Managed  string     `json:"managed"`
	Owner    string     `json:"owner"`
	SyncedAt *time.Time `json:"syncedAt"`
	Stale    bool       `json:"stale"`
}

// WorkloadAccess finds what reaches a container (and its Compose service)
// on a server, across connections.
func (m *Module) WorkloadAccess(ctx context.Context, environmentID, container, service string) (Access, error) {
	out := Access{Workload: container, Service: service, Exposures: []Exposure{}, Connections: []AccessState{}}
	conns, err := m.Connections(ctx)
	if err != nil {
		return out, err
	}
	for _, conn := range conns {
		var synced *time.Time
		var syncErr string
		var profile []byte
		_ = m.DB.QueryRow(ctx, `SELECT synced_at,sync_error,profile FROM pangolin_connections WHERE id::text=$1`, conn.ID).Scan(&synced, &syncErr, &profile)
		var p Profile
		_ = json.Unmarshal(profile, &p)
		stale := synced == nil || time.Since(*synced) > StaleAfter
		linked := false
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pangolin_site_links WHERE connection_id::text=$1 AND environment_id::text=$2)`, conn.ID, environmentID).Scan(&linked)
		if !linked {
			continue
		}
		out.Connections = append(out.Connections, AccessState{conn.ID, conn.Name, synced, stale, syncErr})
		inv, err := m.Inventory(ctx, conn.ID)
		if err != nil {
			continue
		}
		mine, _ := m.managed(ctx, conn.ID, "")
		sites := map[int]SiteView{}
		for _, s := range inv.Sites {
			sites[s.SiteID] = s
		}
		fits := func(mp Mapping) bool {
			if mp.EnvironmentID != environmentID || (mp.State != "matched" && mp.State != "linked") {
				return false
			}
			return (mp.Kind == "container" && mp.Resource == container) || (mp.Kind == "service" && service != "" && mp.Resource == service)
		}
		for _, r := range inv.Resources {
			for _, mp := range r.Mappings {
				if mp.Target == nil {
					continue
				}
				if mp.EnvironmentID == environmentID && mp.State == "ambiguous" {
					for _, c := range mp.Candidates {
						if (c.Kind == "container" && c.Resource == container) || (c.Kind == "service" && c.Resource == service) {
							out.Unmapped++
						}
					}
				}
				if !fits(mp) {
					continue
				}
				site := sites[mp.Target.SiteID]
				e := Exposure{ConnectionID: conn.ID, Connection: conn.Name, Visibility: "public", Name: r.Name, Mode: r.Kind(), Address: r.Address, Site: site.Name,
					Target: mp.Target.IP + ":" + strconv.Itoa(mp.Target.Port), Enabled: r.Enabled && mp.Target.Enabled, Authentication: r.Authentication,
					Unauthenticated: r.Kind() == "tcp" || r.Kind() == "udp", Blocked: r.BlockAccess, Mapping: mp.State, Via: mp.Via, SyncedAt: synced, Stale: stale}
				if site.SiteID != 0 {
					online := site.Online
					e.SiteOnline = &online
				}
				if r.FullDomain != nil {
					e.Domain = *r.FullDomain
				}
				if x, found := mine["resource:"+strconv.Itoa(r.ResourceID)]; found {
					e.Managed, e.Owner = x.Workload, x.Owner
				}
				switch {
				case mp.Target.HealthStatus != nil && *mp.Target.HealthStatus != "":
					e.Health = *mp.Target.HealthStatus
				case r.Health != nil:
					e.Health = *r.Health
				default:
					e.Health = "unknown"
				}
				if conn.DashboardURL != "" && r.NiceID != "" {
					section := "resources/public/"
					if p.Routes == RoutesLegacy {
						section = "resources/"
					}
					e.OpenURL = conn.DashboardURL + "/" + url.PathEscape(conn.OrgID) + "/settings/" + section + url.PathEscape(r.NiceID)
				}
				out.Exposures = append(out.Exposures, e)
			}
		}
		for _, pr := range inv.Private {
			if !fits(pr.Mapping) {
				continue
			}
			site := sites[pr.SiteID]
			e := Exposure{ConnectionID: conn.ID, Connection: conn.Name, Visibility: "private", Name: pr.Name, Mode: pr.Mode, Site: site.Name, Target: pr.Destination,
				Enabled: pr.Enabled == nil || *pr.Enabled, Authentication: []string{"Pangolin client with access"}, Health: "unknown", Mapping: pr.Mapping.State, Via: pr.Mapping.Via, SyncedAt: synced, Stale: stale}
			if pr.Alias != nil {
				e.Address = *pr.Alias
			}
			if site.SiteID != 0 {
				online := site.Online
				e.SiteOnline = &online
			}
			if conn.DashboardURL != "" && pr.NiceID != "" {
				e.OpenURL = conn.DashboardURL + "/" + url.PathEscape(conn.OrgID) + "/settings/resources/private/" + url.PathEscape(pr.NiceID)
			}
			out.Exposures = append(out.Exposures, e)
		}
	}
	return out, nil
}

// workloadAccess serves a container's Networking & access to anyone who
// may read the server's containers.
func (m *Module) workloadAccess(w http.ResponseWriter, r *http.Request) {
	env := r.PathValue("id")
	if m.Environments == nil {
		platform.Error(w, 503, "Networking & access is unavailable")
		return
	}
	if _, _, err := m.Environments.Get(r.Context(), env); err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	name := r.URL.Query().Get("container")
	if name == "" || len(name) > 255 {
		platform.Error(w, 400, "Name the container")
		return
	}
	service := ""
	if m.Containers != nil {
		if list, err := m.Containers(r.Context(), env); err == nil {
			for _, c := range list {
				if c.Name == name && c.Service != "" {
					service = c.Project + "/" + c.Service
				}
			}
		}
	}
	access, err := m.WorkloadAccess(r.Context(), env, name, service)
	if err != nil {
		platform.Error(w, 500, "Could not read Pangolin evidence")
		return
	}
	platform.JSON(w, 200, access)
}
