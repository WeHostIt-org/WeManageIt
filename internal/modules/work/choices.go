package work

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// This file holds the priorities and resolutions issues use: the built-in
// ones, and what an administrator renamed, ordered, archived or added.

// schemaV28 lets a tenant have its own priorities and resolutions; null is
// the built-in list.
const schemaV28 = `
ALTER TABLE work_settings ADD COLUMN IF NOT EXISTS priorities jsonb, ADD COLUMN IF NOT EXISTS resolutions jsonb;
ALTER TABLE work_issues DROP CONSTRAINT IF EXISTS work_issues_priority_check;
ALTER TABLE work_issues DROP CONSTRAINT IF EXISTS work_issues_resolution_check;
ALTER TABLE work_issues ADD CONSTRAINT work_issues_priority_check CHECK(priority ~ '^[a-z0-9_]{1,40}$');
ALTER TABLE work_issues ADD CONSTRAINT work_issues_resolution_check CHECK(resolution ~ '^[a-z0-9_]{0,40}$');
INSERT INTO module_migrations VALUES('work',28) ON CONFLICT DO NOTHING;`

// Choice is one priority or resolution. Issues, queries and rules hold its
// ID, which never changes; an archived one is kept where it is used and no
// longer offered.
type Choice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Archived bool   `json:"archived"`
	BuiltIn  bool   `json:"builtIn"`
}

// Choices are the tenant's priorities, highest first, and resolutions.
type Choices struct {
	Priorities  []Choice `json:"priorities"`
	Resolutions []Choice `json:"resolutions"`
	Version     int      `json:"version"`
}

const maxChoices = 20

var choicePat = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

var choiceNames = map[string]string{"highest": "Highest", "high": "High", "medium": "Medium", "low": "Low", "lowest": "Lowest",
	"done": "Done", "wont_do": "Won't Do", "duplicate": "Duplicate", "cannot_reproduce": "Cannot Reproduce"}

func builtIn(ids []string) []Choice {
	out := []Choice{}
	for _, id := range ids {
		out = append(out, Choice{ID: id, Name: choiceNames[id], BuiltIn: true})
	}
	return out
}

// complete reads a stored list: whatever happened to it, the built-in
// choices are there, since alerts, imports and rules set them.
func complete(raw []byte, ids []string) []Choice {
	var list []Choice
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &list)
	}
	list = slices.DeleteFunc(list, func(c Choice) bool { return !choicePat.MatchString(c.ID) || c.Name == "" })
	for i := range list {
		list[i].BuiltIn = slices.Contains(ids, list[i].ID)
	}
	for _, c := range builtIn(ids) {
		if !slices.ContainsFunc(list, func(x Choice) bool { return x.ID == c.ID }) {
			list = append(list, c)
		}
	}
	return list
}

// choices reads the tenant's priorities and resolutions.
func (m *Module) choices(ctx context.Context) (Choices, error) {
	var p, r []byte
	c := Choices{}
	err := m.DB.QueryRow(ctx, `SELECT priorities,resolutions,version FROM work_settings WHERE tenant_id=$1`, tenantOf(ctx)).Scan(&p, &r, &c.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	c.Priorities, c.Resolutions = complete(p, Priorities), complete(r, Resolutions)
	return c, err
}

func idsOf(list []Choice, archived bool) []string {
	out := []string{}
	for _, c := range list {
		if archived || !c.Archived {
			out = append(out, c.ID)
		}
	}
	return out
}

// checkPriority checks a priority someone sets: one the tenant offers, or a
// built-in one, which alerts, imports and automation go on setting after it
// is archived.
func (m *Module) checkPriority(ctx context.Context, id string) error {
	c, err := m.choices(ctx)
	if err != nil {
		return err
	}
	if ids := idsOf(c.Priorities, false); !slices.Contains(ids, id) && !slices.Contains(Priorities, id) {
		return refuse(400, "priority must be one of "+strings.Join(ids, ", "))
	}
	return nil
}

func (m *Module) checkResolution(ctx context.Context, id string) error {
	c, err := m.choices(ctx)
	if err != nil {
		return err
	}
	if ids := idsOf(c.Resolutions, false); !slices.Contains(ids, id) && !slices.Contains(Resolutions, id) {
		return refuse(400, "resolution must be one of "+strings.Join(ids, ", "))
	}
	return nil
}

// usualPriority is what an issue gets when nobody chooses: medium, or the
// middle of the list where medium is archived.
func (m *Module) usualPriority(ctx context.Context) string {
	c, err := m.choices(ctx)
	ids := idsOf(c.Priorities, false)
	if err != nil || len(ids) == 0 || slices.Contains(ids, "medium") {
		return "medium"
	}
	return ids[len(ids)/2]
}

// byPriority is the SQL that sorts issues i by priority, highest first.
// The IDs are checked before they are written into the query.
func (m *Module) byPriority(ctx context.Context) string {
	ids := Priorities
	if m != nil && m.DB != nil {
		if c, err := m.choices(ctx); err == nil {
			ids = idsOf(c.Priorities, true)
		}
	}
	return "array_position(ARRAY['" + strings.Join(ids, "','") + "'],i.priority)"
}

func (m *Module) getChoices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if m.viewer(r).Limited {
		platform.Error(w, 404, "Not found")
		return
	}
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Choices")
		return
	}
	c, err := m.choices(ctx)
	if err != nil {
		fail(w, err, "Choices")
		return
	}
	platform.JSON(w, 200, c)
}

