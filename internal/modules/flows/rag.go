package flows

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Vector stores (docs/FLOWS-RAG.md) hold a workspace's embedded chunks for
// the RAG nodes. A store keeps the embedding model and vector size its
// first insert set, and each chunk its text (sealed with the vault, bound
// to its store), metadata (plain JSON, for filters) and embedding as a
// real[]: a column every PostgreSQL has, so snapshots restore anywhere.
//
// pgvector, when the database has it or lets Core create it, makes search
// fast: each store gets an HNSW index on its chunks' embedding cast to
// vector (halfvec above 2,000 dimensions), named *_wmi_vec. The index
// names pgvector's schema, so snapshots leave it out and Core builds it
// again on the store's next use. Without pgvector, search reads the
// store's vectors and ranks them exactly, which suits up to
// maxExactChunks chunks.

const schemaRAG = `
CREATE TABLE IF NOT EXISTS ai_vector_stores (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '',
 provider text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '',
 dimensions integer NOT NULL DEFAULT 0 CHECK(dimensions >= 0 AND dimensions <= 16000),
 created_at timestamptz NOT NULL DEFAULT now(), created_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 archived_at timestamptz, archived_by text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS ai_vector_stores_name ON ai_vector_stores(workspace_id, lower(name)) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS ai_vector_chunks (
 id bigserial PRIMARY KEY, store_id uuid NOT NULL REFERENCES ai_vector_stores(id), document_id text NOT NULL DEFAULT '',
 content text NOT NULL, metadata jsonb NOT NULL DEFAULT '{}', embedding real[] NOT NULL,
 flow_id text NOT NULL DEFAULT '', job_id text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE INDEX IF NOT EXISTS ai_vector_chunks_store ON ai_vector_chunks(store_id, document_id) WHERE archived_at IS NULL;
`

// extensionSchema is where Core creates pgvector when it may, as Search
// does pg_trgm (search.ExtensionSchema): a schema of its own, so the
// extension's functions never sit among Core's tables.
const extensionSchema = "wmi_ext"

const (
	// maxExactChunks caps a store searched without pgvector.
	maxExactChunks = 200000
	// maxIndexed and maxHalfIndexed are the largest vectors pgvector's
	// HNSW indexes take as vector and as halfvec.
	maxIndexed     = 2000
	maxHalfIndexed = 4000
	// sealRAG binds a chunk's sealed text to its store.
	sealRAG = "flows.rag.chunk"
)

// VectorSupport is whether the database has pgvector.
type VectorSupport struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	// Schema is where the extension is; Reason why it is not available.
	Schema string `json:"schema,omitempty"`
	Reason string `json:"reason,omitempty"`
	// HalfVec says halfvec indexes (above 2,000 dimensions) are possible;
	// IterativeScan that filtered searches keep looking past the index's
	// first candidates (pgvector 0.8).
	HalfVec       bool `json:"halfVec"`
	IterativeScan bool `json:"iterativeScan"`
}

// vectorState is the module's pgvector support; mu serialises index
// builds.
type vectorState struct {
	once    sync.Once
	support VectorSupport
	mu      sync.Mutex
}

// detectVector finds pgvector, creating it when the database allows.
func detectVector(ctx context.Context, db *pgxpool.Pool) VectorSupport {
	find := func() VectorSupport {
		var s VectorSupport
		if db.QueryRow(ctx, `SELECT n.nspname,e.extversion FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='vector'`).Scan(&s.Schema, &s.Version) != nil {
			return s
		}
		s.Available = true
		var half bool
		_ = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE t.typname='halfvec' AND n.nspname=$1)`, s.Schema).Scan(&half)
		s.HalfVec = half
		s.IterativeScan = versionAtLeast(s.Version, 0, 8)
		return s
	}
	if s := find(); s.Available {
		return s
	}
	var reason string
	var available bool
	if err := db.QueryRow(ctx, `SELECT true FROM pg_available_extensions WHERE name='vector'`).Scan(&available); err != nil || !available {
		reason = "the database server does not have pgvector installed"
	} else {
		_, err := db.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS `+extensionSchema+`;CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA `+extensionSchema)
		if s := find(); s.Available {
			slog.InfoContext(ctx, "Flows: created pgvector for vector stores", "version", s.Version, "schema", s.Schema)
			return s
		}
		reason = "Core may not create the extension"
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			reason += " (" + pgErr.Message + ")"
		}
	}
	slog.WarnContext(ctx, "Flows: pgvector is not available; vector stores search exactly", "reason", reason, "max_chunks", maxExactChunks)
	return VectorSupport{Reason: reason}
}

