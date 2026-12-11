package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/statecache"
)

// Kinds of a Server's state this module keeps in the state cache
// (docs/CACHE.md): what the engine reports, never a response rendered for
// one person.
const (
	// StateContainers is GET /containers/json?all=true.
	StateContainers = "containers"
	// StateImages is GET /images/json.
	StateImages = "images"
	// StateVolumes is GET /volumes.
	StateVolumes = "volumes"
	// StateNetworks is GET /networks with each network's inspection.
	StateNetworks = "networks"
	// StateHost is GET /info, /version and /plugins (HostState).
	StateHost = "host"
)

// StatePaths are the API paths (without /api) whose data each kind feeds,
// for change signals; {id} is the Server.
var StatePaths = map[string]string{
	StateContainers: "/environments/{id}/containers",
	StateImages:     "/environments/{id}/images",
	StateVolumes:    "/environments/{id}/volumes",
	StateNetworks:   "/environments/{id}/networks",
	StateHost:       "/environments/{id}/host",
}

// RegisterState makes c the module's cache of Servers' state and teaches
// it to read each kind.
func (m *Module) RegisterState(c *statecache.Cache) {
	m.State = c
	for _, kind := range []string{StateContainers, StateImages, StateVolumes, StateNetworks, StateHost} {
		k := statecache.Kind{Load: func(ctx context.Context, server string) ([]byte, error) { return m.loadState(ctx, server, kind) }}
		switch kind {
		case StateContainers:
			k.Normalize = normalizeContainers
		case StateHost:
			k.Normalize = normalizeHost
		}
		c.Register(kind, k)
	}
}

// loadState reads a kind of state from the Server, live.
func (m *Module) loadState(ctx context.Context, server, kind string) ([]byte, error) {
	env, creds, err := m.Environments.Get(ctx, server)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	if kind == StateHost {
		// The host facts include the engine's version: ask for it afresh,
		// so an engine upgraded or replaced outside WeManageIt is noticed
		// (and refused when too old) at the next refresh.
		ForgetEngineVersion(env.Kind, env.Endpoint)
	}
	e, err := NewEngine(ctx, env, creds, m.agentTransport())
	if err != nil {
		return nil, err
	}
	defer e.Close()
	switch kind {
	case StateContainers:
		return e.Call(ctx, "GET", "/containers/json?all=true", nil)
	case StateImages:
		return e.Call(ctx, "GET", "/images/json", nil)
	case StateVolumes:
		return e.Call(ctx, "GET", "/volumes", nil)
	case StateNetworks:
		b, err := e.Call(ctx, "GET", "/networks", nil)
		if err != nil {
			return nil, err
		}
		var list []rawNetwork
		if json.Unmarshal(b, &list) != nil {
			return nil, errors.New("Invalid engine response")
		}
		inspectNetworks(ctx, e, list)
		if list == nil {
			list = []rawNetwork{}
		}
		return json.Marshal(list)
	case StateHost:
		bundle := map[string]json.RawMessage{}
		for _, path := range []string{"/info", "/version", "/plugins"} {
			call := e
			if path == "/version" {
				// Unversioned, as NewEngine asks it: every engine and
				// compatible API answers it there.
				plain := *e
				plain.Prefix = ""
				call = &plain
			}
			b, err := call.Call(ctx, "GET", path, nil)
			if err != nil {
				// Managed plugins are optional: some compatible engines do
				// not implement them.
				if path == "/plugins" {
					continue
				}
				return nil, err
			}
			if !json.Valid(b) {
				return nil, errors.New("Invalid engine response")
			}
			bundle[path] = b
		}
		return json.Marshal(bundle)
	}
	return nil, errors.New("Unknown state")
}

// readState answers from the state cache, or live without one.
func (m *Module) readState(ctx context.Context, server, kind string) (statecache.Result, error) {
	if m.State == nil {
		data, err := m.loadState(ctx, server, kind)
		return statecache.Result{Data: data, At: time.Now(), Source: "direct"}, err
	}
	return m.State.Get(ctx, server, kind)
}

// state answers a request with a Server's state of kind, setting the
// headers that say how old it is; false when it wrote an error.
func (m *Module) state(w http.ResponseWriter, r *http.Request, kind string) ([]byte, bool) {
	res, ok := m.states(w, r, kind)
	if !ok {
		return nil, false
	}
	return res[0].Data, true
}

