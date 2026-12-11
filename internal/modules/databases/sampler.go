package databases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/guard"
)

const (
	// Viewers choose 1 to 5 seconds; 5 is the default.
	minLive, maxLive, defaultLive = 1, 5, 5
	// fastGrace keeps sampling fast for a while after the last viewer
	// leaves, so coming back is instant; then the sampler slows to the
	// background interval or stops.
	fastGrace = 3 * time.Minute
	// historySize is how many recent samples a new viewer gets at once.
	historySize = 60
	// streamLifetime ends a live stream; the browser reconnects.
	streamLifetime = 30 * time.Minute
	keepalive      = 15 * time.Second
	// persistEvery is how often a sampler records its state in the
	// database when nothing changed.
	persistEvery = time.Minute
	// persistTimeout limits that write; it runs before the next reading.
	persistTimeout = 3 * time.Second
)

// ErrBusy is returned when too many instances are sampled fast at once.
var ErrBusy = errors.New("Too many databases are being watched live on this Core; try again shortly")

// hub keeps one sampler per instance on this Core.
type hub struct {
	m        *Module
	mu       sync.Mutex
	samplers map[string]*sampler
	now      func() time.Time
	opener   func(ctx context.Context, id string) (reader, target, error)
}

// target is what a sampler needs to know of its instance besides the
// reader: its engine and, for traffic, its server and container.
type target struct {
	engine, environmentID, container, name string
}

func newHub(m *Module) *hub {
	return &hub{m: m, samplers: map[string]*sampler{}, now: time.Now}
}

// openReader connects to an instance; opener replaces it in tests.
func (h *hub) openReader(ctx context.Context, id string) (reader, target, error) {
	if h.opener != nil {
		return h.opener(ctx, id)
	}
	i, err := h.m.instance(ctx, id)
	if err != nil {
		return nil, target{}, errors.New("This database was removed")
	}
	r, err := h.m.open(ctx, i)
	return r, target{engine: i.Engine, environmentID: i.EnvironmentID, container: i.Container, name: i.Name}, err
}

// watcher is one viewer of an instance.
type watcher struct {
	interval time.Duration
	ch       chan Sample
}

// sampler reads one instance, for every viewer at once.
type sampler struct {
	h  *hub
	id string

	mu         sync.Mutex
	watchers   map[*watcher]struct{}
	lastLeft   time.Time
	lastFast   time.Duration
	background time.Duration // 0 when this Core does not sample it in the background
	history    []Sample
	prev       *Sample // the last successful reading, with its counters
	wake       chan struct{}
	reload     bool
	// hurry is set when a viewer joins without a recent sample with live
	// detail: the next reading starts at once instead of at the next tick.
	hurry bool
	// restart is set when the instance's address or login changed: the
	// reading in flight, against the old one, is dropped.
	restart bool
	running bool

	// tgt is the instance being read; traffic is its latest container
	// traffic, read at most every trafficEvery.
	tgt       target
	traffic   *Traffic
	trafficAt time.Time

	// recorded is when a sample last went to history and the alert rules.
	recorded time.Time
	// recording is set while a recorded sample is being written.
	recording bool

	persisted     time.Time
	persistedErr  string
	persistedVer  string
	persistedRole string
}

func (s *sampler) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// get returns the instance's sampler, making it (and starting its loop)
// when there is none. setup runs on the sampler, under its lock, before
// the loop can look at it: a loop started for a viewer or a background
// interval that is not there yet would find no work and retire at once,
// leaving the viewer with a sampler that never reads.
func (h *hub) get(id string, setup func(s *sampler)) *sampler {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.samplers[id]
	if !ok {
		s = &sampler{h: h, id: id, watchers: map[*watcher]struct{}{}, wake: make(chan struct{}, 1)}
		h.samplers[id] = s
	}
	if setup != nil {
		s.mu.Lock()
		setup(s)
		s.mu.Unlock()
	}
	if !s.running {
		s.running = true
		go s.run()
	}
	return s
}

