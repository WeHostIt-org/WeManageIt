package flows

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/flows/llm"
)

// The RAG nodes (docs/FLOWS-RAG.md): Document Loader and Text Splitter
// prepare text, Embeddings turns it into vectors with a workspace
// Credential (bring your own key), and Vector Store Insert and Query keep
// and search them in the workspace's vector stores. Vector Store Query on
// an AI Agent's Tools handle is the agent's retriever: the model asks it
// for passages with a query.

func init() {
	for _, t := range []NodeType{loaderNode{}, splitterNode{}, embeddingsNode{}, vectorInsertNode{}, vectorQueryNode{}} {
		registerNode(t)
	}
}

const (
	vectorQueryType = "ai.vectorQuery"
	// maxChunkChars caps one chunk's text: embedding models take a few
	// thousand tokens at most.
	maxChunkChars = 32000
	maxTopK       = 100
)

// embeddingCredential is the embedding nodes' Credential slot.
var embeddingCredential = CredentialSlot{Name: "credential", Label: "Embedding Credential", Types: llm.EmbeddingProviderNames(), Required: true}

// embeddingParams are the embedding settings of the nodes that embed.
func embeddingParams(when map[string][]any) []ParamSpec {
	return []ParamSpec{
		{Name: "model", Label: "Embedding model", Type: "string", Required: true, Default: "text-embedding-3-small", ShowWhen: when,
			Description: "The provider's embedding model, such as text-embedding-3-small (OpenAI), voyage-3.5 (Voyage AI), gemini-embedding-001 or nomic-embed-text (Ollama). A vector store keeps to the model it was filled with."},
		{Name: "dimensions", Label: "Dimensions", Type: "number", ShowWhen: when,
			Description: "For models that can shorten their vectors; empty is the model's own size."},
	}
}

func checkEmbeddingParams(n *Node, problem func(string, ...any)) {
	if n.Parameters["model"] != nil && strings.TrimSpace(paramString(n, "model")) == "" {
		problem("choose an embedding model")
	}
	if v, ok := n.Parameters["dimensions"].(float64); ok && (v < 1 || v > 16000 || v != float64(int(v))) {
		problem("dimensions is a whole number from 1 to 16,000")
	}
}

// aiEmbedder is the embedding model a node run calls.
type aiEmbedder struct {
	embedder llm.Embedder
	provider string
	name     string
	user     string
	endpoint string
}

// embedModel opens the node's embedding model with its Credential.
func (c *NodeCall) embedModel(ctx context.Context, p map[string]any) (*aiEmbedder, error) {
	info, err := c.Credential(ctx, "credential")
	if err != nil {
		return nil, err
	}
	prov, ok := llm.ProviderOf(info.Type)
	if !ok {
		return nil, fmt.Errorf("the Credential %s is a %s, not a model provider's", info.Name, info.Type)
	}
	name := strings.TrimSpace(str(p["model"]))
	doer := llm.DoerFunc(func(req *http.Request) (*http.Response, error) { return c.modelHTTP(req.Context(), "credential", req) })
	e, err := llm.NewEmbedder(prov, info.BaseURL, name, doer)
	if err != nil {
		return nil, err
	}
	return &aiEmbedder{embedder: e, provider: prov.Name, name: name, user: c.r.actor.ID, endpoint: endpointOf(prov, info.BaseURL)}, nil
}

