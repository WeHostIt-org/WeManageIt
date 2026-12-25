package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netmesh"
)

// Network quality probes (-network-probes, docs/NETWORK-QUALITY.md): the
// agent keeps the links Core sends it in memory, measures each on its own
// schedule within its own bounds, and posts rounds every few seconds. With
// -network-echo-port it also answers other servers' signed UDP echoes.

const (
	meshFlush     = 5 * time.Second
	meshHeartbeat = 30 * time.Second
	// meshKeepMax bounds the rounds kept while Core is unreachable.
	meshKeepMax = 20000
	// meshGap is the time between the packets of a round.
	meshGap = 100 * time.Millisecond
	// meshParallel bounds the rounds running at once.
	meshParallel = 64
)

type meshLink struct {
	link    agentprotocol.NetMeshLink
	next    time.Time
	running bool
}

type meshRunner struct {
	c   *Client
	now func() time.Time
	// Tests replace measure, trace, resolve and post.
	measure func(ctx context.Context, s netmesh.Spec) ([]time.Duration, error)
	trace   func(ctx context.Context, a netip.Addr) agentprotocol.NetMeshPath
	resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	post    func(ctx context.Context, in agentprotocol.NetMeshResults) (agentprotocol.NetMeshResultsReply, error)

	mu       sync.Mutex
	plan     *agentprotocol.NetMeshPlan
	links    map[string]*meshLink
	keys     map[string][]byte
	pending  []agentprotocol.NetMeshRound
	lastPost time.Time
	problem  string
	echo     *netmesh.Responder
	budget   meshBudget
	sem      chan struct{}
	tracing  sync.Mutex
}

func newMesh(c *Client) *meshRunner {
	u := &meshRunner{c: c, now: time.Now, links: map[string]*meshLink{}, keys: map[string][]byte{}, measure: netmesh.Measure, trace: netmesh.Trace,
		sem: make(chan struct{}, meshParallel)}
	u.resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	u.post = func(ctx context.Context, in agentprotocol.NetMeshResults) (agentprotocol.NetMeshResultsReply, error) {
		var reply agentprotocol.NetMeshResultsReply
		_, err := c.post(ctx, "netmesh/results", in, &reply, true)
		return reply, err
	}
	return u
}

// meshBudget is a token bucket of packets: a second's worth can be saved.
type meshBudget struct {
	tokens float64
	at     time.Time
}

func (b *meshBudget) take(now time.Time, n int) bool {
	const rate = float64(agentprotocol.NetMeshPacketsASecond)
	if b.at.IsZero() {
		b.tokens = rate
	} else {
		b.tokens = min(rate, b.tokens+now.Sub(b.at).Seconds()*rate)
	}
	b.at = now
	if b.tokens < float64(n) {
		return false
	}
	b.tokens -= float64(n)
	return true
}

// clampLink fits a link to the agent's own bounds.
func clampLink(l agentprotocol.NetMeshLink) (agentprotocol.NetMeshLink, error) {
	if l.ID == "" || len(l.ID) > 64 || l.Address == "" || len(l.Address) > 253 {
		return l, errors.New("a link has no address")
	}
	if !slices.Contains([]string{agentprotocol.NetMeshICMP, agentprotocol.NetMeshTCP, agentprotocol.NetMeshUDP}, l.Method) {
		return l, fmt.Errorf("unknown probe method %q", l.Method)
	}
	if l.Method != agentprotocol.NetMeshICMP && (l.Port < 1 || l.Port > 65535) {
		return l, errors.New("a link has no port")
	}
	if a, err := netip.ParseAddr(l.Address); err == nil {
		if why := netmesh.Refused(a); why != "" {
			return l, fmt.Errorf("%s %s", l.Address, why)
		}
	}
	l.Interval = min(max(l.Interval, agentprotocol.NetMeshMinInterval), agentprotocol.NetMeshMaxInterval)
	l.Count = min(max(l.Count, 1), agentprotocol.NetMeshMaxCount)
	l.Size = min(max(l.Size, 0), agentprotocol.NetMeshMaxSize)
	l.TimeoutMs = min(max(l.TimeoutMs, 100), agentprotocol.NetMeshMaxTimeoutMs)
	return l, nil
}