// fastCount counts samplers with viewers.
func (h *hub) fastCount() int {
	h.mu.Lock()
	list := make([]*sampler, 0, len(h.samplers))
	for _, s := range h.samplers {
		list = append(list, s)
	}
	h.mu.Unlock()
	n := 0
	for _, s := range list {
		s.mu.Lock()
		if len(s.watchers) > 0 {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

// watch adds a viewer at interval; it gets the recent samples at once.
func (h *hub) watch(id string, interval time.Duration) (*watcher, []Sample, func(), error) {
	h.mu.Lock()
	existing := h.samplers[id]
	h.mu.Unlock()
	watched := false
	if existing != nil {
		existing.mu.Lock()
		watched = len(existing.watchers) > 0
		existing.mu.Unlock()
	}
	if !watched && h.m.MaxFast > 0 && h.fastCount() >= h.m.MaxFast {
		return nil, nil, nil, ErrBusy
	}
	w := &watcher{interval: interval, ch: make(chan Sample, 4)}
	var history []Sample
	s := h.get(id, func(s *sampler) {
		s.watchers[w] = struct{}{}
		history = append([]Sample(nil), s.history...)
		// A viewer without a recent sample with live detail is read for at
		// once: waiting for the next tick of a slower schedule (the
		// background interval, or one kept after the last viewer left)
		// would leave it without sessions for up to that interval.
		if n := len(history); n == 0 || !history[n-1].hasDetail() || h.now().Sub(history[n-1].At) >= interval {
			s.hurry = true
		}
	})
	s.poke()
	stop := func() {
		s.mu.Lock()
		delete(s.watchers, w)
		if len(s.watchers) == 0 {
			s.lastLeft = h.now()
		}
		s.mu.Unlock()
		s.poke()
	}
	return w, history, stop, nil
}

// changed drops the readers of an instance (all when id is empty), so the
// next reading uses its new address, login or settings. A changed
// instance also starts a new history: earlier samples, and rates, were of
// its old address or login.
func (h *hub) changed(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sid, s := range h.samplers {
		if id == "" || sid == id {
			s.mu.Lock()
			s.reload = true
			if id != "" {
				s.restart, s.history, s.prev = true, nil, nil
			}
			s.mu.Unlock()
			s.poke()
		}
	}
}

// setBackground sets the background interval of the instances this Core
// samples in the background; the others lose theirs.
func (h *hub) setBackground(intervals map[string]time.Duration) {
	for id, iv := range intervals {
		changed := false
		s := h.get(id, func(s *sampler) {
			changed = s.background != iv
			s.background = iv
		})
		if changed {
			s.poke()
		}
	}
	h.mu.Lock()
	var rest []*sampler
	for id, s := range h.samplers {
		if _, ok := intervals[id]; !ok {
			rest = append(rest, s)
		}
	}
	h.mu.Unlock()
	for _, s := range rest {
		s.mu.Lock()
		s.background = 0
		s.mu.Unlock()
		s.poke()
	}
}

// interval is how often to sample now, and whether to sample at all:
// the shortest viewer's choice, the last of those for fastGrace after the
// last viewer left, else the background interval.
func (s *sampler) interval(now time.Time) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.watchers) > 0 {
		iv := time.Duration(0)
		for w := range s.watchers {
			if iv == 0 || w.interval < iv {
				iv = w.interval
			}
		}
		s.lastFast = iv
		return iv, true
	}
	if s.lastFast > 0 && now.Sub(s.lastLeft) < fastGrace {
		if s.background > 0 && s.background < s.lastFast {
			return s.background, true
		}
		return s.lastFast, true
	}
	if s.background > 0 {
		return s.background, true
	}
	return 0, false
}

// retire removes an idle sampler; it reports false when it gained work
// meanwhile.
func (s *sampler) retire() bool {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	if _, ok := s.interval(s.h.now()); ok {
		return false
	}
	s.running = false
	delete(s.h.samplers, s.id)
	return true
}

// run samples until nobody needs it. Readings never queue: when one runs
// longer than the interval, the samples it overlapped are skipped and
// counted.
func (s *sampler) run() {
	var r reader
	defer func() {
		if r != nil {
			r.close()
		}
	}()
	next := time.Time{}
	for {
		now := s.h.now()
		iv, ok := s.interval(now)
		if !ok {
			if s.retire() {
				return
			}
			continue
		}
		if next.IsZero() || next.Sub(now) > iv {
			next = now
		}
		if wait := next.Sub(now); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-s.wake:
				t.Stop()
				// A changed address, login or setting is read at once,
				// not at the next tick of the old schedule.
				s.mu.Lock()
				if s.reload || s.hurry {
					next = time.Time{}
				}
				s.mu.Unlock()
				continue
			}
		}
		s.mu.Lock()
		if s.reload && r != nil {
			r.close()
			r = nil
		}
		s.reload, s.restart, s.hurry = false, false, false
		s.mu.Unlock()
		start := s.h.now()
		var sample Sample
		r, sample = s.take(r, iv, s.watched())
		skipped := 0
		next = start.Add(iv)
		for end := s.h.now(); !next.After(end); next = next.Add(iv) {
			skipped++
		}
		sample.Skipped = skipped
		s.publish(sample)
		s.record(sample)
	}
}

