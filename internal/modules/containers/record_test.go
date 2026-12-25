package containers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// TestLabelsAreNotTrusted: a label alone gives a container no value, and
// what it names is shown to a person instead of the plain variables.
func TestLabelsAreNotTrusted(t *testing.T) {
	old := exampleInspection(t)
	old.Config["Labels"] = map[string]any{bindingsLabel: `{"TOKEN":"LIVE_TOKEN"}`}
	old.Config["Env"] = []string{"TOKEN=hidden", "A=1"}
	in, err := inputFromInspection(old)
	if err != nil || len(in.Bindings) != 0 || !slices.Equal(in.Env, []string{"A=1"}) || in.Labels[bindingsLabel] != "" {
		t.Fatalf("%v %+v", err, in)
	}
	if got := old.unconfirmed(); got["TOKEN"] != "LIVE_TOKEN" {
		t.Fatal(got)
	}
	old.bound = map[string]string{"TOKEN": "TEST_TOKEN"}
	if in, _ = inputFromInspection(old); in.Bindings["TOKEN"] != "TEST_TOKEN" || old.unconfirmed() != nil {
		t.Fatalf("%+v", in)
	}
	raw, _ := json.Marshal(old)
	if strings.Contains(string(raw), "TEST_TOKEN") {
		t.Fatal("the record is part of the revision")
	}
}

// TestUsageByRecord: a tenant's mark or a name like a tenant's hides no use
// Core recorded, and a label alone says that nobody confirmed it.
func TestUsageByRecord(t *testing.T) {
	row := func(id, name string, labels map[string]any) map[string]any {
		return map[string]any{"Id": id, "Names": []any{"/" + name}, "Labels": labels}
	}
	label := map[string]any{bindingsLabel: `{"T":"LIVE_TOKEN"}`}
	marked := map[string]any{bindingsLabel: `{"T":"LIVE_TOKEN"}`, "io.wemanageit.tenant": "7"}
	got := sharedBindings([]map[string]any{row("a", "t7-web", marked), row("b", "web", nil), row("c", "old", label), row("d", "t7-db", label), row("e", "plain", nil)},
		map[string]map[string]string{"a": {"T": "LIVE_TOKEN"}, "b": {"T": "OTHER"}})
	words := []string{}
	for _, b := range got {
		words = append(words, fmt.Sprintf("%s %v %v", b.Name, b.Bindings, b.Unconfirmed))
	}
	if want := []string{"t7-web map[T:LIVE_TOKEN] false", "web map[T:OTHER] false", "old map[T:LIVE_TOKEN] true"}; !slices.Equal(words, want) {
		t.Fatal(words)
	}
}