// apply installs a plan and returns the version now running.
func (u *meshRunner) apply(raw []byte, self string) (int, error) {
	var p agentprotocol.NetMeshPlan
	if err := json.Unmarshal(raw, &p); err != nil {
		return 0, errors.New("Invalid network probe plan")
	}
	if p.Agent != self {
		return 0, errors.New("This network probe plan is for another server")
	}
	if p.Digest != agentprotocol.NetMeshDigest(p) {
		return 0, errors.New("The network probe plan does not match its digest")
	}
	if len(p.Links) > agentprotocol.NetMeshMaxLinks {
		return 0, fmt.Errorf("The network probe plan has more than %d links", agentprotocol.NetMeshMaxLinks)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.plan != nil && p.Version < u.plan.Version {
		return u.plan.Version, fmt.Errorf("Refusing network probe plan %d: version %d is already running", p.Version, u.plan.Version)
	}
	now := u.now()
	links := map[string]*meshLink{}
	for _, l := range p.Links {
		l, err := clampLink(l)
		if err != nil {
			slog.Warn("Network probes: a link of the plan is refused", "link", l.ID, "error", err)
			continue
		}
		next := now.Add(spread(l.ID, time.Duration(l.Interval)*time.Second))
		if old := u.links[l.ID]; old != nil && old.link.Interval == l.Interval {
			next = old.next
		}
		links[l.ID] = &meshLink{link: l, next: next}
	}
	keys := map[string][]byte{}
	for _, e := range p.Echo {
		keys[e.Group] = e.Key
	}
	u.plan, u.links, u.keys = &p, links, keys
	if u.echo != nil {
		u.echo.SetKeys(keys)
	}
	return p.Version, nil
}

// due returns the links to measure now, within the packet budget; a link
// over it waits for the next tick.
func (u *meshRunner) due(now time.Time) []*meshLink {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []*meshLink{}
	for _, l := range u.links {
		if !l.next.After(now) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b *meshLink) int {
		if c := a.next.Compare(b.next); c != 0 {
			return c
		}
		return strings.Compare(a.link.ID, b.link.ID)
	})
	kept := out[:0]
	for _, l := range out {
		interval := time.Duration(l.link.Interval) * time.Second
		if l.running {
			l.next = now.Add(interval)
			continue
		}
		if !u.budget.take(now, l.link.Count) {
			break
		}
		l.next, l.running = now.Add(interval), true
		kept = append(kept, l)
	}
	return kept
}

// address resolves a link's address and checks the result, each time: a
// name may change to an address probes never reach.
func (u *meshRunner) address(ctx context.Context, host string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap(), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := u.resolve(ctx, host)
	if err != nil || len(list) == 0 {
		return netip.Addr{}, errors.New("cannot resolve " + host)
	}
	for _, a := range list {
		if a.Unmap().Is4() {
			return a.Unmap(), nil
		}
	}
	return list[0], nil
}

// round measures one link once.
func (u *meshRunner) round(ctx context.Context, l agentprotocol.NetMeshLink) agentprotocol.NetMeshRound {
	at := u.now()
	fail := func(err error) agentprotocol.NetMeshRound {
		msg := err.Error()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return agentprotocol.NetMeshRound{Link: l.ID, At: at.UTC(), Error: msg}
	}
	a, err := u.address(ctx, l.Address)
	if err != nil {
		return fail(err)
	}
	u.mu.Lock()
	key := u.keys[l.Group]
	u.mu.Unlock()
	rtts, err := u.measure(ctx, netmesh.Spec{Method: l.Method, Address: a, Port: l.Port, Count: l.Count, Size: l.Size,
		Timeout: time.Duration(l.TimeoutMs) * time.Millisecond, Gap: meshGap, Group: l.Group, Key: key})
	if err != nil {
		return fail(err)
	}
	return netmesh.Summarize(l.ID, at, l.Count, rtts)
}

// record keeps a round for the next post.
func (u *meshRunner) record(l *meshLink, r agentprotocol.NetMeshRound) {
	u.mu.Lock()
	defer u.mu.Unlock()
	l.running = false
	if cur := u.links[l.link.ID]; cur == nil {
		return
	}
	if l.link.Method == agentprotocol.NetMeshICMP {
		u.problem = r.Error
	}
	u.pending = append(u.pending, r)
	if over := len(u.pending) - meshKeepMax; over > 0 {
		u.pending = slices.Clone(u.pending[over:])
	}
}

