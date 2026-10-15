package platform

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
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
func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, map[string]string{"error": message})
}
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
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
