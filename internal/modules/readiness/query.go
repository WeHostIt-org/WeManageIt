package readiness

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Query is what an inventory check asks: of the service itself, or of its
// parts, whether they meet every condition. It reads fields WeManageIt
// already keeps and can do nothing else: there is no expression to run.
type Query struct {
	// Of is service or parts.
	Of string `json:"of"`
	// PartKind limits parts to one kind of asset; "" takes every part.
	PartKind string `json:"partKind"`
	// Need is every, any or none of the parts.
	Need       string      `json:"need"`
	Conditions []Condition `json:"conditions"`
}

// Condition compares one field.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`

	re *regexp.Regexp
}

// Fields an inventory check may read. facts.<name> reads one of the facts
// collected about an asset.
var Fields = []string{"kind", "name", "key", "stage", "tier", "owner", "project", "source", "description", "tags"}

// Ops compare a field with a value; set and not-set take none.
var Ops = []string{"is", "is-not", "contains", "not-contains", "matches", "set", "not-set", "at-least", "at-most"}

var factField = regexp.MustCompile(`^facts\.[A-Za-z][A-Za-z0-9_]{0,59}$`)
var kindPattern = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)

func (q *Query) valid() error {
	switch q.Of {
	case "service":
		q.PartKind, q.Need = "", ""
	case "parts":
		if !slices.Contains([]string{"every", "any", "none"}, q.Need) {
			return errors.New("Say whether every, any or none of the parts must match")
		}
		if !kindPattern.MatchString(q.PartKind) || q.PartKind == "service" {
			return errors.New("Unknown kind of part")
		}
	default:
		return errors.New("A check asks about the service or its parts")
	}
	if len(q.Conditions) < 1 || len(q.Conditions) > 10 {
		return errors.New("Give 1 to 10 conditions")
	}
	for i := range q.Conditions {
		c := &q.Conditions[i]
		if !slices.Contains(Fields, c.Field) && !factField.MatchString(c.Field) {
			return errors.New("Unknown field: " + clip(c.Field, 60))
		}
		if !slices.Contains(Ops, c.Op) {
			return errors.New("Unknown comparison: " + clip(c.Op, 30))
		}
		if c.Op == "set" || c.Op == "not-set" {
			c.Value = ""
			continue
		}
		if c.Value == "" || len(c.Value) > 200 {
			return errors.New("A value is 1 to 200 characters")
		}
		switch c.Op {
		case "matches":
			re, err := regexp.Compile(c.Value)
			if err != nil {
				return errors.New("The pattern is not a valid regular expression")
			}
			c.re = re
		case "at-least", "at-most":
			if _, err := strconv.ParseFloat(c.Value, 64); err != nil {
				return errors.New("At least and at most compare numbers")
			}
		}
	}
	return nil
}

// Asset is what an inventory check may read of one asset: values by
// field, a list for tags and facts that hold several.
type Asset struct {
	Kind   string
	Values map[string][]string
}

// Values reads a fact as text.
func Values(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return nil
		}
		return []string{clip(x, 1000)}
	case bool:
		return []string{strconv.FormatBool(x)}
	case float64:
		return []string{strconv.FormatFloat(x, 'f', -1, 64)}
	case []any:
		var out []string
		for i, e := range x {
			if i == 200 {
				break
			}
			switch e.(type) {
			case string, bool, float64:
				out = append(out, Values(e)...)
			}
		}
		return out
	case []string:
		return x
	case int:
		return []string{strconv.Itoa(x)}
	}
	return nil
}

func (c Condition) met(a Asset) bool {
	vals := a.Values[c.Field]
	has := func(f func(string) bool) bool { return slices.ContainsFunc(vals, f) }
	low := strings.ToLower(c.Value)
	switch c.Op {
	case "set":
		return len(vals) > 0
	case "not-set":
		return len(vals) == 0
	case "is":
		return has(func(s string) bool { return strings.EqualFold(s, c.Value) })
	case "is-not":
		return !has(func(s string) bool { return strings.EqualFold(s, c.Value) })
	case "contains":
		return has(func(s string) bool { return strings.Contains(strings.ToLower(s), low) })
	case "not-contains":
		return !has(func(s string) bool { return strings.Contains(strings.ToLower(s), low) })
	case "matches":
		re := c.re
		if re == nil {
			var err error
			if re, err = regexp.Compile(c.Value); err != nil {
				return false
			}
		}
		return has(re.MatchString)
	case "at-least", "at-most":
		want, err := strconv.ParseFloat(c.Value, 64)
		return err == nil && has(func(s string) bool {
			n, err := strconv.ParseFloat(s, 64)
			return err == nil && (c.Op == "at-least" && n >= want || c.Op == "at-most" && n <= want)
		})
	}
	return false
}

// Ask answers the query for one service.
func (q Query) Ask(service Asset, parts []Asset) Answer {
	match := func(a Asset) bool {
		for _, c := range q.Conditions {
			if !c.met(a) {
				return false
			}
		}
		return true
	}
	if q.Of == "service" {
		if match(service) {
			return Answer{Pass, "It meets every condition"}
		}
		return Answer{Fail, "It does not meet every condition"}
	}
	total, matched := 0, 0
	for _, p := range parts {
		if q.PartKind != "" && p.Kind != q.PartKind {
			continue
		}
		total++
		if match(p) {
			matched++
		}
	}
	if total == 0 {
		return Answer{NotApplicable, "It has no such part"}
	}
	ok := matched == total
	switch q.Need {
	case "any":
		ok = matched > 0
	case "none":
		ok = matched == 0
	}
	state := Fail
	if ok {
		state = Pass
	}
	return Answer{state, fmt.Sprintf("%d of %s %s the conditions", matched, plural(total, "part", "parts"), map[bool]string{true: "meets", false: "meet"}[matched == 1])}
}
