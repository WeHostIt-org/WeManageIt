package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/backup"
	"wemanageit/internal/platform"
)

// TestRAG runs the RAG nodes through the server against a mock OpenAI
// Embeddings endpoint: documents loaded, split and inserted into a
// workspace vector store, a query that finds the right chunk, chunk text
// sealed at rest, the store listed with pgvector's status (and its index
// when the database has pgvector), a snapshot of the schema that leaves
// the index out and restores the chunks, and archiving that keeps every
// row.
func TestRAG(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const key = "sk-embed-test-0123456789"
	var calls atomic.Int64
	embeddings := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/embeddings" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":{"message":"no key"}}`)
			return
		}
		calls.Add(1)
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		data := []map[string]any{}
		for i, text := range body.Input {
			v := make([]float64, 24)
			for _, word := range strings.Fields(strings.ToLower(strings.Trim(text, ".?"))) {
				h := fnv.New32a()
				h.Write([]byte(strings.Trim(word, ".,?")))
				v[h.Sum32()%24]++
			}
			data = append(data, map[string]any{"index": i, "embedding": v})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"model": body.Model, "data": data, "usage": map[string]any{"prompt_tokens": 5 * len(data)}})
	}))
	defer embeddings.Close()

	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "rag", 71)
	call := core.call
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Knowledge"}, 200))
	cred := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Embeddings", "type": "ai_openai",
		"value": map[string]any{"apiKey": key, "baseUrl": embeddings.URL + "/v1", "allowedHosts": strings.TrimPrefix(embeddings.URL, "http://")}}, 200))
	// Flows' cloud calls follow the AI policy (docs/AI.md); the one action that keeps
	// workspaces' AI Credentials working as before.
	call(root, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)

	node := func(id, typ string, params map[string]any) map[string]any {
		n := map[string]any{"id": id, "name": strings.ToUpper(id[:1]) + id[1:], "type": typ, "parameters": params}
		if strings.HasPrefix(typ, "ai.vector") {
			n["credentials"] = map[string]string{"credential": cred}
		}
		return n
	}
	edge := func(from, to string) map[string]any {
		return map[string]any{"id": from + "-" + to, "source": from, "target": to}
	}
	save := func(name string, nodes ...map[string]any) string {
		t.Helper()
		var edges []map[string]any
		for i := 1; i < len(nodes); i++ {
			edges = append(edges, edge(nodes[i-1]["id"].(string), nodes[i]["id"].(string)))
		}
		return idOf(call(root, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": name, "kind": "graph",
			"graph": map[string]any{"nodes": nodes, "edges": edges}}, 200))
	}
	run := func(flow string, input map[string]any) (string, string) {
		t.Helper()
		var res struct {
			JobID, State string
			Result       json.RawMessage
		}
		_ = json.Unmarshal(call(root, "POST", "/api/flows/"+flow+"/call", map[string]any{"version": 1, "input": input, "timeoutSeconds": 120}, 200), &res)
		return res.State, string(res.Result) + "\n" + string(call(root, "GET", "/api/flow-runs/"+res.JobID, nil, 200))
	}

	ingest := save("Ingest Handbook",
		node("start", "trigger.manual", nil),
		node("load", "ai.documentLoader", map[string]any{"text": "{{ $json.text }}", "documentId": "handbook", "metadata": []any{map[string]any{"name": "source", "value": "handbook"}}}),
		node("split", "ai.textSplitter", map[string]any{"chunkSize": 60.0, "chunkOverlap": 0.0}),
		node("insert", "ai.vectorInsert", map[string]any{"store": "Handbook", "model": "text-embedding-3-small"}))
	handbook := "Backups run every night at two.\n\nRestores need the vault master key.\n\nCertificates renew sixty days before expiry."
	if state, out := run(ingest, map[string]any{"text": handbook}); state != "succeeded" || !strings.Contains(out, `"inserted":3`) {
		t.Fatalf("ingest: %s %s", state, out)
	}
	ask := save("Ask Handbook",
		node("start", "trigger.manual", nil),
		node("query", "ai.vectorQuery", map[string]any{"store": "handbook", "model": "text-embedding-3-small", "topK": 1.0, "query": "{{ $json.question }}",
			"filter": map[string]any{"source": "handbook"}}))
	if state, out := run(ask, map[string]any{"question": "what do restores need?"}); state != "succeeded" || !strings.Contains(out, "Restores need the vault master key.") || strings.Contains(out, "Certificates") {
		t.Fatalf("ask: %s %s", state, out)
	}

	// Chunk text is sealed at rest; metadata is plain, for filters.
	var sealed, meta, storeID string
	if err := core.db.QueryRow(ctx, `SELECT content,metadata::text,store_id::text FROM ai_vector_chunks LIMIT 1`).Scan(&sealed, &meta, &storeID); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "night") || strings.Contains(sealed, "vault") || !strings.Contains(meta, `"source": "handbook"`) {
		t.Fatalf("stored chunk: %q %q", sealed, meta)
	}

	var stores struct {
		PGVector struct {
			Available bool
			Reason    string
		}
		Stores []struct {
			ID, Name, Model   string
			Dimensions        int
			Chunks, Documents int64
			Indexed           bool
		}
		CanArchive bool
	}
	_ = json.Unmarshal(call(root, "GET", "/api/flows/ai/vector-stores?workspaceId="+ws, nil, 200), &stores)
	if len(stores.Stores) != 1 || stores.Stores[0].Chunks != 3 || stores.Stores[0].Documents != 1 || stores.Stores[0].Dimensions != 24 ||
		stores.Stores[0].Model != "text-embedding-3-small" || !stores.CanArchive || stores.Stores[0].Indexed != stores.PGVector.Available {
		t.Fatalf("stores: %+v", stores)
	}
	index := "ai_vec_" + strings.ReplaceAll(storeID, "-", "") + "_wmi_vec"
	var indexes int
	_ = core.db.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relname=$1 AND relnamespace=current_schema()::regnamespace`, index).Scan(&indexes)
	if stores.PGVector.Available {
		t.Logf("pgvector is available: searched with the index %s", index)
		if indexes != 1 {
			t.Fatalf("the store's pgvector index is missing")
		}
		// The planner uses it for the store's searches.
		tx, err := core.db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = tx.Exec(ctx, "SET LOCAL enable_seqscan = off")
		rows, err := tx.Query(ctx, fmt.Sprintf(`EXPLAIN SELECT id FROM ai_vector_chunks WHERE store_id='%s'::uuid AND archived_at IS NULL
 ORDER BY (embedding::wmi_ext.vector(24)) OPERATOR(wmi_ext.<=>) (array_fill(1, ARRAY[24])::real[]::wmi_ext.vector(24)) LIMIT 1`, storeID))
		if err != nil {
			t.Fatal(err)
		}
		var plan string
		for rows.Next() {
			var line string
			_ = rows.Scan(&line)
			plan += line + "\n"
		}
		rows.Close()
		tx.Rollback(ctx)
		if !strings.Contains(plan, index) {
			t.Fatalf("searches do not use the index:\n%s", plan)
		}
	} else {
		t.Logf("pgvector is not available (%s): searched exactly", stores.PGVector.Reason)
		if indexes != 0 {
			t.Fatal("an index without pgvector")
		}
	}

	// A snapshot of the schema leaves the pgvector index out and carries
	// the chunks, which open with the same vault.
	copySchema := "rag_copy_" + strings.ReplaceAll(platform.ID(), "-", "")
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+copySchema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+copySchema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", copySchema)
	u.RawQuery = q.Encode()
	copyDB, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	src, err := core.db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := copyDB.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var dump bytes.Buffer
	if _, err = backup.Dump(ctx, src.Conn(), &dump, "test"); err != nil {
		t.Fatalf("dump: %v", err)
	}
	if strings.Contains(dump.String(), "_wmi_vec") || strings.Contains(dump.String(), "wmi_ext") {
		t.Fatal("the snapshot names pgvector")
	}
	if _, err = backup.Restore(ctx, dst.Conn(), io.NopCloser(&dump)); err != nil {
		t.Fatalf("restore: %v", err)
	}
	src.Release()
	dst.Release()
	var copied int
	var copiedSealed string
	if err = copyDB.QueryRow(ctx, `SELECT count(*),min(content) FILTER (WHERE content=$1) FROM ai_vector_chunks WHERE archived_at IS NULL`, sealed).Scan(&copied, &copiedSealed); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{71}, 32))
	if text, _, err := vault.OpenFor("flows.rag.chunk", storeID, copiedSealed); copied != 3 || err != nil || !strings.Contains(handbook, text) {
		t.Fatalf("restored chunks: %d %q %v", copied, text, err)
	}

	// Archiving keeps every row; the store is gone from Flows and the list.
	var archived struct{ Chunks int64 }
	_ = json.Unmarshal(call(root, "POST", "/api/flows/ai/vector-stores/archive", map[string]any{"workspaceId": ws, "store": "Handbook"}, 200), &archived)
	call(root, "POST", "/api/flows/ai/vector-stores/archive", map[string]any{"workspaceId": ws, "store": "Handbook"}, 404)
	_ = json.Unmarshal(call(root, "GET", "/api/flows/ai/vector-stores?workspaceId="+ws, nil, 200), &stores)
	var kept int
	_ = core.db.QueryRow(ctx, `SELECT count(*) FROM ai_vector_chunks`).Scan(&kept)
	if archived.Chunks != 3 || len(stores.Stores) != 0 || kept != 3 {
		t.Fatalf("archive: %+v, %d stores, %d rows", archived, len(stores.Stores), kept)
	}
	if state, out := run(ask, map[string]any{"question": "restores"}); state != "failed" || !strings.Contains(out, "no such vector store") {
		t.Fatalf("ask after archive: %s %s", state, out)
	}
	// Ingest and one query embedded; the query of an archived store did not.
	if calls.Load() != 2 {
		t.Fatalf("%d embedding calls", calls.Load())
	}
}
