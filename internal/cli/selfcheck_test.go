package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSelfCheckSlowDatabase: a database that takes the connection and says
// nothing is told apart from one that is not there.
func TestSelfCheckSlowDatabase(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	env := map[string]string{"DATA_DIR": t.TempDir(), "LOCAL_ADDR": "127.0.0.1:1", "DATABASE_URL": "postgres://wmi@" + silent.Addr().String() + "/none?sslmode=disable"}
	c := &CLI{Getenv: func(k string) string { return env[k] }}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	list := c.findings(ctx)
	if last := list[len(list)-1]; last.Check != "Database" || last.State != "problem" || last.Detail != "did not answer in time" || last.Advice == "" {
		t.Fatalf("%+v", list)
	}
}

func TestSelfCheck(t *testing.T) {
	ready := 200
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(ready) }))
	defer core.Close()
	data := t.TempDir()
	env := map[string]string{"DATA_DIR": data, "LOCAL_ADDR": strings.TrimPrefix(core.URL, "http://"), "DATABASE_URL": "postgres://wmi:hunter2@127.0.0.1:1/none?connect_timeout=1"}
	var limit time.Duration
	run := func() (map[string]Finding, string, error) {
		var out, errs bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Getenv: func(k string) string { return env[k] }, CheckTimeout: limit}
		err := c.selfCheck(context.Background(), []string{"--json"})
		var report struct{ Findings []Finding }
		if e := json.Unmarshal(out.Bytes(), &report); e != nil {
			t.Fatalf("%v: %s", e, out.String())
		}
		found := map[string]Finding{}
		for _, f := range report.Findings {
			found[f.Check] = f
			if f.State != "ok" && f.Advice == "" {
				t.Errorf("%s says nothing about what to do", f.Check)
			}
		}
		return found, out.String(), err
	}
	found, text, err := run()
	if err == nil || found["Core"].State != "ok" || found["Vault key"].State != "problem" || found["Database backups"].State != "warning" || found["Database"].State != "problem" {
		t.Fatalf("%v: %s", err, text)
	}
	if strings.Contains(text, "hunter2") {
		t.Fatal("the database password is in the answer")
	}

	if err := os.WriteFile(filepath.Join(data, "master.key"), []byte("very-private"), 0o600); err != nil {
		t.Fatal(err)
	}
	ready = 503
	found, text, _ = run()
	if found["Vault key"].State != "ok" || found["Core"].State != "problem" || strings.Contains(text, "very-private") {
		t.Fatal(text)
	}
	if raw := os.Getenv("TEST_DATABASE_URL"); raw != "" {
		env["DATABASE_URL"] = raw
		// This is about what is said of a database that answers: one shared
		// with every other test package can take longer than the 30 seconds
		// a person waits to accept a connection.
		limit = 5 * time.Minute
		if found, text, _ = run(); found["Database"].State != "ok" || found["Clock"].State == "" {
			t.Fatal(text)
		}
	}
}
