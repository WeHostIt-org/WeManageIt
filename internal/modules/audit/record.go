package audit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Requests are recorded in two places. Outer wraps the whole application:
// it sees every response, so it records refused sign-ins and requests
// (401 and 403) that nothing else recorded. Inner runs after
// authentication, so it knows who is calling: before an API operation that
// changes anything runs, it writes an entry with outcome "started", and the
// operation is refused if that entry cannot be written. When the response
// is complete the entry gets its outcome. Entries a restart cut off become
// "interrupted". Reads of sensitive data are recorded the same way.

type state struct {
	mu   sync.Mutex
	user platform.User
	id   int64
}

type stateKey struct{}

// Outer records responses refused before or after authentication.
func (m *Module) Outer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/auth/") && !strings.HasPrefix(r.URL.Path, "/scim/") {
			next.ServeHTTP(w, r)
			return
		}
		s := &state{}
		ctx, recorded := platform.TrackAudit(context.WithValue(r.Context(), stateKey{}, s))
		rec := &recorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(ctx))
		s.mu.Lock()
		id, u := s.id, s.user
		s.mu.Unlock()
		status := rec.code()
		if id != 0 {
			m.finish(id, status, rec)
			return
		}
		if (status == 401 || status == 403) && !recorded() {
			m.denied(r, u, status, rec.message())
		}
	})
}

// Inner records API operations by the authenticated user.
func (m *Module) Inner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A demo's database is read-only: it holds invented data, visitors
		// have no account, and only reads reach this far (internal/demo).
		if platform.DatabaseReadOnly(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		s, _ := r.Context().Value(stateKey{}).(*state)
		u := platform.CurrentUser(r)
		if s != nil {
			s.mu.Lock()
			s.user = u
			s.mu.Unlock()
		}
		category := m.classify(r)
		if s == nil || category == "" {
			next.ServeHTTP(w, r)
			return
		}
		details := map[string]any{}
		template, title := m.operation(r.Method, r.URL.Path)
		if template != "" {
			details["route"] = r.Method + " " + template
			details["operation"] = title
		}
		// A change made for the person by automation, such as a command
		// from chat, says which one.
		if via := platform.Automation(r.Context()); via != "" {
			details["via"] = via
		}
		if len(r.URL.RawQuery) > 0 {
			query := map[string]any{}
			for k, v := range r.URL.Query() {
				query[k] = strings.Join(v, ",")
			}
			if m.QueryFilter != nil {
				m.QueryFilter(r.Context(), r.URL.Path, query)
			}
			details["query"] = query
		}
		if unrecorded[r.Method+" "+template] {
			details["body"] = "(not recorded: may carry secret values)"
		} else if body, ok := captureBody(r); ok {
			// Write-only fields the operation declared are redacted
			// whatever their names; the rest by name when stored.
			details["body"] = platform.RedactRequest(r, r.Method+" "+template, body)
		}
		// A request raised by a permission or right says which one, and
		// the caller's own role.
		if d, ok := platform.DelegationFrom(r.Context()); ok {
			details["delegation"] = map[string]string{"grant": d.Grant, "ownRole": d.Role}
		}
		if id, ok := tenant.From(r.Context()); ok && id != tenant.Platform {
			details["tenant"] = int64(id)
		}
		action := "api.request"
		if category == "access" {
			action = "api.access"
		}
		id, err := m.start(r, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: r.Method + " " + r.URL.Path, Outcome: "started", Category: category, Address: platform.ClientAddress(r), Details: details})
		if err != nil {
			platform.Error(w, 503, "The audit trail is unavailable, so the operation was not started")
			return
		}
		s.mu.Lock()
		s.id = id
		s.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

// sensitiveRead matches reads recorded as access: logs, inspections,
// sources and definitions, file contents, downloads, exports and secret
// reveals.
var sensitiveRead = regexp.MustCompile(`/(logs|inspect|source|definition|snapshot|content|download|export|reveal|attach|processes|recovery-material)(/|$)`)

