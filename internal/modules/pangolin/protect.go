package pangolin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// ProtectInput describes a self-hosted Pangolin to protect: the server it
// runs on, its configuration directory (config.yml, the SQLite database,
// keys and Traefik's certificates), and how to reach the Docker CLI there.
type ProtectInput struct {
	EnvironmentID string `json:"environmentId"`
	ConfigPath    string `json:"configPath"`
	RepositoryID  string `json:"repositoryId"`
	Schedule      string `json:"schedule"`
	Timezone      string `json:"timezone"`
	// Database is sqlite (in the configuration directory, the default) or
	// postgres, dumped from PostgresContainer.
	Database          string `json:"database"`
	PostgresContainer string `json:"postgresContainer,omitempty"`
	PostgresUser      string `json:"postgresUser,omitempty"`
	PostgresDatabase  string `json:"postgresDatabase,omitempty"`
	// Docker runs the Docker CLI on the server: docker by default, or
	// sudo with docker, or podman.
	Docker struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	} `json:"docker"`
	// ExtraPaths are further paths to keep, such as a Traefik directory
	// outside the configuration directory.
	ExtraPaths []string `json:"extraPaths,omitempty"`
	// ConnectionID, when given, is checked for whether WeManageIt itself is
	// only reachable through this Pangolin.
	ConnectionID string `json:"connectionId,omitempty"`
}

// Protection is the recipe: a backup policy to review and save, the
// Pangolin components found with their versions, and what to know.
type Protection struct {
	Policy     map[string]any `json:"policy"`
	Components []Component    `json:"components"`
	Warnings   []string       `json:"warnings"`
	Notes      []string       `json:"notes"`
}

// Component is a running Pangolin component and its exact image.
type Component struct {
	Container string `json:"container"`
	Role      string `json:"role"`
	Image     string `json:"image"`
	ImageID   string `json:"imageId"`
}

var components = map[string]string{"fosrl/pangolin": "pangolin", "fosrl/gerbil": "gerbil", "traefik": "traefik", "fosrl/newt": "connector"}

// componentRole names what an image is in a Pangolin installation.
func componentRole(image string) string {
	name := image
	if i := strings.LastIndex(name, "@"); i > 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	name = strings.TrimPrefix(strings.TrimPrefix(name, "docker.io/"), "library/")
	return components[name]
}

