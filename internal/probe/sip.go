package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

func init() {
	Register("sip-options", checkSIP)
	RegisterValidator("sip-options", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if err := oneOf("SIP transport", s.SIPTransport, "udp", "tcp", "tls"); err != nil {
			return err
		}
		return validPort(s.Port)
	})
}

// checkSIP sends a SIP OPTIONS request and is up on a 2xx final response.
func checkSIP(ctx context.Context, s *Spec, env *Env) Result {
	transport := s.SIPTransport
	if transport == "" {
		transport = "udp"
	}
	defPort := 5060
	if transport == "tls" {
		defPort = 5061
	}
	addr := s.hostPort(defPort)
	network := "udp"
	if transport != "udp" {
		network = "tcp"
	}
	start := time.Now()
	conn, err := env.dial(ctx, s.network(network), addr)
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)

	var cert *Cert
	if transport == "tls" {
		tc, c, err := tlsClientHandshake(ctx, conn, s, env, strings.Trim(s.Hostname, "[]"))
		cert = c
		if err != nil {
			r := fail("TLS: %s", netErrText(err))
			r.Cert = cert
			return r
		}
		conn = tc
	}

	req, callID := sipOptions(addr, transport, conn.LocalAddr())
	if _, err := conn.Write(req); err != nil {
		return fail("sending OPTIONS: %s", netErrText(err))
	}
	var status string
	var code int
	if network == "udp" {
		status, code, err = sipReadUDP(conn, callID)
	} else {
		status, code, err = sipReadStream(bufio.NewReader(newReadCap(textReadMax).reader(conn)), callID)
	}
	if err != nil {
		r := fail("no SIP response: %s", netErrText(err))
		r.Cert = cert
		return r
	}
	r := fail("%s", status)
	if code >= 200 && code < 300 {
		r = ok("%s", status)
	}
	r.Cert = cert
	r.Latency = time.Since(start)
	return r
}

// sipOptions builds an OPTIONS request to addr and returns it with its
// Call-ID.
func sipOptions(addr, transport string, local net.Addr) ([]byte, string) {
	localHost, localPort := "0.0.0.0", "5060"
	if local != nil {
		if h, p, err := net.SplitHostPort(local.String()); err == nil {
			localHost, localPort = h, p
		}
	}
	lhp := net.JoinHostPort(localHost, localPort)
	branch := "z9hG4bK" + sipToken(8)
	tag := sipToken(6)
	callID := sipToken(12) + "@" + localHost
	uri := "sip:" + addr
	if transport != "udp" {
		uri += ";transport=" + transport
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "OPTIONS %s SIP/2.0\r\n", uri)
	fmt.Fprintf(&b, "Via: SIP/2.0/%s %s;branch=%s;rport\r\n", strings.ToUpper(transport), lhp, branch)
	b.WriteString("Max-Forwards: 70\r\n")
	fmt.Fprintf(&b, "From: <sip:wemanageit@%s>;tag=%s\r\n", lhp, tag)
	fmt.Fprintf(&b, "To: <%s>\r\n", uri)
	fmt.Fprintf(&b, "Call-ID: %s\r\n", callID)
	b.WriteString("CSeq: 1 OPTIONS\r\n")
	fmt.Fprintf(&b, "Contact: <sip:wemanageit@%s;transport=%s>\r\n", lhp, transport)
	b.WriteString("Accept: application/sdp\r\n")
	b.WriteString("User-Agent: WeManageIt\r\n")
	b.WriteString("Content-Length: 0\r\n\r\n")
	return b.Bytes(), callID
}

func sipToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// sipReadUDP reads datagrams until a final response for callID.
func sipReadUDP(conn net.Conn, callID string) (string, int, error) {
	buf := make([]byte, 65535)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return "", 0, err
		}
		status, code, err := sipReadStream(bufio.NewReader(bytes.NewReader(buf[:n])), callID)
		if err == nil {
			return status, code, nil
		}
	}
}

// sipReadStream reads responses until a final one for callID; provisional
// (1xx) responses and other calls' responses are skipped.
func sipReadStream(r *bufio.Reader, callID string) (string, int, error) {
	tp := textproto.NewReader(r)
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return "", 0, err
		}
		if line == "" {
			continue // keep-alive CRLFs
		}
		h, err := tp.ReadMIMEHeader()
		if err != nil && len(h) == 0 {
			return "", 0, err
		}
		if n, _ := strconv.Atoi(sipHeader(h, "Content-Length", "l")); n > 0 {
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return "", 0, err
			}
		}
		proto, rest, _ := strings.Cut(line, " ")
		if !strings.HasPrefix(proto, "SIP/") {
			continue // a request from the server, not a response
		}
		codeText, _, _ := strings.Cut(rest, " ")
		code, err := strconv.Atoi(codeText)
		if err != nil {
			return "", 0, fmt.Errorf("bad status line %q", line)
		}
		if got := sipHeader(h, "Call-ID", "i"); got != "" && got != callID {
			continue
		}
		if code < 200 {
			continue
		}
		return line, code, nil
	}
}

// sipHeader reads a header by its name or compact form.
func sipHeader(h textproto.MIMEHeader, name, compact string) string {
	if v := h.Get(name); v != "" {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(h.Get(compact))
}
