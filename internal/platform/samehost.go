package platform

import (
	"net/url"
	"strings"
)

// SameHost reports whether two addresses reach the same destination: the
// same scheme, host and port (a missing port is the scheme's default). A
// saved secret may be kept for an updated address only when it is the same
// host; otherwise the secret would be sent somewhere it was never entered
// for. Bare host names (no scheme) compare by name and port. An address
// that does not parse never matches, and two empty addresses match.
func SameHost(oldAddress, newAddress string) bool {
	oldAddress, newAddress = strings.TrimSpace(oldAddress), strings.TrimSpace(newAddress)
	if oldAddress == "" && newAddress == "" {
		return true
	}
	a, okA := destinationOf(oldAddress)
	b, okB := destinationOf(newAddress)
	return okA && okB && a == b
}

func destinationOf(address string) (string, bool) {
	if address == "" {
		return "", false
	}
	if !strings.Contains(address, "://") {
		address = "//" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		switch scheme {
		case "http", "ws":
			port = "80"
		case "https", "wss":
			port = "443"
		}
	}
	return scheme + "://" + strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")) + ":" + port, true
}
