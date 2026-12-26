package agents

import (
	"io"
	"strings"
	"testing"
)

// The limit on Compose's output holds for io.WriteString too.
func TestLimitedBuffer(t *testing.T) {
	var b limitedBuffer
	for range 3 {
		if _, err := io.WriteString(&b, strings.Repeat("x", 1<<19)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(b.String()); n != 1<<20 {
		t.Fatalf("kept %d bytes", n)
	}
}