// checkChoices reads a new list over the one there is. Nothing is removed:
// what the list leaves out is refused, as issues may hold it.
func checkChoices(was, in []Choice, ids []string, what string) ([]Choice, error) {
	if len(in) > maxChoices {
		return nil, refuse(400, "At most 20 "+what)
	}
	names, seen, active := map[string]bool{}, map[string]bool{}, 0
	out := []Choice{}
	for _, c := range in {
		var err error
		if c.Name, err = line(c.Name, 40, "Name"); err != nil {
			return nil, err
		}
		if c.Name == "" || names[strings.ToLower(c.Name)] {
			return nil, refuse(400, "Give each of the "+what+" a name of its own")
		}
		names[strings.ToLower(c.Name)] = true
		if c.ID == "" {
			// A new one: its ID is made from its name.
			c.ID = strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(c.Name), "_"), "_")
			c.ID = Cut(c.ID, 30)
			taken := func(id string) bool {
				return id == "" || seen[id] || slices.ContainsFunc(was, func(x Choice) bool { return x.ID == id })
			}
			if taken(c.ID) {
				c.ID = strings.Trim(c.ID+"_"+strings.ReplaceAll(platform.ID(), "-", "")[:6], "_")
			}
		} else if !slices.ContainsFunc(was, func(x Choice) bool { return x.ID == c.ID }) {
			return nil, refuse(400, "The list names one that does not exist; leave the ID of a new one empty")
		}
		if seen[c.ID] {
			return nil, refuse(400, "The list names one twice")
		}
		seen[c.ID] = true
		c.BuiltIn = slices.Contains(ids, c.ID)
		if !c.Archived {
			active++
		}
		out = append(out, c)
	}
	for _, c := range was {
		if !seen[c.ID] {
			return nil, refuse(409, c.Name+" cannot be removed, as issues may use it; archive it instead")
		}
	}
	if active == 0 {
		return nil, refuse(400, "Keep at least one of the "+what)
	}
	return out, nil
}

func (m *Module) putChoices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only administrators change priorities and resolutions")
		return
	}
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Choices")
		return
	}
	var in Choices
	if !platform.Decode(w, r, &in) {
		return
	}
	was, err := m.choices(ctx)
	if err != nil {
		fail(w, err, "Choices")
		return
	}
	if in.Priorities, err = checkChoices(was.Priorities, in.Priorities, Priorities, "priorities"); err == nil {
		in.Resolutions, err = checkChoices(was.Resolutions, in.Resolutions, Resolutions, "resolutions")
	}
	if err != nil {
		fail(w, err, "Choices")
		return
	}
	p, _ := json.Marshal(in.Priorities)
	res, _ := json.Marshal(in.Resolutions)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_settings SET priorities=$3,resolutions=$4,version=version+1,updated_by=$5,updated_at=now() WHERE tenant_id=$1 AND version=$2`,
			tenantOf(ctx), in.Version, p, res, platform.CurrentUser(r).Username)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed the Work settings; reload them and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.choices.update", "work", "success", nil, map[string]any{"priorities": in.Priorities, "resolutions": in.Resolutions})
	})
	if err != nil {
		fail(w, err, "Choices")
		return
	}
	in.Version++
	platform.JSON(w, 200, in)
}
