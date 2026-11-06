package flows

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Conditions are what If, Filter and Switch test items with: a list of
// {left, operator, right}, combined with all (and) or any (or). Left and
// right are values or expressions, evaluated per item before the test.
// Operators are type:operation, such as string:contains or number:gt.
//
//	{"combinator": "and", "ignoreCase": false, "looseTypes": false,
//	 "conditions": [{"left": "{{ $json.status }}", "operator": "string:equals", "right": "open"}]}

// conditionOperators are the operators, by type; unary ones take no
// right-hand value.
var conditionOperators = map[string][]string{
	"string":  {"equals", "notEquals", "contains", "notContains", "startsWith", "notStartsWith", "endsWith", "notEndsWith", "regex", "notRegex", "empty", "notEmpty"},
	"number":  {"equals", "notEquals", "gt", "gte", "lt", "lte", "empty", "notEmpty"},
	"date":    {"equals", "notEquals", "before", "beforeOrEqual", "after", "afterOrEqual", "empty", "notEmpty"},
	"boolean": {"true", "false", "equals", "notEquals", "empty", "notEmpty"},
	"array":   {"contains", "notContains", "lengthEquals", "lengthNotEquals", "lengthGt", "lengthGte", "lengthLt", "lengthLte", "empty", "notEmpty"},
	"object":  {"empty", "notEmpty"},
	"any":     {"exists", "notExists"},
}

var unaryOperators = map[string]bool{"empty": true, "notEmpty": true, "true": true, "false": true, "exists": true, "notExists": true}

// conditionsHelp describes a conditions parameter.
const conditionsHelp = "Each condition compares a value with another; they combine with all (and) or any (or)."

func conditionsSpec(name, label string, when map[string][]any) ParamSpec {
	return ParamSpec{Name: name, Label: label, Type: "conditions", Required: true, Description: conditionsHelp, ShowWhen: when}
}

// conditionSet is a parsed conditions parameter.
type conditionSet struct {
	any        bool
	ignoreCase bool
	loose      bool
	list       []condition
}

type condition struct {
	left, right any
	typ, op     string
}

// parseConditions reads a conditions parameter's value (evaluated or
// not).
func parseConditions(v any) (conditionSet, error) {
	var cs conditionSet
	m, ok := v.(map[string]any)
	if !ok {
		return cs, fmt.Errorf("conditions are an object with a list of conditions")
	}
	switch c := str(m["combinator"]); c {
	case "", "and", "all":
	case "or", "any":
		cs.any = true
	default:
		return cs, fmt.Errorf("combine conditions with and or or, not %q", c)
	}
	cs.ignoreCase, _ = m["ignoreCase"].(bool)
	cs.loose, _ = m["looseTypes"].(bool)
	list, _ := m["conditions"].([]any)
	if len(list) == 0 {
		return cs, fmt.Errorf("add at least one condition")
	}
	if len(list) > 100 {
		return cs, fmt.Errorf("use at most 100 conditions")
	}
	for i, e := range list {
		row, ok := e.(map[string]any)
		if !ok {
			return cs, fmt.Errorf("condition %d is not an object", i+1)
		}
		typ, op, found := strings.Cut(str(row["operator"]), ":")
		if !found || !slices.Contains(conditionOperators[typ], op) {
			return cs, fmt.Errorf("condition %d: unknown operator %q", i+1, str(row["operator"]))
		}
		cs.list = append(cs.list, condition{left: row["left"], right: row["right"], typ: typ, op: op})
	}
	return cs, nil
}

// checkConditions reports what is wrong with a node's conditions
// parameter, before expressions are evaluated.
func checkConditions(v any, problem func(string, ...any)) {
	cs, err := parseConditions(v)
	if err != nil {
		problem("%v", err)
		return
	}
	for i, c := range cs.list {
		if (c.op == "regex" || c.op == "notRegex") && !strings.Contains(str(c.right), "{{") {
			if _, err := regexp.Compile(str(c.right)); err != nil {
				problem("condition %d: the regular expression does not compile: %v", i+1, err)
			}
		}
	}
}

// test says whether an item's evaluated conditions hold.
func (cs conditionSet) test() (bool, error) {
	for i, c := range cs.list {
		ok, err := c.test(cs.ignoreCase, cs.loose)
		if err != nil {
			return false, fmt.Errorf("condition %d: %w", i+1, err)
		}
		if cs.any && ok {
			return true, nil
		}
		if !cs.any && !ok {
			return false, nil
		}
	}
	return !cs.any, nil
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	case float64:
		return math.IsNaN(x)
	}
	return false
}