// embed embeds texts in batches within the workspace's AI usage limits,
// counting what each batch used. Rate limits and outages are retried.
func (c *NodeCall) embed(ctx context.Context, ae *aiEmbedder, texts []string, purpose string, dims int, tally *aiTally) ([][]float32, error) {
	m := c.r.m
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += llm.EmbedBatch {
		batch := texts[start:min(start+llm.EmbedBatch, len(texts))]
		var res llm.EmbedResponse
		var err error
		release := func() {}
		for attempt := 1; attempt <= 3; attempt++ {
			// Asked before every attempt, retries included.
			release()
			release = func() {}
			callCtx, rel, aerr := m.aiAllowed(ctx, ae.user, ae.provider, ae.endpoint, ae.name)
			if aerr != nil {
				return nil, aerr
			}
			release = rel
			if lerr := m.checkAILimit(ctx, c.r.p.WorkspaceID, ae.provider); lerr != nil {
				release()
				return nil, lerr
			}
			res, err = ae.embedder.Embed(callCtx, llm.EmbedRequest{Texts: batch, Purpose: purpose, Dimensions: dims})
			if err == nil || !llm.Retryable(err) || attempt == 3 {
				break
			}
			wait := time.Duration(attempt*attempt) * 2 * time.Second
			c.Logf("%v; trying again in %s.", err, wait)
			select {
			case <-ctx.Done():
				release()
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
		if err != nil {
			release()
			return nil, err
		}
		micros, priced := m.recordAIUsage(ctx, c.r.p.WorkspaceID, c.r.p.FlowID, ae.provider, ae.name, res.Usage)
		if m.AIGate != nil {
			m.AIGate.Record(ctx, ae.user, ae.provider, ae.name, res.Usage, micros, priced)
		}
		release()
		tally.add(res.Usage, micros, priced)
		if dims > 0 && len(res.Vectors) > 0 && len(res.Vectors[0]) != dims {
			return nil, fmt.Errorf("%s gave %d dimensions, not the %d asked for; it may not shorten its vectors", ae.name, len(res.Vectors[0]), dims)
		}
		out = append(out, res.Vectors...)
	}
	return out, nil
}

// asModel is an embedder as auditAI records it.
func (ae *aiEmbedder) asModel() *aiModel {
	if ae == nil {
		return nil
	}
	return &aiModel{provider: ae.provider, name: ae.name}
}

// textParam is a text parameter's value, or an error naming it.
func textParam(v any, what string, i int) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case map[string]any, []any:
		return str(x), nil
	case float64, bool:
		return str(x), nil
	}
	return "", fmt.Errorf("item %d: %s is not text", i, what)
}

