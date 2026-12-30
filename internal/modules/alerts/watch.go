package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StackHealth is a saved stack's health, from its containers.
type StackHealth struct {
	ID         string
	Name       string
	Health     string // healthy, starting, unhealthy or unknown
	Running    int
	Containers int
}

// Sources read what the poller watches.
type Sources struct {
	// Containers lists an environment's containers (Docker's list rows).
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Stacks reports the saved stacks of an environment from those rows.
	Stacks func(ctx context.Context, environmentID string, rows []map[string]any) ([]StackHealth, error)
}

var exitCode = regexp.MustCompile(`^Exited \((-?\d+)\)`)

type environment struct {
	id, name, endpoint string
	agent, revoked     bool
	async              bool
	seen               time.Time
	checkin            int
}

// Poll checks every Docker environment once: whether the server is
// reachable, then its standalone containers and saved stacks. A server that
// is unreachable is always reported; a container or stack only when it
// changes from a good state, so stopped containers present when Core starts
// are not reported.
func (m *Module) Poll(ctx context.Context) {
	if !m.polling.TryLock() {
		return
	}
	defer m.polling.Unlock()
	rows, err := m.DB.Query(ctx, `SELECT e.id,e.name,e.endpoint,a.id IS NOT NULL,COALESCE(a.revoked,false),COALESCE(a.mode,'')='async',COALESCE(a.last_seen,now()),COALESCE(a.checkin_seconds,0)
 FROM environments e LEFT JOIN agents a ON a.id=e.id WHERE e.kind='docker' ORDER BY e.name`)
	if err != nil {
		slog.ErrorContext(ctx, "Alerts: could not list environments", "error", err)
		return
	}
	list := []environment{}
	for rows.Next() {
		var e environment
		if err = rows.Scan(&e.id, &e.name, &e.endpoint, &e.agent, &e.revoked, &e.async, &e.seen, &e.checkin); err != nil {
			break
		}
		list = append(list, e)
	}
	rows.Close()
	open, err := m.openKeys(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "Alerts: could not read open alerts", "error", err)
		return
	}
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, e := range list {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			check, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if err := m.check(check, e, open); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Alerts: checking an environment failed", "environment", e.name, "error", err)
			}
		}()
	}
	wg.Wait()
}

