package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// mutation is an API route that changes an item.
type mutation struct {
	method string
	path   *regexp.Regexp
	kind   string
	// record keeps a version afterwards (deletions and drafts do not).
	record bool
}

const uuid = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

var mutations = func() []mutation {
	var out []mutation
	for _, k := range Kinds {
		base := regexp.QuoteMeta(k.api)
		out = append(out,
			mutation{"POST", regexp.MustCompile(`^` + base + `$`), k.name, true},
			// Item IDs are UUIDs, so settings routes such as
			// /api/actions/isolation are not taken for items.
			mutation{"PUT", regexp.MustCompile(`^` + base + `/(` + uuid + `)$`), k.name, true},
			mutation{"DELETE", regexp.MustCompile(`^` + base + `/(` + uuid + `)$`), k.name, false})
	}
	return append(out,
		mutation{"POST", regexp.MustCompile(`^/api/actions/([^/]+)/deploy$`), "action", true},
		mutation{"POST", regexp.MustCompile(`^/api/apps/([^/]+)/deploy$`), "app", false},
		mutation{"POST", regexp.MustCompile(`^/api/workspaces/([^/]+)/items/([a-z]+)/([^/]+)/move$`), "move", false},
		// Restoring from the trash, or emptying it, changes the workspace.
		mutation{"POST", regexp.MustCompile(`^/api/workspaces/([^/]+)/trash/([^/]+)/restore$`), "trash", false},
		mutation{"DELETE", regexp.MustCompile(`^/api/workspaces/([^/]+)/trash/([^/]+)$`), "trash", false},
		mutation{"PUT", regexp.MustCompile(`^/api/stack-values/([^/]+)$`), "variable", true})
}()

// recorder captures a handler's status and body.
type recorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	if r.body.Len() < 1<<20 {
		r.body.Write(b)
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Guard wraps the private API: changes to items of protected workspaces
// are refused unless they come from a promotion or a bypass user, the
// workspace's publication rules apply, and every deployment keeps a
// version, starts its CI tests and is committed to Git when configured.
func (m *Module) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var mu *mutation
		var groups []string
		for i := range mutations {
			if mutations[i].method == r.Method {
				if g := mutations[i].path.FindStringSubmatch(r.URL.Path); g != nil {
					mu, groups = &mutations[i], g
					break
				}
			}
		}
		// What a tenant writes is in no workspace: none of this applies.
		if mu == nil || tenant.Of(r.Context()) != tenant.Platform {
			next.ServeHTTP(w, r)
			return
		}
		var body []byte
		if r.Body != nil && (r.Method == "POST" || r.Method == "PUT") {
			body, _ = io.ReadAll(io.LimitReader(r.Body, 64<<20))
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		id := ""
		if len(groups) > 1 {
			id = groups[len(groups)-1]
		}
		kind := mu.kind
		if kind == "move" {
			kind = groups[2]
		}
		if kind == "trash" {
			if !m.allowed(w, r, groups[1], kind, nil) {
				return
			}
		} else if kind != "variable" {
			ws := m.workspaceOf(r.Context(), kind, id, body)
			if mu.kind == "move" {
				// Moving an item out changes its workspace; moving one in
				// changes the target's.
				var in struct{ WorkspaceID string }
				_ = json.Unmarshal(body, &in)
				if !m.allowed(w, r, groups[1], kind, nil) || !m.allowed(w, r, in.WorkspaceID, kind, nil) {
					return
				}
			} else if ws != "" && !m.allowed(w, r, ws, kind, body) {
				return
			}
		}
		rec := &recorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if !mu.record || rec.status < 200 || rec.status >= 300 {
			return
		}
		if id == "" {
			var out struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(rec.body.Bytes(), &out)
			id = out.ID
		}
		if id == "" {
			return
		}
		message := r.Header.Get("X-WMI-Message")
		if v, ok := r.Context().Value(messageKey{}).(string); ok && v != "" {
			message = v
		}
		if kind == "action" {
			var in struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(body, &in) == nil && in.Message != "" && message == "" {
				message = in.Message
			}
		}
		u := platform.CurrentUser(r)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		v, err := m.record(ctx, u, kind, id, message)
		if err != nil {
			slog.ErrorContext(ctx, "Could not keep a version", "kind", kind, "id", id, "request_id", platform.RequestID(r.Context()), "error", err)
			return
		}
		if v != nil && v.workspace != "" {
			m.deployed(ctx, u, v, isFromGit(r.Context()))
		}
	})
}

