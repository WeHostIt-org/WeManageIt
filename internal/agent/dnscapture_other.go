//go:build !linux

package agent

import "errors"

// openDNSCapture: DNS answers are watched on Linux only.
func openDNSCapture() (dnsCapture, error) {
	return nil, errors.New("only Linux agents watch DNS answers")
}