// classify says how a request is recorded: request (it may change
// something), access (it reads sensitive data or opens a stream) or not
// at all.
func (m *Module) classify(r *http.Request) string {
	if unaudited[r.Method+" "+r.URL.Path] {
		return ""
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return "request"
	}
	if r.Method != http.MethodGet {
		return ""
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && !sensitiveRead.MatchString(r.URL.Path) {
		return ""
	}
	var reads bool
	if err := m.DB.QueryRow(r.Context(), `SELECT record_reads FROM audit_settings`).Scan(&reads); err != nil || reads {
		return "access"
	}
	return ""
}

func (m *Module) operation(method, path string) (string, string) {
	for _, op := range m.ops() {
		if op.Method == method && templateMatch(op.Path, path) {
			return op.Path, op.Title
		}
	}
	return "", ""
}

func templateMatch(template, path string) bool {
	if template == path {
		return true
	}
	t, p := strings.Split(strings.Trim(template, "/"), "/"), strings.Split(strings.Trim(path, "/"), "/")
	if len(t) != len(p) {
		return false
	}
	for i := range t {
		if !(strings.HasPrefix(t[i], "{") && strings.HasSuffix(t[i], "}")) && t[i] != p[i] {
			return false
		}
	}
	return true
}

// unrecorded are operations whose bodies carry values that must not be
// stored even redacted, because their keys are the person's own names:
// Kubernetes Secret data and manifests that may contain Secrets, and bills. Their
// handlers record what changed without the values.
var unrecorded = map[string]bool{
	"POST /api/environments/{id}/kubernetes/apply":                           true,
	"POST /api/environments/{id}/kubernetes/namespaces/{ns}/secrets":         true,
	"PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}": true,
	// A provider's bill, line by line, is not a change to record; the
	// handler notes its month and size.
	"POST /api/cloud/invoices": true,
}

// unaudited are operations that are not recorded at all, because they are
// not something a person did to WeManageIt. Error reports from the web app
// and WeManageIt Desktop arrive whenever a page crashes; they go to Core's
// log, with the person and request ID, instead of the audit trail. A
// refused report (401 or 403) is still recorded by Outer.
var unaudited = map[string]bool{
	"POST /api/client-errors": true,
}

// captureBody reads a JSON body of up to 64 KiB for the record and puts it
// back for the handler. Larger and non-JSON bodies are not recorded.
func captureBody(r *http.Request) (any, bool) {
	if r.Body == nil || r.Body == http.NoBody || !strings.Contains(r.Header.Get("Content-Type"), "json") && r.Header.Get("Content-Type") != "" {
		return nil, false
	}
	const limit = 64 << 10
	buf, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(buf), r.Body), r.Body}
	if err != nil || len(buf) == 0 {
		return nil, false
	}
	if len(buf) > limit {
		return "(larger than 64 KiB; not recorded)", true
	}
	var v any
	if json.Unmarshal(buf, &v) != nil {
		return nil, false
	}
	return v, true
}

// startBudget is how long a request waits for its started entry. It used
// to be 5 seconds for one attempt, which a busy database (every pooled
// connection in use, a server slow to open a connection or to commit)
// overran, so operations were refused although the trail worked. The
// operation is still refused when the entry is not written in time or the
// database refuses it.
var startBudget = 30 * time.Second

func (m *Module) start(r *http.Request, e platform.AuditEntry) (int64, error) {
	// Every API call is recorded in the platform's trail, as Outer's
	// entries are, whichever tenant the request acts in: a request inside a
	// tenant names it in its details, and its database work may be confined
	// to that tenant (docs/TENANCY.md), which this entry is not.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(tenant.With(r.Context(), tenant.Platform)), startBudget)
	defer cancel()
	b, err := json.Marshal(platform.Redact(e.Details))
	if err != nil {
		return 0, err
	}
	began := time.Now()
	id, err := retryTransient(ctx, func(ctx context.Context) (int64, error) {
		var id int64
		err := m.DB.QueryRow(ctx, `INSERT INTO audit(actor,actor_id,action,resource,outcome,category,address,details) VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb) RETURNING id`,
			e.Actor, e.ActorID, e.Action, keepShort(e.Resource, 500), e.Outcome, e.Category, e.Address, string(b)).Scan(&id)
		return id, err
	})
	if err != nil {
		s := m.DB.Stat()
		slog.ErrorContext(r.Context(), "Audit: the started entry could not be written, so the operation was refused",
			"error", err, "waited", time.Since(began).Round(time.Millisecond), "pool_in_use", s.AcquiredConns(), "pool_max", s.MaxConns())
	}
	return id, err
}

