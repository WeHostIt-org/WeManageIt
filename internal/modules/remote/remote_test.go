package remote

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCheckHost: a host is a DNS name or an address, never a URL, user,
// port, option or shell syntax, and never loopback, link-local, multicast
// or cloud metadata.
func TestCheckHost(t *testing.T) {
	for in, want := range map[string]string{
		"Web-01.Example.COM": "web-01.example.com", "10.0.0.5": "10.0.0.5", "db.internal.": "db.internal",
		"2001:db8::10": "2001:db8::10", "[2001:db8::10]": "2001:db8::10", "192.168.1.20": "192.168.1.20", "bastion": "bastion",
	} {
		if got, err := CheckHost(in); err != nil || got != want {
			t.Errorf("CheckHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "localhost", "a.localhost", "127.0.0.1", "::1", "0.0.0.0", "169.254.169.254", "fd00:ec2::254", "100.100.100.200",
		"fe80::1", "fe80::1%eth0", "224.0.0.5", "::ffff:127.0.0.1", "64:ff9b::a9fe:a9fe", "::10.0.0.5", "::7f00:1", "::ffff:0:a00:5", "168.63.129.16",
		"-oProxyCommand=sh", "host;reboot", "host name", "user@host", "host:22", "ssh://host", "host/path", "$(id)", "`id`",
		"host\nrm", "ho'st", strings.Repeat("a", 254), "-host", "host-",
	} {
		if got, err := CheckHost(bad); err == nil {
			t.Errorf("CheckHost(%q) accepted as %q", bad, got)
		}
	}
}

// TestCleanText refuses control and format characters (which could hide
// or reorder what a person reads) and long names.
func TestCleanText(t *testing.T) {
	if s, ok := cleanText("  Web bastion  ", 80); !ok || s != "Web bastion" {
		t.Fatalf("cleanText = %q, %v", s, ok)
	}
	for _, bad := range []string{"a\x00b", "a\nb", "a‮b", "a​b", strings.Repeat("x", 81)} {
		if _, ok := cleanText(bad, 80); ok {
			t.Errorf("cleanText(%q) accepted", bad)
		}
	}
	if _, err := cleanTags([]string{"a,b"}); err == nil {
		t.Fatal("tag with a comma accepted")
	}
	tags, err := cleanTags([]string{" prod ", "prod", "", "eu"})
	if err != nil || len(tags) != 2 {
		t.Fatalf("cleanTags = %v, %v", tags, err)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = strings.Repeat("t", i+1)
	}
	if _, err = cleanTags(many); err == nil {
		t.Fatal("21 tags accepted")
	}
}

// TestGranted: Connect access on a connection, its folder or any folder
// above it covers it; the Servers folder covers servers' connections.
func TestGranted(t *testing.T) {
	folders := map[string]Folder{"a": {ID: "a"}, "b": {ID: "b", ParentID: "a"}, "c": {ID: "c", ParentID: "b"}, "x": {ID: "x"}}
	in := Connection{ID: "c1", FolderID: "c"}
	srv := Connection{ID: "server:e1", FolderID: ServersFolder}
	cases := []struct {
		grants map[string]bool
		c      Connection
		want   bool
	}{
		{map[string]bool{"connection:c1": true}, in, true},
		{map[string]bool{"folder:a": true}, in, true},
		{map[string]bool{"folder:c": true}, in, true},
		{map[string]bool{"folder:x": true}, in, false},
		{map[string]bool{"connection:c2": true}, in, false},
		{map[string]bool{}, in, false},
		{map[string]bool{"folder:servers": true}, srv, true},
		{map[string]bool{"folder:a": true}, srv, false},
		{map[string]bool{"connection:server:e1": true}, srv, true},
		{map[string]bool{"folder:servers": true}, in, false},
	}
	for i, c := range cases {
		if got := granted(c.grants, folders, c.c); got != c.want {
			t.Errorf("case %d: granted = %v, want %v", i, got, c.want)
		}
	}
	// A loop in the database does not hang.
	loop := map[string]Folder{"p": {ID: "p", ParentID: "q"}, "q": {ID: "q", ParentID: "p"}}
	if granted(map[string]bool{}, loop, Connection{ID: "z", FolderID: "p"}) {
		t.Fatal("loop granted")
	}
}

// TestNoSecretsInCatalogue: a catalogue entry names its Credential and
// nothing else of it.
func TestNoSecretsInCatalogue(t *testing.T) {
	b, _ := json.Marshal(Connection{})
	var fields map[string]any
	_ = json.Unmarshal(b, &fields)
	for name := range fields {
		for _, secret := range []string{"password", "privatekey", "passphrase", "secret", "token", "key"} {
			if strings.Contains(strings.ToLower(name), secret) {
				t.Errorf("Connection has a field %q", name)
			}
		}
	}
}
