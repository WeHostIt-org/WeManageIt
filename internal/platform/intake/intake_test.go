package intake

import (
	"context"
	"fmt"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func TestNetwork(t *testing.T) {
	for in, want := range map[string]string{"198.51.100.1": "198.51.100.1", "::ffff:198.51.100.1": "198.51.100.1", "2001:db8:1:2:3::4": "2001:db8:1:2::/64", "x": "x"} {
		if got := Network(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// One IPv6 /48 has more networks than are remembered. It must neither lock
// others out nor get more than its own share.
func TestManyAddresses(t *testing.T) {
	var r Rates
	allowed := 0
	for i := range 60_000 {
		if r.Address("a:", fmt.Sprintf("2001:db8:1:%x::1", i), 100, noon) {
			allowed++
		}
	}
	if allowed != 100*wide {
		t.Fatal("one /48 got", allowed)
	}
	// Many whole /48 fill the memory.
	for i := range most + 1000 {
		r.Address("a:", fmt.Sprintf("2001:%x:%x::1", i>>16+1, i&0xffff), 100, noon)
	}
	if r.Remembered() > most {
		t.Fatal(r.Remembered(), "remembered")
	}
	if !r.Address("a:", "198.51.100.1", 1, noon) || !r.Key("a project", 1, noon) {
		t.Fatal("others are locked out")
	}
	if r.Address("a:", "198.51.100.1", 1, noon) || r.Key("a project", 1, noon) {
		t.Fatal("no limit")
	}
	if !r.Address("b:", "198.51.100.1", 1, noon) || !r.Address("a:", "198.51.100.1", 1, noon.Add(time.Minute)) {
		t.Fatal("the limit does not end")
	}
	r.Sweep(noon.Add(3 * time.Minute))
	if r.Remembered() != 0 {
		t.Fatal("addresses stay in memory")
	}
}

func TestGate(t *testing.T) {
	var g Gate
	a := []Seat{{"", 3}, {"a", 2}}
	one, ok1 := g.Enter(a...)
	two, ok2 := g.Enter(a...)
	if _, ok := g.Enter(a...); !ok1 || !ok2 || ok {
		t.Fatal(ok1, ok2, ok)
	}
	b, ok := g.Enter(Seat{"", 3}, Seat{"b", 2})
	if !ok {
		t.Fatal("another key is locked out")
	}
	if _, ok = g.Enter(Seat{"", 3}, Seat{"c", 2}); ok {
		t.Fatal("no limit for all")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := g.Wait(ctx, a...); err == nil {
		t.Fatal("did not wait")
	}
	go func() { time.Sleep(20 * time.Millisecond); one(); one() }()
	leave, err := g.Wait(t.Context(), a...)
	if err != nil {
		t.Fatal(err)
	}
	leave()
	two()
	b()
	if len(g.used) != 0 {
		t.Fatal(g.used)
	}
}