// retryTransient runs write until it succeeds, fails for good or ctx ends.
// It tries again only after errors that leave nothing written: a
// connection that could not be opened or failed before the statement was
// sent, a server out of connection slots or starting up, and a statement
// rolled back by a serialization failure or deadlock.
func retryTransient(ctx context.Context, write func(context.Context) (int64, error)) (int64, error) {
	wait := 100 * time.Millisecond
	for {
		id, err := write(ctx)
		if err == nil || !transient(err) || ctx.Err() != nil {
			return id, err
		}
		select {
		case <-ctx.Done():
			return 0, err
		case <-time.After(wait):
		}
		wait = min(2*wait, 2*time.Second)
	}
}

func transient(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "53300", "57P03", "40001", "40P01":
			return true
		}
		return false
	}
	return pgconn.SafeToRetry(err)
}

// outcomeOf names a response status.
func outcomeOf(status int) string {
	switch {
	case status == 202:
		return "accepted"
	case status < 400:
		return "success"
	case status == 401 || status == 403:
		return "denied"
	case status < 500:
		return "rejected"
	}
	return "failed"
}

func (m *Module) finish(id int64, status int, rec *recorder) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	patch := map[string]any{"status": status}
	if msg := rec.message(); msg != "" {
		patch["error"] = msg
	}
	b, _ := json.Marshal(patch)
	_, _ = m.DB.Exec(ctx, `UPDATE audit SET outcome=$2,details=COALESCE(details,'{}'::jsonb)||$3::jsonb WHERE id=$1 AND outcome='started'`, id, outcomeOf(status), string(b))
	m.nudge()
}

// denied records a refused request, at most 20 a minute for each address
// and kind; the next entry after a quiet minute counts the ones skipped.
func (m *Module) denied(r *http.Request, u platform.User, status int, msg string) {
	category, action := "authorization", "access.denied"
	if status == 401 {
		category, action = "authentication", "auth.failed"
	}
	address := platform.ClientAddress(r)
	skipped, ok := m.limits.allow(address+"|"+category, time.Now())
	if !ok {
		return
	}
	actor := u.Username
	if actor == "" {
		actor = "anonymous"
	}
	details := map[string]any{"status": status, "method": r.Method, "path": r.URL.Path}
	if msg != "" {
		details["error"] = msg
	}
	if skipped > 0 {
		details["skipped"] = skipped
	}
	if ua := r.UserAgent(); ua != "" {
		details["userAgent"] = keepShort(ua, 200)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, ActorID: u.ID, Action: action, Resource: keepShort(r.Method+" "+r.URL.Path, 500), Outcome: "denied", Category: category, Address: address, Details: details})
	m.nudge()
}

// limiter allows a burst of entries per key per minute.
type limiter struct {
	mu   sync.Mutex
	keys map[string]*window
}

type window struct {
	start   time.Time
	count   int
	skipped int
}

func (l *limiter) allow(key string, now time.Time) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.keys == nil {
		l.keys = map[string]*window{}
	}
	if len(l.keys) > 10000 {
		for k, w := range l.keys {
			if now.Sub(w.start) > time.Minute {
				delete(l.keys, k)
			}
		}
	}
	w := l.keys[key]
	if w == nil || now.Sub(w.start) > time.Minute {
		skipped := 0
		if w != nil {
			skipped = w.skipped
		}
		l.keys[key] = &window{start: now, count: 1}
		return skipped, true
	}
	if w.count >= 20 {
		w.skipped++
		return 0, false
	}
	w.count++
	return 0, true
}

// recorder captures the status and the start of an error body.
type recorder struct {
	http.ResponseWriter
	status   int
	hijacked bool
	body     []byte
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	if r.status >= 400 && len(r.body) < 512 {
		r.body = append(r.body, b[:min(len(b), 512-len(r.body))]...)
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijacking is not supported")
	}
	r.hijacked = true
	return h.Hijack()
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) code() int {
	switch {
	case r.hijacked && r.status == 0:
		return 101
	case r.status == 0:
		return 200
	}
	return r.status
}

// message is the error of a JSON error response.
func (r *recorder) message() string {
	var e struct {
		Error string `json:"error"`
	}
	if r.status < 400 || json.Unmarshal(r.body, &e) != nil {
		return ""
	}
	return keepShort(e.Error, 300)
}