// take reads once, opening the reader when needed.
func (s *sampler) take(r reader, iv time.Duration, detail bool) (reader, Sample) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	start := s.h.now()
	out := Sample{At: start, Interval: int(iv / time.Second)}
	fail := func(err error) (reader, Sample) {
		out.Error = scrub(err)
		out.DurationMs = s.h.now().Sub(start).Milliseconds()
		return r, out
	}
	var err error
	if r == nil {
		var tgt target
		if r, tgt, err = s.h.openReader(ctx, s.id); err != nil {
			r = nil
			out.Engine = tgt.engine
			return fail(err)
		}
		s.mu.Lock()
		if s.tgt != tgt {
			s.traffic, s.trafficAt = nil, time.Time{}
		}
		s.tgt = tgt
		s.mu.Unlock()
		out.Engine = tgt.engine
	}
	got, err := r.read(ctx, readOptions{Detail: detail, Thresholds: s.h.m.thresholds()})
	if err != nil {
		// A connection in an unknown state is dropped; the next reading
		// connects again.
		r.close()
		r = nil
		if got != nil {
			out.Missing = got.Missing
		}
		return fail(err)
	}
	got.At, got.OK, got.Interval = start, true, out.Interval
	got.DurationMs = s.h.now().Sub(start).Milliseconds()
	s.mu.Lock()
	prev := s.prev
	s.mu.Unlock()
	got.Rates = rates(prev, got)
	if got.Engine == "postgres" {
		pgDerived(got)
		got.Traffic = s.trafficNow(ctx, start)
	} else {
		valkeyDerived(got)
	}
	return r, *got
}

// watched reports whether someone watches now: only then does a reading
// include the live detail (sessions, statements).
func (s *sampler) watched() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.watchers) > 0
}

// trafficEvery spaces out traffic readings: agents send container metrics
// every 15 seconds by default.
const trafficEvery = 15 * time.Second

// trafficNow is the instance's container traffic, read again when the
// last reading is older than trafficEvery.
func (s *sampler) trafficNow(ctx context.Context, now time.Time) *Traffic {
	s.mu.Lock()
	tgt, last, at := s.tgt, s.traffic, s.trafficAt
	s.mu.Unlock()
	if last != nil && now.Sub(at) < trafficEvery {
		return last
	}
	t := &Traffic{Container: tgt.container}
	switch {
	case tgt.container == "" || tgt.environmentID == "":
		t.Problem = "Not available: this database is not a container WeManageIt can see."
	case s.h.m.Traffic == nil:
		t.Problem = "Not available: container metrics are not collected in this edition."
	default:
		in, out, ok, err := s.h.m.Traffic(ctx, tgt.environmentID, tgt.container)
		switch {
		case err != nil:
			t.Problem = "Not available: container metrics could not be read."
		case !ok:
			t.Problem = "Not available yet: no container metrics from this server. Turn on metrics for its agent in Observe."
		default:
			t.InBytesPerSecond, t.OutBytesPerSecond, t.At = &in, &out, &now
		}
	}
	s.mu.Lock()
	s.traffic, s.trafficAt = t, now
	s.mu.Unlock()
	return t
}

var userinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*)://[^/@\s]+@`)

