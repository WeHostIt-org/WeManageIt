package ai

// Fixes from the second AI4 security review: each helper source and
// Knowledge passage decided at its own page, restricted Docs kept from
// cloud models wherever they appear, Observe log reads tied to the Servers
// they read, and the Knowledge store kept in step with what it indexes.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// sourcePlaces says where a helper's read lives in the permission tree and
// which capability reads it, by the path's start; the longest match wins.
var sourcePlaces = []struct{ prefix, node, capability string }{
	{"/api/incidents", "incidents/incidents", "read.state"},
	{"/api/changes", "automation/change-calendar", "read.state"},
	{"/api/changes/timeline", "automation/recent-changes", "read.state"},
	{"/api/changes/related", "automation/recent-changes", "read.state"},
	{"/api/observe/slos", "observe/slos", "read.state"},
	{"/api/observe/slo-breaches", "observe/slos", "read.state"},
	{"/api/observe/slo-reports", "observe/slos", "read.state"},
	{"/api/alerts", "overview/alerts", "read.state"},
	{"/api/runbooks", "automation/runbooks", "read.config"},
	{"/api/approvals", "automation/approvals", "read.state"},
	{"/api/vulnerabilities", "security-access/vulnerabilities", "read.state"},
	{"/api/backup-dashboard", "backup-recovery/backups", "read.state"},
	{"/api/backup-recovery-points", "backup-recovery/recovery", "read.state"},
	{"/api/readiness", "infrastructure/readiness", "read.state"},
	{"/api/deploy-policies", "security-access/deploy-policies", "read.state"},
	{"/api/uptime/monitors", "status/monitors", "read.state"},
	{"/api/recovery", "backup-recovery/recovery", "read.state"},
	{"/api/costs", "overview/cost", "read.metrics"},
	{"/api/cloud/spend", "infrastructure/cloud", "read.metrics"},
	{"/api/cloud", "infrastructure/cloud", "read.state"},
	{"/api/actions", "automation/actions", "read.config"},
	{"/api/jobs", "automation/executions", "read.state"},
	{"/api/flows", "automation/flows", "read.config"},
	{"/api/search", "overview/search", "available"},
	{"/api/docs", "docs/spaces", "read.personal"},
	{"/api/observe/datasources", "observe/explore", "read.metrics"},
	{"/api/observe/query", "observe/explore", "read.metrics"},
}

// sourcePlace is where a read lives, or false when it is not known (and
// so not read).
func sourcePlace(path string) (string, string, bool) {
	best, node, capability := -1, "", ""
	for _, p := range sourcePlaces {
		if strings.HasPrefix(path, p.prefix) && len(p.prefix) > best {
			best, node, capability = len(p.prefix), p.node, p.capability
		}
	}
	return node, capability, best >= 0
}

// knowledgePlace is where a Knowledge passage's item lives.
func knowledgePlace(source string) (string, string) {
	switch source {
	case "docs":
		// Page text is read.personal at the Spaces page, as for AI clients:
		// off until an administrator allows it.
		return "docs/spaces", "read.personal"
	case "runbook":
		return "automation/runbooks", "read.config"
	case "recovery":
		return "backup-recovery/recovery", "read.state"
	}
	return "incidents/incidents", "read.state"
}

// restrictedPages are the IDs of Docs pages in restricted spaces now.
func (m *Module) restrictedPages(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT p.id::text FROM docs_pages p JOIN docs_spaces s ON s.id=p.space_id WHERE p.tenant_id=$1 AND s.visibility='restricted'`, tid(ctx))
	if err != nil {
		// Unknown is treated as restricted: nothing from Docs goes.
		out["*"] = true
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

// dropRestricted removes, from a JSON answer, every object that names a
// page of a restricted Docs space, for a cloud model. Text that is not JSON
// is kept only when there are no restricted pages at all.
func dropRestricted(text string, restricted map[string]bool) (string, bool) {
	if len(restricted) == 0 {
		return text, true
	}
	if restricted["*"] {
		return "", false
	}
	var v any
	if json.Unmarshal([]byte(text), &v) != nil {
		return "", false
	}
	var names func(any) bool
	names = func(x any) bool {
		switch t := x.(type) {
		case string:
			return restricted[t]
		case map[string]any:
			for _, y := range t {
				if s, ok := y.(string); ok && restricted[s] {
					return true
				}
			}
		}
		return false
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case []any:
			out := make([]any, 0, len(t))
			for _, y := range t {
				if names(y) {
					continue
				}
				out = append(out, walk(y))
			}
			return out
		case map[string]any:
			for k, y := range t {
				t[k] = walk(y)
			}
			return t
		}
		return x
	}
	if names(v) {
		return "", false
	}
	b, _ := json.Marshal(walk(v))
	return string(b), true
}

// Observe logs and Servers: logs carry the Server's ID as wmi_environment.
var (
	serverMatcher = regexp.MustCompile(`wmi_environment\s*=\s*"([^"]*)"`)
	anyEnvMatcher = regexp.MustCompile(`wmi_environment\s*(=~|!=|!~)`)
	serverInData  = regexp.MustCompile(`"wmi_environment"\s*:\s*"([^"]{1,128})"`)
)

