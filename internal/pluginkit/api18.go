package pluginkit

import (
	"slices"
	"strconv"
	"strings"
)

// Plugin API 18 adds events[].change: each event of the type is also a
// change in WeManageIt's change timeline (docs/PLUGINS.md, "Changes a
// plugin reports"), beside the ones WeManageIt records itself. The
// timeline shows the event's title, its time, who made it (the event's
// actor) and the Server it names; never its message or data.

// EventChange says that an event type reports a change.
type EventChange struct {
	// Area is what the change touches, one of ChangeAreas; plugins when
	// empty.
	Area string `json:"area"`
}

// ChangeAreas are the areas a plugin's changes may be in.
var ChangeAreas = []string{"deployments", "restarts", "upgrades", "automation", "firewall", "secrets", "backups", "cloud", "access", "monitoring", "settings", "plugins", "other"}

// api18Problems checks what API 18 adds.
func (m *Manifest) api18Problems(bad func(string, ...any)) {
	for _, e := range m.Events {
		if e.Change == nil {
			continue
		}
		w := "event " + strconv.Quote(e.ID)
		if m.API < 18 {
			bad("%s: change needs api 18", w)
		}
		if !slices.Contains(ChangeAreas, e.Change.Area) {
			bad("%s: change.area is one of %s", w, strings.Join(ChangeAreas, ", "))
		}
	}
}
