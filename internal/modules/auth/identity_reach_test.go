package auth

import (
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// The Identity administrator right, and administrators who are not super
// administrators, never reach administrator accounts: no keys for them
// (F1), no trusted tokens mapped to them (F2), no sign-ins moved into
// them (F3), and nothing that names one.
func TestIdentityRightsNeverReachAdministrators(t *testing.T) {
	p := newPermFixture(t)
	roles := decode[[]RoleTemplate](t, p.call(t, "GET", "/api/iam/roles", nil, p.admin, 200))
	identity := ""
	for _, r := range roles {
		if r.Name == "Identity administrator" {
			identity = r.ID
		}
	}
	ivanID, _ := p.addUser(t, "ivan", "viewer")
	p.call(t, "POST", "/api/iam/roles/"+identity+"/assignments", map[string]string{"principal": "user:" + ivanID}, p.admin, 200)
	ivan := findCookie(t, p.login(t, "ivan", 200), "wmi_session")
	adaID, ada := p.addUser(t, "ada", "admin")
	_ = adaID
	rootBot := decode[ServiceAccount](t, p.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "root-bot", "purpose": "Automation as administrator", "role": "admin", "ownerId": p.id}, p.admin, 200))
	opsBot := decode[ServiceAccount](t, p.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "ops-bot", "purpose": "Automation as operator", "role": "operator", "ownerId": p.id}, p.admin, 200))
	refused := func(method, path string, body any, cookie *http.Cookie, want string) {
		t.Helper()
		w := p.call(t, method, path, body, cookie, 403)
		if want != "" && !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s %s: %s", method, path, w.Body.String())
		}
	}
	// F1: keys for an administrator service account.
	key := map[string]any{"name": "k", "days": 1}
	refused("POST", "/api/iam/service-accounts/"+rootBot.ID+"/keys", key, ivan, "Rights do not reach administrators")
	refused("POST", "/api/iam/service-accounts/"+rootBot.ID+"/keys", key, ada, "super administrators")
	p.call(t, "POST", "/api/iam/service-accounts/"+rootBot.ID+"/keys", key, p.admin, 201)
	// F2: trusting outside tokens as an administrator account.
	s := newSigner(t, "k1")
	issuer := func(name, account string) map[string]any {
		return map[string]any{"name": name, "issuer": "https://" + name + ".example.com", "audience": name + "-api", "keys": s.jwks(), "algorithms": []string{"RS256"},
			"rules": []map[string]any{{"serviceAccountId": account, "subject": "worker"}}, "enabled": true}
	}
	refused("POST", "/api/iam/jwt-issuers", issuer("evil", rootBot.ID), ivan, "Rights do not reach administrators")
	refused("POST", "/api/iam/jwt-issuers", issuer("evil", rootBot.ID), ada, "only super administrators")
	p.call(t, "POST", "/api/iam/jwt-issuers", issuer("root", rootBot.ID), p.admin, 200)
	// A rule without a cap is pinned to the account's role, and stays there
	// when the account is raised.
	ops := decode[JWTIssuer](t, p.call(t, "POST", "/api/iam/jwt-issuers", issuer("ops", opsBot.ID), ada, 200))
	if ops.Rules[0].Role != "operator" {
		t.Fatalf("%+v", ops.Rules)
	}
	p.call(t, "PUT", "/api/iam/service-accounts/"+opsBot.ID, map[string]any{"purpose": "Automation as operator", "role": "admin", "ownerId": p.id}, p.admin, 200)
	for _, i := range decode[[]JWTIssuer](t, p.call(t, "GET", "/api/iam/jwt-issuers", nil, p.admin, 200)) {
		if i.Name == "ops" && i.Rules[0].Role != "operator" {
			t.Fatalf("raised with the account: %+v", i.Rules)
		}
	}
	// F3: moving a sign-in into a super administrator.
	move := map[string]any{"providerId": platform.ID(), "fromUserId": ivanID, "toUserId": p.id}
	refused("POST", "/api/authentication/identities/move", move, ivan, "Rights do not reach administrators")
	refused("POST", "/api/authentication/identities/move", move, ada, "super administrators")
	// Anything else that names an administrator, or grants the role.
	refused("PUT", "/api/users/"+p.id+"/email", map[string]string{"email": "x@example.org"}, ivan, "Rights do not reach administrators")
	refused("PUT", "/api/users/"+p.id+"/email", map[string]string{"email": "x@example.org"}, ada, "super administrators")
	refused("POST", "/api/iam/service-accounts", map[string]any{"name": "new-bot", "purpose": "Automation as administrator", "roles": []string{"admin"}, "ownerId": ivanID}, ivan, "Rights do not reach administrators")
	// Mail carries administrators' reset links.
	refused("PUT", "/api/authentication/mail", map[string]any{}, ada, "only super administrators")
}