// metadataOf is a metadata parameter: an object, or name and value pairs.
func metadataOf(v any, i int) (map[string]any, error) {
	switch x := v.(type) {
	case nil:
		return map[string]any{}, nil
	case string:
		if strings.TrimSpace(x) == "" {
			return map[string]any{}, nil
		}
	case map[string]any:
		return maps.Clone(x), nil
	case []any:
		out := map[string]any{}
		for _, row := range x {
			if r, ok := row.(map[string]any); ok && str(r["name"]) != "" {
				out[str(r["name"])] = r["value"]
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("item %d: metadata is an object", i)
}

// --- Document Loader ----------------------------------------------------

type loaderNode struct{}

func (loaderNode) Spec() NodeSpec {
	return NodeSpec{Type: "ai.documentLoader", Version: 1, Title: "Document Loader", Group: "ai", Mode: "once", Icon: "file-text", Docs: "flow-nodes/document-loader.md",
		Description: "Turns text, Markdown, HTML, JSON or CSV in each item into documents for Text Splitter and the vector stores.",
		Parameters: []ParamSpec{
			{Name: "text", Label: "Content", Type: "expression", Required: true, Default: "{{ $json.text }}",
				Description: "The document's content, such as an HTTP Request's body or a file's text."},
			{Name: "format", Label: "Format", Type: "options", Options: docFormats, Default: "auto",
				Description: "How to read it: auto guesses from the content. HTML keeps the readable text; CSV makes a document of each row."},
			{Name: "documentId", Label: "Document ID", Type: "expression",
				Description: "Names the document, so inserting it again replaces it (Vector Store Insert's upsert). Empty is a digest of its content."},
			{Name: "metadata", Label: "Metadata", Type: "keyValues",
				Fields:      []ParamSpec{{Name: "name", Label: "Name", Type: "string", Required: true}, {Name: "value", Label: "Value", Type: "string"}},
				Description: "Kept with each chunk and returned with matches; Vector Store Query can filter on it. It is stored unencrypted, so keep secrets out of it."},
		}}
}
func (loaderNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (loaderNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "format", docFormats, problem)
}

func (loaderNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	out := []Item{}
	for i := range c.input0() {
		p, err := c.ragParams(i, nil)
		if err != nil {
			return nil, err
		}
		text, err := textParam(p["text"], "the content", i)
		if err != nil {
			return nil, err
		}
		meta, err := metadataOf(p["metadata"], i)
		if err != nil {
			return nil, err
		}
		format := orName(str(p["format"]), "auto")
		if format == "auto" {
			format = sniffFormat(text)
		}
		docs := []string{text}
		switch format {
		case "html":
			body, title := htmlText(text)
			docs = []string{body}
			if title != "" {
				if _, set := meta["title"]; !set {
					meta["title"] = title
				}
			}
		case "json":
			docs = []string{indentJSON(text)}
		case "csv":
			if docs, err = csvDocs(text); err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
		}
		id := strings.TrimSpace(str(p["documentId"]))
		for d, doc := range docs {
			doc = strings.TrimSpace(doc)
			if doc == "" {
				continue
			}
			did := id
			switch {
			case did == "":
				did = docID(doc)
			case len(docs) > 1:
				did = fmt.Sprintf("%s#%d", id, d+1)
			}
			md := maps.Clone(meta)
			md["format"] = format
			if len(docs) > 1 {
				md["row"] = d + 1
			}
			out = append(out, Item{JSON: map[string]any{"pageContent": doc, "documentId": did, "metadata": md}, PairedItem: []Pair{{Item: i}}})
		}
	}
	return one(out), nil
}

// --- Text Splitter ------------------------------------------------------

type splitterNode struct{}

func (splitterNode) Spec() NodeSpec {
	return NodeSpec{Type: "ai.textSplitter", Version: 1, Title: "Text Splitter", Group: "ai", Mode: "once", Icon: "scissors", Docs: "flow-nodes/text-splitter.md",
		Description: "Cuts each document into overlapping chunks small enough to embed, one item per chunk.",
		Parameters: []ParamSpec{
			{Name: "text", Label: "Text", Type: "expression", Required: true, Default: "{{ $json.pageContent }}"},
			{Name: "method", Label: "Split by", Type: "options", Options: splitMethods, Default: "recursive",
				Description: "recursive cuts at paragraphs, then lines, sentences and words; character at one separator; markdown at headings first, keeping each chunk's heading path."},
			{Name: "separator", Label: "Separator", Type: "string", Default: "\n\n", ShowWhen: show("method", "character")},
			{Name: "chunkSize", Label: "Chunk size", Type: "number", Default: 1000, Description: "At most this many characters per chunk."},
			{Name: "chunkOverlap", Label: "Overlap", Type: "number", Default: 200, Description: "Characters of each chunk's end that start the next."},
		}}
}
func (splitterNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (splitterNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "method", splitMethods, problem)
	size, overlap := paramInt(n, "chunkSize", 1000), paramInt(n, "chunkOverlap", 200)
	if size < 50 || size > maxChunkChars {
		problem("the chunk size is 50 to %d characters", maxChunkChars)
	}
	if overlap < 0 || overlap >= size {
		problem("the overlap is less than the chunk size")
	}
	if paramString(n, "method") == "character" && n.Parameters["separator"] != nil && paramString(n, "separator") == "" {
		problem("give the separator")
	}
}

func (splitterNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	out := []Item{}
	for i, in := range c.input0() {
		p, err := c.ragParams(i, nil)
		if err != nil {
			return nil, err
		}
		text, err := textParam(p["text"], "the text", i)
		if err != nil {
			return nil, err
		}
		size, overlap := 1000, 200
		if v, ok := num(p["chunkSize"]); ok {
			size = int(v)
		}
		if v, ok := num(p["chunkOverlap"]); ok {
			overlap = int(v)
		}
		if size < 50 || size > maxChunkChars || overlap < 0 || overlap >= size {
			return nil, fmt.Errorf("item %d: the chunk size is 50 to %d characters and the overlap less than it", i, maxChunkChars)
		}
		sp := splitter{size: size, overlap: overlap, separators: recursiveSeparators}
		type piece struct{ text, headings string }
		var pieces []piece
		switch orName(str(p["method"]), "recursive") {
		case "character":
			sep := str(p["separator"])
			if sep == "" {
				sep = "\n\n"
			}
			sp.separators = []string{sep, ""}
			for _, s := range sp.split(text) {
				pieces = append(pieces, piece{text: s})
			}
		case "markdown":
			for _, sec := range mdSections(text) {
				for _, s := range sp.split(sec.text) {
					pieces = append(pieces, piece{text: s, headings: headingPath(sec.headings)})
				}
			}
		default:
			for _, s := range sp.split(text) {
				pieces = append(pieces, piece{text: s})
			}
		}
		meta, _ := in.JSON["metadata"].(map[string]any)
		doc := str(in.JSON["documentId"])
		if doc == "" {
			doc = docID(text)
		}
		for n, pc := range pieces {
			md := maps.Clone(meta)
			if md == nil {
				md = map[string]any{}
			}
			md["chunk"], md["chunks"] = n+1, len(pieces)
			if pc.headings != "" {
				md["headings"] = pc.headings
			}
			out = append(out, Item{JSON: map[string]any{"pageContent": pc.text, "documentId": doc, "metadata": md}, PairedItem: []Pair{{Item: i}}})
		}
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the chunks are more than %d items; split fewer documents per run, or make the chunks larger", maxNodeItems)
		}
	}
	return one(out), nil
}

// --- Embeddings ---------------------------------------------------------

var embedPurposes = []string{llm.EmbedDocument, llm.EmbedQuery}

type embeddingsNode struct{}

func (embeddingsNode) Spec() NodeSpec {
	return NodeSpec{Type: "ai.embeddings", Version: 1, Title: "Embeddings", Group: "ai", Mode: "once", Icon: "binary", Docs: "flow-nodes/embeddings.md",
		Description: "Turns each item's text into an embedding vector with a model provider's Credential.",
		Credentials: []CredentialSlot{embeddingCredential},
		Parameters: append(embeddingParams(nil),
			ParamSpec{Name: "text", Label: "Text", Type: "expression", Required: true, Default: "{{ $json.pageContent }}"},
			ParamSpec{Name: "purpose", Label: "Embed as", Type: "options", Options: embedPurposes, Default: llm.EmbedDocument,
				Description: "document for text to store, query for text to search with. Voyage AI and Gemini embed them differently."},
			ParamSpec{Name: "field", Label: "Put the vector in", Type: "string", Default: "embedding"},
		)}
}
func (embeddingsNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (embeddingsNode) Check(n *Node, problem func(string, ...any)) {
	checkEmbeddingParams(n, problem)
	checkOption(n, "purpose", embedPurposes, problem)
	if f := paramString(n, "field"); n.Parameters["field"] != nil && (f == "" || strings.ContainsAny(f, ". ")) {
		problem("name the vector's field without dots or spaces")
	}
}

func (embeddingsNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		return one(nil), nil
	}
	tally := &aiTally{}
	var ae *aiEmbedder
	var err error
	defer func() { c.auditAI(ctx, ae.asModel(), tally, err) }()
	texts := make([]string, len(in))
	var p0 map[string]any
	for i := range in {
		var p map[string]any
		if p, err = c.ragParams(i, nil); err != nil {
			return nil, err
		}
		if i == 0 {
			p0 = p
		}
		if texts[i], err = textParam(p["text"], "the text", i); err != nil {
			return nil, err
		}
		if strings.TrimSpace(texts[i]) == "" {
			err = fmt.Errorf("item %d has no text to embed", i)
			return nil, err
		}
		if runes(texts[i]) > maxChunkChars {
			err = fmt.Errorf("item %d has %d characters; split it with Text Splitter first", i, runes(texts[i]))
			return nil, err
		}
	}
	if ae, err = c.embedModel(ctx, p0); err != nil {
		return nil, err
	}
	dims := 0
	if v, ok := num(p0["dimensions"]); ok {
		dims = int(v)
	}
	var vectors [][]float32
	if vectors, err = c.embed(ctx, ae, texts, orName(str(p0["purpose"]), llm.EmbedDocument), dims, tally); err != nil {
		return nil, err
	}
	field := orName(str(p0["field"]), "embedding")
	out := make([]Item, len(in))
	for i, it := range in {
		j := maps.Clone(it.JSON)
		if j == nil {
			j = map[string]any{}
		}
		v := make([]any, len(vectors[i]))
		for k, x := range vectors[i] {
			v[k] = float64(x)
		}
		j[field] = v
		j["embeddingModel"] = ae.name
		out[i] = Item{JSON: j, Binary: it.Binary, PairedItem: []Pair{{Item: i}}}
	}
	return one(out), nil
}

// vectorOf reads an item's vector field.
func vectorOf(v any) ([]float32, bool) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil, false
	}
	out := make([]float32, len(list))
	for i, x := range list {
		f, ok := x.(float64)
		if !ok {
			return nil, false
		}
		out[i] = float32(f)
	}
	return out, true
}

