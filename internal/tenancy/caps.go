package tenancy

import (
	"context"
	"strconv"
	"sync"
	"time"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Caps on a tenant's containers (TN5, docs/TENANCY.md "Caps on a tenant's
// containers"). A plan or an override may cap, per server offered to the
// tenant, how many containers the tenant has there and the sum of their
// memory and CPU limits (kinds containers, container_memory and
// container_cpus, PerServer). There is no row per container, so the
// database cannot count them as it counts servers or Stacks: Core counts
// on the server itself, asking its agent as the tenant for the tenant's
// containers (owned by label and name together) and reading each one's
// limits from Docker's record. Every tenant container must set a memory
// and a CPU limit (the workload policy refuses one without), so the sum of
// limits is what a tenant reserves. A stopped container still counts: it
// can be started again without a check. A Compose Stack being deployed
// again does not count its own current containers, which the deploy
// replaces.

// capError is a cap a change would pass.
type capError struct {
	Kind    string
	Limit   int64
	Message string
}

func (e *capError) Error() string { return e.Message }

// serverCaps are a tenant's per-server caps; nil is no cap.
type serverCaps struct {
	containers, memory, cpus, disk *int64
}

func (c serverCaps) none() bool {
	return c.containers == nil && c.memory == nil && c.cpus == nil && c.disk == nil
}

// capsOf reads tenant t's effective per-server caps.
func (m *Module) capsOf(ctx context.Context, t tenant.ID) (serverCaps, error) {
	q, _, err := readQuota(tenant.AsPlatform(ctx), m.DB, t)
	if err != nil {
		return serverCaps{}, err
	}
	return serverCaps{containers: q.Limits["containers"].Hard, memory: q.Limits["container_memory"].Hard, cpus: q.Limits["container_cpus"].Hard, disk: q.Limits["container_disk"].Hard}, nil
}

// withinCaps checks that what tenant t reserves on server, with need
// added, stays within its caps. except is a Compose project whose current
// containers a deploy replaces. While the change runs, other checks of
// the same tenant and server wait (an advisory lock held on its own
// connection, so every Core queues on it); release ends the wait.
func (m *Module) withinCaps(ctx context.Context, t tenant.ID, server string, need workload.Footprint, except string) (release func(), err error) {
	release = func() {}
	caps, err := m.capsOf(ctx, t)
	if err != nil {
		return release, err
	}
	// On a shared server, the tenant's share there narrows its caps
	// (shares.go).
	if caps, err = m.shareOf(ctx, t, server, caps); err != nil {
		return release, err
	}
	if caps.none() {
		return release, nil
	}
	conn, err := m.DB.Acquire(tenant.AsPlatform(ctx))
	if err != nil {
		return release, err
	}
	key := "wmi.tenant.caps:" + strconv.FormatInt(int64(t), 10) + ":" + server
	if _, err := conn.Exec(tenant.AsPlatform(ctx), `SELECT pg_advisory_lock(hashtextextended($1,0))`, key); err != nil {
		conn.Release()
		return release, err
	}
	release = func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1,0))`, key)
		conn.Release()
	}
	used, err := m.reserved(ctx, t, server, except, caps.memory != nil || caps.cpus != nil)
	if err != nil {
		release()
		return func() {}, err
	}
	// Disk cannot be known before the work runs, so the cap refuses new
	// work once what the tenant already takes there reaches it.
	if caps.disk != nil {
		if m.TenantDisk == nil {
			release()
			return func() {}, errNoAgent
		}
		disk, err := m.disk.read(ctx, server, t, *caps.disk, m.TenantDisk)
		if err != nil {
			release()
			return func() {}, err
		}
		if disk >= *caps.disk {
			release()
			return func() {}, &capError{Kind: "container_disk", Limit: *caps.disk,
				Message: "This tenant's containers and volumes use " + strconv.FormatInt(disk>>20, 10) + " MiB of its " + strconv.FormatInt(*caps.disk>>20, 10) + " MiB of disk on this server. Remove containers or volumes, or ask your provider for a higher limit. Nothing was changed."}
		}
	}
	total := used.Add(need)
	for _, c := range []struct {
		kind  string
		limit *int64
		value int64
		say   func(int64) string
	}{
		{"containers", caps.containers, total.Containers, func(n int64) string { return strconv.FormatInt(n, 10) + " containers" }},
		{"container_memory", caps.memory, total.Memory, func(n int64) string { return strconv.FormatInt(n>>20, 10) + " MiB of container memory" }},
		{"container_cpus", caps.cpus, total.MilliCPUs, func(n int64) string { return strconv.FormatFloat(float64(n)/1000, 'f', -1, 64) + " CPUs" }},
	} {
		if c.limit != nil && c.value > *c.limit {
			release()
			return func() {}, &capError{Kind: c.kind, Limit: *c.limit,
				Message: "This tenant has reached its limit of " + c.say(*c.limit) + " on this server. Remove or shrink a container, or ask your provider for a higher limit. Nothing was changed."}
		}
	}
	return release, nil
}

// reserved is what tenant t's containers on server reserve now, leaving
// out the containers of Compose project except. Limits are read only when
// a memory or CPU cap needs them (one inspection per container).
func (m *Module) reserved(ctx context.Context, t tenant.ID, server, except string, limits bool) (workload.Footprint, error) {
	list, err := m.ownContainers(ctx, t, server)
	if err != nil {
		return workload.Footprint{}, err
	}
	var out workload.Footprint
	for _, c := range list {
		if except != "" && c.Project == except {
			continue
		}
		if !limits {
			out.Containers++
			continue
		}
		var raw []byte
		if m.TenantDocker == nil {
			return out, errNoAgent
		}
		status, data, err := m.TenantDocker(tenant.With(ctx, t), server, "GET", "/containers/"+c.ID+"/json", nil)
		if err != nil {
			return out, err
		}
		if status == 200 {
			raw = data
		}
		out = out.Add(workload.InspectFootprint(raw))
	}
	return out, nil
}

// diskFresh is how long a tenant's disk use on a server is taken as read:
// sizing every volume asks Docker to walk them all, so each create or
// deploy does not ask again. A reading at or over the cap is read again,
// so removing volumes takes effect at once.
const diskFresh = 3 * time.Minute

// diskCacheMax bounds the readings kept.
const diskCacheMax = 4096

type diskReading struct {
	used int64
	at   time.Time
}

// diskCache keeps recent disk readings per tenant and server.
type diskCache struct {
	mu   sync.Mutex
	seen map[string]diskReading
	now  func() time.Time
}

func (c *diskCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// read is tenant t's disk use on server: a fresh enough reading under
// limit, else a new one.
func (c *diskCache) read(ctx context.Context, server string, t tenant.ID, limit int64, measure func(context.Context, string, tenant.ID) (int64, error)) (int64, error) {
	key := strconv.FormatInt(int64(t), 10) + ":" + server
	c.mu.Lock()
	r, ok := c.seen[key]
	now := c.clock()
	c.mu.Unlock()
	if ok && now.Sub(r.at) < diskFresh && r.used < limit {
		return r.used, nil
	}
	used, err := measure(ctx, server, t)
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil || len(c.seen) >= diskCacheMax {
		fresh := map[string]diskReading{}
		for k, v := range c.seen {
			if now.Sub(v.at) < diskFresh && len(fresh) < diskCacheMax/2 {
				fresh[k] = v
			}
		}
		c.seen = fresh
	}
	c.seen[key] = diskReading{used: used, at: now}
	return used, nil
}
