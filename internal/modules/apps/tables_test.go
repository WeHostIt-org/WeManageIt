package apps

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestTableErrors: what a database driver says about a connection it cannot
// use repeats it, so an app hears a fixed sentence.
func TestTableErrors(t *testing.T) {
	const value = "Kt6yHb3qVx9mDs5rJw8n"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, dsn := range []string{value, "postgres://app:" + value + "@db.example.com:none/shop", "app:" + value + "@tcp(db.example.com:1", value + "/" + value} {
		_, pg := postgresRun(ctx, dsn, "select", "SELECT 1", nil)
		_, my := mysqlRun(ctx, dsn, "select", "SELECT 1", nil)
		for _, err := range []error{pg, my} {
			if err == nil {
				t.Fatalf("%q was accepted", dsn)
			}
			if s := databaseError(err); strings.Contains(s, value) || !strings.Contains(s, "could not be reached") {
				t.Errorf("said %q", s)
			}
		}
	}
	for want, err := range map[string]error{
		"SQLSTATE 23505": fmt.Errorf("x: %w", &pgconn.PgError{Code: "23505", Message: value, Detail: value}),
		"error 1062":     &mysql.MySQLError{Number: 1062, Message: value},
		"in time":        fmt.Errorf("%s: %w", value, context.DeadlineExceeded),
		"reached":        errors.Join(&pgconn.PgError{Code: value}),
	} {
		if s := databaseError(err); strings.Contains(s, value) || !strings.Contains(s, want) {
			t.Errorf("%s: %q", want, s)
		}
	}
}

// TestTableConsumer: an agreement ends when the table names another
// connection, dialect, table, operations or columns, or the app opens to
// others.
func TestTableConsumer(t *testing.T) {
	publisher := "u1"
	a := App{ID: "a1", Name: "Shop", Publisher: "dana", UpdatedBy: "kim", publisher: &publisher}
	base := Table{Name: "orders", Table: "orders", Dialect: "postgresql", Connection: "SHOP_DB"}
	c := tableConsumer(a, base)
	if c.Kind != "app" || c.User.ID != "u1" || len(c.Editors) != 2 {
		t.Fatalf("%+v", c)
	}
	for _, change := range []func(*Table){func(x *Table) { x.Table = "o" }, func(x *Table) { x.Dialect = "mysql" }, func(x *Table) { x.Connection = "OTHER" }, func(x *Table) { x.Operations = []string{"select", "delete"} }, func(x *Table) { x.Columns = []string{"id"} }} {
		x := base
		change(&x)
		if tableConsumer(a, x).Print == c.Print {
			t.Errorf("the same print for %+v", x)
		}
	}
	open := a
	open.Access = "anonymous"
	if tableConsumer(open, base).Print == c.Print {
		t.Error("the same print for an app anybody may open")
	}
	x := base
	x.Operations = []string{}
	if tableConsumer(a, x).Print != c.Print {
		t.Error("another print for the same table")
	}
}
