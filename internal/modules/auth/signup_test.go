package auth

import (
	"context"
	"strings"
	"testing"
)

func TestProviderSignupMatrix(t *testing.T) {
	oidc := func(provisioning string) Provider {
		return Provider{Kind: "oidc", Policy: ProviderPolicy{Provisioning: provisioning}}
	}
	// mode → provisioning → open
	want := map[string]map[string]bool{
		"none":   {"jit": false, "": false, "invite": false, "off": false},
		"direct": {"jit": false, "": false, "invite": false, "off": false},
		"sso":    {"jit": true, "": false, "invite": false, "off": false},
		"both":   {"jit": true, "": true, "invite": false, "off": false},
	}
	for mode, row := range want {
		for provisioning, open := range row {
			got, reason := providerSignup(mode, oidc(provisioning))
			if got != open || reason == "" {
				t.Errorf("mode %s, provisioning %q: open %v (%s), want %v", mode, provisioning, got, reason, open)
			}
		}
		// Directories and guests providers are never self-sign-up.
		for _, p := range []Provider{
			{Kind: "ldap", Directory: DirectoryConfig{Provision: true}},
			{Kind: "ad"},
			{Kind: "oidc", Policy: ProviderPolicy{Provisioning: "jit", Guests: true}},
		} {
			if open, _ := providerSignup(mode, p); open {
				t.Errorf("mode %s: %+v allows sign-up", mode, p)
			}
		}
	}
	// A Customers provider follows the same matrix, and its new customers
	// wait for approval unless the provider turned approval off.
	for mode, row := range want {
		for provisioning, open := range row {
			p := oidc(provisioning)
			p.Policy.Customers = true
			got, reason := providerSignup(mode, p)
			if got != open || !strings.Contains(reason, map[bool]string{true: "approves", false: "Only existing customers"}[open]) {
				t.Errorf("customers, mode %s, provisioning %q: open %v (%s), want %v", mode, provisioning, got, reason, open)
			}
			p.Policy.Approval = "none"
			if got, reason := providerSignup(mode, p); open && (!got || !strings.Contains(reason, "without approval")) {
				t.Errorf("customers without approval, mode %s: %v %s", mode, got, reason)
			}
		}
	}
	for mode, direct := range map[string]bool{"none": false, "direct": true, "sso": false, "both": true} {
		if directSignup(mode) != direct {
			t.Errorf("direct sign-up in %s", mode)
		}
	}
	for _, m := range signupModes {
		if validSignupMode(m) != nil {
			t.Errorf("%s refused", m)
		}
	}
	if validSignupMode("") == nil || validSignupMode("open") == nil {
		t.Error("unknown mode accepted")
	}
}

func TestLegacyRegistrationSwitch(t *testing.T) {
	// The old switch turns direct sign-up on or off and leaves providers.
	for _, c := range []struct {
		mode         string
		registration bool
		want         string
	}{
		{"none", true, "direct"}, {"none", false, "none"},
		{"direct", true, "direct"}, {"direct", false, "none"},
		{"sso", true, "both"}, {"sso", false, "sso"},
		{"both", true, "both"}, {"both", false, "sso"},
	} {
		if got := legacyMode(c.mode, c.registration); got != c.want {
			t.Errorf("%s + registration %v = %s, want %s", c.mode, c.registration, got, c.want)
		}
	}
}

