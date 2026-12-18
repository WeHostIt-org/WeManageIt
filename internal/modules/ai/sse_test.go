package ai

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// deadlineWriter records the write deadlines an event stream sets, and can
// fail its writes like a browser that went away.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
	fail      bool
}

func (d *deadlineWriter) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

func (d *deadlineWriter) Write(b []byte) (int, error) {
	if d.fail {
		return 0, errors.New("connection reset")
	}
	return d.ResponseRecorder.Write(b)
}

// TestSSEDeadlinePerEvent: each event moves the write deadline on, so a
// reply longer than the server's write timeout is not cut; a failed write
// stops the stream and says the browser is gone, once.
func TestSSEDeadlinePerEvent(t *testing.T) {
	old := sseWriteWindow
	sseWriteWindow = time.Second
	defer func() { sseWriteWindow = old }()
	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	var gone atomic.Int32
	s := &sse{w: w, rc: http.NewResponseController(w), onGone: func() { gone.Add(1) }}
	s.send("text", map[string]string{"text": "a"})
	time.Sleep(20 * time.Millisecond)
	s.send("text", map[string]string{"text": "b"})
	if len(w.deadlines) != 2 || !w.deadlines[1].After(w.deadlines[0]) || time.Until(w.deadlines[1]) <= 0 {
		t.Fatalf("deadlines %v", w.deadlines)
	}
	w.fail = true
	s.send("text", map[string]string{"text": "c"})
	s.send("text", map[string]string{"text": "d"})
	time.Sleep(50 * time.Millisecond)
	if !s.gone || gone.Load() != 1 || len(w.deadlines) != 3 {
		t.Fatalf("after the browser went away: gone %v, onGone %d, deadlines %d", s.gone, gone.Load(), len(w.deadlines))
	}
}
