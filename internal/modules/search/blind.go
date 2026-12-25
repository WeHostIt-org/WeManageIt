package search

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/search/query"
)

// The blind index (§3.4): sealed text (execution output, scripts) is never
// stored in plaintext. Each document keeps the keyed hashes of its words;
// a search hashes its words the same way, narrows candidates with the GIN
// index and the caller's scope, then opens only those candidates to check
// the real match and cut a snippet.

// blindVersion tells the hashes of one master key from another's: 1 for the
// installation's first.
func (m *Module) blindVersion() int { return m.versionOf(0) }

func (m *Module) versionOf(i int) int {
	if m.Vault == nil {
		return 1
	}
	id := m.Vault.AcceptedIDs()[i]
	if id == m.Vault.FirstID() {
		return 1
	}
	n, _ := strconv.ParseUint(id[:7], 16, 32)
	return int(n) + 2
}

// blindKeys are the keys words may be hashed with, the one to hash with
// first: two while the master key is being replaced.
func (m *Module) blindKeys() [][]byte {
	if m.Vault == nil {
		return [][]byte{[]byte("search-blind")}
	}
	return m.Vault.DeriveAccepted("search-blind-v1")
}

// blindMatch is the condition that a document has all words, under any key.
func (m *Module) blindMatch(b *sqlBuilder, words []string) string {
	parts := []string{}
	for _, key := range m.blindKeys() {
		hashes := make([]int32, len(words))
		for i, w := range words {
			hashes[i] = blindHash(key, w)
		}
		parts = append(parts, "b.tokens @> "+b.arg(hashes))
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// Rekey builds the index again with the master key in charge
// (keyring.Module.Derived); it covers every tenant in one go.
func (m *Module) Rekey(ctx context.Context, dry bool) (int, error) {
	if m.Vault == nil || tenant.Of(ctx) != tenant.Platform {
		return 0, nil
	}
	left := func() (n int, err error) {
		err = m.DB.QueryRow(ctx, `SELECT count(*) FROM search_blind WHERE key_version<>$1`, m.blindVersion()).Scan(&n)
		return n, err
	}
	n, err := left()
	if dry || err != nil {
		return n, err
	}
	for n > 0 && ctx.Err() == nil {
		m.reindexBlind(ctx, false)
		now, err := left()
		if err != nil || now >= n {
			// What is left has no source that can be read any more.
			if err == nil {
				_, err = m.DB.Exec(ctx, `DELETE FROM search_blind WHERE key_version<>$1`, m.blindVersion())
			}
			return 0, err
		}
		n = now
	}
	return n, ctx.Err()
}

// tokens splits text into lower-cased words of 2–64 characters. Letters,
// digits and ._-/:@ stay inside a word, so nginx:1.27, 10.0.0.5 and
// /var/lib are single words; their parts are words too.
func tokens(s string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(w string) {
		if n := len([]rune(w)); n >= 2 && n <= 64 && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-/:@", r)
	}) {
		f = strings.Trim(f, "._-/:@")
		add(f)
		// Parts between :, / and @ (nginx, 1.27), then their parts.
		for _, p := range strings.FieldsFunc(f, func(r rune) bool { return strings.ContainsRune("/:@", r) }) {
			add(p)
			for _, q := range strings.FieldsFunc(p, func(r rune) bool { return strings.ContainsRune("._-", r) }) {
				add(q)
			}
		}
	}
	return out
}

// blindHash is a word's keyed hash, truncated to 4 bytes: collisions are
// removed by the check after opening.
func blindHash(key []byte, word string) int32 {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(word))
	return int32(binary.BigEndian.Uint32(mac.Sum(nil)[:4]))
}