func (m *Module) openKeys(ctx context.Context) (map[string]bool, error) {
	rows, err := m.DB.Query(ctx, `SELECT key FROM alerts WHERE resolved_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err = rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// observe records a condition's state and raises or resolves its alert.
// state is good, bad or neutral (no change, such as a paused container).
func (m *Module) observe(ctx context.Context, open map[string]bool, state string, e Event, recovered string) error {
	m.mu.Lock()
	previous := m.seen[e.Key]
	if state != "neutral" {
		m.seen[e.Key] = state
	}
	m.mu.Unlock()
	switch {
	case state == "good" && open[e.Key]:
		return m.Resolve(ctx, e.Key, recovered)
	case state == "bad" && (previous == "good" || open[e.Key]):
		return m.Raise(ctx, e)
	}
	return nil
}

func (m *Module) check(ctx context.Context, e environment, open map[string]bool) error {
	server := Event{Key: "server:" + e.id, Type: ServerUnreachable, Level: "critical", EnvironmentID: e.id, ResourceKind: "environment", ResourceID: e.id, ResourceName: e.name}
	if e.agent {
		if e.revoked {
			return m.Resolve(ctx, server.Key, "The server's identity was revoked")
		}
		window := 60 * time.Second
		if e.async {
			window = time.Duration(e.checkin*2+60) * time.Second
		}
		last := e.seen
		if last.Before(m.started) {
			last = m.started
		}
		if m.now().Sub(last) > window {
			server.Title = e.name + " is offline"
			server.Message = "Its agent last connected " + e.seen.UTC().Format(time.RFC1123) + "."
			return m.Raise(ctx, server)
		}
		if err := m.observe(ctx, open, "good", server, "The agent connected again"); err != nil {
			return err
		}
	}
	if m.Watch.Containers == nil {
		return nil
	}
	rows, err := m.Watch.Containers(ctx, e.id)
	if !e.agent {
		// A direct engine counts as unreachable after two failed checks.
		m.mu.Lock()
		if err != nil {
			m.fails[server.Key]++
		} else {
			m.fails[server.Key] = 0
		}
		failures := m.fails[server.Key]
		m.mu.Unlock()
		if err != nil {
			if failures < 2 {
				return nil
			}
			server.Title = e.name + " is unreachable"
			server.Message = "Docker did not answer: " + err.Error()
			return m.Raise(ctx, server)
		}
		if err := m.observe(ctx, open, "good", server, "Docker answers again"); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, row := range rows {
		name := containerName(row)
		labels, _ := row["Labels"].(map[string]any)
		if labels["com.docker.compose.project"] != nil || strings.HasPrefix(name, "wmi-new-") || strings.HasPrefix(name, "wmi-backup-") {
			continue
		}
		state, level, what := containerState(row)
		ev := Event{Key: "container:" + e.id + "/" + name, Type: ContainerState, Level: level, EnvironmentID: e.id, ResourceKind: "container", ResourceID: e.id + "/" + name, ResourceName: name,
			Title: "Container " + name + " " + what + " on " + e.name, Message: text(row, "Status") + " · " + text(row, "Image")}
		present[ev.Key] = true
		if err = m.observe(ctx, open, state, ev, "Running again: "+text(row, "Status")); err != nil {
			return err
		}
	}
	if m.Watch.Stacks != nil {
		stacks, err := m.Watch.Stacks(ctx, e.id, rows)
		if err != nil {
			return err
		}
		for _, s := range stacks {
			ev := Event{Key: "stack:" + s.ID, Type: StackState, Level: "warning", EnvironmentID: e.id, ResourceKind: "stack", ResourceID: s.ID, ResourceName: s.Name}
			present[ev.Key] = true
			state := "neutral"
			switch {
			case s.Health == "healthy":
				state = "good"
			case s.Health == "unhealthy" && s.Running > 0:
				state, ev.Title = "bad", "Stack "+s.Name+" is unhealthy on "+e.name
				ev.Message = fmt.Sprintf("%d of %d containers are running; a service is stopped or failing its health check.", s.Running, s.Containers)
			case s.Health == "unhealthy" || s.Health == "unknown":
				state, ev.Level, ev.Title = "bad", "critical", "Stack "+s.Name+" is down on "+e.name
				ev.Message = fmt.Sprintf("None of its %d containers are running.", s.Containers)
			}
			if err = m.observe(ctx, open, state, ev, "All services are running again"); err != nil {
				return err
			}
		}
	}
	// Alerts for containers and stacks that are gone end.
	gone, err := m.DB.Query(ctx, `SELECT key FROM alerts WHERE resolved_at IS NULL AND environment_id=$1 AND type IN ('container_state','stack_state')`, e.id)
	if err != nil {
		return err
	}
	keys := []string{}
	for gone.Next() {
		var key string
		if gone.Scan(&key) == nil && !present[key] {
			keys = append(keys, key)
		}
	}
	gone.Close()
	for _, key := range keys {
		m.mu.Lock()
		delete(m.seen, key)
		m.mu.Unlock()
		if err := m.Resolve(ctx, key, "It no longer exists"); err != nil {
			return err
		}
	}
	return nil
}

func text(row map[string]any, key string) string { s, _ := row[key].(string); return s }

func containerName(row map[string]any) string {
	if names, _ := row["Names"].([]any); len(names) > 0 {
		if n, ok := names[0].(string); ok {
			return strings.TrimPrefix(n, "/")
		}
	}
	id := text(row, "Id")
	return id[:min(12, len(id))]
}

// containerState classifies a container: running and healthy is good;
// stopped, restarting, dead or unhealthy is bad; paused or just created is
// neutral.
func containerState(row map[string]any) (state, level, what string) {
	status := text(row, "Status")
	switch text(row, "State") {
	case "running":
		if strings.Contains(status, "(unhealthy)") {
			return "bad", "warning", "is unhealthy"
		}
		return "good", "info", "is running"
	case "restarting":
		return "bad", "critical", "keeps restarting"
	case "dead":
		return "bad", "critical", "is dead"
	case "exited":
		if m := exitCode.FindStringSubmatch(status); m != nil {
			if code, _ := strconv.Atoi(m[1]); code != 0 {
				return "bad", "critical", fmt.Sprintf("stopped with exit code %d", code)
			}
		}
		return "bad", "warning", "stopped"
	}
	return "neutral", "info", ""
}

// UsageChange reports a monitoring threshold alert opening, changing level
// or resolving (an empty level).
func (m *Module) UsageChange(ctx context.Context, environmentID, resource, level string, value, threshold float64) {
	key := "usage:" + environmentID + ":" + resource
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id=$1`, environmentID).Scan(&name)
	label := map[string]string{"cpu": "CPU", "memory": "Memory", "disk": "Disk"}[resource]
	var err error
	if level == "" {
		err = m.Resolve(ctx, key, fmt.Sprintf("%s usage is back to %.0f%%", label, value))
	} else {
		err = m.Raise(ctx, Event{Key: key, Type: "server_usage_" + resource, Level: level, EnvironmentID: environmentID, ResourceKind: "environment", ResourceID: environmentID, ResourceName: name,
			Title: fmt.Sprintf("%s usage on %s is %.0f%%", label, name, value), Message: fmt.Sprintf("Above the %s threshold of %.0f%%.", level, threshold)})
	}
	if err != nil {
		slog.ErrorContext(ctx, "Alerts: usage alert failed", "environment_id", environmentID, "resource", resource, "error", err)
	}
}

// ImageUpdate reports a newly found image update.
func (m *Module) ImageUpdate(ctx context.Context, environmentID, environment, image, digest string, containers []string) {
	err := m.Notify(ctx, Event{Key: "image:" + environmentID + "/" + image + "@" + digest, Type: ImageUpdate, Level: "info", EnvironmentID: environmentID, ResourceKind: "environment", ResourceID: environmentID, ResourceName: image,
		Title: "Update available for " + image + " on " + environment, Message: "Containers on the older image: " + strings.Join(containers, ", ")})
	if err != nil {
		slog.ErrorContext(ctx, "Alerts: image update notification failed", "environment_id", environmentID, "image", image, "error", err)
	}
}