// TestSignupMigration runs the migration on settings and providers from
// before sign-up modes, and checks that every path behaves as it did.
func TestSignupMigration(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.m.DB.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, registration := range []bool{false, true} {
		exec(`DELETE FROM auth_providers`)
		exec(`ALTER TABLE auth_settings ALTER COLUMN signup_mode DROP NOT NULL`)
		exec(`UPDATE auth_settings SET signup_mode=NULL,registration=$1`, registration)
		for name, row := range map[string][2]string{
			"follows": {"oidc", `{}`},
			"empty":   {"github", `{"provisioning":""}`},
			"jit":     {"oidc", `{"provisioning":"jit"}`},
			"invite":  {"saml", `{"provisioning":"invite"}`},
			"off":     {"oidc", `{"provisioning":"off"}`},
			"dir":     {"ldap", `{}`},
		} {
			exec(`INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled,directory,policy) VALUES(gen_random_uuid(),$1,$2,'https://'||$1,'c','',true,'{}',$3::jsonb)`, name, row[0], row[1])
		}
		exec(signupSchema)
		exec(signupSchema) // Running it again changes nothing.
		var mode string
		var stillRegistration bool
		if err := f.m.DB.QueryRow(ctx, `SELECT signup_mode,registration FROM auth_settings`).Scan(&mode, &stillRegistration); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "sso", true: "both"}[registration]
		if mode != want || stillRegistration != registration || directSignup(mode) != registration {
			t.Fatalf("registration %v: mode %s", registration, mode)
		}
		followed := map[bool]string{false: "invite", true: "jit"}[registration]
		for name, provisioning := range map[string]string{"follows": followed, "empty": followed, "jit": "jit", "invite": "invite", "off": "off", "dir": ""} {
			var got string
			if err := f.m.DB.QueryRow(ctx, `SELECT COALESCE(policy->>'provisioning','') FROM auth_providers WHERE name=$1`, name).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != provisioning {
				t.Errorf("registration %v: %s became %q, want %q", registration, name, got, provisioning)
			}
		}
	}
}

