package pgstore

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// testDB creates a database of its own and returns a pool on it.
func testDB(t *testing.T) *Conn {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("obs_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	u.Path = "/" + name
	db, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		admin.Close()
	})
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil { // idempotent
		t.Fatal(err)
	}
	c, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func labels(kv ...string) model.Labels {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return model.FromMap(m)
}

func TestMetricsWriteSelectCompact(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	now := base.Add(5 * time.Hour)
	st := New(db)
	st.Now = func() time.Time { return now }
	if err := st.Load(ctx); err != nil {
		t.Fatal(err)
	}
	var ss []model.Series
	for _, env := range []string{"e1", "e2"} {
		s := model.Series{Labels: labels("__name__", "up_total", "job", "node", model.Environment, env)}
		for i := 0; i < 4*3600/15; i++ { // four hours every 15 s
			s.Samples = append(s.Samples, model.Sample{T: base.UnixMilli() + int64(i)*15000, V: float64(i)})
		}
		ss = append(ss, s)
	}
	if err := st.Write(ctx, ingest.Sender{Source: "test"}, ingest.Batch{Series: ss}); err != nil {
		t.Fatal(err)
	}
	// Unflushed samples are readable.
	got, err := st.Select(ctx, base.UnixMilli(), now.UnixMilli(), []*promql.Matcher{promql.MustMatcher(promql.MatchEqual, "__name__", "up_total")})
	if err != nil || len(got) != 2 || len(got[0].Samples) != 960 {
		t.Fatalf("buffered read: %d series %v", len(got), err)
	}
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := st.Compact(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 || st.through.Load() != base.Add(4*time.Hour).UnixMilli() {
		t.Fatalf("compacted %d series, watermark %v", n, time.UnixMilli(st.through.Load()))
	}
	var head int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM obs_samples_head`).Scan(&head)
	if head != 0 {
		t.Fatalf("%d head rows left after compaction", head)
	}
	// Reads now come from chunks, scoped by the environment matcher.
	sc := promql.Scope{Environments: []string{"e1"}}
	ms := append([]*promql.Matcher{promql.MustMatcher(promql.MatchEqual, "__name__", "up_total")}, sc.Matchers()...)
	got, err = st.Select(ctx, base.UnixMilli(), now.UnixMilli(), ms)
	if err != nil || len(got) != 1 || len(got[0].Samples) != 960 || got[0].Labels.Get(model.Environment) != "e1" {
		t.Fatalf("chunk read: %+v %v", len(got), err)
	}
	// Late samples behind the watermark are refused.
	late := []model.Series{{Labels: ss[0].Labels, Samples: []model.Sample{{T: base.UnixMilli() + 5, V: 1}}}}
	_ = st.Write(ctx, ingest.Sender{Source: "test"}, ingest.Batch{Series: late})
	if st.Stats.SamplesDropped.Load() == 0 {
		t.Fatal("late sample was not dropped")
	}
	// The engine runs over the store.
	e, _ := promql.Parse(`sum by (wmi_environment) (rate(up_total[5m]))`)
	res, err := (&promql.Engine{}).Instant(ctx, st, e, base.Add(2*time.Hour).UnixMilli())
	if err != nil || len(res.Series) != 2 {
		t.Fatalf("engine: %+v %v", res, err)
	}
	if v := res.Series[0].Samples[0].V; v < 0.066 || v > 0.067 {
		t.Fatalf("rate %v, want 1/15", v)
	}
	// Rollups exist and are read for old ranges.
	var rollups int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM obs_rollups`).Scan(&rollups)
	if rollups == 0 {
		t.Fatal("no rollups written")
	}
	old := Retention{Raw: time.Hour, FiveMin: 90 * 24 * time.Hour, Hour: 400 * 24 * time.Hour}
	got, err = st.SelectWith(ctx, base.UnixMilli(), now.UnixMilli(), ms, old, 0)
	if err != nil || len(got) != 1 || len(got[0].Samples) != 48 {
		t.Fatalf("rollup read: %v samples, %v", len(got), err)
	}
}

func TestSeriesLimit(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	st := New(db)
	st.MaxSeriesPerSender = 3
	_ = st.Load(ctx)
	var ss []model.Series
	for i := 0; i < 10; i++ {
		ss = append(ss, model.Series{Labels: labels("__name__", "x", "i", fmt.Sprint(i)), Samples: []model.Sample{{T: time.Now().UnixMilli(), V: 1}}})
	}
	_ = st.Write(ctx, ingest.Sender{Source: "noisy"}, ingest.Batch{Series: ss})
	if st.Stats.SeriesRefused.Load() != 7 {
		t.Fatalf("refused %d series, want 7", st.Stats.SeriesRefused.Load())
	}
}

