package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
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
	if a := Automation(r.Context()); a != "" {
		// Done by an automation as the person: both are named.
		u.Username += " via " + a
	}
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

// ClientAddress is the client's address without the port: the connecting
// address, or the client behind a trusted proxy (ClientIP).
func ClientAddress(r *http.Request) string {
	return ClientIP(r)
}

// secretKey matches keys whose values are secret wherever they appear.
var secretKey = regexp.MustCompile(`(?i)(secret|password|passphrase|passwd|token|apikey|api_key|api-key|credential|private|cookie|authorization|recovery|otp|^code$|^key$|keys$|kubeconfig|certificate|^cert$|^pem$|connectionstring|connection_string|dsn$|community$|authkey|auth_key|privkey|priv_key|routingkey|routing_key|integrationkey|integration_key|webhookurl|webhook_url|^webhook$|serviceaccountjson|serviceaccountkey|accountkey$|accesskey$|hashkey$|sharedkey$|signingkey$|masterkey$|encryptionkey$|clientkey$)`)

// Under a destination or webhook, an address is the secret: Slack, Discord
// and Teams webhooks and Apprise URLs carry their credentials in it.
var secretParent = regexp.MustCompile(`(?i)^(destination|destinations|webhook|webhooks|notification|notifications|apprise)$`)
var addressKey = regexp.MustCompile(`(?i)^(url|urls|target|targets)$`)

// Header values carry API keys and bearer tokens under any name.
var headersKey = regexp.MustCompile(`(?i)^(headers|httpheaders|http_headers)$`)

// RedactedValue replaces a secret. Empty and null values stay as they are,
// to show that a write-only field was left unchanged or cleared.
func RedactedValue(v any) any {
	if s, ok := v.(string); ok && s == "" {
		return ""
	}
	if v == nil {
		return nil
	}
	return "[redacted]"
}

var auditSecrets sync.Map // route → []string

// AuditSecrets declares the write-only fields of an operation's request
// body, so the audit trail stores them redacted whatever they are called.
// route is the API catalog's "METHOD /api/path/{id}"; each path is
// dot-separated JSON names, where * matches any key or element (so
// "headers.*" is every header value and "monitors.*.body" each monitor's
// body). Modules declare theirs at package level:
//
//	var _ = platform.AuditSecrets("POST /api/things", "destination.url")
func AuditSecrets(route string, paths ...string) bool {
	old, _ := auditSecrets.Load(route)
	list, _ := old.([]string)
	auditSecrets.Store(route, append(append([]string{}, list...), paths...))
	return true
}

// AuditSecretRoutes lists the routes with declared write-only fields.
func AuditSecretRoutes() map[string][]string {
	out := map[string][]string{}
	auditSecrets.Range(func(k, v any) bool {
		out[k.(string)] = v.([]string)
		return true
	})
	return out
}

// RedactRoute redacts a request body of route by its declared write-only
// fields, then by key name. The input is not changed.
func RedactRoute(route string, body any) any {
	if h, ok := auditBodyHooks.Load(route); ok {
		for _, path := range h.(func(any) []string)(body) {
			body = redactPath(body, strings.Split(path, "."))
		}
	}
	if v, ok := auditSecrets.Load(route); ok {
		for _, path := range v.([]string) {
			body = redactPath(body, strings.Split(path, "."))
		}
	}
	return Redact(body)
}

// redactPath returns a copy of v with the values at path redacted.
func redactPath(v any, path []string) any {
	if len(path) == 0 {
		return RedactedValue(v)
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			if path[0] == "*" || path[0] == k {
				child = redactPath(child, path[1:])
			}
			out[k] = child
		}
		return out
	case []any:
		if path[0] != "*" {
			return t
		}
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = redactPath(child, path[1:])
		}
		return out
	}
	return v
}

// Redact replaces values under secret-looking keys, recursively, and
// returns a copy safe to store or forward.
func Redact(v any) any {
	return redact(v, "")
}

func redact(v any, parent string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			if secretKey.MatchString(k) || addressKey.MatchString(k) && secretParent.MatchString(parent) || headersKey.MatchString(parent) && !strings.EqualFold(k, "name") {
				out[k] = RedactedValue(child)
				continue
			}
			if headersKey.MatchString(k) {
				// A header map, a list of name/value pairs, or the raw
				// header text some monitors take.
				if _, ok := child.(string); ok {
					out[k] = RedactedValue(child)
					continue
				}
				out[k] = redact(child, k)
				continue
			}
			out[k] = redact(child, k)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			if _, ok := child.(string); ok && headersKey.MatchString(parent) {
				out[i] = RedactedValue(child)
				continue
			}
			out[i] = redact(child, parent)
		}
		return out
	case string:
		// API keys, run tokens, AI keys, OAuth access and refresh tokens, and
		// connected apps' secrets and tokens.
		if strings.HasPrefix(t, "wmi_") || strings.HasPrefix(t, "wmia_") || strings.HasPrefix(t, "wmik_") || strings.HasPrefix(t, "wmio_") || strings.HasPrefix(t, "wmir_") ||
			strings.HasPrefix(t, "wmis_") || strings.HasPrefix(t, "wmiu_") || strings.HasPrefix(t, "wmiv_") || strings.HasPrefix(t, "-----BEGIN") {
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

var auditBodyHooks sync.Map // route → func(any) []string

// AuditBodyPaths adds write-only paths a route's body has by its own
// content, for routes whose secret fields depend on a type the body names
// (a connection resource's password-format fields). Unlike AuditPaths it
// needs no request, so stored entries are re-redacted by it too. fn must
// not change body and should name every field it cannot rule out.
func AuditBodyPaths(route string, fn func(body any) []string) bool {
	auditBodyHooks.Store(route, fn)
	return true
}

var auditHooks sync.Map // route → func(*http.Request) []string

// AuditPaths adds write-only paths a route's body has per request, for
// routes whose secret fields depend on what is called (a plugin
// handler's secret fields, by its manifest).
func AuditPaths(route string, fn func(r *http.Request) []string) bool {
	auditHooks.Store(route, fn)
	return true
}

// RedactRequest redacts a request body of route by the paths its hook
// names for this request, then as RedactRoute does.
func RedactRequest(r *http.Request, route string, body any) any {
	if h, ok := auditHooks.Load(route); ok {
		for _, path := range h.(func(*http.Request) []string)(r) {
			body = redactPath(body, strings.Split(path, "."))
		}
	}
	return RedactRoute(route, body)
}
