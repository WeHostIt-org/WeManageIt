package agent

import (
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Limits of the DNS answer watcher.
const (
	dnsMaxNames  = 4096             // names remembered until the next sample
	dnsPerSecond = 200              // answers read per second; the rest are dropped
	dnsSnap      = 1500             // bytes of a packet the kernel hands over
	dnsMinIdle   = 60 * time.Second // stops when no sample asks for this long
)

// dnsCapture hands over packets that start at their IP header: UDP from
// port 53 only, chosen by a filter in the kernel (dnscapture_linux.go).
type dnsCapture interface {
	// Read waits at most about a second for a packet.
	Read(buf []byte) (int, error)
	Close() error
}

// dnsWatcher reads DNS answers in the background while traffic samples ask
// for names, and keeps only name and address pairs.
type dnsWatcher struct {
	mu      sync.Mutex
	names   map[string]agentprotocol.TrafficName
	dropped int
	asked   time.Time
	idle    time.Duration
	stop    chan struct{}
	done    chan struct{}
	err     string
}

// dnsNames starts the watcher if it is not running and hands over the names
// seen since the last call, at most MaxTrafficNames.
func (s *trafficState) dnsNames(interval int, open func() (dnsCapture, error)) (string, []agentprotocol.TrafficName, int) {
	s.mu.Lock()
	w := s.dns
	if w != nil {
		select {
		case <-w.done:
			w = nil
		default:
		}
	}
	if w == nil {
		cp, err := open()
		if err != nil {
			s.dns = nil
			s.mu.Unlock()
			return "DNS names cannot be read: " + err.Error(), []agentprotocol.TrafficName{}, 0
		}
		w = &dnsWatcher{names: map[string]agentprotocol.TrafficName{}, stop: make(chan struct{}), done: make(chan struct{})}
		s.dns = w
		go w.run(cp)
	}
	s.mu.Unlock()
	idle := 3 * time.Duration(interval) * time.Second
	if idle < dnsMinIdle {
		idle = dnsMinIdle
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked, w.idle = time.Now(), idle
	out := make([]agentprotocol.TrafficName, 0, len(w.names))
	for k, n := range w.names {
		if len(out) >= agentprotocol.MaxTrafficNames {
			break
		}
		out = append(out, n)
		delete(w.names, k)
	}
	dropped := w.dropped
	w.dropped = 0
	return "on", out, dropped
}

// stopDNS stops the watcher, if it runs.
func (s *trafficState) stopDNS() {
	s.mu.Lock()
	w := s.dns
	s.dns = nil
	s.mu.Unlock()
	if w != nil {
		w.close()
	}
}

func (w *dnsWatcher) close() {
	select {
	case <-w.stop:
	default:
		close(w.stop)
	}
	<-w.done
}

// run reads answers until stopped or no sample asked for the idle time.
func (w *dnsWatcher) run(cp dnsCapture) {
	defer close(w.done)
	defer cp.Close()
	buf := make([]byte, dnsSnap)
	second, used := time.Now(), 0
	for {
		select {
		case <-w.stop:
			return
		default:
		}
		w.mu.Lock()
		idle := !w.asked.IsZero() && time.Since(w.asked) > w.idle
		w.mu.Unlock()
		if idle {
			return
		}
		n, err := cp.Read(buf)
		if err != nil || n == 0 {
			if err != nil && !isTimeout(err) {
				w.mu.Lock()
				w.err = err.Error()
				w.mu.Unlock()
				return
			}
			continue
		}
		if now := time.Now(); now.Sub(second) >= time.Second {
			second, used = now, 0
		}
		used++
		if used > dnsPerSecond {
			w.mu.Lock()
			w.dropped++
			w.mu.Unlock()
			continue
		}
		answers := parseDNSPacket(buf[:n])
		if len(answers) == 0 {
			continue
		}
		at := time.Now().UTC()
		w.mu.Lock()
		for _, a := range answers {
			k := a.Addr.String() + " " + a.Name
			if _, ok := w.names[k]; !ok && len(w.names) >= dnsMaxNames {
				w.dropped++
				continue
			}
			w.names[k] = agentprotocol.TrafficName{Address: a.Addr.String(), Name: a.Name, At: at}
		}
		w.mu.Unlock()
	}
}

// isTimeout reports a read that only waited.
func isTimeout(err error) bool {
	t, ok := err.(interface{ Timeout() bool })
	return ok && t.Timeout()
}
