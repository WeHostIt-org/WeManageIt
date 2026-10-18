package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

func init() {
	Register("port", checkPort)
	RegisterValidator("port", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if s.Port == 0 {
			return errors.New("port is required")
		}
		if err := validPort(s.Port); err != nil {
			return err
		}
		if a := strings.TrimSpace(s.ExpectedTLSAlert); a != "" && a != "none" {
			if _, ok := tlsAlertText[a]; !ok {
				return fmt.Errorf("expected TLS alert %q is not a TLS alert name like certificate_required", a)
			}
		}
		return nil
	})
}

// checkPort connects to a TCP port and, when asked, completes a TLS
// handshake or expects the server to refuse it with a given alert.
func checkPort(ctx context.Context, s *Spec, env *Env) Result {
	addr := s.hostPort(0)
	start := time.Now()
	conn, err := env.dial(ctx, s.network("tcp"), addr)
	if err != nil {
		return fail("%s", netErrText(err))
	}
	latency := time.Since(start)
	defer conn.Close()
	setConnDeadline(ctx, conn)

	alert := strings.TrimSpace(s.ExpectedTLSAlert)
	if alert == "none" {
		alert = ""
	}
	if !s.TLS && alert == "" {
		r := ok("connected")
		r.Latency = latency
		return r
	}

	name := strings.Trim(s.Hostname, "[]")
	tc, cert, herr := tlsClientHandshake(ctx, conn, s, env, name)
	if alert != "" && herr == nil {
		// TLS 1.3 servers reject a client certificate after the client's
		// handshake completed, so the alert arrives on the first read.
		wait := 2 * time.Second
		if d, ok := ctx.Deadline(); ok && time.Until(d) < wait {
			wait = time.Until(d)
		}
		tc.SetReadDeadline(time.Now().Add(wait))
		var b [1]byte
		if _, rerr := tc.Read(b[:]); rerr != nil && !isTimeout(rerr) && !errors.Is(rerr, os.ErrDeadlineExceeded) {
			herr = rerr
		}
	}
	var r Result
	switch {
	case alert != "" && herr == nil:
		r = fail("TLS handshake succeeded, expected alert %s", alert)
	case alert != "" && isTLSAlert(herr, alert):
		r = ok("TLS alert %s as expected", alert)
	case alert != "":
		r = fail("expected TLS alert %s, got: %s", alert, netErrText(herr))
	case herr != nil:
		r = fail("TLS: %s", netErrText(herr))
	default:
		r = ok("connected, TLS handshake done")
	}
	r.Cert = cert
	r.Latency = latency
	return r
}

// validPort checks an optional port number.
func validPort(p int) error {
	if p < 0 || p > 65535 {
		return fmt.Errorf("port %d is not between 1 and 65535", p)
	}
	return nil
}

// setConnDeadline bounds all I/O on conn by the context's deadline.
func setConnDeadline(ctx context.Context, conn net.Conn) {
	if d, ok := ctx.Deadline(); ok {
		conn.SetDeadline(d)
	}
	// Unblock I/O when the context is cancelled before its deadline.
	context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
}

// tlsClientHandshake runs a TLS client handshake over conn. The chain is
// verified separately so the Cert is reported even when it is invalid;
// an invalid chain fails the handshake unless the monitor ignores TLS
// errors.
func tlsClientHandshake(ctx context.Context, conn net.Conn, s *Spec, env *Env, name string) (*tls.Conn, *Cert, error) {
	cfg, err := s.tlsConfig(env, name)
	if err != nil {
		return nil, nil, err
	}
	raw := cfg.Clone()
	raw.InsecureSkipVerify = true
	tc := tls.Client(conn, raw)
	if err := tc.HandshakeContext(ctx); err != nil {
		return tc, nil, err
	}
	cs := tc.ConnectionState()
	cert := certOf(&cs, cfg, name)
	if cert != nil && !cert.Valid && !s.IgnoreTLS {
		return tc, cert, fmt.Errorf("certificate: %s", cert.Error)
	}
	return tc, cert, nil
}

// isTLSAlert says whether err is the named alert received from the peer.
func isTLSAlert(err error, name string) bool {
	text, ok := tlsAlertText[name]
	if !ok || err == nil {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "remote error" {
		return op.Err.Error() == "tls: "+text
	}
	return strings.Contains(err.Error(), "remote error: tls: "+text)
}

// tlsAlertText maps Kuma's alert names to crypto/tls's alert texts.
var tlsAlertText = map[string]string{
	"close_notify":                    "close notify",
	"unexpected_message":              "unexpected message",
	"bad_record_mac":                  "bad record MAC",
	"record_overflow":                 "record overflow",
	"handshake_failure":               "handshake failure",
	"bad_certificate":                 "bad certificate",
	"unsupported_certificate":         "unsupported certificate",
	"certificate_revoked":             "revoked certificate",
	"certificate_expired":             "expired certificate",
	"certificate_unknown":             "unknown certificate",
	"illegal_parameter":               "illegal parameter",
	"unknown_ca":                      "unknown certificate authority",
	"access_denied":                   "access denied",
	"decode_error":                    "error decoding message",
	"decrypt_error":                   "error decrypting message",
	"protocol_version":                "protocol version not supported",
	"insufficient_security":           "insufficient security level",
	"internal_error":                  "internal error",
	"inappropriate_fallback":          "inappropriate fallback",
	"user_canceled":                   "user canceled",
	"missing_extension":               "missing extension",
	"unsupported_extension":           "unsupported extension",
	"unrecognized_name":               "unrecognized name",
	"bad_certificate_status_response": "bad certificate status response",
	"unknown_psk_identity":            "unknown PSK identity",
	"certificate_required":            "certificate required",
	"no_application_protocol":         "no application protocol",
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Windows reports socket errors as WinSock codes, which syscall's POSIX
// errors do not match.
const (
	wsaConnReset   = syscall.Errno(10054)
	wsaConnRefused = syscall.Errno(10061)
	wsaHostUnreach = syscall.Errno(10065)
)

// isErrno says whether err is the POSIX error or its WinSock equivalent.
func isErrno(err error, posix, winsock syscall.Errno) bool {
	var errno syscall.Errno
	return errors.Is(err, posix) || (errors.As(err, &errno) && errno == winsock)
}

// netErrText shortens a network error for a monitor message.
func netErrText(err error) string {
	var dnsErr *net.DNSError
	switch {
	case err == nil:
		return ""
	case isErrno(err, syscall.ECONNREFUSED, wsaConnRefused):
		return "connection refused"
	case isErrno(err, syscall.ECONNRESET, wsaConnReset):
		return "connection reset"
	case isErrno(err, syscall.EHOSTUNREACH, wsaHostUnreach):
		return "host unreachable"
	case errors.Is(err, syscall.ENETUNREACH):
		return "network unreachable"
	case errors.As(err, &dnsErr):
		if dnsErr.IsNotFound {
			return fmt.Sprintf("cannot resolve %s: no such host", dnsErr.Name)
		}
		return fmt.Sprintf("cannot resolve %s: %s", dnsErr.Name, dnsErr.Err)
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		if op.Op == "remote error" {
			return "remote error: " + op.Err.Error()
		}
		return op.Err.Error()
	}
	return err.Error()
}
