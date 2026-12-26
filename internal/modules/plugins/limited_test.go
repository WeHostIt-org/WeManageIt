package plugins

import (
	"io"
	"strings"
	"testing"
)

// The limit on a plugin's log holds however it is written, io.Copy included.
func TestLimitedLog(t *testing.T) {
	for in, want := range map[string]struct {
		kept string
		over bool
	}{"1234": {"1234", false}, "12345": {"12345", false}, "123456": {"12345", true}} {
		l := &limited{max: 5}
		if _, err := io.Copy(l, struct{ io.Reader }{strings.NewReader(in)}); err != nil || l.String() != want.kept || l.over != want.over {
			t.Errorf("%s: kept %q, over %v, %v", in, l.String(), l.over, err)
		}
	}
}
