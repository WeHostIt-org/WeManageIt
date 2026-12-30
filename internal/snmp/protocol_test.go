package snmp

import (
	"encoding/hex"
	"net"
	"strings"
	"testing"

	ber "github.com/go-asn1-ber/asn1-ber"
)

func TestSNMPKeyLocalisation(t *testing.T) {
	// RFC 3414 A.3.1 and A.3.2.
	engine, _ := hex.DecodeString("000000000000000000000002")
	for _, tt := range []struct{ proto, ku, kul string }{
		{"md5", "9faf3283884e92834ebc9847d8edd963", "526f5eed9fcce26f8964c2930787d82b"},
		{"sha", "9fb5cc0381497b3793528939ff788d5d79145211", "6695febc9288e36282235fc7151f128497b38f3f"},
	} {
		ku := snmpPasswordToKey(tt.proto, "maplesyrup")
		if hex.EncodeToString(ku) != tt.ku {
			t.Fatalf("%s password to key = %x, want %s", tt.proto, ku, tt.ku)
		}
		if kul := snmpLocalizeKey(tt.proto, ku, engine); hex.EncodeToString(kul) != tt.kul {
			t.Fatalf("%s localised key = %x, want %s", tt.proto, kul, tt.kul)
		}
	}
}

func snmpTestUint(tag ber.Tag, v uint64) *ber.Packet {
	p := ber.Encode(ber.ClassApplication, ber.TypePrimitive, tag, nil, "")
	b := []byte{0}
	for i := 7; i >= 0; i-- {
		if c := byte(v >> (8 * i)); c != 0 || len(b) > 1 {
			b = append(b, c)
		}
	}
	if len(b) > 1 && b[1]&0x80 == 0 {
		b = b[1:]
	}
	p.Data.Write(b)
	return p
}

// snmpTestAgent is a fake SNMP agent for v1, v2c and v3.
type snmpTestAgent struct {
	community string
	engineID  []byte
	users     map[string]*Config
	values    map[string]func() *ber.Packet
	// noAuth answers authenticated requests without authentication, as
	// a forger would.
	noAuth bool
	// maxRepeat answers tooBig above that many repetitions; stuck repeats
	// one value forever.
	maxRepeat int64
	stuck     bool
	keys      map[string]*snmpUser // localizing a key hashes a megabyte
}

func (a *snmpTestAgent) user(name string) *snmpUser {
	if a.users[name] == nil {
		return nil
	}
	if a.keys[name] == nil {
		if a.keys == nil {
			a.keys = map[string]*snmpUser{}
		}
		a.keys[name] = snmpNewUser(*a.users[name], a.engineID)
	}
	return a.keys[name]
}

// after is the first value after an OID, for GetNext and GetBulk.
func (a *snmpTestAgent) after(oid string) (string, bool) {
	best := ""
	for o := range a.values {
		if oidAfter(o, oid) && (best == "" || oidAfter(best, o)) {
			best = o
		}
	}
	return best, best != ""
}

func (a *snmpTestAgent) varbinds(pdu *snmpPDUData, v1 bool) (int64, []snmpVarbind) {
	missing := func(oid string, tag ber.Tag) snmpVarbind {
		return snmpVarbind{OID: oid, Value: ber.Encode(ber.ClassContext, ber.TypePrimitive, tag, nil, "")}
	}
	var out []snmpVarbind
	for _, vb := range pdu.Varbinds {
		if pdu.Tag == snmpGetRequest {
			switch f := a.values[vb.OID]; {
			case f != nil:
				out = append(out, snmpVarbind{OID: vb.OID, Value: f()})
			case v1:
				return noSuchName, pdu.Varbinds
			default:
				out = append(out, missing(vb.OID, 0))
			}
			continue
		}
		repeat := int64(1)
		if pdu.Tag == snmpGetBulkRequest {
			repeat = pdu.ErrIndex
			if a.maxRepeat > 0 && repeat > a.maxRepeat {
				return tooBig, nil
			}
		}
		oid := vb.OID
		for range repeat {
			next, ok := a.after(oid)
			if !ok {
				if v1 {
					return noSuchName, pdu.Varbinds
				}
				out = append(out, missing(oid, 2))
				break
			}
			if !a.stuck {
				oid = next
			}
			out = append(out, snmpVarbind{OID: next, Value: a.values[next]()})
		}
	}
	return 0, out
}

func (a *snmpTestAgent) report(msgID int64, oid string) []byte {
	m := &snmpV3Msg{MsgID: msgID, ContextEngineID: a.engineID, USM: snmpUSM{EngineID: a.engineID, Boots: 1, Time: 1000}}
	b, _ := snmpV3Encode(m, nil, snmpPDU(snmpReport, 0, 0, 0, []snmpVarbind{{OID: oid, Value: snmpTestUint(1, 1)}}))
	return b
}

func (a *snmpTestAgent) answer(t *testing.T, req []byte) []byte {
	p, err := ber.DecodePacketErr(req)
	if err != nil || len(p.Children) == 0 {
		t.Errorf("agent cannot decode %x", req)
		return nil
	}
	if v, _ := p.Children[0].Value.(int64); v < 3 {
		v, community, pdu, err := snmpParseCommunity(req)
		if err != nil || community != a.community {
			return nil
		}
		status, vbs := a.varbinds(pdu, v == 0)
		return snmpCommunityMsg(v, community, snmpPDU(snmpGetResponse, pdu.ReqID, status, 1, vbs))
	}
	var user *snmpUser
	m, pdu, err := snmpV3Decode(req, func(u *snmpUSM) *snmpUser {
		user = a.user(u.User)
		return user
	})
	switch {
	case m == nil:
		t.Errorf("agent cannot decode v3 %x: %v", req, err)
		return nil
	case len(m.USM.EngineID) == 0:
		return a.report(m.MsgID, "1.3.6.1.6.3.15.1.1.4.0")
	case a.users[m.USM.User] == nil:
		return a.report(m.MsgID, "1.3.6.1.6.3.15.1.1.3.0")
	case err != nil && strings.Contains(err.Error(), "authentication"):
		return a.report(m.MsgID, "1.3.6.1.6.3.15.1.1.5.0")
	case err != nil:
		return a.report(m.MsgID, "1.3.6.1.6.3.15.1.1.6.0")
	}
	if user == nil { // noAuthNoPriv: the decoder needed no keys
		user = a.user(m.USM.User)
	}
	status, vbs := a.varbinds(pdu, false)
	flags := m.Flags &^ snmpFlagReportable
	if a.noAuth {
		flags = 0
	}
	resp := &snmpV3Msg{MsgID: m.MsgID, Flags: flags, ContextEngineID: a.engineID,
		USM: snmpUSM{EngineID: a.engineID, Boots: 1, Time: 1000, User: user.Name}}
	b, err := snmpV3Encode(resp, user, snmpPDU(snmpGetResponse, pdu.ReqID, status, 0, vbs))
	if err != nil {
		t.Errorf("agent encode: %v", err)
	}
	return b
}

func snmpTestServer(t *testing.T, a *snmpTestAgent) int {
	t.Helper()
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
			if resp := a.answer(t, buf[:n]); resp != nil {
				pc.WriteTo(resp, addr)
			}
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}
