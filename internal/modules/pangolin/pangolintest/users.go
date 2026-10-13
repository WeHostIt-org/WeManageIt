package pangolintest

import (
	"net/http"
	"slices"
)

// User is an organization member. Pangolin keeps the user account
// globally; Orgs records which organizations it belongs to and its roles
// in each.
type User struct {
	ID       string
	Username string
	Email    string
	Name     string
	// Type is internal or oidc; IdpID names the identity provider.
	Type    string
	IdpID   string
	IdpName string
	// Roles in each organization.
	Roles map[string][]int
}

// userRoutes serve organization members and their roles. SingleRole
// answers as releases do that give each person one role: the add-role
// route does not exist and the user list carries roleId and roleName.
func (s *Server) userRoutes() []route {
	roleName := func(id int) string {
		for _, r := range s.RoleList {
			if r.RoleID == id {
				return r.Name
			}
		}
		return ""
	}
	find := func(id string) *User {
		for _, u := range s.Users {
			if u.ID == id {
				return u
			}
		}
		return nil
	}
	roleOrg := func(id int) string {
		for _, r := range s.RoleList {
			if r.RoleID == id {
				return r.Org
			}
		}
		return ""
	}
	return []route{
		{"GET", "/org/{orgId}/users", "listUsers", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			out := []map[string]any{}
			for _, u := range s.Users {
				roles, member := u.Roles[v["orgId"]]
				if !member {
					continue
				}
				row := map[string]any{"id": u.ID, "username": u.Username, "email": u.Email, "name": u.Name, "type": u.Type, "idpId": u.IdpID, "idpName": u.IdpName, "isOwner": false}
				if s.SingleRole {
					if len(roles) > 0 {
						row["roleId"], row["roleName"] = roles[0], roleName(roles[0])
					}
				} else {
					list := []map[string]any{}
					for _, id := range roles {
						list = append(list, map[string]any{"roleId": id, "roleName": roleName(id)})
					}
					row["roles"] = list
				}
				out = append(out, row)
			}
			return ok(map[string]any{"users": out, "pagination": map[string]any{"total": len(out), "pageSize": 1000, "page": 1}})
		}},
		{"DELETE", "/org/{orgId}/user/{userId}", "removeUser", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			u := find(v["userId"])
			if u == nil {
				return fail(404, "User not found")
			}
			if _, member := u.Roles[v["orgId"]]; !member {
				return fail(404, "User not in organization")
			}
			// Leaving an organization keeps the account and its other
			// memberships.
			delete(u.Roles, v["orgId"])
			return ok(nil)
		}},
		{"POST", "/user/{userId}/add-role/{roleId}", "addUserRole", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			if s.SingleRole {
				return fail(404, "Not found")
			}
			u, role := find(v["userId"]), atoi(v["roleId"])
			org := roleOrg(role)
			if u == nil || org == "" || !s.orgAccess(key, org) {
				return fail(404, "User or role not found")
			}
			if _, member := u.Roles[org]; !member {
				return fail(400, "User is not in the role's organization")
			}
			if !slices.Contains(u.Roles[org], role) {
				u.Roles[org] = append(u.Roles[org], role)
			}
			return ok(nil)
		}},
		{"DELETE", "/user/{userId}/remove-role/{roleId}", "removeUserRole", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			u, role := find(v["userId"]), atoi(v["roleId"])
			org := roleOrg(role)
			if u == nil || org == "" || !s.orgAccess(key, org) {
				return fail(404, "User or role not found")
			}
			roles := u.Roles[org]
			if !slices.Contains(roles, role) {
				return fail(404, "User does not have this role")
			}
			if len(roles) == 1 {
				return fail(400, "The user must keep at least one role in the organization")
			}
			u.Roles[org] = slices.DeleteFunc(slices.Clone(roles), func(r int) bool { return r == role })
			return ok(nil)
		}},
		{"POST", "/role/{roleId}/add/{userId}", "addUserRoleLegacy", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			u, role := find(v["userId"]), atoi(v["roleId"])
			org := roleOrg(role)
			if u == nil || org == "" || !s.orgAccess(key, org) {
				return fail(404, "User or role not found")
			}
			u.Roles[org] = []int{role}
			return ok(nil)
		}},
	}
}
