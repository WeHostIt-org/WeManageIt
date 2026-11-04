package flows

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func cond(left any, op string, right any) map[string]any {
	return map[string]any{"left": left, "operator": op, "right": right}
}

func conds(combinator string, list ...map[string]any) map[string]any {
	l := make([]any, len(list))
	for i, c := range list {
		l[i] = c
	}
	return map[string]any{"combinator": combinator, "conditions": l}
}

func TestConditions(t *testing.T) {
	for _, tc := range []struct {
		c    map[string]any
		want bool
		err  string
	}{
		{cond("Open", "string:equals", "Open"), true, ""},
		{cond("Open", "string:contains", "pe"), true, ""},
		{cond("Open", "string:startsWith", "op"), false, ""},
		{cond("abc-123", "string:regex", `^\w+-\d+$`), true, ""},
		{cond("", "string:empty", nil), true, ""},
		{cond(5.0, "number:gt", 3.0), true, ""},
		{cond(5.0, "number:lte", 3.0), false, ""},
		{cond("5", "number:gt", 3.0), false, "is not a number"},
		{cond("2026-11-03T10:00:00Z", "date:before", "2026-11-04"), true, ""},
		{cond("soon", "date:after", "2026-11-04"), false, "is not a date"},
		{cond(true, "boolean:true", nil), true, ""},
		{cond([]any{"a", "b"}, "array:contains", "b"), true, ""},
		{cond([]any{"a", "b"}, "array:lengthGt", 2.0), false, ""},
		{cond(map[string]any{}, "object:empty", nil), true, ""},
		{cond(nil, "any:notExists", nil), true, ""},
	} {
		cs, err := parseConditions(conds("and", tc.c))
		if err != nil {
			t.Fatalf("%v: %v", tc.c, err)
		}
		got, err := cs.test()
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%v: want error %q, got %v", tc.c, tc.err, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%v = %v, %v; want %v", tc.c, got, err, tc.want)
		}
	}
	// Loose types convert, ignore case folds, any is or.
	cs, _ := parseConditions(map[string]any{"looseTypes": true, "conditions": []any{cond("5", "number:gt", 3.0)}})
	if ok, err := cs.test(); !ok || err != nil {
		t.Errorf("loose: %v %v", ok, err)
	}
	cs, _ = parseConditions(map[string]any{"ignoreCase": true, "conditions": []any{cond("OPEN", "string:equals", "open")}})
	if ok, _ := cs.test(); !ok {
		t.Error("ignore case")
	}
	cs, _ = parseConditions(conds("or", cond(1.0, "number:equals", 2.0), cond(1.0, "number:equals", 1.0)))
	if ok, _ := cs.test(); !ok {
		t.Error("or")
	}
	for _, bad := range []any{"x", map[string]any{"conditions": []any{}}, conds("xor", cond(1.0, "number:equals", 1.0)), conds("and", cond(1.0, "number:between", 1.0))} {
		if _, err := parseConditions(bad); err == nil {
			t.Errorf("%v parsed", bad)
		}
	}
	if p := checkProblems("core.if", map[string]any{"conditions": conds("and", cond("x", "string:regex", "("))}); !strings.Contains(p, "does not compile") {
		t.Errorf("bad regex: %q", p)
	}
}

var people = items(
	map[string]any{"name": "Ana", "team": "ops", "age": 31.0, "tags": []any{"a"}},
	map[string]any{"name": "bo", "team": "dev", "age": 25.0},
	map[string]any{"name": "Cy", "team": "ops", "age": 40.0},
)

