package ai

// AI Knowledge inside a tenant (docs/AI-ASSISTANT.md, "Inside a Tenant"):
// the tenant's own Docs pages, published Runbooks and incidents, searched
// by meaning. The rest of this area stays closed there. A tenant's store
// uses the built-in embedder only, so nothing a tenant writes leaves Core
// and no provider is paid for it.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const (
	// maxTenantChunks bounds one tenant's store (about 16 MiB of memory
	// while it is searched).
	maxTenantChunks = 5000
	// indexPause is how soon a tenant's store may be read anew again.
	indexPause = time.Minute
)

// knowledgeSections are the sections of a tenant that show each source.
var knowledgeSections = map[string]string{"docs": "tenant/docs", "runbook": "tenant/runbooks", "incident": "tenant/oncall"}

// chunkLimit is how many passages the store of ctx's tenant holds.
func chunkLimit(ctx context.Context) int {
	if tenant.Of(ctx) != tenant.Platform {
		return maxTenantChunks
	}
	return maxKnowledgeChunks
}

// TenantKnowledge is a tenant's Knowledge store.
type TenantKnowledge struct {
	On bool `json:"on"`
	// State is idle, running, done or failed.
	State      string     `json:"state"`
	FinishedAt *time.Time `json:"finishedAt"`
	Error      string     `json:"error"`
	// Stored counts passages per source: docs, runbook and incident.
	// Skipped is how many items did not fit.
	Stored  map[string]int `json:"stored"`
	Skipped int            `json:"skipped"`
	// Limit is how many passages the store holds at most.
	Limit int `json:"limit"`
}

// TenantKnowledgeInput turns the store on or off.
type TenantKnowledgeInput struct {
	On bool `json:"on"`
}

func (m *Module) registerTenantKnowledge(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tenant/knowledge", m.tenantKnowledgeStatus)
	mux.HandleFunc("PUT /api/tenant/knowledge", m.tenantKnowledgeSwitch)
	mux.HandleFunc("POST /api/tenant/knowledge/index", m.tenantKnowledgeIndex)
	mux.HandleFunc("GET /api/tenant/knowledge/search", m.tenantKnowledgeSearch)
}

// knowledgeTenant answers false, having replied, outside a tenant.
func knowledgeTenant(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) == tenant.Platform {
		platform.Error(w, 404, "Open a tenant first")
		return false
	}
	return true
}

func (m *Module) tenantKnowledge(ctx context.Context) TenantKnowledge {
	s := m.knowledgeState(ctx)
	return TenantKnowledge{On: s.On, State: s.State, FinishedAt: s.FinishedAt, Error: s.Error, Stored: s.Stored, Skipped: s.Skipped, Limit: maxTenantChunks}
}

func (m *Module) tenantKnowledgeStatus(w http.ResponseWriter, r *http.Request) {
	if knowledgeTenant(w, r) {
		platform.JSON(w, 200, m.tenantKnowledge(r.Context()))
	}
}

