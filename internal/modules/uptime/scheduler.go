package uptime

import (
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// live is a monitor as the scheduler holds it.
type live struct {
	id, name, typ string
	parent        string
	spec          probe.Spec
	interval      time.Duration
	retry         time.Duration
	maxRetries    int
	resendEvery   int
	active        bool
	resource      *Resource
	saveResponse  bool
	certExpiry    bool
	domainExpiry  bool
	// certNotified is the certificate warning day last sent (0 none, -1
	// expired).
	certNotified int

	// status is the last beat's status, or -1 before the first.
	status    int
	retries   int
	downCount int
	lastPush  time.Time
	lastBeat  time.Time
	next      time.Time
	running   bool
	index     int
}

// Change is an important beat (a state change) or a reminder that a
// monitor is still down, for notifications.
type Change struct {
	MonitorID string
	Name      string
	Type      string
	// From is the previous status (-1 for the first beat), To the new one.
	From, To int
	Message  string
	Latency  *int
	At       time.Time
	// Resend is true for a reminder while down.
	Resend bool
	Cert   *probe.Cert
}

type timers []*live

func (t timers) Len() int           { return len(t) }
func (t timers) Less(i, j int) bool { return t[i].next.Before(t[j].next) }
func (t timers) Swap(i, j int)      { t[i], t[j] = t[j], t[i]; t[i].index = i; t[j].index = j }
func (t *timers) Push(x any)        { l := x.(*live); l.index = len(*t); *t = append(*t, l) }
func (t *timers) Pop() any {
	old := *t
	l := old[len(old)-1]
	old[len(old)-1] = nil
	*t = old[:len(old)-1]
	l.index = -1
	return l
}

type beatRow struct {
	monitor   string
	at        time.Time
	status    int
	latency   *int
	message   string
	vantage   string
	important bool
	// verified is what the vantage points said (JSON), for decided beats.
	verified []byte
}

type statKey struct {
	monitor string
	period  byte
	bucket  time.Time
}

type statDelta struct {
	up, down, maintenance  int
	latencySum             int64
	latencyN               int
	latencyMin, latencyMax int
}

type scheduler struct {
	m       *Module
	mu      sync.Mutex
	mons    map[string]*live
	heap    timers
	wake    chan struct{}
	running atomic.Bool
	ready   chan struct{}

	sem   chan struct{}
	kinds map[string]chan struct{}
	hosts map[string]int

	batchMu sync.Mutex
	beats   []beatRow
	states  map[string]stateRow
	stats   map[statKey]*statDelta

	windows   []Window
	windowsAt time.Time
	// certDays are the settings' certificate warning days.
	certDays   []int
	settingsAt time.Time
	overran    atomic.Int64
	// domainBusy and deadmanBusy keep one domain sweep and one dead-man
	// request running at a time; deadmanNext is the next request.
	domainBusy  atomic.Bool
	deadmanBusy atomic.Bool
	deadmanNext time.Time
	checks      atomic.Int64
	lastPrune   time.Time
	inflight    sync.WaitGroup

	// statusBusy keeps one status domain sweep running at a time;
	// statusNext is the next sweep.
	statusBusy atomic.Bool
	statusNext time.Time
}

type stateRow struct {
	status    string
	retries   int
	downCount int
	at        time.Time
	latency   *int
	message   string
	cert      *probe.Cert
	response  []byte
	shot      []byte
	push      *time.Time
	changed   bool
}

// Per-type limits on checks running at once.
var kindLimits = map[string]int{"real-browser": 2, probe.TypeBrowserJourney: 2, probe.TypeJourney: 32, "gamedig": 8, "ping": 64,
	"postgres": 32, "mysql": 32, "sqlserver": 32, "oracledb": 32, "mongodb": 32, "redis": 32}

const perHost = 4

func newScheduler(m *Module) *scheduler {
	s := &scheduler{m: m, mons: map[string]*live{}, wake: make(chan struct{}, 1), ready: make(chan struct{}),
		kinds: map[string]chan struct{}{}, hosts: map[string]int{}, states: map[string]stateRow{}, stats: map[statKey]*statDelta{}}
	for k, n := range kindLimits {
		s.kinds[k] = make(chan struct{}, n)
	}
	s.sem = make(chan struct{}, 256)
	return s
}

func (s *scheduler) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// run holds the scheduler lock and schedules checks until ctx ends.
func (s *scheduler) run(ctx context.Context) {
	for ctx.Err() == nil {
		// The lock lives on a connection of its own, outside the pool the
		// checks and their results use.
		conn, err := platform.LockConn(ctx, s.m.DB, ":wmi.uptime.scheduler", false)
		if err != nil || conn == nil {
			sleep(ctx, 15*time.Second)
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			// Lose the lock, lose the scheduler: another Core may take over.
			t := time.NewTicker(30 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-lctx.Done():
					return
				case <-t.C:
					if _, err := conn.Exec(lctx, `SELECT 1`); err != nil && lctx.Err() == nil {
						slog.ErrorContext(lctx, "Uptime: scheduler lock connection lost", "error", err)
						cancel()
						return
					}
				}
			}
		}()
		if err := s.loop(lctx); err != nil && lctx.Err() == nil {
			slog.ErrorContext(lctx, "Uptime: scheduler failed", "error", err)
		}
		cancel()
		s.inflight.Wait()
		s.flush(context.Background())
		// Closing the connection releases the lock, once the watcher above
		// has stopped using it.
		<-watched
		_ = conn.Close(context.Background())
		s.running.Store(false)
		if ctx.Err() == nil {
			sleep(ctx, 5*time.Second)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (s *scheduler) loop(ctx context.Context) error {
	if err := s.loadAll(ctx); err != nil {
		return err
	}
	if n, err := s.concurrency(ctx); err == nil {
		s.sem = make(chan struct{}, n)
	}
	s.running.Store(true)
	flush := time.NewTicker(time.Second)
	defer flush.Stop()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		s.dispatchDue(ctx)
		s.mu.Lock()
		wait := time.Minute
		if len(s.heap) > 0 {
			wait = max(time.Until(s.heap[0].next), 10*time.Millisecond)
		}
		s.mu.Unlock()
		timer.Reset(min(wait, time.Second))
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-timer.C:
		case <-flush.C:
			s.flush(ctx)
			s.refreshSettings(ctx)
			s.housekeeping(ctx)
			s.deadman(ctx)
			s.domains(ctx)
			s.statusDomains(ctx)
			s.m.vantageTick(ctx)
		}
	}
}

func (s *scheduler) concurrency(ctx context.Context) (int, error) {
	var n int
	err := s.m.DB.QueryRow(ctx, `SELECT concurrency FROM uptime_settings WHERE id=1`).Scan(&n)
	return max(min(n, 4096), 8), err
}

// loadAll reads every monitor and its state.
func (s *scheduler) loadAll(ctx context.Context) error {
	rows, err := s.m.DB.Query(ctx, `SELECT id::text FROM uptime_monitors`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.mons, s.heap = map[string]*live{}, nil
	s.mu.Unlock()
	now := s.m.now()
	for _, id := range ids {
		l, err := s.read(ctx, id)
		if err != nil {
			slog.ErrorContext(ctx, "Uptime: monitor not loaded", "monitor_id", id, "error", err)
			continue
		}
		// Spread first checks over the interval so a restart does not
		// fire every monitor at once.
		h := fnv.New32a()
		h.Write([]byte(id))
		l.next = now.Add(time.Duration(h.Sum32()%uint32(max(l.interval/time.Second, 1))) * time.Second)
		if l.status >= 0 && !l.lastBeat.IsZero() && l.lastBeat.Add(l.interval).After(now) {
			l.next = l.lastBeat.Add(l.interval)
		}
		s.put(l)
	}
	s.signal()
	return nil
}

// read loads one monitor for checking: spec with secrets and proxy, and its
// stored state.
func (s *scheduler) read(ctx context.Context, id string) (*live, error) {
	var l live
	var spec []byte
	var sealed, status string
	var parent *string
	var proxyID *string
	var lastCheck, lastPush *time.Time
	err := s.m.DB.QueryRow(ctx, `SELECT m.name,m.type,m.parent_id::text,m.spec,m.secrets,m.interval_s,m.retry_interval_s,m.max_retries,m.resend_every,
 m.active,m.resource,m.proxy_id::text,COALESCE(s.status,'unknown'),COALESCE(s.retries,0),COALESCE(s.down_count,0),s.last_check,COALESCE(s.last_push,m.created_at),
 m.cert_expiry,m.domain_expiry,COALESCE(s.cert_notified,0)
 FROM uptime_monitors m LEFT JOIN uptime_state s ON s.monitor_id=m.id WHERE m.id::text=$1`, id).
		Scan(&l.name, &l.typ, &parent, &spec, &sealed, &l.interval, &l.retry, &l.maxRetries, &l.resendEvery, &l.active, &l.resource, &proxyID,
			&status, &l.retries, &l.downCount, &lastCheck, &lastPush, &l.certExpiry, &l.domainExpiry, &l.certNotified)
	if err != nil {
		return nil, err
	}
	l.id = id
	l.interval *= time.Second
	l.retry *= time.Second
	if parent != nil {
		l.parent = *parent
	}
	full := map[string]any{}
	if err := json.Unmarshal(spec, &full); err != nil {
		return nil, err
	}
	secrets, err := s.m.openSecrets(sealed)
	if err != nil {
		return nil, err
	}
	mergeSecrets(full, secrets)
	if p, ok := s.m.proxyOf(ctx, proxyID); ok {
		full["proxy"] = p
	}
	full["type"] = l.typ
	b, _ := json.Marshal(full)
	if err := json.Unmarshal(b, &l.spec); err != nil {
		return nil, err
	}
	l.saveResponse = l.spec.SaveResponse || l.spec.SaveErrorResponse
	l.status = statusNumber(status)
	if lastCheck != nil {
		l.lastBeat = *lastCheck
	}
	if lastPush != nil {
		l.lastPush = *lastPush
	}
	return &l, nil
}

func statusNumber(s string) int {
	switch s {
	case "up":
		return Up
	case "down":
		return Down
	case "pending":
		return Pending
	case "maintenance":
		return Maintenance
	}
	return -1
}

// put adds or replaces a monitor, scheduling it when it runs on a timer.
func (s *scheduler) put(l *live) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.mons[l.id]; old != nil {
		if old.index >= 0 && old.index < len(s.heap) && s.heap[old.index] == old {
			heap.Remove(&s.heap, old.index)
		}
		l.running = old.running
	}
	l.index = -1
	s.mons[l.id] = l
	if l.active && l.typ != TypeManual {
		heap.Push(&s.heap, l)
	}
}

// reload re-reads a monitor after it changed and checks it soon.
func (s *scheduler) reload(id string) {
	if !s.running.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	l, err := s.read(ctx, id)
	if err != nil {
		s.forget(id)
		return
	}
	l.next = s.m.now().Add(2 * time.Second)
	s.put(l)
	s.signal()
	s.m.vantageChanged()
}

func (s *scheduler) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.mons[id]; old != nil {
		if old.index >= 0 && old.index < len(s.heap) && s.heap[old.index] == old {
			heap.Remove(&s.heap, old.index)
		}
		delete(s.mons, id)
	}
	s.m.vantageChanged()
}

