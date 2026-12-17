package vulnerabilities

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A remediation run never waits without end: each stage of a step has its
// own time (the action the policy's step time, the health check the
// policy's, an image's export and SBOM imageLimit, the rescan
// rescanLimit), and a step that writes nothing for longer than any of
// those (stallAfter) is stopped as stalled: it ends as Check This Step (or
// Could Not Verify when its rescan was what stalled), and the run goes on.

// stallMargin is added to the longest quiet stage to make the stall limit.
var stallMargin = 10 * time.Minute

// stopGrace is how long a stalled step has to stop once asked; after it the
// run goes on without it.
var stopGrace = 2 * time.Minute

// errStalled is the cause of a step stopped for writing nothing.
var errStalled = errors.New("step stalled")

// stallAfter is how long a step may write nothing: longer than its longest
// stage that may be quiet (the action, the health check, one image's
// export and SBOM), plus stallMargin.
func stallAfter(step, health time.Duration) time.Duration {
	return max(step, health, imageLimit) + stallMargin
}

// progressWriter records when anything was last written.
type progressWriter struct {
	w    io.Writer
	last atomic.Int64
}

func newProgressWriter(w io.Writer) *progressWriter {
	p := &progressWriter{w: w}
	p.last.Store(time.Now().UnixNano())
	return p
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.last.Store(time.Now().UnixNano())
	return p.w.Write(b)
}

func (p *progressWriter) quiet() time.Duration {
	return time.Since(time.Unix(0, p.last.Load()))
}

type progressKey struct{}

// busyTick is how often busy notes progress.
var busyTick = 30 * time.Second

// busy marks a step as working while a stage that may be quiet for long
// and has its own limits runs (a backup the backup gate runs first), so
// the step is not taken as stalled; the returned func ends it.
func busy(ctx context.Context) func() {
	p, ok := ctx.Value(progressKey{}).(*progressWriter)
	if !ok {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(busyTick)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				p.last.Store(time.Now().UnixNano())
			}
		}
	}()
	return func() { close(done) }
}

// watched is how a watched step ended: Stalled when it was stopped for
// writing nothing, Abandoned when it did not stop within stopGrace (the
// run then goes on without it).
type watched struct {
	Stalled, Abandoned bool
	// left closes once an abandoned step has returned after all (a
	// rollback it started runs on with its own time).
	left <-chan struct{}
}

// watchStep runs a step and stops it once progress has seen no write for
// stall: its context ends (with errStalled), and if it has not returned
// stopGrace later it is left behind.
func watchStep(ctx context.Context, progress *progressWriter, stall time.Duration, step func(context.Context)) watched {
	return watchStepGrace(ctx, progress, stall, stopGrace, step)
}

// watchStepGrace is watchStep with the time a stalled step has to stop.
func watchStepGrace(ctx context.Context, progress *progressWriter, stall, grace time.Duration, step func(context.Context)) watched {
	sctx, cancel := context.WithCancelCause(context.WithValue(ctx, progressKey{}, progress))
	defer cancel(nil)
	progress.last.Store(time.Now().UnixNano())
	done := make(chan struct{})
	go func() {
		defer close(done)
		step(sctx)
	}()
	tick := time.NewTicker(min(stall/4, 30*time.Second))
	defer tick.Stop()
	for {
		select {
		case <-done:
			return watched{Stalled: errors.Is(context.Cause(sctx), errStalled)}
		case <-tick.C:
			if sctx.Err() == nil && progress.quiet() >= stall {
				cancel(errStalled)
				select {
				case <-done:
					return watched{Stalled: true}
				case <-time.After(grace):
					return watched{Stalled: true, Abandoned: true, left: done}
				}
			}
		}
	}
}

// stalledDetail is what a step stopped for writing nothing records.
func stalledDetail(stall time.Duration, w watched, recorded string) string {
	detail := fmt.Sprintf("Stopped: it wrote nothing for %s, so it was taken as stalled", stall)
	if w.Abandoned {
		detail += ", and it did not stop when asked"
	}
	detail += "; what it changed is not known: check the Server"
	if recorded != "" {
		detail += ". The step recorded: " + recorded
	}
	return detail
}

type runFailuresKey struct{}

// withRunFailures keeps, for a run, the images whose export or SBOM failed,
// per server: the same image may export on one server and not on another.
func withRunFailures(ctx context.Context) context.Context {
	return context.WithValue(ctx, runFailuresKey{}, &lockedFailures{m: map[string]map[string]string{}})
}

