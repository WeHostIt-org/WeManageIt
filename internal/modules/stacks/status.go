package stacks

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// StackStatus is a saved stack's state for the list's filters: how its
// containers run and how its last deploy ended.
type StackStatus struct {
	ID string `json:"id"`
	// State is running, partial (some services down or unhealthy), stopped
	// (no container running, or none at all) or unknown (the server did not
	// answer, or may not be read).
	State string `json:"state"`
	// Health is serviceInventory's: healthy, starting, unhealthy or unknown.
	Health     string      `json:"health"`
	Running    int         `json:"running"`
	Containers int         `json:"containers"`
	LastDeploy *LastDeploy `json:"lastDeploy,omitempty"`
}

// LastDeploy is the stack's latest finished deploy execution.
type LastDeploy struct {
	State    string    `json:"state"`
	Finished time.Time `json:"finished"`
}

// statusTimeout bounds how long one server may take to list its containers.
var statusTimeout = 8 * time.Second

// status reports every saved stack's state, listing each server's Compose
// containers once, all servers at once; a server that does not answer in
// time leaves its stacks unknown rather than holding up the others.
func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.environment_id::text,s.name,s.configuration,d.state,d.finished_at
FROM stacks s LEFT JOIN environments e ON e.id=s.environment_id
LEFT JOIN LATERAL (SELECT state,finished_at FROM jobs WHERE kind='compose.deploy' AND state IN ('succeeded','failed') AND finished_at IS NOT NULL
	AND resource='compose:'||rtrim(e.endpoint,'/')||':'||s.name ORDER BY sequence DESC LIMIT 1) d ON true
ORDER BY s.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load stack status")
		return
	}
	defer rows.Close()
	type saved struct {
		StackStatus
		env, name string
		ignored   []string
	}
	servers := platform.Reaching(r, "read")
	list := []saved{}
	wanted := map[string]bool{}
	for rows.Next() {
		var s saved
		var configuration string
		var state *string
		var finished *time.Time
		if rows.Scan(&s.ID, &s.env, &s.name, &configuration, &state, &finished) != nil {
			platform.Error(w, 500, "Could not read stack status")
			return
		}
		if state != nil && finished != nil {
			s.LastDeploy = &LastDeploy{State: *state, Finished: *finished}
		}
		if configuration != "" {
			var c Configuration
			if raw, err := m.Vault.Open(configuration); err == nil && json.Unmarshal([]byte(raw), &c) == nil {
				s.ignored = c.IgnoredServices
			}
		}
		s.State, s.Health = "unknown", "unknown"
		// Like the list, a stack whose server may not be read says nothing
		// of its server: no containers are listed for it.
		if servers("server", s.env) {
			wanted[s.env] = true
		} else {
			s.env = ""
		}
		list = append(list, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load stack status")
		return
	}
	rows.Close()
	found := map[string][]Container{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for env := range wanted {
		wg.Add(1)
		go func(env string) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, statusTimeout)
			defer cancel()
			if rows, err := m.inventory(c, env, ""); err == nil {
				mu.Lock()
				found[env] = rows
				mu.Unlock()
			}
		}(env)
	}
	wg.Wait()
	out := make([]StackStatus, 0, len(list))
	for _, s := range list {
		if all, ok := found[s.env]; ok && s.env != "" {
			s.StackStatus = stackState(s.StackStatus, all, s.name, s.ignored)
		}
		out = append(out, s.StackStatus)
	}
	platform.JSON(w, 200, out)
}

// stackState fills a stack's state from its server's Compose containers,
// counting only services that are not ignored.
func stackState(s StackStatus, all []Container, project string, ignored []string) StackStatus {
	skip := map[string]bool{}
	for _, name := range ignored {
		skip[name] = true
	}
	mine := []Container{}
	s.Running, s.Containers = 0, 0
	for _, c := range all {
		if c.Labels["com.docker.compose.project"] != project {
			continue
		}
		mine = append(mine, c)
		if skip[c.Labels["com.docker.compose.service"]] {
			continue
		}
		s.Containers++
		if c.State == "running" {
			s.Running++
		}
	}
	_, s.Health = serviceInventory(mine, ignored)
	switch {
	case s.Running == 0:
		s.State = "stopped"
	case s.Health == "unhealthy":
		s.State = "partial"
	default:
		s.State = "running"
	}
	return s
}