// TestSignupModes signs strangers in through OIDC providers under each
// mode, and checks the sign-in page and the direct form agree.
func TestSignupModes(t *testing.T) {
	f := fixture(t)
	// Fresh instances allow sign-up through providers that allow it.
	if s := decode[AuthSettings](t, f.call(t, "GET", "/api/authentication/settings", nil, f.admin, 200)); s.SignupMode != "sso" || s.Registration {
		t.Fatalf("default %+v", s)
	}
	idp := newIdP(t, f)
	open := idp.provider(t, "Authentik", ProviderPolicy{Provisioning: "jit"}, "")
	closed := idp.provider(t, "Keycloak", ProviderPolicy{Provisioning: "invite"}, "")
	setMode := func(mode string) AuthSettings {
		t.Helper()
		return decode[AuthSettings](t, f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", SignupMode: mode, Approval: false}, f.admin, 200))
	}
	status := func() (bool, map[string]bool) {
		t.Helper()
		s := decode[map[string]any](t, f.call(t, "GET", "/api/auth/status", nil, nil, 200))
		out := map[string]bool{}
		for _, x := range s["providers"].([]any) {
			p := x.(map[string]any)
			out[p["name"].(string)] = p["signup"].(bool)
		}
		return s["registration"].(bool), out
	}
	n := 0
	stranger := func() string { n++; return "stranger-" + string(rune('a'+n)) }
	for _, c := range []struct {
		mode           string
		direct, viaJIT bool
	}{
		{"none", false, false},
		{"direct", true, false},
		{"sso", false, true},
		{"both", true, true},
	} {
		s := setMode(c.mode)
		if s.SignupMode != c.mode || s.Registration != c.direct {
			t.Fatalf("saved %+v", s)
		}
		registration, signup := status()
		if registration != c.direct || signup["Authentik"] != c.viaJIT || signup["Keycloak"] {
			t.Fatalf("%s: status registration %v, signup %v", c.mode, registration, signup)
		}
		to, cookie := idp.signIn(t, open.ID, map[string]any{"sub": stranger()})
		if (cookie != nil) != c.viaJIT || (!c.viaJIT && to != "/?auth=not-provisioned") {
			t.Fatalf("%s: sign-up through Authentik: %s", c.mode, to)
		}
		if to, cookie = idp.signIn(t, closed.ID, map[string]any{"sub": stranger()}); cookie != nil || to != "/?auth=not-provisioned" {
			t.Fatalf("%s: invitation-only provider admitted a stranger: %s", c.mode, to)
		}
		f.call(t, "POST", "/api/auth/register", map[string]string{"username": "direct-" + c.mode, "password": testPassword}, nil, map[bool]int{false: 403, true: 201}[c.direct])
		// The provider list says the same, in words.
		for _, p := range decode[[]Provider](t, f.call(t, "GET", "/api/authentication/providers", nil, f.admin, 200)) {
			if p.Signup == nil || p.Signup.Reason == "" || p.Signup.Open != (p.ID == open.ID && c.viaJIT) {
				t.Fatalf("%s: %s reported %+v", c.mode, p.Name, p.Signup)
			}
		}
	}
	// People who already have an account keep signing in in every mode.
	setMode("sso")
	_, cookie := idp.signIn(t, open.ID, map[string]any{"sub": "returning"})
	setMode("none")
	if _, again := idp.signIn(t, open.ID, map[string]any{"sub": "returning"}); cookie == nil || again == nil {
		t.Fatal("an existing account was refused after sign-up closed")
	}
	// Older clients that send only registration toggle direct sign-up.
	setMode("sso")
	if s := decode[AuthSettings](t, f.call(t, "PUT", "/api/authentication/settings", map[string]any{"publicURL": "https://manage.example.org", "registration": true, "approval": false}, f.admin, 200)); s.SignupMode != "both" {
		t.Fatalf("legacy registration on: %+v", s)
	}
	if s := decode[AuthSettings](t, f.call(t, "PUT", "/api/authentication/settings", map[string]any{"publicURL": "https://manage.example.org", "registration": false, "approval": false}, f.admin, 200)); s.SignupMode != "sso" {
		t.Fatalf("legacy registration off: %+v", s)
	}
	f.call(t, "PUT", "/api/authentication/settings", map[string]any{"signupMode": "everyone"}, f.admin, 400)
}

// TestAccessHints suggests rule values from what sign-ins reported, and
// a rule written from them is tried against the last sign-in.
func TestAccessHints(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	p := idp.provider(t, "Authentik", ProviderPolicy{Provisioning: "jit"}, "groups")
	for sub, claims := range map[string]map[string]any{
		"ana":  {"groups": []any{"wemanageit_admin", "staff"}, "roles": []any{"ops"}, "amr": []any{"pwd"}},
		"ben":  {"groups": []any{"staff"}, "roles": []any{"ops", "audit"}},
		"cleo": {"groups": []any{"3f2a1b4c-0000-4000-8000-00000000abcd"}},
	} {
		claims["sub"] = sub
		claims["preferred_username"] = sub
		if _, c := idp.signIn(t, p.ID, claims); c == nil {
			t.Fatalf("%s not signed in", sub)
		}
	}
	h := decode[AccessHints](t, f.call(t, "GET", "/api/authentication/providers/"+p.ID+"/access-hints", nil, f.admin, 200))
	if h.GroupsClaim != "groups" || h.Sampled != 3 || len(h.Recent) != 3 {
		t.Fatalf("%+v", h)
	}
	values := map[string]map[string]int{}
	for _, c := range h.Claims {
		values[c.Claim] = map[string]int{}
		for _, v := range c.Values {
			values[c.Claim][v.Value] = v.People
		}
	}
	if h.Claims[0].Claim != "groups" || values["groups"]["staff"] != 2 || values["groups"]["wemanageit_admin"] != 1 || values["roles"]["ops"] != 2 || values["roles"]["audit"] != 1 {
		t.Fatalf("values %v", values)
	}
	if _, ok := values["amr"]; ok {
		t.Fatal("amr offered as a group")
	}
	// A rule on the roles claim, tried against ben's last sign-in.
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Conditions: []Condition{{Claim: "roles", Op: "contains", Values: []string{"ops"}}}, Role: "operator"}, f.admin, 200)
	var ben string
	for _, u := range h.Recent {
		if u.Username == "ben" {
			ben = u.UserID
		}
	}
	sim := decode[Simulation](t, f.call(t, "POST", "/api/authentication/mappings/simulate", SimulateInput{ProviderID: p.ID, UserID: ben}, f.admin, 200))
	if sim.Subject.Role != "operator" {
		t.Fatalf("try it: %+v", sim.Subject)
	}
	// Exact, case-sensitive matching: a typed value in another case does not match.
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "Staff", Role: "operator"}, f.admin, 200)
	sim = decode[Simulation](t, f.call(t, "POST", "/api/authentication/mappings/simulate", SimulateInput{ProviderID: p.ID, Groups: []string{"staff"}}, f.admin, 200))
	if sim.Subject.Role != "" {
		t.Fatalf("case-insensitive match: %+v", sim.Subject)
	}
	// IDs are recognized as IDs.
	if !looksLikeID("3f2a1b4c-0000-4000-8000-00000000abcd") || looksLikeID("wemanageit_admin") || looksLikeID("deadbeef") {
		t.Fatal("looksLikeID")
	}
}