// scrub keeps passwords and addresses with credentials out of errors.
func scrub(err error) string {
	if err == nil {
		return ""
	}
	msg := userinfo.ReplaceAllString(guard.Scrub(err.Error()), "$1://***@")
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// publish records a sample and hands it to every viewer; a viewer that
// is behind misses it (the next one is newer).
func (s *sampler) publish(sample Sample) {
	// Lists are filled before the sample is shared, so viewers only read.
	fillLists(&sample)
	s.mu.Lock()
	if s.restart {
		s.mu.Unlock()
		return
	}
	if sample.OK {
		c := sample
		s.prev = &c
	}
	// Only the newest sample keeps its live detail: a viewer who joins
	// gets the recent numbers and the current sessions, not old ones.
	if n := len(s.history); n > 0 {
		s.history[n-1] = s.history[n-1].summary()
	}
	s.history = append(s.history, sample)
	if len(s.history) > historySize {
		s.history = s.history[len(s.history)-historySize:]
	}
	watchers := make([]*watcher, 0, len(s.watchers))
	for w := range s.watchers {
		watchers = append(watchers, w)
	}
	persist := sample.Error != s.persistedErr || (sample.OK && (sample.Version != s.persistedVer || sample.Role != s.persistedRole)) ||
		sample.At.Sub(s.persisted) >= persistEvery
	if persist {
		s.persisted, s.persistedErr = sample.At, sample.Error
		if sample.OK {
			s.persistedVer, s.persistedRole = sample.Version, sample.Role
		}
	}
	s.mu.Unlock()
	for _, w := range watchers {
		select {
		case w.ch <- sample:
		default:
		}
	}
	if persist && s.h.m.DB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
		defer cancel()
		if sample.OK {
			_, _ = s.h.m.DB.Exec(ctx, `UPDATE database_instances SET last_sample_at=$2,last_error='',version=$3,role=$4 WHERE id::text=$1`, s.id, sample.At, sample.Version, sample.Role)
		} else {
			_, _ = s.h.m.DB.Exec(ctx, `UPDATE database_instances SET last_error=$2 WHERE id::text=$1`, s.id, sample.Error)
		}
	}
}

// latest is the newest sample, if any.
func (s *sampler) latest() (Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.history) == 0 {
		return Sample{}, false
	}
	return s.history[len(s.history)-1], true
}

// SampleView is an instance's newest sample.
type SampleView struct {
	Sample *Sample `json:"sample"`
	// Stale says the sample is older than three intervals, or failed.
	Stale bool `json:"stale"`
}

// sample answers with the newest sample, taking one now (shared with
// everyone else) when there is none in the last interval.
func (m *Module) sample(w http.ResponseWriter, r *http.Request) {
	i, ok := m.readable(w, r)
	if !ok {
		return
	}
	wt, history, stop, err := m.hub.watch(i.ID, defaultLive*time.Second)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer stop()
	raw, err := m.viewing(r, i)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var got *Sample
	if n := len(history); n > 0 && time.Since(history[n-1].At) < defaultLive*time.Second && history[n-1].hasDetail() {
		got = &history[n-1]
	} else {
		// A background reading already running when this viewer joined
		// has no live detail: wait for the next one, which has (it starts
		// at once, see watch). The deadline allows that reading, its
		// record write and the next reading to run their course.
		deadline := time.After(2*readTimeout + persistTimeout + 2*time.Second)
	wait:
		for {
			select {
			case s := <-wt.ch:
				got = &s
				if s.hasDetail() {
					break wait
				}
			case <-deadline:
				break wait
			case <-r.Context().Done():
				return
			}
		}
	}
	platform.JSON(w, 200, sampleView(got, raw, time.Now()))
}

// sampleView is the answer of GET /api/databases/{id}/sample: the newest
// sample as this viewer may see it, or stale with none yet.
func sampleView(got *Sample, raw bool, now time.Time) SampleView {
	if got == nil {
		return SampleView{Stale: true}
	}
	view := got.forViewer(raw, raw)
	fillLists(&view)
	return SampleView{Sample: &view, Stale: !view.OK || now.Sub(view.At) > 3*time.Duration(max(view.Interval, 1))*time.Second}
}

// liveOpen is the first event of a live stream.
type liveOpen struct {
	Interval int `json:"interval"`
	// Background is the interval used while nobody watches.
	Background int `json:"background"`
	// Sensitive says whether this viewer may see query text and client
	// addresses unmasked; Masked that this stream masks them anyway
	// (mask=1), or because the viewer may not.
	Sensitive bool `json:"sensitive"`
	Masked    bool `json:"masked"`
	// Thresholds mark long queries and long idle transactions (seconds).
	LongQuerySeconds       int      `json:"longQuerySeconds"`
	IdleTransactionSeconds int      `json:"idleTransactionSeconds"`
	History                []Sample `json:"history"`
}

