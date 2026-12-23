package sharedvalues

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestHandover: a value is given to a consumer only after it was asked
// about, by what the consumer runs.
func TestHandover(t *testing.T) {
	var asked []string
	var got Consumer
	SetHandover(func(_ context.Context, c Consumer, names []string) error {
		got, asked = c, names
		return errors.New("not agreed")
	})
	t.Cleanup(func() { SetHandover(nil) })
	ctx := context.Background()
	if err := Handover(ctx, "A"); err != nil || asked != nil {
		t.Fatal("asked without a consumer", err)
	}
	in := WithConsumer(ctx, Consumer{Kind: "action", ID: "1", Print: Print("code"), Editors: []string{"ann"}})
	// Before anything is read: there is no database here.
	for _, ref := range []string{"A", "bao://default/kv/app#token"} {
		if _, err := Resolve(in, nil, nil, map[string]string{"X": ref}); err == nil || err.Error() != "not agreed" || !slices.Equal(asked, []string{ref}) {
			t.Fatal(ref, err, asked)
		}
	}
	first := got.Print
	_ = Handover(Narrow(in, "bob", map[string]any{"host": "a.example.com"}), "A")
	if got.Print == first || !slices.Equal(got.Editors, []string{"ann", "bob"}) {
		t.Fatalf("%+v", got)
	}
	narrowed := got.Print
	if _ = Handover(Narrow(in, "bob", map[string]any{"host": "b.example.com"}), "A"); got.Print == narrowed {
		t.Fatal("another address has the same print")
	}
	if c, _ := ConsumerOf(in); len(c.Editors) != 1 {
		t.Fatal("the outer consumer changed")
	}
	if asked = nil; Handover(Own(in), "A") != nil || asked != nil {
		t.Fatal("asked for what is no longer the caller's")
	}
	if Print("a", "bc") == Print("ab", "c") || Print(func() {}) == Print(func() {}) {
		t.Fatal("prints that say nothing")
	}
}

func TestForms(t *testing.T) {
	const v = "p\"ss/w rd+77"
	forms := Forms([]string{v, "ab"})
	for _, want := range []string{v, `p\"ss/w rd+77`, "p%22ss%2Fw+rd%2B77", strings.TrimRight(base64.StdEncoding.EncodeToString([]byte(v)), "=")} {
		if !slices.Contains(forms, want) {
			t.Errorf("%q is missing in %q", want, forms)
		}
	}
	if slices.Contains(forms, "ab") {
		t.Error("a value that hides ordinary text")
	}
}
