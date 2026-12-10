// Package patterns groups log lines into patterns: lines that differ only
// in their variable parts (numbers, IDs, addresses, durations and other
// words that vary) share a pattern such as `GET <_> took <_>`. Grouping is
// a single pass of a fixed-depth parse tree (the Drain method): lines are
// split into words, grouped by word count and first word, and joined to
// the most similar pattern of their group when at least half their words
// match. A pattern's variable words read <_>, so a pattern can be pasted
// into a LogQL pattern line filter (|> "…").
package patterns

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Wild is a pattern's variable word.
const Wild = "<_>"

// Limits keep the work bounded.
const (
	MaxWords    = 60
	MaxPatterns = 1000
	similarity  = 0.5
)

// Pattern is one group of lines.
type Pattern struct {
	Text   string
	Count  int
	Levels map[string]int
	Sample string
	// Last is the time of the newest line, in the unit the caller uses.
	Last  int64
	words []string
}

// Level is the most frequent level of the pattern's lines.
func (p *Pattern) Level() string {
	best, n := "", 0
	for l, c := range p.Levels {
		if c > n || c == n && l < best {
			best, n = l, c
		}
	}
	return best
}

// Miner collects lines into patterns.
type Miner struct {
	groups map[string][]*Pattern
	all    []*Pattern
	Total  int
	// Dropped counts lines that found no pattern once MaxPatterns was
	// reached.
	Dropped int
}

// New returns an empty miner.
func New() *Miner { return &Miner{groups: map[string][]*Pattern{}} }

var (
	ansiRe   = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
	numberRe = regexp.MustCompile(`^[-+]?(?:\d+[.,:]?)+(?:[eE][-+]?\d+)?(?:ns|us|µs|ms|s|m|h|d|b|kb|mb|gb|KB|MB|GB|KiB|MiB|GiB|%)?$`)
	hexRe    = regexp.MustCompile(`^(?:0x)?[0-9a-fA-F]{8,}$`)
	uuidRe   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	ipRe     = regexp.MustCompile(`^\[?(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\]?$|^[0-9a-fA-F:]*::[0-9a-fA-F:]*$`)
	timeRe   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:[.,]\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?$|^\d{2}:\d{2}:\d{2}(?:[.,]\d+)?$`)
)

// variable reports whether a word is clearly a variable on its own.
func variable(w string) bool {
	t := strings.Trim(w, `"'()[]{},;`)
	if t == "" {
		return false
	}
	return numberRe.MatchString(t) || hexRe.MatchString(t) || uuidRe.MatchString(t) || ipRe.MatchString(t) || timeRe.MatchString(t)
}

// words splits a line and masks obvious variables; in key=value words only
// the value is masked.
func words(line string) []string {
	line = ansiRe.ReplaceAllString(line, "")
	f := strings.Fields(line)
	if len(f) > MaxWords {
		f = append(f[:MaxWords:MaxWords], Wild)
	}
	for i, w := range f {
		if k, v, ok := strings.Cut(w, "="); ok && k != "" && !strings.ContainsAny(k, `"' `) {
			if variable(v) {
				f[i] = k + "=" + Wild
			}
			continue
		}
		if variable(w) {
			f[i] = Wild
		}
	}
	return f
}

// Add files one line; level and t are kept for the pattern's summary.
func (m *Miner) Add(line, level string, t int64) {
	m.Total++
	ws := words(line)
	if len(ws) == 0 {
		return
	}
	key := strconv.Itoa(len(ws))
	if ws[0] != Wild && !strings.HasSuffix(ws[0], Wild) {
		key += "\x00" + ws[0]
	}
	var best *Pattern
	bestSim := -1.0
	for _, p := range m.groups[key] {
		if len(p.words) != len(ws) {
			continue
		}
		same, fixed := 0, 0
		for i, w := range p.words {
			if w == Wild {
				continue
			}
			fixed++
			if w == ws[i] {
				same++
			}
		}
		sim := 1.0
		if fixed > 0 {
			sim = float64(same) / float64(fixed)
		}
		if sim > bestSim {
			best, bestSim = p, sim
		}
	}
	if best == nil || bestSim < similarity {
		if len(m.all) >= MaxPatterns {
			m.Dropped++
			return
		}
		best = &Pattern{words: ws, Levels: map[string]int{}, Sample: line, Last: t}
		m.groups[key] = append(m.groups[key], best)
		m.all = append(m.all, best)
	} else {
		for i, w := range best.words {
			if w != ws[i] {
				best.words[i] = merge(w, ws[i])
			}
		}
	}
	best.Count++
	if level != "" {
		best.Levels[level]++
	}
	if t > best.Last {
		best.Last, best.Sample = t, line
	}
}

// merge keeps a shared key= prefix when two words differ only in value.
func merge(a, b string) string {
	ka, _, oka := strings.Cut(a, "=")
	kb, _, okb := strings.Cut(b, "=")
	if oka && okb && ka == kb && ka != "" {
		return ka + "=" + Wild
	}
	return Wild
}

// Patterns returns the patterns, most frequent first.
func (m *Miner) Patterns() []*Pattern {
	out := append([]*Pattern(nil), m.all...)
	for _, p := range out {
		// Adjacent wildcards read as one.
		var ws []string
		for _, w := range p.words {
			if w == Wild && len(ws) > 0 && ws[len(ws)-1] == Wild {
				continue
			}
			ws = append(ws, w)
		}
		p.Text = strings.Join(ws, " ")
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Text < out[j].Text
	})
	return out
}
