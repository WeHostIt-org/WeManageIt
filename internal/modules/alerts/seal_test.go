package alerts

import (
	"context"
	"strings"
	"testing"
)

// Destinations sealed the old way are bound to their Alerter at start-up,
// and a bound destination copied into another Alerter no longer opens.
func TestDestinationsBoundToRow(t *testing.T) {
	ctx := context.Background()
	m := setup(t, ctx)
	first := m.addAlerter(t, ctx, Alerter{Name: "first", Kind: "webhook", Destination: Destination{URL: "https://hooks.example.org/a"}})
	second := m.addAlerter(t, ctx, Alerter{Name: "second", Kind: "webhook", Destination: Destination{URL: "https://hooks.example.org/b"}})
	sealed := func(id string) (s string) {
		if err := m.DB.QueryRow(ctx, `SELECT destination FROM alerters WHERE id=$1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if strings.HasPrefix(sealed(first), "v2:") {
		t.Fatal("the fixture should start with a legacy destination")
	}
	// Legacy values still open before the re-seal.
	if list, err := m.alerters(ctx, m.DB, true); err != nil || len(list) != 2 {
		t.Fatalf("legacy destinations: %v %v", list, err)
	}

	again, err := New(ctx, m.DB, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed(first), "v2:") || !strings.HasPrefix(sealed(second), "v2:") {
		t.Fatal("start-up did not re-seal legacy destinations")
	}
	list, err := again.alerters(ctx, again.DB, true)
	if err != nil || len(list) != 2 || list[0].Destination.URL != "https://hooks.example.org/a" {
		t.Fatalf("re-sealed destinations: %+v %v", list, err)
	}
	// A second start changes nothing.
	before := sealed(first)
	if _, err = New(ctx, m.DB, m.Vault); err != nil || sealed(first) != before {
		t.Fatalf("re-seal is not idempotent: %v", err)
	}

	// Copy the first Alerter's destination into the second.
	if _, err = m.DB.Exec(ctx, `UPDATE alerters SET destination=$2 WHERE id=$1`, second, before); err != nil {
		t.Fatal(err)
	}
	if _, err = again.alerters(ctx, again.DB, true); err == nil || !strings.Contains(err.Error(), "second") {
		t.Fatalf("a destination copied between Alerters opened: %v", err)
	}
}
