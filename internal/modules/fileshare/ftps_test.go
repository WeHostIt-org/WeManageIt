package fileshare

import "testing"

func TestFTPSOptions(t *testing.T) {
	ok := FileProtocolInput{Listen: ":2121", Options: ProtocolOptions{ImplicitListen: ":990", PassiveHost: "203.0.113.10"}}
	if err := checkFTPSOptions(&ok); err != nil || ok.Options.PassiveStart != ftpsPassiveStart || ok.Options.PassiveEnd != ftpsPassiveEnd {
		t.Fatalf("%v %+v", err, ok.Options)
	}
	for _, o := range []ProtocolOptions{
		{PassiveStart: 80, PassiveEnd: 90},
		{PassiveStart: 3000, PassiveEnd: 2000},
		{PassiveStart: 2000, PassiveEnd: 4000},
		{PassiveStart: 2100, PassiveEnd: 2200},
		{ImplicitListen: ":2121"},
		{ImplicitListen: "nope"},
		{PassiveHost: "2001:db8::1"},
		{PassiveHost: "files.example.com"},
	} {
		in := FileProtocolInput{Listen: ":2121", Options: o}
		if checkFTPSOptions(&in) == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}
