package flows

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
)

// wordVector is a mock embedding: each word counts in one of 32
// dimensions, so texts sharing words are alike.
func wordVector(text string) []float64 {
	v := make([]float64, 32)
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !('a' <= r && r <= 'z') }) {
		if len(w) < 3 {
			continue
		}
		h := fnv.New32a()
		h.Write([]byte(w))
		v[h.Sum32()%32]++
	}
	return v
}

// embedServer is a mock OpenAI Embeddings endpoint.
type embedServer struct {
	mu    sync.Mutex
	calls []map[string]any
	srv   *httptest.Server
}

func newEmbedServer(t *testing.T) *embedServer {
	e := &embedServer{}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" || r.Header.Get("Authorization") != "Bearer embed-key" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":{"message":"no key"}}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		e.mu.Lock()
		e.calls = append(e.calls, body)
		e.mu.Unlock()
		var data []map[string]any
		for i, in := range body["input"].([]any) {
			data = append(data, map[string]any{"index": i, "embedding": wordVector(in.(string))})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"model": body["model"], "data": data, "usage": map[string]any{"prompt_tokens": 7 * len(data)}})
	}))
	t.Cleanup(e.srv.Close)
	return e
}

// credsByID describes each Credential ID as its own type and endpoint.
type credsByID map[string]credentials.Info

func (c credsByID) Do(ctx context.Context, use credentials.Use, req *http.Request) (*http.Response, error) {
	switch c[use.Credential].Type {
	case "ai_anthropic":
		req.Header.Set("X-Api-Key", "credential-key")
	default:
		req.Header.Set("Authorization", "Bearer embed-key")
	}
	return http.DefaultClient.Do(req)
}
func (c credsByID) Describe(ctx context.Context, use credentials.Use) (credentials.Info, error) {
	info := c[use.Credential]
	info.ID, info.Name, info.Status = use.Credential, use.Credential, "ready"
	return info, nil
}
func (c credsByID) Done(context.Context, credentials.Use, error) {}

func TestSplitter(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "Sentence number %d talks about backups and restores. ", i)
		if i%8 == 7 {
			b.WriteString("\n\n")
		}
	}
	text := b.String()
	sp := splitter{size: 300, overlap: 80, separators: recursiveSeparators}
	chunks := sp.split(text)
	if len(chunks) < 8 {
		t.Fatalf("%d chunks", len(chunks))
	}
	for i, c := range chunks {
		if runes(c) > 300 {
			t.Fatalf("chunk %d has %d characters", i, runes(c))
		}
		if i > 0 {
			// Each chunk starts with the end of the one before.
			head := strings.Fields(c)[0:3]
			if !strings.Contains(chunks[i-1], strings.Join(head, " ")) {
				t.Fatalf("chunk %d does not overlap: %q / %q", i, chunks[i-1], c)
			}
		}
	}
	for i := 0; i < 40; i++ {
		if !strings.Contains(strings.Join(chunks, " "), fmt.Sprintf("number %d talks", i)) {
			t.Fatalf("sentence %d is lost", i)
		}
	}
	// A word longer than a chunk is cut anyway.
	long := strings.Repeat("x", 250)
	if got := (splitter{size: 100, overlap: 10, separators: recursiveSeparators}).split(long); len(got) != 3 || runes(got[0]) != 100 {
		t.Fatalf("hard split: %d", len(got))
	}

	md := "# Guide\nIntro.\n## Install\nRun it.\n```\n# not a heading\n```\n## Use\nClick.\n# Other\nMore."
	secs := mdSections(md)
	var paths []string
	for _, s := range secs {
		paths = append(paths, headingPath(s.headings))
	}
	if strings.Join(paths, "|") != "Guide|Guide > Install|Guide > Use|Other" || !strings.Contains(secs[1].text, "# not a heading") {
		t.Fatalf("sections: %q %q", paths, secs[1].text)
	}
}

