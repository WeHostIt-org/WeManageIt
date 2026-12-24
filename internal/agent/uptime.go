package agent

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Uptime checks (-uptime): the agent keeps the check plan Core sends it,
// runs each monitor on its own schedule with internal/probe, posts results
// every few seconds (at once when a monitor changes state), keeps what Core
// cannot receive in a ring and uploads it later, flagged late. A watcher
// agent also tells people directly when Core cannot be reached.

const (
	// uptimeFlush is how often results are posted; a change of state is
	// posted at once.
	uptimeFlush = 5 * time.Second
	// uptimeHeartbeat posts even without results, so Core knows the agent
	// checks and which plan it runs.
	uptimeHeartbeat = 30 * time.Second
	// ringMax and ringAge bound the results kept while Core is unreachable.
	ringMax = 50000
	ringAge = 24 * time.Hour
	// uptimeParallel bounds the checks running at once.
	uptimeParallel = 32
	planMagic      = "WMIUPTIME1"
)

// uptimeCheck is one monitor of the plan with its schedule.
type uptimeCheck struct {
	mon      agentprotocol.UptimeMonitor
	spec     probe.Spec
	interval time.Duration
	next     time.Time
	running  bool
	// last is the last result: -1 none yet, 0 down, 1 up.
	last int
}

type uptimeRunner struct {
	c    *Client
	file string
	now  func() time.Time
	env  probe.Env
	// post sends results to Core; key returns the identity's private key.
	// Tests replace both.
	post func(ctx context.Context, in agentprotocol.UptimeResults) (agentprotocol.UptimeResultsReply, error)
	key  func() ([]byte, error)
	core string

	mu       sync.Mutex
	plan     *agentprotocol.UptimePlan
	checks   map[string]*uptimeCheck
	pending  []agentprotocol.UptimeResult
	ring     resultRing
	lastPost time.Time
	lastSent time.Time
	urgent   chan struct{}
	sem      chan struct{}
	watch    *watcher
}

func newUptime(c *Client) *uptimeRunner {
	u := &uptimeRunner{c: c, file: filepath.Join(filepath.Dir(c.config.StateFile), "uptime-plan.sealed"), now: time.Now, core: c.config.Core,
		checks: map[string]*uptimeCheck{}, ring: resultRing{max: ringMax, age: ringAge}, urgent: make(chan struct{}, 1), sem: make(chan struct{}, uptimeParallel)}
	u.env.Exec = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		platform.IsolateCommand(cmd)
		cmd.WaitDelay = 2 * time.Second
		return cmd.CombinedOutput()
	}
	u.post = func(ctx context.Context, in agentprotocol.UptimeResults) (agentprotocol.UptimeResultsReply, error) {
		var reply agentprotocol.UptimeResultsReply
		_, err := c.post(ctx, "uptime/results", in, &reply, true)
		return reply, err
	}
	u.key = func() ([]byte, error) {
		c.mu.RLock()
		identity := c.identity
		c.mu.RUnlock()
		key, err := privateKey(identity)
		if err != nil {
			return nil, err
		}
		return key.Seed(), nil
	}
	u.watch = newWatcher(c)
	return u
}

// sealKey derives the plan's sealing key from the agent's identity key.
func (u *uptimeRunner) sealKey() ([]byte, error) {
	secret, err := u.key()
	if err != nil {
		return nil, err
	}
	return hkdf.Key(sha256.New, secret, nil, "wemanageit agent uptime plan v1", 32)
}

func (u *uptimeRunner) seal(plain []byte) ([]byte, error) {
	key, err := u.sealKey()
	if err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return append(append([]byte(planMagic), nonce...), gcm.Seal(nil, nonce, plain, []byte(planMagic))...), nil
}

func (u *uptimeRunner) open(sealed []byte) ([]byte, error) {
	key, err := u.sealKey()
	if err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	if !bytes.HasPrefix(sealed, []byte(planMagic)) || len(sealed) < len(planMagic)+gcm.NonceSize() {
		return nil, errors.New("not a sealed uptime plan")
	}
	rest := sealed[len(planMagic):]
	return gcm.Open(nil, rest[:gcm.NonceSize()], rest[gcm.NonceSize():], []byte(planMagic))
}

