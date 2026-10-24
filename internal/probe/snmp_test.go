package probe

import (
	"encoding/hex"
	"net"
	"strings"
	"testing"
	"time"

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
	users     map[string]*SNMP
	values    map[string]func() *ber.Packet
	// noAuth answers authenticated requests without authentication, as
	// a forger would.
	noAuth bool
}

func (a *snmpTestAgent) varbinds(pdu *snmpPDUData, v1 bool) (int64, []snmpVarbind) {
	var out []snmpVarbind
	for _, vb := range pdu.Varbinds {
		f := a.values[vb.OID]
		if f == nil {
			if v1 {
				return 2, pdu.Varbinds // noSuchName
			}
			out = append(out, snmpVarbind{OID: vb.OID, Value: ber.Encode(ber.ClassContext, ber.TypePrimitive, 0, nil, "")})
			continue
		}
		out = append(out, snmpVarbind{OID: vb.OID, Value: f()})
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
		if c := a.users[u.User]; c != nil {
			user = snmpNewUser(c, a.engineID)
		}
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
		user = snmpNewUser(a.users[m.USM.User], a.engineID)
	}
	_, vbs := a.varbinds(pdu, false)
	flags := m.Flags &^ snmpFlagReportable
	if a.noAuth {
		flags = 0
	}
	resp := &snmpV3Msg{MsgID: m.MsgID, Flags: flags, ContextEngineID: a.engineID,
		USM: snmpUSM{EngineID: a.engineID, Boots: 1, Time: 1000, User: user.Name}}
	b, err := snmpV3Encode(resp, user, snmpPDU(snmpGetResponse, pdu.ReqID, 0, 0, vbs))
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

func TestSNMP(t *testing.T) {
	// The test agent answers one packet at a time and localizes v3 keys
	// (a megabyte of hashing) for each, which under -race on a busy runner
	// took longer than a 100ms resend: three tries ran out before the first
	// answer. Cases that get an answer return at once, so a longer resend
	// only bounds how long a lost answer is waited for; the wrong community
	// case, which never gets one, allows its three tries.
	old := snmpResend
	snmpResend = time.Second
	defer func() { snmpResend = old }()
	users := map[string]*SNMP{
		"plain":     {Username: "plain"},
		"md5":       {Username: "md5", AuthProtocol: "md5", AuthKey: "authpass1"},
		"sha":       {Username: "sha", AuthProtocol: "sha", AuthKey: "authpass1"},
		"sha256":    {Username: "sha256", AuthProtocol: "sha256", AuthKey: "authpass1"},
		"md5des":    {Username: "md5des", AuthProtocol: "md5", AuthKey: "authpass1", PrivProtocol: "des", PrivKey: "privpass1"},
		"shaaes":    {Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"},
		"sha256aes": {Username: "sha256aes", AuthProtocol: "sha256", AuthKey: "authpass1", PrivProtocol: "aes128", PrivKey: "privpass1"},
	}
	agent := &snmpTestAgent{community: "public", engineID: []byte{0x80, 0, 0x1f, 0x88, 0x80, 1, 2, 3, 4}, users: users,
		values: map[string]func() *ber.Packet{
			"1.3.6.1.4.1.1.0": func() *ber.Packet { return snmpInt(42) },
			"1.3.6.1.2.1.1.5.0": func() *ber.Packet {
				return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "router1", "")
			},
			"1.3.6.1.2.1.2.2.1.10.1": func() *ber.Packet { return snmpTestUint(1, 4294967295) },
			"1.3.6.1.2.1.1.3.0":      func() *ber.Packet { return snmpTestUint(3, 123456) },
			"1.3.6.1.2.1.1.2.0": func() *ber.Packet {
				return ber.NewOID(ber.ClassUniversal, ber.TypePrimitive, ber.TagObjectIdentifier, "1.3.6.1.4.1.8072.3.2.10", "")
			},
			"1.3.6.1.4.1.2.0": func() *ber.Packet {
				p := ber.Encode(ber.ClassApplication, ber.TypePrimitive, 0, nil, "")
				p.Data.Write([]byte{10, 1, 2, 3})
				return p
			},
		}}
	port := snmpTestServer(t, agent)

	const intOID = "1.3.6.1.4.1.1.0"
	tests := []struct {
		name    string
		snmp    SNMP
		op, exp string
		conds   []Condition
		timeout int
		up      bool
		message string
	}{
		{"v1 integer", SNMP{Version: "1", OID: intOID, Community: "public"}, "==", "42", nil, 0, true, "value 42"},
		{"v1 no such name", SNMP{Version: "1", OID: "1.3.6.1.9.9.0", Community: "public"}, "", "", nil, 0, false, "SNMP error noSuchName"},
		{"v2c string", SNMP{Version: "2c", OID: "1.3.6.1.2.1.1.5.0"}, "", "", []Condition{{Variable: "value", Operator: "starts_with", Value: "router"}}, 0, true, "value router1"},
		{"v2c string mismatch", SNMP{Version: "2c", OID: "1.3.6.1.2.1.1.5.0"}, "==", "switch", nil, 0, false, "value router1, expected == switch"},
		{"v2c counter", SNMP{Version: "2c", OID: "1.3.6.1.2.1.2.2.1.10.1"}, ">", "1000", nil, 0, true, "value 4294967295"},
		{"v2c timeticks", SNMP{Version: "2c", OID: "1.3.6.1.2.1.1.3.0"}, "", "", nil, 0, true, "value 123456"},
		{"v2c oid", SNMP{Version: "2c", OID: ".1.3.6.1.2.1.1.2.0"}, "", "", nil, 0, true, "value 1.3.6.1.4.1.8072.3.2.10"},
		{"v2c ip", SNMP{Version: "2c", OID: "1.3.6.1.4.1.2.0"}, "", "", nil, 0, true, "value 10.1.2.3"},
		{"v2c no such object", SNMP{Version: "2c", OID: "1.3.6.1.9.9.0"}, "", "", nil, 0, false, "no such object"},
		{"v2c wrong community", SNMP{Version: "2c", OID: intOID, Community: "private"}, "", "", nil, 4000, false, "no answer from SNMP agent"},
		{"v3 noAuthNoPriv", SNMP{Version: "3", OID: intOID, Username: "plain"}, "==", "42", nil, 0, true, "value 42"},
		{"v3 md5", SNMP{Version: "3", OID: intOID, Username: "md5", AuthProtocol: "md5", AuthKey: "authpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 sha", SNMP{Version: "3", OID: intOID, Username: "sha", AuthProtocol: "sha", AuthKey: "authpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 sha256", SNMP{Version: "3", OID: intOID, Username: "sha256", AuthProtocol: "sha256", AuthKey: "authpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 md5 des", SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "md5des", AuthProtocol: "md5", AuthKey: "authpass1", PrivProtocol: "des", PrivKey: "privpass1"}, "", "", nil, 0, true, "value router1"},
		{"v3 sha aes", SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"}, "", "", nil, 0, true, "value router1"},
		{"v3 sha256 aes", SNMP{Version: "3", OID: intOID, Username: "sha256aes", AuthProtocol: "sha256", AuthKey: "authpass1", PrivProtocol: "aes128", PrivKey: "privpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 wrong auth key", SNMP{Version: "3", OID: intOID, Username: "sha", AuthProtocol: "sha", AuthKey: "wrongpass"}, "", "", nil, 0, false, "wrong digest"},
		{"v3 wrong priv key", SNMP{Version: "3", OID: intOID, Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "wrongpass"}, "", "", nil, 0, false, "decryption error"},
		{"v3 unknown user", SNMP{Version: "3", OID: intOID, Username: "nobody"}, "", "", nil, 0, false, "unknown user name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.snmp
			s := &Spec{Type: "snmp", Hostname: "127.0.0.1", Port: port, SNMP: &c, JSONOperator: tt.op, ExpectedValue: tt.exp,
				Conditions: tt.conds, TimeoutMs: tt.timeout}
			r := netRun(t, s, nil)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, tt.up, tt.message)
			}
		})
	}
}

// TestSNMPv3Unauthenticated rejects an answer below the request's
// security level, which anyone on the path could forge.
func TestSNMPv3Unauthenticated(t *testing.T) {
	users := map[string]*SNMP{
		"sha":    {Username: "sha", AuthProtocol: "sha", AuthKey: "authpass1"},
		"shaaes": {Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"},
	}
	agent := &snmpTestAgent{engineID: []byte{0x80, 0, 0x1f, 0x88, 0x80, 9}, users: users, noAuth: true,
		values: map[string]func() *ber.Packet{"1.3.6.1.4.1.1.0": func() *ber.Packet { return snmpInt(42) }}}
	port := snmpTestServer(t, agent)
	for _, c := range users {
		c := *c
		c.Version, c.OID = "3", "1.3.6.1.4.1.1.0"
		s := &Spec{Type: "snmp", Hostname: "127.0.0.1", Port: port, SNMP: &c}
		r := netRun(t, s, nil)
		if r.Up || !strings.Contains(r.Message, "the agent answered without authentication") {
			t.Fatalf("%s: got up=%v %q, want an authentication failure", c.Username, r.Up, r.Message)
		}
	}
}

func TestSNMPValidate(t *testing.T) {
	for _, tt := range []struct {
		snmp *SNMP
		err  string
	}{
		{nil, "SNMP settings are required"},
		{&SNMP{Version: "2c", OID: "sysName"}, "not a numeric OID"},
		{&SNMP{Version: "4", OID: "1.3.6.1.2.1.1.5.0"}, "SNMP version"},
		{&SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0"}, "SNMPv3 username is required"},
		{&SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", AuthProtocol: "sha512"}, "auth protocol"},
		{&SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", PrivKey: "privpass1"}, "needs an auth key"},
		{&SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", AuthKey: "short"}, "at least 8"},
		{&SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", AuthKey: "authpass1", PrivKey: "privpass1", PrivProtocol: "des"}, ""},
		{&SNMP{Version: "1", OID: "1.3.6.1.2.1.1.5.0"}, ""},
	} {
		s := &Spec{Type: "snmp", Hostname: "h", SNMP: tt.snmp}
		err := Validate(s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.snmp, err, tt.err)
		}
	}
}
