package flows

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// Waits longer than a minute suspend a graph run: its Wait node records
// when it is due in flow_waits, and the resume loop (RunResumes) starts
// the run again once nothing it waits for is still pending. A webhook
// wait is over when the run's resume URL is called, or when it times
// out.

const schemaWaits = `
CREATE TABLE IF NOT EXISTS flow_waits (
 job_id uuid NOT NULL REFERENCES flow_runs(job_id) ON DELETE CASCADE, path text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('timer','webhook')), resume_at timestamptz NOT NULL,
 state text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting','resumed','due')),
 payload jsonb, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (job_id, path)
);
CREATE INDEX IF NOT EXISTS flow_waits_waiting ON flow_waits(resume_at) WHERE state='waiting';
`

// waitKey is a Wait node's key in flow_waits: its path, and its pass
// inside a loop.
func (c *NodeCall) waitKey() string {
	r := c.r
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if rec := r.store.recs[c.Path]; rec != nil && rec.RunIndex > 0 {
		return c.Path + "#" + strconv.Itoa(rec.RunIndex)
	}
	return c.Path
}

// hasWait says the node already suspended the run once.
func (r *graphRun) hasWait(ctx context.Context, c *NodeCall) bool {
	var one int
	return r.m.DB.QueryRow(ctx, `SELECT 1 FROM flow_waits WHERE job_id::text=$1 AND path=$2`, r.id, c.waitKey()).Scan(&one) == nil
}

// timedWait records a wait until due, or reads how it ended: nil error
// once it is over (with what a resume call sent), errSuspended while it
// is not.
func (r *graphRun) timedWait(ctx context.Context, c *NodeCall, kind string, due time.Time) (any, error) {
	key := c.waitKey()
	var state string
	var at time.Time
	var payload []byte
	err := r.m.DB.QueryRow(ctx, `SELECT state,resume_at,payload FROM flow_waits WHERE job_id::text=$1 AND path=$2`, r.id, key).Scan(&state, &at, &payload)
	if err != nil {
		if _, err = r.m.DB.Exec(ctx, `INSERT INTO flow_waits(job_id,path,kind,resume_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, r.id, key, kind, due); err != nil {
			return nil, err
		}
		if kind == "webhook" {
			r.note(c.Path, "waiting for its resume URL until "+due.UTC().Format(time.RFC3339))
			r.logf("%s: waiting for a call to the resume URL.", c.Node.Name)
		} else {
			r.note(c.Path, "waiting until "+due.UTC().Format(time.RFC3339))
			r.logf("%s: waiting until %s; the run resumes then.", c.Node.Name, due.UTC().Format(time.RFC3339))
		}
		return nil, errSuspended
	}
	switch {
	case state == "resumed":
		var v any
		_ = json.Unmarshal(payload, &v)
		r.note(c.Path, "resumed by a call")
		return v, nil
	case !time.Now().Before(at):
		_, _ = r.m.DB.Exec(ctx, `UPDATE flow_waits SET state='due' WHERE job_id::text=$1 AND path=$2 AND state='waiting'`, r.id, key)
		if kind == "webhook" {
			r.note(c.Path, "timed out without a call")
		} else {
			r.note(c.Path, "waited until "+at.UTC().Format(time.RFC3339))
		}
		return nil, nil
	}
	return nil, errSuspended
}

// waitsPending counts a run's waits that are not over yet.
func (m *Module) waitsPending(ctx context.Context, job string) (int, error) {
	var n int
	err := m.DB.QueryRow(ctx, `SELECT count(*) FROM flow_waits WHERE job_id::text=$1 AND state='waiting' AND resume_at>now()`, job).Scan(&n)
	return n, err
}

// resumeToken is the run's resume URL token.
func resumeToken(secret, job string) string { return approvals.Token(secret, "resume:"+job) }

// prepareResume gives the run its resume URL, $execution.resumeUrl.
func (r *graphRun) prepareResume(ctx context.Context, base, secret string) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	r.store.resumeURL = base + "/hooks/flow-runs/" + url.PathEscape(r.id) + "/resume?token=" + resumeToken(secret, r.id)
}

// RegisterPublic serves what other systems call without a session: the
// resume URL of runs that wait for it.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/flow-runs/{job}/resume", m.resumeHook)
	mux.HandleFunc("POST /hooks/plugin-nodes/{flow}/{node}", m.pluginHook)
	mux.HandleFunc("GET /hooks/flow-runs/{job}/resume", m.resumeHook)
	mux.HandleFunc("POST /hooks/agent-models/v1/{call...}", m.agentModels)
	mux.HandleFunc("GET /hooks/agent-models/v1/{call...}", m.agentModels)
}

// maxResumeBody is the most a resume call may send.
const maxResumeBody = 1 << 20

// resumeHook ends a run's webhook waits with the request: its query,
// headers (without credentials) and body.
func (m *Module) resumeHook(w http.ResponseWriter, r *http.Request) {
	job := r.PathValue("job")
	token := r.URL.Query().Get("token")
	if m.Approvals == nil || token == "" || len(job) > 64 {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT secret FROM approval_secrets WHERE kind='flow' AND run_id=$1`, job).Scan(&sealed) != nil {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil || !hmac.Equal([]byte(resumeToken(secret, job)), []byte(token)) {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxResumeBody+1))
	if err != nil || len(body) > maxResumeBody {
		platform.Error(w, http.StatusRequestEntityTooLarge, "Send at most 1 MiB")
		return
	}
	payload := map[string]any{"method": r.Method, "query": queryOf(r.URL.Query()), "headers": headersOf(r.Header), "body": bodyOf(body, r.Header.Get("Content-Type"))}
	raw, _ := json.Marshal(payload)
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_waits SET state='resumed',payload=$2 WHERE job_id::text=$1 AND kind='webhook' AND state='waiting' AND resume_at>now()`, job, raw)
	if err != nil {
		platform.Error(w, http.StatusInternalServerError, "Could not resume the run")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, http.StatusConflict, "The run is not waiting for a call")
		return
	}
	platform.JSON(w, http.StatusOK, map[string]any{"resumed": true})
}

// secretHeaders are headers that carry credentials; items never get them.
var secretHeaders = map[string]bool{"authorization": true, "cookie": true, "proxy-authorization": true, "x-api-key": true, "x-auth-token": true}

// headersOf lists request headers by lower-case name, credentials masked.
func headersOf(h http.Header) map[string]any {
	out := map[string]any{}
	for k, v := range h {
		name := strings.ToLower(k)
		if secretHeaders[name] {
			out[name] = "********"
			continue
		}
		out[name] = strings.Join(v, ", ")
	}
	return out
}

func queryOf(q url.Values) map[string]any {
	out := map[string]any{}
	for k, v := range q {
		if k == "token" {
			continue
		}
		if len(v) == 1 {
			out[k] = v[0]
		} else {
			list := make([]any, len(v))
			for i, s := range v {
				list[i] = s
			}
			out[k] = list
		}
	}
	return out
}

// bodyOf reads a request body: JSON, a form, or text.
func bodyOf(b []byte, contentType string) any {
	if len(b) == 0 {
		return nil
	}
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "json"):
		var v any
		if json.Unmarshal(b, &v) == nil {
			return v
		}
	case strings.Contains(ct, "x-www-form-urlencoded"):
		if q, err := url.ParseQuery(string(b)); err == nil {
			return queryOf(q)
		}
	}
	return string(b)
}

// resumeURL is the run's resume URL; empty without Approvals.
func (r *graphRun) resumeURL() string {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	return r.store.resumeURL
}