// persist writes the plan sealed, mode 0600, replacing the file atomically.
func (u *uptimeRunner) persist(p *agentprotocol.UptimePlan) error {
	plain, err := json.Marshal(p)
	if err != nil {
		return err
	}
	sealed, err := u.seal(plain)
	if err != nil {
		return err
	}
	dir := filepath.Dir(u.file)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".uptime-plan-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(sealed)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp, u.file)
}

// load reads the plan kept from an earlier run, so checks go on while Core
// is unreachable.
func (u *uptimeRunner) load() error {
	sealed, err := os.ReadFile(u.file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := u.open(sealed)
	if err != nil {
		return fmt.Errorf("the stored uptime plan cannot be opened (%v); waiting for Core to send it again", err)
	}
	var p agentprotocol.UptimePlan
	if err = json.Unmarshal(plain, &p); err != nil {
		return err
	}
	return u.install(&p, false)
}

// reseal stores the plan again under the current identity key, after a
// certificate renewal replaced it.
func (u *uptimeRunner) reseal() {
	u.mu.Lock()
	p := u.plan
	u.mu.Unlock()
	if p == nil {
		return
	}
	if err := u.persist(p); err != nil {
		slog.Error("Uptime: could not store the check plan again after renewal", "error", err)
	}
}

// applyPlan verifies and installs a plan from an uptime-plan task, and
// returns the version now running.
func (u *uptimeRunner) applyPlan(raw []byte) (int, error) {
	var p agentprotocol.UptimePlan
	if err := json.Unmarshal(raw, &p); err != nil {
		return 0, errors.New("Invalid uptime plan")
	}
	u.c.mu.RLock()
	self := u.c.identity.ID
	u.c.mu.RUnlock()
	if p.Agent != self {
		return 0, errors.New("This uptime plan is for another server")
	}
	if p.Digest != agentprotocol.PlanDigest(p) {
		return 0, errors.New("The uptime plan does not match its digest")
	}
	u.mu.Lock()
	current := 0
	if u.plan != nil {
		current = u.plan.Version
	}
	u.mu.Unlock()
	if p.Version < current {
		return current, fmt.Errorf("Refusing uptime plan %d: version %d is already running", p.Version, current)
	}
	return p.Version, u.install(&p, true)
}

// install checks a plan's monitors and swaps it in, keeping the schedule
// and last state of monitors that stay.
func (u *uptimeRunner) install(p *agentprotocol.UptimePlan, store bool) error {
	checks := map[string]*uptimeCheck{}
	now := u.now()
	for _, mon := range p.Monitors {
		var spec probe.Spec
		if err := json.Unmarshal(mon.Spec, &spec); err != nil {
			return fmt.Errorf("monitor %s: %v", mon.Name, err)
		}
		spec.Type = mon.Type
		if !probe.Known(spec.Type) {
			// This build leaves the type out (probe_lean): no answer is
			// better than a false "down".
			continue
		}
		interval := time.Duration(min(max(mon.Interval, 20), 86400)) * time.Second
		checks[mon.ID] = &uptimeCheck{mon: mon, spec: spec, interval: interval, next: now.Add(spread(mon.ID, interval)), last: -1}
	}
	if store {
		if err := u.persist(p); err != nil {
			return fmt.Errorf("could not store the uptime plan: %v", err)
		}
	}
	u.mu.Lock()
	for id, ch := range checks {
		if old := u.checks[id]; old != nil {
			ch.last, ch.running = old.last, old.running
			if old.interval == ch.interval {
				ch.next = old.next
			}
		}
	}
	u.plan, u.checks = p, checks
	u.mu.Unlock()
	return nil
}

// spread delays a monitor's first check by up to its interval, so a new
// plan does not fire every check at once.
func spread(id string, interval time.Duration) time.Duration {
	h := fnv.New32a()
	h.Write([]byte(id))
	return time.Duration(h.Sum32()%uint32(max(interval/time.Second, 1))) * time.Second
}

// due returns the checks whose time has come and schedules their next run.
// A check still running skips its turn.
func (u *uptimeRunner) due(now time.Time) []*uptimeCheck {
	if u.c.personal.Load() {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []*uptimeCheck{}
	for _, ch := range u.checks {
		if ch.next.After(now) {
			continue
		}
		ch.next = now.Add(ch.interval)
		if ch.running {
			continue
		}
		ch.running = true
		out = append(out, ch)
	}
	slices.SortFunc(out, func(a, b *uptimeCheck) int { return strings.Compare(a.mon.ID, b.mon.ID) })
	return out
}

// runCheck checks one monitor.
func (u *uptimeRunner) runCheck(ctx context.Context, ch *uptimeCheck) agentprotocol.UptimeResult {
	spec := ch.spec
	at := u.now()
	r := probe.Run(ctx, &spec, &u.env)
	msg := r.Message
	if len(msg) > 500 {
		msg = msg[:500]
	}
	res := agentprotocol.UptimeResult{Monitor: ch.mon.ID, At: at.UTC(), Up: r.Up, LatencyMs: int(r.Latency / time.Millisecond), Message: msg}
	if r.Journey != nil {
		res.Journey, _ = json.Marshal(r.Journey)
	}
	return res
}

// postSize is how many of the results one post carries: at most
// MaxUptimeResults, of them MaxUptimeJourneys with a journey's steps.
func postSize(list []agentprotocol.UptimeResult) int {
	journeys := 0
	for i, r := range list[:min(len(list), agentprotocol.MaxUptimeResults)] {
		if len(r.Journey) > 0 {
			if journeys++; journeys > agentprotocol.MaxUptimeJourneys {
				return i
			}
		}
	}
	return min(len(list), agentprotocol.MaxUptimeResults)
}

// record keeps a scheduled result for the next post; a change of state
// asks for a post at once.
func (u *uptimeRunner) record(ch *uptimeCheck, res agentprotocol.UptimeResult) {
	state := 0
	if res.Up {
		state = 1
	}
	u.mu.Lock()
	ch.running = false
	changed := ch.last != state
	ch.last = state
	u.pending = append(u.pending, res)
	if len(u.pending) > ringMax {
		u.pending = u.pending[len(u.pending)-ringMax:]
	}
	u.mu.Unlock()
	if changed {
		select {
		case u.urgent <- struct{}{}:
		default:
		}
	}
}

// flush posts pending results, then results buffered while Core was
// unreachable. What cannot be posted goes to the ring, flagged late.
func (u *uptimeRunner) flush(ctx context.Context) {
	u.mu.Lock()
	batch := u.pending
	u.pending = nil
	version := 0
	if u.plan != nil {
		version = u.plan.Version
	}
	heartbeat := u.now().Sub(u.lastPost) >= uptimeHeartbeat
	u.mu.Unlock()
	send := func(results []agentprotocol.UptimeResult) error {
		if results == nil {
			results = []agentprotocol.UptimeResult{}
		}
		_, err := u.post(ctx, agentprotocol.UptimeResults{Plan: version, Core: u.core, Results: results, Types: probe.Types()})
		if err == nil {
			u.mu.Lock()
			u.lastPost = u.now()
			u.mu.Unlock()
		}
		return err
	}
	for len(batch) > 0 || heartbeat {
		n := postSize(batch)
		if err := send(batch[:n]); err != nil {
			u.mu.Lock()
			u.ring.add(u.now(), batch...)
			u.mu.Unlock()
			return
		}
		batch, heartbeat = batch[n:], false
	}
	for ctx.Err() == nil {
		u.mu.Lock()
		chunk := u.ring.peek(u.now(), agentprotocol.MaxUptimeResults)
		u.mu.Unlock()
		chunk = chunk[:postSize(chunk)]
		if len(chunk) == 0 || send(chunk) != nil {
			return
		}
		u.mu.Lock()
		u.ring.drop(len(chunk))
		u.mu.Unlock()
	}
}

// run checks and posts until ctx ends.
func (u *uptimeRunner) run(ctx context.Context) {
	if err := u.load(); err != nil {
		slog.ErrorContext(ctx, "Uptime: could not load the check plan", "error", err)
	}
	var running sync.WaitGroup
	defer running.Wait()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var lastFlush, lastWatch time.Time
	for {
		now := u.now()
		for _, ch := range u.due(now) {
			running.Add(1)
			go func() {
				defer running.Done()
				select {
				case u.sem <- struct{}{}:
				case <-ctx.Done():
					u.mu.Lock()
					ch.running = false
					u.mu.Unlock()
					return
				}
				defer func() { <-u.sem }()
				u.record(ch, u.runCheck(ctx, ch))
			}()
		}
		urgent := false
		select {
		case <-ctx.Done():
			return
		case <-u.urgent:
			urgent = true
		case <-tick.C:
		}
		now = u.now()
		if urgent || now.Sub(lastFlush) >= uptimeFlush {
			lastFlush = now
			fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			u.flush(fctx)
			cancel()
		}
		if now.Sub(lastWatch) >= 15*time.Second {
			lastWatch = now
			u.mu.Lock()
			plan := u.plan
			summary := u.summaryLocked()
			u.mu.Unlock()
			ok, why := u.c.coreState()
			wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			u.watch.tick(wctx, plan, ok, why, summary)
			cancel()
		}
	}
}

// summaryLocked says how the plan's monitors are, for watcher messages.
func (u *uptimeRunner) summaryLocked() string {
	up, down := 0, []string{}
	for _, ch := range u.checks {
		switch ch.last {
		case 1:
			up++
		case 0:
			down = append(down, ch.mon.Name)
		}
	}
	slices.Sort(down)
	s := fmt.Sprintf("%d monitors up, %d down", up, len(down))
	if len(down) > 0 {
		names := down
		if len(names) > 5 {
			names = append(names[:5:5], fmt.Sprintf("%d more", len(down)-5))
		}
		s += " (" + strings.Join(names, ", ") + ")"
	}
	return s
}

// probeNow answers an uptime-probe task: the listed monitors, checked now.
func (u *uptimeRunner) probeNow(ctx context.Context, raw []byte) (agentprotocol.UptimeProbeReply, error) {
	var in agentprotocol.UptimeProbe
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Monitors) > 500 {
		return agentprotocol.UptimeProbeReply{}, errors.New("Invalid uptime probe")
	}
	u.mu.Lock()
	list := []*uptimeCheck{}
	for _, id := range in.Monitors {
		// A journey is not run again on demand: it may take longer than Core
		// waits, and its steps may not be meant to run twice.
		if ch := u.checks[id]; ch != nil && ch.spec.Journey == nil {
			list = append(list, ch)
		}
	}
	u.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	out := make([]agentprotocol.UptimeResult, len(list))
	var wg sync.WaitGroup
	for i, ch := range list {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = u.runCheck(ctx, ch) }()
	}
	wg.Wait()
	return agentprotocol.UptimeProbeReply{Results: out}, nil
}

