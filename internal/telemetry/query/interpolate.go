package query

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Var is a dashboard variable's current value: one or many texts.
type Var struct {
	Values []string `json:"values"`
	// All is set when "All" was chosen; AllValue replaces the list when set.
	All      bool   `json:"all,omitempty"`
	AllValue string `json:"allValue,omitempty"`
}

// Vars are variables by name.
type Vars map[string]Var

var varRef = regexp.MustCompile(`\$\{([a-zA-Z0-9_.]+)(?::([a-zA-Z0-9_]+))?\}|\[\[([a-zA-Z0-9_.]+)(?::([a-zA-Z0-9_]+))?\]\]|\$([a-zA-Z0-9_]+)`)

// Dialect says how values are escaped when no format is named.
type Dialect string

const (
	DialectPromQL Dialect = "promql" // regex alternatives, escaped
	DialectLogQL  Dialect = "logql"
	DialectSQL    Dialect = "sql" // quoted and escaped
	DialectLucene Dialect = "lucene"
	DialectRaw    Dialect = "raw"
	DialectGlob   Dialect = "glob" // Graphite: {a,b}
)

// Globals computes the built-in variables for a range and interval.
func Globals(from, to time.Time, interval, scrape time.Duration, dashboard, user string) Vars {
	rate := 4 * scrape
	if rate < interval+scrape {
		rate = interval + scrape
	}
	if scrape <= 0 {
		rate = 4 * 15 * time.Second
		if rate < interval+15*time.Second {
			rate = interval + 15*time.Second
		}
	}
	rng := to.Sub(from)
	one := func(s string) Var { return Var{Values: []string{s}} }
	return Vars{
		"__interval":         one(promDuration(interval)),
		"__interval_ms":      one(strconv.FormatInt(interval.Milliseconds(), 10)),
		"__rate_interval":    one(promDuration(rate)),
		"__rate_interval_ms": one(strconv.FormatInt(rate.Milliseconds(), 10)),
		"__range":            one(promDuration(rng)),
		"__range_s":          one(strconv.FormatInt(int64(rng.Seconds()), 10)),
		"__range_ms":         one(strconv.FormatInt(rng.Milliseconds(), 10)),
		"__from":             one(strconv.FormatInt(from.UnixMilli(), 10)),
		"__to":               one(strconv.FormatInt(to.UnixMilli(), 10)),
		"__dashboard":        one(dashboard),
		"__user.login":       one(user),
		"__org":              one("1"),
		"__org.name":         one("WeManageIt"),
		"timeFilter":         one(fmt.Sprintf("time >= %dms and time <= %dms", from.UnixMilli(), to.UnixMilli())),
	}
}

func promDuration(d time.Duration) string {
	if d <= 0 {
		return "1s"
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

// Interpolate replaces variable references in text. Unknown variables are
// left as written.
func Interpolate(text string, vars Vars, dialect Dialect, from, to time.Time) (string, error) {
	var ferr error
	out := varRef.ReplaceAllStringFunc(text, func(m string) string {
		sub := varRef.FindStringSubmatch(m)
		name, format := sub[1], sub[2]
		if name == "" {
			name, format = sub[3], sub[4]
		}
		if name == "" {
			name = sub[5]
		}
		v, ok := vars[name]
		if !ok {
			// $__from:date and friends use the colon syntax on globals only.
			return m
		}
		vals := v.Values
		if v.All && v.AllValue != "" {
			if format == "" {
				return v.AllValue
			}
			vals = []string{v.AllValue}
		}
		s, err := formatValues(vals, format, dialect, name, from, to)
		if err != nil {
			ferr = err
			return m
		}
		return s
	})
	return out, ferr
}

func formatValues(vals []string, format string, dialect Dialect, name string, from, to time.Time) (string, error) {
	if format == "" {
		switch dialect {
		case DialectSQL:
			format = "sqlstring"
		case DialectLucene:
			format = "lucene"
		case DialectGlob:
			format = "glob"
		case DialectPromQL, DialectLogQL:
			if len(vals) == 1 {
				return regexpEscape(vals[0]), nil
			}
			format = "regex"
		default:
			format = "csv"
		}
	}
	switch format {
	case "csv":
		return strings.Join(vals, ","), nil
	case "pipe":
		return strings.Join(vals, "|"), nil
	case "regex":
		esc := make([]string, len(vals))
		for i, v := range vals {
			esc[i] = regexpEscape(v)
		}
		if len(esc) == 1 {
			return esc[0], nil
		}
		return "(" + strings.Join(esc, "|") + ")", nil
	case "json":
		b, _ := json.Marshal(vals)
		if len(vals) == 1 {
			b, _ = json.Marshal(vals[0])
		}
		return string(b), nil
	case "sqlstring", "singlequote":
		q := make([]string, len(vals))
		for i, v := range vals {
			q[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
		}
		return strings.Join(q, ","), nil
	case "doublequote":
		q := make([]string, len(vals))
		for i, v := range vals {
			q[i] = `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
		}
		return strings.Join(q, ","), nil
	case "lucene":
		q := make([]string, len(vals))
		for i, v := range vals {
			q[i] = `"` + luceneEscape(v) + `"`
		}
		if len(q) == 1 {
			return q[0], nil
		}
		return "(" + strings.Join(q, " OR ") + ")", nil
	case "glob":
		if len(vals) == 1 {
			return vals[0], nil
		}
		return "{" + strings.Join(vals, ",") + "}", nil
	case "queryparam":
		parts := make([]string, len(vals))
		for i, v := range vals {
			parts[i] = "var-" + url.QueryEscape(name) + "=" + url.QueryEscape(v)
		}
		return strings.Join(parts, "&"), nil
	case "percentencode":
		return url.QueryEscape(strings.Join(vals, ",")), nil
	case "raw", "text":
		return strings.Join(vals, ","), nil
	case "date":
		if len(vals) == 1 {
			if ms, err := strconv.ParseInt(vals[0], 10, 64); err == nil {
				return time.UnixMilli(ms).UTC().Format(time.RFC3339), nil
			}
		}
		return strings.Join(vals, ","), nil
	}
	return "", fmt.Errorf("unknown variable format %q", format)
}

func regexpEscape(s string) string { return regexp.QuoteMeta(s) }

func luceneEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

// Merge returns a with b's values added (b wins).
func Merge(a, b Vars) Vars {
	out := Vars{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// Names lists variable names, sorted (for errors and tests).
func (v Vars) Names() []string {
	out := make([]string, 0, len(v))
	for k := range v {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
