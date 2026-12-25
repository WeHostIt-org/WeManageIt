package probe

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// listenBoth listens on one 127.0.0.1 port over UDP and TCP. A free port of
// one is not always free for the other, and systems hand out neighbours one
// after the other, so a run of ports taken over TCP refused every try that
// began with UDP. It begins with each in turn, and keeps the ports that did
// not work until it is done, so none is handed out twice.
func listenBoth(t *testing.T) (net.PacketConn, net.Listener) {
	t.Helper()
	var last error
	for i := range 200 {
		if i%2 == 0 {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			pc, err := net.ListenPacket("udp", ln.Addr().String())
			if err == nil {
				return pc, ln
			}
			last = err
			defer ln.Close()
			continue
		}
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", pc.LocalAddr().String())
		if err == nil {
			return pc, ln
		}
		last = err
		defer pc.Close()
	}
	t.Fatalf("no free port for UDP and TCP: %v", last)
	return nil, nil
}

// dnsTestServer serves DNS over UDP and TCP on one 127.0.0.1 port; answer
// returns the reply to a query.
func dnsTestServer(t *testing.T, answer func(q dnsmessage.Message, tcp bool) dnsmessage.Message) int {
	t.Helper()
	pc, ln := listenBoth(t)
	t.Cleanup(func() { pc.Close(); ln.Close() })
	reply := func(b []byte, tcp bool) []byte {
		var q dnsmessage.Message
		if err := q.Unpack(b); err != nil {
			return nil
		}
		r := answer(q, tcp)
		r.ID, r.Response, r.Questions = q.ID, true, q.Questions
		out, err := r.Pack()
		if err != nil {
			t.Errorf("packing reply: %v", err)
		}
		return out
	}
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if out := reply(buf[:n], false); out != nil {
				pc.WriteTo(out, addr)
			}
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var l [2]byte
				if _, err := io.ReadFull(c, l[:]); err != nil {
					return
				}
				b := make([]byte, binary.BigEndian.Uint16(l[:]))
				if _, err := io.ReadFull(c, b); err != nil {
					return
				}
				out := reply(b, true)
				c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(out))), out...))
			}()
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func dnsRR(name string, body dnsmessage.ResourceBody) dnsmessage.Resource {
	var typ dnsmessage.Type
	switch b := body.(type) {
	case *dnsmessage.AResource:
		typ = dnsmessage.TypeA
	case *dnsmessage.AAAAResource:
		typ = dnsmessage.TypeAAAA
	case *dnsmessage.CNAMEResource:
		typ = dnsmessage.TypeCNAME
	case *dnsmessage.MXResource:
		typ = dnsmessage.TypeMX
	case *dnsmessage.NSResource:
		typ = dnsmessage.TypeNS
	case *dnsmessage.PTRResource:
		typ = dnsmessage.TypePTR
	case *dnsmessage.SOAResource:
		typ = dnsmessage.TypeSOA
	case *dnsmessage.SRVResource:
		typ = dnsmessage.TypeSRV
	case *dnsmessage.TXTResource:
		typ = dnsmessage.TypeTXT
	case *dnsmessage.UnknownResource:
		typ = b.Type
	}
	return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET, TTL: 60}, Body: body}
}

