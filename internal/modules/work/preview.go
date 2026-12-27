package work

import (
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// RulesPreviewInput asks what one person could do under a set of rules,
// saved or not.
type RulesPreviewInput struct {
	UserID string `json:"userId"`
	Rules  []Rule `json:"rules"`
}

// RightTrace is one permission with the rules that decide it.
type RightTrace struct {
	Permission string `json:"permission"`
	Allowed    bool   `json:"allowed"`
	// Why names what decided it.
	Why string `json:"why"`
}

// RulesPreview is what a person could do in a project.
type RulesPreview struct {
	Name   string       `json:"name"`
	Rights []RightTrace `json:"rights"`
}

// permissionNames are the wide permissions as People and Access names them.
var permissionNames = map[string]string{"edit": "Edit Issues", "comment": "Comment"}

func (r Rule) label() string {
	switch {
	case r.PrincipalKind == "everyone":
		return "everyone signed in"
	case r.PrincipalKind == "group" && r.PrincipalName == "":
		return "one of their groups"
	case r.PrincipalKind == "role":
		return "the role " + r.PrincipalName
	case r.PrincipalKind == "group":
		return "the group " + r.PrincipalName
	case r.PrincipalName == "":
		return "this person"
	}
	return r.PrincipalName
}

// trace explains Evaluate: it takes the answer from it, and only adds the
// reason, so a preview never says something else than Core does.
func trace(v Viewer, leadID string, rules []Rule) []RightTrace {
	can := Evaluate(v, leadID, rules)
	matched, denied := []Rule{}, ""
	for _, r := range rules {
		if !r.matches(v) {
			continue
		}
		matched = append(matched, r)
		if r.Deny && denied == "" {
			denied = r.label()
		}
	}
	gives := func(p string) string {
		for _, r := range matched {
			if slices.Contains(r.Permissions, p) {
				return r.label()
			}
		}
		return ""
	}
	// The wide permission a rule gives this one in, and who by.
	within := func(p string) (string, string) {
		for wide, parts := range permissionParts {
			if slices.Contains(parts, p) && gives(wide) != "" {
				return wide, gives(wide)
			}
		}
		return "", ""
	}
	// What someone holds on issues of their own.
	own := func(p string) string {
		kinds := []string{}
		for _, r := range rules {
			if onIssue(r.PrincipalKind) && can.OnIssue(v, []Rule{r}, v.UserID, v.UserID)[p] {
				kinds = append(kinds, map[string]string{"reporter": "they reported", "assignee": "assigned to them"}[r.PrincipalKind])
			}
		}
		slices.Sort(kinds)
		return strings.Join(kinds, " or ")
	}
	why := func(p string) string {
		switch {
		case v.Limited:
			return "This kind of account holds no project rights"
		case v.Admin:
			return "Administrators hold every right"
		case leadID != "" && leadID == v.UserID:
			return "The project's lead holds every right"
		case denied != "":
			return "Denied by the rule for " + denied
		case len(matched) == 0:
			return "No rule applies to this person"
		case can[p] && gives(p) != "":
			return "Given by the rule for " + gives(p)
		case can[p] && gives("administer") == "":
			wide, by := within(p)
			return "Included in " + permissionNames[wide] + ", given by the rule for " + by
		case can[p]:
			return "Included in Administer, given by the rule for " + gives("administer")
		case !can["browse"] && gives(p) != "":
			return "Needs Browse, which no rule gives"
		case own(p) != "":
			return "Only on issues " + own(p)
		}
		return "No rule that applies gives it"
	}
	out := make([]RightTrace, 0, len(Permissions))
	for _, p := range Permissions {
		out = append(out, RightTrace{Permission: p, Allowed: can[p], Why: why(p)})
	}
	return out
}

// previewRules answers what a person could do under the rules sent, which
// are not saved: project administrators check a change before they make it.
func (m *Module) previewRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators preview its rules")
		return
	}
	var in RulesPreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Rules) > 200 {
		platform.Error(w, 400, "At most 200 rules")
		return
	}
	members, err := m.roleMembers(ctx, m.DB, p.ID)
	if err != nil {
		fail(w, err, "Roles")
		return
	}
	for i, x := range in.Rules {
		if x.PrincipalKind == "role" {
			in.Rules[i].members = members[p.ID][x.PrincipalID]
		}
	}
	name, ok := m.person(ctx, in.UserID)
	if !ok {
		platform.Error(w, 400, "Choose a person of this workspace")
		return
	}
	u := platform.User{ID: in.UserID, Username: name}
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1`, in.UserID).Scan(&u.Role); err != nil {
		fail(w, err, "Person")
		return
	}
	platform.JSON(w, 200, RulesPreview{Name: name, Rights: trace(m.viewerOf(ctx, u), p.LeadID, in.Rules)})
}
