package auth

import "testing"

// TestLogoutEndsARotatedSession: a token replaced a moment ago (a role
// change or a step-up rotates it) still works for a minute, so signing out
// with it must end the session, under both tokens.
func TestLogoutEndsARotatedSession(t *testing.T) {
	f := fixture(t)
	id, old := f.addUser(t, "lena", "viewer")
	f.call(t, "PUT", "/api/authentication/users/"+id+"/role", map[string]string{"role": "operator"}, f.admin, 200)
	next := renewed(f.call(t, "GET", "/api/probe", nil, old, 200), old)
	if next.Value == old.Value {
		t.Fatal("no rotation after a role change")
	}
	f.call(t, "GET", "/api/probe", nil, old, 200)
	f.call(t, "POST", "/api/auth/logout", nil, old, 200)
	f.call(t, "GET", "/api/probe", nil, next, 401)
	f.call(t, "GET", "/api/probe", nil, old, 401)

	// Signing out with the new token ends it too, and the old one with it.
	id, old = f.addUser(t, "lena2", "viewer")
	f.call(t, "PUT", "/api/authentication/users/"+id+"/role", map[string]string{"role": "operator"}, f.admin, 200)
	next = renewed(f.call(t, "GET", "/api/probe", nil, old, 200), old)
	f.call(t, "POST", "/api/auth/logout", nil, next, 200)
	f.call(t, "GET", "/api/probe", nil, old, 401)
	f.call(t, "GET", "/api/probe", nil, next, 401)
}
