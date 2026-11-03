package environments

import (
	"strings"
	"testing"
)

// Host shells and Teleport terminals are refused separately; Terminals
// and Commands refuses both.
func TestCheckServerTerminal(t *testing.T) {
	for _, tc := range []struct {
		s         Security
		via, want string
	}{
		{Security{}, "", ""},
		{Security{}, "teleport", ""},
		{Security{DenyHostShells: true}, "", "host shells"},
		{Security{DenyHostShells: true}, "teleport", ""},
		{Security{DenyHostShells: true}, "ssh", ""},
		{Security{DenyTeleport: true}, "teleport", "Teleport terminals"},
		{Security{DenyTeleport: true}, "", ""},
		{Security{DenyTerminals: true}, "teleport", "erminal"},
	} {
		err := tc.s.CheckServerTerminal("web1", tc.via)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%+v via %q: %v, want %q", tc.s, tc.via, err, tc.want)
		}
	}
	if !(Security{DenyTeleport: true}).Any() {
		t.Error("a Teleport restriction does not count as a restriction")
	}
}
