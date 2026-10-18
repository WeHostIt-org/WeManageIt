package probe

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"testing"
)

// sipTestReply checks an OPTIONS request and answers 100 Trying then
// final.
func sipTestReply(t *testing.T, req []byte, final string) []byte {
	tp := textproto.NewReader(bufio.NewReader(bytes.NewReader(req)))
	line, _ := tp.ReadLine()
	h, _ := tp.ReadMIMEHeader()
	via := h.Get("Via")
	switch {
	case !strings.HasPrefix(line, "OPTIONS sip:127.0.0.1:") || !strings.HasSuffix(line, " SIP/2.0"):
		t.Errorf("request line %q", line)
	case !strings.Contains(via, ";branch=z9hG4bK"):
		t.Errorf("Via %q has no RFC 3261 branch", via)
	case !strings.Contains(h.Get("From"), ";tag="):
		t.Errorf("From %q has no tag", h.Get("From"))
	case h.Get("Call-Id") == "" || h.Get("Cseq") != "1 OPTIONS" || h.Get("Max-Forwards") != "70" || h.Get("Content-Length") != "0":
		t.Errorf("headers %v", h)
	}
	common := fmt.Sprintf("Via: %s\r\nFrom: %s\r\nTo: %s;tag=srv\r\nCall-ID: %s\r\nCSeq: 1 OPTIONS\r\nContent-Length: 0\r\n\r\n",
		via, h.Get("From"), h.Get("To"), h.Get("Call-Id"))
	other := strings.Replace(common, h.Get("Call-Id"), "other-call", 1)
	return []byte("SIP/2.0 100 Trying\r\n" + common + "SIP/2.0 200 OK\r\n" + other + "SIP/2.0 " + final + "\r\n" + common)
}

func TestSIP(t *testing.T) {
	cert, pool := netTestCert(t)
	udp := func(final string) int {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pc.Close() })
		go func() {
			buf := make([]byte, 65535)
			for {
				n, addr, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				// One datagram per message, as SIP over UDP sends them.
				resp := sipTestReply(t, buf[:n], final)
				for _, m := range bytes.SplitAfter(resp, []byte("\r\n\r\n")) {
					if len(m) > 0 {
						pc.WriteTo(m, addr)
					}
				}
			}
		}()
		return pc.LocalAddr().(*net.UDPAddr).Port
	}
	stream := func(useTLS bool, final string) int {
		return netTestListen(t, func(c net.Conn) {
			if useTLS {
				c = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
			}
			r := bufio.NewReader(c)
			var req bytes.Buffer
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				req.WriteString(l)
				if l == "\r\n" {
					break
				}
			}
			c.Write(sipTestReply(t, req.Bytes(), final))
		})
	}
	tests := []struct {
		name      string
		transport string
		port      int
		up        bool
		message   string
	}{
		{"udp", "", udp("200 OK"), true, "SIP/2.0 200 OK"},
		{"udp 404", "udp", udp("404 Not Found"), false, "SIP/2.0 404 Not Found"},
		{"tcp", "tcp", stream(false, "200 OK"), true, "SIP/2.0 200 OK"},
		{"tls", "tls", stream(true, "202 Accepted"), true, "SIP/2.0 202 Accepted"},
		{"tcp 503", "tcp", stream(false, "503 Service Unavailable"), false, "SIP/2.0 503 Service Unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Spec{Type: "sip-options", Hostname: "127.0.0.1", Port: tt.port, SIPTransport: tt.transport}
			r := netRun(t, s, &Env{Roots: pool})
			if r.Up != tt.up || r.Message != tt.message {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.message)
			}
			if (r.Cert != nil) != (tt.transport == "tls") {
				t.Fatalf("cert = %+v", r.Cert)
			}
		})
	}
}

// TestSIPEndlessStream stops reading a server that streams without a
// newline.
func TestSIPEndlessStream(t *testing.T) {
	port := netTestListen(t, func(c net.Conn) {
		chunk := []byte(strings.Repeat("x", 64<<10))
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	})
	r := netRun(t, &Spec{Type: "sip-options", Hostname: "127.0.0.1", Port: port, SIPTransport: "tcp"}, nil)
	if r.Up || !strings.Contains(r.Message, "too much data") {
		t.Fatalf("got up=%v %q, want too much data", r.Up, r.Message)
	}
}

func TestSIPValidate(t *testing.T) {
	s := &Spec{Type: "sip-options", Hostname: "pbx", SIPTransport: "sctp"}
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "SIP transport") {
		t.Fatalf("Validate = %v, want a transport error", err)
	}
}
