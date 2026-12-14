package agent

import (
	"io"
	"regexp"
	"sync/atomic"
	"time"
)

// imageExport matches Docker's image export (docker save) path.
var imageExport = regexp.MustCompile(`^(?:/v[0-9.]+)?/images/[^/]+/get$`)

// exportIdle is how long an image export may send nothing before the agent
// stops it. Core stops waiting sooner (vulnerabilities.exportIdle); this
// frees the operation slot when Core could not say so.
var exportIdle = 5 * time.Minute

// idleWatch calls stop once no data arrived for its time: before the
// response and between reads.
type idleWatch struct {
	timer *time.Timer
	idle  time.Duration
	done  atomic.Bool
}

func watchIdle(idle time.Duration, stop func()) *idleWatch {
	w := &idleWatch{idle: idle}
	w.timer = time.AfterFunc(idle, func() {
		w.done.Store(true)
		stop()
	})
	return w
}

func (w *idleWatch) stop() { w.timer.Stop() }

// fired says whether the watch stopped the operation (false for nil).
func (w *idleWatch) fired() bool { return w != nil && w.done.Load() }

func (w *idleWatch) reader(r io.Reader) io.Reader { return &idleRead{r, w} }

type idleRead struct {
	r io.Reader
	w *idleWatch
}

func (r *idleRead) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.w.timer.Reset(r.w.idle)
	}
	return n, err
}
