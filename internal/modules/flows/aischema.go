package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The AI Agent's JSON replies (docs/FLOWS-AI.md) are checked against the
// node's JSON schema here, whichever way the model was asked for them. The
// checker covers the parts of JSON Schema that reply shapes use: type
// (one or a list), enum, const, properties, required,
// additionalProperties, items, prefixItems, the length, size and range
// keywords, pattern, and allOf, anyOf and oneOf. Keywords it does not know,
// such as format, $ref and description, are ignored.

// maxSchemaDepth stops a schema or reply nested past reason.
const maxSchemaDepth = 64

// schemaError is a reply that does not fit, at a path such as $.items[2].
type schemaError struct {
	path, msg string
}

func (e *schemaError) Error() string { return e.path + ": " + e.msg }

// checkJSONSchema checks v against schema.
func checkJSONSchema(schema map[string]any, v any) error {
	return checkSchemaAt(schema, v, "$", 0)
}

func checkSchemaAt(schema map[string]any, v any, path string, depth int) error {
	if depth > maxSchemaDepth {
		return &schemaError{path, "is nested too deeply"}
	}
	if schema == nil {
		return nil
	}
	fail := func(format string, args ...any) error { return &schemaError{path, fmt.Sprintf(format, args...)} }
	if t, ok := schema["type"]; ok {
		types := schemaTypes(t)
		if len(types) > 0 && !slices.ContainsFunc(types, func(want string) bool { return want == "null" && v == nil || v != nil && jsonTypeIs(v, want) }) {
			return fail("should be %s, not %s", strings.Join(types, " or "), jsonTypeName(v))
		}
	}
	if c, ok := schema["const"]; ok && !jsonEqual(c, v) {
		return fail("should be %s", compactJSON(c))
	}
	if e, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(e, func(x any) bool { return jsonEqual(x, v) }) {
		vals := make([]string, len(e))
		for i, x := range e {
			vals[i] = compactJSON(x)
		}
		return fail("should be one of %s", strings.Join(vals, ", "))
	}
	switch x := v.(type) {
	case string:
		n := utf8.RuneCountInString(x)
		if m, ok := num(schema["minLength"]); ok && float64(n) < m {
			return fail("should be at least %v characters", m)
		}
		if m, ok := num(schema["maxLength"]); ok && float64(n) > m {
			return fail("should be at most %v characters", m)
		}
		if p, ok := schema["pattern"].(string); ok && p != "" {
			re, err := regexp.Compile(p)
			if err == nil && !re.MatchString(x) {
				return fail("should match %s", p)
			}
		}
	case float64:
		if m, ok := num(schema["minimum"]); ok && x < m {
			return fail("should be at least %v", m)
		}
		if m, ok := num(schema["maximum"]); ok && x > m {
			return fail("should be at most %v", m)
		}
		if m, ok := num(schema["exclusiveMinimum"]); ok && x <= m {
			return fail("should be more than %v", m)
		}
		if m, ok := num(schema["exclusiveMaximum"]); ok && x >= m {
			return fail("should be less than %v", m)
		}
		if m, ok := num(schema["multipleOf"]); ok && m > 0 {
			if q := x / m; math.Abs(q-math.Round(q)) > 1e-9 {
				return fail("should be a multiple of %v", m)
			}
		}
	case []any:
		if m, ok := num(schema["minItems"]); ok && float64(len(x)) < m {
			return fail("should have at least %v items", m)
		}
		if m, ok := num(schema["maxItems"]); ok && float64(len(x)) > m {
			return fail("should have at most %v items", m)
		}
		if u, _ := schema["uniqueItems"].(bool); u {
			for i := range x {
				for j := i + 1; j < len(x); j++ {
					if jsonEqual(x[i], x[j]) {
						return fail("should not repeat items (%d and %d are the same)", i, j)
					}
				}
			}
		}
		prefix, _ := schema["prefixItems"].([]any)
		for i, e := range x {
			var s map[string]any
			if i < len(prefix) {
				s, _ = prefix[i].(map[string]any)
			} else {
				s, _ = schema["items"].(map[string]any)
			}
			if err := checkSchemaAt(s, e, fmt.Sprintf("%s[%d]", path, i), depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, k := range schemaRequired(schema) {
			if _, ok := x[k]; !ok {
				return fail("needs %s", k)
			}
		}
		if m, ok := num(schema["minProperties"]); ok && float64(len(x)) < m {
			return fail("should have at least %v properties", m)
		}
		if m, ok := num(schema["maxProperties"]); ok && float64(len(x)) > m {
			return fail("should have at most %v properties", m)
		}
		props, _ := schema["properties"].(map[string]any)
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			at := path + "." + k
			if ps, ok := props[k].(map[string]any); ok {
				if err := checkSchemaAt(ps, x[k], at, depth+1); err != nil {
					return err
				}
				continue
			}
			switch ap := schema["additionalProperties"].(type) {
			case bool:
				if !ap {
					return fail("has %s, which the schema does not allow", k)
				}
			case map[string]any:
				if err := checkSchemaAt(ap, x[k], at, depth+1); err != nil {
					return err
				}
			}
		}
	}
	if all, ok := schema["allOf"].([]any); ok {
		for _, s := range all {
			sm, _ := s.(map[string]any)
			if err := checkSchemaAt(sm, v, path, depth+1); err != nil {
				return err
			}
		}
	}
	if anyOf, ok := schema["anyOf"].([]any); ok && len(anyOf) > 0 {
		var first error
		for _, s := range anyOf {
			sm, _ := s.(map[string]any)
			err := checkSchemaAt(sm, v, path, depth+1)
			if err == nil {
				first = nil
				break
			}
			if first == nil {
				first = err
			}
		}
		if first != nil {
			return fail("fits none of its choices (first: %v)", first)
		}
	}
	if oneOf, ok := schema["oneOf"].([]any); ok && len(oneOf) > 0 {
		fits := 0
		for _, s := range oneOf {
			sm, _ := s.(map[string]any)
			if checkSchemaAt(sm, v, path, depth+1) == nil {
				fits++
			}
		}
		if fits != 1 {
			return fail("should fit exactly one of its choices, not %d", fits)
		}
	}
	return nil
}

// schemaTypes reads type, one name or a list.
func schemaTypes(t any) []string {
	switch x := t.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return x
	}
	return nil
}

