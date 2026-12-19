package secanalytics

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Severities, as Sigma names them.
var Severities = []string{"informational", "low", "medium", "high", "critical"}

// Kinds of rule: every matching record is a hit (match), enough matching
// records in a window are (threshold), or a value not seen before for a
// group is (new_value).
var Kinds = []string{"match", "threshold", "new_value"}

// Statuses a rule is kept in. "tuned" is shown for an enabled rule with
// active suppressions; it is not stored.
var Statuses = []string{"draft", "enabled", "disabled"}

// Definition is what a rule looks for.
type Definition struct {
	// Source is events, flows, audit or logs.
	Source string `json:"source"`
	// Where is the condition every counted record meets.
	Where string `json:"where"`
	Kind  string `json:"kind"`
	// GroupBy are the fields a hit is kept per, besides the Server, which
	// always is (at most 4).
	GroupBy []string `json:"groupBy"`
	// WindowMinutes is a threshold rule's window, and for every rule how
	// long a hit stays open and gathers new matches of its group (1-1440,
	// 15 by default).
	WindowMinutes int `json:"windowMinutes"`
	// Thresholds must all hold in the window (threshold rules, 1-4).
	Thresholds []Threshold `json:"thresholds"`
	// NewFields are the fields whose new combination, for a group, is a hit
	// (new_value rules, 1-3).
	NewFields []string `json:"newFields"`
	// BaselineDays is how far back a new_value rule remembers values
	// (1-90, 30 by default).
	BaselineDays int `json:"baselineDays"`
}

// Threshold is a count a threshold rule needs: records meeting Where (on
// top of the rule's condition), or with Distinct, how many different values
// of that field they have.
type Threshold struct {
	Where    string `json:"where"`
	Min      int    `json:"min"`
	Distinct string `json:"distinct,omitempty"`
}

// normalize fills defaults.
func (d *Definition) normalize() {
	d.Source = strings.TrimSpace(d.Source)
	d.Kind = strings.TrimSpace(d.Kind)
	if d.Kind == "" {
		d.Kind = "match"
	}
	if d.WindowMinutes == 0 {
		d.WindowMinutes = 15
	}
	if d.Kind == "new_value" && d.BaselineDays == 0 {
		d.BaselineDays = 30
	}
	if d.GroupBy == nil {
		d.GroupBy = []string{}
	}
	if d.Thresholds == nil {
		d.Thresholds = []Threshold{}
	}
	if d.NewFields == nil {
		d.NewFields = []string{}
	}
}

// compiled is a definition ready to evaluate.
type compiled struct {
	def        Definition
	where      pred
	node       *Node
	thresholds []cthreshold
	window     time.Duration
	push       []pushdown
}

type cthreshold struct {
	where    pred
	min      int
	distinct string
}

