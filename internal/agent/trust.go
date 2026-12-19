package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Which authorities the agent trusts for Core's HTTPS.
//
// With a private authority pinned (-ca, -ca-fingerprint or Core's authority
// from enrolment), the agent trusts only that authority, so a certificate
// for Core's name from any other authority, publicly trusted or not, is
// refused. Core changes that through its trust answer
// (agentprotocol.Identity.CoreTrust), from Settings → HTTPS → Agent Trust:
//   - pinned: the pinned authority only;
//   - both: the pinned authority and the system's, while Core moves to a
//     publicly trusted certificate;
//   - public: the system's only (a -ca file, which the server's
//     administrator chose, is still trusted).
//
// The agent takes a mode only when Core's current certificate verifies
// under it, so Core cannot cut itself off. -system-roots adds the system's
// authorities whatever the mode. Nothing widens trust after a failed
// verification: the agent explains the failure instead (untrusted).

// trustMode is the stored mode; empty is pinned when an authority is
// pinned.
func (c *Client) trustMode() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.identity.CoreTrust
}

// pinnedPEMs are the private authorities the agent knows: -ca's file, the
// one -ca-fingerprint fetched and the one kept with the identity.
func (c *Client) pinnedPEMs(identity agentprotocol.Identity) [][]byte {
	return [][]byte{c.caFile, []byte(c.pinnedCA), []byte(identity.CoreCA)}
}

// systemPool is the system's authorities; tests replace c.systemRoots.
func (c *Client) systemPool() *x509.CertPool {
	get := c.systemRoots
	if get == nil {
		get = x509.SystemCertPool
	}
	pool, err := get()
	if err != nil || pool == nil {
		return x509.NewCertPool()
	}
	return pool.Clone()
}

// rootsFor builds the authorities trusted for Core under mode. effective
// is the mode that results: pinned, both, or public when no private
// authority is involved.
func (c *Client) rootsFor(mode string, identity agentprotocol.Identity) (pool *x509.CertPool, effective string) {
	pems := c.pinnedPEMs(identity)
	if mode == agentprotocol.TrustPublic {
		// The administrator's -ca file stays; Core's own authority goes.
		pems = [][]byte{c.caFile}
	}
	pinned := x509.NewCertPool()
	found := false
	for _, p := range pems {
		if len(p) > 0 && pinned.AppendCertsFromPEM(p) {
			found = true
		}
	}
	switch {
	case !found:
		return c.systemPool(), agentprotocol.TrustPublic
	case mode == agentprotocol.TrustPinned || mode == "":
		if !c.config.SystemRoots {
			return pinned, agentprotocol.TrustPinned
		}
	}
	pool = c.systemPool()
	for _, p := range pems {
		if len(p) > 0 {
			pool.AppendCertsFromPEM(p)
		}
	}
	return pool, agentprotocol.TrustBoth
}

// roots are the authorities trusted for Core now.
func (c *Client) roots() *x509.CertPool {
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	pool, _ := c.rootsFor(identity.CoreTrust, identity)
	return pool
}

// effectiveTrust is the mode the agent reports to Core.
func (c *Client) effectiveTrust() string {
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	_, mode := c.rootsFor(identity.CoreTrust, identity)
	return mode
}

