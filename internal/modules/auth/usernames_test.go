package auth

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestProfileClaimPrecedence(t *testing.T) {
	oidc := Provider{Kind: "oidc"}
	for _, c := range []struct {
		name   string
		p      Provider
		claims map[string]any
		user   string
		claim  string
	}{
		{"preferred_username first", oidc, map[string]any{"preferred_username": "kyle", "email": "k.handy@example.org", "name": "Kyle Handy"}, "kyle", "preferred_username"},
		{"email local part", oidc, map[string]any{"email": "k.handy@example.org", "name": "Kyle Handy"}, "k.handy", "email"},
		{"short local part uses the whole address", oidc, map[string]any{"email": "kh@example.org"}, "kh@example.org", "email"},
		{"name", oidc, map[string]any{"name": "Kyle Handy", "nickname": "kh-nick"}, "Kyle Handy", "name"},
		{"nickname", oidc, map[string]any{"nickname": "kylo"}, "kylo", "nickname"},
		{"blank and too short skipped", oidc, map[string]any{"preferred_username": "  ", "email": "", "name": "K", "nickname": "kylo"}, "kylo", "nickname"},
		{"nothing usable", oidc, map[string]any{"sub": "123", "name": "K"}, "", ""},
		{"configured claim first", Provider{Kind: "oidc", Policy: ProviderPolicy{UsernameClaim: "upn"}}, map[string]any{"upn": "kyle.handy", "preferred_username": "kyle"}, "kyle.handy", "upn"},
		{"configured claim missing falls back", Provider{Kind: "oidc", Policy: ProviderPolicy{UsernameClaim: "upn"}}, map[string]any{"preferred_username": "kyle"}, "kyle", "preferred_username"},
		{"saml uid before mail", Provider{Kind: "saml"}, map[string]any{"uid": "alice", "mail": "alice.a@example.org"}, "alice", "uid"},
		{"saml mail local part", Provider{Kind: "saml"}, map[string]any{"mail": "alice.a@example.org"}, "alice.a", "mail"},
		{"github login only", Provider{Kind: "github", Policy: ProviderPolicy{UsernameClaim: "name"}}, map[string]any{"login": "octocat", "name": "Mona"}, "octocat", "login"},
	} {
		got := profileFromClaims(c.p, c.claims)
		if got.Username != c.user || got.UsernameClaim != c.claim {
			t.Errorf("%s: got %q from %q, want %q from %q", c.name, got.Username, got.UsernameClaim, c.user, c.claim)
		}
	}
	// A configured claim may be a path into an object.
	if got := profileFromClaims(Provider{Kind: "oidc", Policy: ProviderPolicy{UsernameClaim: "ext.login"}}, map[string]any{"ext": map[string]any{"login": "kyle.h"}}); got.Username != "kyle.h" || got.UsernameClaim != "ext.login" {
		t.Errorf("nested claim: %+v", got)
	}
}

func TestProfileEmailAndName(t *testing.T) {
	oidc := Provider{Kind: "oidc"}
	got := profileFromClaims(oidc, map[string]any{"email": "kyle@example.org", "email_verified": true, "given_name": "Kyle", "family_name": "Handy"})
	if got.Email != "kyle@example.org" || got.EmailClaim != "email" || got.DisplayName != "Kyle Handy" {
		t.Fatalf("%+v", got)
	}
	for _, v := range []any{false, "false", "FALSE"} {
		got = profileFromClaims(oidc, map[string]any{"email": "kyle@example.org", "email_verified": v})
		if got.Email != "" || !got.EmailUnverified {
			t.Fatalf("unverified %v used: %+v", v, got)
		}
	}
	// A missing email_verified claim is not a refusal; an invalid address is not used.
	if got = profileFromClaims(oidc, map[string]any{"email": "kyle@example.org"}); got.Email != "kyle@example.org" {
		t.Fatalf("%+v", got)
	}
	if got = profileFromClaims(oidc, map[string]any{"email": "Kyle <kyle@example.org>"}); got.Email != "" {
		t.Fatalf("display-form address used: %+v", got)
	}
	if got = profileFromClaims(Provider{Kind: "oidc", Policy: ProviderPolicy{EmailClaim: "mail"}}, map[string]any{"email": "a@example.org", "mail": "b@example.org"}); got.Email != "b@example.org" {
		t.Fatalf("configured email claim ignored: %+v", got)
	}
	if got = profileFromClaims(Provider{Kind: "github"}, map[string]any{"login": "octocat", "email": "o@example.org"}); got.Email != "" {
		t.Fatalf("GitHub email read: %+v", got)
	}
	long := strings.Repeat("é", 100)
	if got = profileFromClaims(oidc, map[string]any{"name": long}); len([]rune(got.DisplayName)) != 80 {
		t.Fatalf("display name not capped at 80 characters: %d", len([]rune(got.DisplayName)))
	}
}