func TestIfFilterSwitch(t *testing.T) {
	isOps := conds("and", cond("{{ $json.team }}", "string:equals", "ops"))
	out, err := runOne(t, "core.if", map[string]any{"conditions": isOps}, people)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonString(jsonOf(out[0])); !strings.Contains(got, "Ana") || !strings.Contains(got, "Cy") || len(out[1]) != 1 {
		t.Errorf("if: %s / %v", got, out[1])
	}
	// Nodes saved with an expression still work.
	out, _ = runOne(t, "core.if", map[string]any{"condition": "{{ $json.age > 30 }}"}, people)
	if len(out[0]) != 2 {
		t.Errorf("if expression: %v", out[0])
	}
	if got := mustRun(t, "core.filter", map[string]any{"conditions": isOps}, people); strings.Contains(got, "bo") {
		t.Errorf("filter: %s", got)
	}
	out, _ = runOne(t, "core.filter", map[string]any{"conditions": isOps, "discarded": true}, people)
	if len(out) != 2 || len(out[1]) != 1 || out[1][0].PairedItem[0].Item != 1 {
		t.Errorf("filter discarded: %v", out)
	}
	rules := []any{
		map[string]any{"conditions": conds("and", cond("{{ $json.age }}", "number:gte", 40.0))},
		map[string]any{"conditions": isOps},
	}
	out, err = runOne(t, "core.switch", map[string]any{"rules": rules}, people)
	if err != nil || len(out) != 3 || len(out[0]) != 1 || len(out[1]) != 1 || len(out[2]) != 1 {
		t.Errorf("switch first match: %v %v", out, err)
	}
	out, _ = runOne(t, "core.switch", map[string]any{"rules": rules, "matchAll": true}, people)
	if len(out[1]) != 2 {
		t.Errorf("switch every match: %v", out)
	}
	out, err = runOne(t, "core.switch", map[string]any{"mode": "expression", "outputs": 2.0, "output": "{{ $json.team === 'ops' ? 0 : 1 }}"}, people)
	if err != nil || len(out[0]) != 2 || len(out[1]) != 1 {
		t.Errorf("switch expression: %v %v", out, err)
	}
	if _, err = runOne(t, "core.switch", map[string]any{"mode": "expression", "outputs": 2.0, "output": "{{ 5 }}"}, people); err == nil {
		t.Error("switch output out of range")
	}
	if p := checkProblems("core.switch", map[string]any{"mode": "expression", "outputs": 40.0, "output": "1"}); !strings.Contains(p, "1 to 31") || !strings.Contains(p, "expression") {
		t.Errorf("switch check: %q", p)
	}
}

func TestEditFields(t *testing.T) {
	fields := []any{
		map[string]any{"name": "label", "value": "{{ $json.name }} ({{ $json.team }})"},
		map[string]any{"name": "meta.age", "type": "string", "value": "{{ $json.age }}"},
		map[string]any{"name": "n", "type": "number", "value": "7"},
		map[string]any{"name": "list", "type": "array", "value": `[1,2]`},
	}
	got := mustRun(t, "core.set", map[string]any{"fields": fields, "include": "none"}, people[:1])
	if got != `[{"label":"Ana (ops)","list":[1,2],"meta":{"age":"31"},"n":7}]` {
		t.Errorf("manual: %s", got)
	}
	got = mustRun(t, "core.set", map[string]any{"fields": fields[:1], "include": "selected", "includeFields": "team"}, people[:1])
	if got != `[{"label":"Ana (ops)","team":"ops"}]` {
		t.Errorf("selected: %s", got)
	}
	got = mustRun(t, "core.set", map[string]any{"fields": []any{}, "include": "except", "includeFields": []any{"tags", "age"}}, people[:1])
	if got != `[{"name":"Ana","team":"ops"}]` {
		t.Errorf("except: %s", got)
	}
	got = mustRun(t, "core.set", map[string]any{"mode": "json", "json": "{{ { id: $json.name, older: $json.age + 1 } }}"}, people[:1])
	if !strings.Contains(got, `"id":"Ana"`) || !strings.Contains(got, `"older":32`) || !strings.Contains(got, `"team":"ops"`) {
		t.Errorf("json: %s", got)
	}
	// Dots off: a key with a dot in it.
	got = mustRun(t, "core.set", map[string]any{"fields": []any{map[string]any{"name": "a.b", "value": "x"}}, "include": "none", "dotNotation": false}, people[:1])
	if got != `[{"a.b":"x"}]` {
		t.Errorf("no dots: %s", got)
	}
	if _, err := runOne(t, "core.set", map[string]any{"fields": []any{map[string]any{"name": "n", "type": "number", "value": "seven"}}}, people[:1]); err == nil {
		t.Error("number conversion")
	}
	// The input item is not changed.
	if _, ok := people[0].JSON["label"]; ok {
		t.Error("input changed")
	}
	if p := checkProblems("core.set", map[string]any{"fields": []any{map[string]any{"name": ""}}}); !strings.Contains(p, "give it a name") {
		t.Errorf("check: %q", p)
	}
}