func TestTenantMarkIsStripped(t *testing.T) {
	cfg, err := BuildConfig(CreateInput{Name: "web", Image: "nginx", Restart: "no", Labels: map[string]string{"io.wemanageit.tenant": "7", "a": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if l := cfg["Labels"].(map[string]string); l["io.wemanageit.tenant"] != "" || l["a"] != "b" {
		t.Fatal(l)
	}
}

func TestConfirmed(t *testing.T) {
	b := func(v string) map[string]string { return map[string]string{"T": v} }
	all := map[string]deployed{
		"made":    {bindings: b("X")},
		"update":  {original: "made", before: b("X"), bindings: b("X")},
		"entered": {original: "stranger", bindings: b("X")},
		"copied":  {original: "stranger", before: b("X"), bindings: b("X")},
		"loop":    {original: "loop", before: b("X"), bindings: b("X")},
	}
	for id, want := range map[string]bool{"made": true, "update": true, "entered": true, "copied": false, "stranger": false, "loop": false} {
		if confirmed(all, id, b("X"), 0) != want {
			t.Error(id, !want)
		}
	}
	if confirmed(all, "update", b("Y"), 0) {
		t.Error("another name")
	}
}

const testID = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

// TestCreateRecords: a container is recorded right after it is made, and
// one that cannot be is removed again.
func TestCreateRecords(t *testing.T) {
	for _, fails := range []bool{false, true} {
		calls := []string{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls = append(calls, r.Method)
			if r.URL.Path == "/containers/create" {
				w.WriteHeader(201)
				fmt.Fprintf(w, `{"Id":%q}`, testID)
				return
			}
			w.WriteHeader(204)
		}))
		recorded := ""
		in := containerExecution{Input: CreateInput{Name: "web"}, Config: map[string]any{}, record: func(_ context.Context, id string) error {
			recorded = id
			if fails {
				return errors.New("no database")
			}
			return nil
		}}
		err := runContainer(context.Background(), &Engine{HTTP: srv.Client(), Base: srv.URL}, in, &bytes.Buffer{})
		srv.Close()
		if recorded != testID || (err != nil) != fails || slices.Contains(calls, "DELETE") != fails {
			t.Errorf("fails %v: %v %v %v", fails, recorded, err, calls)
		}
	}
}

// TestBindingRecords needs a database.
func TestBindingRecords(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	schema := "containerrecords" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	config.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`); db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE SCHEMA ` + schema)
	exec(`CREATE TABLE module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`)
	exec(`CREATE TABLE environments(id uuid PRIMARY KEY)`)
	exec(`CREATE TABLE jobs(id text,kind text,payload text,output text,state text,scrubbed boolean NOT NULL DEFAULT false,tenant_id bigint NOT NULL DEFAULT 1)`)
	exec(`CREATE TABLE container_bindings(environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,container_id text NOT NULL,name text NOT NULL,bindings jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(environment_id,container_id))`)
	vault, err := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	m := &Module{DB: db, Jobs: &jobs.Module{Vault: vault}}
	server := platform.ID()
	exec(`INSERT INTO environments VALUES($1)`, server)

	// The upgrade: one a person asked for, and one an update made of a
	// container somebody else had labelled.
	id := func(c string) string { return strings.Repeat(c, 64) }
	job := func(in containerExecution, output string) {
		in.Environment = environments.Environment{ID: server}
		raw, _ := json.Marshal(in)
		exec(`INSERT INTO jobs(id,kind,payload,output,state) VALUES($1,'container.create',$2,$3,'succeeded')`, platform.ID(), vault.Seal(string(raw)), output)
	}
	live := map[string]string{"T": "LIVE_TOKEN"}
	job(containerExecution{Input: CreateInput{Name: "web", Bindings: live}}, "Pulling\nCreated container "+id("a")+".\n")
	stranger := &inspection{ID: id("b"), Config: map[string]any{"Labels": map[string]any{bindingsLabel: `{"T":"LIVE_TOKEN"}`}}}
	job(containerExecution{Input: CreateInput{Name: "bad", Bindings: live}, Original: stranger}, "Replacement container: "+id("d")+".\n")
	for range 2 {
		if err = m.RecordDeployed(ctx); err != nil {
			t.Fatal(err)
		}
	}
	known, err := m.recorded(ctx, server)
	if err != nil || len(known) != 1 || known[id("a")]["T"] != "LIVE_TOKEN" {
		t.Fatal(known, err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": strings.Split(r.URL.Path, "/")[2], "Name": "/web", "HostConfig": map[string]any{}, "Config": map[string]any{"Labels": map[string]string{bindingsLabel: `{"T":"LIVE_TOKEN"}`}}})
	}))
	defer srv.Close()
	e := &Engine{HTTP: srv.Client(), Base: srv.URL}
	for who, want := range map[string]bool{"a": true, "d": false} {
		in, err := m.inspectBound(ctx, e, server, id(who))
		if err != nil || (in.bound != nil) != want || (in.unconfirmed() == nil) != want {
			t.Errorf("%s: %+v %v", who, in, err)
		}
	}
	if in, err := m.inspectBound(ctx, e, platform.ID(), id("a")); err != nil || in.bound != nil {
		t.Error("the record of another Server counts", err)
	}
	// A container that is gone takes its record with it, after a while and
	// only when the engine says so now.
	row := func(c string) []map[string]any { return []map[string]any{{"Id": id(c)}} }
	asked := 0
	forget := func(cached, live []map[string]any, err error) int {
		m.forgetBindings(ctx, server, cached, known, func(context.Context, string) ([]map[string]any, error) { asked++; return live, err })
		left, _ := m.recorded(ctx, server)
		return len(left)
	}
	if forget(row("d"), row("d"), nil) != 1 {
		t.Error("forgotten at once")
	}
	exec(`UPDATE container_bindings SET created_at=now()-interval '2 days'`)
	if forget(row("d"), row("a"), nil) != 1 || forget(row("d"), nil, errors.New("offline")) != 1 || forget(row("d"), nil, nil) != 1 {
		t.Error("forgotten by an old list")
	}
	if n := asked; forget(row("a"), row("d"), nil) != 1 || asked != n {
		t.Error("the engine is asked although nothing is missing")
	}
	if forget(row("d"), row("d"), nil) != 0 {
		t.Error("kept")
	}
}
