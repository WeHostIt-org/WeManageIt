package flows

import (
	"errors"
	"net/http"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// The Vector Stores API: a workspace's stores, with what they hold and
// whether the database has pgvector, for its members; its developers
// archive a store they no longer need. Stores are created by Vector Store
// Insert. Chunk text is never listed.

func (m *Module) registerRAG(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows/ai/vector-stores", m.vectorStores)
	mux.HandleFunc("POST /api/flows/ai/vector-stores/archive", m.archiveVectorStore)
}

// VectorStores are a workspace's vector stores.
type VectorStores struct {
	WorkspaceID string        `json:"workspaceId"`
	PGVector    VectorSupport `json:"pgvector"`
	Stores      []VectorStore `json:"stores"`
	// CanArchive says the caller may archive them.
	CanArchive bool `json:"canArchive"`
}

// vectorStores answers GET /api/flows/ai/vector-stores?workspaceId=.
func (m *Module) vectorStores(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := m.aiWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	ctx := r.Context()
	out := VectorStores{WorkspaceID: ws, PGVector: m.Vectors(ctx), Stores: []VectorStore{}, CanArchive: workspaces.CallerDevelops(ctx, m.DB, ws)}
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.workspace_id::text,s.name,s.description,s.provider,s.model,s.dimensions,s.created_at,s.created_by,s.updated_at,
 count(c.id),count(DISTINCT c.document_id)
 FROM ai_vector_stores s LEFT JOIN ai_vector_chunks c ON c.store_id=s.id AND c.archived_at IS NULL
 WHERE s.workspace_id::text=$1 AND s.archived_at IS NULL GROUP BY s.id ORDER BY lower(s.name)`, ws)
	if err != nil {
		platform.Error(w, 500, "Could not read the vector stores")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var s VectorStore
		if err = rows.Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Description, &s.Provider, &s.Model, &s.Dimensions, &s.CreatedAt, &s.CreatedBy, &s.UpdatedAt,
			&s.Chunks, &s.Documents); err != nil {
			platform.Error(w, 500, "Could not read the vector stores")
			return
		}
		if out.PGVector.Available && s.Dimensions > 0 {
			_, s.Indexed = m.vecType(ctx, s.Dimensions)
		}
		out.Stores = append(out.Stores, s)
	}
	platform.JSON(w, 200, out)
}

// VectorStoreArchive names a store to archive.
type VectorStoreArchive struct {
	WorkspaceID string `json:"workspaceId"`
	// Store is the store's name or ID.
	Store string `json:"store"`
}

// VectorStoreArchived is what archiving a store archived.
type VectorStoreArchived struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Chunks int64  `json:"chunks"`
}

// archiveVectorStore answers POST /api/flows/ai/vector-stores/archive: the
// store and its chunks are archived, never deleted, and its name is free
// for a new store.
func (m *Module) archiveVectorStore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VectorStoreArchive
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.WorkspaceID == "" {
		platform.Error(w, 400, "Name the workspace: workspaceId")
		return
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, in.WorkspaceID) {
		return
	}
	ctx := r.Context()
	s, err := m.store(ctx, in.WorkspaceID, in.Store, "", false)
	if errors.Is(err, errNoStore) {
		platform.Error(w, 404, "There is no such vector store in this workspace")
		return
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	caller := workspaces.Caller(ctx)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not archive the vector store")
		return
	}
	defer tx.Rollback(ctx)
	out := VectorStoreArchived{ID: s.ID, Name: s.Name}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.flows.rag:' || $1))`, s.ID); err == nil {
		var tag interface{ RowsAffected() int64 }
		if tag, err = tx.Exec(ctx, `UPDATE ai_vector_chunks SET archived_at=now() WHERE store_id::text=$1 AND archived_at IS NULL`, s.ID); err == nil {
			out.Chunks = tag.RowsAffected()
			_, err = tx.Exec(ctx, `UPDATE ai_vector_stores SET archived_at=now(),archived_by=$2,updated_at=now() WHERE id::text=$1`, s.ID, caller.Username)
		}
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: caller.Username, ActorID: caller.ID, Action: "flow.ai.vector_store.archive",
			Resource: s.ID, Outcome: "success", Details: map[string]any{"workspace": in.WorkspaceID, "name": s.Name, "chunks": out.Chunks}})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not archive the vector store")
		return
	}
	m.publishStores(ctx)
	platform.JSON(w, 200, out)
}
