package auth

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// AccessHints helps an administrator write a provider's access rules from
// what people actually reported, so values are picked, not typed: the
// list-valued claims seen at recent sign-ins with each value and how many
// people reported it, the recorded groups, and the recent sign-ins a rule
// can be tried against.
type AccessHints struct {
	// GroupsClaim is the claim (or directory attribute) read as groups.
	GroupsClaim string       `json:"groupsClaim"`
	Claims      []ClaimHints `json:"claims"`
	Recent      []RecentUser `json:"recent"`
	// Incomplete counts recent sign-ins whose group list was incomplete;
	// Unread those with no group list recorded yet.
	Incomplete int `json:"incomplete"`
	Unread     int `json:"unread"`
	// Sampled is how many recent sign-ins were read.
	Sampled int `json:"sampled"`
}

// ClaimHints is one claim that carried a list (or the groups claim) and
// the values people reported in it.
type ClaimHints struct {
	Claim  string       `json:"claim"`
	Values []ValueCount `json:"values"`
	// LooksLikeIDs is set when most values are GUIDs or long hexadecimal
	// identifiers (Entra ID sends group object IDs, not names).
	LooksLikeIDs bool `json:"looksLikeIds"`
}

type ValueCount struct {
	Value  string `json:"value"`
	People int    `json:"people"`
}

type RecentUser struct {
	UserID    string     `json:"userId"`
	Username  string     `json:"username"`
	LastLogin *time.Time `json:"lastLogin"`
}

// Claims that are lists but say nothing about groups or roles.
var notAccessClaims = []string{"aud", "amr", "auth_methods", "_claim_names", "_claim_sources", "acr_values", "scope"}

func (m *Module) accessHints(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT u.id::text,u.username,i.last_login,i.groups,i.claims,i.groups_at IS NOT NULL,i.groups_state FROM auth_identities i JOIN users u ON u.id=i.user_id
 WHERE i.provider_id=$1 ORDER BY i.last_login DESC NULLS LAST LIMIT 200`, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read recent sign-ins")
		return
	}
	defer rows.Close()
	hints := AccessHints{GroupsClaim: p.Directory.Groups, Claims: []ClaimHints{}, Recent: []RecentUser{}}
	counts := map[string]map[string]int{}
	add := func(claim, value string) {
		if value == "" || len(value) > 512 {
			return
		}
		if counts[claim] == nil {
			counts[claim] = map[string]int{}
		}
		counts[claim][value]++
	}
	for rows.Next() {
		var u RecentUser
		var groups []string
		var sealed, state string
		var read bool
		if err = rows.Scan(&u.UserID, &u.Username, &u.LastLogin, &groups, &sealed, &read, &state); err != nil {
			platform.Error(w, 500, "Could not read recent sign-ins")
			return
		}
		hints.Sampled++
		if len(hints.Recent) < 20 {
			hints.Recent = append(hints.Recent, u)
		}
		switch {
		case state == "incomplete":
			hints.Incomplete++
		case !read:
			hints.Unread++
		}
		if p.Directory.Groups != "" {
			for _, g := range groups {
				add(p.Directory.Groups, g)
			}
		}
		for name, v := range m.openClaims(sealed) {
			if slices.Contains(notAccessClaims, name) || name == p.Directory.Groups {
				continue
			}
			list, ok := v.([]any)
			if !ok {
				continue
			}
			for _, e := range list {
				if s, ok := e.(string); ok {
					add(name, s)
				}
			}
		}
	}
	if err = rows.Err(); err != nil {
		platform.Error(w, 500, "Could not read recent sign-ins")
		return
	}
	// The last test sign-in counts too, so a provider can be set up
	// before anyone has signed in through it.
	if t := p.Health.Test; t != nil && t.OK && p.Directory.Groups != "" {
		for _, g := range t.Groups {
			if counts[p.Directory.Groups][g] == 0 {
				add(p.Directory.Groups, g)
			}
		}
	}
	for claim, values := range counts {
		h := ClaimHints{Claim: claim, Values: []ValueCount{}}
		ids := 0
		for v, n := range values {
			h.Values = append(h.Values, ValueCount{Value: v, People: n})
			if looksLikeID(v) {
				ids++
			}
		}
		sort.Slice(h.Values, func(i, j int) bool {
			if h.Values[i].People != h.Values[j].People {
				return h.Values[i].People > h.Values[j].People
			}
			return h.Values[i].Value < h.Values[j].Value
		})
		if len(h.Values) > 200 {
			h.Values = h.Values[:200]
		}
		h.LooksLikeIDs = ids*2 > len(values)
		hints.Claims = append(hints.Claims, h)
	}
	// The groups claim first, then by name.
	sort.Slice(hints.Claims, func(i, j int) bool {
		a, b := hints.Claims[i].Claim == p.Directory.Groups, hints.Claims[j].Claim == p.Directory.Groups
		if a != b {
			return a
		}
		return hints.Claims[i].Claim < hints.Claims[j].Claim
	})
	platform.JSON(w, 200, hints)
}

// looksLikeID reports a GUID or a long hexadecimal identifier, the shape
// of group object IDs rather than display names.
func looksLikeID(v string) bool {
	if uuidText.MatchString(strings.ToLower(v)) {
		return true
	}
	if len(v) < 24 {
		return false
	}
	for _, c := range strings.ToLower(v) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c == '-') {
			return false
		}
	}
	return true
}
