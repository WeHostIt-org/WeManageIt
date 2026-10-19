package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// WMI-1168: authentication and authorization boundaries across the
// identity features, as attacks and mistakes rather than happy paths.

// The same subject at two providers is two people; linking needs the
// signed-in owner and never takes a subject someone else holds; equal
// emails never merge accounts.
func TestMultiProviderCollisionsAndLinking(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	tenantA := idp.provider(t, "TenantA", ProviderPolicy{Provisioning: "jit"}, "")
	tenantB := idp.provider(t, "TenantB", ProviderPolicy{Provisioning: "jit"}, "")
	_, x := idp.signIn(t, tenantA.ID, map[string]any{"sub": "same", "email": "pat@example.org"})
	_, y := idp.signIn(t, tenantB.ID, map[string]any{"sub": "same", "email": "pat@example.org"})
	xID, yID := f.me(t, x)["id"], f.me(t, y)["id"]
	if xID == yID {
		t.Fatal("subjects from two providers merged")
	}
	// Linking: X adds a second sign-in from tenant B under another subject.
	w := idp.follow(t, tenantB.ID, f.call(t, "POST", "/api/me/identities/"+tenantB.ID+"/link", nil, x, 200), map[string]any{"sub": "pat-b"})
	if w.Header().Get("Location") != "/?auth=linked&provider="+tenantB.ID+"#Security" {
		t.Fatalf("link %s", w.Header().Get("Location"))
	}
	_, again := idp.signIn(t, tenantB.ID, map[string]any{"sub": "pat-b"})
	if f.me(t, again)["id"] != xID {
		t.Fatal("linked identity signs in elsewhere")
	}
	// A subject held by Y cannot be linked to X.
	w = idp.follow(t, tenantB.ID, f.call(t, "POST", "/api/me/identities/"+tenantB.ID+"/link", nil, x, 200), map[string]any{"sub": "same"})
	if w.Header().Get("Location") != "/?auth=link-other&provider="+tenantB.ID+"#Security" {
		t.Fatalf("stolen subject %s", w.Header().Get("Location"))
	}
	// Linking needs a recent sign-in of the owner, not just any session.
	f.stale(t, x)
	f.call(t, "POST", "/api/me/identities/"+tenantB.ID+"/link", nil, x, 403)
	var count int
	f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM auth_identities WHERE user_id=$1`, yID).Scan(&count)
	if count != 1 {
		t.Fatalf("Y identities %d", count)
	}
}

// People without administration cannot reach identity administration,
// and owners read but never change.
func TestPrivilegeEscalationBoundaries(t *testing.T) {
	f := fixture(t)
	opID, op := f.addUser(t, "olga", "operator")
	viewerID, viewer := f.addUser(t, "vic", "viewer")
	f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/owner", map[string]string{"ownerId": opID}, f.admin, 200)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/authentication/mappings", nil},
		{"POST", "/api/authentication/mappings", MappingInput{Group: "g", Role: "admin", AllowAdmin: true}},
		{"PUT", "/api/authentication/users/" + opID + "/role", map[string]string{"role": "admin"}},
		{"PUT", "/api/authentication/users/" + viewerID + "/role", map[string]string{"role": "operator"}},
		{"PUT", "/api/authentication/users/" + opID + "/emergency", map[string]bool{"emergency": true}},
		{"GET", "/api/authentication/policy", nil},
		{"PUT", "/api/authentication/policy", SecurityPolicy{SessionHours: 12}},
		{"POST", "/api/authentication/invitations", InvitationInput{Role: "operator", Days: 1}},
		{"POST", "/api/authentication/offboarding", OffboardInput{UserIDs: []string{viewerID}, Reason: "x"}},
		{"GET", "/api/authentication/sessions", nil},
		{"GET", "/api/authentication/elevations", nil},
		{"GET", "/api/authentication/security-summary", nil},
		{"GET", "/api/authentication/access?method=GET&path=/api/me", nil},
		{"POST", "/api/authentication/reviews", ReviewInput{Name: "x", DueDays: 1}},
		{"GET", "/api/authentication/users/" + f.id + "/access", nil},
	} {
		f.call(t, c.method, c.path, c.body, op, 403)
	}
	// The owner reads the account they own.
	f.call(t, "GET", "/api/authentication/users/"+viewerID+"/access", nil, op, 200)
	// Nobody approves their own elevation, even an administrator.
	id := decode[map[string]any](t, f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "admin", Minutes: 15, Justification: "Needs admin for a restore"}, op, 201))["id"].(string)
	f.call(t, "POST", "/api/authentication/elevations/"+id+"/decision", map[string]any{"approve": true}, op, 403)
	f.call(t, "POST", "/api/me/elevations/"+id+"/activate", nil, op, 409)
	// Viewers cannot even see others' elevation requests.
	f.call(t, "GET", "/api/authentication/elevations", nil, viewer, 403)
	if u := f.me(t, op); u["role"] != "operator" {
		t.Fatalf("escalated %v", u)
	}
}

// Factor policy cannot be bypassed with API keys, stale proofs or a
// different session's proof.
func TestAssuranceBypassAttempts(t *testing.T) {
	f := fixture(t)
	_, op := f.addUser(t, "olga", "operator")
	old := f.apiKey(t, op, "operator")
	f.withKey(t, old, 200)
	f.policy(t, func(p *SecurityPolicy) { p.MFARoles = []string{"operator"} })
	f.m.policyAt = time.Time{}
	// A key minted before the policy no longer works for that role.
	f.withKey(t, old, 403)
	// A weak session cannot mint a new one.
	f.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "sneaky", "days": 1, "role": "operator"}, op, 403)
	// A viewer key from the same session is fine: viewers need nothing.
	viewerKey := f.apiKey(t, op, "viewer")
	f.withKey(t, viewerKey, 200)
	// After a real second factor, keys work.
	setup := decode[map[string]string](t, f.call(t, "POST", "/api/me/totp/begin", nil, op, 200))
	step := time.Now().Unix() / 30
	f.call(t, "POST", "/api/me/totp/finish", map[string]string{"challenge": setup["challenge"], "code": totpCode(setup["secret"], step)}, op, 200)
	begin := decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{}, op, 200))
	op = renewed(f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "code": totpCode(setup["secret"], step+1)}, op, 200), op)
	f.withKey(t, f.apiKey(t, op, "operator"), 200)

	// Expired and foreign proofs are refused.
	viewerID, _ := f.addUser(t, "vic", "viewer")
	f.stale(t, f.admin)
	operation := "PUT /api/authentication/users/" + viewerID + "/role"
	begin = decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: operation}, f.admin, 200))
	done := f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, f.admin, 200)
	admin := renewed(done, f.admin)
	f.m.DB.Exec(context.Background(), `UPDATE auth_challenges SET expires_at=now()-interval '1 second' WHERE purpose='step-up-proof'`)
	f.m.DB.Exec(context.Background(), `UPDATE sessions SET step_up_at=now()-interval '10 minutes' WHERE token_hash=$1`, digest(admin.Value))
	f.send(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "operator"}, admin, map[string]string{"X-WMI-Step-Up": decode[map[string]string](t, done)["proof"]}, 403)
	// A step-up challenge from another session is useless here.
	other := findCookie(t, f.login(t, "administrator", 200), "wmi_session")
	foreign := decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: operation}, other, 200))
	f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": foreign["challenge"].(string), "password": testPassword}, admin, 401)
}

// When a provider administrators must use is down, only an emergency
// account gets in, and that is loud.
func TestEmergencyRecoveryDuringProviderOutage(t *testing.T) {
	f := fixture(t)
	seen := &alertsSeen{}
	f.m.Notify = seen.record
	ctx := context.Background()
	idp := newIdP(t, f)
	p := idp.provider(t, "Corp", ProviderPolicy{}, "")
	f.call(t, "POST", "/api/users", map[string]string{"username": "second", "password": testPassword, "role": "admin"}, f.admin, 201)
	// The first administrator becomes the emergency account.
	f.m.DB.Exec(ctx, `INSERT INTO auth_totp(user_id,secret) VALUES($1,$2)`, f.id, f.m.Vault.Seal("JBSWY3DPEHPK3PXP"))
	f.admin = findCookie(t, f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode("JBSWY3DPEHPK3PXP", time.Now().Unix()/30)}, findCookie(t, f.login(t, "administrator", 202), "wmi_challenge"), 200), "wmi_session")
	f.call(t, "PUT", "/api/authentication/users/"+f.id+"/emergency", map[string]bool{"emergency": true}, f.admin, 200)
	p = f.getProvider(t, p.ID)
	p.Policy.EnforceRoles = []string{"admin"}
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: p}, f.admin, 200)
	// Unmarking the only way in is refused.
	f.call(t, "PUT", "/api/authentication/users/"+f.id+"/emergency", map[string]bool{"emergency": false}, f.admin, 409)
	// The provider is down: discovery fails.
	idp.server.Close()
	f.call(t, "POST", "/api/auth/providers/"+p.ID+"/start", nil, nil, 400)
	f.login(t, "second", 403)
	w := f.login(t, "administrator", 202)
	f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode("JBSWY3DPEHPK3PXP", time.Now().Unix()/30+1)}, findCookie(t, w, "wmi_challenge"), 200)
	if !seen.has("critical|Emergency account administrator signed in") {
		t.Fatalf("alerts %v", seen.list)
	}
	// The outage did not relax anything: the policy still holds.
	if got := f.getProvider(t, p.ID); strings.Join(got.Policy.EnforceRoles, ",") != "admin" {
		t.Fatal("policy relaxed")
	}
	_ = http.StatusOK
}
