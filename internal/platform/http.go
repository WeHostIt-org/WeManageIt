package platform

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/platform/timing"
)

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}
type userKey struct{}

func WithUser(ctx context.Context, u User) context.Context {
	// Server-Timing names what a request waited for only to someone signed
	// in.
	timing.Of(ctx).ShowDetail()
	return context.WithValue(ctx, userKey{}, u)
}
func CurrentUser(r *http.Request) User { return ContextUser(r.Context()) }

// ContextUser is the user WithUser put in ctx, or a zero User.
func ContextUser(ctx context.Context) User { u, _ := ctx.Value(userKey{}).(User); return u }
func ID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	s := hex.EncodeToString(b)
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ErrorBody is an error response: the message, and the request's ID when
// the request has one (see RequestIDHeader), to quote when reporting it.
type ErrorBody struct {
	Error     string `json:"error"`
	RequestID string `json:"request_id,omitempty"`
}

// Error answers status with message. The request ID comes from the
// response's X-Request-ID header, which server.Requests sets on every
// request before any handler runs.
func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, ErrorBody{Error: message, RequestID: w.Header().Get(RequestIDHeader)})
}

// Decode reads a request's JSON body of at most 2 MiB into v, or answers 400.
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return DecodeLimit(w, r, v, 2<<20)
}

// DecodeLimit is Decode for the few requests that carry a whole document.
func DecodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	buf, err := io.ReadAll(r.Body)
	if err != nil {
		Error(w, 400, "Invalid request body")
		return false
	}
	// encoding/json matches keys case-insensitively and the last one wins,
	// so {"environmentId":"A","EnvironmentId":"B"} would be checked for A
	// and act on B. A body may name each field once.
	if DuplicateKeys(buf) {
		Error(w, 400, "Request body names a field more than once")
		return false
	}
	d := json.NewDecoder(bytes.NewReader(buf))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		Error(w, 400, "Invalid request body")
		return false
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		Error(w, 400, "Expected one JSON object")
		return false
	}
	return true
}

// FoldKey is a JSON object key in a form where two keys are equal exactly
// when encoding/json would match them to the same field (bytes.EqualFold).
func FoldKey(k string) string {
	var b strings.Builder
	for _, c := range k {
		low := c
		for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
			low = min(low, f)
		}
		b.WriteRune(low)
	}
	return b.String()
}

// DuplicateKeys reports whether any JSON object in data, at any depth,
// names two keys that are equal under FoldKey. Invalid JSON reports false,
// for the decoder that follows to refuse.
func DuplicateKeys(data []byte) bool {
	type frame struct {
		keys      map[string]bool
		expectKey bool
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	stack := []*frame{}
	// value marks the end of a value inside the enclosing object.
	value := func() {
		if n := len(stack); n > 0 && stack[n-1].keys != nil {
			stack[n-1].expectKey = true
		}
	}
	for {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				value()
				stack = append(stack, &frame{keys: map[string]bool{}, expectKey: true})
			case '[':
				value()
				stack = append(stack, &frame{})
			default:
				stack = stack[:len(stack)-1]
			}
		case string:
			if n := len(stack); n > 0 && stack[n-1].keys != nil && stack[n-1].expectKey {
				k := FoldKey(t)
				if stack[n-1].keys[k] {
					return true
				}
				stack[n-1].keys[k], stack[n-1].expectKey = true, false
				continue
			}
			value()
		default:
			value()
		}
	}
}

func RequireRole(w http.ResponseWriter, r *http.Request, roles ...string) bool {
	for _, role := range roles {
		if CurrentUser(r).Role == role {
			return true
		}
	}
	Error(w, 403, "You do not have permission for this operation")
	return false
}

// RequirePlatformAdmin admits an administrator acting in the platform
// tenant, and nobody acting in, or belonging only to, another tenant: for
// what belongs to the whole installation. Tenants are already kept to the
// routes opened to them (tenancy.OpenRoutes); this holds without that gate.
func RequirePlatformAdmin(w http.ResponseWriter, r *http.Request, refusal string) bool {
	if CurrentUser(r).Role == "admin" && tenant.Of(r.Context()) == tenant.Platform && tenant.Staff(r.Context()) {
		return true
	}
	Error(w, 403, refusal)
	return false
}

// Audit records an event after the fact. Prefer AuditTx inside the
// transaction that makes a change, so the change and its record commit
// together.
//
// The change is already made, so the entry must not be lost to a busy
// database: it waits up to auditBudget (as long as the request's started
// entry may) and tries again after errors that left nothing written. It
// used to give up silently after 3 seconds, which a loaded database (every
// pooled connection in use) overran, dropping entries for changes that
// were made.
func Audit(db *pgxpool.Pool, r *http.Request, action, resource, outcome string) {
	ctx, cancel := context.WithTimeout(context.Background(), auditBudget)
	defer cancel()
	e := Entry(r, action, resource, outcome, nil)
	wait := 100 * time.Millisecond
	for {
		err := WriteAudit(ctx, db, e)
		if err == nil {
			return
		}
		if !retryableAudit(err) || ctx.Err() != nil {
			slog.ErrorContext(r.Context(), "Audit: an entry could not be written", "action", action, "resource", resource, "error", err)
			return
		}
		select {
		case <-ctx.Done():
			slog.ErrorContext(r.Context(), "Audit: an entry could not be written", "action", action, "resource", resource, "error", err)
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, 2*time.Second)
	}
}

// auditBudget is how long Audit waits for its entry to be written.
var auditBudget = 30 * time.Second

// retryableAudit reports errors after which nothing was written: a
// connection that could not be opened or failed before the statement was
// sent, a server out of connection slots or starting up, and a statement
// rolled back by a serialization failure or deadlock.
func retryableAudit(err error) bool {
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
