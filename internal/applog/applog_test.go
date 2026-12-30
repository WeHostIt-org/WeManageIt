package applog

import (
	"testing"
)

// TestTemplates reads a line of each product, in the layout its own
// documentation shows, as it arrives through a syslog collector.
func TestTemplates(t *testing.T) {
	for _, c := range []struct {
		name, template, line string
		want                 Record
		ok                   bool
	}{
		{"FortiGate deny", "fortigate", `<189>date=2026-12-28 time=10:00:00 devname="fw-1" devid="FG100" eventtime=1766934000000000000 tz="+0000" logid="0000000013" type="traffic" subtype="forward" level="notice" vd="root" srcip=203.0.113.7 srcport=51512 srcintf="wan1" dstip=192.0.2.10 dstport=22 proto=6 action="deny" policyid=0 policytype="policy" service="SSH"`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 22, Proto: "tcp", Action: "block", Raw: "deny", Rule: "0"}, true},
		{"FortiGate closed session", "fortigate", `type="traffic" srcip=192.0.2.10 dstip=203.0.113.9 dstport=443 proto=6 action="close" policyid=4 policyname="Out \"all\""`,
			Record{Source: "192.0.2.10", Destination: "203.0.113.9", Port: 443, Proto: "tcp", Action: "allow", Raw: "close", Rule: `Out "all"`}, true},
		{"FortiGate system event", "fortigate", `type="event" subtype="system" action="login" user="admin" srcip=192.0.2.4`, Record{Source: "192.0.2.4", Raw: "login"}, false},
		{"Sophos drop", "sophos", `device="SFW" date=2026-12-28 time=10:00:00 timezone="GMT" device_name="XG" log_type="Firewall" log_component="Invalid Traffic" log_subtype="Denied" status="Deny" priority=Information fw_rule_id=0 src_ip=2001:db8::7 dst_ip=2001:db8::10 protocol="UDP" src_port=4000 dst_port=53`,
			Record{Source: "2001:db8::7", Destination: "2001:db8::10", Port: 53, Proto: "udp", Action: "block", Raw: "Denied", Rule: "0"}, true},
		{"Palo Alto traffic", "paloalto", `<14>Dec 28 10:00:00 PA-1 1,2026/12/28 10:00:00,0011,TRAFFIC,drop,2561,2026/12/28 10:00:00,203.0.113.7,192.0.2.10,0.0.0.0,0.0.0.0,interzone-default,,,not-applicable,vsys1,untrust,trust,ethernet1/1,,Syslog,2026/12/28 10:00:00,0,1,51512,3389,0,0,0x0,tcp,deny,60,60,0,1`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 3389, Proto: "tcp", Action: "block", Raw: "deny", Rule: "interzone-default"}, true},
		{"Palo Alto threat", "paloalto", `1,2026/12/28 10:00:00,0011,THREAT,vulnerability,2561,2026/12/28 10:00:00,203.0.113.7,192.0.2.10,,,web in,,,web-browsing,vsys1,untrust,dmz,ethernet1/1,ethernet1/2,Syslog,,1,1,51512,80,0,0,0x0,tcp,reset-both,"a,b",Example Exploit(30001),any,high,client-to-server`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 80, Proto: "tcp", Action: "block", Raw: "reset-both", Rule: "Example Exploit(30001)"}, true},
		{"pf IPv4", "pf", `<134>Dec 28 10:00:00 opnsense filterlog[41]: 5,,,02f4bab031b57d1e30553ce08e0ec131,igb0,match,block,in,4,0x0,,64,0,0,DF,6,tcp,60,203.0.113.7,192.0.2.10,51512,22,0,S,123,,64240,,mss`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 22, Proto: "tcp", Action: "block", Raw: "block", Rule: "02f4bab031b57d1e30553ce08e0ec131"}, true},
		{"pf IPv6, program name taken away", "pf", `7,,,1000000105,em0,match,pass,in,6,0x00,0x00000,255,udp,17,60,2001:db8::7,2001:db8::10,5353,53,40`,
			Record{Source: "2001:db8::7", Destination: "2001:db8::10", Port: 53, Proto: "udp", Action: "allow", Raw: "pass", Rule: "1000000105"}, true},
		{"UFW", "netfilter", `Dec 28 10:00:00 gw kernel: [ 12.3] [UFW BLOCK] IN=eth0 OUT= MAC=00:11 SRC=203.0.113.7 DST=192.0.2.10 LEN=60 TOS=0x00 PREC=0x00 TTL=52 ID=1 DF PROTO=TCP SPT=1 DPT=23 WINDOW=1 RES=0x00 SYN URGP=0`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 23, Proto: "tcp", Action: "block", Raw: "block", Rule: "UFW BLOCK"}, true},
		{"UniFi", "netfilter", `USG kernel: [WAN_LOCAL-default-D]IN=eth0 OUT= SRC=203.0.113.7 DST=192.0.2.1 PROTO=UDP SPT=1 DPT=161`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.1", Port: 161, Proto: "udp", Action: "block", Raw: "block", Rule: "WAN_LOCAL-default-D"}, true},
		{"OpenWrt", "netfilter", `kern.warn kernel: [ 99.1] reject wan in: IN=wan OUT= SRC=203.0.113.7 DST=192.0.2.1 PROTO=TCP SPT=1 DPT=8080`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.1", Port: 8080, Proto: "tcp", Action: "block", Raw: "block", Rule: "reject wan in"}, true},
		{"CEF", "cef", `<13>Dec 28 10:00:00 host CEF:0|Vendor|Fire\|wall|1.0|100|Blocked connection|5|src=203.0.113.7 dst=192.0.2.10 dpt=445 proto=TCP act=Blocked cs1Label=Rule cs1=No SMB from outside msg=a\=b`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 445, Proto: "tcp", Action: "block", Raw: "Blocked", Rule: "No SMB from outside"}, true},
		{"JSON", "json", `{"source":{"ip":"203.0.113.7"},"destination":{"ip":"192.0.2.10","port":25},"network":{"transport":"tcp"},"event":{"action":"denied"},"rule":{"name":"smtp"}}`,
			Record{Source: "203.0.113.7", Destination: "192.0.2.10", Port: 25, Proto: "tcp", Action: "block", Raw: "denied", Rule: "smtp"}, true},
		{"not JSON", "json", `plain text`, Record{}, false},
		{"unknown word", "keyvalue", `src=203.0.113.7 action=quarantined`, Record{Source: "203.0.113.7", Raw: "quarantined"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tpl, ok := TemplateByID(c.template)
			if !ok {
				t.Fatal("no such template")
			}
			got, ok := Read(tpl.Layout, tpl.Mapping, c.line)
			if ok != c.ok || got != c.want {
				t.Errorf("got %+v %v\nwant %+v %v", got, ok, c.want, c.ok)
			}
		})
	}
	for _, tpl := range Templates {
		if err := tpl.Mapping.Check(); err != nil {
			t.Errorf("%s: %v", tpl.ID, err)
		}
	}
	// A word a mapping adds counts as told.
	if r, ok := Read(KeyValue, Mapping{Source: []string{"ip"}, Action: []string{"verdict"}, Blocked: []string{"Quarantined"}}, "ip=203.0.113.7 verdict=quarantined"); !ok || r.Action != "block" {
		t.Errorf("own word: %+v %v", r, ok)
	}
}

func FuzzRead(f *testing.F) {
	f.Add(`a=1 b="x\"y" CEF:0|a|b|c|d|e|f|src=1.2.3.4 act=deny`)
	f.Add(`filterlog: 5,,,1,igb0,match,block,in,4,0x0,,64,0,0,DF,6,tcp,60,1.2.3.4,5.6.7.8,1,2`)
	f.Add(`[X-D]IN= SRC=1.2.3.4`)
	f.Add(`1,2026/12/28 10:00:00,0,TRAFFIC,"`)
	f.Add(`{"a":[{"b":[1]}]}`)
	f.Fuzz(func(t *testing.T, line string) {
		for _, tpl := range Templates {
			r, ok := Read(tpl.Layout, tpl.Mapping, line)
			if ok && (r.Source == "" || r.Action != "block" && r.Action != "allow") {
				t.Fatalf("%s read %q as %+v", tpl.ID, line, r)
			}
		}
	})
}
