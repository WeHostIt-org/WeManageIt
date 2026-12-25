package ipam

import (
	"math/big"
	"net/netip"
	"sort"
)

// span is a run of addresses of one family, both ends included.
type span struct{ lo, hi netip.Addr }

func one(a netip.Addr) span { return span{a, a} }

func network(p netip.Prefix) span { return span{p.Masked().Addr(), last(p)} }

// last is a network's highest address.
func last(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

// usable is what may be handed out of a network: without an IPv4 network
// and broadcast address and the IPv6 router anycast address, unless it is a
// pool or a point-to-point link.
func usable(p netip.Prefix, pool bool) span {
	s := network(p)
	if pool {
		return s
	}
	if p.Addr().Is4() && p.Bits() <= 30 {
		return span{s.lo.Next(), s.hi.Prev()}
	}
	if p.Addr().Is6() && p.Bits() <= 126 {
		return span{s.lo.Next(), s.hi}
	}
	return s
}

// merge sorts spans of one family, cuts them to within and joins those that
// touch.
func merge(within span, in []span) []span {
	list := []span{}
	for _, s := range in {
		if s.lo.BitLen() != within.lo.BitLen() || s.hi.Less(within.lo) || within.hi.Less(s.lo) {
			continue
		}
		if s.lo.Less(within.lo) {
			s.lo = within.lo
		}
		if within.hi.Less(s.hi) {
			s.hi = within.hi
		}
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].lo.Less(list[j].lo) })
	out := []span{}
	for _, s := range list {
		if n := len(out); n > 0 && (!out[n-1].hi.Less(s.lo) || out[n-1].hi.Next() == s.lo) {
			if out[n-1].hi.Less(s.hi) {
				out[n-1].hi = s.hi
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

func toInt(a netip.Addr) *big.Int { return new(big.Int).SetBytes(a.AsSlice()) }

func (s span) size() *big.Int {
	n := new(big.Int).Sub(toInt(s.hi), toInt(s.lo))
	return n.Add(n, big.NewInt(1))
}

// covered is how much of within the spans take, and its size.
func covered(within span, in []span) (used, size *big.Int) {
	used = new(big.Int)
	for _, s := range merge(within, in) {
		used.Add(used, s.size())
	}
	return used, within.size()
}

// share is used/size in percent, with at least 0.1 for anything used.
func share(used, size *big.Int) float64 {
	if used.Sign() == 0 || size.Sign() == 0 {
		return 0
	}
	f, _ := new(big.Rat).SetFrac(new(big.Int).Mul(used, big.NewInt(1000)), size).Float64()
	n := float64(int(f)) / 10
	if n < 0.1 {
		return 0.1
	}
	return n
}

// freeAddresses finds the first n addresses of within that busy leaves.
func freeAddresses(within span, busy []span, n int) []netip.Addr {
	out := []netip.Addr{}
	cur := within.lo
	take := func(until netip.Addr, including bool) {
		for len(out) < n && cur.IsValid() && (cur.Less(until) || including && cur == until) {
			out = append(out, cur)
			cur = cur.Next()
		}
	}
	for _, b := range merge(within, busy) {
		take(b.lo, false)
		if len(out) == n {
			return out
		}
		if cur = b.hi.Next(); !cur.IsValid() {
			return out
		}
	}
	take(within.hi, true)
	return out
}

// freeNetwork finds the first network of the given length in p that busy
// leaves free.
func freeNetwork(p netip.Prefix, bits int, busy []span) (netip.Prefix, bool) {
	whole := network(p)
	list := merge(whole, busy)
	cur := whole.lo
	for i := 0; cur.IsValid() && !whole.hi.Less(cur); {
		c := netip.PrefixFrom(cur, bits)
		if c.Masked().Addr() != cur { // move up to the next boundary
			if cur = last(c).Next(); !cur.IsValid() {
				break
			}
			continue
		}
		for i < len(list) && list[i].hi.Less(cur) {
			i++
		}
		if i == len(list) || last(c).Less(list[i].lo) {
			return c, true
		}
		cur = list[i].hi.Next()
	}
	return netip.Prefix{}, false
}
