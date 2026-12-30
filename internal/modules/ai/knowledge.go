package ai

// The Knowledge store (AI4, docs/AI-ASSISTANT.md, Knowledge Store): Docs
// pages, published Runbooks and incident history, cut into passages and
// embedded so helpers and semantic Docs search can find them by meaning.
//
// Embeddings are local by default: a built-in embedder that hashes words
// and word pairs into a vector, so nothing leaves Core. An administrator
// may pick an Ollama or OpenAI-compatible provider on their own network
// instead; providers outside it are not offered.
//
// Retrieval is permission-aware: every passage found is opened again as
// the person through the API (the Docs page, Runbook or incident), and is
// dropped when they cannot open it. Passages from restricted Docs spaces
// never go to a cloud model.

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

const (
	// localDims is the built-in embedder's vector size.
	localDims = 512
	// chunkRunes is about how long one passage is.
	chunkRunes = 1200
	// maxChunksPerItem and maxKnowledgeChunks bound the store.
	maxChunksPerItem   = 20
	maxKnowledgeChunks = 50000
)

// embedderKinds are the embedders an administrator may choose: built in,
// or a provider on their own network.
var embedderKinds = []string{"local", "ai_ollama", "ai_openai_compatible"}

// checkEmbedder accepts the built-in embedder or a local provider type
// with a model.
func checkEmbedder(kind, model *string) error {
	*kind, *model = strings.TrimSpace(*kind), strings.TrimSpace(*model)
	if *kind == "" {
		*kind = "local"
	}
	ok := false
	for _, k := range embedderKinds {
		ok = ok || k == *kind
	}
	if !ok {
		return errors.New("Embed with the built-in embedder, or an Ollama or OpenAI-compatible provider on your network")
	}
	if *kind == "local" {
		*model = ""
		return nil
	}
	if *model == "" || len(*model) > 200 {
		return errors.New("Name the embedding model")
	}
	return nil
}

// localEmbed is the built-in embedder: words and word pairs hashed into a
// fixed vector, normalised. It needs no model and sends nothing anywhere.
func localEmbed(text string) []float32 {
	v := make([]float32, localDims)
	var words []string
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if utf8.RuneCountInString(w) >= 2 {
			words = append(words, w)
		}
	}
	add := func(s string, weight float32) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(s))
		x := h.Sum64()
		sign := float32(1)
		if x>>63 == 1 {
			sign = -1
		}
		v[x%localDims] += sign * weight
	}
	for i, w := range words {
		add(w, 1)
		if i > 0 {
			add(words[i-1]+" "+w, 0.5)
		}
	}
	normalise(v)
	return v
}

func normalise(v []float32) {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] = float32(float64(v[i]) / n)
	}
}

func dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// embedderName is what rows record, so a changed embedder is not mixed.
func embedderName(p Policy) string {
	if p.KnowledgeEmbedder == "" || p.KnowledgeEmbedder == "local" {
		return "local"
	}
	return p.KnowledgeEmbedder + "/" + p.KnowledgeModel
}

// embed turns texts into vectors with the policy's embedder.
func (m *Module) embed(ctx context.Context, p Policy, texts []string, purpose string) ([][]float32, error) {
	if embedderName(p) == "local" {
		out := make([][]float32, len(texts))
		for i, t := range texts {
			out[i] = localEmbed(t)
		}
		return out, nil
	}
	// The kill switch stops every call to a provider, embeddings too.
	if p.KillSwitch {
		return nil, errors.New("The AI kill switch is on")
	}
	pp, err := m.providerPolicy(ctx, p.KnowledgeEmbedder)
	if err != nil {
		return nil, errors.New("Could not read the embedding provider's policy")
	}
	if !pp.EndpointLocal || pp.Endpoint == "" {
		return nil, errors.New("The embedding provider must have an address on your own network")
	}
	prov, ok := llm.ProviderOf(p.KnowledgeEmbedder)
	if !ok {
		return nil, errors.New("Unknown embedding provider")
	}
	e, err := llm.NewEmbedder(prov, endpointOf(pp), p.KnowledgeModel, m.keyDoer(prov.API, "", true))
	if err != nil {
		return nil, err
	}
	var out [][]float32
	for i := 0; i < len(texts); i += llm.EmbedBatch {
		j := min(i+llm.EmbedBatch, len(texts))
		res, err := e.Embed(ctx, llm.EmbedRequest{Texts: texts[i:j], Purpose: purpose})
		if err != nil {
			return nil, err
		}
		for _, v := range res.Vectors {
			normalise(v)
			out = append(out, v)
		}
	}
	return out, nil
}