// compile validates and compiles a definition.
func compile(d Definition) (*compiled, error) {
	d.normalize()
	if !contains(Sources, d.Source) {
		return nil, fmt.Errorf("The source is one of %s", strings.Join(Sources, ", "))
	}
	if !contains(Kinds, d.Kind) {
		return nil, fmt.Errorf("The kind is one of %s", strings.Join(Kinds, ", "))
	}
	if d.WindowMinutes < 1 || d.WindowMinutes > 1440 {
		return nil, errors.New("The window is 1-1440 minutes")
	}
	if len(d.GroupBy) > 4 {
		return nil, errors.New("Group by at most 4 fields")
	}
	for _, g := range d.GroupBy {
		if _, ok := fieldOf(d.Source, g); !ok {
			return nil, fmt.Errorf("Unknown group field %s; %s records have %s", g, d.Source, fieldNames(d.Source))
		}
	}
	where, node, err := CompileText(d.Source, d.Where)
	if err != nil {
		return nil, fmt.Errorf("Condition: %w", err)
	}
	c := &compiled{def: d, where: where, node: node, window: time.Duration(d.WindowMinutes) * time.Minute, push: pushdowns(d.Source, node)}
	switch d.Kind {
	case "threshold":
		if len(d.Thresholds) == 0 || len(d.Thresholds) > 4 {
			return nil, errors.New("A threshold rule has 1-4 thresholds")
		}
		for i, t := range d.Thresholds {
			if t.Min < 1 || t.Min > 1000000 {
				return nil, fmt.Errorf("Threshold %d: the count is 1-1,000,000", i+1)
			}
			p, _, err := CompileText(d.Source, t.Where)
			if err != nil {
				return nil, fmt.Errorf("Threshold %d: %w", i+1, err)
			}
			if t.Distinct != "" {
				if _, ok := fieldOf(d.Source, t.Distinct); !ok {
					return nil, fmt.Errorf("Threshold %d: unknown field %s", i+1, t.Distinct)
				}
			}
			c.thresholds = append(c.thresholds, cthreshold{where: p, min: t.Min, distinct: t.Distinct})
		}
	case "new_value":
		if len(d.NewFields) == 0 || len(d.NewFields) > 3 {
			return nil, errors.New("A new value rule watches 1-3 fields")
		}
		for _, f := range d.NewFields {
			if _, ok := fieldOf(d.Source, f); !ok {
				return nil, fmt.Errorf("Unknown field %s; %s records have %s", f, d.Source, fieldNames(d.Source))
			}
		}
		if d.BaselineDays < 1 || d.BaselineDays > 90 {
			return nil, errors.New("A new value rule remembers 1-90 days")
		}
	}
	if d.Kind != "threshold" && len(d.Thresholds) > 0 {
		c.def.Thresholds = []Threshold{}
	}
	return c, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// hit is what a rule found for one group.
type hit struct {
	Key     string
	Group   map[string]string
	Env     string
	Server  string
	First   time.Time
	Last    time.Time
	Count   int
	Samples []*Record
	// NewKey is the remembered value of a new_value hit.
	NewKey string
	// opened is the Case the hit opened, told to OnCase after commit.
	opened string
}

const maxSamples = 5

// groupOf is a record's group: its Server and the group fields.
func (c *compiled) groupOf(r *Record) (string, map[string]string) {
	g := map[string]string{}
	parts := []string{r.Env}
	for _, f := range c.def.GroupBy {
		v := r.text(f)
		g[f] = v
		parts = append(parts, v)
	}
	return hash(parts), g
}

func hash(parts []string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(h[:12])
}

func weight(r *Record) int {
	if r.Weight < 1 {
		return 1
	}
	return r.Weight
}

func (h *hit) add(r *Record) {
	if h.First.IsZero() || r.At.Before(h.First) {
		h.First = r.At
	}
	if r.At.After(h.Last) {
		h.Last = r.At
	}
	h.Count += weight(r)
	h.Samples = append(h.Samples, r)
	if len(h.Samples) > maxSamples {
		// keep the latest
		sort.SliceStable(h.Samples, func(i, j int) bool { return h.Samples[i].At.After(h.Samples[j].At) })
		h.Samples = h.Samples[:maxSamples]
	}
}

// evalMatch groups matching records: each group with a match is a hit.
func (c *compiled) evalMatch(recs []*Record) []*hit {
	by := map[string]*hit{}
	var order []string
	for _, r := range recs {
		if !c.where(r) {
			continue
		}
		k, g := c.groupOf(r)
		h := by[k]
		if h == nil {
			h = &hit{Key: k, Group: g, Env: r.Env, Server: r.Server}
			by[k] = h
			order = append(order, k)
		}
		h.add(r)
	}
	out := make([]*hit, 0, len(order))
	for _, k := range order {
		out = append(out, by[k])
	}
	return out
}

// evalThreshold counts records of [from, to) per group: a group whose
// every threshold holds is a hit.
func (c *compiled) evalThreshold(recs []*Record, from, to time.Time) []*hit {
	type acc struct {
		h        *hit
		counts   []int
		distinct []map[string]bool
	}
	by := map[string]*acc{}
	var order []string
	for _, r := range recs {
		if r.At.Before(from) || !r.At.Before(to) || !c.where(r) {
			continue
		}
		k, g := c.groupOf(r)
		a := by[k]
		if a == nil {
			a = &acc{h: &hit{Key: k, Group: g, Env: r.Env, Server: r.Server}, counts: make([]int, len(c.thresholds)), distinct: make([]map[string]bool, len(c.thresholds))}
			by[k] = a
			order = append(order, k)
		}
		counted := false
		for i, t := range c.thresholds {
			if !t.where(r) {
				continue
			}
			counted = true
			if t.distinct != "" {
				if a.distinct[i] == nil {
					a.distinct[i] = map[string]bool{}
				}
				if len(a.distinct[i]) < 100000 {
					a.distinct[i][r.text(t.distinct)] = true
				}
				continue
			}
			a.counts[i] += weight(r)
		}
		if counted {
			a.h.add(r)
		}
	}
	var out []*hit
	for _, k := range order {
		a := by[k]
		ok := true
		for i, t := range c.thresholds {
			n := a.counts[i]
			if t.distinct != "" {
				n = len(a.distinct[i])
			}
			if n < t.min {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, a.h)
		}
	}
	return out
}

// newKeyOf is the remembered key of a new_value record: its group and the
// watched fields' values.
func (c *compiled) newKeyOf(r *Record) (string, bool) {
	parts := []string{r.Env}
	for _, f := range c.def.GroupBy {
		parts = append(parts, r.text(f))
	}
	empty := true
	for _, f := range c.def.NewFields {
		v := r.text(f)
		if v != "" {
			empty = false
		}
		parts = append(parts, v)
	}
	// A record without any watched value has nothing new to say.
	return hash(parts), !empty
}

// evalNewValue lists matching records whose key seen does not know, one
// hit per key; seen learns them.
func (c *compiled) evalNewValue(recs []*Record, seen func(key string) bool) []*hit {
	by := map[string]*hit{}
	var order []string
	for _, r := range recs {
		if !c.where(r) {
			continue
		}
		nk, ok := c.newKeyOf(r)
		if !ok || seen(nk) {
			continue
		}
		h := by[nk]
		if h == nil {
			_, g := c.groupOf(r)
			for _, f := range c.def.NewFields {
				g[f] = r.text(f)
			}
			h = &hit{Key: nk, Group: g, Env: r.Env, Server: r.Server, NewKey: nk}
			by[nk] = h
			order = append(order, nk)
		}
		h.add(r)
	}
	out := make([]*hit, 0, len(order))
	for _, k := range order {
		out = append(out, by[k])
	}
	return out
}

// mitreTag reads ATT&CK technique IDs from Sigma-style tags
// (attack.t1110, attack.t1110.001).
var mitreTag = regexp.MustCompile(`(?i)^attack\.(t\d{4}(?:\.\d{3})?)$`)

// Mitre lists the ATT&CK techniques among tags, upper-cased.
func Mitre(tags []string) []string {
	out := []string{}
	for _, t := range tags {
		if m := mitreTag.FindStringSubmatch(strings.TrimSpace(t)); m != nil {
			out = append(out, strings.ToUpper(m[1]))
		}
	}
	return out
}

var tagPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