func TestSanitizeUsername(t *testing.T) {
	for in, want := range map[string]string{
		"kyle":                  "kyle",
		"  kyle  ":              "kyle",
		"ky\nle":                "ky le",
		"ky\x00\r\n\tle":        "ky le",
		"Kyle   Handy":          "Kyle Handy",
		"ab":                    "",
		"\x00\x01a":             "",
		strings.Repeat("a", 80): strings.Repeat("a", 64),
		strings.Repeat("é", 40): strings.Repeat("é", 32),
		"bad\xffbyte":           "bad byte",
	} {
		got := sanitizeUsername(in)
		if got != want {
			t.Errorf("sanitize %q = %q, want %q", in, got, want)
		}
		if got != "" && (len(got) < 3 || len(got) > 64 || strings.ContainsAny(got, "\r\n\x00")) {
			t.Errorf("sanitize %q broke the username rules: %q", in, got)
		}
	}
}

// fakeNames answers uniqueUsername's lookups from a set of names.
type fakeNames map[string]bool

type fakeRow bool

func (r fakeRow) Scan(dest ...any) error { *dest[0].(*bool) = bool(r); return nil }
func (f fakeNames) Query(context.Context, string, ...any) (pgx.Rows, error) {
	panic("not used")
}
func (f fakeNames) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	return fakeRow(f[strings.ToLower(args[0].(string))])
}

func TestUniqueUsername(t *testing.T) {
	ctx := context.Background()
	taken := fakeNames{"kyle": true, "kyle-2": true}
	if got, _ := uniqueUsername(ctx, taken, "Kyle", nil); got != "Kyle-3" {
		t.Fatalf("case-insensitive collision: %q", got)
	}
	if got, _ := uniqueUsername(ctx, taken, "alice", map[string]bool{"alice": true}); got != "alice-2" {
		t.Fatalf("reserved name reused: %q", got)
	}
	if got, _ := uniqueUsername(ctx, taken, "alice", nil); got != "alice" {
		t.Fatalf("free name suffixed: %q", got)
	}
	// A suffix never pushes a name past 64 bytes.
	base := strings.Repeat("a", 64)
	got, _ := uniqueUsername(ctx, fakeNames{base: true}, base, nil)
	if got != strings.Repeat("a", 62)+"-2" {
		t.Fatalf("long name: %q (%d)", got, len(got))
	}
	// After a hundred taken names a random suffix is used.
	many := fakeNames{"bob": true}
	for i := 2; i <= 100; i++ {
		many["bob-"+strconv.Itoa(i)] = true
	}
	if got, _ = uniqueUsername(ctx, many, "bob", nil); !strings.HasPrefix(got, "bob-") || len(got) != len("bob-")+8 {
		t.Fatalf("random suffix: %q", got)
	}
	if generatedUsername("oidc", "6d3ec33c-f1b3-4f02-9a1b-123456789abc") != "oidc-6d3ec33cf1b34f02" {
		t.Fatal(generatedUsername("oidc", "6d3ec33c-f1b3-4f02-9a1b-123456789abc"))
	}
}