// lockedFailures guards a run's failures (by server, then image ID): a
// step left behind may still write to them.
type lockedFailures struct {
	mu sync.Mutex
	m  map[string]map[string]string
}

// runFailures returns a copy of the run's failures on a server to give to
// one rescan (see verifyScope); recordFailures keeps what the rescan
// added.
func runFailures(ctx context.Context, env string) map[string]string {
	out := map[string]string{}
	if f, ok := ctx.Value(runFailuresKey{}).(*lockedFailures); ok {
		f.mu.Lock()
		defer f.mu.Unlock()
		maps.Copy(out, f.m[env])
	}
	return out
}

func recordFailures(ctx context.Context, env string, failed map[string]string) {
	if f, ok := ctx.Value(runFailuresKey{}).(*lockedFailures); ok {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.m[env] == nil {
			f.m[env] = map[string]string{}
		}
		maps.Copy(f.m[env], failed)
	}
}

// changedImages are the images containers run after a step that they did
// not run before it.
func changedImages(before, after []ContainerState) map[string]bool {
	had := map[string]bool{}
	for _, s := range before {
		had[s.ImageID] = true
	}
	changed := map[string]bool{}
	for _, s := range after {
		if s.ImageID != "" && !had[s.ImageID] {
			changed[s.ImageID] = true
		}
	}
	return changed
}

// unscanned says what a step's findings depend on that its rescan could
// not read: for images, those its containers run now that have no SBOM or
// were not matched; for a server's packages, the host's. A rescan that
// did not finish leaves all of it unread.
func unscanned(env string, host bool, after []ContainerState, o scanOutcome, err error) []string {
	if !o.Linked || !o.Complete {
		why := "the rescan did not finish"
		if err != nil {
			why = "the rescan did not finish (" + err.Error() + ")"
		}
		return []string{env + ": " + why}
	}
	out := []string{}
	if host {
		if o.HostFailed != "" {
			out = append(out, "the packages of "+env+" could not be read ("+o.HostFailed+")")
		}
		return out
	}
	seen := []string{}
	for _, s := range after {
		why := o.Unread[s.ImageID]
		if why == "" || slices.Contains(seen, s.ImageID) {
			continue
		}
		seen = append(seen, s.ImageID)
		out = append(out, fmt.Sprintf("%s (%s) on %s could not be scanned (%s)", s.Image, short(s.ImageID), env, why))
	}
	return out
}

// pullOutput is the writer for a Compose up's or an image pull's output in
// a run: filtered by runOutput, while every write still counts as the
// step's progress (a long pull writes little once filtered). done writes
// what is left. A run's own lines and a Procedure's output are not
// filtered.
func pullOutput(ctx context.Context, out io.Writer) (w io.Writer, done func()) {
	o := newRunOutput(out)
	p, _ := ctx.Value(progressKey{}).(*progressWriter)
	return notingWriter{o, p}, o.Flush
}

// notingWriter notes progress on every write, before what is written is
// filtered.
type notingWriter struct {
	w io.Writer
	p *progressWriter
}

func (n notingWriter) Write(b []byte) (int, error) {
	if n.p != nil {
		n.p.last.Store(time.Now().UnixNano())
	}
	return n.w.Write(b)
}

// runOutput keeps Compose and pull output readable: image pulls' layer
// progress (each layer's downloading, extracting and the like, by the
// hundred) is left out and said once, with the pulled size, on the line
// that ends the pull; durations and progress bars on their own lines are
// left out; and a Compose warning that a file's version attribute is
// obsolete appears once per file. The image's digest line stays: it says
// what was pulled.
type runOutput struct {
	mu      sync.Mutex
	w       io.Writer
	partial []byte
	shown   map[string]bool
	layers  map[string]float64
}

func newRunOutput(w io.Writer) *runOutput {
	return &runOutput{w: w, shown: map[string]bool{}, layers: map[string]float64{}}
}

