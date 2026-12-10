package observability

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Panel queries can hold server-side expressions (data source __expr__,
// the same math, reduce, resample, threshold and classic condition types as
// alert rules), shift a query back in time (timeShift), compare the panel
// with an earlier range (compareTo) and keep results for longer
// (cacheTimeout). docs/DASHBOARDS.md describes them.

// compareSuffix names the comparison copy of a query: A gives A-compare.
const compareSuffix = "-compare"

// maxPanelCache is the longest cacheTimeout honoured.
const maxPanelCache = time.Hour

func isExprTarget(t target) bool {
	return t.Datasource.UID == exprDatasource || t.Datasource.Type == exprDatasource || t.Datasource.UID == "-100"
}

// opts reads a panel's query options.
func (p PanelQuery) opts() runOpts {
	o := runOpts{maxPoints: p.MaxDataPoints, intervalMs: p.IntervalMs}
	if d, err := promql.ParseDuration(p.CacheTimeout); err == nil && p.CacheTimeout != "" && d > 0 {
		o.cacheTimeout = d
	}
	if d, err := promql.ParseDuration(strings.TrimPrefix(p.CompareTo, "-")); err == nil && p.CompareTo != "" && d > 0 {
		o.compare, o.compareText = d, strings.TrimPrefix(p.CompareTo, "-")
	}
	return o
}

// needsWhole reports whether a live panel must be read whole each time:
// its expressions, comparisons and shifted queries cannot be extended.
func (p PanelQuery) needsWhole() bool {
	if p.CompareTo != "" {
		return true
	}
	for _, raw := range p.Queries {
		var t target
		if json.Unmarshal(raw, &t) == nil && (isExprTarget(t) || t.TimeShift != "") {
			return true
		}
	}
	return false
}

// panelCacheWindow is how long a panel with cacheTimeout keeps a result: at
// most an hour, and never longer than the viewer's refresh interval.
func panelCacheWindow(timeout, refresh time.Duration) time.Duration {
	w := min(timeout, maxPanelCache)
	if refresh > 0 && refresh < w {
		w = refresh
	}
	return w.Truncate(time.Second)
}

// neededInputs lists what the shown expressions read, directly or through
// other expressions.
func neededInputs(exprs map[string]*exprSpec) map[string]bool {
	need := map[string]bool{}
	var visit func(string)
	visit = func(ref string) {
		e, ok := exprs[ref]
		if !ok {
			return
		}
		for _, in := range e.refs() {
			if !need[in] {
				need[in] = true
				visit(in)
			}
		}
	}
	for ref, e := range exprs {
		if !e.hidden {
			visit(ref)
		}
	}
	return need
}

// runExpressions evaluates the expressions over the data results, in
// dependency order, and adds the shown ones to results.
func (m *Module) runExpressions(exprs map[string]*exprSpec, order []string, results map[string]RefResult, from, to time.Time) {
	need := neededInputs(exprs)
	vals := map[string]evValue{}
	errs := map[string]string{}
	state := map[string]int{}
	var eval func(ref string, path []string) error
	eval = func(ref string, path []string) error {
		e, isExpr := exprs[ref]
		if !isExpr {
			rr, ok := results[ref]
			switch {
			case !ok:
				return fmt.Errorf("%s reads %s, which is not a query of this panel", path[len(path)-1], ref)
			case rr.Error != "":
				return fmt.Errorf("%s failed: %s", ref, rr.Error)
			}
			if _, done := vals[ref]; !done {
				vals[ref] = framesToValue(rr.Frames, to)
			}
			return nil
		}
		switch state[ref] {
		case 1:
			return fmt.Errorf("expressions form a cycle: %s", strings.Join(append(path, ref), " → "))
		case 2:
			if msg, failed := errs[ref]; failed {
				return fmt.Errorf("%s", msg)
			}
			return nil
		}
		state[ref] = 1
		for _, in := range e.refs() {
			if err := eval(in, append(path, ref)); err != nil {
				state[ref] = 2
				errs[ref] = err.Error()
				return err
			}
		}
		v, err := e.eval(vals, exprContext{From: from, To: to})
		state[ref] = 2
		if err != nil {
			errs[ref] = err.Error()
			return err
		}
		vals[ref] = v
		return nil
	}
	for _, ref := range order {
		e := exprs[ref]
		if e.hidden && !need[ref] {
			continue
		}
		err := eval(ref, []string{ref})
		if e.hidden {
			continue
		}
		if err != nil {
			results[ref] = RefResult{Error: err.Error(), Status: 400, Frames: []model.Frame{}}
			continue
		}
		results[ref] = RefResult{Frames: valueFrames(ref, vals[ref]), Status: 200}
	}
}

// shiftResult renames a result's frames to ref and, for a shifted query,
// moves its times forward by d so it is drawn over the current range, and
// marks its series with how far back they are.
func shiftResult(rr RefResult, ref string, d time.Duration, label string) RefResult {
	if d == 0 && !strings.HasSuffix(ref, compareSuffix) {
		return rr
	}
	out := RefResult{Error: rr.Error, Status: rr.Status, Frames: make([]model.Frame, 0, len(rr.Frames))}
	ms := d.Milliseconds()
	tag := label + " ago"
	for _, f := range rr.Frames {
		nf := f
		nf.RefID = ref
		nf.Fields = make([]model.Field, len(f.Fields))
		for i, fl := range f.Fields {
			nfl := fl
			switch fl.Type {
			case model.FieldTime:
				nfl.Values = make([]any, len(fl.Values))
				for k, v := range fl.Values {
					nfl.Values[k] = shiftTime(v, ms)
				}
			case model.FieldNumber:
				cfg := make(map[string]any, len(fl.Config)+1)
				for k, v := range fl.Config {
					cfg[k] = v
				}
				if s, ok := cfg["displayNameFromDS"].(string); ok && s != "" {
					cfg["displayNameFromDS"] = s + " (" + tag + ")"
				} else {
					ls := make(map[string]string, len(fl.Labels)+1)
					for k, v := range fl.Labels {
						ls[k] = v
					}
					ls["time_shift"] = tag
					nfl.Labels = ls
				}
				nfl.Config = cfg
			}
			nf.Fields[i] = nfl
		}
		out.Frames = append(out.Frames, nf)
	}
	return out
}

// fmtShift writes a duration the way shifts are typed: 1w, 1d2h, 30m.
func fmtShift(d time.Duration) string {
	var b strings.Builder
	for _, u := range []struct {
		n string
		d time.Duration
	}{{"w", 7 * 24 * time.Hour}, {"d", 24 * time.Hour}, {"h", time.Hour}, {"m", time.Minute}, {"s", time.Second}} {
		if n := d / u.d; n > 0 {
			fmt.Fprintf(&b, "%d%s", n, u.n)
			d -= n * u.d
		}
	}
	if b.Len() == 0 {
		return "0s"
	}
	return b.String()
}

func shiftTime(v any, ms int64) any {
	switch x := v.(type) {
	case int64:
		return x + ms
	case int:
		return int64(x) + ms
	case float64:
		return x + float64(ms)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n + ms
		}
		if f, err := x.Float64(); err == nil {
			return f + float64(ms)
		}
	case time.Time:
		return x.Add(time.Duration(ms) * time.Millisecond)
	case string:
		if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return t.Add(time.Duration(ms) * time.Millisecond).Format(time.RFC3339Nano)
		}
	}
	return v
}