// chunks cuts text into passages on paragraph breaks.
func chunks(text string) []string {
	var out []string
	var cur strings.Builder
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		for utf8.RuneCountInString(para) > chunkRunes {
			r := []rune(para)
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			out = append(out, string(r[:chunkRunes]))
			para = string(r[chunkRunes:])
		}
		if utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(para) > chunkRunes && cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(para)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	if len(out) > maxChunksPerItem {
		out = out[:maxChunksPerItem]
	}
	return out
}

// knowledgeItem is one thing to index.
type knowledgeItem struct {
	source, ref, title, body string
	restricted               bool
}

// knowledgeItems reads what the store indexes, for the tenant.
func (m *Module) knowledgeItems(ctx context.Context) ([]knowledgeItem, error) {
	var out []knowledgeItem
	read := func(source, q string) error {
		rows, err := m.DB.Query(ctx, q, tid(ctx))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			it := knowledgeItem{source: source}
			if err := rows.Scan(&it.ref, &it.title, &it.body, &it.restricted); err != nil {
				return err
			}
			out = append(out, it)
		}
		return rows.Err()
	}
	if err := read("docs", `SELECT p.id::text, p.title, p.body, s.visibility='restricted' FROM docs_pages p JOIN docs_spaces s ON s.id=p.space_id
 WHERE p.tenant_id=$1 AND p.deleted_at IS NULL AND s.deleted_at IS NULL ORDER BY p.id LIMIT 20000`); err != nil {
		return nil, fmt.Errorf("docs: %w", err)
	}
	if err := read("runbook", `SELECT r.id::text, r.name, r.description || E'\n\n' || COALESCE(v.definition::text,''), false FROM runbooks r
 LEFT JOIN runbook_versions v ON v.runbook_id=r.id AND v.version=r.published_version
 WHERE r.tenant_id=$1 AND r.deleted_at IS NULL AND r.published_version > 0 ORDER BY r.id LIMIT 5000`); err != nil {
		return nil, fmt.Errorf("runbooks: %w", err)
	}
	if err := read("incident", `SELECT number::text, title, title || E'\n\n' || summary || E'\n\nSeverity ' || severity || ', ' || state, false FROM incidents
 WHERE tenant_id=$1 ORDER BY number DESC LIMIT 5000`); err != nil {
		return nil, fmt.Errorf("incidents: %w", err)
	}
	if m.RecoveryDocs != nil && tenant.Of(ctx) == tenant.Platform {
		docs, err := m.RecoveryDocs(ctx)
		if err != nil {
			return nil, fmt.Errorf("recovery plans: %w", err)
		}
		for _, d := range docs {
			out = append(out, knowledgeItem{source: "recovery", ref: d[0], title: d[1], body: d[2]})
		}
	}
	return out, nil
}

// schemaV13 lets the Knowledge store hold recovery plans (WMI-1492).
const schemaV13 = `ALTER TABLE ai_knowledge DROP CONSTRAINT IF EXISTS ai_knowledge_source_check;
ALTER TABLE ai_knowledge ADD CONSTRAINT ai_knowledge_source_check CHECK(source IN ('docs','runbook','incident','recovery'));
INSERT INTO module_migrations VALUES('ai',13);`

