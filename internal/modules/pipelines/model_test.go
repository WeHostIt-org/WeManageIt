package pipelines

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	m, err := Parse(`-- Daily revenue
-- @model daily_revenue
-- @materialize merge key=day
-- @test unique day
-- @test not_null day, revenue
-- @test accepted_values status: open, closed
-- @test relationship customer_id -> crm.customers.id
-- @contract day date, revenue numeric
-- @requires orders(id, total)
-- @freshness 6h
WITH paid AS (SELECT * FROM orders WHERE status = 'paid -- not a comment')
SELECT date_trunc('day', p.created)::date AS day, sum(p.total) AS revenue, c.region
FROM paid p JOIN crm.customers c ON c.id = p.customer_id
GROUP BY 1, 3;`, "postgresql", "analytics")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "analytics.daily_revenue" || m.Materialize != "merge" || !slices.Equal(m.Key, []string{"day"}) || m.Freshness != 6*time.Hour {
		t.Fatalf("model %+v", m)
	}
	if len(m.Tests) != 4 || m.Tests[3].Ref != "crm.customers.id" || !slices.Equal(m.Tests[2].Values, []string{"open", "closed"}) {
		t.Fatalf("tests %+v", m.Tests)
	}
	if len(m.Contract) != 2 || m.Contract[1].Type != "numeric" || m.Requires[0].Table != "analytics.orders" {
		t.Fatalf("contract %+v requires %+v", m.Contract, m.Requires)
	}
	if !slices.Equal(m.Reads, []string{"analytics.orders", "crm.customers"}) {
		t.Fatalf("reads %v", m.Reads)
	}
	want := map[string][]string{"day": {"analytics.paid.created"}, "revenue": {"analytics.paid.total"}, "region": {"crm.customers.region"}}
	if !reflect.DeepEqual(m.Lineage, want) {
		t.Fatalf("lineage %v", m.Lineage)
	}
	if strings.Contains(m.SQL, "@model") || strings.HasSuffix(m.SQL, ";") {
		t.Fatalf("sql %q", m.SQL)
	}

	single, _ := Parse("-- @model s.t\nSELECT id, upper(name) AS name FROM s.people", "postgresql", "s")
	if !reflect.DeepEqual(single.Lineage, map[string][]string{"id": {"s.people.id"}, "name": {"s.people.name"}}) {
		t.Fatalf("single-table lineage %v", single.Lineage)
	}

	for script, problem := range map[string]string{
		"SELECT 1": "@model",
		"-- @model x.y\n-- @materialize merge\nSELECT 1": "key=",
		"-- @model x.y\nDELETE FROM t":                   "one SELECT",
		"-- @model x.y\n-- @partition day d\nSELECT 1":   "{{partition",
		"-- @model x.y\n-- @partition week d\nSELECT 1":  "day, month or key",
		"-- @model x.y\n-- @test unique\nSELECT 1":       "column",
		"-- @model x.y\n-- @contract a money\nSELECT 1":  "@contract",
		"-- @model x.y\n-- @freshness 5s\nSELECT 1":      "@freshness",
		"-- @model x.y\n-- @wat\nSELECT 1":               "unknown",
	} {
		if _, err := Parse(script, "postgresql", "s"); err == nil || !strings.Contains(err.Error(), problem) {
			t.Fatalf("%q: %v", script, err)
		}
	}
}

func TestGraph(t *testing.T) {
	parse := func(s string) Model {
		m, err := Parse(s, "postgresql", "a")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	models := []Model{
		parse("-- @model report\nSELECT * FROM daily JOIN a.customers USING (id)"),
		parse("-- @model daily\nSELECT * FROM raw.orders"),
		parse("-- @model customers\nSELECT * FROM raw.people"),
	}
	ordered, err := Graph(models)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, m := range ordered {
		names = append(names, m.Name)
	}
	if names[2] != "a.report" || !slices.Equal(ordered[2].Upstream, []string{"a.customers", "a.daily"}) {
		t.Fatalf("order %v %+v", names, ordered[2].Upstream)
	}
	if got := Downstream(ordered, []string{"a.daily"}); !slices.Equal(got, []string{"a.daily", "a.report"}) {
		t.Fatalf("downstream %v", got)
	}
	cyclic := []Model{parse("-- @model x\nSELECT * FROM y"), parse("-- @model y\nSELECT * FROM x")}
	if _, err := Graph(cyclic); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle %v", err)
	}
}
