package snmp_test

import (
	"context"
	"strings"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"

	"wemanageit/internal/probe"
	"wemanageit/internal/snmp"
)

// run is a Status monitor's check (internal/probe).
func run(t *testing.T, s *probe.Spec) probe.Result {
	t.Helper()
	if s.TimeoutMs == 0 {
		s.TimeoutMs = 5000
	}
	if err := probe.Validate(s); err != nil {
		t.Fatalf("Validate(%+v): %v", s, err)
	}
	return probe.Run(context.Background(), s, nil)
}

func TestSNMP(t *testing.T) {
	// The test agent answers one packet at a time and localizes v3 keys
	// (a megabyte of hashing) for each, which under -race on a busy runner
	// took longer than a 100ms resend: three tries ran out before the first
	// answer. Cases that get an answer return at once, so a longer resend
	// only bounds how long a lost answer is waited for; the wrong community
	// case, which never gets one, allows its three tries.
	old := *snmp.TestResend
	*snmp.TestResend = time.Second
	defer func() { *snmp.TestResend = old }()
	users := map[string]*snmp.Config{
		"plain":     {Username: "plain"},
		"md5":       {Username: "md5", AuthProtocol: "md5", AuthKey: "authpass1"},
		"sha":       {Username: "sha", AuthProtocol: "sha", AuthKey: "authpass1"},
		"sha256":    {Username: "sha256", AuthProtocol: "sha256", AuthKey: "authpass1"},
		"md5des":    {Username: "md5des", AuthProtocol: "md5", AuthKey: "authpass1", PrivProtocol: "des", PrivKey: "privpass1"},
		"shaaes":    {Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"},
		"sha256aes": {Username: "sha256aes", AuthProtocol: "sha256", AuthKey: "authpass1", PrivProtocol: "aes128", PrivKey: "privpass1"},
	}
	agent := snmp.NewTestAgent("public", users, false, map[string]func() *ber.Packet{
		"1.3.6.1.4.1.1.0": func() *ber.Packet { return snmp.TestInt(42) },
		"1.3.6.1.2.1.1.5.0": func() *ber.Packet {
			return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "router1", "")
		},
		"1.3.6.1.2.1.2.2.1.10.1": func() *ber.Packet { return snmp.TestUint(1, 4294967295) },
		"1.3.6.1.2.1.1.3.0":      func() *ber.Packet { return snmp.TestUint(3, 123456) },
		"1.3.6.1.2.1.1.2.0": func() *ber.Packet {
			return ber.NewOID(ber.ClassUniversal, ber.TypePrimitive, ber.TagObjectIdentifier, "1.3.6.1.4.1.8072.3.2.10", "")
		},
		"1.3.6.1.4.1.2.0": func() *ber.Packet {
			p := ber.Encode(ber.ClassApplication, ber.TypePrimitive, 0, nil, "")
			p.Data.Write([]byte{10, 1, 2, 3})
			return p
		},
	})
	port := snmp.TestServer(t, agent)

	const intOID = "1.3.6.1.4.1.1.0"
	tests := []struct {
		name    string
		snmp    probe.SNMP
		op, exp string
		conds   []probe.Condition
		timeout int
		up      bool
		message string
	}{
		{"v1 integer", probe.SNMP{Version: "1", OID: intOID, Community: "public"}, "==", "42", nil, 0, true, "value 42"},
		{"v1 no such name", probe.SNMP{Version: "1", OID: "1.3.6.1.9.9.0", Community: "public"}, "", "", nil, 0, false, "SNMP error noSuchName"},
		{"v2c string", probe.SNMP{Version: "2c", OID: "1.3.6.1.2.1.1.5.0"}, "", "", []probe.Condition{{Variable: "value", Operator: "starts_with", Value: "router"}}, 0, true, "value router1"},
		{"v2c string mismatch", probe.SNMP{Version: "2c", OID: "1.3.6.1.2.1.1.5.0"}, "==", "switch", nil, 0, false, "value router1, expected == switch"},
		{"v2c counter", probe.SNMP{Version: "2c", OID: "1.3.6.1.2.1.2.2.1.10.1"}, ">", "1000", nil, 0, true, "value 4294967295"},
		{"v2c timeticks", probe.SNMP{Version: "2c", OID: "1.3.6.1.2.1.1.3.0"}, "", "", nil, 0, true, "value 123456"},
		{"v2c oid", probe.SNMP{Version: "2c", OID: ".1.3.6.1.2.1.1.2.0"}, "", "", nil, 0, true, "value 1.3.6.1.4.1.8072.3.2.10"},
		{"v2c ip", probe.SNMP{Version: "2c", OID: "1.3.6.1.4.1.2.0"}, "", "", nil, 0, true, "value 10.1.2.3"},
		{"v2c no such object", probe.SNMP{Version: "2c", OID: "1.3.6.1.9.9.0"}, "", "", nil, 0, false, "no such object"},
		{"v2c wrong community", probe.SNMP{Version: "2c", OID: intOID, Community: "private"}, "", "", nil, 4000, false, "no answer from SNMP agent"},
		{"v3 noAuthNoPriv", probe.SNMP{Version: "3", OID: intOID, Username: "plain"}, "==", "42", nil, 0, true, "value 42"},
		{"v3 md5", probe.SNMP{Version: "3", OID: intOID, Username: "md5", AuthProtocol: "md5", AuthKey: "authpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 sha", probe.SNMP{Version: "3", OID: intOID, Username: "sha", AuthProtocol: "sha", AuthKey: "authpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 sha256", probe.SNMP{Version: "3", OID: intOID, Username: "sha256", AuthProtocol: "sha256", AuthKey: "authpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 md5 des", probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "md5des", AuthProtocol: "md5", AuthKey: "authpass1", PrivProtocol: "des", PrivKey: "privpass1"}, "", "", nil, 0, true, "value router1"},
		{"v3 sha aes", probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"}, "", "", nil, 0, true, "value router1"},
		{"v3 sha256 aes", probe.SNMP{Version: "3", OID: intOID, Username: "sha256aes", AuthProtocol: "sha256", AuthKey: "authpass1", PrivProtocol: "aes128", PrivKey: "privpass1"}, "", "", nil, 0, true, "value 42"},
		{"v3 wrong auth key", probe.SNMP{Version: "3", OID: intOID, Username: "sha", AuthProtocol: "sha", AuthKey: "wrongpass"}, "", "", nil, 0, false, "wrong digest"},
		{"v3 wrong priv key", probe.SNMP{Version: "3", OID: intOID, Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "wrongpass"}, "", "", nil, 0, false, "decryption error"},
		{"v3 unknown user", probe.SNMP{Version: "3", OID: intOID, Username: "nobody"}, "", "", nil, 0, false, "unknown user name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.snmp
			s := &probe.Spec{Type: "snmp", Hostname: "127.0.0.1", Port: port, SNMP: &c, JSONOperator: tt.op, ExpectedValue: tt.exp,
				Conditions: tt.conds, TimeoutMs: tt.timeout}
			r := run(t, s)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, tt.up, tt.message)
			}
		})
	}
}