func TestDocumentLoader(t *testing.T) {
	page := `<html><head><title>Runbook</title><style>p{}</style></head><body><h1>Restore</h1><p>Stop the  app.</p><script>alert(1)</script><p>Run restore.</p></body></html>`
	got := mustRun(t, "ai.documentLoader", map[string]any{"metadata": []any{map[string]any{"name": "source", "value": "wiki"}}}, []Item{{JSON: map[string]any{"text": page}}})
	if !strings.Contains(got, `"pageContent":"Restore\n\nStop the app.\n\nRun restore."`) || !strings.Contains(got, `"title":"Runbook"`) ||
		!strings.Contains(got, `"source":"wiki"`) || !strings.Contains(got, `"format":"html"`) || strings.Contains(got, "alert") {
		t.Fatalf("html: %s", got)
	}
	out, err := runOne(t, "ai.documentLoader", map[string]any{"format": "csv", "documentId": "hosts"}, []Item{{JSON: map[string]any{"text": "name,ip\nweb,10.0.0.1\ndb,10.0.0.2\n"}}})
	if err != nil {
		t.Fatal(err)
	}
	if rows := jsonString(jsonOf(out[0])); len(out[0]) != 2 || !strings.Contains(rows, `"pageContent":"name: db\nip: 10.0.0.2"`) || !strings.Contains(rows, `"documentId":"hosts#2"`) {
		t.Fatalf("csv: %s", rows)
	}
	// The same content is the same document.
	a := mustRun(t, "ai.documentLoader", nil, []Item{{JSON: map[string]any{"text": "same"}}})
	if b := mustRun(t, "ai.documentLoader", nil, []Item{{JSON: map[string]any{"text": "same"}}}); a != b || !strings.Contains(a, `"documentId":"`+docID("same")) {
		t.Fatalf("ids: %s %s", a, b)
	}
	if p := checkProblems("ai.textSplitter", map[string]any{"chunkSize": 100.0, "chunkOverlap": 100.0}); !strings.Contains(p, "overlap") {
		t.Fatalf("problems: %q", p)
	}
	if p := checkProblems("ai.vectorInsert", map[string]any{"store": "bad/name"}); !strings.Contains(p, "name the vector store") || !strings.Contains(p, "Embedding Credential") {
		t.Fatalf("problems: %q", p)
	}
}

func TestMetadataFilter(t *testing.T) {
	have := map[string]any{"source": "wiki", "tags": []any{"ops", "db"}, "n": 3.0, "nested": map[string]any{"a": 1.0, "b": "x"}}
	for _, c := range []struct {
		want map[string]any
		ok   bool
	}{
		{map[string]any{"source": "wiki"}, true},
		{map[string]any{"source": "blog"}, false},
		{map[string]any{"tags": "db"}, true},
		{map[string]any{"tags": []any{"db", "ops"}}, true},
		{map[string]any{"tags": []any{"web"}}, false},
		{map[string]any{"n": 3.0}, true},
		{map[string]any{"n": "3"}, false},
		{map[string]any{"nested": map[string]any{"b": "x"}}, true},
		{map[string]any{"missing": nil}, false},
	} {
		if got := containsJSON(have, c.want); got != c.ok {
			t.Errorf("%v: %v", c.want, got)
		}
	}
	if s := cosine([]float32{1, 0}, []float32{1, 0}); math.Abs(s-1) > 1e-9 {
		t.Fatal(s)
	}
	top := newTopK(2)
	for i, s := range []float64{0.1, 0.9, 0.5, 0.7} {
		top.offer(Chunk{ID: int64(i)}, s)
	}
	if got := top.sorted(); len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Fatalf("top: %+v", got)
	}
}

// ragGraph is Start → Document Loader → Text Splitter → Vector Store Insert.
func ragGraph(insert map[string]any) *Graph {
	params := map[string]any{"store": "Runbooks", "model": "text-embedding-3-small"}
	for k, v := range insert {
		params[k] = v
	}
	return &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "load", Name: "Load", Type: "ai.documentLoader", Parameters: map[string]any{"text": "{{ $json.text }}", "documentId": "{{ $json.id }}"}},
		{ID: "split", Name: "Split", Type: "ai.textSplitter", Parameters: map[string]any{"chunkSize": 50.0, "chunkOverlap": 0.0}},
		{ID: "insert", Name: "Insert", Type: "ai.vectorInsert", Parameters: params, Credentials: map[string]string{"credential": "embed"}},
	}, Edges: []Edge{{ID: "e1", Source: "start", Target: "load"}, {ID: "e2", Source: "load", Target: "split"}, {ID: "e3", Source: "split", Target: "insert"}}}
}

