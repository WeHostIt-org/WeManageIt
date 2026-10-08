package sharedvalues

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
)

func TestRedactorBoundaries(t *testing.T) {
	for split := 0; split <= len("prefix long-token suffix"); split++ {
		var out bytes.Buffer
		r := NewRedactor(&out, []string{"long", "long-token", ""})
		text := "prefix long-token suffix"
		_, _ = io.WriteString(r, text[:split])
		_, _ = io.WriteString(r, text[split:])
		var err error
		r.Finish(&err)
		if err != nil || out.String() != "prefix [REDACTED] suffix" {
			t.Fatalf("split %d: %q %v", split, out.String(), err)
		}
	}
}
func TestRedactorErrorsAndConcurrency(t *testing.T) {
	var out bytes.Buffer
	r := NewRedactor(&out, []string{"secret-token"})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); fmt.Fprint(r, "secret-token\n") }()
	}
	wg.Wait()
	sentinel := errors.New("failure")
	err := fmt.Errorf("secret-token: %w", sentinel)
	r.Finish(&err)
	if strings.Contains(out.String(), "secret-token") || strings.Contains(err.Error(), "secret-token") || !errors.Is(err, sentinel) {
		t.Fatal("redaction or error identity lost")
	}
	if strings.Count(out.String(), "[REDACTED]") != 20 {
		t.Fatal(out.String())
	}
	var partial bytes.Buffer
	r = NewRedactor(&partial, []string{"secret-token"})
	fmt.Fprint(r, "failed: secret-")
	err = nil
	r.Finish(&err)
	if partial.String() != "failed: [REDACTED]" {
		t.Fatal(partial.String())
	}
}
func TestBindingValidation(t *testing.T) {
	for _, bindings := range []map[string]string{{"BAD-KEY": "OK"}, {"OK": "bad-name"}, {"": "OK"}, {"OK": strings.Repeat("A", 129)}} {
		if Validate(bindings) == nil {
			t.Fatal("invalid binding accepted", bindings)
		}
	}
	many := map[string]string{}
	for i := 0; i < 65; i++ {
		many[fmt.Sprintf("K%d", i)] = "VALUE"
	}
	if Validate(many) == nil {
		t.Fatal("too many bindings")
	}
	if Validate(map[string]string{"PATH": "APP_PATH", "TOKEN": "TOKEN"}) != nil {
		t.Fatal("container environment keys should not inherit Compose process restrictions")
	}
}
