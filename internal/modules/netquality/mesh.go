package netquality

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"slices"

	"github.com/google/uuid"
)

// Topologies.
const (
	Full   = "full"
	Hub    = "hub"
	Custom = "custom"
)

// Pair is two servers measured in both directions.
type Pair struct {
	A string `json:"a"`
	B string `json:"b"`
}

func (p Pair) sorted() Pair {
	if p.A > p.B {
		return Pair{p.B, p.A}
	}
	return p
}

func hashOf(parts ...string) uint64 {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return binary.BigEndian.Uint64(h.Sum(nil))
}

// Mesh lists the pairs of a topology, at most limit of them, and how many
// the topology has. A full mesh of N servers has N×(N-1)/2 pairs; past
// the limit it is sampled: first a ring through every server, so each
// stays measured, then the pairs with the lowest hashes. The same servers
// always give the same sample, and one more server changes few pairs.
func Mesh(topology string, members, hubs []string, pairs []Pair, limit int) (out []Pair, total int) {
	members = slices.Clone(members)
	slices.Sort(members)
	members = slices.Compact(members)
	seen := map[Pair]bool{}
	add := func(a, b string) {
		p := Pair{a, b}.sorted()
		if a != b && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	in := func(id string) bool { _, ok := slices.BinarySearch(members, id); return ok }
	n := len(members)
	switch topology {
	case Custom:
		for _, p := range pairs {
			if in(p.A) && in(p.B) {
				add(p.A, p.B)
			}
		}
	case Hub:
		for _, h := range hubs {
			for _, id := range members {
				if in(h) {
					add(h, id)
				}
			}
		}
	default:
		total = n * (n - 1) / 2
		if total <= limit {
			for i, a := range members {
				for _, b := range members[i+1:] {
					add(a, b)
				}
			}
			return out, total
		}
		ring := slices.Clone(members)
		slices.SortFunc(ring, func(a, b string) int { return cmp.Compare(hashOf(a), hashOf(b)) })
		for i := range ring {
			if len(out) < limit {
				add(ring[i], ring[(i+1)%n])
			}
		}
		rest := make([]Pair, 0, total)
		for i, a := range members {
			for _, b := range members[i+1:] {
				if p := (Pair{a, b}); !seen[p] {
					rest = append(rest, p)
				}
			}
		}
		out = append(out, lowest(rest, limit-len(out))...)
		return out, total
	}
	total = len(out)
	if total > limit {
		out = lowest(out, limit)
	}
	return out, total
}

// lowest keeps the n pairs with the lowest hashes.
func lowest(list []Pair, n int) []Pair {
	slices.SortFunc(list, func(x, y Pair) int { return cmp.Compare(hashOf(x.A, x.B), hashOf(y.A, y.B)) })
	return list[:min(max(n, 0), len(list))]
}

// linkSpace makes link IDs from what they connect, so a link keeps its
// history when a server leaves a group and comes back.
var linkSpace = uuid.MustParse("6f1c8e8e-58a5-4c0e-9d5b-0f6f2f0c7a11")

// linkID is the ID of one direction of a link. target is a server's ID or
// "target:<name>" for an external one.
func linkID(group, source, target string) string {
	return uuid.NewSHA1(linkSpace, []byte(group+"|"+source+"|"+target)).String()
}

// rate is what a link sends: count packets each interval seconds.
type rate struct{ interval, count int }

// fit slows a server's links to stay within a packet rate: intervals grow
// together, up to a minute, and then rounds shrink. It reports whether
// anything changed.
func fit(rates []rate, limit int) bool {
	sum := func() float64 {
		s := 0.0
		for _, r := range rates {
			s += float64(r.count) / float64(r.interval)
		}
		return s
	}
	total := sum()
	if total <= float64(limit) {
		return false
	}
	stretch := total / float64(limit)
	for i := range rates {
		rates[i].interval = min(int(math.Ceil(float64(rates[i].interval)*stretch)), 60)
	}
	if total = sum(); total > float64(limit) {
		for i := range rates {
			rates[i].count = max(int(float64(rates[i].count)*float64(limit)/total), 1)
		}
	}
	return true
}
