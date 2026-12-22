package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/statecache"
	"wemanageit/internal/platform/timing"
)

// MaxHealthWait is the longest a health read may ask Core to wait, in
// seconds.
const MaxHealthWait = 30

// health answers GET /api/environments/{id}/health: what the engine (or
// cluster) reports. With ?wait=<seconds> the answer is always 200 and comes
// within that time: a Server that cannot be read is a state (unreachable,
// with the error and the last known facts), not a failed request, so a page
// that watches many Servers never waits long for one of them. Without it, a
// Server that cannot be read is a 502 or 503, as clients that only look at
// the status expect.
func (m *Module) health(w http.ResponseWriter, r *http.Request) {
	env, creds, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	if r.URL.Query().Has("wait") {
		seconds, err := strconv.Atoi(r.URL.Query().Get("wait"))
		if err != nil || seconds < 1 || seconds > MaxHealthWait {
			platform.Error(w, 400, fmt.Sprintf("wait must be 1 to %d seconds", MaxHealthWait))
			return
		}
		m.healthState(w, r, env, creds, time.Duration(seconds)*time.Second)
		return
	}
	if env.Kind == "kubernetes" {
		if m.Environments.KubernetesHealth == nil {
			platform.Error(w, 503, "Kubernetes support unavailable")
			return
		}
		h, err := m.Environments.KubernetesHealth(r.Context(), env, creds)
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		platform.JSON(w, 200, h)
		return
	}
	res, ok := m.states(w, r, StateHost)
	if !ok {
		return
	}
	facts, err := engineFacts(res[0].Data)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, facts)
}

// healthState answers a health read within wait.
func (m *Module) healthState(w http.ResponseWriter, r *http.Request, env environments.Environment, creds *environments.TLSCredentials, wait time.Duration) {
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	var facts map[string]any
	var res statecache.Result
	var err error
	if env.Kind == "kubernetes" {
		facts, res, err = m.clusters.read(ctx, env, creds, m.Environments.KubernetesHealth)
	} else if res, err = m.readState(ctx, env.ID, StateHost); err == nil {
		facts, err = engineFacts(res.Data)
	}
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if r.Context().Err() != nil {
		return // The client left.
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, statecache.ErrPending) {
		err = fmt.Errorf("%s did not answer in time (timeout after %d seconds)", env.Name, int(wait/time.Second))
	}
	out := map[string]any{}
	for k, v := range facts {
		out[k] = v
	}
	out["state"], out["stale"] = "connected", false
	if facts != nil {
		out["checkedAt"] = res.At.UTC()
		res.Headers(w)
	}
	if err != nil {
		out["state"], out["error"], out["stale"] = "unreachable", err.Error(), facts != nil
	}
	platform.JSON(w, 200, out)
}

// engineFacts are the health facts in a Server's host state (HostState).
func engineFacts(host []byte) (map[string]any, error) {
	var bundle map[string]json.RawMessage
	var data map[string]any
	var version struct {
		APIVersion string `json:"ApiVersion"`
		Components []struct{ Name string }
	}
	if json.Unmarshal(host, &bundle) != nil || json.Unmarshal(bundle["/info"], &data) != nil || json.Unmarshal(bundle["/version"], &version) != nil {
		return nil, errors.New("Invalid engine response")
	}
	product := "Docker"
	for _, c := range version.Components {
		if strings.Contains(strings.ToLower(c.Name), "podman") {
			product = "Podman"
		}
	}
	return map[string]any{"name": data["Name"], "version": data["ServerVersion"], "os": data["OperatingSystem"], "cpus": data["NCPU"], "memory": data["MemTotal"], "containers": data["Containers"], "running": data["ContainersRunning"], "engine": product, "apiVersion": version.APIVersion}, nil
}

// clusterLimit is how long one read of a cluster's health may take once
// nobody waits for it any more.
const clusterLimit = time.Minute

// clusterHealth keeps each Kubernetes cluster's last known health in this
// process. Clusters are not in the state cache (docs/CACHE.md): every read
// asks the cluster, reads at the same time share one answer, and a cluster
// that does not answer in time leaves the last known facts.
type clusterHealth struct {
	mu    sync.Mutex
	known map[string]*cluster
}

type cluster struct {
	endpoint string
	facts    map[string]any
	at       time.Time
	flight   *clusterRead
}

type clusterRead struct {
	done  chan struct{}
	facts map[string]any
	at    time.Time
	err   error
}

type clusterReader func(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (map[string]any, error)

// read returns the cluster's health. When it fails, or ctx ends first, the
// last known facts (nil when there are none) come back with Result.Error
// set, or the error itself when nothing is known.
func (h *clusterHealth) read(ctx context.Context, env environments.Environment, creds *environments.TLSCredentials, read clusterReader) (map[string]any, statecache.Result, error) {
	if read == nil {
		return nil, statecache.Result{}, errors.New("Kubernetes support unavailable")
	}
	h.mu.Lock()
	if h.known == nil {
		h.known = map[string]*cluster{}
	}
	c := h.known[env.ID]
	if c == nil || c.endpoint != env.Endpoint {
		c = &cluster{endpoint: env.Endpoint}
		h.known[env.ID] = c
	}
	f := c.flight
	if f == nil {
		f = &clusterRead{done: make(chan struct{})}
		c.flight = f
		// The read goes on when this request's time is up, so the next one
		// finds its answer.
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), clusterLimit)
		go func() {
			defer cancel()
			facts, err := read(bg, env, creds)
			h.mu.Lock()
			f.facts, f.at, f.err = facts, time.Now(), err
			if err == nil {
				c.facts, c.at = facts, f.at
			}
			c.flight = nil
			h.mu.Unlock()
			close(f.done)
		}()
	}
	h.mu.Unlock()
	defer timing.Begin(ctx, timing.Agent).End(timing.Agent)
	var err error
	select {
	case <-f.done:
		if f.err == nil {
			return f.facts, statecache.Result{At: f.at, Source: "live"}, nil
		}
		err = f.err
	case <-ctx.Done():
		err = ctx.Err()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.facts == nil {
		return nil, statecache.Result{}, err
	}
	reason := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		reason = env.Name + " did not answer in time (timeout)"
	}
	return c.facts, statecache.Result{At: c.at, Source: "cache", Error: reason}, nil
}
