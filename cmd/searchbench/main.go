// Command searchbench measures search at scale (docs/design/search.md
// §12.5): it seeds a scratch schema with servers, containers, stacks,
// workspace items and audit entries, then times the palette, the search
// page with facets and audit text search, as an administrator and as a
// viewer, and prints p50 and p95.
//
//	go run ./cmd/searchbench -db postgres://… -servers 500 -containers 50 -audit 1000000
//
// The schema is dropped afterwards unless -keep is set.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
)

// fatal logs an error and exits, as log.Fatal did.
func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

func main() {
	dsn := flag.String("db", os.Getenv("TEST_DATABASE_URL"), "PostgreSQL URL")
	servers := flag.Int("servers", 500, "servers")
	containers := flag.Int("containers", 50, "containers per server")
	audit := flag.Int("audit", 1000000, "audit entries")
	runs := flag.Int("runs", 50, "queries per measurement")
	keep := flag.Bool("keep", false, "keep the schema")
	explain := flag.Bool("explain", false, "log entity search plans")
	flag.Parse()
	if *dsn == "" {
		fatal("-db or TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, *dsn)
	if err != nil {
		fatal("Opening the database failed", "error", err)
	}
	schema := "searchbench_" + strings.ReplaceAll(platform.ID(), "-", "")[:8]
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		fatal("Creating the schema failed", "schema", schema, "error", err)
	}
	if !*keep {
		defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	}
	u, _ := url.Parse(*dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		fatal("Opening the scratch schema failed", "error", err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(make([]byte, 32))
	m, err := search.New(ctx, db, vault)
	if err != nil {
		fatal("Starting search failed", "error", err)
	}
	m.Unlimited, m.Explain = true, *explain
	for _, t := range []string{"server", "container", "stack", "action"} {
		m.Register(&search.Type{Name: t, Label: t, Fields: []search.Field{{Name: "server", Kind: "ref", Ref: "server", Facet: true}, {Name: "state", Kind: "enum", Facet: true}, {Name: "kind", Kind: "enum", Facet: true}}})
	}
	words := []string{"web", "api", "db", "cache", "queue", "auth", "shop", "mail", "proxy", "worker", "metrics", "search", "billing", "edge", "vpn"}
	images := []string{"nginx:1.27", "postgres:18", "redis:7", "traefik:3", "grafana/grafana:11", "ghcr.io/acme/api:2.4", "mariadb:11"}
	name := func(i int) string {
		return fmt.Sprintf("%s-%s-%02d", words[i%len(words)], words[(i/len(words))%len(words)], i%97)
	}

	start := time.Now()
	var docs []search.Doc
	for s := 0; s < *servers; s++ {
		id := fmt.Sprintf("srv-%d", s)
		docs = append(docs, search.Doc{Type: "server", ID: id, Name: name(s), Keywords: []string{"agent"}, ACLAny: []string{"server/" + id}, Facets: map[string]any{"kind": "agent", "tag": []string{words[s%5]}}})
		for c := 0; c < *containers; c++ {
			docs = append(docs, search.Doc{Type: "container", ID: fmt.Sprintf("%s/c%d", id, c), Name: name(s*31 + c), Keywords: []string{images[c%len(images)]},
				ACLAny: []string{"server/" + id}, Refs: []string{"server/" + id}, Facets: map[string]any{"server": id, "state": []string{"running", "exited"}[c%7/6], "image": images[c%len(images)]}})
		}
		for k := 0; k < 6; k++ {
			docs = append(docs, search.Doc{Type: "stack", ID: fmt.Sprintf("%s/s%d", id, k), Name: name(s*7 + k), ACLAny: []string{"stack/" + id}, MinRole: "admin", Grantable: true, Refs: []string{"server/" + id}, Facets: map[string]any{"server": id}})
		}
	}
	for i := 0; i < 5000; i++ {
		docs = append(docs, search.Doc{Type: "action", ID: fmt.Sprint("a", i), Name: name(i) + "-deploy", Body: "Deploys " + name(i), ACLAny: []string{"item/action/a" + fmt.Sprint(i)}})
	}
	if err := m.Seed(ctx, docs); err != nil {
		fatal("Indexing documents failed", "error", err)
	}
	slog.Info("Indexed documents", "documents", len(docs), "took", time.Since(start).Round(time.Millisecond))

	start = time.Now()
	if _, err := db.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome,created_at,address,details)
 SELECT (ARRAY['root','ann','bob','ops','ci'])[1+g%5],(ARRAY['api.request','stack.deploy','container.restart','auth.login','job.run'])[1+g%5],
 'POST /api/stacks/'||(g%3000)||'/deploy',CASE WHEN g%17=0 THEN 'failure' ELSE 'success' END,now()-make_interval(secs=>g*2.6),'10.0.'||(g%250)||'.'||(g%200),
 jsonb_build_object('query',jsonb_build_object('q',(ARRAY['nginx','postgres','timeout','refused','deploy'])[1+g%5]))
 FROM generate_series(1,$1) g`, *audit); err != nil {
		fatal("Seeding audit entries failed", "error", err)
	}
	slog.Info("Seeded audit entries", "entries", *audit, "took", time.Since(start).Round(time.Millisecond))
	start = time.Now()
	m.BuildIndexes(ctx)
	if _, err := db.Exec(ctx, `ANALYZE search_docs; ANALYZE audit`); err != nil {
		fatal("Analyzing tables failed", "error", err)
	}
	slog.Info("Built the audit and alert indexes", "took", time.Since(start).Round(time.Millisecond))

	mux := http.NewServeMux()
	m.RegisterRoutes(mux)
	admin := platform.User{ID: platform.ID(), Username: "root", Role: "admin"}
	viewer := platform.User{ID: platform.ID(), Username: "vera", Role: "viewer"}
	measure := func(label string, u platform.User, path func(i int) string) {
		var took []time.Duration
		for i := 0; i < *runs; i++ {
			req := httptest.NewRequest("GET", path(i), nil).WithContext(platform.WithUser(ctx, u))
			rec := httptest.NewRecorder()
			t := time.Now()
			mux.ServeHTTP(rec, req)
			took = append(took, time.Since(t))
			if rec.Code != 200 {
				fatal("Query failed", "label", label, "status", rec.Code, "body", rec.Body.String())
			}
		}
		slices.Sort(took)
		fmt.Printf("%-40s p50 %7s  p95 %7s\n", label, took[len(took)/2].Round(100*time.Microsecond), took[len(took)*95/100].Round(100*time.Microsecond))
	}
	word := func(i int) string { return words[rand.IntN(len(words))] }
	for _, u := range []platform.User{admin, viewer} {
		measure("palette "+u.Role, u, func(i int) string { return "/api/search?q=" + word(i) })
		measure("palette prefix "+u.Role, u, func(i int) string { return "/api/search?q=" + url.QueryEscape(word(i)[:2]+"*") })
		measure("results+facets "+u.Role, u, func(i int) string {
			return "/api/search/results?facets=1&q=" + url.QueryEscape("type:container state:exited "+word(i))
		})
	}
	measure("audit text, selective, 30 days", admin, func(i int) string {
		return "/api/search/text?from=-30d&q=" + url.QueryEscape("in:audit failure "+[]string{"ann", "bob", "ops"}[i%3])
	})
	measure("audit text, common, 30 days", admin, func(i int) string {
		return "/api/search/text?from=-30d&q=" + url.QueryEscape("in:audit deploy")
	})
	measure("audit text, field, 24 hours", admin, func(i int) string {
		return "/api/search/text?q=" + url.QueryEscape("in:audit actor:ci action:job.*")
	})
}