func (m *Module) blindTokens(s string) []int32 {
	words, key := tokens(s), m.blindKeys()[0]
	out := make([]int32, 0, len(words))
	seen := map[int32]bool{}
	for _, w := range words {
		if h := blindHash(key, w); !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// reindexBlind indexes finished executions and sealed workspace content
// not yet in the blind index, and drops entries whose source is gone. full
// re-reads every workspace item (after a rebuild).
func (m *Module) reindexBlind(ctx context.Context, full bool) {
	if m.Vault == nil {
		return
	}
	if hasTable(ctx, m.DB, "jobs") {
		for i := 0; i < 50 && ctx.Err() == nil; i++ {
			n, err := m.blindJobs(ctx)
			if err != nil {
				slog.ErrorContext(ctx, "Search: indexing executions failed", "error", err)
				break
			}
			if n == 0 {
				break
			}
		}
		_, _ = m.DB.Exec(ctx, `DELETE FROM search_blind b WHERE b.type='execution' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=b.id)`)
	}
	m.blindScripts(ctx, full)
}

func (m *Module) blindJobs(ctx context.Context) (int, error) {
	// Each entry is its execution's tenant's (search_blind.tenant_id).
	owner := "1"
	if m.hasTenantColumn(ctx, "jobs") {
		owner = "j.tenant_id"
	}
	rows, err := m.DB.Query(ctx, `SELECT j.id::text,j.output,COALESCE(j.finished_at,j.created_at),`+owner+` FROM jobs j
 WHERE j.state IN ('succeeded','failed','cancelled') AND j.output<>''
 AND NOT EXISTS(SELECT 1 FROM search_blind b WHERE b.type='execution' AND b.id=j.id::text AND b.key_version=$1)
 ORDER BY j.finished_at DESC NULLS LAST LIMIT 200`, m.blindVersion())
	if err != nil {
		return 0, err
	}
	type job struct {
		id, output string
		at         time.Time
		tenant     int64
	}
	var list []job
	for rows.Next() {
		var j job
		if rows.Scan(&j.id, &j.output, &j.at, &j.tenant) == nil {
			list = append(list, j)
		}
	}
	rows.Close()
	for _, j := range list {
		text, err := m.Vault.Open(j.output)
		if err != nil {
			text = ""
		}
		// Executions are read by administrators (GET /api/jobs/history).
		if _, err := m.DB.Exec(ctx, `INSERT INTO search_blind(type,id,key_version,tokens,at,acl_any,min_role,tenant_id) VALUES('execution',$1,$2,$3,$4,'{role/admin}','admin',$5)
 ON CONFLICT(type,id) DO UPDATE SET key_version=$2,tokens=$3,at=$4,tenant_id=$5`, j.id, m.blindVersion(), m.blindTokens(text), j.at, j.tenant); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// sealedItems are the workspace kinds whose content is sealed.
var sealedItems = []struct{ kind, table, column string }{
	{"action", "actions", "script"}, {"flow", "flows", "definition"}, {"app", "apps", "source"},
}

func (m *Module) blindScripts(ctx context.Context, full bool) {
	for _, it := range sealedItems {
		if !hasTable(ctx, m.DB, it.table) {
			continue
		}
		cond := `NOT EXISTS(SELECT 1 FROM search_blind b WHERE b.type=$1 AND b.id=i.id::text AND b.key_version=$2 AND b.at>=i.updated_at)`
		if full {
			cond = "$1::text IS NOT NULL AND $2::int IS NOT NULL"
		}
		owner := "1"
		if m.hasTenantColumn(ctx, it.table) {
			owner = "i.tenant_id"
		}
		rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.`+it.column+`,COALESCE(i.updated_at,now()),`+owner+` FROM `+it.table+` i WHERE `+cond+` LIMIT 2000`, "script:"+it.kind, m.blindVersion())
		if err != nil {
			// Older tables without updated_at are re-read every pass.
			rows, err = m.DB.Query(ctx, `SELECT i.id::text,i.`+it.column+`,now(),`+owner+` FROM `+it.table+` i LIMIT 2000`)
			if err != nil {
				continue
			}
		}
		type item struct {
			id, sealed string
			at         time.Time
			tenant     int64
		}
		var list []item
		for rows.Next() {
			var x item
			if rows.Scan(&x.id, &x.sealed, &x.at, &x.tenant) == nil {
				list = append(list, x)
			}
		}
		rows.Close()
		for _, x := range list {
			text, err := m.Vault.Open(x.sealed)
			if err != nil {
				text = x.sealed
				if strings.HasPrefix(x.sealed, "v1:") || strings.HasPrefix(x.sealed, "v2:") {
					text = ""
				}
			}
			_, _ = m.DB.Exec(ctx, `INSERT INTO search_blind(type,id,key_version,tokens,at,acl_any,min_role,tenant_id) VALUES($1,$2,$3,$4,$5,$6,'viewer',$7)
 ON CONFLICT(type,id) DO UPDATE SET key_version=$3,tokens=$4,at=$5,acl_any=$6,tenant_id=$7`, "script:"+it.kind, x.id, m.blindVersion(), m.blindTokens(text), x.at, []string{"item/" + it.kind + "/" + x.id}, x.tenant)
		}
		_, _ = m.DB.Exec(ctx, `DELETE FROM search_blind b WHERE b.type=$1 AND NOT EXISTS(SELECT 1 FROM `+it.table+` i WHERE i.id::text=b.id)`, "script:"+it.kind)
	}
}

// blindWords are the words a blind search needs, all of them; they must
// be whole words (decision 4).
func blindWords(q TextQuery) ([]string, error) {
	var words []string
	var err error
	query.Walk(q.Node, func(t *query.Term, neg bool) {
		if err != nil {
			return
		}
		switch {
		case t.Field != "" && t.Field != "state" && t.Field != "kind":
			err = query.Errorf(t.At, "Unknown field %s: for executions (fields: state, kind)", t.Field)
		case t.Field != "":
		case t.Op == query.Prefix || t.Op == query.Regex:
			err = query.Errorf(t.At, "Executions and scripts are searched by whole words")
		case neg:
		default:
			words = append(words, tokens(t.Value)...)
		}
	})
	if err == nil && len(words) == 0 {
		err = &Note{Text: "Searching executions needs at least one word."}
	}
	return words, err
}

// verifyText checks the real query against opened text: every word or
// phrase present (case-insensitively), no excluded one.
func verifyText(text string, q TextQuery) bool {
	lower := strings.ToLower(text)
	ok := true
	query.Walk(q.Node, func(t *query.Term, neg bool) {
		if t.Field != "" {
			return
		}
		found := strings.Contains(lower, strings.ToLower(t.Value))
		if found == neg {
			ok = false
		}
	})
	return ok
}

// snippet is the first line holding a word.
func snippetOf(text string, words []string) (string, int) {
	for i, line := range strings.Split(text, "\n") {
		lower := strings.ToLower(line)
		for _, w := range words {
			if w != "" && strings.Contains(lower, strings.ToLower(w)) {
				return truncate(strings.TrimSpace(line), 300), i + 1
			}
		}
	}
	return "", 0
}

func (m *Module) executionSource() *TextSource {
	return &TextSource{Name: "executions", Label: "Execution output",
		Fields: []Field{{Name: "state", Kind: "enum"}, {Name: "kind", Kind: "keyword"}},
		Allowed: func(r *http.Request, s *Scope) bool {
			return workspaces.Caller(r.Context()).Role == "admin" && hasTable(r.Context(), m.DB, "jobs")
		},
		Search: func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error) {
			words, err := blindWords(q)
			if err != nil {
				return nil, err
			}
			b := &sqlBuilder{}
			cond, args := s.predicateBlind(1)
			b.args = args
			filters := ""
			query.Walk(q.Node, func(t *query.Term, neg bool) {
				if t.Field == "state" && !neg {
					filters += " AND j.state=" + b.arg(t.Value)
				}
				if t.Field == "kind" && !neg {
					filters += " AND j.kind=" + b.arg(t.Value)
				}
			})
			rows, err := m.read.Query(ctx, `SELECT b.id,b.at,j.output,j.label,j.state,j.kind FROM search_blind b JOIN jobs j ON j.id::text=b.id
 WHERE b.type='execution' AND `+m.blindMatch(b, words)+` AND `+cond+filters+` AND b.at>=`+b.arg(q.From)+` AND b.at<=`+b.arg(q.To)+` AND `+after(b, "b.at", "b.id", q.After)+
				` ORDER BY b.at DESC,b.id DESC LIMIT 200`, b.args...)
			if err != nil {
				return nil, err
			}
			type cand struct {
				id, sealed, label, state, kind string
				at                             time.Time
			}
			var cands []cand
			for rows.Next() {
				var c cand
				if rows.Scan(&c.id, &c.at, &c.sealed, &c.label, &c.state, &c.kind) == nil {
					cands = append(cands, c)
				}
			}
			rows.Close()
			var out []TextItem
			for _, c := range cands {
				if len(out) >= q.Limit {
					break
				}
				// Opened only after the scope let the candidate through.
				text, err := m.Vault.Open(c.sealed)
				if err != nil || !verifyText(text, q) {
					continue
				}
				line, n := snippetOf(text, q.Words)
				level := ""
				if c.state == "failed" {
					level = "error"
				}
				out = append(out, TextItem{Source: "executions", ID: c.id, At: c.at, Title: c.label, Line: line, Level: level,
					Fields: map[string]string{"state": c.state, "kind": c.kind, "line": strconv.Itoa(n)}})
			}
			return out, nil
		},
	}
}

// predicateBlind is the scope predicate over search_blind (alias b).
func (s *Scope) predicateBlind(next int) (string, []any) {
	return s.predicate("b", next)
}

// scriptSource searches the sealed content of Actions, Flows and apps the
// caller can read (in:scripts).
func (m *Module) scriptSource() *TextSource {
	return &TextSource{Name: "scripts", Label: "Scripts and definitions",
		Fields: []Field{{Name: "kind", Kind: "enum"}},
		Search: func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error) {
			words, err := blindWords(TextQuery{Node: query.Without(q.Node, "kind")})
			if err != nil {
				return nil, err
			}
			kinds := query.Fields(q.Node, "kind")
			var out []TextItem
			for _, it := range sealedItems {
				if len(kinds) > 0 && !contains(kinds, it.kind) || !hasTable(ctx, m.DB, it.table) {
					continue
				}
				b := &sqlBuilder{}
				cond, args := s.predicateBlind(1)
				b.args = args
				rows, err := m.read.Query(ctx, `SELECT b.id,b.at,i.`+it.column+`,i.name FROM search_blind b JOIN `+it.table+` i ON i.id::text=b.id
 WHERE b.type=`+b.arg("script:"+it.kind)+` AND `+m.blindMatch(b, words)+` AND `+cond+` AND `+after(b, "b.at", "b.id", q.After)+` ORDER BY b.at DESC,b.id DESC LIMIT 100`, b.args...)
				if err != nil {
					return nil, err
				}
				type cand struct {
					id, sealed, name string
					at               time.Time
				}
				var cands []cand
				for rows.Next() {
					var c cand
					if rows.Scan(&c.id, &c.at, &c.sealed, &c.name) == nil {
						cands = append(cands, c)
					}
				}
				rows.Close()
				for _, c := range cands {
					text, err := m.Vault.Open(c.sealed)
					if err != nil || !verifyText(text, TextQuery{Node: query.Without(q.Node, "kind")}) {
						continue
					}
					line, n := snippetOf(text, q.Words)
					out = append(out, TextItem{Source: "scripts", ID: it.kind + "/" + c.id, At: c.at, Title: c.name, Line: line,
						Fields: map[string]string{"kind": it.kind, "id": c.id, "line": strconv.Itoa(n)}})
				}
			}
			if len(out) > q.Limit {
				out = out[:q.Limit]
			}
			return out, nil
		},
	}
}
