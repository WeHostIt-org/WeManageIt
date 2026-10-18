package probe

import (
	"bufio"
	"crypto/tls"
	"net"
	"strings"
	"testing"
)

// smtpTestServer is a fake mail server: implicit TLS when implicitTLS,
// offering STARTTLS when starttls, greeting with banner.
func smtpTestServer(t *testing.T, cert tls.Certificate, implicitTLS, starttls bool, banner string) int {
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}}
	return netTestListen(t, func(c net.Conn) {
		if implicitTLS {
			c = tls.Server(c, cfg)
		}
		rw := bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c))
		say := func(s string) { rw.WriteString(s + "\r\n"); rw.Flush() }
		say(banner)
		if !strings.HasPrefix(banner, "220") {
			return
		}
		secure := implicitTLS
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO "):
				if starttls && !secure {
					say("250-mx.test\r\n250-STARTTLS\r\n250 SIZE 1000")
				} else {
					say("250-mx.test\r\n250 SIZE 1000")
				}
			case cmd == "STARTTLS" && starttls && !secure:
				say("220 go ahead")
				tc := tls.Server(c, cfg)
				if tc.Handshake() != nil {
					return
				}
				c, secure = tc, true
				rw = bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c))
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("502 not implemented")
			}
		}
	})
}

func TestSMTP(t *testing.T) {
	cert, pool := netTestCert(t)
	tests := []struct {
		name     string
		port     int
		security string
		up       bool
		message  string
		cert     bool
	}{
		{"plain", smtpTestServer(t, cert, false, false, "220 mx.test ESMTP ready"), "", true, "220 mx.test ESMTP ready", false},
		{"starttls", smtpTestServer(t, cert, false, true, "220 mx.test ESMTP"), "starttls", true, "220 mx.test ESMTP", true},
		{"starttls missing", smtpTestServer(t, cert, false, false, "220 mx.test ESMTP"), "starttls", false, "server does not offer STARTTLS", false},
		{"implicit tls", smtpTestServer(t, cert, true, false, "220 mx.test ESMTP"), "tls", true, "220 mx.test ESMTP", true},
		{"rejected", smtpTestServer(t, cert, false, false, "554 no service"), "none", false, "banner: 554 no service", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Spec{Type: "smtp", Hostname: "127.0.0.1", Port: tt.port, SMTPSecurity: tt.security}
			r := netRun(t, s, &Env{Roots: pool})
			if r.Up != tt.up || r.Message != tt.message {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.message)
			}
			if (r.Cert != nil) != tt.cert || (r.Cert != nil && !r.Cert.Valid) {
				t.Fatalf("cert = %+v, want present=%v and valid", r.Cert, tt.cert)
			}
		})
	}
}

// TestSMTPEndlessBanner stops reading a server that streams without a
// newline.
func TestSMTPEndlessBanner(t *testing.T) {
	port := netTestListen(t, func(c net.Conn) {
		c.Write([]byte("220 "))
		chunk := []byte(strings.Repeat("x", 64<<10))
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	})
	r := netRun(t, &Spec{Type: "smtp", Hostname: "127.0.0.1", Port: port}, nil)
	if r.Up || r.Message != "banner: the server sent too much data" {
		t.Fatalf("got up=%v %q, want too much data", r.Up, r.Message)
	}
}

func TestSMTPValidate(t *testing.T) {
	s := &Spec{Type: "smtp", Hostname: "mx", SMTPSecurity: "ssl"}
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "SMTP security") {
		t.Fatalf("Validate = %v, want a security error", err)
	}
}