// checkNow moves a monitor's next check to now.
func (s *scheduler) checkNow(id string) {
	s.mu.Lock()
	l := s.mons[id]
	if l != nil && l.index >= 0 {
		l.next = s.m.now()
		heap.Fix(&s.heap, l.index)
	}
	s.mu.Unlock()
	if l == nil && !s.running.Load() {
		// No scheduler here (tests, or another Core holds it): check
		// directly.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_ = s.runOne(ctx, id)
		}()
		return
	}
	s.signal()
}

// dispatchDue starts every check whose time has come.
func (s *scheduler) dispatchDue(ctx context.Context) {
	now := s.m.now()
	for {
		s.mu.Lock()
		if len(s.heap) == 0 || s.heap[0].next.After(now) {
			s.mu.Unlock()
			return
		}
		l := s.heap[0]
		interval := l.interval
		if l.status == Pending && l.retry > 0 {
			interval = l.retry
		}
		if l.running {
			// The previous check is still going: skip this turn.
			s.overran.Add(1)
			l.next = now.Add(interval)
			heap.Fix(&s.heap, 0)
			s.mu.Unlock()
			continue
		}
		host := targetHost(&l.spec)
		kind := s.kinds[l.typ]
		if host != "" && s.hosts[host] >= perHost {
			l.next = now.Add(time.Second)
			heap.Fix(&s.heap, 0)
			s.mu.Unlock()
			continue
		}
		select {
		case s.sem <- struct{}{}:
		default:
			// Every worker is busy; try again shortly.
			l.next = now.Add(500 * time.Millisecond)
			heap.Fix(&s.heap, 0)
			s.mu.Unlock()
			return
		}
		if kind != nil {
			select {
			case kind <- struct{}{}:
			default:
				<-s.sem
				l.next = now.Add(time.Second)
				heap.Fix(&s.heap, 0)
				s.mu.Unlock()
				continue
			}
		}
		l.running = true
		l.next = now.Add(interval)
		heap.Fix(&s.heap, 0)
		if host != "" {
			s.hosts[host]++
		}
		id := l.id
		s.mu.Unlock()
		s.inflight.Add(1)
		go func() {
			defer s.inflight.Done()
			defer func() {
				<-s.sem
				if kind != nil {
					<-kind
				}
				s.mu.Lock()
				if host != "" {
					if s.hosts[host]--; s.hosts[host] <= 0 {
						delete(s.hosts, host)
					}
				}
				if cur := s.mons[id]; cur != nil {
					cur.running = false
				}
				s.mu.Unlock()
			}()
			if err := s.runOne(ctx, id); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Uptime: check failed", "monitor_id", id, "error", err)
			}
		}()
	}
}