// KnowledgeState is the store's indexing status.
type KnowledgeState struct {
	On         bool       `json:"on"`
	Embedder   string     `json:"embedder"`
	State      string     `json:"state"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Items      int        `json:"items"`
	Chunks     int        `json:"chunks"`
	Skipped    int        `json:"skipped"`
	Error      string     `json:"error"`
	By         string     `json:"by"`
	// Stored counts passages per source now.
	Stored map[string]int `json:"stored"`
}

// KnowledgeHit is one passage found, that the person may open.
type KnowledgeHit struct {
	Source string  `json:"source"`
	Ref    string  `json:"ref"`
	Title  string  `json:"title"`
	Text   string  `json:"text"`
	Score  float64 `json:"score"`
}

func (m *Module) registerKnowledge(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/knowledge", m.knowledgeStatus)
	mux.HandleFunc("POST /api/ai/knowledge/reindex", m.knowledgeReindex)
	mux.HandleFunc("GET /api/ai/knowledge/search", m.knowledgeSearchHTTP)
	m.registerTenantKnowledge(mux)
}

func (m *Module) knowledgeState(ctx context.Context) KnowledgeState {
	p, _ := m.policy(ctx, nil)
	s := KnowledgeState{On: p.Knowledge, Embedder: embedderName(p), State: "idle", Stored: map[string]int{}}
	_ = m.DB.QueryRow(ctx, `SELECT state,started_at,finished_at,items,chunks,skipped,error,by_user FROM ai_knowledge_state WHERE tenant_id=$1`, tid(ctx)).
		Scan(&s.State, &s.StartedAt, &s.FinishedAt, &s.Items, &s.Chunks, &s.Skipped, &s.Error, &s.By)
	rows, err := m.DB.Query(ctx, `SELECT source,count(*) FROM ai_knowledge WHERE tenant_id=$1 GROUP BY source`, tid(ctx))
	if err == nil {
		for rows.Next() {
			var k string
			var n int
			if rows.Scan(&k, &n) == nil {
				s.Stored[k] = n
			}
		}
		rows.Close()
	}
	return s
}

func (m *Module) knowledgeStatus(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	platform.JSON(w, 200, m.knowledgeState(r.Context()))
}

func (m *Module) knowledgeReindex(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	p, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	if !p.Knowledge {
		platform.Error(w, 409, "The Knowledge store is off in the AI policy")
		return
	}
	// One index at a time; a run that stopped over an hour ago is over.
	tag, err := m.DB.Exec(ctx, `INSERT INTO ai_knowledge_state(tenant_id,state,started_at,finished_at,items,chunks,skipped,error,by_user) VALUES($1,'running',now(),NULL,0,0,0,'',$2)
 ON CONFLICT(tenant_id) DO UPDATE SET state='running',started_at=now(),finished_at=NULL,items=0,chunks=0,skipped=0,error='',by_user=$2
 WHERE ai_knowledge_state.state<>'running' OR ai_knowledge_state.started_at < now() - interval '1 hour'`, tid(ctx), u.Username)
	if err != nil {
		platform.Error(w, 500, "Could not start indexing")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The Knowledge store is being indexed already")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.knowledge.reindex", "ai/knowledge", "success", nil, map[string]any{"embedder": embedderName(p)})
	bg := context.WithoutCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.reindex(bg, p)
	}()
	if m.KnowledgeSync {
		<-done
	}
	platform.JSON(w, 202, m.knowledgeState(ctx))
}

// reindex builds the store again, replacing every passage.
func (m *Module) reindex(ctx context.Context, p Policy) {
	finish := func(state, msg string, items, n, skipped int) {
		_, _ = m.DB.Exec(ctx, `UPDATE ai_knowledge_state SET state=$2,error=$3,items=$4,chunks=$5,skipped=$6,finished_at=now() WHERE tenant_id=$1`,
			tid(ctx), state, clip(msg, 500), items, n, skipped)
	}
	items, err := m.knowledgeItems(ctx)
	if err != nil {
		finish("failed", "Could not read what to index: "+err.Error(), 0, 0, 0)
		return
	}
	name := embedderName(p)
	type row struct {
		it    knowledgeItem
		chunk int
		text  string
	}
	var rows []row
	skipped := 0
	for _, it := range items {
		// Every embedder runs inside Core or on the private network, so
		// restricted spaces are indexed too; they are kept from cloud
		// models when passages are found.
		for i, c := range chunks(it.title + "\n\n" + it.body) {
			if len(rows) >= chunkLimit(ctx) {
				skipped++
				break
			}
			rows = append(rows, row{it, i, c})
		}
	}
	texts := make([]string, len(rows))
	for i, r := range rows {
		texts[i] = r.text
	}
	vecs, err := m.embed(ctx, p, texts, llm.EmbedDocument)
	if err != nil || len(vecs) != len(rows) {
		finish("failed", "Could not embed the passages: "+embedError(err), len(items), 0, skipped)
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		finish("failed", "Could not save the passages", len(items), 0, skipped)
		return
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM ai_knowledge WHERE tenant_id=$1`, tid(ctx)); err != nil {
		finish("failed", "Could not save the passages", len(items), 0, skipped)
		return
	}
	for i, r := range rows {
		if _, err := tx.Exec(ctx, `INSERT INTO ai_knowledge(tenant_id,source,ref,title,restricted,chunk,body,embedder,vec,item_hash) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			tid(ctx), r.it.source, r.it.ref, clip(r.it.title, 200), r.it.restricted, r.chunk, r.text, name, vecs[i], itemHash(r.it)); err != nil {
			finish("failed", "Could not save the passages", len(items), 0, skipped)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		finish("failed", "Could not save the passages", len(items), 0, skipped)
		return
	}
	m.forgetKnowledgeCache(tid(ctx))
	finish("done", "", len(items), len(rows), skipped)
}

func embedError(err error) string {
	if err == nil {
		return "the provider answered too few vectors"
	}
	return clip(err.Error(), 300)
}

// knowledgePath is where the person opens a passage's item, to check they
// may.
func knowledgePath(source, ref string) string {
	switch source {
	case "docs":
		return "/api/docs/pages/" + esc(ref)
	case "runbook":
		return "/api/runbooks/" + esc(ref)
	case "recovery":
		return "/api/recovery/plans/" + esc(ref)
	}
	return "/api/incidents/" + esc(ref)
}

// knowledgeSearch finds the passages nearest to q that the person may open.
// For a cloud model, passages from restricted Docs spaces are left out.
func (m *Module) knowledgeSearch(ctx context.Context, u platform.User, q string, n int, cloud bool, sources ...string) ([]KnowledgeHit, error) {
	if m.AssistantRead == nil {
		return m.findKnowledge(ctx, q, n, cloud, sources, nil)
	}
	principal := knowledgePrincipal(u)
	return m.findKnowledge(ctx, q, n, cloud, sources, func(source, ref string) bool {
		node, capability := knowledgePlace(source)
		if d := m.Decide(ctx, Question{UserID: u.ID, Node: node, Capability: capability}); !d.Allowed {
			return false
		}
		_, err := m.AssistantRead(ctx, u.ID, principal, "GET", knowledgePath(source, ref), nil)
		return err == nil
	})
}

// findKnowledge is knowledgeSearch with opens deciding, last, whether the
// person may open an item.
func (m *Module) findKnowledge(ctx context.Context, q string, n int, cloud bool, sources []string, opens func(source, ref string) bool) ([]KnowledgeHit, error) {
	p, err := m.policy(ctx, nil)
	if err != nil || !p.Knowledge {
		return nil, errors.New("The Knowledge store is off in the AI policy")
	}
	vecs, err := m.embed(ctx, p, []string{q}, llm.EmbedQuery)
	if err != nil || len(vecs) != 1 {
		return nil, errors.New("Could not embed the question")
	}
	qv := vecs[0]
	stored, err := m.knowledgeRows(ctx, embedderName(p))
	if err != nil {
		return nil, errors.New("Could not search the Knowledge store")
	}
	var all []knowledgeRow
	var scores []float64
	for _, r := range stored {
		if len(sources) > 0 && !slices.Contains(sources, r.source) {
			continue
		}
		if cloud && r.restricted {
			continue
		}
		if s := dot(qv, r.vec); s > 0 {
			all = append(all, r)
			scores = append(scores, s)
		}
	}
	idx := make([]int, len(all))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return scores[idx[i]] > scores[idx[j]] })

	// Each item is decided at its own page, opened as the person and read
	// as it is now: a passage of an item changed since it was indexed, or
	// in a space restricted since, is not used. One passage per item;
	// passages are always masked for secrets.
	seen := map[string]bool{}
	var out []KnowledgeHit
	checks, stale := 0, false
	for _, i := range idx {
		h := all[i]
		key := h.source + ":" + h.ref
		if seen[key] {
			continue
		}
		seen[key] = true
		if checks >= n*2 || opens == nil {
			break
		}
		checks++
		now, ok := m.itemNow(ctx, h.source, h.ref)
		if !ok || itemHash(now) != h.hash {
			stale = true
			continue
		}
		if cloud && now.restricted {
			continue
		}
		if !opens(h.source, h.ref) {
			continue
		}
		out = append(out, KnowledgeHit{Source: h.source, Ref: h.ref, Title: h.title, Text: secretscan.Mask(h.body, true), Score: math.Round(scores[i]*1000) / 1000})
		if len(out) >= n {
			break
		}
	}
	if stale {
		go m.syncKnowledge(context.WithoutCancel(ctx))
	}
	return out, nil
}
func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func (m *Module) knowledgeSearchHTTP(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 || utf8.RuneCountInString(q) > 200 {
		platform.Error(w, 400, "Search with 2 to 200 characters")
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n < 1 || n > 20 {
		n = 10
	}
	var sources []string
	for _, s := range strings.Split(r.URL.Query().Get("sources"), ",") {
		if s == "docs" || s == "runbook" || s == "incident" || s == "recovery" {
			sources = append(sources, s)
		}
	}
	// Bounded: an hourly limit per person and a few searches at once.
	if err := m.countSearch(r.Context(), u.ID); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	release, err := takeSearchSlot(r.Context())
	if err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	defer release()
	// A person reads every passage they may open; an AI principal reached
	// through the in-process API (an AI client, or the assistant on a cloud
	// provider) never gets passages from restricted Docs spaces.
	cloud := false
	if ai, isAI := platform.AIPrincipalFrom(r.Context()); isAI && !ai.Local {
		cloud = true
	}
	hits, err := m.knowledgeSearch(r.Context(), u, q, n, cloud, sources...)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	for i := range hits {
		hits[i].Text = clip(hits[i].Text, 300)
	}
	if hits == nil {
		hits = []KnowledgeHit{}
	}
	platform.JSON(w, 200, hits)
}
