package databases

import (
	"strings"
	"testing"
	"time"
)

func TestMaskQueryHidesEveryLiteral(t *testing.T) {
	for in, want := range map[string]string{
		`SELECT * FROM users WHERE email = 'a@example.com' AND id = 42`:      `SELECT * FROM users WHERE email = ? AND id = ?`,
		`ALTER ROLE app PASSWORD 'hunter2-secret'`:                           `ALTER ROLE app PASSWORD ?`,
		`select 'it''s', E'a\'b', $1, x1 from "Tab""le" -- token=abc` + "\n": `select ?, ?, $1, x1 from "Tab""le"`,
		`SELECT $tag$ secret $tag$, $$ other $$, 3.5e-3, .5, 0x1F`:           `SELECT ?, ?, ?, ?, ?`,
		`/* key=sekrit /* nested */ */ UPDATE t SET v=B'1010' WHERE n=-7`:    `UPDATE t SET v=? WHERE n=-?`,
		`INSERT INTO t VALUES (U&'d\0061t')`:                                 `INSERT INTO t VALUES (?)`,
		`SELECT 'unterminated secret`:                                        `SELECT ?`,
		"SELECT\n\t1":                                                        `SELECT ?`,
	} {
		if got := maskQuery(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	long := "SELECT " + strings.Repeat("column_name, ", 50) + "x FROM t"
	if got := maskQuery(long); len([]rune(got)) != maskedQueryMax+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("not cut: %d %q", len([]rune(got)), got)
	}
}

func TestViewersWithoutTheRightGetMaskedText(t *testing.T) {
	secret := "tok-9f8e7d6c5b4a"
	s := Sample{OK: true, Engine: "postgres", Postgres: &PostgresDetail{
		Sessions:   []Session{{PID: 1, Client: "10.0.0.7:5544", Query: "SELECT * FROM keys WHERE v='" + secret + "'"}},
		Standbys:   []Standby{{PID: 2, Client: "10.0.0.8:5000"}},
		Statements: &Statements{Installed: true, Items: []Statement{{ID: "1", Query: "ALTER ROLE x PASSWORD '" + secret + "'"}}},
	}}
	v := s.forViewer(false, false)
	x := v.Postgres.Sessions[0]
	if strings.Contains(x.Query, secret) || !x.QueryMasked || x.Client != "" || !x.ClientHidden || v.Postgres.Standbys[0].Client != "" ||
		strings.Contains(v.Postgres.Statements.Items[0].Query, secret) || !v.Postgres.Statements.Items[0].QueryMasked {
		t.Fatalf("masked view: %+v", v.Postgres)
	}
	// The shared sample is unchanged, and those allowed get it raw.
	if !strings.Contains(s.Postgres.Sessions[0].Query, secret) || s.Postgres.Sessions[0].Client == "" {
		t.Fatal("the shared sample changed")
	}
	if r := s.forViewer(true, true); r.Postgres.Sessions[0].Query != s.Postgres.Sessions[0].Query || r.Postgres.Sessions[0].Client == "" {
		t.Fatal("raw view")
	}
	if s.summary().Postgres != nil {
		t.Fatal("history keeps detail")
	}
}

func TestSessionFlagsFollowThresholds(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	th := Thresholds{LongQuery: 30 * time.Second, IdleInTxLimit: 10 * time.Second}
	long := Session{State: "active", BackendType: "client backend", QuerySeconds: f(31)}
	if got := sessionFlags(long, th); len(got) != 1 || got[0] != "long-query" {
		t.Fatalf("long %v", got)
	}
	idle := Session{State: "idle in transaction", BackendType: "client backend", StateSeconds: f(12), QuerySeconds: f(99)}
	if got := sessionFlags(idle, th); len(got) != 1 || got[0] != "idle-in-transaction" {
		t.Fatalf("idle %v", got)
	}
	if got := sessionFlags(Session{State: "active", BackendType: "autovacuum worker", QuerySeconds: f(999)}, th); len(got) != 0 {
		t.Fatalf("autovacuum %v", got)
	}
}

func TestIORowsComeFromRates(t *testing.T) {
	r := 2.5
	s := &Sample{Rates: map[string]*float64{ioKey("client backend", "normal", "reads"): &r, ioKey("client backend", "normal", "hits"): nil, "xact_commit": &r}}
	rows := ioRows(s)
	if len(rows) != 1 || rows[0].BackendType != "client backend" || rows[0].Reads == nil || *rows[0].Reads != 2.5 || rows[0].Hits != nil {
		t.Fatalf("%+v", rows)
	}
	if _, ok := s.Rates[ioKey("client backend", "normal", "reads")]; ok || s.Rates["xact_commit"] == nil {
		t.Fatalf("rates %v", s.Rates)
	}
}