func TestUsernameClaimPolicy(t *testing.T) {
	for _, c := range []struct {
		kind string
		p    ProviderPolicy
		ok   bool
	}{
		{"oidc", ProviderPolicy{UsernameClaim: "preferred_username", EmailClaim: "email", SyncProfile: true}, true},
		{"saml", ProviderPolicy{UsernameClaim: "uid", EmailClaim: "mail"}, true},
		{"google", ProviderPolicy{UsernameClaim: "email"}, true},
		{"oidc", ProviderPolicy{UsernameClaim: "bad claim"}, false},
		{"oidc", ProviderPolicy{EmailClaim: "e\nmail"}, false},
		{"github", ProviderPolicy{UsernameClaim: "name"}, false},
		{"github", ProviderPolicy{SyncProfile: true}, false},
		{"ldap", ProviderPolicy{EmailClaim: "mail"}, false},
	} {
		err := c.p.normalize(c.kind)
		if (err == nil) != c.ok {
			t.Errorf("%s %+v: %v", c.kind, c.p, err)
		}
	}
}

// TestSSOAccountNames signs people in through a SAML identity provider
// (uid and mail attributes) and checks names, collisions, that nothing is
// linked by name or email, profile updates and renaming generated names.
func TestSSOAccountNames(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", Registration: false, Approval: false}, f.admin, 200)
	ti := newTestIdP(t, f)
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", map[string]any{"name": "Shibboleth", "kind": "saml", "enabled": true,
		"samlMetadataUrl": ti.server.URL + "/metadata", "policy": map[string]any{"provisioning": "jit"}}, f.admin, 200))
	signIn := func(nameID string) string {
		t.Helper()
		form, cookie := ti.login(t, p.ID, nameID, nil)
		w := f.finish(t, f.post(t, p.ID, form), cookie)
		if w.Header().Get("Location") != "/?auth=success" {
			t.Fatalf("%s: %s", nameID, w.Header().Get("Location"))
		}
		return f.me(t, findCookie(t, w, "wmi_session"))["id"]
	}
	account := func(id string) (username, email string) {
		t.Helper()
		if err := f.m.DB.QueryRow(ctx, `SELECT username,email FROM users WHERE id::text=$1`, id).Scan(&username, &email); err != nil {
			t.Fatal(err)
		}
		return
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := f.m.DB.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}

	// The username and email come from the uid and mail attributes.
	alice := signIn("alice")
	if name, email := account(alice); name != "alice" || email != "alice@example.org" {
		t.Fatalf("alice: %q %q", name, email)
	}

	// A local account already called Bob, with bob@example.org: the SAML
	// bob gets a new account, bob-2 without that address, and Bob is not
	// linked or changed.
	bob := decode[map[string]string](t, f.call(t, "POST", "/api/users", map[string]string{"username": "Bob", "password": testPassword, "role": "viewer"}, f.admin, 201))["id"]
	f.call(t, "PUT", "/api/users/"+bob+"/email", map[string]string{"email": "bob@example.org"}, f.admin, 200)
	samlBob := signIn("bob")
	if samlBob == bob {
		t.Fatal("linked to an existing account by username or email")
	}
	if name, email := account(samlBob); name != "bob-2" || email != "" {
		t.Fatalf("bob: %q %q", name, email)
	}
	if name, email := account(bob); name != "Bob" || email != "bob@example.org" || count(`SELECT count(*) FROM auth_identities WHERE user_id::text=$1`, bob) != 0 {
		t.Fatalf("local Bob changed: %q %q", name, email)
	}
	// The next sign-in lands on the same account by subject; the name stays.
	if again := signIn("bob"); again != samlBob {
		t.Fatalf("second sign-in: %s, want %s", again, samlBob)
	}
	if name, _ := account(samlBob); name != "bob-2" {
		t.Fatalf("renamed at sign-in: %q", name)
	}

	// Profile updates are off by default, then refresh the email at each
	// sign-in, never with an address another account holds.
	f.m.DB.Exec(ctx, `UPDATE users SET email='old@example.org' WHERE id::text=$1`, alice)
	signIn("alice")
	if _, email := account(alice); email != "old@example.org" {
		t.Fatalf("profile changed with updates off: %q", email)
	}
	if _, err := f.m.DB.Exec(ctx, `UPDATE auth_providers SET policy=policy||'{"syncProfile":true}' WHERE id::text=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	signIn("alice")
	if _, email := account(alice); email != "alice@example.org" || count(`SELECT count(*) FROM audit WHERE action='user.profile.sync' AND resource=$1`, alice) != 1 {
		t.Fatalf("profile not updated: %q", email)
	}
	signIn("bob")
	if _, email := account(samlBob); email != "" {
		t.Fatalf("took another account's address: %q", email)
	}

	// Rename from last sign-in: alice still carries a generated name and
	// "alice" is now taken (in another case); bob-2 was named by hand; a
	// generated-name account without recorded claims is skipped.
	generated := generatedUsername("saml", alice)
	f.m.DB.Exec(ctx, `UPDATE users SET username=$2 WHERE id::text=$1`, alice, generated)
	f.call(t, "POST", "/api/users", map[string]string{"username": "ALICE", "password": testPassword, "role": "viewer"}, f.admin, 201)
	f.m.DB.Exec(ctx, `UPDATE users SET username='Robert' WHERE id::text=$1`, samlBob)
	ghost := "00000000-0000-4000-8000-0000000000aa"
	ghostName := generatedUsername("saml", ghost)
	if _, err := f.m.DB.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'','viewer')`, ghost, ghostName); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject) VALUES(gen_random_uuid(),$1,$2,'ghost')`, ghost, p.ID); err != nil {
		t.Fatal(err)
	}
	plan := decode[RenamePlan](t, f.call(t, "GET", "/api/authentication/providers/"+p.ID+"/renames", nil, f.admin, 200))
	if len(plan.Renames) != 1 || plan.Renames[0].From != generated || plan.Renames[0].To != "alice-2" || plan.Renames[0].Claim != "uid" || plan.Applied {
		t.Fatalf("preview: %+v", plan)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].From != ghostName || plan.Skipped[0].Reason == "" {
		t.Fatalf("skipped: %+v", plan.Skipped)
	}
	if name, _ := account(alice); name != generated {
		t.Fatal("preview renamed an account")
	}
	plan = decode[RenamePlan](t, f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/renames", nil, f.admin, 200))
	if !plan.Applied || len(plan.Renames) != 1 {
		t.Fatalf("apply: %+v", plan)
	}
	if name, _ := account(alice); name != "alice-2" {
		t.Fatalf("not renamed: %q", name)
	}
	if name, _ := account(samlBob); name != "Robert" {
		t.Fatalf("hand-set name changed: %q", name)
	}
	var outcome string
	if err := f.m.DB.QueryRow(ctx, `SELECT outcome FROM audit WHERE action='user.rename' AND resource=$1`, alice).Scan(&outcome); err != nil || !strings.Contains(outcome, generated) || !strings.Contains(outcome, "alice-2") {
		t.Fatalf("rename not audited with the old name: %q %v", outcome, err)
	}
	// Nothing is left to rename.
	if again := decode[RenamePlan](t, f.call(t, "GET", "/api/authentication/providers/"+p.ID+"/renames", nil, f.admin, 200)); len(again.Renames) != 0 {
		t.Fatalf("renamed twice: %+v", again)
	}
}

// An administrator gives a recreated account its name back: the deleted
// account gives it up, and what each of them did follows its own account.
func TestAdministratorRenamesAccounts(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.m.DB.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	name := func(id string) (s string) {
		t.Helper()
		if err := f.m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return
	}
	path := func(id string) string { return "/api/users/" + id + "/username" }
	oldID, _ := f.addUser(t, "corayzy", "viewer")
	newID, session := f.addUser(t, "corayzy-2", "operator")
	otherID, _ := f.addUser(t, "wanda", "viewer")
	exec(`CREATE TABLE t_actions(updated_by text,run_as text,editors text[],bypass_users text[],title text);
