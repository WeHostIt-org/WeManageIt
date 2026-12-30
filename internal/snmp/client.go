package snmp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
)

// More PDU tags, and v2's end of what a device shows.
const (
	snmpGetNextRequest = 1
	snmpGetBulkRequest = 5

	noSuchName = 2 // v1's error for an OID it does not have
	tooBig     = 1
)

// Config is how to sign in to a device.
type Config struct {
	Version   string `json:"version"`             // 1, 2c, 3
	Community string `json:"community,omitempty"` // secret
	// SNMPv3 user-based security.
	Username     string `json:"username,omitempty"`
	AuthProtocol string `json:"authProtocol,omitempty"` // md5, sha, sha256
	AuthKey      string `json:"authKey,omitempty"`      // secret
	PrivProtocol string `json:"privProtocol,omitempty"` // des, aes
	PrivKey      string `json:"privKey,omitempty"`      // secret
}

// Check validates a sign-in.
func (c Config) Check() error {
	if !slices.Contains([]string{"1", "2c", "3"}, c.Version) {
		return errors.New("SNMP version is 1, 2c or 3")
	}
	if c.Version != "3" {
		return nil
	}
	if strings.TrimSpace(c.Username) == "" {
		return errors.New("SNMPv3 username is required")
	}
	if !slices.Contains([]string{"", "md5", "sha", "sha256"}, c.AuthProtocol) {
		return errors.New("SNMPv3 auth protocol is md5, sha or sha256")
	}
	if !slices.Contains([]string{"", "des", "aes", "aes128"}, c.PrivProtocol) {
		return errors.New("SNMPv3 privacy protocol is des or aes")
	}
	if c.AuthKey != "" && len(c.AuthKey) < 8 {
		return errors.New("SNMPv3 auth key must be at least 8 characters")
	}
	if c.PrivKey != "" {
		if c.AuthKey == "" {
			return errors.New("SNMPv3 privacy needs an auth key too")
		}
		if len(c.PrivKey) < 8 {
			return errors.New("SNMPv3 privacy key must be at least 8 characters")
		}
	}
	return nil
}

// ValidOID reports whether an OID is numeric, such as 1.3.6.1.2.1.1.3.0.
func ValidOID(oid string) bool {
	parts := strings.Split(CleanOID(oid), ".")
	if len(parts) < 2 || len(parts) > 128 {
		return false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil || (i == 0 && n > 2) || (i == 1 && parts[0] != "2" && n > 39) {
			return false
		}
	}
	return true
}

// CleanOID drops the dot an OID may start with.
func CleanOID(oid string) string { return strings.TrimPrefix(strings.TrimSpace(oid), ".") }

// Var is a value a device answered with. Its Err says that it has none.
type Var struct {
	OID string
	Err error
	val *ber.Packet
}

// Text is the value as text: numbers in decimal, and bytes that are not
// printable in hex.
func (v Var) Text() (string, error) {
	if v.Err != nil {
		return "", v.Err
	}
	return snmpValue(v.val)
}