// --- Vector Store Insert ------------------------------------------------

var (
	insertModes = []string{insertAdd, insertUpsert, insertReplace}
	vectorFrom  = []string{"embed", "item"}
)

type vectorInsertNode struct{}

func storeParam() ParamSpec {
	return ParamSpec{Name: "store", Label: "Vector store", Type: "string", Required: true,
		Description: "A vector store of this workspace, by name. Every Flow of the workspace may use it."}
}

func (vectorInsertNode) Spec() NodeSpec {
	embedHere := show("vectors", "embed")
	return NodeSpec{Type: "ai.vectorInsert", Version: 1, Title: "Vector Store Insert", Group: "ai", Mode: "once", Icon: "database", Docs: "flow-nodes/vector-store-insert.md",
		Description: "Embeds documents' chunks and keeps them in a workspace vector store, for Vector Store Query and AI Agents.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Embedding Credential", Types: llm.EmbeddingProviderNames()}},
		Parameters: append([]ParamSpec{
			storeParam(),
			{Name: "createStore", Label: "Create the store when it is missing", Type: "boolean", Default: true},
			{Name: "mode", Label: "Mode", Type: "options", Options: insertModes, Default: insertUpsert,
				Description: "insert adds the chunks; upsert first archives the stored chunks of the same documents; replace archives everything in the store first. Archived chunks are kept, never deleted, and no longer match."},
			{Name: "text", Label: "Text", Type: "expression", Required: true, Default: "{{ $json.pageContent }}"},
			{Name: "documentId", Label: "Document ID", Type: "expression", Default: "{{ $json.documentId }}"},
			{Name: "metadata", Label: "Metadata", Type: "expression", Default: "{{ $json.metadata }}",
				Description: "An object kept with the chunk, unencrypted, for filters and citations."},
			{Name: "vectors", Label: "Vectors", Type: "options", Options: vectorFrom, Default: "embed",
				Description: "embed embeds each chunk here; item takes the vectors an Embeddings node already put in the items."},
			{Name: "vectorField", Label: "Vector field", Type: "string", Default: "embedding", ShowWhen: show("vectors", "item")},
		}, embeddingParams(embedHere)...)}
}
func (vectorInsertNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (vectorInsertNode) Check(n *Node, problem func(string, ...any)) {
	checkStore(n, problem)
	checkOption(n, "mode", insertModes, problem)
	checkOption(n, "vectors", vectorFrom, problem)
	if optionOr(n, "vectors", "embed") == "embed" {
		checkEmbeddingParams(n, problem)
		if credentialRef(n, "credential") == "" {
			problem("choose the Embedding Credential")
		}
	}
}

// checkStore checks a store parameter written as a plain name.
func checkStore(n *Node, problem func(string, ...any)) {
	s := strings.TrimSpace(paramString(n, "store"))
	if s == "" {
		if n.Parameters["store"] != nil {
			problem("name the vector store")
		}
		return
	}
	if !strings.Contains(s, "{{") {
		if err := checkStoreName(s); err != nil {
			problem("%v", err)
		}
	}
}

func (vectorInsertNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		return one(nil), nil
	}
	m := c.r.m
	tally := &aiTally{}
	var ae *aiEmbedder
	var err error
	defer func() { c.auditAI(ctx, ae.asModel(), tally, err) }()
	var p0 map[string]any
	chunks := make([]Chunk, len(in))
	texts := make([]string, len(in))
	fromItems := false
	model := ""
	for i, it := range in {
		var p map[string]any
		if p, err = c.ragParams(i, nil); err != nil {
			return nil, err
		}
		if i == 0 {
			p0 = p
			fromItems = str(p["vectors"]) == "item"
		}
		var text string
		if text, err = textParam(p["text"], "the text", i); err != nil {
			return nil, err
		}
		text = strings.TrimSpace(text)
		if text == "" {
			err = fmt.Errorf("item %d has no text to store", i)
			return nil, err
		}
		if runes(text) > maxChunkChars {
			err = fmt.Errorf("item %d has %d characters; split it with Text Splitter first", i, runes(text))
			return nil, err
		}
		var meta map[string]any
		if meta, err = metadataOf(p["metadata"], i); err != nil {
			return nil, err
		}
		doc := strings.TrimSpace(str(p["documentId"]))
		if doc == "" {
			doc = docID(text)
		}
		chunks[i] = Chunk{DocumentID: doc, Content: text, Metadata: meta}
		texts[i] = text
		if fromItems {
			field := orName(str(p["vectorField"]), "embedding")
			v, ok := vectorOf(it.JSON[field])
			if !ok {
				err = fmt.Errorf("item %d has no vector in %s; put an Embeddings node before this one, or embed here", i, field)
				return nil, err
			}
			if i > 0 && len(v) != len(chunks[0].Embedding) {
				err = fmt.Errorf("item %d's vector has %d dimensions, item 0's %d", i, len(v), len(chunks[0].Embedding))
				return nil, err
			}
			chunks[i].Embedding = v
			if i == 0 {
				model = str(it.JSON["embeddingModel"])
			}
		}
	}
	var s VectorStore
	if s, err = m.store(ctx, c.r.p.WorkspaceID, str(p0["store"]), c.r.actor.Username, p0["createStore"] != false); err != nil {
		return nil, err
	}
	provider := ""
	if !fromItems {
		if ae, err = c.embedModel(ctx, p0); err != nil {
			return nil, err
		}
		provider, model = ae.provider, ae.name
		dims := 0
		if v, ok := num(p0["dimensions"]); ok {
			dims = int(v)
		}
		var vectors [][]float32
		if vectors, err = c.embed(ctx, ae, texts, llm.EmbedDocument, dims, tally); err != nil {
			return nil, err
		}
		for i := range chunks {
			chunks[i].Embedding = vectors[i]
		}
	}
	if err = m.fixEmbeddings(ctx, &s, provider, model, len(chunks[0].Embedding)); err != nil {
		return nil, err
	}
	mode := orName(str(p0["mode"]), insertUpsert)
	if !slices.Contains(insertModes, mode) {
		err = fmt.Errorf("the mode is one of %s", strings.Join(insertModes, ", "))
		return nil, err
	}
	var archived int64
	if archived, err = m.insertChunks(ctx, s, mode, c.r.p.FlowID, c.r.id, chunks); err != nil {
		return nil, err
	}
	docs := map[string]bool{}
	for _, ch := range chunks {
		docs[ch.DocumentID] = true
	}
	c.Logf("Stored %d chunks of %d documents in %s.", len(chunks), len(docs), s.Name)
	j := map[string]any{"store": s.Name, "storeId": s.ID, "mode": mode, "inserted": len(chunks), "documents": len(docs),
		"archived": archived, "model": s.Model, "dimensions": s.Dimensions}
	if tally.calls > 0 {
		j["usage"] = tally.usageJSON()
	}
	return one([]Item{{JSON: j}}), nil
}

