package grafana

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// num reads a JSON number (or a numeric string, as old dashboards often
// stored thresholds and axis limits as strings).
func num(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

func intOf(v any) int {
	f, _ := num(v)
	return int(f)
}

// jsonNum turns a number into the value written to JSON: whole numbers as
// integers so 10 stays 10, not 10.000000001 or "1e+01".
func jsonNum(f float64) any {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return int64(f)
	}
	return f
}

// numOrNil converts a stored axis limit ("", null, "5", 5) to a number or nil.
func numOrNil(v any) any {
	if f, ok := num(v); ok {
		return jsonNum(f)
	}
	return nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	case float64:
		return x != 0
	case int:
		return x != 0
	case string:
		return x != "" && x != "false" && x != "0"
	}
	return false
}

// boolOr reads a bool with a default when missing.
func boolOr(v any, def bool) bool {
	if v == nil {
		return def
	}
	return truthy(v)
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// ensureMap returns m[k] as a map, creating it when missing.
func ensureMap(m map[string]any, k string) map[string]any {
	if c, ok := m[k].(map[string]any); ok {
		return c
	}
	c := map[string]any{}
	m[k] = c
	return c
}

// deepCopy copies decoded JSON so edits to a copy never touch the original.
func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = deepCopy(e)
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = deepCopy(e)
		}
		return l
	case []map[string]any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = deepCopy(e)
		}
		return l
	}
	return v
}

// normalize round-trips a Go value through JSON so it has the decoded
// shape (maps, []any, json.Number).
func normalize(v any) any {
	b, err := marshal(v)
	if err != nil {
		return v
	}
	out, err := decodeAny(b)
	if err != nil {
		return v
	}
	return out
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// setProp sets a dotted field-config property ("custom.lineWidth") on a
// defaults object.
func setProp(defaults map[string]any, id string, value any) {
	parts := strings.Split(id, ".")
	m := defaults
	for _, p := range parts[:len(parts)-1] {
		m = ensureMap(m, p)
	}
	m[parts[len(parts)-1]] = value
}

func prop(id string, value any) map[string]any {
	return map[string]any{"id": id, "value": value}
}

// matcherFor turns a Grafana 6 alias or style pattern into a field matcher.
func matcherFor(alias string) map[string]any {
	if len(alias) > 2 && strings.HasPrefix(alias, "/") && strings.LastIndex(alias, "/") > 0 {
		end := strings.LastIndex(alias, "/")
		return map[string]any{"id": "byRegexp", "options": alias[1:end]}
	}
	return map[string]any{"id": "byName", "options": alias}
}
