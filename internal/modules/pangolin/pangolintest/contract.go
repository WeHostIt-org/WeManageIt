package pangolintest

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The contract is Pangolin 1.24.0's published OpenAPI document, pruned to
// the routes WeManageIt uses. Every request to the stand-in is checked
// against it, as Pangolin validates requests: the route and method exist,
// query parameters are declared, and bodies match their schemas.
//
//go:embed openapi-1.24.0.json
var contractJSON []byte

type contractParam struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}

type contractOperation struct {
	Parameters  []contractParam `json:"parameters"`
	RequestBody *struct {
		Content map[string]struct {
			Schema map[string]any `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

var contract struct {
	Paths map[string]map[string]contractOperation `json:"paths"`
}

func init() {
	if err := json.Unmarshal(contractJSON, &contract); err != nil {
		panic(err)
	}
}

// checkContract returns what in a request breaks the contract, or "".
func checkContract(method, path string, query url.Values, body []byte) string {
	var op *contractOperation
	for template, ops := range contract.Paths {
		if _, matched := match(template, path); !matched {
			continue
		}
		if o, found := ops[strings.ToLower(method)]; found {
			op = &o
		}
	}
	if op == nil {
		return fmt.Sprintf("no %s %s in Pangolin 1.24.0's Integration API", method, path)
	}
	declared := map[string]bool{}
	for _, p := range op.Parameters {
		if p.In != "query" {
			continue
		}
		declared[p.Name] = true
		if p.Required && query.Get(p.Name) == "" {
			return "query parameter " + p.Name + " is required"
		}
	}
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !declared[k] {
			return fmt.Sprintf("%s %s has no query parameter %q", method, path, k)
		}
	}
	trimmed := strings.TrimSpace(string(body))
	if op.RequestBody == nil {
		if trimmed != "" && trimmed != "null" {
			return method + " " + path + " takes no body"
		}
		return ""
	}
	schema := op.RequestBody.Content["application/json"].Schema
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return "the body is not JSON"
	}
	if problems := validate(schema, value, "body", nil); len(problems) > 0 {
		return strings.Join(problems, "; ")
	}
	return ""
}

// validate checks a value against a JSON schema. allowed widens the
// properties an object may have, for allOf branches.
func validate(schema map[string]any, v any, at string, allowed map[string]bool) []string {
	if v == nil {
		if nullable, _ := schema["nullable"].(bool); nullable {
			return nil
		}
		if enum, ok := schema["enum"].([]any); ok && slices.Contains(enum, nil) {
			return nil
		}
	}
	if branches, ok := schema["anyOf"].([]any); ok {
		var first []string
		for _, b := range branches {
			problems := validate(b.(map[string]any), v, at, allowed)
			if len(problems) == 0 {
				return nil
			}
			if first == nil {
				first = problems
			}
		}
		return append([]string{at + " matches none of its alternatives"}, first...)
	}
	if branches, ok := schema["allOf"].([]any); ok {
		names := map[string]bool{}
		for k := range allowed {
			names[k] = true
		}
		for _, b := range branches {
			if props, ok := b.(map[string]any)["properties"].(map[string]any); ok {
				for k := range props {
					names[k] = true
				}
			}
		}
		problems := []string{}
		for _, b := range branches {
			problems = append(problems, validate(b.(map[string]any), v, at, names)...)
		}
		return problems
	}
	problems := []string{}
	if enum, ok := schema["enum"].([]any); ok && !slices.Contains(enum, v) {
		return []string{fmt.Sprintf("%s is %v, not one of %v", at, v, enum)}
	}
	switch schema["type"] {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return []string{at + " must be an object"}
		}
		props, _ := schema["properties"].(map[string]any)
		if required, ok := schema["required"].([]any); ok {
			for _, r := range required {
				if _, present := obj[r.(string)]; !present {
					problems = append(problems, fmt.Sprintf("%s.%s is required", at, r))
				}
			}
		}
		closed := schema["additionalProperties"] == false
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if p, known := props[k].(map[string]any); known {
				problems = append(problems, validate(p, obj[k], at+"."+k, nil)...)
			} else if closed && !allowed[k] {
				problems = append(problems, fmt.Sprintf("%s has no field %q", at, k))
			}
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return []string{at + " must be an array"}
		}
		if items, ok := schema["items"].(map[string]any); ok {
			for i, item := range arr {
				problems = append(problems, validate(items, item, fmt.Sprintf("%s[%d]", at, i), nil)...)
			}
		}
	case "string":
		s, ok := v.(string)
		if !ok {
			return []string{at + " must be a string"}
		}
		if n, ok := schema["minLength"].(float64); ok && float64(len([]rune(s))) < n {
			problems = append(problems, fmt.Sprintf("%s is shorter than %v", at, n))
		}
		if n, ok := schema["maxLength"].(float64); ok && float64(len([]rune(s))) > n {
			problems = append(problems, fmt.Sprintf("%s is longer than %v", at, n))
		}
		if p, ok := schema["pattern"].(string); ok {
			if re, err := regexp.Compile(p); err == nil && !re.MatchString(s) {
				problems = append(problems, fmt.Sprintf("%s does not match %s", at, p))
			}
		}
	case "integer", "number":
		n, ok := v.(float64)
		if !ok || (schema["type"] == "integer" && n != math.Trunc(n)) {
			return []string{fmt.Sprintf("%s must be an %v", at, schema["type"])}
		}
		if min, ok := schema["minimum"].(float64); ok {
			if exclusive, _ := schema["exclusiveMinimum"].(bool); (exclusive && n <= min) || n < min {
				problems = append(problems, fmt.Sprintf("%s is below %v", at, min))
			}
		}
		if max, ok := schema["maximum"].(float64); ok && n > max {
			problems = append(problems, fmt.Sprintf("%s is above %v", at, max))
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return []string{at + " must be a boolean"}
		}
	}
	return problems
}
