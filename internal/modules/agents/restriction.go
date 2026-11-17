package agents

import (
	"context"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Before -docker-restricted becomes the default for new installs (Security
// 18, follow-up of 2026-11-17), Core shows which servers run without it
// and what it would refuse on them: GET /api/agents/docker-restriction
// lists the Docker servers and what each agent reports, and
// GET /api/agents/{id}/docker-restriction checks one server's containers,
// Swarm services and Stacks against the policy the agent would enforce.

// RestrictionServer is one Docker server and whether its agent runs with
// -docker-restricted. Restricted is nil for an agent from before agents
// reported it, which counts as unrestricted.
type RestrictionServer struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Tags       []string  `json:"tags"`
	Online     bool      `json:"online"`
	Asleep     bool      `json:"asleep"`
	LastSeen   time.Time `json:"lastSeen"`
	Version    string    `json:"version"`
	Install    string    `json:"install"`
	Container  bool      `json:"container"`
	Restricted *bool     `json:"restricted"`
}

// RestrictionOverview counts the servers by what their agents report.
type RestrictionOverview struct {
	Servers      []RestrictionServer `json:"servers"`
	Restricted   int                 `json:"restricted"`
	Unrestricted int                 `json:"unrestricted"`
	// Unknown agents are older than reporting; they run unrestricted
	// unless set up by hand.
	Unknown int `json:"unknown"`
}

// RestrictionCheck is what -docker-restricted would refuse on one server.
type RestrictionCheck struct {
	Server    RestrictionServer                 `json:"server"`
	CheckedAt time.Time                         `json:"checkedAt"`
	Findings  *environments.RestrictionFindings `json:"findings,omitempty"`
	// Unchecked says why the server could not be checked (offline,
	// asleep, unreachable), with Findings left out.
	Unchecked string `json:"unchecked,omitempty"`
}

func (m *Module) restrictionServers(ctx context.Context, r *http.Request, id string) ([]RestrictionServer, error) {
	query := `SELECT a.id::text,e.name,e.tags,a.last_seen,a.mode,a.checkin_seconds,a.version,a.install,a.container,a.docker_restricted FROM agents a JOIN environments e ON e.id=a.id
 WHERE NOT a.revoked AND a.approved AND e.kind='docker' AND a.purpose<>'recovery' AND ($1='' OR a.id::text=$1) ORDER BY e.name`
	rows, err := m.DB.Query(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	out := []RestrictionServer{}
	for rows.Next() {
		var s RestrictionServer
		var mode, container string
		var seconds int
		if err = rows.Scan(&s.ID, &s.Name, &s.Tags, &s.LastSeen, &mode, &seconds, &s.Version, &s.Install, &container, &s.Restricted); err != nil {
			return nil, err
		}
		if !reach("server", s.ID) {
			continue
		}
		window := 60 * time.Second
		if mode == "async" {
			window = time.Duration(seconds*2+60) * time.Second
		}
		s.Online = time.Since(s.LastSeen) < window
		s.Asleep = m.asleep(connection{name: s.Name, mode: mode}, s.ID)
		s.Container = container != "" && container != "none"
		out = append(out, s)
	}
	return out, rows.Err()
}

// dockerRestriction lists the Docker servers and whether their agents run
// with -docker-restricted.
func (m *Module) dockerRestriction(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	servers, err := m.restrictionServers(r.Context(), r, "")
	if err != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	o := RestrictionOverview{Servers: servers}
	for _, s := range servers {
		switch {
		case s.Restricted == nil:
			o.Unknown++
		case *s.Restricted:
			o.Restricted++
		default:
			o.Unrestricted++
		}
	}
	platform.JSON(w, 200, o)
}

// checkDockerRestriction checks what -docker-restricted would refuse on
// one server. It asks the server's Docker engine, so the server must be
// connected; an agent that already runs restricted is not checked.
func (m *Module) checkDockerRestriction(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	servers, err := m.restrictionServers(r.Context(), r, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the server")
		return
	}
	if len(servers) == 0 {
		platform.Error(w, 404, "Docker server not found")
		return
	}
	out := RestrictionCheck{Server: servers[0], CheckedAt: time.Now().UTC()}
	s := out.Server
	switch {
	case s.Restricted != nil && *s.Restricted:
		out.Unchecked = "The agent already runs with -docker-restricted"
	case !s.Online:
		out.Unchecked = "The server is offline"
	case s.Asleep:
		out.Unchecked = "The server is asleep between check-ins; wake it to check it"
	case m.RestrictionFindings == nil:
		out.Unchecked = "Checking servers is not available"
	}
	if out.Unchecked == "" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		findings, err := m.RestrictionFindings(ctx, s.ID)
		if err != nil {
			out.Unchecked = "The server could not be checked: " + err.Error()
		} else {
			// The agent's own container mounts the Docker socket; it is
			// never created through Core, so it is not counted.
			var own string
			_ = m.DB.QueryRow(r.Context(), `SELECT container FROM agents WHERE id::text=$1`, s.ID).Scan(&own)
			kept := findings.Containers[:0]
			for _, c := range findings.Containers {
				if own == "" || own == "none" || !(c.ID == own || (len(own) >= 12 && strings.HasPrefix(c.ID, own))) {
					kept = append(kept, c)
				}
			}
			findings.Containers = kept
			out.Findings = &findings
		}
	}
	platform.JSON(w, 200, out)
}