var (
	layerStatus  = `(?:Pulling fs layer|Waiting|Downloading|Download complete|Verifying Checksum|Extracting|Pull complete|Already exists)`
	layerLine    = regexp.MustCompile(`^(?:[^\s]+\s+)?([0-9a-f]{12})\s+` + layerStatus + `\b(.*)$`)
	bareLayer    = regexp.MustCompile(`^` + layerStatus + `((?:\s+\[[=>\- ]*\])?(?:\s+[0-9.]+\s*[kKMG]?B(?:/[0-9.]+\s*[kKMG]?B)?)?)\s*$`)
	layerSize    = regexp.MustCompile(`([0-9.]+)\s*([kKMG]?B)(?:/([0-9.]+)\s*([kKMG]?B))?`)
	onlyDuration = regexp.MustCompile(`^[0-9.]+\s?m?s$`)
	onlyProgress = regexp.MustCompile(`^\[[=>\- ]*\]`)
	pullStart    = regexp.MustCompile(`^(?:[✔⠿✘ ]*\S+\s+Pulling|\S+\s+Pulling from \S+)\s*$`)
	digestLine   = regexp.MustCompile(`^Digest: \S+$`)
	pullEnd      = regexp.MustCompile(`(?:\bPulled\b|Downloaded newer image|Image is up to date)`)
	obsolete     = regexp.MustCompile("attribute `version` is obsolete")
)

func (o *runOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.partial = append(o.partial, p...)
	for {
		i := bytes.IndexByte(o.partial, '\n')
		if i < 0 {
			break
		}
		line := string(o.partial[:i])
		o.partial = o.partial[i+1:]
		o.line(line)
	}
	// A line that never ends is written as it is.
	if len(o.partial) > 16<<10 {
		o.line(string(o.partial))
		o.partial = o.partial[:0]
	}
	return len(p), nil
}

// Flush writes what is left: a line without its end, and layers counted
// but not yet said.
func (o *runOutput) Flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.partial) > 0 {
		o.line(string(o.partial))
		o.partial = o.partial[:0]
	}
	if s := o.pulled(); s != "" {
		fmt.Fprintf(o.w, "  Pulled %s.\n", s)
	}
}

func bytesOf(n, unit string) float64 {
	v, err := strconv.ParseFloat(n, 64)
	if err != nil {
		return 0
	}
	switch strings.ToUpper(unit) {
	case "KB":
		v *= 1e3
	case "MB":
		v *= 1e6
	case "GB":
		v *= 1e9
	}
	return v
}

// pulled says how many layers were pulled and their size since it was
// last said, and forgets them.
func (o *runOutput) pulled() string {
	if len(o.layers) == 0 {
		return ""
	}
	total := 0.0
	for _, v := range o.layers {
		total += v
	}
	s := fmt.Sprintf("%d %s", len(o.layers), plural(len(o.layers), "layer", "layers"))
	if total > 0 {
		s += fmt.Sprintf(", %.1f MB", total/1e6)
	}
	clear(o.layers)
	return s
}

func (o *runOutput) line(l string) {
	// A terminal's progress rewrites the line: what it ends with counts.
	if i := strings.LastIndexByte(l, '\r'); i >= 0 {
		l = l[i+1:]
	}
	t := strings.TrimSpace(l)
	if m := layerLine.FindStringSubmatch(t); m != nil {
		o.layer(m[1], m[2])
		return
	}
	if m := bareLayer.FindStringSubmatch(t); m != nil {
		o.layer("", m[1])
		return
	}
	if t != "" && (onlyDuration.MatchString(t) || onlyProgress.MatchString(t) || pullStart.MatchString(t)) {
		return
	}
	if obsolete.MatchString(t) {
		if o.shown[t] {
			return
		}
		o.shown[t] = true
	}
	switch {
	case pullEnd.MatchString(t):
		if s := o.pulled(); s != "" {
			l += " (" + s + ")"
		}
	case digestLine.MatchString(t):
		// Part of the pull: its layers are said on the line that ends it.
	default:
		if s := o.pulled(); s != "" {
			fmt.Fprintf(o.w, "  Pulled %s.\n", s)
		}
	}
	fmt.Fprintln(o.w, l)
}

// layer counts a layer's progress line, keeping its largest size. Lines
// without a layer ID cannot be told apart, so they count as one layer.
func (o *runOutput) layer(id, rest string) {
	if id == "" {
		id = "unnamed"
	}
	size := 0.0
	if m := layerSize.FindStringSubmatch(rest); m != nil {
		size = bytesOf(m[1], m[2])
		if m[3] != "" {
			size = bytesOf(m[3], m[4])
		}
	}
	if cur, ok := o.layers[id]; !ok || size > cur {
		o.layers[id] = size
	}
}
