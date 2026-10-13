package platform

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgconn"
)

// AuditEntry is one row of the audit trail.
type AuditEntry struct {
	Actor, ActorID, Action, Resource, Outcome string
	// Category groups entries for filtering: change, identity, execution,
	// request, access, authentication or authorization. Empty derives it
	// from the action.
	Category string
	Address  string
	// Details are stored as JSON after Redact.
	Details any
}

// Execer is a pool, connection or transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type auditMark struct{}

// TrackAudit returns a context that remembers whether the request wrote
// an audit entry through Entry (Audit and AuditTx), and a function that
// reports it. The audit trail uses it to skip a second entry for refused
// requests that already recorded why.
func TrackAudit(ctx context.Context) (context.Context, func() bool) {
	var flag atomic.Bool
	return context.WithValue(ctx, auditMark{}, &flag), flag.Load
}

// Entry describes an event performed by the request's user.
func Entry(r *http.Request, action, resource, outcome string, details any) AuditEntry {
	if flag, ok := r.Context().Value(auditMark{}).(*atomic.Bool); ok {
		flag.Store(true)
	}
	u := CurrentUser(r)
	return AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: resource, Outcome: outcome, Address: ClientAddress(r), Details: details}
}

// WriteAudit inserts an entry. Inside a transaction the record commits or
// rolls back with the change it describes.
func WriteAudit(ctx context.Context, q Execer, e AuditEntry) error {
	if e.Category == "" {
		e.Category = AuditCategory(e.Action)
	}
	var details any
	if e.Details != nil {
		b, err := json.Marshal(Redact(e.Details))
		if err != nil {
			return err
		}
		details = string(b)
	}
	_, err := q.Exec(ctx, `INSERT INTO audit(actor,actor_id,action,resource,outcome,category,address,details) VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb)`,
		e.Actor, e.ActorID, e.Action, e.Resource, e.Outcome, e.Category, e.Address, details)
	return err
}

// AuditTx records a change made by the request's user inside tx, with its
// before and after state (redacted).
func AuditTx(ctx context.Context, tx Execer, r *http.Request, action, resource, outcome string, before, after any) error {
	var details any
	if before != nil || after != nil {
		details = map[string]any{"before": before, "after": after}
	}
	return WriteAudit(ctx, tx, Entry(r, action, resource, outcome, details))
}

// AuditCategory derives an entry's category from its action, for rows
// written without one.
func AuditCategory(action string) string {
	switch {
	case strings.HasPrefix(action, "auth.") || strings.HasPrefix(action, "user.") || strings.HasPrefix(action, "iam."):
		return "identity"
	case strings.HasPrefix(action, "job.") || strings.HasPrefix(action, "execution."):
		return "execution"
	}
	return "change"
}

// ClientAddress is the connecting address without the port.
func ClientAddress(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

var secretKey = regexp.MustCompile(`(?i)(secret|password|passphrase|token|apikey|api_key|credential|private|cookie|authorization|recovery|otp|^code$|^key$|keys$|kubeconfig|certificate|^cert$|^pem$)`)

// Redact replaces values under secret-looking keys, recursively, and
// returns a copy safe to store or forward.
func Redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			if secretKey.MatchString(k) {
				if s, ok := child.(string); ok && s == "" {
					out[k] = ""
				} else if child == nil {
					out[k] = nil
				} else {
					out[k] = "[redacted]"
				}
				continue
			}
			out[k] = Redact(child)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = Redact(child)
		}
		return out
	case string:
		if strings.HasPrefix(t, "wmi_") || strings.HasPrefix(t, "wmia_") || strings.HasPrefix(t, "-----BEGIN") {
			return "[redacted]"
		}
		return t
	case nil, bool, float64, json.Number, int, int64:
		return t
	}
	// Structs and other values: round-trip through JSON so their fields
	// are redacted by name too.
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var generic any
	if json.Unmarshal(b, &generic) != nil {
		return nil
	}
	if _, ok := generic.(map[string]any); !ok {
		if _, ok := generic.([]any); !ok {
			return generic
		}
	}
	return Redact(generic)
}
