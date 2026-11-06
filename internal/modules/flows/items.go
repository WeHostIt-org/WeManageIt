package flows

import (
	"encoding/json"
	"fmt"
)

// Item is what graph nodes pass along their edges: a JSON object, the
// binary files that go with it, and the input items it came from.
type Item struct {
	JSON       map[string]any       `json:"json"`
	Binary     map[string]BinaryRef `json:"binary,omitempty"`
	PairedItem []Pair               `json:"pairedItem,omitempty"`
}

// BinaryRef names a file in the binary store (MR 17); items carry only the
// reference.
type BinaryRef struct {
	ID       string `json:"id"`
	MimeType string `json:"mimeType,omitempty"`
	FileName string `json:"fileName,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// Pair is the input item an item came from: its index, on which input.
type Pair struct {
	Item  int `json:"item"`
	Input int `json:"input,omitempty"`
}

const (
	maxNodeItems = 10000
	maxItemBytes = 1 << 20
	maxRunItems  = 64 << 20
)

// itemsOf turns a value an Action, script or plugin returned into items:
// an object is one item, a list of objects one item each, and anything
// else one item {result: value}.
func itemsOf(v any) []Item {
	switch x := v.(type) {
	case nil:
		return []Item{}
	case map[string]any:
		return []Item{{JSON: x}}
	case []any:
		out := make([]Item, 0, len(x))
		for _, e := range x {
			obj, ok := e.(map[string]any)
			if !ok {
				return []Item{{JSON: map[string]any{"result": v}}}
			}
			out = append(out, Item{JSON: obj})
		}
		return out
	}
	return []Item{{JSON: map[string]any{"result": v}}}
}

// jsonOf lists items' JSON.
func jsonOf(items []Item) []any {
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = it.JSON
	}
	return out
}

// legacyOf is what a node's output reads as in OpenFlow-style expressions
// (results.x, previous_result): its raw value when it returned one, else
// its first output's JSON, one item as an object.
func legacyOf(rec *nodeRec) any {
	if rec == nil {
		return nil
	}
	if rec.hasLegacy {
		return rec.legacy
	}
	if len(rec.outputs) == 0 {
		return nil
	}
	first := rec.outputs[0]
	if len(first) == 1 {
		return first[0].JSON
	}
	return jsonOf(first)
}

// cloneItem copies an item's JSON one level deep, so a node that changes
// it does not change its input's.
func cloneItem(it Item) Item {
	j := make(map[string]any, len(it.JSON)+1)
	for k, v := range it.JSON {
		j[k] = v
	}
	return Item{JSON: j, Binary: it.Binary, PairedItem: it.PairedItem}
}

// normalizeItems checks a node's output and fills in what it left out:
// empty JSON and, where the counts allow, the pairing.
func normalizeItems(out [][]Item, inputs [][]Item) ([][]Item, int, error) {
	size := 0
	for h := range out {
		if len(out[h]) > maxNodeItems {
			return nil, 0, fmt.Errorf("a node can output at most %d items; this one gave %d", maxNodeItems, len(out[h]))
		}
		for i := range out[h] {
			it := &out[h][i]
			if it.JSON == nil {
				it.JSON = map[string]any{}
			}
			if it.PairedItem == nil && len(inputs) > 0 {
				switch {
				case len(inputs[0]) == len(out[h]):
					it.PairedItem = []Pair{{Item: i}}
				case len(inputs[0]) == 1:
					it.PairedItem = []Pair{{Item: 0}}
				}
			}
			b, err := json.Marshal(it)
			if err != nil {
				return nil, 0, fmt.Errorf("item %d is not JSON: %w", i, err)
			}
			if len(b) > maxItemBytes {
				return nil, 0, fmt.Errorf("item %d is %d bytes; an item is at most 1 MiB (larger files belong in binary data)", i, len(b))
			}
			size += len(b)
		}
	}
	return out, size, nil
}
