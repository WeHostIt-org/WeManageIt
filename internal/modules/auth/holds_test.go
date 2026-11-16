package auth

import "testing"

// TestIdentityAdministratorGrantsOnlyWhatTheyHold covers H-2: a delegated
// identity administrator could create a service account they own, give it
// a template with rights they lack, mint a key and use it. Service
// accounts they own count as theirs, and nobody delegated grants rights,
// permissions or roles beyond their own.
func TestIdentityAdministratorGrantsOnlyWhatTheyHold(t *testing.T) {
	p := newPermFixture(t)
	iID, _ := p.addUser(t, "ida", "viewer")
	otherID, _ := p.addUser(t, "olive", "viewer")
	roles := decode[[]RoleTemplate](t, p.call(t, "GET", "/api/iam/roles", nil, p.admin, 200))
	var identity string
	for _, r := range roles {
		if r.Name == "Identity administrator" {
			identity = r.ID
		}
	}
	p.call(t, "POST", "/api/iam/roles/"+identity+"/assignments", map[string]string{"principal": "user:" + iID}, p.admin, 200)
	ida := findCookie(t, p.login(t, "ida", 200), "wmi_session")

	// A service account above their own role is refused; one at it is not.
	p.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "puppet-op", "purpose": "automation", "role": "operator", "ownerId": iID, "status": "active"}, ida, 403)
	puppet := decode[ServiceAccount](t, p.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "puppet", "purpose": "automation", "role": "viewer", "ownerId": iID, "status": "active"}, ida, 200))

	// A template with rights they lack cannot be made, nor permissions
	// they lack granted, to anyone.
	p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "P", "rights": []string{"infrastructure.admin", "backup.delete"}}, ida, 403)
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + otherID, "kind": "server", "target": "*", "level": "write"}, ida, 403)
	// An administrator's template is not theirs to hand out either.
	strong := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Strong", "rights": []string{"infrastructure.admin"}}, p.admin, 200))
	p.call(t, "POST", "/api/iam/roles/"+strong.ID+"/assignments", map[string]string{"principal": "user:" + otherID}, ida, 403)
	p.call(t, "POST", "/api/iam/roles/"+strong.ID+"/assignments", map[string]string{"principal": "user:" + puppet.ID}, ida, 403)

	// The service account they own is theirs: no grants to it at all, even
	// of things they hold. Other people still are theirs to manage.
	weak := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Weak", "rights": []string{}}, p.admin, 200))
	p.call(t, "POST", "/api/iam/roles/"+weak.ID+"/assignments", map[string]string{"principal": "user:" + puppet.ID}, ida, 403)
	p.call(t, "POST", "/api/iam/roles/"+weak.ID+"/assignments", map[string]string{"principal": "user:" + otherID}, ida, 200)

	// An administrator gives the account a right; its owner may no longer
	// mint keys for it.
	p.call(t, "POST", "/api/iam/roles/"+strong.ID+"/assignments", map[string]string{"principal": "user:" + puppet.ID}, p.admin, 200)
	p.call(t, "POST", "/api/iam/service-accounts/"+puppet.ID+"/keys", map[string]any{"name": "k", "days": 1}, ida, 403)
}
