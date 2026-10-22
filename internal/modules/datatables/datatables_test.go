package datatables

import (
	"slices"
	"strings"
	"testing"
)

func TestTables(t *testing.T) {
	cases := []struct {
		sql           string
		reads, writes []string
	}{
		{`SELECT * FROM orders o JOIN sales."Line Items" l ON l.order_id=o.id`, []string{"app.orders", "sales.Line Items"}, nil},
		{`INSERT INTO Orders(item) SELECT item FROM staging.import -- FROM ignored
 WHERE note <> 'select * from nowhere'`, []string{"staging.import"}, []string{"app.orders"}},
		{`UPDATE public.stock SET qty=qty-1 FROM orders WHERE stock.id=orders.stock_id`, []string{"app.orders"}, []string{"public.stock"}},
		{`/* nothing from here */ CREATE TABLE IF NOT EXISTS reports.daily (d date)`, nil, []string{"reports.daily"}},
		{`delete from t; truncate table u`, nil, []string{"app.t", "app.u"}},
	}
	for _, c := range cases {
		reads, writes := tables(c.sql, "app")
		if !slices.Equal(reads, c.reads) || !slices.Equal(writes, c.writes) {
			t.Fatalf("%s:\nreads %v writes %v", c.sql, reads, writes)
		}
	}
}

func TestChangeStatements(t *testing.T) {
	in := ChangeInput{Action: "create_table", Schema: "app", Table: "orders"}
	in.Columns = append(in.Columns, struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Nullable bool   `json:"nullable"`
		Default  string `json:"default"`
		Key      bool   `json:"key"`
	}{Name: "id", Type: "bigserial", Key: true}, struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Nullable bool   `json:"nullable"`
		Default  string `json:"default"`
		Key      bool   `json:"key"`
	}{Name: "created", Type: "timestamptz", Default: "now()", Nullable: true})
	sql, err := in.statement([]string{"app"})
	want := "CREATE TABLE \"app\".\"orders\" (\n  \"id\" bigserial NOT NULL,\n  \"created\" timestamptz DEFAULT now(),\n  PRIMARY KEY (\"id\")\n)"
	if err != nil || sql != want {
		t.Fatalf("%q %v", sql, err)
	}
	for _, bad := range []ChangeInput{
		{Action: "create_schema", Schema: "x; drop"},
		{Action: "drop_table", Schema: "app", Table: `t"`},
		{Action: "add_column", Schema: "app", Table: "t"},
		{Action: "rename_column", Schema: "app", Table: "t", Column: "a"},
		{Action: "launch", Schema: "app", Table: "t"},
		{Action: "drop_table", Schema: "elsewhere", Table: "t"},
	} {
		if _, err := bad.statement([]string{"app"}); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	bad := in
	bad.Columns = bad.Columns[:1]
	bad.Columns[0].Type = "text; drop table x"
	if _, err := bad.statement([]string{"app"}); err == nil || !strings.Contains(err.Error(), "offered types") {
		t.Fatalf("free type %v", err)
	}
}
