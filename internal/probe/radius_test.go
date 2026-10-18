package probe

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

// radiusTestServer accepts user/password with secret, and answers with
// answerSecret (a different one simulates a wrong shared secret). It
// checks the request's attributes and Message-Authenticator.
func radiusTestServer(t *testing.T, secret, answerSecret, user, password string, silent bool) int {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if silent {
				continue
			}
			req := bytes.Clone(buf[:n])
			if req[0] != radiusAccessRequest || int(binary.BigEndian.Uint16(req[2:])) != n {
				t.Errorf("bad request header %x", req[:4])
				continue
			}
			auth := req[4:20]
			attrs := map[byte][]byte{}
			for i := 20; i < n; i += int(req[i+1]) {
				attrs[req[i]] = req[i+2 : i+int(req[i+1])]
			}
			c := bytes.Clone(req)
			ma := bytes.Index(c, append([]byte{radiusAttrMessageAuth, 18}, attrs[radiusAttrMessageAuth]...))
			clear(c[ma+2 : ma+18])
			m := hmac.New(md5.New, []byte(secret))
			m.Write(c)
			if !hmac.Equal(m.Sum(nil), attrs[radiusAttrMessageAuth]) {
				t.Errorf("Message-Authenticator does not verify")
			}
			if string(attrs[radiusAttrNASIdentifier]) != "wemanageit" || string(attrs[radiusAttrCalledStationID]) != "called" {
				t.Errorf("attributes %q", attrs)
			}
			// Unhide the password: the hiding is its own inverse.
			hidden := attrs[radiusAttrUserPassword]
			plain := make([]byte, len(hidden))
			prev := auth
			for i := 0; i < len(hidden); i += 16 {
				h := md5.Sum(append([]byte(secret), prev...))
				for j := range 16 {
					plain[i+j] = hidden[i+j] ^ h[j]
				}
				prev = hidden[i : i+16]
			}
			code, reply := byte(radiusAccessAccept), []byte{}
			if string(attrs[radiusAttrUserName]) != user || string(bytes.TrimRight(plain, "\x00")) != password {
				code = radiusAccessReject
				reply = append([]byte{radiusAttrReplyMessage, 2 + 10}, "bad login!"...)
			}
			resp := append([]byte{code, req[1], 0, 0}, make([]byte, 16)...)
			resp = append(resp, reply...)
			binary.BigEndian.PutUint16(resp[2:], uint16(len(resp)))
			h := md5.New()
			h.Write(resp[:4])
			h.Write(auth)
			h.Write(resp[20:])
			h.Write([]byte(answerSecret))
			copy(resp[4:20], h.Sum(nil))
			pc.WriteTo(resp, addr)
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func TestRadius(t *testing.T) {
	long := strings.Repeat("p", 40) // more than one 16-byte block
	tests := []struct {
		name     string
		port     int
		password string
		timeout  int
		up       bool
		message  string
	}{
		{"accept", radiusTestServer(t, "s3cret", "s3cret", "alice", "pw", false), "pw", 0, true, "Access-Accept"},
		{"accept long password", radiusTestServer(t, "s3cret", "s3cret", "alice", long, false), long, 0, true, "Access-Accept"},
		{"reject", radiusTestServer(t, "s3cret", "s3cret", "alice", "pw", false), "wrong", 0, false, "Access-Reject: the server answered but rejected the login (bad login!)"},
		{"wrong secret", radiusTestServer(t, "s3cret", "other", "alice", "pw", false), "pw", 0, false, "check the shared secret"},
		{"no answer", radiusTestServer(t, "s3cret", "s3cret", "alice", "pw", true), "pw", 300, false, "no answer from RADIUS server"},
	}
	old := radiusResend
	radiusResend = 100 * time.Millisecond
	defer func() { radiusResend = old }()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Spec{Type: "radius", Hostname: "127.0.0.1", Port: tt.port, TimeoutMs: tt.timeout,
				Radius: &Radius{Username: "alice", Password: tt.password, Secret: "s3cret", CalledStationID: "called"}}
			r := netRun(t, s, nil)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, tt.up, tt.message)
			}
		})
	}
}

func TestRadiusValidate(t *testing.T) {
	for _, tt := range []struct {
		spec Spec
		err  string
	}{
		{Spec{Hostname: "h"}, "RADIUS settings are required"},
		{Spec{Hostname: "h", Radius: &Radius{Username: "u"}}, "shared secret is required"},
		{Spec{Hostname: "h", Radius: &Radius{Username: "u", Secret: "s"}}, ""},
	} {
		s := tt.spec
		s.Type = "radius"
		err := Validate(&s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.spec, err, tt.err)
		}
	}
}
