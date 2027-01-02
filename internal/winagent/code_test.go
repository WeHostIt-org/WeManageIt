package winagent

import (
	"io"
	"strings"
	"testing"
)

func TestCode(t *testing.T) {
	code := Code{Core: "https://core.example.org", Key: "secret", Anchor: "ab12", Options: []string{"--name", "Kiosk 1", "--uptime"}}.String()
	// Copying can break it into lines.
	o, err := Parse([]string{"--if-needed", "--code= " + code[:20] + "\r\n " + code[20:] + " "}, io.Discard)
	if err != nil || o.Core != "https://core.example.org" || o.Key != "secret" || o.Anchor != "ab12" || o.Name != "Kiosk 1" || o.set["uptime"] == "" || !o.Quiet {
		t.Fatal(o, err)
	}
	if o, err := Parse([]string{"--if-needed", "--code="}, io.Discard); err != nil || o.Key != "" || !o.Quiet {
		t.Fatal(o, err)
	}
	for _, bad := range []string{"hello", code[:len(code)-8], codePrefix, strings.ToLower(code)} {
		if _, err := Parse([]string{"--code=" + bad}, io.Discard); err == nil {
			t.Error(bad)
		}
	}
	// The MSI only replaces an older agent.
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.10.0", "1.9.9", true}, {"1.9.9", "1.10.0", false}, {"1.0.0", "1.0.0", false}, {"dev", "1.0.0", true}, {"dev", "dev", false}} {
		if newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}