// resultRing keeps results Core could not receive: at most max, none older
// than age, oldest first.
type resultRing struct {
	max   int
	age   time.Duration
	items []agentprotocol.UptimeResult
}

// add buffers results, flagged late, dropping the oldest beyond the bounds.
func (r *resultRing) add(now time.Time, items ...agentprotocol.UptimeResult) {
	for _, it := range items {
		it.Late = true
		if it.Up {
			// Thousands may wait here: only failures keep their steps.
			it.Journey = nil
		}
		r.items = append(r.items, it)
	}
	r.trim(now)
}

func (r *resultRing) trim(now time.Time) {
	cut := 0
	for cut < len(r.items) && now.Sub(r.items[cut].At) > r.age {
		cut++
	}
	if over := len(r.items) - cut - r.max; over > 0 {
		cut += over
	}
	if cut > 0 {
		r.items = slices.Clone(r.items[cut:])
	}
}

// peek returns up to n of the oldest results.
func (r *resultRing) peek(now time.Time, n int) []agentprotocol.UptimeResult {
	r.trim(now)
	return slices.Clone(r.items[:min(n, len(r.items))])
}

// drop removes the n oldest results, once they were uploaded.
func (r *resultRing) drop(n int) {
	r.items = slices.Clone(r.items[min(n, len(r.items)):])
}

func (r *resultRing) len() int { return len(r.items) }

// uptimeTask answers uptime-plan and uptime-probe tasks.
func (c *Client) uptimeTask(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	if c.uptime == nil {
		return errors.New("This agent does not run uptime checks; restart it with -uptime")
	}
	var reply any
	if task.Kind == agentprotocol.UptimePlanTask {
		version, err := c.uptime.applyPlan(task.Body)
		if err != nil {
			return err
		}
		reply = map[string]int{"version": version}
	} else {
		r, err := c.uptime.probeNow(ctx, task.Body)
		if err != nil {
			return err
		}
		reply = r
	}
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(body)
	return err
}
