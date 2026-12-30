package flows

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// TestFetchedPrices: fetched prices are used below an administrator's own
// and above the built-in ones, for their provider only; a failed fetch
// keeps them and says why, and is tried again sooner.
func TestFetchedPrices(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "flows_prices_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `CREATE TABLE jobs(id uuid PRIMARY KEY);`+schemaAI+schemaPriceList); err != nil {
		t.Fatal(err)
	}
	entry := func(name, provider, in, out string) string {
		return `"` + name + `":{"litellm_provider":"` + provider + `","mode":"chat","input_cost_per_token":` + in + `,"output_cost_per_token":` + out + `}`
	}
	body, status := "", 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	m := &Module{DB: db, testClient: srv.Client(), testSettings: &Settings{}}
	price := func(provider, model string) llm.Price {
		p, _ := m.price(ctx, provider, model)
		return p
	}
	if s, err := m.priceSource(ctx); err != nil || s.Enabled || s.due(time.Now()) {
		t.Fatalf("fetching is off until an administrator turns it on: %+v %v", s, err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO ai_prices(model,input,output) VALUES('gpt-own',7,8)`); err != nil {
		t.Fatal(err)
	}
	src := AIPriceSource{Enabled: true, URL: srv.URL}
	if !src.due(time.Now()) {
		t.Fatal("a list never read is due")
	}
	body = "{" + entry("gpt-a", "openai", "1e-06", "2e-06") + "," + entry("gpt-own", "openai", "1e-06", "2e-06") + "," + entry("claude-opus-5-5", "anthropic", "3e-06", "9e-06") + "}"
	s, err := m.fetchPrices(ctx, src)
	if err != nil || s.Models != 3 || s.Changed != 3 || s.Error != "" || s.UpdatedAt == nil {
		t.Fatalf("first fetch: %+v %v", s, err)
	}
	if p := price("ai_openai", "gpt-a"); p.Input != 1 || p.Output != 2 {
		t.Fatalf("gpt-a = %+v", p)
	}
	if p := price("ai_openai", "gpt-own"); p.Input != 7 {
		t.Fatalf("an administrator's price must win: %+v", p)
	}
	if p := price("ai_anthropic", "claude-opus-5-5"); p.Input != 3 {
		t.Fatalf("a fetched price must win over the built-in one: %+v", p)
	}
	if _, ok := m.price(ctx, "ai_openai_compatible", "gpt-a"); ok {
		t.Fatal("OpenAI's price was used for another provider")
	}
	// Only what differs counts as changed, and a model that leaves the list
	// keeps its price.
	body = "{" + entry("gpt-own", "openai", "1e-06", "2e-06") + "," + entry("claude-opus-5-5", "anthropic", "4e-06", "9e-06") + "}"
	if s, err = m.fetchPrices(ctx, s); err != nil || s.Changed != 1 {
		t.Fatalf("second fetch: %+v %v", s, err)
	}
	if price("ai_openai", "gpt-a").Input != 1 || price("ai_anthropic", "claude-opus-5-5").Input != 4 {
		t.Fatal("prices after the second fetch")
	}
	if s.due(time.Now().Add(23*time.Hour)) || !s.due(time.Now().Add(25*time.Hour)) {
		t.Fatal("prices are fetched daily")
	}
	for _, bad := range []struct {
		status int
		body   string
	}{{503, "busy"}, {200, "<html>sign in</html>"}, {200, "{}"}} {
		status, body = bad.status, bad.body
		if s, err = m.fetchPrices(ctx, s); err == nil || s.Error == "" {
			t.Fatalf("%d %q was taken for prices", bad.status, bad.body)
		}
	}
	if price("ai_openai", "gpt-a").Input != 1 {
		t.Fatal("a failed fetch lost the earlier prices")
	}
	saved, err := m.priceSource(ctx)
	if err != nil || saved.Error == "" || saved.UpdatedAt == nil || saved.Models != 2 {
		t.Fatalf("status = %+v %v", saved, err)
	}
	if !s.due(time.Now().Add(61 * time.Minute)) {
		t.Fatal("a failed fetch is tried again within the hour")
	}
}