// --- Vector Store Query -------------------------------------------------

var queryOutputs = []string{"matches", "combined"}

type vectorQueryNode struct{}

func (vectorQueryNode) Spec() NodeSpec {
	return NodeSpec{Type: vectorQueryType, Version: 1, Title: "Vector Store Query", Group: "ai", Mode: "perItem", PerItem: true, Icon: "search", Docs: "flow-nodes/vector-store-query.md",
		Description: "Finds the chunks of a workspace vector store most like a query. On an AI Agent's Tools handle it is the agent's retriever.",
		Credentials: []CredentialSlot{embeddingCredential},
		Parameters: append([]ParamSpec{
			storeParam(),
			{Name: "query", Label: "Query", Type: "expression", Default: "{{ $json.chatInput }}",
				Description: "What to look for. As an AI Agent's tool, the model's query is used when this is empty."},
			{Name: "topK", Label: "Matches", Type: "number", Default: 4, Description: "At most this many chunks, best first (1 to 100)."},
			{Name: "minScore", Label: "Minimum score", Type: "number",
				Description: "Leave out matches less similar than this cosine similarity (-1 to 1); empty keeps all."},
			{Name: "filter", Label: "Metadata filter", Type: "object",
				Description: "Only chunks whose metadata contains these values, such as {\"source\": \"handbook\"}."},
			{Name: "output", Label: "Output", Type: "options", Options: queryOutputs, Default: "matches",
				Description: "matches is an item per chunk; combined is one item per query with the matches and their text joined. Tools always answer combined."},
		}, embeddingParams(nil)...)}
}
func (vectorQueryNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (vectorQueryNode) Check(n *Node, problem func(string, ...any)) {
	checkStore(n, problem)
	checkEmbeddingParams(n, problem)
	checkOption(n, "output", queryOutputs, problem)
	if v, ok := n.Parameters["topK"].(float64); ok && (v < 1 || v > maxTopK) {
		problem("matches is 1 to %d", maxTopK)
	}
	if v, ok := n.Parameters["minScore"].(float64); ok && (v < -1 || v > 1) {
		problem("the minimum score is -1 to 1")
	}
}

// defaultTool is how Vector Store Query offers itself to an AI Agent when
// its tool settings say nothing: a query to search with.
func (vectorQueryNode) defaultTool(n *Node) ToolSettings {
	store := strings.TrimSpace(paramString(n, "store"))
	if store == "" || strings.Contains(store, "{{") {
		store = "the knowledge base"
	}
	return ToolSettings{
		Description: fmt.Sprintf("Searches %s for passages relevant to a query and returns them with their source and similarity score. Use it before answering questions it may cover; ask again with other words when nothing fits.", store),
		Inputs:      []ToolInput{{Name: "query", Type: "string", Required: true, Description: "What to look for, in a few words or a question."}},
	}
}

func (vectorQueryNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	m := c.r.m
	tally := &aiTally{}
	var ae *aiEmbedder
	var err error
	defer func() { c.auditAI(ctx, ae.asModel(), tally, err) }()
	tool, _ := c.r.extra["$tool"].(map[string]any)
	var s VectorStore
	out := []Item{}
	for i := range c.input0() {
		var p map[string]any
		if p, err = c.ragParams(i, tool); err != nil {
			return nil, err
		}
		query := strings.TrimSpace(str(p["query"]))
		if query == "" {
			err = fmt.Errorf("item %d has no query", i)
			return nil, err
		}
		if s.ID == "" {
			if s, err = m.store(ctx, c.r.p.WorkspaceID, str(p["store"]), "", false); err != nil {
				return nil, err
			}
		}
		if ae == nil {
			if ae, err = c.embedModel(ctx, p); err != nil {
				return nil, err
			}
		}
		if s.Model != "" && !strings.EqualFold(s.Model, ae.name) {
			err = fmt.Errorf("the vector store %s holds embeddings from %s; query it with the same model, not %s", s.Name, s.Model, ae.name)
			return nil, err
		}
		q := Query{TopK: 4, MinScore: -1}
		if v, ok := num(p["topK"]); ok {
			q.TopK = int(v)
		}
		if q.TopK < 1 || q.TopK > maxTopK {
			err = fmt.Errorf("matches is 1 to %d", maxTopK)
			return nil, err
		}
		if v, ok := num(p["minScore"]); ok && p["minScore"] != "" {
			q.MinScore = v
		}
		switch f := p["filter"].(type) {
		case nil:
		case map[string]any:
			q.Filter = f
		case string:
			if strings.TrimSpace(f) != "" {
				err = errors.New("the metadata filter is an object")
				return nil, err
			}
		default:
			err = errors.New("the metadata filter is an object")
			return nil, err
		}
		dims := 0
		if v, ok := num(p["dimensions"]); ok {
			dims = int(v)
		}
		var vectors [][]float32
		if vectors, err = c.embed(ctx, ae, []string{query}, llm.EmbedQuery, dims, tally); err != nil {
			return nil, err
		}
		q.Vector = vectors[0]
		var found []Chunk
		if found, err = m.search(ctx, s, q); err != nil {
			return nil, err
		}
		if tool != nil || str(p["output"]) == "combined" {
			matches := make([]any, len(found))
			var text strings.Builder
			for k, ch := range found {
				matches[k] = matchJSON(ch)
				if k > 0 {
					text.WriteString("\n\n---\n\n")
				}
				text.WriteString(ch.Content)
			}
			j := map[string]any{"query": query, "store": s.Name, "matches": matches, "text": text.String()}
			if len(found) == 0 {
				j["note"] = "Nothing in the store matched; it may not cover this."
			}
			out = append(out, Item{JSON: j, PairedItem: []Pair{{Item: i}}})
			continue
		}
		for k, ch := range found {
			j := matchJSON(ch)
			j["query"], j["store"], j["rank"] = query, s.Name, k+1
			out = append(out, Item{JSON: j, PairedItem: []Pair{{Item: i}}})
		}
	}
	return one(out), nil
}

// ragParams are a RAG node's parameters for item i, with its spec's
// defaults for those it does not set. As an AI Agent's tool, Vector Store
// Query searches for the model's query unless its own names another.
func (c *NodeCall) ragParams(i int, tool map[string]any) (map[string]any, error) {
	params := maps.Clone(c.Node.Parameters)
	if params == nil {
		params = map[string]any{}
	}
	if t := nodeTypes[c.Node.Type]; t != nil {
		for _, ps := range t.Spec().Parameters {
			if _, set := params[ps.Name]; !set && ps.Default != nil {
				params[ps.Name] = ps.Default
			}
		}
	}
	if tool != nil {
		if q := strings.TrimSpace(paramString(c.Node, "query")); q == "" || q == "{{ $json.chatInput }}" {
			params["query"] = "{{ $tool.input.query }}"
		}
	}
	v, err := evalParams(params, c.scope(i))
	if err != nil {
		return nil, err
	}
	out, _ := v.(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// matchJSON is a match as items show it.
func matchJSON(c Chunk) map[string]any {
	return map[string]any{"content": c.Content, "score": c.Score, "documentId": c.DocumentID, "metadata": c.Metadata, "chunkId": c.ID}
}