// versionAtLeast compares an extension version such as 0.8.1.
func versionAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	a, err1 := strconv.Atoi(parts[0])
	b, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return a > major || a == major && b >= minor
}

// Vectors is the database's pgvector support, found once.
func (m *Module) Vectors(ctx context.Context) VectorSupport {
	m.vec.once.Do(func() {
		if m.DB != nil {
			m.vec.support = detectVector(context.WithoutCancel(ctx), m.DB)
		}
	})
	return m.vec.support
}

// VectorStore is a workspace's store of embedded chunks.
type VectorStore struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Provider, Model and Dimensions are the embeddings it holds, set by
	// its first insert; until then they are empty.
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	Dimensions int       `json:"dimensions"`
	Chunks     int64     `json:"chunks"`
	Documents  int64     `json:"documents"`
	CreatedAt  time.Time `json:"createdAt"`
	CreatedBy  string    `json:"createdBy"`
	UpdatedAt  time.Time `json:"updatedAt"`
	// Indexed says searches use a pgvector index.
	Indexed bool `json:"indexed"`
}

// Chunk is a piece of a document in a store.
type Chunk struct {
	ID         int64          `json:"id"`
	DocumentID string         `json:"documentId"`
	Content    string         `json:"content"`
	Metadata   map[string]any `json:"metadata"`
	Embedding  []float32      `json:"-"`
	// Score is a match's cosine similarity to the query, -1 to 1.
	Score float64 `json:"score"`
}

// ragMem holds stores in runs without a database (tests).
type ragMem struct {
	mu     sync.Mutex
	stores map[string]*VectorStore
	chunks map[string][]Chunk
	next   int64
}

var vectorStoreName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,99}$`)

// checkStoreName checks a store's name.
func checkStoreName(name string) error {
	if !vectorStoreName.MatchString(name) {
		return errors.New("name the vector store with up to 100 letters, digits, spaces, dots, _ and -")
	}
	return nil
}

var errNoStore = errors.New("no such vector store")

// store finds a workspace's store by name or ID, creating it by name when
// create is set.
func (m *Module) store(ctx context.Context, workspace, ref, actor string, create bool) (VectorStore, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return VectorStore{}, errors.New("name the vector store")
	}
	if m.DB == nil {
		m.rag.mu.Lock()
		defer m.rag.mu.Unlock()
		for _, s := range m.rag.stores {
			if s.WorkspaceID == workspace && (s.ID == ref || strings.EqualFold(s.Name, ref)) {
				return *s, nil
			}
		}
		if !create {
			return VectorStore{}, fmt.Errorf("%w %s in this workspace", errNoStore, ref)
		}
		if err := checkStoreName(ref); err != nil {
			return VectorStore{}, err
		}
		if m.rag.stores == nil {
			m.rag.stores, m.rag.chunks = map[string]*VectorStore{}, map[string][]Chunk{}
		}
		s := &VectorStore{ID: platform.ID(), WorkspaceID: workspace, Name: ref, CreatedBy: actor, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		m.rag.stores[s.ID] = s
		return *s, nil
	}
	read := func() (VectorStore, error) {
		var s VectorStore
		err := m.DB.QueryRow(ctx, `SELECT id::text,workspace_id::text,name,description,provider,model,dimensions,created_at,created_by,updated_at
 FROM ai_vector_stores WHERE workspace_id::text=$1 AND archived_at IS NULL AND (id::text=$2 OR lower(name)=lower($2))`, workspace, ref).
			Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Description, &s.Provider, &s.Model, &s.Dimensions, &s.CreatedAt, &s.CreatedBy, &s.UpdatedAt)
		return s, err
	}
	s, err := read()
	if errors.Is(err, pgx.ErrNoRows) && create {
		if err = checkStoreName(ref); err != nil {
			return VectorStore{}, err
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO ai_vector_stores(id,workspace_id,name,created_by) VALUES($1,$2,$3,$4)
 ON CONFLICT (workspace_id,(lower(name))) WHERE archived_at IS NULL DO NOTHING`, platform.ID(), workspace, ref, actor); err != nil {
			return VectorStore{}, fmt.Errorf("could not create the vector store: %w", err)
		}
		m.publishStores(ctx)
		s, err = read()
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return VectorStore{}, fmt.Errorf("%w %s in this workspace", errNoStore, ref)
	}
	if err != nil {
		return VectorStore{}, fmt.Errorf("could not read the vector store: %w", err)
	}
	return s, nil
}