func TestVectorStoreNodes(t *testing.T) {
	emb := newEmbedServer(t)
	m := &Module{Credentials: credsByID{"embed": {Type: "ai_openai", BaseURL: emb.srv.URL}}}
	doc := "Backups run nightly at two.\n\nRestores need the vault key.\n\nCertificates renew every sixty days."
	r, out, err := runAgent(t, m, ragGraph(nil), map[string]any{"text": doc, "id": "ops-guide"})
	if err != nil {
		t.Fatalf("insert: %v\n%s", err, out)
	}
	if got := outputOf(r, "insert", 0); !strings.Contains(got, `"inserted":3`) || !strings.Contains(got, `"documents":1`) || !strings.Contains(got, `"dimensions":32`) {
		t.Fatalf("insert output: %s", got)
	}
	if len(emb.calls) != 1 || len(emb.calls[0]["input"].([]any)) != 3 {
		t.Fatalf("embedding calls: %v", emb.calls)
	}
	// Upserting the document again archives its old chunks.
	r, _, err = runAgent(t, m, ragGraph(nil), map[string]any{"text": doc + "\n\nAlerts page the on-call engineer.", "id": "ops-guide"})
	if err != nil {
		t.Fatal(err)
	}
	if got := outputOf(r, "insert", 0); !strings.Contains(got, `"inserted":4`) || !strings.Contains(got, `"archived":3`) {
		t.Fatalf("upsert output: %s", got)
	}

	query := func(params map[string]any, input map[string]any) string {
		t.Helper()
		p := map[string]any{"store": "runbooks", "model": "text-embedding-3-small"}
		for k, v := range params {
			p[k] = v
		}
		g := &Graph{Nodes: []Node{
			{ID: "start", Name: "Start", Type: "trigger.manual"},
			{ID: "query", Name: "Query", Type: vectorQueryType, Parameters: p, Credentials: map[string]string{"credential": "embed"}},
		}, Edges: []Edge{{ID: "e1", Source: "start", Target: "query"}}}
		r, out, err := runAgent(t, m, g, input)
		if err != nil {
			t.Fatalf("query: %v\n%s", err, out)
		}
		return outputOf(r, "query", 0)
	}
	got := query(map[string]any{"topK": 2.0}, map[string]any{"chatInput": "when do certificates renew?"})
	var matches []map[string]any
	_ = json.Unmarshal([]byte(got), &matches)
	if len(matches) != 2 || matches[0]["content"] != "Certificates renew every sixty days." || matches[0]["rank"] != 1.0 || matches[0]["documentId"] != "ops-guide" {
		t.Fatalf("matches: %s", got)
	}
	last := emb.calls[len(emb.calls)-1]
	if last["model"] != "text-embedding-3-small" {
		t.Fatalf("query embedding: %v", last)
	}
	if got := query(map[string]any{"output": "combined", "filter": map[string]any{"chunk": 4.0}}, map[string]any{"chatInput": "certificates"}); !strings.Contains(got, `"text":"Alerts page the on-call engineer."`) {
		t.Fatalf("filtered: %s", got)
	}
	if got := query(map[string]any{"minScore": 0.99}, map[string]any{"chatInput": "nothing alike here"}); got != "[]" {
		t.Fatalf("min score: %s", got)
	}

	// Another model's vectors do not go in the same store.
	_, _, err = runAgent(t, m, ragGraph(map[string]any{"model": "other-model"}), map[string]any{"text": "x y z", "id": "x"})
	if err == nil || !strings.Contains(err.Error(), "text-embedding-3-small") {
		t.Fatalf("other model: %v", err)
	}
	// Stores are a workspace's own.
	if _, err := m.store(context.Background(), "other-ws", "Runbooks", "", false); err == nil {
		t.Fatal("another workspace found the store")
	}
	// Replace archives everything.
	r, _, err = runAgent(t, m, ragGraph(map[string]any{"mode": "replace"}), map[string]any{"text": "Only this.", "id": "fresh"})
	if err != nil {
		t.Fatal(err)
	}
	if got := outputOf(r, "insert", 0); !strings.Contains(got, `"archived":4`) {
		t.Fatalf("replace: %s", got)
	}
}