// flush posts what is pending; what Core does not take stays, for up to an
// hour.
func (u *meshRunner) flush(ctx context.Context) {
	for first := true; ; first = false {
		u.mu.Lock()
		now := u.now()
		cut := 0
		for cut < len(u.pending) && now.Sub(u.pending[cut].At) > agentprotocol.NetMeshKeep {
			cut++
		}
		u.pending = slices.Clone(u.pending[cut:])
		batch := slices.Clone(u.pending[:min(len(u.pending), agentprotocol.NetMeshMaxResults)])
		beat := first && now.Sub(u.lastPost) >= meshHeartbeat
		in := agentprotocol.NetMeshResults{Now: now.UTC(), Rounds: batch, Addresses: []string{}, Problem: u.problem}
		if u.plan != nil {
			in.Plan = u.plan.Version
		}
		if u.echo != nil {
			in.EchoPort = u.echo.Port()
		}
		u.mu.Unlock()
		if len(batch) == 0 && !beat {
			return
		}
		in.Addresses = meshAddresses()
		if _, err := u.post(ctx, in); err != nil {
			return
		}
		u.mu.Lock()
		u.lastPost = now
		u.pending = u.pending[min(len(batch), len(u.pending)):]
		u.mu.Unlock()
	}
}

// containerBridges are interfaces that belong to containers, not to the
// server's own network.
var containerBridges = []string{"docker", "br-", "veth", "cni", "flannel", "cali", "podman", "virbr", "lxc", "lxdbr"}

// meshAddresses are the server's own unicast addresses, private IPv4 ones
// first. Tests replace it.
var meshAddresses = func() []string {
	list, _ := net.Interfaces()
	var out []netip.Addr
	for _, i := range list {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || slices.ContainsFunc(containerBridges, func(p string) bool { return strings.HasPrefix(i.Name, p) }) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(p.IP); ok && netmesh.Refused(ip) == "" {
					out = append(out, ip.Unmap())
				}
			}
		}
	}
	rank := func(a netip.Addr) int {
		switch {
		case a.Is4() && a.IsPrivate():
			return 0
		case a.Is4():
			return 1
		}
		return 2
	}
	slices.SortStableFunc(out, func(a, b netip.Addr) int { return rank(a) - rank(b) })
	names := []string{}
	for _, a := range out[:min(len(out), 20)] {
		names = append(names, a.String())
	}
	return names
}

func (u *meshRunner) run(ctx context.Context) {
	var running sync.WaitGroup
	defer running.Wait()
	if port := u.c.config.NetworkEchoPort; port > 0 {
		echo, err := netmesh.Listen(port)
		if err != nil {
			slog.ErrorContext(ctx, "Network probes: could not listen for UDP echoes", "port", port, "error", err)
		} else {
			u.mu.Lock()
			u.echo = echo
			echo.SetKeys(u.keys)
			u.mu.Unlock()
			running.Add(1)
			go func() { defer running.Done(); echo.Serve(ctx) }()
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var lastFlush time.Time
	for {
		for _, l := range u.due(u.now()) {
			running.Add(1)
			go func() {
				defer running.Done()
				select {
				case u.sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-u.sem }()
				r := u.round(ctx, l.link)
				// A round cut short by the agent stopping is not a loss.
				if ctx.Err() == nil {
					u.record(l, r)
				}
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if now := u.now(); now.Sub(lastFlush) >= meshFlush {
			lastFlush = now
			fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			u.flush(fctx)
			cancel()
		}
	}
}

// path answers a netmesh-trace task: only for a link of the plan, one at a
// time.
func (u *meshRunner) path(ctx context.Context, raw []byte) (agentprotocol.NetMeshPath, error) {
	var in agentprotocol.NetMeshTrace
	if err := json.Unmarshal(raw, &in); err != nil {
		return agentprotocol.NetMeshPath{}, errors.New("Invalid path capture")
	}
	u.mu.Lock()
	l := u.links[in.Link]
	u.mu.Unlock()
	if l == nil {
		return agentprotocol.NetMeshPath{}, errors.New("This link is not in the server's network probe plan")
	}
	u.tracing.Lock()
	defer u.tracing.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	a, err := u.address(ctx, l.link.Address)
	if err != nil {
		return agentprotocol.NetMeshPath{At: u.now().UTC(), Address: l.link.Address, Hops: []agentprotocol.NetMeshHop{}, Error: err.Error()}, nil
	}
	return u.trace(ctx, a), nil
}

// meshTask answers netmesh-plan and netmesh-trace tasks.
func (c *Client) meshTask(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	if c.mesh == nil {
		return errors.New("This agent does not run network probes; restart it with -network-probes")
	}
	var reply any
	if task.Kind == agentprotocol.NetMeshPlanTask {
		c.mu.RLock()
		self := c.identity.ID
		c.mu.RUnlock()
		version, err := c.mesh.apply(task.Body, self)
		if err != nil {
			return err
		}
		reply = map[string]int{"version": version}
	} else {
		p, err := c.mesh.path(ctx, task.Body)
		if err != nil {
			return err
		}
		reply = p
	}
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(body)
	return err
}