// workspaceOf finds the workspace a request changes.
func (m *Module) workspaceOf(ctx context.Context, kind, id string, body []byte) string {
	k, ok := kindOf(kind)
	if !ok {
		return ""
	}
	var ws string
	if id != "" {
		_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM `+k.table+` WHERE id::text=$1`, id).Scan(&ws)
		return ws
	}
	var in struct {
		WorkspaceID string `json:"workspaceId"`
		ActionID    string `json:"actionId"`
		FlowID      string `json:"flowId"`
	}
	_ = json.Unmarshal(body, &in)
	switch {
	case in.WorkspaceID != "":
		return in.WorkspaceID
	case kind == "schedule" && in.ActionID != "":
		_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM actions WHERE id::text=$1`, in.ActionID).Scan(&ws)
	case kind == "schedule" && in.FlowID != "":
		_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM flows WHERE id::text=$1`, in.FlowID).Scan(&ws)
	}
	if ws == "" && kind != "schedule" {
		ws = "00000000-0000-4000-8000-000000000001"
	}
	return ws
}

// allowed applies a workspace's protection and publication rules.
func (m *Module) allowed(w http.ResponseWriter, r *http.Request, ws, kind string, body []byte) bool {
	rules, err := m.rules(r.Context(), ws)
	if err != nil {
		return true
	}
	u := platform.CurrentUser(r)
	bypass := m.bypasses(r.Context(), rules, u)
	if kind == "app" && rules.RestrictPublicApps && !bypass {
		var in struct {
			Access string `json:"access"`
		}
		if json.Unmarshal(body, &in) == nil && (in.Access == "anonymous" || in.Access == "guests") {
			platform.Error(w, 403, "This workspace does not allow apps open to anyone or to guests")
			return false
		}
	}
	if !rules.Protected || isTrusted(r.Context()) {
		return true
	}
	if !bypass {
		msg := "This workspace is protected: change it in development and promote"
		if rules.PromotesFrom != "" {
			msg = "This workspace is protected: change it in " + rules.PromotesFrom + " and promote"
		}
		platform.Error(w, 403, msg)
		return false
	}
	platform.Audit(m.DB, r, "delivery.protection.bypass", kind+" in "+ws, r.Method+" "+r.URL.Path)
	return true
}

// bypasses says whether someone may skip a workspace's protection: they are
// named, or in a named workspace group.
func (m *Module) bypasses(ctx context.Context, rules Rules, u platform.User) bool {
	for _, name := range rules.BypassUsers {
		if strings.EqualFold(name, u.Username) {
			return true
		}
	}
	if len(rules.BypassGroups) == 0 {
		return false
	}
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_groups g
 WHERE g.workspace_id::text=$1 AND lower(g.name)=ANY($2) AND $3::uuid=ANY(g.members))`, rules.WorkspaceID, lowered(rules.BypassGroups), u.ID).Scan(&ok)
	return ok
}

func lowered(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = strings.ToLower(s)
	}
	return out
}

// deployed follows a new version: CI tests start, and Git gets a commit.
func (m *Module) deployed(ctx context.Context, u platform.User, v *recorded, fromSync bool) {
	m.startTests(ctx, u, v)
	if rules, err := m.rules(ctx, v.workspace); err == nil && rules.Git.Push && !fromSync {
		m.schedulePush(v.workspace)
	}
}