func TestSortLimitDedupe(t *testing.T) {
	sortBy := func(field, order string) []any { return []any{map[string]any{"field": field, "order": order}} }
	if got := mustRun(t, "core.sort", map[string]any{"sortFields": sortBy("age", "descending")}, people); !strings.HasPrefix(got, `[{"age":40`) {
		t.Errorf("sort age desc: %s", got)
	}
	if got := mustRun(t, "core.sort", map[string]any{"sortFields": sortBy("name", "ascending")}, people); !(strings.Index(got, "Ana") < strings.Index(got, "Cy") && strings.Index(got, "Cy") < strings.Index(got, "bo")) {
		t.Errorf("sort name (case sensitive): %s", got)
	}
	if got := mustRun(t, "core.sort", map[string]any{"sortFields": sortBy("name", "ascending"), "ignoreCase": true}, people); !strings.Contains(got, `"name":"bo"`) || strings.Index(got, "bo") > strings.Index(got, "Cy") {
		t.Errorf("sort ignore case: %s", got)
	}
	// Missing values sort last, either way.
	if got := mustRun(t, "core.sort", map[string]any{"sortFields": sortBy("tags", "descending")}, people); !strings.HasPrefix(got, `[{"age":31`) {
		t.Errorf("sort missing: %s", got)
	}
	if got := mustRun(t, "core.sort", map[string]any{"type": "expression", "key": "{{ -$json.age }}"}, people); !strings.HasPrefix(got, `[{"age":40`) {
		t.Errorf("sort key: %s", got)
	}
	if out, _ := runOne(t, "core.sort", map[string]any{"type": "random"}, people); len(out[0]) != 3 {
		t.Errorf("random: %v", out)
	}
	out, _ := runOne(t, "core.limit", map[string]any{"maxItems": 2.0, "keep": "last"}, people)
	if len(out[0]) != 2 || out[0][0].PairedItem[0].Item != 1 {
		t.Errorf("limit last: %v", out)
	}
	if got := mustRun(t, "core.limit", map[string]any{"maxItems": 10.0}, people); strings.Count(got, "name") != 3 {
		t.Errorf("limit more than there are: %s", got)
	}
	dupes := items(map[string]any{"a": 1.0, "b": 1.0}, map[string]any{"b": 1.0, "a": 1.0}, map[string]any{"a": 1.0, "b": 2.0})
	if got := mustRun(t, "core.dedupe", nil, dupes); got != `[{"a":1,"b":1},{"a":1,"b":2}]` {
		t.Errorf("dedupe all: %s", got)
	}
	if got := mustRun(t, "core.dedupe", map[string]any{"compare": "selected", "fields": "a"}, dupes); got != `[{"a":1,"b":1}]` {
		t.Errorf("dedupe selected: %s", got)
	}
	if got := mustRun(t, "core.dedupe", map[string]any{"compare": "except", "fields": "b"}, dupes); got != `[{"a":1,"b":1}]` {
		t.Errorf("dedupe except: %s", got)
	}
	if p := checkProblems("core.dedupe", map[string]any{"compare": "selected"}); !strings.Contains(p, "name the fields") {
		t.Errorf("check: %q", p)
	}
}