// targetHost is the host:port a check talks to, for per-target limits.
func targetHost(s *probe.Spec) string {
	if s.Journey != nil {
		if hosts := s.Journey.AllowedHosts(); len(hosts) > 0 {
			return hosts[0]
		}
		return ""
	}
	if s.URL != "" {
		if u, err := url.Parse(s.URL); err == nil {
			return strings.ToLower(u.Host)
		}
	}
	if s.Hostname != "" {
		return strings.ToLower(net.JoinHostPort(s.Hostname, fmt.Sprint(s.Port)))
	}
	return ""
}

// runOne checks a monitor once and records the result.
func (s *scheduler) runOne(ctx context.Context, id string) error {
	s.mu.Lock()
	l := s.mons[id]
	s.mu.Unlock()
	if l == nil {
		var err error
		if l, err = s.read(ctx, id); err != nil {
			return err
		}
		s.mu.Lock()
		if cur := s.mons[id]; cur != nil {
			l = cur
		} else {
			l.index = -1
			s.mons[id] = l
		}
		s.mu.Unlock()
	}
	s.checks.Add(1)
	now := s.m.now()
	if s.inMaintenance(ctx, id, now) {
		s.apply(ctx, id, Maintenance, nil, "Under maintenance", nil, "core")
		return nil
	}
	s.mu.Lock()
	spec, typ, name, resource, lastPush, interval := l.spec, l.typ, l.name, l.resource, l.lastPush, l.interval
	s.mu.Unlock()
	var r probe.Result
	switch typ {
	case TypeManual:
		return nil
	case TypePush:
		if !lastPush.IsZero() && now.Sub(lastPush) <= interval {
			return nil
		}
		r = probe.Result{Message: "No push received within " + words(interval)}
	case TypeGroup:
		r = s.group(id)
	case TypeStack, TypeServer, TypeKubernetes, TypeSwarm:
		if s.m.Resource == nil || resource == nil {
			r = probe.Result{Message: "This WeManageIt resource cannot be checked here"}
		} else {
			start := time.Now()
			cctx, cancel := context.WithTimeout(ctx, spec.Timeout())
			r = s.m.Resource(cctx, *resource)
			cancel()
			if r.Latency == 0 {
				r.Latency = time.Since(start)
			}
			if spec.UpsideDown {
				r.Up = !r.Up
			}
		}
	default:
		vp := s.m.planOf(id)
		if vp.where == WhereAgents {
			s.agentsOnly(ctx, id, l, vp)
			return nil
		}
		env := s.m.Env
		if typ == "docker" && resource != nil {
			// The engine is a socket-proxy host, read through the
			// allowlisted client, or a WeManageIt environment.
			if hostID := resource.DockerHostID; hostID != "" {
				env.Docker = func(ctx context.Context, name string) (probe.ContainerState, error) {
					return s.m.dockerHostContainer(ctx, hostID, name)
				}
			} else if s.m.Container != nil {
				envID := resource.EnvironmentID
				env.Docker = func(ctx context.Context, name string) (probe.ContainerState, error) {
					return s.m.Container(ctx, envID, name)
				}
			}
			if spec.Container == "" {
				spec.Container = resource.Name
			}
		}
		if err := s.m.fillJourney(ctx, &spec, journeyPlace{id: id, name: name}); err != nil {
			r = probe.Result{Message: sentence(err.Error())}
		} else {
			r = probe.Run(ctx, &spec, &env)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if r.Journey != nil {
			s.m.storeRun(ctx, id, "core", now, false, &r, spec.Journey.ScreenshotDays)
			// The run keeps the picture, for as long as the journey says.
			r.Screenshot = nil
		}
		// Agents verify Core's failures (consensus), and Core's own
		// failures do not count while its network is degraded.
		status, verified, unknown := s.judge(ctx, id, l, &r, vp)
		if unknown {
			s.setUnknown(id, r.Message+" (WeManageIt's network is degraded; no agent could check it)")
			return nil
		}
		latency := int(r.Latency / time.Millisecond)
		s.applyVerified(ctx, id, status, &latency, r, "core", verified)
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	status := Down
	if r.Up {
		status = Up
	}
	latency := int(r.Latency / time.Millisecond)
	s.applyResult(ctx, id, status, &latency, r, "core")
	return nil
}

// group derives a group's result from its children.
func (s *scheduler) group(id string) probe.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	down, pending, total := []string{}, []string{}, 0
	for _, c := range s.mons {
		if c.parent != id || !c.active {
			continue
		}
		total++
		switch c.status {
		case Down:
			down = append(down, c.name)
		case Pending:
			pending = append(pending, c.name)
		}
	}
	switch {
	case len(down) > 0:
		return probe.Result{Message: "Down: " + strings.Join(down, ", "), Latency: 0}
	case total == 0:
		return probe.Result{Up: true, Message: "No monitors in this group"}
	case len(pending) > 0:
		return probe.Result{Up: true, Message: "Pending: " + strings.Join(pending, ", ")}
	}
	return probe.Result{Up: true, Message: fmt.Sprintf("All %d monitors up", total)}
}

// record applies a result that did not come from a check: a push or a
// status set by hand.
func (s *scheduler) record(id string, status int, latency *int, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.mu.Lock()
	l := s.mons[id]
	s.mu.Unlock()
	if l == nil {
		var err error
		if l, err = s.read(ctx, id); err != nil {
			return
		}
		l.index = -1
		s.mu.Lock()
		if cur := s.mons[id]; cur != nil {
			l = cur
		} else {
			s.mons[id] = l
		}
		s.mu.Unlock()
	}
	if s.inMaintenance(ctx, id, s.m.now()) {
		status, message = Maintenance, "Under maintenance"
	}
	if status == Maintenance {
		s.apply(ctx, id, Maintenance, latency, message, nil, "core")
		return
	}
	s.applyResult(ctx, id, status, latency, probe.Result{Up: status == Up, Message: message}, "core")
}

// applyResult runs Uptime Kuma's retry rules on a check result.
func (s *scheduler) applyResult(ctx context.Context, id string, status int, latency *int, r probe.Result, vantage string) {
	s.applyVerified(ctx, id, status, latency, r, vantage, nil)
}

// applyVerified is applyResult for a result decided by vantage points.
func (s *scheduler) applyVerified(ctx context.Context, id string, status int, latency *int, r probe.Result, vantage string, verified *Verified) {
	s.mu.Lock()
	l := s.mons[id]
	if l == nil {
		s.mu.Unlock()
		return
	}
	if status == Down {
		if l.maxRetries > 0 && l.retries < l.maxRetries && !r.NoRetry {
			l.retries++
			status = Pending
		} else {
			l.retries++
		}
	} else {
		l.retries = 0
	}
	s.mu.Unlock()
	s.applyFull(ctx, id, status, latency, r.Message, &r, vantage, verified)
}

// important is Uptime Kuma's rule for beats that change state.
func important(prev, next int) bool {
	switch {
	case prev < 0:
		return true
	case prev == next:
		return false
	case prev == Maintenance || next == Maintenance:
		return true
	case prev == Up && next == Down, prev == Pending && next == Down, prev == Down && next == Up:
		return true
	}
	return false
}

// apply records a beat and moves the monitor to status.
func (s *scheduler) apply(ctx context.Context, id string, status int, latency *int, message string, r *probe.Result, vantage string) {
	s.applyFull(ctx, id, status, latency, message, r, vantage, nil)
}

// applyFull is apply with the vantage points' agreement.
func (s *scheduler) applyFull(ctx context.Context, id string, status int, latency *int, message string, r *probe.Result, vantage string, verified *Verified) {
	now := s.m.now()
	s.mu.Lock()
	l := s.mons[id]
	if l == nil {
		s.mu.Unlock()
		return
	}
	prev := l.status
	imp := important(prev, status)
	resend := false
	if status == Down && !imp {
		l.downCount++
		if l.resendEvery > 0 && l.downCount >= l.resendEvery {
			resend, l.downCount = true, 0
		}
	} else if imp {
		l.downCount = 0
	}
	if status == Up || status == Maintenance {
		l.downCount = 0
	}
	l.status = status
	l.lastBeat = now
	row := stateRow{status: StatusWord(status), retries: l.retries, downCount: l.downCount, at: now, latency: latency, message: truncate(message, 2000), changed: imp}
	if r != nil {
		row.cert = r.Cert
		if l.saveResponse && ((status == Up && l.spec.SaveResponse) || (status != Up && l.spec.SaveErrorResponse)) && len(r.Response) > 0 {
			row.response = r.Response
		}
		row.shot = r.Screenshot
	}
	if l.typ == TypePush && vantage == "push" {
		p := now
		row.push = &p
	}
	name, typ, parent := l.name, l.typ, l.parent
	s.mu.Unlock()

	beat := beatRow{monitor: id, at: now, status: status, latency: latency, message: row.message, vantage: vantage, important: imp}
	if verified != nil {
		beat.verified, _ = json.Marshal(verified)
	}
	if vantage == "push" {
		beat.vantage = "core"
	}
	s.addStats(beat)
	if imp {
		if err := s.writeNow(ctx, beat, row); err != nil {
			slog.ErrorContext(ctx, "Uptime: recording a check result failed", "monitor_id", id, "error", err)
		}
	} else {
		s.batchMu.Lock()
		s.beats = append(s.beats, beat)
		if prevRow, ok := s.states[id]; ok && prevRow.push != nil && row.push == nil {
			row.push = prevRow.push
		}
		s.states[id] = row
		s.batchMu.Unlock()
	}
	if imp || resend {
		var cert *probe.Cert
		if r != nil {
			cert = r.Cert
		}
		c := Change{MonitorID: id, Name: name, Type: typ, From: prev, To: status, Message: row.message, Latency: latency, At: now, Resend: resend, Cert: cert}
		s.m.notify(ctx, c)
		if s.m.OnChange != nil {
			s.m.OnChange(ctx, c)
		}
	}
	if r != nil && r.Cert != nil && status != Maintenance {
		s.checkCert(ctx, id, r.Cert)
	}
	// A child's change may change its group.
	if imp && parent != "" {
		s.checkNow(parent)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

func (s *scheduler) sealResponse(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return s.m.Vault.Seal(string(b))
}

// writeNow stores an important beat and the state together.
func (s *scheduler) writeNow(ctx context.Context, b beatRow, row stateRow) error {
	tx, err := s.m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO uptime_beats(monitor_id,at,status,latency_ms,message,vantage,important,verified) VALUES($1,$2,$3,$4,$5,$6,true,$7)`,
		b.monitor, b.at, b.status, b.latency, b.message, b.vantage, nullBytes(b.verified)); err != nil {
		return err
	}
	if err := writeState(ctx, tx, b.monitor, row, s.sealResponse(row.response), true); err != nil {
		return err
	}
	s.batchMu.Lock()
	delete(s.states, b.monitor)
	s.batchMu.Unlock()
	return tx.Commit(ctx)
}

func writeState(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, id string, row stateRow, response string, changed bool) error {
	var cert any
	if row.cert != nil {
		b, _ := json.Marshal(row.cert)
		cert = b
	}
	_, err := q.Exec(ctx, `INSERT INTO uptime_state(monitor_id,status,retries,down_count,last_check,last_change,latency_ms,message,cert,response,screenshot,last_push)
 VALUES($1,$2,$3,$4,$5,CASE WHEN $6 THEN $5::timestamptz END,$7,$8,$9,$10,$11,$12)
 ON CONFLICT(monitor_id) DO UPDATE SET status=EXCLUDED.status,retries=EXCLUDED.retries,down_count=EXCLUDED.down_count,last_check=EXCLUDED.last_check,
 last_change=CASE WHEN $6 THEN EXCLUDED.last_check ELSE uptime_state.last_change END,latency_ms=EXCLUDED.latency_ms,message=EXCLUDED.message,
 cert=COALESCE(EXCLUDED.cert,uptime_state.cert),response=CASE WHEN EXCLUDED.response<>'' THEN EXCLUDED.response ELSE uptime_state.response END,
 screenshot=COALESCE(EXCLUDED.screenshot,uptime_state.screenshot),last_push=COALESCE(EXCLUDED.last_push,uptime_state.last_push)`,
		id, row.status, row.retries, row.downCount, row.at, changed, row.latency, row.message, cert, response, nullBytes(row.shot), row.push)
	return err
}

func nullBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// flush writes batched beats, states and statistics.
func (s *scheduler) flush(ctx context.Context) {
	s.batchMu.Lock()
	beats, states, stats := s.beats, s.states, s.stats
	s.beats, s.states, s.stats = nil, map[string]stateRow{}, map[statKey]*statDelta{}
	s.batchMu.Unlock()
	if len(beats) == 0 && len(states) == 0 && len(stats) == 0 {
		return
	}
	err := s.write(ctx, beats, states, stats)
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: writing beats failed", "count", len(beats), "error", err)
		// Keep them for the next flush, bounded.
		s.batchMu.Lock()
		if len(s.beats)+len(beats) < 200000 {
			s.beats = append(beats, s.beats...)
			for k, v := range states {
				if _, newer := s.states[k]; !newer {
					s.states[k] = v
				}
			}
			for k, v := range stats {
				mergeStat(s.stats, k, v)
			}
		}
		s.batchMu.Unlock()
	}
}

func (s *scheduler) write(ctx context.Context, beats []beatRow, states map[string]stateRow, stats map[statKey]*statDelta) error {
	tx, err := s.m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if len(beats) > 0 {
		rows := make([][]any, 0, len(beats))
		for _, b := range beats {
			rows = append(rows, []any{b.monitor, b.at, int16(b.status), b.latency, b.message, b.vantage, b.important, nullBytes(b.verified)})
		}
		// Beats of monitors deleted meanwhile would break the copy: keep
		// only those that still exist.
		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE IF NOT EXISTS uptime_beats_in2(monitor_id uuid,at timestamptz,status smallint,latency_ms integer,message text,vantage text,important boolean,verified jsonb) ON COMMIT DELETE ROWS`); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"uptime_beats_in2"}, []string{"monitor_id", "at", "status", "latency_ms", "message", "vantage", "important", "verified"}, pgx.CopyFromRows(rows)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO uptime_beats(monitor_id,at,status,latency_ms,message,vantage,important,verified)
 SELECT b.monitor_id,b.at,b.status,b.latency_ms,b.message,b.vantage,b.important,b.verified FROM uptime_beats_in2 b JOIN uptime_monitors m ON m.id=b.monitor_id`); err != nil {
			return err
		}
	}
	for id, row := range states {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_monitors WHERE id::text=$1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		if err := writeState(ctx, tx, id, row, s.sealResponse(row.response), false); err != nil {
			return err
		}
	}
	for k, d := range stats {
		_, err := tx.Exec(ctx, `INSERT INTO uptime_stats(monitor_id,period,bucket,up,down,maintenance,latency_sum,latency_n,latency_min,latency_max)
 SELECT $1::uuid,$2,$3,$4,$5,$6,$7,$8,NULLIF($9::integer,-1),NULLIF($10::integer,-1) WHERE EXISTS(SELECT 1 FROM uptime_monitors WHERE id=$1::uuid)
 ON CONFLICT(monitor_id,period,bucket) DO UPDATE SET up=uptime_stats.up+EXCLUDED.up,down=uptime_stats.down+EXCLUDED.down,
 maintenance=uptime_stats.maintenance+EXCLUDED.maintenance,latency_sum=uptime_stats.latency_sum+EXCLUDED.latency_sum,
 latency_n=uptime_stats.latency_n+EXCLUDED.latency_n,latency_min=LEAST(uptime_stats.latency_min,EXCLUDED.latency_min),
 latency_max=GREATEST(uptime_stats.latency_max,EXCLUDED.latency_max)`,
			k.monitor, string(k.period), k.bucket, d.up, d.down, d.maintenance, d.latencySum, d.latencyN, d.latencyMin, d.latencyMax)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// addStats adds a beat to the minute, hour and day statistics. Pending
// counts as up (the service answered, or retries are not exhausted), as in
// Uptime Kuma.
func (s *scheduler) addStats(b beatRow) {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	for k, d := range beatStats(b) {
		mergeStat(s.stats, k, d)
	}
}

// beatStats is a beat's share of the minute, hour and day statistics.
func beatStats(b beatRow) map[statKey]*statDelta {
	d := statDelta{latencyMin: -1, latencyMax: -1}
	switch b.status {
	case Up, Pending:
		d.up = 1
	case Down:
		d.down = 1
	case Maintenance:
		d.maintenance = 1
	}
	if b.latency != nil && b.status != Maintenance {
		d.latencySum, d.latencyN, d.latencyMin, d.latencyMax = int64(*b.latency), 1, *b.latency, *b.latency
	}
	t := b.at.UTC()
	out := map[statKey]*statDelta{}
	for _, k := range []statKey{{b.monitor, 'm', t.Truncate(time.Minute)}, {b.monitor, 'h', t.Truncate(time.Hour)}, {b.monitor, 'd', time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)}} {
		c := d
		out[k] = &c
	}
	return out
}

func mergeStat(stats map[statKey]*statDelta, k statKey, d *statDelta) {
	cur := stats[k]
	if cur == nil {
		stats[k] = d
		return
	}
	cur.up += d.up
	cur.down += d.down
	cur.maintenance += d.maintenance
	cur.latencySum += d.latencySum
	cur.latencyN += d.latencyN
	if d.latencyMin >= 0 && (cur.latencyMin < 0 || d.latencyMin < cur.latencyMin) {
		cur.latencyMin = d.latencyMin
	}
	if d.latencyMax > cur.latencyMax {
		cur.latencyMax = d.latencyMax
	}
}

// housekeeping prunes old data hourly.
func (s *scheduler) housekeeping(ctx context.Context) {
	now := s.m.now()
	if now.Sub(s.lastPrune) < time.Hour {
		return
	}
	s.lastPrune = now
	if err := s.m.prune(ctx, now); err != nil && !errors.Is(err, context.Canceled) {
		slog.ErrorContext(ctx, "Uptime: pruning failed", "error", err)
	}
}

// refreshSettings reloads the settings checks depend on, every minute.
func (s *scheduler) refreshSettings(ctx context.Context) {
	now := s.m.now()
	s.mu.Lock()
	due := now.Sub(s.settingsAt) >= time.Minute || s.settingsAt.After(now)
	s.mu.Unlock()
	if !due {
		return
	}
	st, err := s.m.loadSettings(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.certDays, s.settingsAt = st.CertDays, now
	s.mu.Unlock()
}

func heapFix(s *scheduler, l *live) {
	if l.index >= 0 && l.index < len(s.heap) && s.heap[l.index] == l {
		heap.Fix(&s.heap, l.index)
	}
}

// words writes a duration as people say it: 90 seconds, 5 minutes, 24 hours.
func words(d time.Duration) string {
	n, unit := int(d/time.Second), "second"
	switch {
	case d%(24*time.Hour) == 0 && d >= 48*time.Hour:
		n, unit = int(d/(24*time.Hour)), "day"
	case d%time.Hour == 0:
		n, unit = int(d/time.Hour), "hour"
	case d%time.Minute == 0:
		n, unit = int(d/time.Minute), "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}