// fixEmbeddings sets a new store's embeddings on its first insert, and
// refuses vectors of another model or size afterwards: they would not
// compare.
func (m *Module) fixEmbeddings(ctx context.Context, s *VectorStore, provider, model string, dims int) error {
	if s.Dimensions == 0 {
		if m.DB == nil {
			m.rag.mu.Lock()
			st := m.rag.stores[s.ID]
			if st.Dimensions == 0 {
				st.Provider, st.Model, st.Dimensions = provider, model, dims
			}
			*s = *st
			m.rag.mu.Unlock()
		} else {
			if _, err := m.DB.Exec(ctx, `UPDATE ai_vector_stores SET provider=$2,model=$3,dimensions=$4,updated_at=now() WHERE id::text=$1 AND dimensions=0`,
				s.ID, provider, model, dims); err != nil {
				return err
			}
			if err := m.DB.QueryRow(ctx, `SELECT provider,model,dimensions FROM ai_vector_stores WHERE id::text=$1`, s.ID).Scan(&s.Provider, &s.Model, &s.Dimensions); err != nil {
				return err
			}
		}
	}
	if s.Dimensions != dims {
		return fmt.Errorf("the vector store %s holds %d-dimension vectors from %s; %s gave %d. Use the same embedding model, or another store",
			s.Name, s.Dimensions, orName(s.Model, "its first model"), orName(model, "this model"), dims)
	}
	if s.Model != "" && model != "" && !strings.EqualFold(s.Model, model) {
		return fmt.Errorf("the vector store %s holds embeddings from %s, not %s: vectors of different models do not compare. Use %s, or another store",
			s.Name, s.Model, model, s.Model)
	}
	return nil
}

// Insert modes.
const (
	insertAdd     = "insert"
	insertUpsert  = "upsert"
	insertReplace = "replace"
)

