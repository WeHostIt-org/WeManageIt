package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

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

// pinnedRequest makes one request trusting only the server certificate
// with the fingerprint pin. Redirects are returned, not followed, as the
// agent relay does.
func pinnedRequest(ctx context.Context, pin, method, target string, header http.Header, body []byte) (*http.Response, error) {
	want, err := hex.DecodeString(pin)
	if err != nil || len(want) != sha256.Size {
		return nil, errors.New("The pinned fingerprint is not valid")
	}
	transport := &http.Transport{
		Proxy: nil,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// The chain is not checked against roots: the pin is what is
			// trusted, and it is checked below.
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
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		DisableKeepAlives:     true,
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "https" {
		return nil, errors.New("A pinned host is reached over https")
	}
	for k, vs := range header {
		if http.CanonicalHeaderKey(k) == "Host" {
			continue
		}
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	return client.Do(req)
}
