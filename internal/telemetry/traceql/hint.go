package traceql

import (
	"time"

	"wemanageit/internal/telemetry/model"
)

// Hint is what the store can filter on to find candidate traces: a trace
// matches the query only if one of its spans matches all of these.
type Hint struct {
	Service, Name, Environment string
	MinDuration, MaxDuration   time.Duration
	ErrorsOnly                 bool
	Attrs, Resource            map[string]string
	// Exact is true when the store search alone answers the query, so the
	// spans need not be read.
	Exact bool
	n     int
}

// Hint returns the narrowest store filter that keeps every matching trace.
func (q *Query) Hint() Hint {
	var best Hint
	for _, f := range required(q.Expr) {
		h := hintOf(f.Cond)
		if h.n > best.n || best.n == 0 && !best.Exact {
			best = h
		}
	}
	_, single := q.Expr.(*Filter)
	best.Exact = best.Exact && single && len(q.Pipeline) == 0
	return best
}

// required lists filters that must match some span for the query to match.
func required(e SetExpr) []*Filter {
	switch x := e.(type) {
	case *Filter:
		return []*Filter{x}
	case *SetOp:
		if x.Op == "||" {
			return nil
		}
		return append(required(x.L), required(x.R)...)
	}
	return nil
}

func hintOf(c Cond) Hint {
	h := Hint{Exact: true}
	var conds []Cond
	var flat func(Cond)
	flat = func(c Cond) {
		if a, ok := c.(*And); ok {
			flat(a.L)
			flat(a.R)
			return
		}
		conds = append(conds, c)
	}
	flat(c)
	for _, c := range conds {
		if _, ok := c.(True); ok {
			continue
		}
		x, ok := c.(*Compare)
		if !ok || !h.push(x) {
			h.Exact = false
		}
	}
	return h
}

func (h *Hint) push(c *Compare) bool {
	v := c.Value
	set := func(dst *string) bool {
		if *dst != "" || v.Kind != "string" {
			return false
		}
		*dst = v.Str
		h.n++
		return true
	}
	if c.Op == "=" {
		switch {
		case c.Attr == "resource.service.name":
			return set(&h.Service)
		case c.Attr == "resource."+model.Environment:
			return set(&h.Environment)
		case intrinsics[c.Attr] == "name":
			return set(&h.Name)
		case intrinsics[c.Attr] == "status" && v.Str == "error":
			h.ErrorsOnly = true
			h.n++
			return true
		case len(c.Attr) > 9 && c.Attr[:9] == "resource." && v.Kind == "string":
			return putMap(&h.Resource, c.Attr[9:], v.Str, &h.n)
		case len(c.Attr) > 5 && c.Attr[:5] == "span." && v.Kind == "string":
			return putMap(&h.Attrs, c.Attr[5:], v.Str, &h.n)
		}
		return false
	}
	if intrinsics[c.Attr] == "duration" && v.Kind == "duration" {
		d := time.Duration(v.Num)
		switch c.Op {
		case ">=", ">":
			if d > h.MinDuration {
				h.MinDuration = d
				h.n++
			}
			return c.Op == ">="
		case "<=", "<":
			if h.MaxDuration == 0 || d < h.MaxDuration {
				h.MaxDuration = d
				h.n++
			}
			return c.Op == "<="
		}
	}
	return false
}

func putMap(m *map[string]string, k, v string, n *int) bool {
	if *m == nil {
		*m = map[string]string{}
	}
	if _, dup := (*m)[k]; dup {
		return false
	}
	(*m)[k] = v
	*n++
	return true
}
