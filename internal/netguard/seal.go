package netguard

import (
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"time"
)

// sealed, when set, refuses every connection of the dialers here (a demo;
// internal/demo).
var sealed atomic.Pointer[seal]

type seal struct {
	err error
	hit func()
}

// Go's default transport dials through Guard from the start: packages copy
// it before a seal can replace it (tracing.CloneDefault and others).
func init() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.DialContext = Guard(&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
}

// Seal makes every guarded connection refuse with err, calling hit for
// each. It cannot be undone outside tests.
func Seal(err error, hit func()) { sealed.Store(&seal{err, hit}) }

// Refused is the seal's error, or nil when this process may connect. Code
// whose library opens connections by itself (a database driver, a broker
// client) asks it first; everything else uses Guard or Transport.
func Refused() error {
	if s := sealed.Load(); s != nil {
		s.hit()
		return s.err
	}
	return nil
}

// Guard is d refusing every connection once the process is sealed. It
// changes nothing else, so an address check d already has still runs.
// Every net.Dialer in Core is made through it, or through a dialer below
// (TestEveryDialerIsGuarded).
func Guard(d *net.Dialer) *net.Dialer {
	c := *d
	if own := c.ControlContext; own != nil {
		panic("netguard.Guard: use Control, not ControlContext")
	}
	own := c.Control
	c.Control = func(network, address string, raw syscall.RawConn) error {
		if err := Refused(); err != nil {
			return err
		}
		if own != nil {
			return own(network, address, raw)
		}
		return nil
	}
	return &c
}

// Transport is t dialling through Guard, for a transport without a
// DialContext of its own.
func Transport(t *http.Transport) *http.Transport {
	if t.DialContext == nil {
		t.DialContext = Guard(&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return t
}
