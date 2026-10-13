package auth

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Guests (WMI-0940) are people outside the organization who sign in
// through an identity provider to use apps, and nothing else. A provider
// with the guests policy turns its new sign-ins into guest accounts
// (kind guest, viewer, no password); an app admits guests from providers
// it names, optionally only members of some of their groups. A guest
// session reaches app traffic and its own account, nothing else in the
// API. Administrators see, suspend and remove guests like other accounts.

// guestPaths are what a guest session may reach outside apps.
var guestPaths = map[string]bool{"GET /api/me": true, "GET /api/me/sessions": true, "DELETE /api/me/sessions/{id}": true}

// guestAllowed reports whether a guest may make this request.
func guestAllowed(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/app-api/") {
		return true
	}
	if guestPaths[r.Method+" "+r.URL.Path] {
		return true
	}
	if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/me/sessions/") {
		return true
	}
	return false
}

type appReturn struct{}

var appPath = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// guestAccount creates the guest account for a new subject of a guests
// provider, named from its claims for the apps it uses.
func guestAccount(ctx context.Context, tx pgx.Tx, p Provider, claims map[string]any) (string, error) {
	id := platform.ID()
	name := "guest-" + strings.ReplaceAll(id, "-", "")[:16]
	display := ""
	for _, key := range []string{"name", "displayName", "email", "mail", "preferred_username"} {
		if v, ok := claims[key].(string); ok && strings.TrimSpace(v) != "" {
			display = truncate(strings.TrimSpace(v), 120)
			break
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind,display_name,status_reason) VALUES($1,$2,'','viewer','active','default','guest',$3,$4)`,
		id, name, display, "Guest from "+p.Name)
	if err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "guest", Action: "user.guest.create", Resource: id, Outcome: "guest from " + p.Name, Category: "identity"})
	}
	return id, err
}

// GuestProvider names a provider whose guests an app admits.
type GuestProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GuestProviders lists enabled guests providers among ids, for an app's
// sign-in buttons.
func (m *Module) GuestProviders(ctx context.Context, ids []string) []GuestProvider {
	out := []GuestProvider{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM auth_providers WHERE enabled AND (policy->>'guests')::boolean AND id::text=ANY($1) ORDER BY name`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var g GuestProvider
		if rows.Scan(&g.ID, &g.Name) == nil {
			out = append(out, g)
		}
	}
	return out
}

// GuestAccess reports whether a guest account may use an app that admits
// guests of these providers (and, when groups are given, only members of
// one of them, as the provider last reported).
func (m *Module) GuestAccess(ctx context.Context, userID string, providers, groups []string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN auth_identities i ON i.user_id=u.id JOIN auth_providers p ON p.id=i.provider_id
 WHERE u.id::text=$1 AND u.kind='guest' AND u.status='active' AND p.enabled AND (p.policy->>'guests')::boolean AND p.id::text=ANY($2)
 AND (coalesce(cardinality($3::text[]),0)=0 OR i.groups && $3::text[]))`, userID, providers, groups).Scan(&ok)
	return ok
}

// IsGuest reports whether an account is a guest.
func (m *Module) IsGuest(ctx context.Context, userID string) bool {
	var kind string
	_ = m.DB.QueryRow(ctx, `SELECT kind FROM users WHERE id::text=$1`, userID).Scan(&kind)
	return kind == "guest"
}