func TestSummarizeAggregateSplitOut(t *testing.T) {
	aggs := []any{
		map[string]any{"operation": "count", "field": "name"},
		map[string]any{"operation": "average", "field": "age", "as": "avgAge"},
		map[string]any{"operation": "concatenate", "field": "name", "separator": "+"},
		map[string]any{"operation": "max", "field": "age"},
	}
	got := mustRun(t, "core.summarize", map[string]any{"groupBy": "team", "aggregations": aggs}, people)
	if got != `[{"avgAge":35.5,"concatenate_name":"Ana+Cy","count_name":2,"max_age":40,"team":"ops"},{"avgAge":25,"concatenate_name":"bo","count_name":1,"max_age":25,"team":"dev"}]` {
		t.Errorf("summarize: %s", got)
	}
	got = mustRun(t, "core.summarize", map[string]any{"aggregations": []any{map[string]any{"operation": "sum", "field": "age"}}, "output": "single"}, people)
	if got != `[{"groups":[{"sum_age":96}]}]` {
		t.Errorf("summarize single: %s", got)
	}
	if _, err := runOne(t, "core.summarize", map[string]any{"aggregations": []any{map[string]any{"operation": "sum", "field": "name"}}}, people); err == nil {
		t.Error("sum of text")
	}
	if got := mustRun(t, "core.aggregate", nil, people[:2]); !strings.HasPrefix(got, `[{"items":[{`) {
		t.Errorf("aggregate all: %s", got)
	}
	got = mustRun(t, "core.aggregate", map[string]any{"mode": "fields", "fields": []any{map[string]any{"field": "name", "as": "names"}, map[string]any{"field": "tags"}}, "mergeLists": true}, people)
	if got != `[{"names":["Ana","bo","Cy"],"tags":["a"]}]` {
		t.Errorf("aggregate fields: %s", got)
	}
	nested := items(map[string]any{"id": 1.0, "users": []any{map[string]any{"u": "a"}, "b"}})
	if got := mustRun(t, "core.splitOut", map[string]any{"field": "users", "include": "all"}, nested); got != `[{"id":1,"u":"a"},{"id":1,"value":"b"}]` {
		t.Errorf("split out field: %s", got)
	}
	if got := mustRun(t, "core.splitOut", map[string]any{"list": "{{ $json.users }}", "withIndex": true}, nested); !strings.Contains(got, `"index":1`) {
		t.Errorf("split out list: %s", got)
	}
}

func TestDateTimeNode(t *testing.T) {
	in := items(map[string]any{"at": "2026-11-03T10:30:00Z"})
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"operation": "add", "date": "{{ $json.at }}", "amount": 2.0, "unit": "days"}, `"newDate":"2026-11-05T10:30:00.000Z"`},
		{map[string]any{"operation": "subtract", "date": "{{ $json.at }}", "amount": 1.0, "unit": "months"}, `"newDate":"2026-10-03T10:30:00.000Z"`},
		{map[string]any{"operation": "format", "date": "{{ $json.at }}", "format": "custom", "customFormat": "dd/MM/yyyy HH:mm"}, `"formattedDate":"03/11/2026 10:30"`},
		{map[string]any{"operation": "format", "date": "{{ $json.at }}", "format": "date", "zone": "Pacific/Auckland"}, `"formattedDate":"2026-11-03"`},
		{map[string]any{"operation": "extract", "date": "{{ $json.at }}", "part": "weekday"}, `"datePart":2`},
		{map[string]any{"operation": "difference", "startDate": "2026-11-01", "endDate": "{{ $json.at }}", "unit": "hours"}, `"timeDifference":58.5`},
		{map[string]any{"operation": "round", "date": "{{ $json.at }}", "unit": "days"}, `"roundedDate":"2026-11-03T00:00:00.000Z"`},
		{map[string]any{"operation": "timezone", "date": "{{ $json.at }}", "zone": "America/New_York", "outputField": "local"}, `"local":"2026-11-03T05:30:00.000-05:00"`},
	} {
		if got := mustRun(t, "core.dateTime", tc.params, in); !strings.Contains(got, tc.want) {
			t.Errorf("%v = %s\nwant %s", tc.params["operation"], got, tc.want)
		}
	}
	if got := mustRun(t, "core.dateTime", map[string]any{"operation": "now", "includeTime": false}, in); !strings.Contains(got, `"currentDate":"20`) {
		t.Errorf("now: %s", got)
	}
	if _, err := runOne(t, "core.dateTime", map[string]any{"operation": "format", "date": "not a date"}, in); err == nil || !strings.Contains(err.Error(), "is not a date") {
		t.Errorf("bad date: %v", err)
	}
	if p := checkProblems("core.dateTime", map[string]any{"operation": "timezone", "date": "x", "zone": "Mars/Olympus"}); !strings.Contains(p, "unknown time zone") {
		t.Errorf("check: %q", p)
	}
}

