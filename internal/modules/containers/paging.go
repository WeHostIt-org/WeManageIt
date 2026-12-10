package containers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// ContainerPage is one filtered, sorted page of an environment's containers.
type ContainerPage struct {
	Items  []map[string]any `json:"items"`
	Total  int              `json:"total"`
	Offset int              `json:"offset"`
	Limit  int              `json:"limit"`
	// States counts every container (before the state filter) by state.
	States map[string]int `json:"states"`
}

// List returns an environment's containers as the engine last reported
// them, from the state cache (refreshed in the background when old).
func (m *Module) List(ctx context.Context, environmentID string) ([]map[string]any, error) {
	if _, _, err := m.Environments.Get(ctx, environmentID); err != nil {
		return nil, errors.New("Environment unavailable")
	}
	res, err := m.readState(ctx, environmentID, StateContainers)
	if err != nil {
		return nil, err
	}
	return parseRows(res.Data)
}

// ListLive returns an environment's containers as the engine reports them
// now, for decisions that need the current state (alerts, updates).
func (m *Module) ListLive(ctx context.Context, environmentID string) ([]map[string]any, error) {
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	engine, err := NewEngine(ctx, e, c, m.agentTransport())
	if err != nil {
		return nil, err
	}
	defer engine.Close()
	return containerRows(ctx, engine)
}

func containerRows(ctx context.Context, e *Engine) ([]map[string]any, error) {
	b, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	return parseRows(b)
}

func parseRows(b []byte) ([]map[string]any, error) {
	var rows []map[string]any
	if json.Unmarshal(b, &rows) != nil {
		return nil, errors.New("Invalid engine response")
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	return rows, nil
}

// ContainerName is a container's primary name without the leading slash.
func ContainerName(row map[string]any) string {
	names, _ := row["Names"].([]any)
	if len(names) > 0 {
		if n, ok := names[0].(string); ok {
			return strings.TrimPrefix(n, "/")
		}
	}
	id, _ := row["Id"].(string)
	return id[:min(12, len(id))]
}

func text(row map[string]any, key string) string { s, _ := row[key].(string); return s }

// Paging reads limit, offset, sort and order query parameters. Limits run
// from 1 to max (default 50).
func Paging(r *http.Request, max int, sorts ...string) (limit, offset int, sort string, desc bool, err error) {
	q := r.URL.Query()
	limit, offset = 50, 0
	if raw := q.Get("limit"); raw != "" {
		if limit, err = strconv.Atoi(raw); err != nil || limit < 1 || limit > max {
			return 0, 0, "", false, errors.New("limit must be from 1 to " + strconv.Itoa(max))
		}
	}
	if raw := q.Get("offset"); raw != "" {
		if offset, err = strconv.Atoi(raw); err != nil || offset < 0 {
			return 0, 0, "", false, errors.New("offset must be zero or more")
		}
	}
	sort = cmp.Or(q.Get("sort"), sorts[0])
	if !slices.Contains(sorts, sort) {
		return 0, 0, "", false, errors.New("sort must be one of " + strings.Join(sorts, ", "))
	}
	switch q.Get("order") {
	case "", "asc":
	case "desc":
		desc = true
	default:
		return 0, 0, "", false, errors.New("order must be asc or desc")
	}
	return limit, offset, sort, desc, nil
}

// page filters, sorts and pages containers in Core, so very large hosts send
// the browser one page at a time.
func (m *Module) page(w http.ResponseWriter, r *http.Request) {
	limit, offset, sort, desc, err := Paging(r, 200, "name", "image", "state", "created")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	query, state := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))), r.URL.Query().Get("state")
	b, ok := m.state(w, r, StateContainers)
	if !ok {
		return
	}
	rows, err := parseRows(b)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.annotateManagers(r.Context(), r.PathValue("id"), rows)
	out := ContainerPage{Items: []map[string]any{}, Offset: offset, Limit: limit, States: map[string]int{}}
	matched := rows[:0]
	for _, row := range rows {
		if query != "" && !strings.Contains(strings.ToLower(ContainerName(row)+" "+text(row, "Image")+" "+text(row, "Id")), query) {
			continue
		}
		out.States[text(row, "State")]++
		if state == "" || state == "all" || text(row, "State") == state {
			matched = append(matched, row)
		}
	}
	key := func(row map[string]any) string {
		switch sort {
		case "image":
			return strings.ToLower(text(row, "Image"))
		case "state":
			return text(row, "State")
		}
		return strings.ToLower(ContainerName(row))
	}
	slices.SortStableFunc(matched, func(a, b map[string]any) int {
		var c int
		if sort == "created" {
			x, _ := a["Created"].(float64)
			y, _ := b["Created"].(float64)
			c = cmp.Compare(x, y)
		} else {
			c = cmp.Compare(key(a), key(b))
		}
		if c == 0 {
			c = cmp.Compare(ContainerName(a), ContainerName(b))
		}
		if desc {
			return -c
		}
		return c
	})
	out.Total = len(matched)
	if offset < len(matched) {
		out.Items = matched[offset:min(len(matched), offset+limit)]
	}
	platform.JSON(w, 200, out)
}

// VolumeList returns an environment's volumes as the engine last reported
// them, from the state cache.
func (m *Module) VolumeList(ctx context.Context, environmentID string) ([]map[string]any, error) {
	if _, _, err := m.Environments.Get(ctx, environmentID); err != nil {
		return nil, errors.New("Environment unavailable")
	}
	res, err := m.readState(ctx, environmentID, StateVolumes)
	if err != nil {
		return nil, err
	}
	return parseVolumes(res.Data)
}

// VolumeListLive returns an environment's volumes as the engine reports
// them now, for decisions that need the current state (the backup gate).
func (m *Module) VolumeListLive(ctx context.Context, environmentID string) ([]map[string]any, error) {
	b, err := m.loadState(ctx, environmentID, StateVolumes)
	if err != nil {
		return nil, err
	}
	return parseVolumes(b)
}

func parseVolumes(b []byte) ([]map[string]any, error) {
	var list struct{ Volumes []map[string]any }
	if json.Unmarshal(b, &list) != nil {
		return nil, errors.New("Invalid engine response")
	}
	if list.Volumes == nil {
		list.Volumes = []map[string]any{}
	}
	return list.Volumes, nil
}
