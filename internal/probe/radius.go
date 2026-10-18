package probe

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// RADIUS packet codes and attributes (RFC 2865, RFC 3579).
const (
	radiusAccessRequest   = 1
	radiusAccessAccept    = 2
	radiusAccessReject    = 3
	radiusAccessChallenge = 11

	radiusAttrUserName         = 1
	radiusAttrUserPassword     = 2
	radiusAttrCalledStationID  = 30
	radiusAttrCallingStationID = 31
	radiusAttrNASIdentifier    = 32
	radiusAttrMessageAuth      = 80
	radiusAttrReplyMessage     = 18
)

// radiusResend is how long to wait for an answer before sending the
// request again.
var radiusResend = 3 * time.Second

func init() {
	Register("radius", checkRadius)
	RegisterValidator("radius", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if s.Radius == nil {
			return errors.New("RADIUS settings are required")
		}
		if err := need("RADIUS username", s.Radius.Username, "RADIUS shared secret", s.Radius.Secret); err != nil {
			return err
		}
		if len(s.Radius.Password) > 128 {
			return errors.New("RADIUS password is longer than 128 bytes")
		}
		return validPort(s.Port)
	})
}

// checkRadius sends an Access-Request with a PAP password.
//
// Mapping, as Kuma's: Access-Accept (and Access-Challenge, which also
// resolves Kuma's client) is up. Kuma's RADIUS client rejects on
// Access-Reject and Kuma reports the check down with "Access-Reject", so a
// rejected login is down here too, with a message saying the server did
// answer. A reply whose Response Authenticator does not verify (usually a
// wrong shared secret) and no reply at all are down.
func checkRadius(ctx context.Context, s *Spec, env *Env) Result {
	if s.Radius == nil {
		return fail("RADIUS settings are missing")
	}
	conn, err := env.dial(ctx, s.network("udp"), s.hostPort(1812))
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)

	pkt, err := radiusRequest(s.Radius)
	if err != nil {
		return fail("%v", err)
	}
	start := time.Now()
	buf := make([]byte, 4096)
	var lastErr error
	for try := 0; try < 3 && ctx.Err() == nil; try++ {
		if _, err := conn.Write(pkt); err != nil {
			return fail("%s", netErrText(err))
		}
		wait := time.Now().Add(radiusResend)
		if d, ok := ctx.Deadline(); ok && d.Before(wait) {
			wait = d
		}
		conn.SetReadDeadline(wait)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				lastErr = err
				break
			}
			resp := buf[:n]
			if n < 20 || resp[1] != pkt[1] {
				continue // not an answer to this request
			}
			if !radiusVerify(resp, pkt[4:20], s.Radius.Secret) {
				return fail("RADIUS answer does not verify: check the shared secret")
			}
			latency := time.Since(start)
			var r Result
			switch resp[0] {
			case radiusAccessAccept:
				r = ok("Access-Accept")
			case radiusAccessChallenge:
				r = ok("Access-Challenge")
			case radiusAccessReject:
				r = fail("Access-Reject: the server answered but rejected the login")
				if msg := radiusReplyMessage(resp); msg != "" {
					r.Message += " (" + msg + ")"
				}
			default:
				r = fail("unexpected RADIUS code %d", resp[0])
			}
			r.Latency = latency
			return r
		}
		if !isTimeout(lastErr) {
			break
		}
	}
	return fail("no answer from RADIUS server: %s", netErrText(lastErr))
}

// radiusRequest builds an Access-Request.
func radiusRequest(c *Radius) ([]byte, error) {
	var hdr [20]byte
	hdr[0] = radiusAccessRequest
	if _, err := rand.Read(hdr[1:20]); err != nil {
		return nil, err
	}
	auth := hdr[4:20]
	var attrs bytes.Buffer
	add := func(t byte, v []byte) {
		attrs.WriteByte(t)
		attrs.WriteByte(byte(len(v) + 2))
		attrs.Write(v)
	}
	// Message-Authenticator first (RFC 3579, BlastRADIUS hardening); it is
	// filled in once the packet is complete.
	add(radiusAttrMessageAuth, make([]byte, 16))
	if len(c.Username) > 253 {
		return nil, errors.New("RADIUS username is too long")
	}
	add(radiusAttrUserName, []byte(c.Username))
	add(radiusAttrUserPassword, radiusHidePassword(c.Password, c.Secret, auth))
	add(radiusAttrNASIdentifier, []byte("wemanageit"))
	if c.CalledStationID != "" {
		add(radiusAttrCalledStationID, []byte(c.CalledStationID))
	}
	if c.CallingStationID != "" {
		add(radiusAttrCallingStationID, []byte(c.CallingStationID))
	}
	pkt := append(hdr[:], attrs.Bytes()...)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(len(pkt)))
	mac := hmac.New(md5.New, []byte(c.Secret))
	mac.Write(pkt)
	copy(pkt[22:38], mac.Sum(nil))
	return pkt, nil
}

// radiusHidePassword hides a User-Password (RFC 2865 5.2).
func radiusHidePassword(password, secret string, auth []byte) []byte {
	p := []byte(password)
	if len(p) == 0 || len(p)%16 != 0 {
		p = append(p, make([]byte, 16-len(p)%16)...)
	}
	out := make([]byte, len(p))
	prev := auth
	for i := 0; i < len(p); i += 16 {
		h := md5.New()
		h.Write([]byte(secret))
		h.Write(prev)
		b := h.Sum(nil)
		for j := range 16 {
			out[i+j] = p[i+j] ^ b[j]
		}
		prev = out[i : i+16]
	}
	return out
}

// radiusVerify checks a reply's Response Authenticator, and its
// Message-Authenticator when present.
func radiusVerify(resp, reqAuth []byte, secret string) bool {
	l := int(binary.BigEndian.Uint16(resp[2:4]))
	if l < 20 || l > len(resp) {
		return false
	}
	resp = resp[:l]
	h := md5.New()
	h.Write(resp[:4])
	h.Write(reqAuth)
	h.Write(resp[20:])
	h.Write([]byte(secret))
	if !hmac.Equal(h.Sum(nil), resp[4:20]) {
		return false
	}
	for i := 20; i+2 <= l; {
		al := int(resp[i+1])
		if al < 2 || i+al > l {
			return false
		}
		if resp[i] == radiusAttrMessageAuth && al == 18 {
			c := bytes.Clone(resp)
			copy(c[4:20], reqAuth)
			clear(c[i+2 : i+18])
			mac := hmac.New(md5.New, []byte(secret))
			mac.Write(c)
			return hmac.Equal(mac.Sum(nil), resp[i+2:i+18])
		}
		i += al
	}
	return true
}

// radiusReplyMessage is a reply's Reply-Message, if any.
func radiusReplyMessage(resp []byte) string {
	l := min(int(binary.BigEndian.Uint16(resp[2:4])), len(resp))
	for i := 20; i+2 <= l; {
		al := int(resp[i+1])
		if al < 2 || i+al > l {
			return ""
		}
		if resp[i] == radiusAttrReplyMessage {
			return fmt.Sprintf("%.100s", resp[i+2:i+al])
		}
		i += al
	}
	return ""
}
