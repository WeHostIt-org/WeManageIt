package notify

import (
	"context"
	"net/http"
	"strings"

	"wemanageit/internal/platform"
)

// AddOns is the Add-Ons tab: installed plugins that add to Notifications,
// with what each adds and how much of it is in use, and the Core add-ons
// that run a notification service.
type AddOns struct {
	Plugins []AddOnPlugin `json:"plugins"`
	Core    []CoreAddOn   `json:"core"`
}

// AddOnPlugin is one installed notification plugin.
type AddOnPlugin struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Publisher  string `json:"publisher"`
	Version    string `json:"version"`
	Sources    int    `json:"sources"`
	Providers  int    `json:"providers"`
	EventTypes int    `json:"eventTypes"`
	Templates  int    `json:"templates"`
	// SourcesInUse and ChannelsInUse count the sources and Channels made
	// from the plugin, Trash left out.
	SourcesInUse  int `json:"sourcesInUse"`
	ChannelsInUse int `json:"channelsInUse"`
}

// CoreAddOn is a Core add-on that runs a notification service. State is
// the add-on's overall state (not-installed, pending, installing,
// installed, running or unhealthy).
type CoreAddOn struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	State       string `json:"state"`
}

// coreAddOns are the Core add-ons the tab lists.
var coreAddOns = []CoreAddOn{
	{ID: "apprise", Name: "Apprise", Description: "Runs an Apprise API, so one Apprise Channel reaches about 100 services."},
	{ID: "ntfy", Name: "ntfy", Description: "Runs your own ntfy server for push notifications to phones and desktops."},
}

func (m *Module) addOns(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	out := AddOns{Plugins: []AddOnPlugin{}, Core: []CoreAddOn{}}
	sources, err := m.countByPlugin(ctx, `SELECT kind,count(*) FROM notify_sources WHERE deleted_at IS NULL AND kind LIKE 'plugin:%' GROUP BY kind`)
	if err != nil {
		platform.Error(w, 500, "Could not read add-ons")
		return
	}
	channels, err := m.countByPlugin(ctx, `SELECT kind,count(*) FROM alerters WHERE deleted_at IS NULL AND kind LIKE 'plugin:%' GROUP BY kind`)
	if err != nil {
		platform.Error(w, 500, "Could not read add-ons")
		return
	}
	for _, p := range m.plugins(ctx) {
		out.Plugins = append(out.Plugins, AddOnPlugin{ID: p.ID, Name: p.Name, Publisher: p.Publisher, Version: p.Version,
			Sources: len(p.Notify.Sources), Providers: len(p.Notify.Providers), EventTypes: len(p.Notify.EventTypes), Templates: len(p.Notify.Templates),
			SourcesInUse: sources[p.ID], ChannelsInUse: channels[p.ID]})
	}
	for _, a := range coreAddOns {
		a.State = "not-installed"
		if m.AddOnState != nil {
			a.State = m.AddOnState(ctx, a.ID)
		}
		out.Core = append(out.Core, a)
	}
	platform.JSON(w, 200, out)
}

// countByPlugin sums counts of plugin:<plugin>:<id> kinds by plugin.
func (m *Module) countByPlugin(ctx context.Context, query string) (map[string]int, error) {
	rows, err := m.DB.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		parts := strings.SplitN(kind, ":", 3)
		if len(parts) == 3 {
			out[parts[1]] += n
		}
	}
	return out, rows.Err()
}