// observeServers says which Servers a LogQL query is tied to by its
// selectors: the IDs of equality matchers, and whether every stream is
// tied (each selector has one equality matcher on the label and no other
// matcher on it). Anything else in braces, such as a line format, counts
// as a selector that is not tied.
func observeServers(query string) ([]string, bool) {
	sels := selectorPattern.FindAllString(query, 20)
	if len(sels) == 0 {
		return nil, false
	}
	var ids []string
	tied := true
	for _, sel := range sels {
		found := serverMatcher.FindAllStringSubmatch(sel, -1)
		for _, m := range found {
			ids = append(ids, m[1])
		}
		if len(found) != 1 || anyEnvMatcher.MatchString(sel) {
			tied = false
		}
	}
	return ids, tied
}

var selectorPattern = regexp.MustCompile(`\{[^{}]*\}`)

// serverLogsDenied says a rule denies logs on some Server, for anyone.
func (m *Module) serverLogsDenied(ctx context.Context) bool {
	var on bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ai_rules WHERE tenant_id=$1 AND node='infrastructure/servers' AND capability='logs' AND effect='deny')`, tid(ctx)).Scan(&on) != nil {
		return true
	}
	return on
}

// decideObserveServers decides an Observe log query on the Servers it is
// tied to; one that cannot be tied is refused while any Server deny exists.
func (m *Module) decideObserveServers(ctx context.Context, userID, tier, query string) error {
	ids, tied := observeServers(query)
	if !tied && m.serverLogsDenied(ctx) {
		return statusError{403, `Logs: some Servers are closed to AI, so name one Server in the query, such as {wmi_environment="<id>"}`}
	}
	for _, id := range ids {
		if d := m.Decide(ctx, Question{UserID: userID, Node: "infrastructure/servers", Capability: "logs", ItemKind: "server", ItemID: id, Tier: tier}); !d.Allowed {
			return statusError{403, "Logs on this Server: " + d.Reason}
		}
	}
	return nil
}

// checkReturnedServers decides every Server a log answer names; any
// denied one withholds the whole answer.
func (m *Module) checkReturnedServers(ctx context.Context, userID, tier, text string) error {
	seen := map[string]bool{}
	for _, mm := range serverInData.FindAllStringSubmatch(text, 200) {
		id := mm[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if d := m.Decide(ctx, Question{UserID: userID, Node: "infrastructure/servers", Capability: "logs", ItemKind: "server", ItemID: id, Tier: tier}); !d.Allowed {
			return statusError{403, "Logs on a Server the answer names: " + d.Reason}
		}
	}
	return nil
}

// itemHash fingerprints an item as indexed, so a passage of an item that
// changed since is never used.
func itemHash(it knowledgeItem) string {
	h := sha256.Sum256([]byte(fmt.Sprint(it.source, "\x00", it.ref, "\x00", it.title, "\x00", it.body, "\x00", it.restricted)))
	return hex.EncodeToString(h[:12])
}

// itemNow reads one indexed item as it is now; false when it is gone.
func (m *Module) itemNow(ctx context.Context, source, ref string) (knowledgeItem, bool) {
	it := knowledgeItem{source: source, ref: ref}
	var err error
	switch source {
	case "docs":
		err = m.DB.QueryRow(ctx, `SELECT p.title, p.body, s.visibility='restricted' FROM docs_pages p JOIN docs_spaces s ON s.id=p.space_id
 WHERE p.tenant_id=$1 AND p.id::text=$2 AND p.deleted_at IS NULL AND s.deleted_at IS NULL`, tid(ctx), ref).Scan(&it.title, &it.body, &it.restricted)
	case "runbook":
		err = m.DB.QueryRow(ctx, `SELECT r.name, r.description || E'\n\n' || COALESCE(v.definition::text,''), false FROM runbooks r
 LEFT JOIN runbook_versions v ON v.runbook_id=r.id AND v.version=r.published_version
 WHERE r.tenant_id=$1 AND r.id::text=$2 AND r.deleted_at IS NULL AND r.published_version > 0`, tid(ctx), ref).Scan(&it.title, &it.body, &it.restricted)
	case "incident":
		err = m.DB.QueryRow(ctx, `SELECT title, title || E'\n\n' || summary || E'\n\nSeverity ' || severity || ', ' || state, false FROM incidents
 WHERE tenant_id=$1 AND number::text=$2`, tid(ctx), ref).Scan(&it.title, &it.body, &it.restricted)
	case "recovery":
		if m.RecoveryDoc == nil {
			return it, false
		}
		d, ok := m.RecoveryDoc(ctx, ref)
		if !ok {
			return it, false
		}
		it.title, it.body = d[1], d[2]
	default:
		return it, false
	}
	return it, err == nil
}

// syncKnowledge keeps the store in step with what it indexes: items that
// changed (saved, moved, a space's visibility changed) are indexed again
// and items that are gone are removed, at most knowledgeSyncItems a pass.
func (m *Module) syncKnowledge(ctx context.Context) {
	// One at a time per tenant on this Core: searches that find stale
	// passages while one runs do not start more.
	if _, busy := m.knowledgeSyncs.LoadOrStore(tid(ctx), true); busy {
		return
	}
	defer m.knowledgeSyncs.Delete(tid(ctx))
	p, err := m.policy(ctx, nil)
	if err != nil || !p.Knowledge || p.KillSwitch {
		return
	}
	var running bool
	_ = m.DB.QueryRow(ctx, `SELECT state='running' AND started_at > now() - interval '1 hour' FROM ai_knowledge_state WHERE tenant_id=$1`, tid(ctx)).Scan(&running)
	if running {
		return
	}
	items, err := m.knowledgeItems(ctx)
	if err != nil {
		return
	}
	stored := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT source||':'||ref, min(item_hash) FROM ai_knowledge WHERE tenant_id=$1 AND embedder=$2 GROUP BY source, ref`, tid(ctx), embedderName(p))
	if err != nil {
		return
	}
	for rows.Next() {
		var k, h string
		if rows.Scan(&k, &h) == nil {
			stored[k] = h
		}
	}
	rows.Close()
	if len(stored) == 0 {
		return // never indexed: an administrator starts it
	}
	var changed []knowledgeItem
	current := map[string]bool{}
	for _, it := range items {
		k := it.source + ":" + it.ref
		current[k] = true
		if stored[k] != itemHash(it) && len(changed) < knowledgeSyncItems {
			changed = append(changed, it)
		}
	}
	var gone []string
	for k := range stored {
		if !current[k] {
			gone = append(gone, k)
		}
	}
	if len(changed) == 0 && len(gone) == 0 {
		return
	}
	type row struct {
		it    knowledgeItem
		chunk int
		text  string
	}
	var add []row
	room := chunkLimit(ctx)
	if room == maxTenantChunks {
		var n int
		if m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_knowledge WHERE tenant_id=$1`, tid(ctx)).Scan(&n) != nil {
			return
		}
		room -= n
	}
	for _, it := range changed {
		for i, c := range chunks(it.title + "\n\n" + it.body) {
			if len(add) >= room {
				break
			}
			add = append(add, row{it, i, c})
		}
	}
	texts := make([]string, len(add))
	for i, r := range add {
		texts[i] = r.text
	}
	vecs, err := m.embed(ctx, p, texts, llm.EmbedDocument)
	if err != nil || len(vecs) != len(add) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	for _, k := range gone {
		_, _ = tx.Exec(ctx, `DELETE FROM ai_knowledge WHERE tenant_id=$1 AND source||':'||ref=$2`, tid(ctx), k)
	}
	for _, it := range changed {
		_, _ = tx.Exec(ctx, `DELETE FROM ai_knowledge WHERE tenant_id=$1 AND source=$2 AND ref=$3`, tid(ctx), it.source, it.ref)
	}
	for i, r := range add {
		if _, err := tx.Exec(ctx, `INSERT INTO ai_knowledge(tenant_id,source,ref,title,restricted,chunk,body,embedder,vec,item_hash) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			tid(ctx), r.it.source, r.it.ref, clip(r.it.title, 200), r.it.restricted, r.chunk, r.text, embedderName(p), vecs[i], itemHash(r.it)); err != nil {
			return
		}
	}
	if tx.Commit(ctx) == nil {
		m.forgetKnowledgeCache(tid(ctx))
	}
}

