package platform

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"strings"
	"unicode"
)

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}
type userKey struct{}

func WithUser(ctx context.Context, u User) context.Context {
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
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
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

// Audit records an event after the fact. Prefer AuditTx inside the
// transaction that makes a change, so the change and its record commit
// together.
func Audit(db *pgxpool.Pool, r *http.Request, action, resource, outcome string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3_000_000_000)
	defer cancel()
	_ = WriteAudit(ctx, db, Entry(r, action, resource, outcome, nil))
}