func TestCryptoNode(t *testing.T) {
	in := items(map[string]any{"body": "hello"})
	if got := mustRun(t, "core.crypto", map[string]any{"value": "{{ $json.body }}"}, in); !strings.Contains(got, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824") {
		t.Errorf("sha256: %s", got)
	}
	if got := mustRun(t, "core.crypto", map[string]any{"value": "hello", "algorithm": "md5", "encoding": "base64", "outputField": "h"}, in); !strings.Contains(got, `"h":"XUFAKrxLKna5cZ2REBfFkg=="`) {
		t.Errorf("md5 base64: %s", got)
	}
	got := mustRun(t, "core.crypto", map[string]any{"action": "hmac", "value": "hello", "key": "secret-key"}, in)
	mac := hmac.New(sha256.New, []byte("secret-key"))
	mac.Write([]byte("hello"))
	if want := hex.EncodeToString(mac.Sum(nil)); !strings.Contains(got, `"data":"`+want+`"`) {
		t.Errorf("hmac: %s, want %s", got, want)
	}
	for _, kind := range []string{"uuid", "uuidv7", "hex", "base64", "numeric"} {
		if got := mustRun(t, "core.crypto", map[string]any{"action": "generate", "generate": kind, "length": 8.0}, in); !strings.Contains(got, `"data":"`) {
			t.Errorf("generate %s: %s", kind, got)
		}
	}
	if p := checkProblems("core.crypto", map[string]any{"action": "hmac"}); !strings.Contains(p, "HMAC key") {
		t.Errorf("check: %q", p)
	}
}

func TestStopAndError(t *testing.T) {
	_, err := runOne(t, "core.stopAndError", map[string]any{"message": "Order {{ $json.id }} has no address"}, items(map[string]any{"id": 7.0}))
	var stop *stoppedError
	if !errors.As(err, &stop) || err.Error() != "Order 7 has no address" {
		t.Errorf("message: %v", err)
	}
	_, err = runOne(t, "core.stopAndError", map[string]any{"errorType": "object", "object": "{{ { message: 'Out of stock', code: 409 } }}"}, items(map[string]any{}))
	if !errors.As(err, &stop) || err.Error() != "Out of stock" || stop.object["code"] != float64(409) && stop.object["code"] != int64(409) {
		t.Errorf("object: %v %+v", err, stop)
	}
}

// loopGraph: Start → Split Out → Loop (batches of 2) → Edit Fields → back
// to Loop; Loop done → Aggregate.
func loopGraph(batch float64) *Graph {
	return &Graph{
		Nodes: []Node{
			{ID: "start", Name: "Start", Type: "trigger.manual"},
			{ID: "split", Name: "Split", Type: "core.splitOut", Parameters: map[string]any{"field": "n"}},
			{ID: "loop", Name: "Loop", Type: "core.loop", Parameters: map[string]any{"batchSize": batch}},
			{ID: "double", Name: "Double", Type: "core.set", Parameters: map[string]any{"fields": []any{
				map[string]any{"name": "twice", "type": "number", "value": "{{ $json.value * 2 }}"},
				map[string]any{"name": "batch", "value": "{{ $input.all().length }}"},
			}}},
			{ID: "all", Name: "All", Type: "core.aggregate", Parameters: map[string]any{"mode": "fields", "fields": []any{map[string]any{"field": "twice"}}}},
		},
		Edges: []Edge{
			{ID: "e1", Source: "start", Target: "split"},
			{ID: "e2", Source: "split", Target: "loop"},
			{ID: "e3", Source: "loop", SourceHandle: "loop", Target: "double"},
			{ID: "e4", Source: "double", Target: "loop", TargetHandle: "back"},
			{ID: "e5", Source: "loop", SourceHandle: "done", Target: "all"},
		},
	}
}