const (
	knowledgeSyncItems = 200
	// searchesPerHour bounds Search by Meaning per person.
	searchesPerHour = 120
	// searchSlots bounds searches by meaning running at once.
	searchSlots = 4
)

// knowledgeRow is a passage kept in memory for search.
type knowledgeRow struct {
	source, ref, title, body, hash string
	restricted                     bool
	vec                            []float32
}

// knowledgeCache holds each tenant's passages, read again when the store
// changes (its newest row or count moved) or after five minutes.
type knowledgeCache struct {
	mu   sync.Mutex
	byID map[int64]cachedKnowledge
}

type cachedKnowledge struct {
	stamp string
	at    time.Time
	rows  []knowledgeRow
}

var kcache = &knowledgeCache{byID: map[int64]cachedKnowledge{}}

func (m *Module) forgetKnowledgeCache(tenant int64) {
	kcache.mu.Lock()
	delete(kcache.byID, tenant)
	kcache.mu.Unlock()
}

// knowledgeRows answers the tenant's passages for an embedder.
func (m *Module) knowledgeRows(ctx context.Context, embedder string) ([]knowledgeRow, error) {
	var stamp string
	if err := m.DB.QueryRow(ctx, `SELECT count(*)::text || ':' || COALESCE(max(id)::text,'') || ':' || COALESCE(max(indexed_at)::text,'') FROM ai_knowledge WHERE tenant_id=$1 AND embedder=$2`,
		tid(ctx), embedder).Scan(&stamp); err != nil {
		return nil, err
	}
	t := tid(ctx)
	kcache.mu.Lock()
	c, ok := kcache.byID[t]
	kcache.mu.Unlock()
	if ok && c.stamp == embedder+stamp && time.Since(c.at) < 5*time.Minute {
		return c.rows, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT source,ref,title,restricted,body,vec,item_hash FROM ai_knowledge WHERE tenant_id=$1 AND embedder=$2 LIMIT $3`, t, embedder, maxKnowledgeChunks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []knowledgeRow
	for rows.Next() {
		var r knowledgeRow
		if rows.Scan(&r.source, &r.ref, &r.title, &r.restricted, &r.body, &r.vec, &r.hash) == nil {
			out = append(out, r)
		}
	}
	kcache.mu.Lock()
	for id, c := range kcache.byID {
		if time.Since(c.at) >= 5*time.Minute {
			delete(kcache.byID, id)
		}
	}
	kcache.byID[t] = cachedKnowledge{stamp: embedder + stamp, at: time.Now(), rows: out}
	kcache.mu.Unlock()
	return out, rows.Err()
}

// searchSlot bounds searches by meaning running at once in this Core.
var searchSlot = make(chan struct{}, searchSlots)

// countSearch counts a search by meaning against the person's hourly
// limit, under a lock per person.
func (m *Module) countSearch(ctx context.Context, userID string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return statusError{500, "Could not search"}
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprint("ai_knowledge_searches:", tid(ctx), ":", userID)); err != nil {
		return statusError{500, "Could not search"}
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM ai_knowledge_searches WHERE tenant_id=$1 AND user_id=$2 AND at > now() - interval '1 hour'`, tid(ctx), userID).Scan(&n); err != nil {
		return statusError{500, "Could not search"}
	}
	if n >= searchesPerHour {
		return statusError{429, fmt.Sprintf("You searched by meaning %d times in the last hour, the most allowed; try again later", n)}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ai_knowledge_searches(tenant_id,user_id) VALUES($1,$2)`, tid(ctx), userID); err != nil {
		return statusError{500, "Could not search"}
	}
	_, _ = tx.Exec(ctx, `DELETE FROM ai_knowledge_searches WHERE tenant_id=$1 AND at < now() - interval '1 day'`, tid(ctx))
	if tx.Commit(ctx) != nil {
		return statusError{500, "Could not search"}
	}
	return nil
}

var errSearchBusy = statusError{429, "Search by meaning is busy; try again in a moment"}

// takeSearchSlot waits briefly for a free slot.
func takeSearchSlot(ctx context.Context) (func(), error) {
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case searchSlot <- struct{}{}:
		return func() { <-searchSlot }, nil
	case <-t.C:
		return nil, errSearchBusy
	case <-ctx.Done():
		return nil, errors.New("stopped")
	}
}

// principalFor reads as the person for the Knowledge store.
func knowledgePrincipal(u platform.User) platform.AIPrincipal {
	return platform.AIPrincipal{Kind: "assistant", ID: "knowledge", UserID: u.ID, Client: assistantClient, Tier: "read"}
}

// schemaV8 fingerprints each indexed item, so a passage of an item changed
// since is never used, and counts searches by meaning per person.
const schemaV8 = `ALTER TABLE ai_knowledge ADD COLUMN item_hash text NOT NULL DEFAULT '';
CREATE TABLE ai_knowledge_searches(
 tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ai_knowledge_searches_by ON ai_knowledge_searches(tenant_id, user_id, at);
INSERT INTO module_migrations VALUES('ai',8);`