func TestDNS(t *testing.T) {
	var tcpQueries atomic.Int32
	n := func(s string) dnsmessage.Name { return dnsmessage.MustNewName(s) }
	zone := map[string][]dnsmessage.Resource{
		"A example.com.": {
			dnsRR("example.com.", &dnsmessage.CNAMEResource{CNAME: n("web.example.com.")}),
			dnsRR("example.com.", &dnsmessage.AResource{A: [4]byte{93, 184, 216, 34}}),
			dnsRR("example.com.", &dnsmessage.AResource{A: [4]byte{10, 0, 0, 1}}),
		},
		"AAAA example.com.":          {dnsRR("example.com.", &dnsmessage.AAAAResource{AAAA: [16]byte{0x26, 0x06, 15: 1}})},
		"MX example.com.":            {dnsRR("example.com.", &dnsmessage.MXResource{Pref: 10, MX: n("mx.example.com.")})},
		"NS example.com.":            {dnsRR("example.com.", &dnsmessage.NSResource{NS: n("ns1.example.com.")})},
		"CNAME www.example.com.":     {dnsRR("www.example.com.", &dnsmessage.CNAMEResource{CNAME: n("example.com.")})},
		"TXT example.com.":           {dnsRR("example.com.", &dnsmessage.TXTResource{TXT: []string{"v=spf1 ", "-all"}})},
		"SRV _sip._udp.example.com.": {dnsRR("_sip._udp.example.com.", &dnsmessage.SRVResource{Priority: 10, Weight: 5, Port: 5060, Target: n("sip.example.com.")})},
		"SOA example.com.": {dnsRR("example.com.", &dnsmessage.SOAResource{NS: n("ns1.example.com."), MBox: n("hostmaster.example.com."),
			Serial: 2024, Refresh: 7200, Retry: 900, Expire: 1209600, MinTTL: 300})},
		"TYPE257 example.com.":      {dnsRR("example.com.", &dnsmessage.UnknownResource{Type: dnsTypeCAA, Data: append([]byte{0, 5}, "issueletsencrypt.org"...)})},
		"PTR 4.3.2.1.in-addr.arpa.": {dnsRR("4.3.2.1.in-addr.arpa.", &dnsmessage.PTRResource{PTR: n("host.example.com.")})},
		"A big.example.com.":        nil, // truncated over UDP
		"A empty.example.com.":      {},
	}
	for i := range 3 {
		zone["A big.example.com."] = append(zone["A big.example.com."], dnsRR("big.example.com.", &dnsmessage.AResource{A: [4]byte{192, 0, 2, byte(i + 1)}}))
	}
	port := dnsTestServer(t, func(q dnsmessage.Message, tcp bool) dnsmessage.Message {
		if tcp {
			tcpQueries.Add(1)
		}
		qq := q.Questions[0]
		key := strings.TrimPrefix(qq.Type.String(), "Type") + " " + qq.Name.String()
		if qq.Type == dnsTypeCAA {
			key = "TYPE257 " + qq.Name.String()
		}
		rrs, found := zone[key]
		if !found {
			return dnsmessage.Message{Header: dnsmessage.Header{RCode: dnsmessage.RCodeNameError}}
		}
		if strings.HasPrefix(key, "A big.") && !tcp {
			return dnsmessage.Message{Header: dnsmessage.Header{Truncated: true}}
		}
		return dnsmessage.Message{Answers: rrs}
	})

	tests := []struct {
		name, host, typ string
		conds           []Condition
		up              bool
		message         string
	}{
		{"A", "example.com", "", nil, true, "93.184.216.34, 10.0.0.1"},
		{"AAAA", "example.com", "AAAA", nil, true, "2606::1"},
		{"MX condition", "example.com", "MX", []Condition{{Variable: "record", Operator: "equals", Value: "mx.example.com"}}, true, "10 mx.example.com"},
		{"MX condition fails", "example.com", "MX", []Condition{{Variable: "record", Operator: "equals", Value: "other"}}, false, "conditions not met: 10 mx.example.com"},
		{"A any record", "example.com", "A", []Condition{{Variable: "record", Operator: "==", Value: "10.0.0.1"}}, true, "93.184.216.34, 10.0.0.1"},
		{"NS", "example.com", "NS", nil, true, "ns1.example.com"},
		{"CNAME", "www.example.com", "CNAME", nil, true, "example.com"},
		{"TXT", "example.com", "TXT", []Condition{{Variable: "record", Operator: "contains", Value: "spf1 -all"}}, true, "v=spf1 -all"},
		{"SRV", "_sip._udp.example.com", "SRV", nil, true, "10 5 5060 sip.example.com"},
		{"SOA", "example.com", "SOA", nil, true, "ns1.example.com hostmaster.example.com serial 2024"},
		{"CAA", "example.com", "CAA", nil, true, `0 issue "letsencrypt.org"`},
		{"PTR of IP", "1.2.3.4", "PTR", nil, true, "host.example.com"},
		{"truncated retries TCP", "big.example.com", "A", nil, true, "192.0.2.1, 192.0.2.2, 192.0.2.3"},
		{"NXDOMAIN", "missing.example.com", "A", nil, false, "NXDOMAIN"},
		{"empty", "empty.example.com", "A", nil, false, "no A records"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Spec{Type: "dns", Hostname: tt.host, DNSResolveType: tt.typ, DNSResolveServer: "127.0.0.1", Port: port, Conditions: tt.conds}
			r := netRun(t, s, nil)
			if r.Up != tt.up || !strings.HasPrefix(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.message)
			}
		})
	}
	if tcpQueries.Load() != 1 {
		t.Fatalf("%d queries over TCP, want 1 (the truncated one)", tcpQueries.Load())
	}
}

func TestDNSDefaultServer(t *testing.T) {
	old := resolvConf
	defer func() { resolvConf = old }()
	dir := t.TempDir()
	resolvConf = filepath.Join(dir, "resolv.conf")
	os.WriteFile(resolvConf, []byte("# comment\nsearch lan\nnameserver fe80::1%eth0\nnameserver 10.0.0.53\n"), 0o600)
	if got := dnsDefaultServer(); got != "fe80::1" {
		t.Fatalf("dnsDefaultServer() = %q, want fe80::1", got)
	}
	resolvConf = filepath.Join(dir, "missing")
	if got := dnsDefaultServer(); got != "1.1.1.1" {
		t.Fatalf("dnsDefaultServer() = %q, want 1.1.1.1", got)
	}
}

func TestDNSValidate(t *testing.T) {
	for _, tt := range []struct {
		spec Spec
		err  string
	}{
		{Spec{}, "hostname is required"},
		{Spec{Hostname: "example.com", DNSResolveType: "ANY"}, "record type"},
		{Spec{Hostname: "example.com", Port: -1}, "between 1 and 65535"},
		{Spec{Hostname: "example.com", DNSResolveType: "MX"}, ""},
	} {
		s := tt.spec
		s.Type = "dns"
		err := Validate(&s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.spec, err, tt.err)
		}
	}
}

func TestDNSReverseName(t *testing.T) {
	if got := dnsReverseName(net.ParseIP("2001:db8::1")); got != "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa." {
		t.Fatalf("dnsReverseName = %q", got)
	}
}
