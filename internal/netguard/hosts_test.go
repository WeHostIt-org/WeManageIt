package netguard

import "testing"

func TestHostAllowed(t *testing.T) {
	list := []string{"hooks.example.com", "*.example.org", "203.0.113.7"}
	for host, want := range map[string]bool{"hooks.example.com": true, "HOOKS.example.com.": true, "a.hooks.example.com": false, "example.com": false,
		"a.example.org": true, "a.b.example.org": true, "example.org": false, ".example.org": false, "badexample.org": false, "203.0.113.7": true, "203.0.113.70": false, "": false} {
		if HostAllowed(list, host) != want {
			t.Errorf("%q: want %v", host, want)
		}
	}
	if !HostAllowed(nil, "anything") {
		t.Error("an empty list refuses")
	}
}
