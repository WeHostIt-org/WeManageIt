package stacks

import (
	"net/http"
	"sort"
	"strings"
	"sync"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
)

// logs merges the logs of a stack's containers, or one service's, in time
// order, like docker compose logs. Each line starts with the service and
// container name.
func (m *Module) logs(w http.ResponseWriter, r *http.Request) {
	if _, ok := settings.Require(w, r, m.DB, func(g settings.General) string { return g.LogsRole }, "Logs"); !ok {
		return
	}
	o, err := containers.ParseLogOptions(r.URL.Query())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	service := r.URL.Query().Get("service")
	if service != "" && !serviceName.MatchString(service) {
		platform.Error(w, 400, "Invalid service name")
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
	selected := []Container{}
	for _, c := range rows {
		if service == "" || c.Labels["com.docker.compose.service"] == service {
			selected = append(selected, c)
		}
	}
	if len(selected) == 0 {
		platform.JSON(w, 200, containers.Logs{})
		return
	}
	e, tls, err := m.Environments.Get(r.Context(), s.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	engine, err := containers.NewEngine(r.Context(), e, tls, m.Environments.AgentTransport)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer engine.Close()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var failure error
	limited := false
	all := []containers.LogLine{}
	slots := make(chan struct{}, 4)
	for _, c := range selected {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			lines, err := containers.ReadLogs(r.Context(), engine, c.ID, o)
			name := c.Labels["com.docker.compose.service"]
			if len(c.Names) > 0 {
				name = strings.TrimPrefix(c.Names[0], "/")
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failure = err
				return
			}
			limited = limited || len(lines) >= o.Tail
			for i := range lines {
				lines[i].Prefix = name
			}
			all = append(all, lines...)
		}()
	}
	wg.Wait()
	if failure != nil && len(all) == 0 {
		platform.Error(w, 502, failure.Error())
		return
	}
	// Keep the newest lines across all containers.
	sort.SliceStable(all, func(i, j int) bool { return all[i].At < all[j].At })
	if len(all) > o.Tail {
		all, limited = all[len(all)-o.Tail:], true
	}
	platform.JSON(w, 200, containers.FormatLogs(all, o, limited))
}
