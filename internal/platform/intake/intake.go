// Package intake bounds what outsiders may send to a public endpoint: how
// often (Rates) and how much at once (Gate). Both work in memory, for each
// Core on its own.
package intake

import (
	"container/list"
	"context"
	"net/netip"
	"sync"
	"time"
)

// most is how many addresses, and how many keys, are remembered.
const most = 50_000

// wide is how many times one address's limit a whole IPv6 /48 may use: that
// is what one customer is often given, 65,536 networks of /64.
const wide = 8

// Network is what an address is limited by: itself, or for IPv6 the /64 a
// single connection gets.
func Network(address string) string { return network(address, 64) }

func network(address string, bits int) string {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return address
	}
	if a = a.Unmap(); a.Is4() {
		return a.String()
	}
	p, _ := a.WithZone("").Prefix(bits)
	return p.String()
}

// window counts what happened in a minute.
type window struct {
	key  string
	from time.Time
	n    int
}

// book counts per key and minute. Its order is by the start of the window,
// oldest first; a full book forgets the oldest, so it never refuses a key
// only because of how many others there are.
type book struct {
	at    map[string]*list.Element
	order list.List
}

func (b *book) sweep(now time.Time) {
	for e := b.order.Front(); e != nil && now.Sub(e.Value.(*window).from) >= time.Minute; e = b.order.Front() {
		b.drop(e)
	}
}

func (b *book) drop(e *list.Element) {
	delete(b.at, e.Value.(*window).key)
	b.order.Remove(e)
}

func (b *book) allow(key string, limit int, now time.Time) bool {
	b.sweep(now)
	e := b.at[key]
	if e == nil {
		if b.at == nil {
			b.at = map[string]*list.Element{}
		}
		if len(b.at) >= most {
			b.drop(b.order.Front())
		}
		e = b.order.PushBack(&window{key: key, from: now})
		b.at[key] = e
	}
	w := e.Value.(*window)
	w.n++
	return w.n <= limit
}

// Rates limits how often something happens in a minute. Addresses, which
// anyone can have many of, are counted apart from keys, which are only used
// once a project, site or source is known to exist. An address is forgotten
// with the next request after its minute, or by Sweep.
type Rates struct {
	mu        sync.Mutex
	addresses book
	keys      book
}

// Address counts a request of an address for one kind of request.
func (r *Rates) Address(kind, address string, limit int, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, w := network(address, 64), network(address, 48)
	if n != w && !r.addresses.allow(kind+w, limit*wide, now) {
		return false
	}
	return r.addresses.allow(kind+n, limit, now)
}

// Key counts a request for something that exists.
func (r *Rates) Key(key string, limit int, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.keys.allow(key, limit, now)
}

// Sweep forgets what is over.
func (r *Rates) Sweep(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addresses.sweep(now)
	r.keys.sweep(now)
}

// Remembered is how many addresses are in memory.
func (r *Rates) Remembered() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.addresses.at)
}

// Seat is a place in a Gate: at most Most holders share the Key.
type Seat struct {
	Key  string
	Most int
}

// Gate limits how much is worked on at once.
type Gate struct {
	mu      sync.Mutex
	used    map[string]int
	changed chan struct{} // closed when someone leaves
}

func (g *Gate) try(seats []Seat) (leave func(), changed <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.used == nil {
		g.used, g.changed = map[string]int{}, make(chan struct{})
	}
	for _, s := range seats {
		if g.used[s.Key] >= s.Most {
			return nil, g.changed
		}
	}
	for _, s := range seats {
		g.used[s.Key]++
	}
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, s := range seats {
			if g.used[s.Key]--; g.used[s.Key] == 0 {
				delete(g.used, s.Key)
			}
		}
		close(g.changed)
		g.changed = make(chan struct{})
	}), nil
}

// Enter takes all of the seats or none. ok is false when one is taken.
func (g *Gate) Enter(seats ...Seat) (leave func(), ok bool) {
	leave, _ = g.try(seats)
	return leave, leave != nil
}

// Wait is Enter, waiting for the seats until ctx ends. Who waits holds
// none of them.
func (g *Gate) Wait(ctx context.Context, seats ...Seat) (leave func(), err error) {
	for {
		leave, changed := g.try(seats)
		if leave != nil {
			return leave, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
