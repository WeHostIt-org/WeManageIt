package costs

import (
	"sort"
)

// Stack names that are not Stacks: containers outside any Compose
// project, and a Server's capacity no Stack used.
const (
	noStack   = "~none"
	idleStack = "~idle"
)

// use is a Stack's or container's use on one day: core-hours and
// GiB-hours.
type use struct{ CPU, Mem float64 }

// day is one Server's use on one day, per Stack, and its capacity
// (core-hours and GiB-hours; zero when unknown).
type day struct {
	Stacks   map[string]use
	Capacity use
}

// split is how a Server's cost divides over its Stacks for a month:
// Shares sum to 1 (with Idle among them when shown); Estimated counts the
// days split evenly for lack of usage data.
type split struct {
	Shares    map[string]float64
	Estimated int
	Days      int
}

// shareOf is one day's shares by basis. With capacity (idle shown) each
// Stack's share is of the Server's capacity and the rest is idle;
// otherwise of what all Stacks used.
func shareOf(d day, basis string, idle bool) map[string]float64 {
	var cpu, mem float64
	for _, u := range d.Stacks {
		cpu += u.CPU
		mem += u.Mem
	}
	capCPU, capMem := cpu, mem
	if idle {
		if d.Capacity.CPU > cpu {
			capCPU = d.Capacity.CPU
		}
		if d.Capacity.Mem > mem {
			capMem = d.Capacity.Mem
		}
	}
	n := float64(len(d.Stacks))
	out := map[string]float64{}
	part := func(v, total float64) float64 {
		if total <= 0 {
			return 1 / n
		}
		return v / total
	}
	sum := 0.0
	for s, u := range d.Stacks {
		var v float64
		switch basis {
		case "cpu":
			v = part(u.CPU, capCPU)
		case "memory":
			v = part(u.Mem, capMem)
		case "even":
			v = 1 / n
		default:
			v = (part(u.CPU, capCPU) + part(u.Mem, capMem)) / 2
		}
		out[s] = v
		sum += v
	}
	if idle && basis != "even" && sum < 0.999999 {
		out[idleStack] = 1 - sum
	}
	return out
}

// splitMonth averages daily shares over a month's days (those so far for
// the current month). Days without usage data split evenly over the
// Stacks seen in the month. No Stacks seen at all: no split.
func splitMonth(days map[string]day, all []string, basis string, idle bool) split {
	seen := map[string]bool{}
	for _, d := range days {
		for s := range d.Stacks {
			seen[s] = true
		}
	}
	if len(seen) == 0 || len(all) == 0 {
		return split{}
	}
	sp := split{Shares: map[string]float64{}, Days: len(all)}
	for _, date := range all {
		d, ok := days[date]
		if !ok || len(d.Stacks) == 0 {
			sp.Estimated++
			for s := range seen {
				sp.Shares[s] += 1 / float64(len(seen)) / float64(len(all))
			}
			continue
		}
		for s, v := range shareOf(d, basis, idle) {
			sp.Shares[s] += v / float64(len(all))
		}
	}
	return sp
}

// divide splits n micros by shares so the parts add up to n exactly: the
// rounding remainder goes to the largest share.
func divide(n int64, shares map[string]float64) map[string]int64 {
	names := make([]string, 0, len(shares))
	for s := range shares {
		names = append(names, s)
	}
	sort.Slice(names, func(i, j int) bool {
		if shares[names[i]] != shares[names[j]] {
			return shares[names[i]] > shares[names[j]]
		}
		return names[i] < names[j]
	})
	out := map[string]int64{}
	var given int64
	for _, s := range names {
		v := fraction(n, shares[s])
		out[s] = v
		given += v
	}
	if len(names) > 0 {
		out[names[0]] += n - given
	}
	return out
}

// weights turns weights into shares; all-zero weights share evenly.
func weights(w map[string]float64) map[string]float64 {
	total := 0.0
	for _, v := range w {
		total += v
	}
	out := map[string]float64{}
	for k, v := range w {
		if total > 0 {
			out[k] = v / total
		} else {
			out[k] = 1 / float64(len(w))
		}
	}
	return out
}
