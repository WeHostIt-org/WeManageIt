package netguard

import (
	"errors"
	"net/http"
	"strings"
)

// ErrHost is a host that is not on the list its caller is held to.
var ErrHost = errors.New("this address is not on the list of allowed outgoing addresses")

// HostAllowed reports whether host is on the list: each entry is a name or
// address, or *. and a domain for every name below it. An empty list allows
// all; what an address may be is checked apart (GuardedDialer).
func HostAllowed(list []string, host string) bool {
	if len(list) == 0 {
		return true
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, p := range list {
		if below, ok := strings.CutPrefix(p, "*"); ok {
			if len(host) > len(below) && strings.HasSuffix(host, below) {
				return true
			}
		} else if p == host {
			return true
		}
	}
	return false
}

// Only holds requests through rt to a list of hosts, each redirect
// included.
func Only(list []string, rt http.RoundTripper) http.RoundTripper {
	if len(list) == 0 {
		return rt
	}
	return only{list, rt}
}

type only struct {
	list []string
	rt   http.RoundTripper
}

func (o only) RoundTrip(r *http.Request) (*http.Response, error) {
	if !HostAllowed(o.list, r.URL.Hostname()) {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, ErrHost
	}
	return o.rt.RoundTrip(r)
}

func (o only) CloseIdleConnections() {
	if c, ok := o.rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