// coreHost is Core's host name, for verifying its certificate.
func (c *Client) coreHost() string {
	host := strings.TrimPrefix(c.config.Core, "https://")
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// verifiesUnder reports whether chain (leaf first, as Core presented it)
// verifies for Core's host against pool.
func (c *Client) verifiesUnder(chain []*x509.Certificate, pool *x509.CertPool) bool {
	if len(chain) == 0 {
		return false
	}
	intermediates := x509.NewCertPool()
	for _, cert := range chain[1:] {
		intermediates.AddCert(cert)
	}
	_, err := chain[0].Verify(x509.VerifyOptions{DNSName: c.coreHost(), Roots: pool, Intermediates: intermediates})
	return err == nil
}

// sawChain records the chain Core presented in the last verified handshake.
func (c *Client) sawChain(chain []*x509.Certificate) {
	c.coreMu.Lock()
	c.lastChain = chain
	c.coreMu.Unlock()
}

// adoptTrust decides whether to take the trust mode Core sent: only when
// Core's current certificate verifies under it. Asked for public while
// its certificate is still the private one, the agent trusts both until
// it is not.
func (c *Client) adoptTrust(want string, identity agentprotocol.Identity) string {
	c.coreMu.Lock()
	chain := c.lastChain
	c.coreMu.Unlock()
	candidate := identity
	candidate.CoreTrust = want
	if pool, _ := c.rootsFor(want, candidate); c.verifiesUnder(chain, pool) {
		return want
	}
	if want == agentprotocol.TrustPublic {
		candidate.CoreTrust = agentprotocol.TrustBoth
		if pool, _ := c.rootsFor(agentprotocol.TrustBoth, candidate); c.verifiesUnder(chain, pool) {
			slog.Warn("Core says it now uses a publicly trusted certificate, but the one it presents is not publicly trusted here; trusting both Core's authority and the system's until it is")
			return agentprotocol.TrustBoth
		}
	}
	slog.Warn("Core asked this agent to trust its certificate in a mode under which the certificate it presents would not verify; keeping the current trust", "mode", want)
	return identity.CoreTrust
}

// answerTrusted decides whether the agent may take what an Identity answer
// to a trust or renewal request says: Core's authority, the trust mode, a
// renewal request and (for an agent without one) the task key. TLS alone
// is not enough for that: in both or public mode anyone with a publicly
// trusted certificate for Core's name could otherwise plant their own
// authority for good (Security 18).
//   - With a task key pinned, the answer must carry Core's signature for
//     this request. An older Core that does not sign leaves the agent's
//     trust as it is.
//   - Without one (an agent enrolled with Core before task keys), the
//     answer is taken only over a connection whose certificate verifies
//     against the authority the agent pinned, as at enrolment. With no
//     private authority pinned there is nothing stronger to check.
func (c *Client) answerTrusted(current, answer agentprotocol.Identity, got reply) error {
	if current.TaskKey != "" {
		pub, err := base64.StdEncoding.DecodeString(current.TaskKey)
		if err != nil {
			return errors.New("the pinned task key is invalid")
		}
		return agentprotocol.VerifyTrust(current.ID, got.nonce, answer, ed25519.PublicKey(pub))
	}
	pinned := x509.NewCertPool()
	found := false
	for _, p := range c.pinnedPEMs(current) {
		if len(p) > 0 && pinned.AppendCertsFromPEM(p) {
			found = true
		}
	}
	if found && !c.verifiesUnder(got.chain, pinned) {
		return errors.New("Core's certificate does not verify against the authority this agent pinned, so its answer cannot set what the agent trusts; re-enrol the server to pin Core's task key")
	}
	return nil
}

// trustProblemEvery limits reports of an unverifiable certificate.
var trustProblemEvery = 15 * time.Minute

// untrusted turns a failed verification of Core's certificate into an
// error that says what happened and what to do, instead of a bare x509
// error. When the system's authorities trust the certificate (Core moved to
// a publicly trusted one), it also tells Core, which shows it on the
// Server; nothing else is sent on that connection, and the agent keeps
// refusing the certificate.
func (c *Client) untrusted(verr *tls.CertificateVerificationError) error {
	chain := verr.UnverifiedCertificates
	if len(chain) == 0 {
		return verr
	}
	top := chain[len(chain)-1]
	issuer := top.Issuer.CommonName
	if issuer == "" {
		issuer = top.Issuer.String()
	}
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	_, mode := c.rootsFor(identity.CoreTrust, identity)
	public := c.verifiesUnder(chain, c.systemPool())
	switch {
	case public && mode == agentprotocol.TrustPinned:
		c.reportTrustProblem(issuer)
		return fmt.Errorf("Core's certificate is now issued by %s, a publicly trusted authority, but this agent trusts only the private authority it pinned for Core. If Core moved to a publicly trusted certificate, set WMI_SYSTEM_ROOTS=true in /etc/wemanageit/agent.env (or run install.sh --update-options --system-roots) and restart the agent; see docs/security/12-agents-transport.md (%w)", issuer, verr)
	case mode == agentprotocol.TrustPublic:
		return fmt.Errorf("Core's certificate, issued by %s, is not trusted by this system's certificate authorities. If Core uses a private authority again, pass its fingerprint with -ca-fingerprint or its file with -ca; if a proxy replaces Core's certificate, trust its authority (%w)", issuer, verr)
	default:
		return fmt.Errorf("Core's certificate, issued by %s, is trusted neither by the authority this agent pinned for Core nor by the system's. Check that the agent reaches Core and not a proxy that replaces its certificate, and the authority in Settings → HTTPS (%w)", issuer, verr)
	}
}

// reportTrustProblem tells Core, at most every trustProblemEvery, that the
// agent cannot verify its certificate although the system's authorities
// trust it. The request is signed, so Core knows which agent sent it, and
// goes over a connection verified against the system's authorities only;
// the answer is not read.
func (c *Client) reportTrustProblem(issuer string) {
	c.coreMu.Lock()
	due := time.Since(c.problemAt) > trustProblemEvery
	if due {
		c.problemAt = time.Now()
	}
	c.coreMu.Unlock()
	c.mu.RLock()
	enrolled := c.identity.ID != ""
	c.mu.RUnlock()
	if !due || !enrolled {
		return
	}
	c.reports.Add(1)
	go func() {
		defer c.reports.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		system := c.systemPool()
		client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: system, NextProtos: []string{"http/1.1", agentprotocol.ALPN}, GetClientCertificate: c.clientCertificate},
		}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		defer client.CloseIdleConnections()
		if err := c.postWith(ctx, client, "trust-problem", agentprotocol.TrustProblem{Issuer: issuer}); err != nil {
			slog.ErrorContext(ctx, "Could not tell Core that its certificate cannot be verified", "error", err)
		}
	}()
}

// asVerificationError finds a certificate verification failure in err.
func asVerificationError(err error) (*tls.CertificateVerificationError, bool) {
	var verr *tls.CertificateVerificationError
	if errors.As(err, &verr) {
		return verr, true
	}
	return nil, false
}