func schemaRequired(schema map[string]any) []string {
	return schemaTypes(schema["required"])
}

func jsonTypeName(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case float64:
		if x == math.Trunc(x) {
			return "an integer"
		}
		return "a number"
	case bool:
		return "a boolean"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", v)
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func compactJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// checkReplySchema checks a node's JSON schema when it is saved: an
// object with a type, small enough to send with every call.
func checkReplySchema(v any) error {
	s, ok := v.(map[string]any)
	if !ok {
		return errors.New("give the JSON reply's schema as an object")
	}
	if len(schemaTypes(s["type"])) == 0 && s["anyOf"] == nil && s["oneOf"] == nil {
		return errors.New("the JSON schema needs a type, such as object")
	}
	if b, _ := json.Marshal(s); len(b) > 64<<10 {
		return errors.New("the JSON schema is over 64 KiB")
	}
	return nil
}

// parseJSONReply reads a model's text reply as JSON: the whole reply, or
// the JSON inside a ```json fence, or from the first { or [ to its last
// match, for models that add words around it.
func parseJSONReply(text string) (any, error) {
	t := strings.TrimSpace(text)
	var v any
	if json.Unmarshal([]byte(t), &v) == nil {
		return v, nil
	}
	if i := strings.Index(t, "```"); i >= 0 {
		rest := t[i+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if j := strings.Index(rest, "```"); j >= 0 && json.Unmarshal([]byte(strings.TrimSpace(rest[:j])), &v) == nil {
			return v, nil
		}
	}
	for _, pair := range [][2]string{{"{", "}"}, {"[", "]"}} {
		i, j := strings.Index(t, pair[0]), strings.LastIndex(t, pair[1])
		if i >= 0 && j > i && json.Unmarshal([]byte(t[i:j+1]), &v) == nil {
			return v, nil
		}
	}
	if t == "" {
		return nil, errors.New("the reply is empty")
	}
	return nil, errors.New("the reply is not JSON")
}
