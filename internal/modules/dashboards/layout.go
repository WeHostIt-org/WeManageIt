package dashboards

import (
	"fmt"
	"slices"
)

// Item places one widget on the grid: columns from the left, rows from the
// top, width in columns and height in rows (2.5rem each).
type Item struct {
	ID     string `json:"i"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	Hidden bool   `json:"hidden,omitempty"`
	Locked bool   `json:"locked,omitempty"`
}

// Layouts holds a layout for each breakpoint. lg (12 columns) is required;
// the others are kept only when someone arranged that width themselves,
// and are otherwise derived from lg by the browser.
type Layouts map[string][]Item

// Columns are each breakpoint's column count.
var Columns = map[string]int{"xl": 12, "lg": 12, "md": 8, "sm": 4, "xs": 1}

const maxRows = 2000

func (l Layouts) check(widgets []Widget) error {
	ids := map[string]Spec{}
	for _, w := range widgets {
		ids[w.ID], _ = spec(w.Type)
	}
	if len(widgets) > 0 && len(l["lg"]) == 0 {
		return fmt.Errorf("The wide layout (lg) must place every widget")
	}
	for bp, items := range l {
		cols, ok := Columns[bp]
		if !ok {
			return fmt.Errorf("There is no screen width %q; use xl, lg, md, sm or xs", bp)
		}
		seen := map[string]bool{}
		for _, it := range items {
			s, ok := ids[it.ID]
			if !ok {
				return fmt.Errorf("The %s layout places a widget that is not on the dashboard (%s)", bp, it.ID)
			}
			if seen[it.ID] {
				return fmt.Errorf("The %s layout places %s twice", bp, it.ID)
			}
			seen[it.ID] = true
			minW := min(s.MinW, cols)
			if it.X < 0 || it.Y < 0 || it.W < minW || it.X+it.W > cols || it.H < s.MinH || it.H > 60 || it.Y > maxRows {
				return fmt.Errorf("%s does not fit the %s layout: %s needs at least %d columns of %d and %d to 60 rows", it.ID, bp, s.Name, minW, cols, s.MinH)
			}
		}
		if bp == "lg" {
			for id := range ids {
				if !seen[id] {
					return fmt.Errorf("The wide layout (lg) does not place %s", id)
				}
			}
		}
	}
	return nil
}

// only keeps the items of the given widgets.
func (l Layouts) only(widgets []Widget) Layouts {
	out := Layouts{}
	for bp, items := range l {
		kept := []Item{}
		for _, it := range items {
			if slices.ContainsFunc(widgets, func(w Widget) bool { return w.ID == it.ID }) {
				kept = append(kept, it)
			}
		}
		out[bp] = kept
	}
	return out
}
