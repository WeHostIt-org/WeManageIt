package jobs

import "sync"

// Output retains a bounded tail, including the most recent errors. Snapshots are encrypted in the DB.
type Output struct {
	mu        sync.Mutex
	b         []byte
	truncated bool
}

const MaxOutput = 64 * 1024

func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := len(p)
	if n >= MaxOutput {
		o.b = append(o.b[:0], p[n-MaxOutput:]...)
		o.truncated = true
	} else {
		o.b = append(o.b, p...)
		if len(o.b) > MaxOutput {
			o.b = append([]byte(nil), o.b[len(o.b)-MaxOutput:]...)
			o.truncated = true
		}
	}
	return n, nil
}
func (o *Output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.truncated {
		return "[Earlier output truncated; showing the latest 64 KiB]\n" + string(o.b)
	}
	return string(o.b)
}
