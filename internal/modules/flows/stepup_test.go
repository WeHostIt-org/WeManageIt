package flows

import "testing"

// TestRequireRecentSignIn: approval nodes offer the switch, off by
// default; nodes that change infrastructure show it locked on and ask for a
// recent sign-in whatever a saved Flow says (WMI-3041).
func TestRequireRecentSignIn(t *testing.T) {
	param := func(typ string) (ParamSpec, bool) {
		for _, p := range nodeTypes[typ].Spec().Parameters {
			if p.Name == "requireRecentSignIn" {
				return p, true
			}
		}
		return ParamSpec{}, false
	}
	if !forcedStepUp["core.ssh"] || !forcedStepUp["core.sftp"] {
		t.Error("SSH and SFTP must be forced")
	}
	for typ := range forcedStepUp {
		p, ok := param(typ)
		if !ok || !p.Locked || p.Default != true {
			t.Errorf("%s: switch %+v (found %v), want locked on", typ, p, ok)
		}
		// A Flow saved before, or one that tries to turn it off, still asks.
		for _, saved := range []map[string]any{{}, {"requireRecentSignIn": false}} {
			if !wantsStepUp(&Node{Type: typ, Parameters: saved}) {
				t.Errorf("%s with %v: no recent sign-in", typ, saved)
			}
		}
	}
	for _, typ := range []string{"core.approval", "core.git"} {
		p, ok := param(typ)
		if !ok || p.Locked || p.Default != false {
			t.Errorf("%s: switch %+v (found %v), want off and changeable", typ, p, ok)
		}
		if wantsStepUp(&Node{Type: typ, Parameters: map[string]any{}}) || !wantsStepUp(&Node{Type: typ, Parameters: map[string]any{"requireRecentSignIn": true}}) {
			t.Errorf("%s: the switch does not decide", typ)
		}
	}
}
