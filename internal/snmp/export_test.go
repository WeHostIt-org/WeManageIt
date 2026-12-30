package snmp

import ber "github.com/go-asn1-ber/asn1-ber"

// What the monitor's test (monitor_test.go) needs, which is outside this
// package because internal/probe imports it.
func NewTestAgent(community string, users map[string]*Config, noAuth bool, values map[string]func() *ber.Packet) *snmpTestAgent {
	return &snmpTestAgent{community: community, engineID: []byte{0x80, 0, 0x1f, 0x88, 0x80, 1, 2, 3, 4},
		users: users, noAuth: noAuth, values: values}
}

var (
	TestResend = &snmpResend
	TestServer = snmpTestServer
	TestInt    = snmpInt
	TestUint   = snmpTestUint
)