// PlanProtection builds the backup recipe for a self-hosted Pangolin.
// Pangolin's SQLite database is copied while the Pangolin container is
// paused, so the copy is consistent; a PostgreSQL database is dumped. Each
// backup also records the exact images, so a restore can start the
// versions that wrote the data.
func (m *Module) PlanProtection(ctx context.Context, in ProtectInput) (Protection, error) {
	out := Protection{Components: []Component{}, Warnings: []string{}, Notes: []string{}}
	if in.Database == "" {
		in.Database = "sqlite"
	}
	if in.Docker.Command == "" {
		in.Docker.Command = "docker"
	}
	if in.Schedule == "" {
		in.Schedule = "30 2 * * *"
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	switch {
	case in.EnvironmentID == "" || in.RepositoryID == "":
		return out, errors.New("Choose the server Pangolin runs on and a backup repository")
	case !path.IsAbs(strings.ReplaceAll(in.ConfigPath, `\`, "/")) && !(len(in.ConfigPath) > 2 && in.ConfigPath[1] == ':'):
		return out, errors.New("Enter the absolute host path of Pangolin's config directory")
	case in.Database != "sqlite" && in.Database != "postgres":
		return out, errors.New("Pangolin's database is sqlite or postgres")
	case in.Database == "postgres" && (in.PostgresContainer == "" || in.PostgresUser == "" || in.PostgresDatabase == ""):
		return out, errors.New("Name the PostgreSQL container, user and database to dump")
	}
	if m.Containers == nil {
		return out, errors.New("Container inventory is unavailable")
	}
	list, err := m.Containers(ctx, in.EnvironmentID)
	if err != nil {
		return out, errors.New("Could not read the server's containers: " + err.Error())
	}
	pangolin := ""
	names := []string{}
	for _, c := range list {
		role := componentRole(c.Image)
		if role == "" {
			continue
		}
		out.Components = append(out.Components, Component{Container: c.Name, Role: role, Image: c.Image, ImageID: c.ImageID})
		names = append(names, c.Name)
		if role == "pangolin" && c.State == "running" {
			pangolin = c.Name
		}
		if role != "connector" && (strings.HasSuffix(c.Image, ":latest") || !strings.Contains(c.Image[strings.LastIndex(c.Image, "/")+1:], ":")) {
			out.Warnings = append(out.Warnings, c.Name+" runs "+c.Image+", a moving tag: pin a version so a restore can start the version that wrote the data")
		}
	}
	if pangolin == "" {
		return out, errors.New("No running Pangolin container (fosrl/pangolin) is on that server")
	}
	slices.Sort(names)
	docker := func(args ...string) (string, []string) {
		return in.Docker.Command, append(append([]string{}, in.Docker.Args...), args...)
	}
	paths := append([]string{in.ConfigPath}, in.ExtraPaths...)
	sources := []map[string]any{{"name": "pangolin-config", "kind": "path", "paths": paths}}
	hooks := []map[string]any{}
	if in.Database == "sqlite" {
		// The database file and its write-ahead log are copied together
		// while Pangolin cannot write: a consistent copy.
		pause, pauseArgs := docker("pause", pangolin)
		resume, resumeArgs := docker("unpause", pangolin)
		hooks = append(hooks,
			map[string]any{"name": "pause-pangolin", "phase": "pre", "command": pause, "args": pauseArgs, "timeout": 60, "onFailure": "fail"},
			map[string]any{"name": "resume-pangolin", "phase": "post", "command": resume, "args": resumeArgs, "timeout": 60, "onFailure": "continue"})
		out.Notes = append(out.Notes, "Pangolin is paused for the length of the backup (its tunnels keep running), so the SQLite database and its write-ahead log are copied together.")
	} else {
		cmd, args := docker("exec", in.PostgresContainer, "pg_dump", "-U", in.PostgresUser, "-d", in.PostgresDatabase)
		sources = append(sources, map[string]any{"name": "pangolin-database", "kind": "command", "command": cmd, "args": args, "filename": "pangolin.sql", "timeout": 1800})
	}
	versions, versionArgs := docker(append([]string{"inspect", "--format", "{{.Name}} {{.Config.Image}} {{.Image}}"}, names...)...)
	sources = append(sources, map[string]any{"name": "pangolin-versions", "kind": "command", "command": versions, "args": versionArgs, "filename": "pangolin-versions.txt", "timeout": 60})
	out.Policy = map[string]any{"name": "Pangolin", "environmentId": in.EnvironmentID, "enabled": true, "sources": sources, "excludes": []string{}, "hooks": hooks,
		"retention": map[string]any{"daily": 14, "weekly": 8, "monthly": 6, "prune": true}, "env": map[string]string{},
		"destinations": []map[string]string{{"repositoryId": in.RepositoryID}}, "schedule": in.Schedule, "timezone": in.Timezone}
	out.Notes = append(out.Notes,
		"Each backup records the exact images ("+strings.Join(names, ", ")+") in pangolin-versions.txt. Restore with those versions, then upgrade: Pangolin migrates its database forward on start, not back.",
		"With the backup gate on, image updates of these containers wait for a recent, verified backup of the configuration directory.",
		"An inventory export from the Integration API is configuration evidence, not a backup: it has no database, keys, certificates or accounts.")
	// WeManageIt must stay reachable when the Pangolin it would restore is
	// down.
	if in.ConnectionID != "" {
		var public string
		_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
		if u, err := url.Parse(public); err == nil && u.Host != "" {
			if inv, err := m.Inventory(ctx, in.ConnectionID); err == nil {
				for _, r := range inv.Resources {
					if r.FullDomain != nil && strings.EqualFold(*r.FullDomain, u.Hostname()) {
						out.Warnings = append(out.Warnings, "WeManageIt itself is reached through this Pangolin ("+u.Hostname()+"). Keep a direct administrative address (LAN, VPN or SSH tunnel) to restore Pangolin while it is down.")
					}
				}
			}
		}
	}
	return out, nil
}

func (m *Module) planProtection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProtectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	out, err := m.PlanProtection(r.Context(), in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// Evidence is an export of what Pangolin's Integration API shows, kept as
// configuration evidence: it is not a disaster-recovery backup.
type Export struct {
	Kind        string    `json:"kind"`
	Note        string    `json:"note"`
	Connection  string    `json:"connection"`
	Org         string    `json:"org"`
	GeneratedAt time.Time `json:"generatedAt"`
	Inventory   Inventory `json:"inventory"`
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	conn, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	inv, err := m.Inventory(r.Context(), conn.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	platform.Audit(m.DB, r, "pangolin.export", conn.ID, "success")
	w.Header().Set("Content-Disposition", `attachment; filename="pangolin-`+conn.OrgID+`-evidence.json"`)
	platform.JSON(w, 200, Export{Kind: "configuration-evidence", Connection: conn.Name, Org: conn.OrgID, GeneratedAt: time.Now().UTC(), Inventory: inv,
		Note: "Configuration evidence from Pangolin's Integration API, as last imported. It is not a backup: it has no database, keys, certificates, users or secrets, and cannot restore Pangolin. Back up the self-hosted installation for that."})
}
