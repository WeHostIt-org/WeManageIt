package git

import (
	"io"
	"strings"
	"testing"
)

// Regression: Git's answer went around the limit, as io.Copy (which os/exec
// uses) took the embedded buffer's ReadFrom, so any size was kept.
func TestLimitedBuffer(t *testing.T) {
	for in, want := range map[string]struct {
		kept string
		over bool
	}{"1234": {"1234", false}, "12345": {"12345", false}, "123456": {"12345", true}} {
		b := &limitedBuffer{limit: 5}
		if _, err := io.Copy(b, struct{ io.Reader }{strings.NewReader(in)}); err != nil || b.String() != want.kept || b.overflow != want.over {
			t.Errorf("%s: kept %q, over %v, %v", in, b.String(), b.overflow, err)
		}
	}
}