func (c condition) test(ignoreCase, loose bool) (bool, error) {
	switch c.op {
	case "exists":
		return c.left != nil, nil
	case "notExists":
		return c.left == nil, nil
	case "empty":
		return isEmpty(c.left), nil
	case "notEmpty":
		return !isEmpty(c.left), nil
	}
	switch c.typ {
	case "string":
		l, err := asString(c.left, loose)
		if err != nil {
			return false, err
		}
		r, err := asString(c.right, loose)
		if err != nil {
			return false, err
		}
		if ignoreCase && c.op != "regex" && c.op != "notRegex" {
			l, r = strings.ToLower(l), strings.ToLower(r)
		}
		switch c.op {
		case "equals":
			return l == r, nil
		case "notEquals":
			return l != r, nil
		case "contains":
			return strings.Contains(l, r), nil
		case "notContains":
			return !strings.Contains(l, r), nil
		case "startsWith":
			return strings.HasPrefix(l, r), nil
		case "notStartsWith":
			return !strings.HasPrefix(l, r), nil
		case "endsWith":
			return strings.HasSuffix(l, r), nil
		case "notEndsWith":
			return !strings.HasSuffix(l, r), nil
		case "regex", "notRegex":
			if ignoreCase {
				r = "(?i)" + r
			}
			re, err := regexp.Compile(r)
			if err != nil {
				return false, fmt.Errorf("the regular expression does not compile: %v", err)
			}
			return re.MatchString(l) == (c.op == "regex"), nil
		}
	case "number":
		l, err := asNumber(c.left, loose)
		if err != nil {
			return false, err
		}
		r, err := asNumber(c.right, loose)
		if err != nil {
			return false, err
		}
		switch c.op {
		case "equals":
			return l == r, nil
		case "notEquals":
			return l != r, nil
		case "gt":
			return l > r, nil
		case "gte":
			return l >= r, nil
		case "lt":
			return l < r, nil
		case "lte":
			return l <= r, nil
		}
	case "date":
		l, err := asTime(c.left)
		if err != nil {
			return false, err
		}
		r, err := asTime(c.right)
		if err != nil {
			return false, err
		}
		switch c.op {
		case "equals":
			return l.Equal(r), nil
		case "notEquals":
			return !l.Equal(r), nil
		case "before":
			return l.Before(r), nil
		case "beforeOrEqual":
			return !l.After(r), nil
		case "after":
			return l.After(r), nil
		case "afterOrEqual":
			return !l.Before(r), nil
		}
	case "boolean":
		l, err := asBool(c.left, loose)
		if err != nil {
			return false, err
		}
		switch c.op {
		case "true":
			return l, nil
		case "false":
			return !l, nil
		}
		r, err := asBool(c.right, loose)
		if err != nil {
			return false, err
		}
		return (l == r) == (c.op == "equals"), nil
	case "array":
		l, ok := c.left.([]any)
		if !ok {
			if c.left == nil {
				l = []any{}
			} else {
				return false, fmt.Errorf("%s is not a list", describe(c.left))
			}
		}
		if c.op == "contains" || c.op == "notContains" {
			found := slices.ContainsFunc(l, func(e any) bool { return same(e, c.right, ignoreCase) })
			return found == (c.op == "contains"), nil
		}
		r, err := asNumber(c.right, true)
		if err != nil {
			return false, err
		}
		n := float64(len(l))
		switch c.op {
		case "lengthEquals":
			return n == r, nil
		case "lengthNotEquals":
			return n != r, nil
		case "lengthGt":
			return n > r, nil
		case "lengthGte":
			return n >= r, nil
		case "lengthLt":
			return n < r, nil
		case "lengthLte":
			return n <= r, nil
		}
	}
	return false, fmt.Errorf("unknown operator %s:%s", c.typ, c.op)
}

func describe(v any) string {
	switch v.(type) {
	case nil:
		return "nothing"
	case string:
		return fmt.Sprintf("the text %q", str(v))
	case float64:
		return "the number " + str(v)
	case bool:
		return "a true/false value"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("a %T", v)
}

func asString(v any, loose bool) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	}
	if loose {
		return str(v), nil
	}
	return "", fmt.Errorf("%s is not text; turn on loose types to convert it", describe(v))
}

func asNumber(v any, loose bool) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	}
	if loose {
		if b, ok := v.(bool); ok {
			if b {
				return 1, nil
			}
			return 0, nil
		}
		if f, ok := num(v); ok {
			return f, nil
		}
	}
	return 0, fmt.Errorf("%s is not a number%s", describe(v), map[bool]string{true: "", false: "; turn on loose types to convert it"}[loose])
}

func asBool(v any, loose bool) (bool, error) {
	if b, ok := v.(bool); ok {
		return b, nil
	}
	if loose {
		switch strings.ToLower(strings.TrimSpace(str(v))) {
		case "true", "1", "yes", "on":
			return true, nil
		case "false", "0", "no", "off", "":
			return false, nil
		}
	}
	return false, fmt.Errorf("%s is not true or false%s", describe(v), map[bool]string{true: "", false: "; turn on loose types to convert it"}[loose])
}

// asTime reads a date: an ISO 8601 text, a date-only text, or Unix
// milliseconds.
func asTime(v any) (time.Time, error) {
	switch x := v.(type) {
	case float64:
		return time.UnixMilli(int64(x)).UTC(), nil
	case string:
		if t, ok := parseDate(x, time.UTC); ok {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s is not a date", describe(v))
}

// dateLayouts are the text dates nodes read, most specific first.
var dateLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", time.RFC1123Z, time.RFC1123}

// parseDate reads a text date; one without an offset is in zone.
func parseDate(s string, zone *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.ParseInLocation(l, s, zone); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// same compares two JSON values, text optionally without case.
func same(a, b any, ignoreCase bool) bool {
	if sa, ok := a.(string); ok {
		if sb, ok := b.(string); ok {
			if ignoreCase {
				return strings.EqualFold(sa, sb)
			}
			return sa == sb
		}
	}
	return str(a) == str(b)
}

// itemConditions evaluates a node's conditions parameter for input item
// i and tests it.
func (c *NodeCall) itemConditions(name string, i int) (bool, error) {
	p, err := c.ParamsFor(i)
	if err != nil {
		return false, err
	}
	cs, err := parseConditions(p[name])
	if err != nil {
		return false, err
	}
	return cs.test()
}