CREATE TABLE t_rules(principal_kind text,principal_name text);
CREATE TABLE registries(username text)`)
	exec(`INSERT INTO t_actions VALUES('corayzy','corayzy-2',NULL,'{wanda,corayzy-2}','corayzy-2'),('corayzy-2','wanda',NULL,'{corayzy}','corayzy')`)
	exec(`INSERT INTO t_rules VALUES('user','corayzy-2'),('group','corayzy-2')`)
	exec(`INSERT INTO registries VALUES('corayzy-2')`)
	exec(`INSERT INTO audit(actor,action,resource,outcome,actor_id) VALUES('corayzy-2','thing.save','x','success',$1)`, newID)
	closed := ""
	f.m.Terminals = func(name string, close bool) int { closed = name; return 1 }

	// Refused: not an administrator, a name in use (in any case), bad names,
	// and a deleted account's name without saying so.
	f.call(t, "PUT", path(newID), map[string]any{"username": "corey"}, session, 403)
	f.call(t, "PUT", path(newID), map[string]any{"username": "WANDA"}, f.admin, 409)
	f.call(t, "PUT", path(newID), map[string]any{"username": "corayzy", "takeFromDeleted": true}, f.admin, 409)
	for _, bad := range []string{"", "ab", "scim:x", "System", strings.Repeat("a", 65)} {
		f.call(t, "PUT", path(newID), map[string]any{"username": bad}, f.admin, 400)
	}
	f.call(t, "PUT", path("00000000-0000-4000-8000-0000000000aa"), map[string]any{"username": "corey"}, f.admin, 404)
	f.call(t, "DELETE", "/api/authentication/users/"+oldID, nil, f.admin, 200)
	f.call(t, "PUT", path(newID), map[string]any{"username": "corayzy"}, f.admin, 409)
	if name(newID) != "corayzy-2" || name(oldID) != "corayzy" {
		t.Fatal("a refused rename changed a name")
	}

	out := decode[UsernameChange](t, f.call(t, "PUT", path(newID), map[string]any{"username": " corayzy ", "takeFromDeleted": true}, f.admin, 200))
	if out != (UsernameChange{Username: "corayzy", Previous: "corayzy-2", Released: "corayzy-deleted"}) || closed != "corayzy-2" {
		t.Fatalf("renamed: %+v, terminals of %q closed", out, closed)
	}
	if name(newID) != "corayzy" || name(oldID) != "corayzy-deleted" {
		t.Fatalf("names: %q and %q", name(newID), name(oldID))
	}
	var got string
	if err := f.m.DB.QueryRow(ctx, `SELECT string_agg(concat_ws(' ',updated_by,run_as,bypass_users::text,title),'; ' ORDER BY title DESC)
 ||'; '||(SELECT string_agg(principal_kind||' '||principal_name,', ' ORDER BY principal_kind) FROM t_rules)||'; '||(SELECT username FROM registries) FROM t_actions`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "corayzy-deleted corayzy {wanda,corayzy} corayzy-2; corayzy wanda {corayzy-deleted} corayzy; group corayzy-2, user corayzy; corayzy-2"; got != want {
		t.Fatalf("records:\n%s\nwant\n%s", got, want)
	}

	// The session goes on under the new name, which also signs in; the
	// audit trail keeps the old one and the account's page still shows it.
	if me := f.me(t, session); me["username"] != "corayzy" {
		t.Fatalf("session: %v", me)
	}
	f.login(t, "corayzy-2", 401)
	f.login(t, "corayzy", 200)
	a := decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+newID+"/access", nil, f.admin, 200))
	seen := map[string]bool{}
	for _, h := range a.History {
		seen[h.Actor+" "+h.Action] = true
	}
	if !seen["corayzy-2 thing.save"] || !seen["administrator user.rename"] {
		t.Fatalf("history: %+v", a.History)
	}

	// Only the case changes; a second account of that name is not needed.
	f.call(t, "PUT", path(otherID), map[string]any{"username": "Wanda"}, f.admin, 200)
	if name(otherID) != "Wanda" {
		t.Fatal("case not changed")
	}

	// A SCIM connector's accounts are named at the identity provider.
	exec(`WITH c AS (INSERT INTO auth_scim_connectors(id,name,token_digest) VALUES(gen_random_uuid(),'Okta','x') RETURNING id)
 INSERT INTO auth_scim_users(connector_id,user_id) SELECT id,$1 FROM c`, otherID)
	f.call(t, "PUT", path(otherID), map[string]any{"username": "wendy"}, f.admin, 409)
}
