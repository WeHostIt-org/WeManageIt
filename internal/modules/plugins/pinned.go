package plugins

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"

	"wemanageit/internal/pluginkit"
)

// Pinned hosts (API 4): a service with a self-signed certificate, which
// Deno cannot trust without a CA, is declared in egress as
// "{url} pin {fingerprint}". Requests to it go to Core's relay, and Core
// makes them trusting only the certificate whose SHA-256 fingerprint the
// connection holds. Deno is not given the host, so a handler cannot reach
// it without the pin.

// pinPrefix marks a relayed host Core reaches itself, with the pin after
// it.
const pinPrefix = "pin:"

// checkRoutes refuses connection values that would reach a host both
// pinned and through an agent: an entry "{url} pin {fp} via {server}"
// takes one of the two.
func checkRoutes(mf *pluginkit.Manifest, values map[string]string) error {
	for _, r := range mf.Routes(values) {
		if r.Pin != "" && r.Via != "" {
			return fmt.Errorf("%s is pinned to a certificate and reached through a server's agent; choose one of the two", r.Host)
		}
	}
	return nil
}

// pinnedTLS trusts only the server certificate with the fingerprint pin.
// The chain is not checked against roots: the pin is what is trusted.
// Core's requests to pinned hosts go through coreRequest (credentials.go),
// dialed through the probe guard and never following redirects, as the
// agent relay does.
func pinnedTLS(pin string) (*tls.Config, error) {
	want, err := hex.DecodeString(pin)
	if err != nil || len(want) != sha256.Size {
		return nil, errors.New("The pinned fingerprint is not valid")
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("the server sent no certificate")
			}
			got := sha256.Sum256(raw[0])
			if !bytes.Equal(got[:], want) {
				return fmt.Errorf("the server's certificate (SHA-256 %s) is not the pinned one", hex.EncodeToString(got[:]))
			}
			return nil
		},
	}, nil
}