// live streams samples as server-sent events: open (liveOpen), sample
// (Sample) and keepalive comments, for up to 30 minutes; access is
// checked again while it runs.
func (m *Module) live(w http.ResponseWriter, r *http.Request) {
	i, ok := m.readable(w, r)
	if !ok {
		return
	}
	interval := defaultLive
	if q := r.URL.Query().Get("interval"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < minLive || n > maxLive {
			platform.Error(w, 400, fmt.Sprintf("Choose an interval from %d to %d seconds", minLive, maxLive))
			return
		}
		interval = n
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is not available")
		return
	}
	wt, history, stop, err := m.hub.watch(i.ID, time.Duration(interval)*time.Second)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(r.Context(), streamLifetime)
	defer cancel()
	sockets := m.Sockets
	if sockets == nil {
		sockets = platform.Live
	}
	u := platform.CurrentUser(r)
	remove := sockets.Add(platform.LiveSocket{Kind: "database-live", UserID: u.ID, Grant: platform.LiveGrant(r), Close: func(string) { cancel() }})
	defer remove()
	sensitive := m.sensitive(r)
	raw, err := m.viewing(r, i)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for n := range history {
		history[n] = history[n].forViewer(raw, raw)
	}
	th := m.thresholds()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	send := func(event string, v any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(time.Minute))
		body, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	open := liveOpen{Interval: interval, Background: i.BackgroundUsed, Sensitive: sensitive, Masked: !raw, History: history,
		LongQuerySeconds: int(th.LongQuery / time.Second), IdleTransactionSeconds: int(th.IdleInTxLimit / time.Second)}
	fillLists(&open)
	if !send("open", open) {
		return
	}
	beat := time.NewTicker(keepalive)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			_ = rc.SetWriteDeadline(time.Now().Add(time.Minute))
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case s := <-wt.ch:
			view := s.forViewer(raw, raw)
			fillLists(&view)
			if !send("sample", view) {
				return
			}
		}
	}
}

// Start samples every monitored instance in the background while this
// Core is the active one, and discovers instances in managed servers'
// containers. It returns at once; the work ends with ctx.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		defer m.hub.setBackground(map[string]time.Duration{})
		for {
			m.syncBackground(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	if m.Containers != nil {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				_ = m.Discover(ctx)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	}
}

// syncBackground gives every monitored instance its background interval.
func (m *Module) syncBackground(ctx context.Context) {
	m.loadThresholds(ctx)
	list, err := m.instances(ctx, `WHERE NOT d.gone`)
	if err != nil {
		return
	}
	want := map[string]time.Duration{}
	for _, i := range list {
		if i.Status == "core" || i.Status == "monitored" {
			if i.Source == "core" && i.Engine != "postgres" && m.CoreValkey == nil {
				continue
			}
			want[i.ID] = time.Duration(i.BackgroundUsed) * time.Second
		}
	}
	m.hub.setBackground(want)
	m.resolveGone(ctx, want)
}

// sensitive reports whether the request may see query text and client
// addresses unmasked: administrators, and people with the right.
func (m *Module) sensitive(r *http.Request) bool {
	return realAdmin(r) || (m.HasRight != nil && m.HasRight(r.Context(), platform.CurrentUser(r).ID, SensitiveRight))
}

// viewing decides whether a request gets raw query text, Valkey command
// arguments and channel names, and client addresses: people who may see
// them get them unless they ask for them masked (mask=1). Serving them raw
// is audited (never the text), once per request.
func (m *Module) viewing(r *http.Request, i Instance) (bool, error) {
	mask := false
	switch r.URL.Query().Get("mask") {
	case "", "0", "false":
	case "1", "true":
		mask = true
	default:
		return false, errors.New("Use mask=1 to mask query text and client addresses")
	}
	raw := !mask && m.sensitive(r)
	if raw && m.DB != nil {
		platform.Audit(m.DB, r, "databases.query_text", i.ID, "success")
	}
	return raw, nil
}

// thresholds are the configured long-query and idle-in-transaction
// limits.
func (m *Module) thresholds() Thresholds {
	if t := m.limits.Load(); t != nil {
		return *t
	}
	return Thresholds{LongQuery: time.Duration(defaultLongQuery) * time.Second, IdleInTxLimit: time.Duration(defaultIdleTx) * time.Second}
}
