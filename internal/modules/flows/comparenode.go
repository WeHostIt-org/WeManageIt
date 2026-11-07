package flows

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

func init() { registerNode(compareNode{}) }

// compareNode compares two inputs' items, matched by key fields, and
// sends each to one of four outputs: only in A, the same in both,
// different, and only in B. It suits checking what drifted between an
// inventory and a service's own list.
type compareNode struct{}

var (
	compareOutputs  = []string{"inA", "same", "different", "inB"}
	compareResolves = []string{"both", "a", "b", "mix"}
)

func (compareNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.compare", Version: 1, Title: "Compare Datasets", Group: "flow", Mode: "once", Icon: "git-compare", Docs: "flow-nodes/compare-datasets.md",
		Description: "Matches two inputs' items by key fields and splits them into In A Only, Same, Different and In B Only.",
		Parameters: []ParamSpec{
			{Name: "fields", Label: "Match on", Type: "list", Required: true,
				Description: "The fields that say two items are the same thing, such as id in A and uuid in B.",
				Fields:      []ParamSpec{{Name: "fieldA", Label: "Field in A", Type: "string", Required: true}, {Name: "fieldB", Label: "Field in B", Type: "string", Required: true}}},
			{Name: "skipFields", Label: "Leave out of the comparison", Type: "fieldList", Description: "Fields whose differences do not count, such as updatedAt."},
			{Name: "onlyFields", Label: "Compare only", Type: "fieldList", Description: "Empty compares every field."},
			{Name: "looseTypes", Label: "Loose types", Type: "boolean", Default: false, Description: "Count 1 and \"1\" as the same."},
			{Name: "resolve", Label: "Different items give", Type: "options", Options: compareResolves, Default: "both", Choices: []Choice{
				{Value: "both", Label: "Both versions, with what differs"}, {Value: "a", Label: "A's version"}, {Value: "b", Label: "B's version"}, {Value: "mix", Label: "A's, with B's for the differences"}}},
		}}
}

func (compareNode) Ports(*Node) ([]string, []string) {
	return []string{"in0", "in1"}, compareOutputs
}

func (compareNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "resolve", compareResolves, problem)
	rows, _ := n.Parameters["fields"].([]any)
	if n.Parameters["fields"] != nil && len(rows) == 0 {
		problem("give a field to match on")
	}
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if strings.TrimSpace(str(row["fieldA"])) == "" || strings.TrimSpace(str(row["fieldB"])) == "" {
			problem("name the field to match on in both A and B")
		}
	}
}

func (compareNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	var a, b []Item
	if len(c.Inputs) > 0 {
		a = c.Inputs[0]
	}
	if len(c.Inputs) > 1 {
		b = c.Inputs[1]
	}
	rows, _ := p["fields"].([]any)
	var fa, fb []string
	for _, r := range rows {
		row, _ := r.(map[string]any)
		fa, fb = append(fa, str(row["fieldA"])), append(fb, str(row["fieldB"]))
	}
	if len(fa) == 0 {
		return nil, fmt.Errorf("give a field to match on")
	}
	loose := boolOf(p["looseTypes"], false)
	key := func(it Item, fields []string) (string, bool) {
		parts := make([]string, len(fields))
		for i, f := range fields {
			v, ok := getField(it.JSON, f, true)
			if !ok || v == nil {
				return "", false
			}
			if loose {
				parts[i] = scalarText(v)
			} else {
				parts[i] = compactJSON(v)
			}
		}
		return strings.Join(parts, "\x00"), true
	}
	byKey := map[string][]int{}
	for j, it := range b {
		if k, ok := key(it, fb); ok {
			byKey[k] = append(byKey[k], j)
		}
	}
	skip, only := fieldNames(p["skipFields"]), fieldNames(p["onlyFields"])
	resolve := orName(str(p["resolve"]), "both")
	out := [][]Item{{}, {}, {}, {}}
	usedB := make([]bool, len(b))
	for i, it := range a {
		k, ok := key(it, fa)
		var j = -1
		if ok {
			for _, cand := range byKey[k] {
				if !usedB[cand] {
					j = cand
					break
				}
			}
		}
		if j < 0 {
			o := cloneItem(it)
			o.PairedItem = []Pair{{Item: i}}
			out[0] = append(out[0], o)
			continue
		}
		usedB[j] = true
		diff := compareItems(it.JSON, b[j].JSON, skip, only, loose)
		pairs := []Pair{{Item: i}, {Item: j, Input: 1}}
		if len(diff) == 0 {
			o := cloneItem(it)
			o.PairedItem = pairs
			out[1] = append(out[1], o)
			continue
		}
		var o Item
		switch resolve {
		case "a":
			o = cloneItem(it)
		case "b":
			o = cloneItem(b[j])
		case "mix":
			o = cloneItem(it)
			for f := range diff {
				if v, ok := getField(b[j].JSON, f, false); ok {
					o.JSON[f] = v
				}
			}
		default:
			fields := make(map[string]any, len(diff))
			for f, d := range diff {
				fields[f] = d
			}
			keys := map[string]any{}
			for n, f := range fa {
				v, _ := getField(it.JSON, f, true)
				keys[fb[n]] = v
				keys[f] = v
			}
			o = Item{JSON: map[string]any{"keys": keys, "same": sameFields(it.JSON, diff, skip), "different": fields}}
		}
		o.PairedItem = pairs
		out[2] = append(out[2], o)
	}
	for j, it := range b {
		if !usedB[j] {
			o := cloneItem(it)
			o.PairedItem = []Pair{{Item: j, Input: 1}}
			out[3] = append(out[3], o)
		}
	}
	return out, nil
}

// compareItems is the top-level fields that differ between a and b, with
// both values.
func compareItems(a, b map[string]any, skip, only []string, loose bool) map[string]any {
	names := map[string]bool{}
	for k := range a {
		names[k] = true
	}
	for k := range b {
		names[k] = true
	}
	diff := map[string]any{}
	for k := range names {
		if slices.Contains(skip, k) || len(only) > 0 && !slices.Contains(only, k) {
			continue
		}
		va, oka := a[k]
		vb, okb := b[k]
		same := oka == okb && jsonEqual(va, vb)
		if !same && loose && oka && okb {
			same = scalarText(va) == scalarText(vb)
		}
		if !same {
			diff[k] = map[string]any{"inputA": va, "inputB": vb}
		}
	}
	return diff
}

// sameFields are the fields of a that did not differ.
func sameFields(a map[string]any, diff map[string]any, skip []string) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		if _, d := diff[k]; !d && !slices.Contains(skip, k) {
			out[k] = v
		}
	}
	return out
}