// TestSNMPv3Unauthenticated rejects an answer below the request's
// security level, which anyone on the path could forge.
func TestSNMPv3Unauthenticated(t *testing.T) {
	users := map[string]*snmp.Config{
		"sha":    {Username: "sha", AuthProtocol: "sha", AuthKey: "authpass1"},
		"shaaes": {Username: "shaaes", AuthProtocol: "sha", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"},
	}
	agent := snmp.NewTestAgent("", users, true, map[string]func() *ber.Packet{"1.3.6.1.4.1.1.0": func() *ber.Packet { return snmp.TestInt(42) }})
	port := snmp.TestServer(t, agent)
	for _, c := range users {
		c := probe.SNMP{Version: "3", OID: "1.3.6.1.4.1.1.0", Username: c.Username,
			AuthProtocol: c.AuthProtocol, AuthKey: c.AuthKey, PrivProtocol: c.PrivProtocol, PrivKey: c.PrivKey}
		s := &probe.Spec{Type: "snmp", Hostname: "127.0.0.1", Port: port, SNMP: &c}
		r := run(t, s)
		if r.Up || !strings.Contains(r.Message, "the agent answered without authentication") {
			t.Fatalf("%s: got up=%v %q, want an authentication failure", c.Username, r.Up, r.Message)
		}
	}
}

func TestSNMPValidate(t *testing.T) {
	for _, tt := range []struct {
		snmp *probe.SNMP
		err  string
	}{
		{nil, "SNMP settings are required"},
		{&probe.SNMP{Version: "2c", OID: "sysName"}, "not a numeric OID"},
		{&probe.SNMP{Version: "4", OID: "1.3.6.1.2.1.1.5.0"}, "SNMP version"},
		{&probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0"}, "SNMPv3 username is required"},
		{&probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", AuthProtocol: "sha512"}, "auth protocol"},
		{&probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", PrivKey: "privpass1"}, "needs an auth key"},
		{&probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", AuthKey: "short"}, "at least 8"},
		{&probe.SNMP{Version: "3", OID: "1.3.6.1.2.1.1.5.0", Username: "u", AuthKey: "authpass1", PrivKey: "privpass1", PrivProtocol: "des"}, ""},
		{&probe.SNMP{Version: "1", OID: "1.3.6.1.2.1.1.5.0"}, ""},
	} {
		s := &probe.Spec{Type: "snmp", Hostname: "h", SNMP: tt.snmp}
		err := probe.Validate(s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.snmp, err, tt.err)
		}
	}
}
