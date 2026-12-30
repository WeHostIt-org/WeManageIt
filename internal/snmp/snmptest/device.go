// Package snmptest is a small SNMPv2c device for tests.
package snmptest

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	ber "github.com/go-asn1-ber/asn1-ber"
)

// Device answers on Address with Values: OIDs with an int64 or a string.
type Device struct {
	Address string

	mu        sync.Mutex
	community string
	values    map[string]any
	oids      []string
}

// Community changes the community it answers to.
func (d *Device) Community(c string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.community = c
}

// Start runs a device until the test ends.
func Start(t testing.TB, community string, values map[string]any) *Device {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	d := &Device{Address: pc.LocalAddr().String(), community: community, values: values}
	for o := range values {
		d.oids = append(d.oids, o)
	}
	slices.SortFunc(d.oids, func(a, b string) int { return slices.Compare(numbers(a), numbers(b)) })
	go func() {
		buf := make([]byte, 65535)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if out := d.answer(buf[:n]); out != nil {
				_, _ = pc.WriteTo(out, from)
			}
		}
	}()
	return d
}

func numbers(oid string) []int {
	out := []int{}
	for p := range strings.SplitSeq(oid, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

func integer(n int64) *ber.Packet {
	return ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, n, "")
}

func (d *Device) answer(req []byte) []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := ber.DecodePacketErr(req)
	if err != nil || len(p.Children) != 3 || p.Children[1].Data.String() != d.community {
		return nil
	}
	pdu := p.Children[2]
	repeat, _ := pdu.Children[2].Value.(int64)
	list := ber.NewSequence("")
	add := func(oid string, v *ber.Packet) {
		b := ber.NewSequence("")
		b.AppendChild(ber.NewOID(ber.ClassUniversal, ber.TypePrimitive, ber.TagObjectIdentifier, oid, ""))
		b.AppendChild(v)
		list.AppendChild(b)
	}
	value := func(oid string) *ber.Packet {
		if s, ok := d.values[oid].(string); ok {
			return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
		}
		n, _ := d.values[oid].(int64)
		return integer(n)
	}
	none := func(tag ber.Tag) *ber.Packet { return ber.Encode(ber.ClassContext, ber.TypePrimitive, tag, nil, "") }
	for _, vb := range pdu.Children[3].Children {
		oid, _ := vb.Children[0].Value.(string)
		if pdu.Tag == 0 { // get
			if _, ok := d.values[oid]; ok {
				add(oid, value(oid))
			} else {
				add(oid, none(0))
			}
			continue
		}
		at := slices.IndexFunc(d.oids, func(o string) bool { return slices.Compare(numbers(o), numbers(oid)) > 0 })
		for i := range max(repeat, 1) {
			if at < 0 || at+int(i) >= len(d.oids) {
				add(oid, none(2))
				break
			}
			o := d.oids[at+int(i)]
			add(o, value(o))
		}
	}
	res := ber.Encode(ber.ClassContext, ber.TypeConstructed, 2, nil, "")
	id, _ := pdu.Children[0].Value.(int64)
	for _, c := range []*ber.Packet{integer(id), integer(0), integer(0), list} {
		res.AppendChild(c)
	}
	m := ber.NewSequence("")
	m.AppendChild(integer(1))
	m.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, d.community, ""))
	m.AppendChild(res)
	return m.Bytes()
}

// Switch is a small switch's values: two ports, the second down.
func Switch() map[string]any {
	const sys, ifs, ifx = "1.3.6.1.2.1.1.", "1.3.6.1.2.1.2.2.1.", "1.3.6.1.2.1.31.1.1.1."
	return map[string]any{
		sys + "1.0": "Test Switch", sys + "3.0": int64(821407700), sys + "5.0": "core-switch", sys + "6.0": "Rack A",
		ifs + "2.1": "GigabitEthernet1/0/1", ifs + "2.2": "GigabitEthernet1/0/2", ifs + "7.1": int64(1), ifs + "7.2": int64(1), ifs + "8.1": int64(1), ifs + "8.2": int64(2),
		ifs + "14.1": int64(0), ifs + "14.2": int64(14),
		ifx + "1.1": "Gi1/0/1", ifx + "1.2": "Gi1/0/2", ifx + "6.1": int64(912004118220), ifx + "6.2": int64(5), ifx + "10.1": int64(388120554901), ifx + "10.2": int64(6),
		ifx + "15.1": int64(1000), ifx + "18.1": "Uplink",
	}
}