// insertChunks adds chunks to a store. Upsert first archives the chunks of
// the documents it brings; replace archives all of the store's chunks.
// Nothing is deleted.
func (m *Module) insertChunks(ctx context.Context, s VectorStore, mode, flowID, jobID string, chunks []Chunk) (archived int64, err error) {
	if m.DB == nil {
		m.rag.mu.Lock()
		defer m.rag.mu.Unlock()
		docs := map[string]bool{}
		for _, c := range chunks {
			docs[c.DocumentID] = true
		}
		kept := m.rag.chunks[s.ID][:0:0]
		for _, c := range m.rag.chunks[s.ID] {
			if mode == insertReplace || mode == insertUpsert && docs[c.DocumentID] {
				archived++
				continue
			}
			kept = append(kept, c)
		}
		for _, c := range chunks {
			m.rag.next++
			c.ID = m.rag.next
			kept = append(kept, c)
		}
		m.rag.chunks[s.ID] = kept
		return archived, nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// One writer per store at a time, so an upsert never sees half of
	// another's chunks.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.flows.rag:' || $1))`, s.ID); err != nil {
		return 0, err
	}
	switch mode {
	case insertReplace:
		tag, e := tx.Exec(ctx, `UPDATE ai_vector_chunks SET archived_at=now() WHERE store_id::text=$1 AND archived_at IS NULL`, s.ID)
		err, archived = e, tag.RowsAffected()
	case insertUpsert:
		docs := map[string]bool{}
		var ids []string
		for _, c := range chunks {
			if !docs[c.DocumentID] {
				docs[c.DocumentID] = true
				ids = append(ids, c.DocumentID)
			}
		}
		tag, e := tx.Exec(ctx, `UPDATE ai_vector_chunks SET archived_at=now() WHERE store_id::text=$1 AND archived_at IS NULL AND document_id=ANY($2)`, s.ID, ids)
		err, archived = e, tag.RowsAffected()
	}
	if err != nil {
		return 0, err
	}
	rows := make([][]any, len(chunks))
	for i, c := range chunks {
		meta := c.Metadata
		if meta == nil {
			meta = map[string]any{}
		}
		rows[i] = []any{s.ID, c.DocumentID, m.Vault.SealFor(sealRAG, s.ID, c.Content), meta, c.Embedding, flowID, jobID}
	}
	if _, err = tx.CopyFrom(ctx, pgx.Identifier{"ai_vector_chunks"}, []string{"store_id", "document_id", "content", "metadata", "embedding", "flow_id", "job_id"},
		pgx.CopyFromRows(rows)); err != nil {
		return 0, fmt.Errorf("could not store the chunks: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE ai_vector_stores SET updated_at=now() WHERE id::text=$1`, s.ID); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	m.publishStores(ctx)
	return archived, nil
}

// Query is a search of a store.
type Query struct {
	Vector []float32
	TopK   int
	// MinScore drops matches less similar than this.
	MinScore float64
	// Filter keeps chunks whose metadata contains it (jsonb @>).
	Filter map[string]any
}

// search finds a store's chunks most like the query vector.
func (m *Module) search(ctx context.Context, s VectorStore, q Query) ([]Chunk, error) {
	if s.Dimensions == 0 {
		return []Chunk{}, nil
	}
	if len(q.Vector) != s.Dimensions {
		return nil, fmt.Errorf("the query has %d dimensions; the vector store %s holds %d. Embed it with %s", len(q.Vector), s.Name, s.Dimensions, orName(s.Model, "the store's model"))
	}
	var out []Chunk
	var err error
	switch {
	case m.DB == nil:
		m.rag.mu.Lock()
		top := newTopK(q.TopK)
		for _, c := range m.rag.chunks[s.ID] {
			if containsJSON(c.Metadata, q.Filter) {
				top.offer(c, cosine(q.Vector, c.Embedding))
			}
		}
		m.rag.mu.Unlock()
		out = top.sorted()
	case m.Vectors(ctx).Available:
		out, err = m.searchIndexed(ctx, s, q)
	default:
		out, err = m.searchExact(ctx, s, q)
	}
	if err != nil {
		return nil, err
	}
	kept := out[:0]
	for _, c := range out {
		if c.Score >= q.MinScore {
			kept = append(kept, c)
		}
	}
	return kept, nil
}

// vecType is the pgvector type a store's vectors are cast to, and whether
// an index can hold them.
func (m *Module) vecType(ctx context.Context, dims int) (string, bool) {
	v := m.Vectors(ctx)
	schema := pgx.Identifier{v.Schema}.Sanitize()
	if dims > maxIndexed && v.HalfVec {
		return fmt.Sprintf("%s.halfvec(%d)", schema, dims), dims <= maxHalfIndexed
	}
	return fmt.Sprintf("%s.vector(%d)", schema, dims), dims <= maxIndexed
}

// storeIndex is the name of a store's pgvector index.
func storeIndex(id string) string {
	return "ai_vec_" + strings.ReplaceAll(id, "-", "") + "_wmi_vec"
}

// ensureIndex makes sure a store has its pgvector index. A store's chunks
// are one partial index, so each store's vectors may have their own size.
func (m *Module) ensureIndex(ctx context.Context, s VectorStore) bool {
	typ, ok := m.vecType(ctx, s.Dimensions)
	if !ok || !uuidText.MatchString(s.ID) {
		return false
	}
	// The catalog, not a cache: a restored snapshot leaves the index out.
	var exists bool
	if m.DB.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, pgx.Identifier{storeIndex(s.ID)}.Sanitize()).Scan(&exists) == nil && exists {
		return true
	}
	// One builder per store.
	m.vec.mu.Lock()
	defer m.vec.mu.Unlock()
	// The operator class is the type's: vector_cosine_ops or
	// halfvec_cosine_ops, in pgvector's schema.
	ops := typ[:strings.LastIndex(typ, "(")] + "_cosine_ops"
	_, err := m.DB.Exec(context.WithoutCancel(ctx), fmt.Sprintf(`CREATE INDEX IF NOT EXISTS %s ON ai_vector_chunks USING hnsw ((embedding::%s) %s)
 WHERE store_id='%s'::uuid AND archived_at IS NULL`, pgx.Identifier{storeIndex(s.ID)}.Sanitize(), typ, ops, s.ID))
	if err != nil {
		slog.WarnContext(ctx, "Flows: could not index the vector store; it is searched without the index", "store_id", s.ID, "error", err)
		return false
	}
	return true
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// searchIndexed searches with pgvector. The store's ID is in the query's
// text, not a parameter, so the planner can match the store's partial
// index.
func (m *Module) searchIndexed(ctx context.Context, s VectorStore, q Query) ([]Chunk, error) {
	if !uuidText.MatchString(s.ID) {
		return nil, errNoStore
	}
	indexed := m.ensureIndex(ctx, s)
	typ, _ := m.vecType(ctx, s.Dimensions)
	op := "OPERATOR(" + pgx.Identifier{m.Vectors(ctx).Schema}.Sanitize() + ".<=>)"
	dist := fmt.Sprintf("(embedding::%s) %s ($1::real[]::%s)", typ, op, typ)
	args := []any{q.Vector}
	where := fmt.Sprintf("store_id='%s'::uuid AND archived_at IS NULL", s.ID)
	if len(q.Filter) > 0 {
		where += " AND metadata @> $2"
		args = append(args, q.Filter)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if indexed {
		// More candidates than matches wanted, and with a filter, keep
		// scanning the index until enough pass it.
		_, _ = tx.Exec(ctx, fmt.Sprintf("SET LOCAL hnsw.ef_search = %d", max(40, min(1000, q.TopK*4))))
		if len(q.Filter) > 0 && m.Vectors(ctx).IterativeScan {
			_, _ = tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order")
		}
	}
	rows, err := tx.Query(ctx, fmt.Sprintf(`SELECT id,document_id,content,metadata,1-(%s) FROM ai_vector_chunks WHERE %s ORDER BY %s LIMIT %d`,
		dist, where, dist, q.TopK), args...)
	if err != nil {
		return nil, fmt.Errorf("could not search the vector store: %w", err)
	}
	return m.readChunks(s, rows)
}

// searchExact ranks a store's vectors without pgvector.
func (m *Module) searchExact(ctx context.Context, s VectorStore, q Query) ([]Chunk, error) {
	var n int64
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_vector_chunks WHERE store_id::text=$1 AND archived_at IS NULL`, s.ID).Scan(&n); err != nil {
		return nil, err
	}
	if n > maxExactChunks {
		return nil, fmt.Errorf("the vector store %s has %d chunks; without pgvector a store is searched up to %d. Ask your database administrator to install pgvector",
			s.Name, n, maxExactChunks)
	}
	sql, args := `SELECT id,embedding FROM ai_vector_chunks WHERE store_id::text=$1 AND archived_at IS NULL`, []any{s.ID}
	if len(q.Filter) > 0 {
		sql += " AND metadata @> $2"
		args = append(args, q.Filter)
	}
	rows, err := m.DB.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	top := newTopK(q.TopK)
	for rows.Next() {
		var c Chunk
		if err = rows.Scan(&c.ID, &c.Embedding); err != nil {
			rows.Close()
			return nil, err
		}
		top.offer(c, cosine(q.Vector, c.Embedding))
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	best := top.sorted()
	if len(best) == 0 {
		return best, nil
	}
	ids := make([]int64, len(best))
	score := map[int64]float64{}
	for i, c := range best {
		ids[i], score[c.ID] = c.ID, c.Score
	}
	rows, err = m.DB.Query(ctx, `SELECT id,document_id,content,metadata,0::float8 FROM ai_vector_chunks WHERE id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	found, err := m.readChunks(s, rows)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Chunk{}
	for _, c := range found {
		c.Score = score[c.ID]
		byID[c.ID] = c
	}
	out := make([]Chunk, 0, len(best))
	for _, c := range best {
		if f, ok := byID[c.ID]; ok {
			out = append(out, f)
		}
	}
	return out, nil
}

// readChunks reads matches, opening their text.
func (m *Module) readChunks(s VectorStore, rows pgx.Rows) ([]Chunk, error) {
	defer rows.Close()
	out := []Chunk{}
	for rows.Next() {
		var c Chunk
		var sealed string
		if err := rows.Scan(&c.ID, &c.DocumentID, &sealed, &c.Metadata, &c.Score); err != nil {
			return nil, err
		}
		text, _, err := m.Vault.OpenFor(sealRAG, s.ID, sealed)
		if err != nil {
			return nil, fmt.Errorf("could not open a chunk of the vector store %s: %w", s.Name, err)
		}
		c.Content = text
		if c.Metadata == nil {
			c.Metadata = map[string]any{}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) publishStores(ctx context.Context) {
	if m.DB != nil {
		_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/flows/ai/vector-stores")
	}
}

// cosine is two vectors' cosine similarity; 0 when either is all zeros.
func cosine(a, b []float32) float64 {
	if len(a) != len(b) {
		return -1
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// containsJSON is jsonb's @> for metadata filters: every key of want is in
// have with an equal value (objects compared the same way, arrays by
// containing each wanted element).
func containsJSON(have, want map[string]any) bool {
	for k, w := range want {
		h, ok := have[k]
		if !ok || !jsonContains(h, w) {
			return false
		}
	}
	return true
}

func jsonContains(h, w any) bool {
	switch wv := w.(type) {
	case map[string]any:
		hv, ok := h.(map[string]any)
		return ok && containsJSON(hv, wv)
	case []any:
		hv, ok := h.([]any)
		if !ok {
			return false
		}
		for _, x := range wv {
			found := false
			for _, y := range hv {
				if jsonContains(y, x) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	if hv, ok := h.([]any); ok {
		// jsonb lets an array contain a bare scalar.
		for _, y := range hv {
			if jsonContains(y, w) {
				return true
			}
		}
		return false
	}
	switch wv := w.(type) {
	case string:
		hv, ok := h.(string)
		return ok && hv == wv
	case bool:
		hv, ok := h.(bool)
		return ok && hv == wv
	case nil:
		return h == nil
	}
	// Numbers, whichever Go type decoded them; never a string of digits.
	if _, isText := h.(string); isText {
		return false
	}
	hn, ok1 := num(h)
	wn, ok2 := num(w)
	return ok1 && ok2 && hn == wn
}

// topK keeps the k best-scoring chunks.
type topK struct {
	k int
	h chunkHeap
}

func newTopK(k int) *topK { return &topK{k: k} }

func (t *topK) offer(c Chunk, score float64) {
	c.Score = score
	if len(t.h) < t.k {
		heap.Push(&t.h, c)
	} else if t.k > 0 && score > t.h[0].Score {
		t.h[0] = c
		heap.Fix(&t.h, 0)
	}
}

// sorted are the kept chunks, best first.
func (t *topK) sorted() []Chunk {
	out := make([]Chunk, len(t.h))
	for i := len(out) - 1; i >= 0; i-- {
		out[i] = heap.Pop(&t.h).(Chunk)
	}
	return out
}

type chunkHeap []Chunk

func (h chunkHeap) Len() int           { return len(h) }
func (h chunkHeap) Less(i, j int) bool { return h[i].Score < h[j].Score }
func (h chunkHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *chunkHeap) Push(x any)        { *h = append(*h, x.(Chunk)) }
func (h *chunkHeap) Pop() any {
	old := *h
	c := old[len(old)-1]
	*h = old[:len(old)-1]
	return c
}