// TestRetrieverTool gives an AI Agent Vector Store Query as a tool: the
// model's query searches the store and the passages come back to it.
func TestRetrieverTool(t *testing.T) {
	emb := newEmbedServer(t)
	model := newScripted(t,
		claudeReply("tool_use", useBlock("toolu_1", "search_runbooks", `{"query":"vault key restore"}`)),
		claudeReply("end_turn", textBlock("Restores need the vault key.")))
	m := &Module{Credentials: credsByID{"embed": {Type: "ai_openai", BaseURL: emb.srv.URL}, "cred-1": {Type: "ai_anthropic", BaseURL: model.srv.URL}}}
	if _, _, err := runAgent(t, m, ragGraph(nil), map[string]any{"text": "Backups run nightly at two.\n\nRestores need the vault key.", "id": "guide"}); err != nil {
		t.Fatal(err)
	}
	retriever := Node{ID: "search", Name: "Search Runbooks", Type: vectorQueryType, Parameters: map[string]any{"store": "Runbooks", "model": "text-embedding-3-small", "topK": 1.0},
		Credentials: map[string]string{"credential": "embed"}}
	r, out, err := runAgent(t, m, agentGraph(nil, retriever), map[string]any{"chatInput": "How do I restore?"})
	if err != nil {
		t.Fatalf("agent: %v\n%s", err, out)
	}
	if got := outputOf(r, "agent", 0); !strings.Contains(got, "Restores need the vault key.") {
		t.Fatalf("agent output: %s", got)
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	tools, _ := model.sent[0]["tools"].([]any)
	tool, _ := tools[0].(map[string]any)
	schema, _ := json.Marshal(tool["input_schema"])
	if tool["name"] != "search_runbooks" || !strings.Contains(fmt.Sprint(tool["description"]), "Searches Runbooks") || !strings.Contains(string(schema), `"required":["query"]`) {
		t.Fatalf("tool: %v %s", tool, schema)
	}
	result, _ := json.Marshal(model.sent[1]["messages"])
	if !strings.Contains(string(result), "Restores need the vault key.") || strings.Contains(string(result), "Backups run nightly") {
		t.Fatalf("tool result: %s", result)
	}
	if q := emb.calls[len(emb.calls)-1]["input"].([]any); q[0] != "vault key restore" {
		t.Fatalf("query embedded: %v", q)
	}
}

func TestEmbeddingProviders(t *testing.T) {
	var got map[string]any
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = map[string]any{}
		_ = json.Unmarshal(raw, &got)
		path = r.URL.Path
		if strings.HasSuffix(path, ":batchEmbedContents") {
			fmt.Fprint(w, `{"embeddings":[{"values":[0.1,0.2]},{"values":[0.3,0.4]}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"index":1,"embedding":[3,4]},{"index":0,"embedding":[1,2]}],"usage":{"total_tokens":9}}`)
	}))
	defer srv.Close()
	ctx := context.Background()
	embed := func(name string, req llm.EmbedRequest) llm.EmbedResponse {
		t.Helper()
		p, _ := llm.ProviderOf(name)
		e, err := llm.NewEmbedder(p, srv.URL, "m-1", http.DefaultClient)
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.Embed(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := embed("ai_voyage", llm.EmbedRequest{Texts: []string{"a", "b"}, Purpose: llm.EmbedQuery, Dimensions: 512})
	if got["input_type"] != "query" || got["output_dimension"] != 512.0 || res.Vectors[0][0] != 1 || res.Vectors[1][0] != 3 || res.Usage.Input != 9 {
		t.Fatalf("voyage: %v %+v", got, res)
	}
	embed("ai_openai", llm.EmbedRequest{Texts: []string{"a", "b"}, Dimensions: 256})
	if got["dimensions"] != 256.0 || got["input_type"] != nil {
		t.Fatalf("openai: %v", got)
	}
	res = embed("ai_gemini", llm.EmbedRequest{Texts: []string{"a", "b"}, Purpose: llm.EmbedDocument})
	reqs := got["requests"].([]any)
	if path != "/models/m-1:batchEmbedContents" || reqs[0].(map[string]any)["taskType"] != "RETRIEVAL_DOCUMENT" || len(res.Vectors) != 2 {
		t.Fatalf("gemini: %s %v", path, got)
	}
	p, _ := llm.ProviderOf("ai_anthropic")
	if _, err := llm.NewEmbedder(p, "", "x", http.DefaultClient); err == nil || !strings.Contains(err.Error(), "Voyage AI") {
		t.Fatalf("anthropic embeddings: %v", err)
	}
	v, _ := llm.ProviderOf("ai_voyage")
	if _, err := llm.New(v, "", "voyage-3.5", http.DefaultClient); err == nil {
		t.Fatal("Voyage AI chats")
	}
}
