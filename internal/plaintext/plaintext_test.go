package plaintext

import "testing"

func TestControl(t *testing.T) {
	for _, s := range []string{"", "Plain words, 100%", "Zażółć", "日本語"} {
		if Control(s, false) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"a\x00", "a\x1b[31m", "a\tb", "a\rb", "a\u202eb", "a\u2066b", "a\u200fb", "a\u0085b"} {
		if !Control(s, true) {
			t.Errorf("%q allowed", s)
		}
	}
	if !Control("a\nb", false) || Control("a\nb", true) {
		t.Error("a line break is allowed only where asked for")
	}
}