func TestLogs(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	st := New(db)
	_ = st.Load(ctx)
	trgm := EnsureTrigram(ctx, db)
	if !trgm.Available {
		t.Log("pg_trgm unavailable; searching without it")
	}
	base := time.Now().Add(-time.Hour).UnixNano()
	var lines []model.LogLine
	for i := 0; i < 300; i++ {
		env := "e1"
		if i%2 == 1 {
			env = "e2"
		}
		lvl := "info"
		if i%10 == 0 {
			lvl = "error"
		}
		lines = append(lines, model.LogLine{T: base + int64(i)*int64(time.Second), Severity: lvl,
			Labels: labels("app", "api", model.Environment, env), Body: fmt.Sprintf("request %d done 50%% of_it", i)})
	}
	if err := st.WriteLogs(ctx, lines); err != nil {
		t.Fatal(err)
	}
	_ = IndexBodies(ctx, db, trgm, 30*24*time.Hour, time.Now())
	en := &logql.Engine{}
	q, _ := logql.Parse(`{app="api"} |= "50%" |= "of_it"`)
	logql.Restrict(q, promql.Scope{Environments: []string{"e1"}}.Matchers())
	res, err := en.SelectLogs(ctx, st, q.Log, base, base+int64(time.Hour), 100, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) != 100 || res.Cursor == "" {
		t.Fatalf("%d lines, cursor %q", len(res.Lines), res.Cursor)
	}
	for _, l := range res.Lines {
		if l.Labels.Get(model.Environment) != "e1" {
			t.Fatalf("scope leaked %v", l.Labels)
		}
	}
	// Newest first, and the next page continues without overlap.
	next, err := en.SelectLogs(ctx, st, q.Log, base, base+int64(time.Hour), 100, false, res.Cursor)
	if err != nil || len(next.Lines) != 50 || next.Lines[0].T >= res.Lines[99].T {
		t.Fatalf("page 2: %d lines %v", len(next.Lines), err)
	}
	// A LIKE wildcard in the filter is literal.
	q, _ = logql.Parse(`{app="api"} |= "%_"`)
	res, _ = en.SelectLogs(ctx, st, q.Log, base, base+int64(time.Hour), 1000, false, "")
	if len(res.Lines) != 0 {
		t.Fatalf("LIKE wildcard not escaped: %d lines", len(res.Lines))
	}
	vol, err := st.LogVolume(ctx, q.Log.Matchers[:1], base, base+int64(time.Hour), 10)
	if err != nil || len(vol) != 2 {
		t.Fatalf("volume %v %v", vol, err)
	}
	// Metric queries over the store.
	mq, _ := logql.Parse(`sum by (wmi_environment) (count_over_time({app="api"} |= "request" [1h]))`)
	mres, err := en.EvalMetric(ctx, st, mq, (base+int64(time.Hour))/1e6, (base+int64(time.Hour))/1e6, 0)
	if err != nil || len(mres.Series) != 2 {
		t.Fatalf("metric: %+v %v", mres, err)
	}
}

func TestSpans(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	st := New(db)
	_ = st.Load(ctx)
	now := time.Now().UnixNano()
	spans := []model.Span{
		{TraceID: "abc", SpanID: "1", Service: "web", Name: "GET /", Start: now, Duration: int64(50 * time.Millisecond), Labels: labels(model.Environment, "e1")},
		{TraceID: "abc", SpanID: "2", ParentSpanID: "1", Service: "api", Name: "query", Start: now + 1e6, Duration: int64(30 * time.Millisecond), Status: 2,
			Attrs: map[string]string{"http.route": "/x"}, Labels: labels(model.Environment, "e1")},
		{TraceID: "def", SpanID: "1", Service: "secret", Name: "x", Start: now, Duration: 1, Labels: labels(model.Environment, "e2")},
	}
	if err := st.WriteSpans(ctx, spans); err != nil {
		t.Fatal(err)
	}
	sc := TraceScope{Environments: []string{"e1"}}
	tr, err := st.Trace(ctx, sc, "ABC", now-1e9, now+1e9)
	if err != nil || len(tr) != 2 {
		t.Fatalf("trace %v %v", tr, err)
	}
	if tr, _ := st.Trace(ctx, sc, "def", now-1e9, now+1e9); len(tr) != 0 {
		t.Fatal("trace outside scope returned")
	}
	found, err := st.SearchTraces(ctx, sc, TraceSearch{ErrorsOnly: true, Attrs: map[string]string{"http.route": "/x"}, From: now - 1e9, To: now + 1e9})
	if err != nil || len(found) != 1 || found[0].RootService != "web" || found[0].Spans != 2 || found[0].Errors != 1 {
		t.Fatalf("search %+v %v", found, err)
	}
	many, err := st.TracesSpans(ctx, sc, []string{"abc", "def"}, now-1e9, now+1e9, 100)
	if err != nil || len(many["abc"]) != 2 || len(many["def"]) != 0 || many["abc"][1].Attrs["http.route"] != "/x" {
		t.Fatalf("traces spans %+v %v", many, err)
	}
	if capped, _ := st.TracesSpans(ctx, TraceScope{All: true}, []string{"abc", "def"}, now-1e9, now+1e9, 1); len(capped["abc"])+len(capped["def"]) != 1 {
		t.Fatalf("span cap ignored: %+v", capped)
	}
	edges, err := st.ServiceGraph(ctx, sc, now-1e9, now+1e9)
	if err != nil || len(edges) != 1 || edges[0].Client != "web" || edges[0].Server != "api" {
		t.Fatalf("graph %+v %v", edges, err)
	}
	svcs, _ := st.Services(ctx, TraceScope{All: true}, now-1e9, now+1e9)
	if strings.Join(svcs, ",") != "api,secret,web" {
		t.Fatalf("services %v", svcs)
	}
}

func TestExpire(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	st := New(db)
	now := time.Now()
	st.Now = func() time.Time { return now }
	_ = ensure(ctx, db, logParts, now.Add(-20*24*time.Hour), now.Add(-18*24*time.Hour))
	_ = st.Load(ctx)
	before, _ := partitions(ctx, db, "obs_logs")
	if err := st.Expire(ctx, DefaultRetention); err != nil {
		t.Fatal(err)
	}
	after, _ := partitions(ctx, db, "obs_logs")
	if len(after) >= len(before) {
		t.Fatalf("no log partitions dropped (%d -> %d)", len(before), len(after))
	}
	for _, p := range after {
		if p.hi <= now.Add(-DefaultRetention.Logs).UnixNano() {
			t.Fatalf("expired partition %s kept", p.name)
		}
	}
}