func (m *Module) tenantKnowledgeSwitch(w http.ResponseWriter, r *http.Request) {
	var in TenantKnowledgeInput
	if !knowledgeTenant(w, r) || !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	if err = ensurePolicy(ctx, tx); err == nil {
		_, err = tx.Exec(ctx, `UPDATE ai_policy SET knowledge=$2 WHERE tenant_id=$1`, tid(ctx), in.On)
	}
	if err == nil && !in.On {
		// Off keeps nothing.
		if _, err = tx.Exec(ctx, `DELETE FROM ai_knowledge WHERE tenant_id=$1`, tid(ctx)); err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM ai_knowledge_state WHERE tenant_id=$1`, tid(ctx))
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "ai.knowledge.switch", "ai/knowledge", "success", nil, map[string]any{"on": in.On})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	m.forgetKnowledgeCache(tid(ctx))
	if in.On {
		if err := m.startTenantIndex(ctx, platform.CurrentUser(r).Username, 0); err != nil && !errors.Is(err, errIndexing) {
			platform.Error(w, 500, "Could not start indexing")
			return
		}
	}
	platform.JSON(w, 200, m.tenantKnowledge(ctx))
}

var errIndexing = errors.New("The Knowledge store was read a moment ago; try again in a minute")

func (m *Module) tenantKnowledgeIndex(w http.ResponseWriter, r *http.Request) {
	if !knowledgeTenant(w, r) {
		return
	}
	ctx := r.Context()
	if p, err := m.policy(ctx, nil); err != nil || !p.Knowledge {
		platform.Error(w, 409, "AI Knowledge is off")
		return
	}
	switch err := m.startTenantIndex(ctx, platform.CurrentUser(r).Username, indexPause); {
	case errors.Is(err, errIndexing):
		platform.Error(w, 409, err.Error())
		return
	case err != nil:
		platform.Error(w, 500, "Could not start indexing")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "ai.knowledge.reindex", "ai/knowledge", "success", nil, nil)
	platform.JSON(w, 202, m.tenantKnowledge(ctx))
}

// startTenantIndex reads everything anew in the background, unless that
// runs or began within pause.
func (m *Module) startTenantIndex(ctx context.Context, by string, pause time.Duration) error {
	tag, err := m.DB.Exec(ctx, `INSERT INTO ai_knowledge_state(tenant_id,state,started_at,by_user) VALUES($1,'running',now(),$2)
 ON CONFLICT(tenant_id) DO UPDATE SET state='running',started_at=now(),finished_at=NULL,items=0,chunks=0,skipped=0,error='',by_user=$2
 WHERE (ai_knowledge_state.state<>'running' AND ai_knowledge_state.started_at < now()-make_interval(secs=>$3)) OR ai_knowledge_state.started_at < now() - interval '1 hour'`, tid(ctx), by, pause.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errIndexing
	}
	p, err := m.policy(ctx, nil)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.reindex(context.WithoutCancel(ctx), p)
	}()
	if m.KnowledgeSync {
		<-done
	}
	return nil
}

func (m *Module) tenantKnowledgeSearch(w http.ResponseWriter, r *http.Request) {
	if !knowledgeTenant(w, r) {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 || utf8.RuneCountInString(q) > 200 {
		platform.Error(w, 400, "Search with 2 to 200 characters")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if err := m.countSearch(ctx, u.ID); err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	release, err := takeSearchSlot(ctx)
	if err != nil {
		platform.Error(w, StatusOf(err), err.Error())
		return
	}
	defer release()
	// What a person finds, they may open: each item is asked for as them.
	hits, err := m.findKnowledge(ctx, q, 10, false, nil, func(source, ref string) bool {
		return m.TenantOpens != nil && m.TenantOpens(r, knowledgeSections[source], knowledgePath(source, ref))
	})
	if err != nil {
		platform.Error(w, 409, "AI Knowledge is off")
		return
	}
	for i := range hits {
		// The title is shown beside the passage, not again in it.
		text := hits[i].Text
		for rest, ok := text, true; ok && rest != ""; {
			text = rest
			rest, ok = strings.CutPrefix(rest, hits[i].Title)
			rest = strings.TrimSpace(rest)
		}
		hits[i].Text = clip(text, 300)
	}
	if hits == nil {
		hits = []KnowledgeHit{}
	}
	platform.JSON(w, 200, hits)
}

// syncTenants keeps the stores of the tenants that have one in step.
func (m *Module) syncTenants(ctx context.Context) {
	if err := platform.EachTenant(ctx, m.DB, `SELECT tenant_id FROM ai_policy WHERE knowledge AND tenant_id<>1 ORDER BY 1`, func(ctx context.Context) error {
		m.syncKnowledge(ctx)
		return nil
	}); err != nil && ctx.Err() == nil {
		slog.Warn("tenants' knowledge", "error", err)
	}
}