func TestLoopOverItems(t *testing.T) {
	r, err := runGraph(t, loopGraph(2), map[string]any{"n": []any{1.0, 2.0, 3.0, 4.0, 5.0}})
	if err != nil {
		t.Fatal(err)
	}
	if got := outputOf(r, "all", 0); got != `[{"twice":[2,4,6,8,10]}]` {
		t.Errorf("done: %s", got)
	}
	// Each pass of the body has its own record.
	passes := 0
	for key, rec := range r.store.recs {
		if rec.NodeID == "double" {
			passes++
			if archived(key) != (rec.RunIndex < 2) {
				t.Errorf("record %q index %d", key, rec.RunIndex)
			}
		}
	}
	if passes != 3 {
		t.Errorf("passes %d", passes)
	}
	if got := outputOf(r, "double", 0); !strings.Contains(got, `"batch":1`) {
		t.Errorf("last pass: %s", got)
	}
	// No items: the loop and what follows are skipped.
	r, err = runGraph(t, loopGraph(2), map[string]any{"n": []any{}})
	if err != nil || r.rec("all").State != "skipped" {
		t.Errorf("empty loop: %v %+v", err, r.rec("all"))
	}
	// A back input fed from outside the loop is refused.
	g := loopGraph(1)
	g.Edges[3] = Edge{ID: "e4", Source: "split", Target: "loop", TargetHandle: "back"}
	if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), "inside the loop") {
		t.Errorf("outside back: %v", err)
	}
	// Other cycles are still refused.
	g = loopGraph(1)
	g.Edges = append(g.Edges, Edge{ID: "e6", Source: "double", Target: "split"})
	if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), "loop back") {
		t.Errorf("cycle: %v", err)
	}
}

func TestNestedLoops(t *testing.T) {
	// Outer loop over rows, inner loop over each row's cells.
	g := &Graph{
		Nodes: []Node{
			{ID: "start", Name: "Start", Type: "trigger.manual"},
			{ID: "rows", Name: "Rows", Type: "core.splitOut", Parameters: map[string]any{"field": "rows"}},
			{ID: "outer", Name: "Outer", Type: "core.loop", Parameters: map[string]any{"batchSize": 1.0}},
			{ID: "cells", Name: "Cells", Type: "core.splitOut", Parameters: map[string]any{"field": "cells"}},
			{ID: "inner", Name: "Inner", Type: "core.loop", Parameters: map[string]any{"batchSize": 1.0}},
			{ID: "mark", Name: "Mark", Type: "core.noop"},
			{ID: "sum", Name: "Sum", Type: "core.summarize", Parameters: map[string]any{"aggregations": []any{map[string]any{"operation": "sum", "field": "value"}}}},
			{ID: "total", Name: "Total", Type: "core.aggregate", Parameters: map[string]any{"mode": "fields", "fields": []any{map[string]any{"field": "sum_value"}}}},
		},
		Edges: []Edge{
			{ID: "e1", Source: "start", Target: "rows"},
			{ID: "e2", Source: "rows", Target: "outer"},
			{ID: "e3", Source: "outer", SourceHandle: "loop", Target: "cells"},
			{ID: "e4", Source: "cells", Target: "inner"},
			{ID: "e5", Source: "inner", SourceHandle: "loop", Target: "mark"},
			{ID: "e6", Source: "mark", Target: "inner", TargetHandle: "back"},
			{ID: "e7", Source: "inner", SourceHandle: "done", Target: "sum"},
			{ID: "e8", Source: "sum", Target: "outer", TargetHandle: "back"},
			{ID: "e9", Source: "outer", SourceHandle: "done", Target: "total"},
		},
	}
	r, err := runGraph(t, g, map[string]any{"rows": []any{
		map[string]any{"cells": []any{1.0, 2.0}}, map[string]any{"cells": []any{10.0}}, map[string]any{"cells": []any{5.0, 5.0, 5.0}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := outputOf(r, "total", 0); got != `[{"sum_value":[3,10,15]}]` {
		t.Errorf("nested: %s", got)
	}
}
