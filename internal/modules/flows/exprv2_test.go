package flows

import (
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

func evalIn(t *testing.T, s *ExprScope, tmpl string) any {
	t.Helper()
	v, err := graphExpressions.Eval(tmpl, s)
	if err != nil {
		t.Fatalf("%s: %v", tmpl, err)
	}
	return v
}

func TestDateTime(t *testing.T) {
	s := &ExprScope{Zone: "America/New_York"}
	for tmpl, want := range map[string]any{
		`{{ DateTime.fromISO("2024-03-10T12:30:00Z").toISO() }}`:                                           "2024-03-10T08:30:00.000-04:00",
		`{{ DateTime.fromISO("2024-03-10T12:30:00Z", {setZone: true}).toISO() }}`:                          "2024-03-10T12:30:00.000Z",
		`{{ DateTime.fromISO("2024-03-10T12:30:00+02:00", {setZone: true}).zoneName }}`:                    "UTC+02:00",
		`{{ DateTime.fromISO("2024-01-15").toISO() }}`:                                                     "2024-01-15T00:00:00.000-05:00",
		`{{ DateTime.fromISO("2024-01-15 08:05:09.5", {zone: "UTC"}).toISO() }}`:                           "2024-01-15T08:05:09.500Z",
		`{{ DateTime.fromISO("2024-01-31", {zone: "UTC"}).plus({months: 1}).toISODate() }}`:                "2024-02-29",
		`{{ DateTime.fromISO("2024-03-09T12:00", {zone: "America/New_York"}).plus({days: 1}).toISO() }}`:   "2024-03-10T12:00:00.000-04:00",
		`{{ DateTime.fromISO("2024-03-09T12:00", {zone: "America/New_York"}).plus({hours: 24}).toISO() }}`: "2024-03-10T13:00:00.000-04:00",
		`{{ DateTime.fromISO("2024-03-10T02:30", {zone: "America/New_York"}).hour }}`:                      3.0,
		`{{ DateTime.utc(2024, 5, 17, 14, 5).toFormat("EEEE d MMMM yyyy, h:mm a 'UTC'") }}`:                "Friday 17 May 2024, 2:05 PM UTC",
		`{{ DateTime.utc(2024, 5, 17).toFormat("yy-MM-dd ooo q WW kkkk") }}`:                               "24-05-17 138 2 20 2024",
		`{{ DateTime.utc(2021, 1, 3).weekNumber }}`:                                                        53.0,
		`{{ DateTime.utc(2024, 5, 17, 14).startOf("week").toISO() }}`:                                      "2024-05-13T00:00:00.000Z",
		`{{ DateTime.utc(2024, 5, 17, 14).startOf("quarter").toISODate() }}`:                               "2024-04-01",
		`{{ DateTime.utc(2024, 5, 17, 14).endOf("month").toISO() }}`:                                       "2024-05-31T23:59:59.999Z",
		`{{ DateTime.utc(2024, 5, 17).startOf("year").toISODate() }}`:                                      "2024-01-01",
		`{{ DateTime.utc(2024, 5, 17).set({month: 2, day: 30}).isValid }}`:                                 false,
		`{{ DateTime.utc(2024, 3, 31).set({month: 2}).toISODate() }}`:                                      "2024-02-29",
		`{{ DateTime.utc(2024, 5, 17).setZone("Asia/Kolkata").toFormat("HH:mm ZZ z") }}`:                   "05:30 +05:30 Asia/Kolkata",
		`{{ DateTime.fromFormat("17/05/2024 2:05 PM", "dd/MM/yyyy h:mm a", {zone: "UTC"}).toISO() }}`:      "2024-05-17T14:05:00.000Z",
		`{{ DateTime.fromFormat("May 7, 2024 +0100", "MMM d, yyyy ZZZ", {zone: "UTC"}).toISO() }}`:         "2024-05-06T23:00:00.000Z",
		`{{ DateTime.fromFormat("nope", "yyyy").invalidReason }}`:                                          `"nope" does not match the format "yyyy"`,
		`{{ DateTime.fromMillis(0, {zone: "UTC"}).toISO() }}`:                                              "1970-01-01T00:00:00.000Z",
		`{{ DateTime.fromSeconds(86400, {zone: "UTC"}).toISODate() }}`:                                     "1970-01-02",
		`{{ DateTime.fromISO("x").isValid }}`:                                                              false,
		`{{ DateTime.fromISO("2024-01-01", {zone: "Mars/Base"}).invalidReason }}`:                          `unknown time zone "Mars/Base"`,
		`{{ DateTime.utc(2024, 1, 1).diff(DateTime.utc(2023, 11, 15), ["months", "days"]).toObject() }}`:   map[string]any{"months": 1.0, "days": 17.0},
		`{{ DateTime.utc(2024, 1, 2).diff(DateTime.utc(2024, 1, 1), "hours").hours }}`:                     24.0,
		`{{ DateTime.utc(2023, 1, 1).diff(DateTime.utc(2024, 7, 1), "months").months }}`:                   -18.0,
		`{{ DateTime.utc(2024, 1, 1) < DateTime.utc(2024, 1, 2) }}`:                                        true,
		`{{ DateTime.utc(2024, 1, 1, 5).hasSame(DateTime.utc(2024, 1, 1, 23), "day") }}`:                   true,
		`{{ DateTime.utc(2024, 1, 1).toRelative({base: DateTime.utc(2024, 1, 4)}) }}`:                      "3 days ago",
		`{{ DateTime.utc(2024, 1, 1, 10).toRelative({base: DateTime.utc(2024, 1, 1, 8)}) }}`:               "in 2 hours",
		`{{ DateTime.utc(2024, 1, 1) }}`:                                                                   "2024-01-01T00:00:00.000Z",
		`{{ ({at: DateTime.utc(2024, 1, 1)}) }}`:                                                           map[string]any{"at": "2024-01-01T00:00:00.000Z"},
		`at {{ DateTime.utc(2024, 1, 1).toISODate() }}`:                                                    "at 2024-01-01",
		`{{ DateTime.utc(2024, 1, 1).toSQL() }}`:                                                           "2024-01-01 00:00:00.000 +00:00",
		`{{ DateTime.utc(2024, 1, 1).toLocaleString(DateTime.DATE_MED) }}`:                                 "Jan 1, 2024",
		`{{ DateTime.max("2024-01-01T00:00:00Z", DateTime.utc(2025, 1, 1)).year }}`:                        2025.0,
		`{{ Duration.fromObject({hours: 1, minutes: 30}).as("minutes") }}`:                                 90.0,
		`{{ Duration.fromISO("P1DT2H").toMillis() }}`:                                                      93600000.0,
		`{{ Duration.fromISO("PT1.5S").toObject() }}`:                                                      map[string]any{"seconds": 1.0, "milliseconds": 500.0},
		`{{ Duration.fromMillis(3723000).shiftTo("hours", "minutes", "seconds").toObject() }}`:             map[string]any{"hours": 1.0, "minutes": 2.0, "seconds": 3.0},
		`{{ Duration.fromObject({days: 2, hours: 3}).toISO() }}`:                                           "P2DT3H",
		`{{ Duration.fromObject({days: 1, hours: 2}).toHuman() }}`:                                         "1 day, 2 hours",
		`{{ Duration.fromISO("bad").isValid }}`:                                                            false,
	} {
		if got := evalIn(t, s, tmpl); jsonString(got) != jsonString(want) {
			t.Errorf("%s = %s, want %s", tmpl, jsonString(got), jsonString(want))
		}
	}
	// $now and $today are in the Flow's zone.
	now := evalIn(t, s, `{{ $now.zoneName + " " + $today.toFormat("HH:mm") + " " + ($now.toMillis() - Date.now() < 5000) }}`)
	if now != "America/New_York 00:00 true" {
		t.Errorf("$now: %v", now)
	}
	got := evalIn(t, &ExprScope{}, `{{ $today.toISODate() }}`)
	if got != time.Now().UTC().Format("2006-01-02") {
		t.Errorf("$today in UTC = %v", got)
	}
	if _, err := graphExpressions.Eval(`{{ $now }}`, &ExprScope{Zone: "Nowhere/Land"}); err == nil {
		t.Error("an unknown Flow time zone evaluated")
	}
}

func TestExpressionHelpers(t *testing.T) {
	first := items(map[string]any{"id": 1.0}, map[string]any{"id": 2.0})
	s := &ExprScope{
		Item:  Item{JSON: map[string]any{"name": "", "list": []any{}}},
		Index: 1,
		Input: first,
		Nodes: func(name string) ([]Item, bool) {
			switch name {
			case "Fetch":
				return first, true
			case "Order Lines":
				return items(map[string]any{"sku": "a"}), true
			}
			return nil, false
		},
		Paired: func(name string) (Item, bool) {
			if name == "Fetch" {
				return first[1], true
			}
			return Item{}, false
		},
		NodeNames: []string{"Fetch", "Order Lines", "Later"},
		Flow:      map[string]any{"name": "F"},
		Execution: map[string]any{"mode": "test"},
		Vars:      func() map[string]any { return map[string]any{"region": "eu"} },
	}
	for tmpl, want := range map[string]any{
		`{{ $node["Fetch"].item.json.id }}`:                          2.0,
		`{{ $("Fetch").json.id }}`:                                   2.0,
		`{{ $("Fetch").all().length }}`:                              2.0,
		`{{ $("Fetch").first().json.id }}`:                           1.0,
		`{{ $("Fetch").last().json.id }}`:                            2.0,
		`{{ $node["Order Lines"].json.sku }}`:                        "a",
		`{{ $("Later").isExecuted }}`:                                false,
		`{{ ["Fetch"].map(function (n) { return $(n).json.id; }) }}`: []any{2.0},
		`{{ $vars.region }}`:                                         "eu",
		`{{ $ifEmpty($json.name, "anon") }}`:                         "anon",
		`{{ $ifEmpty($json.list, [0]) }}`:                            []any{0.0},
		`{{ $ifEmpty("x", "y") }}`:                                   "x",
		`{{ $flow.name + $execution.mode }}`:                         "Ftest",
		`{{ $input.item.json.name === "" }}`:                         true,
	} {
		if got := evalIn(t, s, tmpl); jsonString(got) != jsonString(want) {
			t.Errorf("%s = %s, want %s", tmpl, jsonString(got), jsonString(want))
		}
	}
	for tmpl, want := range map[string]string{
		`{{ $("Later").json }}`:   "has not run yet",
		`{{ $("Missing").json }}`: "no node called",
		`{{ $secrets.token }}`:    "never readable",
	} {
		if _, err := graphExpressions.Eval(tmpl, s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", tmpl, err, want)
		}
	}
	if err := graphExpressions.Check(`{{ $secrets.token }}`); err == nil {
		t.Error("an expression reading $secrets passed the check")
	}
}

func TestExpressionLimits(t *testing.T) {
	s := &ExprScope{}
	for tmpl, want := range map[string]string{
		`{{ new Array(1e7).fill(0).length }}`:                                                              "more than",
		`{{ Array.from({length: 1e8}).length }}`:                                                           "more than",
		`{{ new Uint8Array(1e9).length }}`:                                                                 "more than",
		`{{ new ArrayBuffer(1e10).byteLength }}`:                                                           "more than",
		`{{ (function f(n) { return f(n + 1); })(0) }}`:                                                    "nest more than",
		`{{ (function () { var a = []; while (true) a.push(new Array(1000).join("x") + a.length); })() }}`: "",
	} {
		start := time.Now()
		_, err := graphExpressions.Eval(tmpl, s)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", tmpl, err, want)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s took %s", tmpl, d)
		}
	}
	if got := evalIn(t, s, `{{ new Array(10).fill(1).length + Array.from({length: 3}).length + new Uint8Array(4).length }}`); got != 17.0 {
		t.Errorf("small arrays: %v", got)
	}
	// A run's expressions share a time budget.
	b := &ExprBudget{}
	b.spend(exprRunBudget)
	if _, err := graphExpressions.Eval(`{{ 1 }}`, &ExprScope{Budget: b}); err == nil || !strings.Contains(err.Error(), "have used their") {
		t.Errorf("over budget: %v", err)
	}
	b = &ExprBudget{}
	evalIn(t, &ExprScope{Budget: b}, `{{ (function () { var x = 0; for (var i = 0; i < 1e5; i++) x += i; return x; })() }}`)
	if b.used.Load() <= 0 {
		t.Error("the budget was not charged")
	}
	// Variables and results are capped. Run without the one second an
	// expression has: a busy machine can take that long to write 16 MiB of
	// JSON, and would then say so instead.
	limit, err := exprLimitProg()
	if err != nil {
		t.Fatal(err)
	}
	prog, err := exprProgram(wrap("$json.s.length"))
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", exprMaxVars)
	if _, err := runExpr(goja.New(), limit, prog, map[string]any{"$json": map[string]any{"s": big}}, exprEnv{}); err == nil || !strings.Contains(err.Error(), "over the 16 MiB") {
		t.Errorf("large variables: %v", err)
	}
}

func TestExprZone(t *testing.T) {
	for name, offset := range map[string]int{"UTC": 0, "utc": 0, "UTC+2": 120, "GMT-05:30": -330, "Europe/London": 0} {
		loc := exprZone(name)
		if loc == nil {
			t.Errorf("%s: unknown", name)
			continue
		}
		if _, secs := time.Date(2024, 1, 15, 0, 0, 0, 0, loc).Zone(); secs/60 != offset {
			t.Errorf("%s: offset %d", name, secs/60)
		}
	}
	for _, bad := range []string{"", "Local", "UTC+19", "Nowhere/Land", "../../etc/passwd"} {
		if exprZone(bad) != nil {
			t.Errorf("%q is a zone", bad)
		}
	}
}
