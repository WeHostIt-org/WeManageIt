package demo

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"sync/atomic"

	"wemanageit/internal/netguard"
)

// ErrSealed is what every attempt to reach another system gets in a demo.
var ErrSealed = errors.New("a demo does not reach other systems")

var attempts atomic.Int64

// Attempts is how many times something in the sealed process tried to look
// up a name or open a connection, and was refused.
func Attempts() int64 { return attempts.Load() }

// Seal stops this process reaching the network and starting programs: name
// lookups fail, Go's default HTTP transport and the guarded dialers refuse
// every address, proxies are forgotten, and no program is found on PATH.
// The database connection keeps working: its pool holds the resolver it was
// made with. This is the inner wall; the outer one is a network without a
// way out (docs/DEMO.md), which also covers a connection dialled to a bare
// address by code with a transport of its own.
func Seal() {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "DOCKER_HOST", "SSH_AUTH_SOCK"} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("PATH", "")
	for _, k := range []string{"DENO_BIN", "HELM_BIN", "KUBECTL_BIN", "TRIVY_BINARY"} {
		_ = os.Setenv(k, "disabled-in-demo")
	}
	refuse := func(context.Context, string, string) (net.Conn, error) {
		attempts.Add(1)
		return nil, ErrSealed
	}
	net.DefaultResolver = &net.Resolver{PreferGo: true, StrictErrors: true, Dial: refuse}
	http.DefaultTransport = &http.Transport{DialContext: refuse, DialTLSContext: refuse}
	netguard.Seal(ErrSealed, func() { attempts.Add(1) })
}
