package proxmox

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"wemanageit/internal/probe"
)

// One transport per cluster or backup server, kept while its address and
// pinned certificate stay the same, so each request reuses its connections
// instead of leaving a new idle pool behind. A changed address or pin, or a
// removed server, closes the old one's connections.
var transports = struct {
	sync.Mutex
	byOwner map[string]ownedTransport
}{byOwner: map[string]ownedTransport{}}

type ownedTransport struct {
	key string
	t   *http.Transport
}

// sharedTransport is owner's transport for address and fingerprint ("" for
// the system's authorities). failure is the message a wrong pin gives.
func sharedTransport(owner, address, fingerprint, failure string) *http.Transport {
	key := address + "\x00" + fingerprint
	transports.Lock()
	defer transports.Unlock()
	if o, ok := transports.byOwner[owner]; ok {
		if o.key == key {
			return o.t
		}
		o.t.CloseIdleConnections()
	}
	tlsConfig := pinnedTLS(fingerprint, failure)
	// Every connection passes the outbound address guard: the address an
	// administrator typed may be private, cloud metadata never.
	t := &http.Transport{TLSClientConfig: tlsConfig, DialContext: probe.GuardedDialer(true, 10*time.Second).DialContext,
		MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 15 * time.Second}
	transports.byOwner[owner] = ownedTransport{key: key, t: t}
	return t
}

// pinnedTLS trusts a pinned certificate (SHA-256 of its DER), or the
// system's authorities when fingerprint is empty.
func pinnedTLS(fingerprint, failure string) *tls.Config {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if fingerprint != "" {
		// A self-signed server is trusted by its pinned certificate alone.
		tlsConfig.InsecureSkipVerify = true
		tlsConfig.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no certificate")
			}
			sum := sha256.Sum256(raw[0])
			if hex.EncodeToString(sum[:]) != fingerprint {
				return errors.New(failure)
			}
			return nil
		}
	}
	return tlsConfig
}

// forgetTransport closes a removed server's connections.
func forgetTransport(owner string) {
	transports.Lock()
	defer transports.Unlock()
	if o, ok := transports.byOwner[owner]; ok {
		o.t.CloseIdleConnections()
		delete(transports.byOwner, owner)
	}
}

// transportCount is how many transports are kept, for tests.
func transportCount() int {
	transports.Lock()
	defer transports.Unlock()
	return len(transports.byOwner)
}
