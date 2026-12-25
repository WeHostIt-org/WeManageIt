package stacks

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
)

type Container struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Image  string   `json:"Image"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
	Ports  []Port   `json:"Ports"`
	// ImageID is the image the container runs; Digests are its registry
	// digests, listed when asked for (?digests=true).
	ImageID string            `json:"ImageID,omitempty"`
	Digests []string          `json:"Digests,omitempty"`
	Labels  map[string]string `json:"Labels"`
}

// Port is a container's port, with where the Server publishes it, if it does.
type Port struct {
	IP          string `json:"IP,omitempty"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort,omitempty"`
	Type        string `json:"Type"`
}
type Service struct {
	Name       string      `json:"name"`
	State      string      `json:"state"`
	Ignored    bool        `json:"ignored"`
	Containers []Container `json:"containers"`
}
type Project struct {
	Name       string `json:"name"`
	Services   int    `json:"services"`
	Containers int    `json:"containers"`
	// Tool is the other tool its containers' labels name (Komodo, Portainer), if any.
	Tool string `json:"tool,omitempty"`
}

func (m *Module) inventory(ctx context.Context, environment, project string) ([]Container, error) {
	e, tls, err := m.Environments.Get(ctx, environment)
	if err != nil {
		return nil, err
	}
	engine, err := containers.NewEngine(ctx, e, tls, m.Environments.AgentTransport)
	if err != nil {
		return nil, err
	}
	defer engine.Close()
	labels := []string{"com.docker.compose.project"}
	if project != "" {
		labels[0] += "=" + project
	}
	filters, _ := json.Marshal(map[string][]string{"label": labels})
	b, err := engine.Call(ctx, "GET", "/containers/json?all=true&filters="+url.QueryEscape(string(filters)), nil)
	if err != nil {
		return nil, err
	}
	var rows []Container
	if err = json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	out := []Container{}
	for _, row := range rows {
		p := row.Labels["com.docker.compose.project"]
		s := row.Labels["com.docker.compose.service"]
		if !projectName.MatchString(p) || !serviceName.MatchString(s) || (project != "" && p != project) || strings.EqualFold(row.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}
func (m *Module) projectInventory(ctx context.Context, environment string) ([]Project, error) {
	rows, err := m.inventory(ctx, environment, "")
	if err != nil {
		return nil, err
	}
	groups := map[string]*Project{}
	services := map[string]map[string]bool{}
	for _, row := range rows {
		name := row.Labels["com.docker.compose.project"]
		if groups[name] == nil {
			groups[name] = &Project{Name: name, Tool: containers.ToolOf(row.Labels)}
			services[name] = map[string]bool{}
		}
		groups[name].Containers++
		services[name][row.Labels["com.docker.compose.service"]] = true
	}
	out := []Project{}
	for name, p := range groups {
		p.Services = len(services[name])
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (m *Module) projects(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.projectInventory(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, "Could not discover Compose projects: "+err.Error())
		return
	}
	platform.JSON(w, 200, out)
}
func serviceInventory(rows []Container, ignored []string) ([]Service, string) {
	groups := map[string]*Service{}
	exclusions := map[string]bool{}
	for _, s := range ignored {
		exclusions[s] = true
	}
	for _, c := range rows {
		name := c.Labels["com.docker.compose.service"]
		s := groups[name]
		if s == nil {
			s = &Service{Name: name, State: "healthy", Ignored: exclusions[name], Containers: []Container{}}
			groups[name] = s
		}
		s.Containers = append(s.Containers, c)
		if c.State != "running" || strings.Contains(strings.ToLower(c.Status), "unhealthy") {
			s.State = "unhealthy"
		} else if strings.Contains(strings.ToLower(c.Status), "health: starting") && s.State == "healthy" {
			s.State = "starting"
		}
	}
	out := []Service{}
	health := "healthy"
	count := 0
	for _, s := range groups {
		sort.Slice(s.Containers, func(i, j int) bool { return s.Containers[i].ID < s.Containers[j].ID })
		out = append(out, *s)
		if !s.Ignored {
			count++
			if s.State == "unhealthy" {
				health = "unhealthy"
			} else if s.State == "starting" && health == "healthy" {
				health = "starting"
			}
		}
	}
	if count == 0 {
		health = "unknown"
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, health
}
func (m *Module) services(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	rows, err := m.inventory(r.Context(), s.EnvironmentID, s.Name)
	if err != nil {
		platform.Error(w, 502, "Could not load services: "+err.Error())
		return
	}
	if r.URL.Query().Get("digests") == "true" {
		if digests, err := m.imageDigests(r.Context(), s.EnvironmentID); err == nil {
			for i := range rows {
				rows[i].Digests = digests[rows[i].ImageID]
			}
		}
	}
	services, health := serviceInventory(rows, s.Configuration.IgnoredServices)
	platform.JSON(w, 200, map[string]any{"services": services, "health": health})
}

// StackHealth is a saved stack's state, from its containers.
type StackHealth struct {
	ID   string
	Name string
	// Health is healthy, starting, unhealthy or unknown (no containers).
	Health     string
	Running    int
	Containers int
}

// Health reports the saved stacks of an environment from a container list
// (the rows containers.Module.List returns), skipping ignored services.
func (m *Module) Health(ctx context.Context, environmentID string, rows []map[string]any) ([]StackHealth, error) {
	b, _ := json.Marshal(rows)
	var all []Container
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	list, err := m.DB.Query(ctx, `SELECT id FROM stacks WHERE environment_id=$1 ORDER BY name`, environmentID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(list, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := []StackHealth{}
	for _, id := range ids {
		s, err := m.load(ctx, id)
		if err != nil {
			continue
		}
		mine := []Container{}
		running := 0
		for _, c := range all {
			if c.Labels["com.docker.compose.project"] != s.Name || !serviceName.MatchString(c.Labels["com.docker.compose.service"]) || strings.EqualFold(c.Labels["com.docker.compose.oneoff"], "true") {
				continue
			}
			mine = append(mine, c)
			if c.State == "running" {
				running++
			}
		}
		_, health := serviceInventory(mine, s.Configuration.IgnoredServices)
		out = append(out, StackHealth{ID: s.ID, Name: s.Name, Health: health, Running: running, Containers: len(mine)})
	}
	return out, nil
}

// imageDigests maps a Server's image IDs to their registry digests.
func (m *Module) imageDigests(ctx context.Context, environment string) (map[string][]string, error) {
	e, tls, err := m.Environments.Get(ctx, environment)
	if err != nil {
		return nil, err
	}
	engine, err := containers.NewEngine(ctx, e, tls, m.Environments.AgentTransport)
	if err != nil {
		return nil, err
	}
	defer engine.Close()
	b, err := engine.Call(ctx, "GET", "/images/json", nil)
	if err != nil {
		return nil, err
	}
	var images []struct {
		ID          string   `json:"Id"`
		RepoDigests []string `json:"RepoDigests"`
	}
	if err = json.Unmarshal(b, &images); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, i := range images {
		out[i.ID] = i.RepoDigests
	}
	return out, nil
}