// states is state for several kinds of the same Server; the headers say
// the age of the oldest.
func (m *Module) states(w http.ResponseWriter, r *http.Request, kinds ...string) ([]statecache.Result, bool) {
	id := r.PathValue("id")
	env, _, err := m.Environments.Get(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return nil, false
	}
	if env.Kind == "kubernetes" {
		platform.Error(w, 502, fmt.Sprintf("%s is a Kubernetes cluster; Docker operations are not available there", env.Name))
		return nil, false
	}
	out := make([]statecache.Result, len(kinds))
	errs := make([]error, len(kinds))
	done := make(chan int, len(kinds))
	for i, kind := range kinds {
		go func() { out[i], errs[i] = m.readState(r.Context(), id, kind); done <- i }()
	}
	for range kinds {
		<-done
	}
	oldest := 0
	for i, err := range errs {
		if errors.Is(err, statecache.ErrPending) {
			w.Header().Set("Retry-After", "2")
			platform.Error(w, 503, env.Name+" has not answered yet. Its data appears here once it does; try again in a moment.")
			return nil, false
		}
		if err != nil {
			platform.Error(w, 502, err.Error())
			return nil, false
		}
		if out[i].At.Before(out[oldest].At) || (out[i].Error != "" && out[oldest].Error == "") {
			oldest = i
		}
	}
	out[oldest].Headers(w)
	return out, true
}

// Invalidate forgets a Server's cached state after a change made through
// Core, so the next read shows the change.
func (m *Module) Invalidate(ctx context.Context, server string) {
	if m.State != nil {
		m.State.Invalidate(ctx, server)
	}
}

// HostState is a Server's /info, /version and (when the engine has them)
// /plugins responses, from the state cache.
func (m *Module) HostState(ctx context.Context, server string) (map[string]json.RawMessage, statecache.Result, error) {
	res, err := m.readState(ctx, server, StateHost)
	if err != nil {
		return nil, res, err
	}
	bundle := map[string]json.RawMessage{}
	if json.Unmarshal(res.Data, &bundle) != nil {
		return nil, res, errors.New("Invalid engine response")
	}
	return bundle, res, nil
}

// Workload says how many containers (in any state) and volumes a Server's
// engine has, and the time of the older of the two reads: from the state
// cache, or, when fresh, from the engine itself (never the cache). A read
// that failed is an error: the caller cannot tell the Server is empty.
func (m *Module) Workload(ctx context.Context, server string, fresh bool) (containers, volumes int, at time.Time, err error) {
	read := m.readState
	if fresh {
		read = func(ctx context.Context, server, kind string) (statecache.Result, error) {
			data, err := m.loadState(ctx, server, kind)
			return statecache.Result{Data: data, At: time.Now(), Source: "live"}, err
		}
	}
	host, err := read(ctx, server, StateHost)
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	vols, err := read(ctx, server, StateVolumes)
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	return workloadOf(host, vols)
}

// workloadOf reads the container and volume counts from a Server's /info
// and /volumes answers. Any shape it does not know is an error, never
// "empty".
func workloadOf(host, vols statecache.Result) (containers, volumes int, at time.Time, err error) {
	if host.Error != "" || vols.Error != "" {
		return 0, 0, time.Time{}, errors.New("The Server's engine did not answer its last read")
	}
	bundle := map[string]json.RawMessage{}
	var info struct{ Containers *int }
	if json.Unmarshal(host.Data, &bundle) != nil || json.Unmarshal(bundle["/info"], &info) != nil || info.Containers == nil || *info.Containers < 0 {
		return 0, 0, time.Time{}, errors.New("Invalid engine response")
	}
	// Docker answers {"Volumes": [...] or null}; any other shape is not
	// taken as empty.
	var list map[string]json.RawMessage
	var named []json.RawMessage
	if json.Unmarshal(vols.Data, &list) != nil {
		return 0, 0, time.Time{}, errors.New("Invalid engine response")
	}
	if raw, ok := list["Volumes"]; !ok || json.Unmarshal(raw, &named) != nil {
		return 0, 0, time.Time{}, errors.New("Invalid engine response")
	}
	at = host.At
	if vols.At.Before(at) {
		at = vols.At
	}
	return *info.Containers, len(named), at, nil
}

// normalizeContainers leaves out the status text ("Up 5 minutes"), which
// changes every minute, when deciding whether the containers changed; the
// state (running, exited…) and health stay.
func normalizeContainers(b []byte) []byte {
	var rows []map[string]any
	if json.Unmarshal(b, &rows) != nil {
		return b
	}
	for _, row := range rows {
		status, _ := row["Status"].(string)
		delete(row, "Status")
		// Health shows only in the status text: keep it.
		for _, h := range []string{"(healthy)", "(unhealthy)", "(health: starting)"} {
			if strings.Contains(status, h) {
				row["Health"] = h
			}
		}
	}
	out, _ := json.Marshal(rows)
	return out
}

// normalizeHost leaves out the engine's clock and counters of its own
// goroutines and file descriptors.
func normalizeHost(b []byte) []byte {
	var bundle map[string]json.RawMessage
	if json.Unmarshal(b, &bundle) != nil {
		return b
	}
	var info map[string]any
	if json.Unmarshal(bundle["/info"], &info) == nil {
		for _, k := range []string{"SystemTime", "NGoroutines", "NFd", "NEventsListener"} {
			delete(info, k)
		}
		bundle["/info"], _ = json.Marshal(info)
	}
	out, _ := json.Marshal(bundle)
	return out
}
