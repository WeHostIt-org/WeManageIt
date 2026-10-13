package auth

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Provider administration: order, icons, default, domain routing, tenants,
// provisioning, invitations, SSO enforcement and lockout protection.
func TestProviderPolicyAndProvisioning(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	work := idp.provider(t, "Workforce", ProviderPolicy{Icon: "building", Order: 2, Domains: []string{"Example.org"}, TenantClaim: "tid", Tenants: []string{"tenant-a"}, Provisioning: "jit"}, "")
	partner := idp.provider(t, "Partners", ProviderPolicy{Icon: "users", Order: 1, Default: true, Provisioning: "invite"}, "")
	// Two tenants of the same provider type sit side by side; the default
	// comes first, then the administrator's order.
	status := decode[map[string]any](t, f.call(t, "GET", "/api/auth/status", nil, nil, 200))
	list := status["providers"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["id"] != partner.ID || list[0].(map[string]any)["icon"] != "users" || list[1].(map[string]any)["id"] != work.ID {
		t.Fatalf("providers %v", list)
	}
	if strings.Contains(f.call(t, "GET", "/api/auth/status", nil, nil, 200).Body.String(), "example.org") {
		t.Fatal("status lists routed domains")
	}
	// Routing is a suggestion by domain; it proves nothing.
	if r := decode[map[string]string](t, f.call(t, "POST", "/api/auth/route", map[string]string{"email": "Ana@EXAMPLE.org"}, nil, 200)); r["id"] != work.ID {
		t.Fatalf("route %v", r)
	}
	if r := decode[map[string]string](t, f.call(t, "POST", "/api/auth/route", map[string]string{"email": "ana@elsewhere.net"}, nil, 200)); len(r) != 0 {
		t.Fatalf("unrouted %v", r)
	}
	partner.Policy.Domains = []string{"example.org"}
	f.call(t, "PUT", "/api/authentication/providers/"+partner.ID, providerInput{Provider: partner}, f.admin, 409)
	partner.Policy.Domains = nil
	f.call(t, "PUT", "/api/authentication/providers/"+partner.ID, providerInput{Provider: partner, ClearCA: false}, f.admin, 200)
	f.call(t, "PUT", "/api/authentication/providers/"+partner.ID, providerInput{Provider: Provider{Name: "Partners", Kind: "oidc", Issuer: idp.server.URL, ClientID: partner.ClientID, Policy: ProviderPolicy{Icon: "rocket"}}}, f.admin, 400)

	// Tenants outside the allow-list are refused before any account exists.
	if to, c := idp.signIn(t, work.ID, map[string]any{"sub": "outsider", "tid": "tenant-b"}); c != nil || to != "/?auth=tenant" {
		t.Fatalf("tenant %s", to)
	}
	// JIT provisioning admits a new subject from the allowed tenant as a viewer.
	_, ana := idp.signIn(t, work.ID, map[string]any{"sub": "ana", "tid": "tenant-a"})
	if ana == nil || f.me(t, ana)["role"] != "viewer" {
		t.Fatal("jit provisioning")
	}
	// Invite-only providers refuse strangers even with registration on.
	if to, c := idp.signIn(t, partner.ID, map[string]any{"sub": "stranger"}); c != nil || to != "/?auth=not-provisioned" {
		t.Fatalf("invite-only %s", to)
	}
	inv := decode[map[string]string](t, f.call(t, "POST", "/api/authentication/invitations", InvitationInput{Email: "bo@partner.example", ProviderID: partner.ID, Role: "operator", Days: 3}, f.admin, 201))
	f.call(t, "POST", "/api/authentication/invitations", InvitationInput{Role: "admin", Days: 3}, f.admin, 400)
	info := decode[map[string]any](t, f.call(t, "GET", "/api/auth/invitations/"+inv["token"], nil, nil, 200))
	if info["role"] != "operator" || info["providerId"] != partner.ID {
		t.Fatalf("invitation info %v", info)
	}
	// A provider-bound invitation cannot be taken with a local password.
	f.call(t, "POST", "/api/auth/invitations/"+inv["token"]+"/accept", map[string]string{"username": "bo-local", "password": testPassword}, nil, 409)
	start := f.call(t, "POST", "/api/auth/invitations/"+inv["token"]+"/start", map[string]string{"providerId": work.ID}, nil, 200)
	w := idp.follow(t, partner.ID, start, map[string]any{"sub": "bo"})
	bo := findCookie(t, w, "wmi_session")
	if u := f.me(t, bo); u["role"] != "operator" {
		t.Fatalf("invited %v", u)
	}
	f.call(t, "GET", "/api/auth/invitations/"+inv["token"], nil, nil, 404)
	// A second subject cannot reuse it.
	if to, c := idp.signIn(t, partner.ID, map[string]any{"sub": "carl"}); c != nil || to != "/?auth=not-provisioned" {
		t.Fatal("invitation reused")
	}
	// Local invitations create an account with a password; revoked ones fail.
	local := decode[map[string]string](t, f.call(t, "POST", "/api/authentication/invitations", InvitationInput{Role: "viewer", Days: 1, AccountDays: 30}, f.admin, 201))
	revoked := decode[map[string]string](t, f.call(t, "POST", "/api/authentication/invitations", InvitationInput{Role: "viewer", Days: 1}, f.admin, 201))
	f.call(t, "DELETE", "/api/authentication/invitations/"+revoked["id"], nil, f.admin, 200)
	f.call(t, "POST", "/api/auth/invitations/"+revoked["token"]+"/accept", map[string]string{"username": "dee", "password": testPassword}, nil, 404)
	f.call(t, "POST", "/api/auth/invitations/"+local["token"]+"/accept", map[string]string{"username": "dee", "password": testPassword}, nil, 201)
	f.login(t, "dee", 200)
	var expires *time.Time
	f.m.DB.QueryRow(context.Background(), `SELECT expires_at FROM users WHERE username='dee'`).Scan(&expires)
	if expires == nil || expires.Before(time.Now().Add(29*24*time.Hour)) {
		t.Fatalf("contractor expiry %v", expires)
	}
	// An expired account is disabled by maintenance and cannot sign in.
	f.m.DB.Exec(context.Background(), `UPDATE users SET expires_at=now()-interval '1 minute' WHERE username='dee'`)
	f.login(t, "dee", 401)
	f.m.maintain(context.Background())
	var deeStatus string
	f.m.DB.QueryRow(context.Background(), `SELECT status FROM users WHERE username='dee'`).Scan(&deeStatus)
	if deeStatus != "disabled" {
		t.Fatalf("expired account %s", deeStatus)
	}

	// Requiring the provider for operators blocks every other way in.
	work = f.getProvider(t, work.ID)
	work.Policy.EnforceRoles = []string{"operator"}
	f.call(t, "PUT", "/api/authentication/providers/"+work.ID, providerInput{Provider: work}, f.admin, 200)
	f.call(t, "POST", "/api/users", map[string]string{"username": "olive", "password": testPassword, "role": "operator"}, f.admin, 201)
	if !strings.Contains(f.login(t, "olive", 403).Body.String(), "Workforce") {
		t.Fatal("password bypassed SSO enforcement")
	}
	if to, c := idp.signIn(t, partner.ID, map[string]any{"sub": "bo"}); c != nil || to != "/?auth=sso-required" {
		t.Fatalf("other provider bypassed enforcement: %s", to)
	}
	// Enforcing for administrators with no administrator linked would lock
	// everyone out.
	work.Policy.EnforceRoles = []string{"admin"}
	f.call(t, "PUT", "/api/authentication/providers/"+work.ID, providerInput{Provider: work}, f.admin, 409)
	f.m.DB.Exec(context.Background(), `UPDATE users SET emergency=true WHERE id=$1`, f.id)
	f.call(t, "PUT", "/api/authentication/providers/"+work.ID, providerInput{Provider: work}, f.admin, 200)
	// The emergency account is exempt.
	f.login(t, "administrator", 200)
}

// Test-before-enable, redacted diagnostics, health, warnings and staged
// credential rotation with rollback.
func TestProviderTestingAndRotation(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	in := providerInput{Provider: Provider{Name: "Draft", Kind: "oidc", Issuer: idp.server.URL, ClientID: "draft", Directory: DirectoryConfig{Groups: "groups"}, Policy: ProviderPolicy{SecretExpires: time.Now().Add(10 * 24 * time.Hour).Format("2006-01-02")}}, ClientSecret: "secret", CA: idp.ca}
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", in, f.admin, 200))
	if p.Enabled || len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "expires in") {
		t.Fatalf("warnings %v", p.Warnings)
	}
	checks := decode[[]CheckResult](t, f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/check", nil, f.admin, 200))
	for _, c := range checks {
		if !c.OK {
			t.Fatalf("check %+v", c)
		}
	}
	// A test sign-in works while disabled, records redacted claims and
	// signs nobody in.
	start := f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/test", map[string]bool{"staged": false}, f.admin, 200)
	w := idp.follow(t, p.ID, start, map[string]any{"sub": "subject-1234567", "email": "ana@example.org", "name": "Ana Example", "groups": []any{"g-1", "g-2"}})
	if w.Header().Get("Location") != "/?auth=tested&provider="+p.ID+"#Identity%20%26%20access" {
		t.Fatalf("test redirect %s", w.Header().Get("Location"))
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "wmi_session" && c.MaxAge > 0 {
			t.Fatal("test sign-in issued a session")
		}
	}
	p = f.getProvider(t, p.ID)
	test := p.Health.Test
	if test == nil || !test.OK || test.By != "administrator" || test.Subject == "subject-1234567" || strings.Join(test.Groups, ",") != "g-1,g-2" || !test.GroupsComplete {
		t.Fatalf("test %+v", test)
	}
	body := f.call(t, "GET", "/api/authentication/providers", nil, f.admin, 200).Body.String()
	if strings.Contains(body, "ana@example.org") || strings.Contains(body, "Ana Example") || !strings.Contains(body, "a•••@example.org") {
		t.Fatal("claims not redacted")
	}
	var users int
	f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&users)
	if users != 1 {
		t.Fatal("test created an account")
	}

	// Rotation: staged credentials need a passing test before promotion.
	f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/rotation/promote", nil, f.admin, 409)
	p = decode[Provider](t, f.call(t, "PUT", "/api/authentication/providers/"+p.ID+"/rotation", map[string]string{"clientSecret": "wrong"}, f.admin, 200))
	if !p.Staged {
		t.Fatal("not staged")
	}
	start = f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/test", map[string]bool{"staged": true}, f.admin, 200)
	if to := idp.follow(t, p.ID, start, map[string]any{"sub": "x"}).Header().Get("Location"); to != "/?auth=test-failed&provider="+p.ID+"#Identity%20%26%20access" {
		t.Fatalf("bad staged secret %s", to)
	}
	f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/rotation/promote", nil, f.admin, 409)
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID+"/rotation", map[string]string{"clientSecret": "next-secret"}, f.admin, 200)
	idp.follow(t, p.ID, f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/test", map[string]bool{"staged": true}, f.admin, 200), map[string]any{"sub": "x"})
	p = decode[Provider](t, f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/rotation/promote", nil, f.admin, 200))
	if p.Staged || !p.Rollback {
		t.Fatalf("promoted %+v", p)
	}
	_, s, _ := f.m.provider(context.Background(), p.ID)
	if s.ClientSecret != "next-secret" || s.Previous.ClientSecret != "secret" {
		t.Fatal("rotation")
	}
	f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/rotation/rollback", nil, f.admin, 200)
	if _, s, _ = f.m.provider(context.Background(), p.ID); s.ClientSecret != "secret" {
		t.Fatal("rollback")
	}
	// Sign-in failures are recorded as health and warnings.
	f.m.recordHealth(context.Background(), p.ID, false, "Token exchange failed")
	p = f.getProvider(t, p.ID)
	if p.Health.LastFailure == nil || !strings.Contains(strings.Join(p.Warnings, " "), "Token exchange failed") {
		t.Fatalf("health %+v %v", p.Health, p.Warnings)
	}
}

// Moving people to another provider needs an explicit subject for each,
// refuses conflicts, transfers owned roles and can be rolled back.
func TestProviderMigration(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	old := idp.provider(t, "Old", ProviderPolicy{Provisioning: "jit"}, "groups")
	next := idp.provider(t, "New", ProviderPolicy{}, "groups")
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: old.ID, Group: "ops", Role: "operator"}, f.admin, 200)
	_, ana := idp.signIn(t, old.ID, map[string]any{"sub": "ana-old", "groups": []any{"ops"}})
	_, ben := idp.signIn(t, old.ID, map[string]any{"sub": "ben-old", "groups": []any{}})
	anaID, benID := f.me(t, ana)["id"], f.me(t, ben)["id"]
	if f.me(t, ana)["role"] != "operator" {
		t.Fatal("mapping")
	}
	// Someone already at the target blocks the whole migration.
	idp.signIn(t, next.ID, map[string]any{"sub": "taken"})
	plan := MigrationInput{TargetID: next.ID, TransferRoles: true, Items: []MigrationItem{{UserID: anaID, Subject: "ana-new"}, {UserID: benID, Subject: "taken"}}}
	preview := decode[map[string]any](t, f.call(t, "POST", "/api/authentication/providers/"+old.ID+"/migrations/preview", plan, f.admin, 200))
	if preview["ready"] != false {
		t.Fatalf("preview %v", preview)
	}
	f.call(t, "POST", "/api/authentication/providers/"+old.ID+"/migrations", plan, f.admin, 409)
	plan.Items[1].Subject = "ben-new"
	applied := decode[map[string]any](t, f.call(t, "POST", "/api/authentication/providers/"+old.ID+"/migrations", plan, f.admin, 200))
	// The new provider now signs Ana in to the same account; her role moved
	// with her.
	_, again := idp.signIn(t, next.ID, map[string]any{"sub": "ana-new", "groups": []any{}})
	if f.me(t, again)["id"] != anaID {
		t.Fatal("migrated identity")
	}
	var source string
	f.m.DB.QueryRow(context.Background(), `SELECT role_source FROM users WHERE id=$1`, anaID).Scan(&source)
	if source != "default" {
		// The new provider has no rules, so the transferred role was removed at sign-in.
		t.Fatalf("source %s", source)
	}
	list := decode[[]Migration](t, f.call(t, "GET", "/api/authentication/providers/"+old.ID+"/migrations", nil, f.admin, 200))
	if len(list) != 1 || len(list[0].Items) != 2 {
		t.Fatalf("migrations %+v", list)
	}
	f.call(t, "POST", "/api/authentication/migrations/"+applied["id"].(string)+"/rollback", nil, f.admin, 200)
	f.call(t, "POST", "/api/authentication/migrations/"+applied["id"].(string)+"/rollback", nil, f.admin, 409)
	if to, _ := idp.signIn(t, next.ID, map[string]any{"sub": "ben-new"}); to == "/?auth=success" {
		// ben-new is no longer linked, so the provider (no provisioning, registration on)
		// creates a fresh account rather than signing into Ben's.
		var n int
		f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM auth_identities WHERE user_id=$1 AND provider_id=$2`, benID, next.ID).Scan(&n)
		if n != 0 {
			t.Fatal("rollback kept the identity")
		}
	}
}