// Number is the value as a number; text that is one counts.
func (v Var) Number() (float64, bool) {
	s, err := v.Text()
	if err != nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// Int is the value as a whole number.
func (v Var) Int() (int64, bool) {
	s, err := v.Text()
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n, err == nil
}

// ErrStatus is an error a device answered with.
type ErrStatus int64

func (e ErrStatus) Error() string { return "SNMP error " + snmpErrorName(int64(e)) }

// Client reads one device over a UDP connection.
type Client struct {
	conn net.Conn
	c    Config
	// SNMPv3: the device's engine, once discovered, and the user's keys
	// for it.
	user        *snmpUser
	engineID    []byte
	boots, time int64
	at          time.Time
}

// New reads through conn, which the caller closes.
func New(conn net.Conn, c Config) *Client {
	if c.Community == "" {
		c.Community = "public"
	}
	return &Client{conn: conn, c: c}
}

// Get reads values. A value the device does not have comes back with an
// Err (version 1 answers with ErrStatus instead).
func (c *Client) Get(ctx context.Context, oids ...string) ([]Var, error) {
	vbs := make([]snmpVarbind, len(oids))
	for i, o := range oids {
		vbs[i].OID = CleanOID(o)
	}
	pdu, err := c.request(ctx, snmpGetRequest, 0, 0, vbs)
	if err != nil {
		return nil, err
	}
	if pdu.ErrStatus != 0 {
		return nil, ErrStatus(pdu.ErrStatus)
	}
	return vars(pdu), nil
}

func vars(pdu *snmpPDUData) []Var {
	out := make([]Var, len(pdu.Varbinds))
	for i, vb := range pdu.Varbinds {
		out[i] = Var{OID: vb.OID, val: vb.Value}
		if vb.Value != nil && vb.Value.ClassType == ber.ClassContext {
			_, out[i].Err = snmpValue(vb.Value)
		}
	}
	return out
}

// Walk reads every value below root, at most limit.
func (c *Client) Walk(ctx context.Context, root string, limit int) ([]Var, error) {
	root = CleanOID(root)
	out := []Var{}
	next, repeat := root, int64(25)
	for len(out) < limit {
		var pdu *snmpPDUData
		var err error
		if c.c.Version == "1" {
			pdu, err = c.request(ctx, snmpGetNextRequest, 0, 0, []snmpVarbind{{OID: next}})
		} else {
			pdu, err = c.request(ctx, snmpGetBulkRequest, 0, repeat, []snmpVarbind{{OID: next}})
		}
		if err != nil {
			return nil, err
		}
		switch {
		case pdu.ErrStatus == noSuchName && c.c.Version == "1":
			return out, nil // the end of what the device has
		case pdu.ErrStatus == tooBig && repeat > 1:
			repeat /= 2
			continue
		case pdu.ErrStatus != 0:
			return nil, ErrStatus(pdu.ErrStatus)
		case len(pdu.Varbinds) == 0:
			return out, nil
		}
		for _, v := range vars(pdu) {
			if v.Err != nil || !strings.HasPrefix(v.OID, root+".") {
				return out, nil
			}
			if !oidAfter(v.OID, next) {
				return nil, fmt.Errorf("the device repeats itself after %s", next)
			}
			next = v.OID
			if out = append(out, v); len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// oidAfter reports whether a comes after b, so that a walk ends.
func oidAfter(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.ParseUint(x[i], 10, 64)
		n, _ := strconv.ParseUint(y[i], 10, 64)
		if m != n {
			return m > n
		}
	}
	return len(x) > len(y)
}

// request sends a PDU and returns the answer to it. status and index are
// GetBulk's non-repeaters and repetitions.
func (c *Client) request(ctx context.Context, tag ber.Tag, status, index int64, vbs []snmpVarbind) (*snmpPDUData, error) {
	if c.c.Version == "3" {
		return c.requestV3(ctx, tag, status, index, vbs)
	}
	version := int64(1)
	if c.c.Version == "1" {
		version = 0
	}
	id := snmpRandID()
	req := snmpCommunityMsg(version, c.c.Community, snmpPDU(tag, id, status, index, vbs))
	var resp *snmpPDUData
	err := snmpExchange(ctx, c.conn, req, func(b []byte) bool {
		v, _, pdu, err := snmpParseCommunity(b)
		if err != nil || v != version || pdu.ReqID != id || pdu.Tag != snmpGetResponse {
			return false
		}
		resp = pdu
		return true
	})
	return resp, err
}

// discover asks the device for its engine: an unauthenticated request is
// answered with a Report carrying its engine ID, boots and time.
func (c *Client) discover(ctx context.Context) error {
	disc := &snmpV3Msg{MsgID: snmpRandID(), Flags: snmpFlagReportable}
	req, err := snmpV3Encode(disc, nil, snmpPDU(snmpGetRequest, snmpRandID(), 0, 0, nil))
	if err != nil {
		return err
	}
	var engine *snmpV3Msg
	err = snmpExchange(ctx, c.conn, req, func(b []byte) bool {
		m, pdu, err := snmpV3Decode(b, func(*snmpUSM) *snmpUser { return nil })
		if err != nil || m.MsgID != disc.MsgID || pdu.Tag != snmpReport {
			return false
		}
		engine = m
		return true
	})
	if err != nil {
		return fmt.Errorf("engine discovery: %w", err)
	}
	if len(engine.USM.EngineID) == 0 {
		return errors.New("SNMPv3 agent did not report its engine ID")
	}
	c.engineID, c.boots, c.time, c.at = engine.USM.EngineID, engine.USM.Boots, engine.USM.Time, time.Now()
	c.user = snmpNewUser(c.c, c.engineID)
	return nil
}

// requestV3 asks as the user, after discovering the device's engine.
func (c *Client) requestV3(ctx context.Context, tag ber.Tag, status, index int64, vbs []snmpVarbind) (*snmpPDUData, error) {
	if c.user == nil {
		if err := c.discover(ctx); err != nil {
			return nil, err
		}
	}
	u := c.user
	flags := byte(snmpFlagReportable)
	if u.Auth != "" {
		flags |= snmpFlagAuth
	}
	if u.Priv != "" {
		flags |= snmpFlagPriv
	}
	for attempt := 0; ; attempt++ {
		m := &snmpV3Msg{MsgID: snmpRandID(), Flags: flags, ContextEngineID: c.engineID,
			USM: snmpUSM{EngineID: c.engineID, Boots: c.boots, Time: c.time + int64(time.Since(c.at)/time.Second), User: u.Name}}
		id := snmpRandID()
		req, err := snmpV3Encode(m, u, snmpPDU(tag, id, status, index, vbs))
		if err != nil {
			return nil, err
		}
		var resp *snmpPDUData
		var respMsg *snmpV3Msg
		var decodeErr error
		err = snmpExchange(ctx, c.conn, req, func(b []byte) bool {
			rm, pdu, err := snmpV3Decode(b, func(*snmpUSM) *snmpUser { return u })
			if rm == nil || rm.MsgID != m.MsgID {
				return false
			}
			if err != nil {
				decodeErr = err
				return true
			}
			resp, respMsg = pdu, rm
			return true
		})
		if err != nil {
			return nil, err
		}
		if decodeErr != nil {
			return nil, decodeErr
		}
		if resp.Tag == snmpReport {
			if attempt == 0 && len(resp.Varbinds) > 0 && resp.Varbinds[0].OID == "1.3.6.1.6.3.15.1.1.2.0" {
				// Not in time window: retry once with the agent's clock.
				c.boots, c.time, c.at = respMsg.USM.Boots, respMsg.USM.Time, time.Now()
				continue
			}
			return nil, errors.New(snmpReportText(resp))
		}
		if resp.Tag != snmpGetResponse || resp.ReqID != id {
			return nil, errors.New("unexpected SNMPv3 answer")
		}
		// Reports may come unauthenticated, but the answer must be at the
		// request's security level, or anyone could forge it.
		if want := flags & (snmpFlagAuth | snmpFlagPriv); respMsg.Flags&want != want {
			return nil, errors.New("the agent answered without authentication")
		}
		return resp, nil
	}
}
