package work

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// This file is the workflow action that changes the issues related to the
// one a transition moved: its parent, its children or issues linked to it.

// relatedMark in an action's chain says a related issue's change led to it.
// Such a change never changes its own related issues, so two workflows
// cannot answer each other for ever.
const relatedMark = "related"

// maxRelated bounds the issues one action changes.
const maxRelated = 50

var relatedKinds = []string{"parent", "children", "links"}

type relatedKey struct{}

// checkRelated checks an update_related action: which issues, and either a
// field to set or a status to move to.
func (m *Module) checkRelated(ctx context.Context, s *Step, statuses map[string]Status, field func(string, []string) error) error {
	if !slices.Contains(relatedKinds, s.Relation) {
		return fmt.Errorf("relation must be parent, children or links")
	}
	if s.Relation == "links" {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_link_types WHERE tenant_id=$1 AND id::text=$2)`, tenantOf(ctx), s.LinkTypeID).Scan(&ok)
		if !uuidPattern.MatchString(s.LinkTypeID) || !ok {
			return fmt.Errorf("unknown link type")
		}
		if !slices.Contains([]string{"", "outward", "inward"}, s.Direction) {
			return fmt.Errorf("direction must be outward, inward or empty for both")
		}
	}
	if (s.Field == "") == (s.StatusID == "") {
		return fmt.Errorf("choose a field to set or a status to move to, not both")
	}
	if s.StatusID != "" {
		if _, ok := statuses[s.StatusID]; !ok {
			return fmt.Errorf("unknown status")
		}
		return nil
	}
	if err := field(s.Field, setFields); err != nil {
		return err
	}
	if s.Field == "priority" && !slices.Contains(Priorities, s.Value) {
		return fmt.Errorf("priority must be one of %s", strings.Join(Priorities, ", "))
	}
	return nil
}

// relatedIssues lists the related issues a person sees, at most maxRelated
// and one more.
func (m *Module) relatedIssues(ctx context.Context, v Viewer, issueID string, s Step) ([]string, error) {
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return nil, err
	}
	args := []any{tenantOf(ctx), issueID, browseIDs(cans)}
	cond := `i.id=(SELECT parent_id FROM work_issues WHERE tenant_id=$1 AND id::text=$2)`
	switch s.Relation {
	case "children":
		cond = `i.parent_id::text=$2`
	case "links":
		args = append(args, s.LinkTypeID, s.Direction)
		cond = `EXISTS(SELECT 1 FROM work_links l WHERE l.tenant_id=$1 AND l.type_id::text=$4 AND
 (($5<>'inward' AND l.source_id::text=$2 AND l.target_id=i.id) OR ($5<>'outward' AND l.target_id::text=$2 AND l.source_id=i.id)))`
	}
	rows, err := m.DB.Query(ctx, `SELECT i.id::text FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id::text=ANY($3) AND i.deleted_at IS NULL AND i.archived_at IS NULL AND `+
		cond+` AND `+v.sees("i")+` ORDER BY i.number LIMIT `+strconv.Itoa(maxRelated+1), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// updateRelated changes the related issues as the person who used the
// transition, through the API: their rights, each project's rules and each
// issue's workflow decide.
func (m *Module) updateRelated(ctx context.Context, actor, issueID string, s Step) (string, string) {
	u, ok := m.principal(ctx, actor)
	if !ok {
		return "skipped", "related issues skipped: the person who used the transition may no longer act here"
	}
	ctx = context.WithValue(platform.WithUser(platform.WithoutFlowRun(ctx), u), relatedKey{}, true)
	r, _ := http.NewRequestWithContext(ctx, "POST", "http://core/api/work", nil)
	ids, err := m.relatedIssues(ctx, m.viewer(r), issueID, s)
	if err != nil {
		return "failed", "related issues were not changed: they could not be read"
	}
	more := len(ids) > maxRelated
	if more {
		ids = ids[:maxRelated]
	}
	left := 0
	for _, id := range ids {
		if !m.changeRelated(ctx, r, id, s) {
			left++
		}
	}
	switch {
	case left > 0:
		return "failed", fmt.Sprintf("%d of %d related issues were not changed: rights, their workflow or their fields did not allow it", left, len(ids))
	case more:
		return "failed", fmt.Sprintf("only the first %d related issues were changed", maxRelated)
	}
	return "done", ""
}

// changeRelated changes one issue; false says it was left as it is.
func (m *Module) changeRelated(ctx context.Context, r *http.Request, id string, s Step) bool {
	path := "/api/work/issues/" + id
	var x Issue
	if m.read(ctx, r, path, &x) != nil {
		return false
	}
	if s.StatusID != "" {
		if x.StatusID == s.StatusID {
			return true
		}
		var list Transitions
		if m.read(ctx, r, path+"/transitions", &list) != nil {
			return false
		}
		// The plainest way there: no approval, nothing left to fill in.
		i := slices.IndexFunc(list.Transitions, func(t AvailableTransition) bool {
			return t.ToID == s.StatusID && !t.Approval && len(t.Missing) == 0
		})
		if i < 0 {
			return false
		}
		code, _, err := m.callJSON(ctx, r, "POST", path+"/transition", map[string]any{"transition": list.Transitions[i].ID, "revision": x.Revision})
		return err == nil && code == 200
	}
	body := map[string]any{"revision": x.Revision}
	switch id, custom := strings.CutPrefix(s.Field, "cf:"); {
	case custom:
		raw := json.RawMessage(s.Value)
		if s.Value == "" {
			raw = json.RawMessage("null")
		} else if !json.Valid(raw) {
			raw, _ = json.Marshal(s.Value)
		}
		body["fields"] = map[string]json.RawMessage{id: raw}
	case s.Field == "labels":
		if s.Value == "" || slices.Contains(x.Labels, s.Value) {
			return true
		}
		body["labels"] = append(slices.Clone(x.Labels), s.Value)
	case s.Field == "remainingEstimate":
		n, err := strconv.Atoi(s.Value)
		if err != nil {
			return false
		}
		body[s.Field] = n
	default:
		body[s.Field] = s.Value
	}
	code, _, err := m.callJSON(ctx, r, "PUT", path, body)
	return err == nil && code == 200
}
