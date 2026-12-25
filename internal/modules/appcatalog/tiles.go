package appcatalog

import "context"

// Tile is an installed app that asked for a tile on the Start page.
type Tile struct {
	Name, App, URL, Icon, EnvironmentID, MonitorID string
}

// Tiles lists the running apps with a tile and an address, by name. The
// Start page keeps those on servers its viewer may see.
func (m *Module) Tiles(ctx context.Context) ([]Tile, error) {
	list, err := m.installs(ctx, `WHERE i.state IN ('active','updating') AND i.url<>'' ORDER BY lower(i.name),i.id`)
	if err != nil {
		return nil, err
	}
	out := []Tile{}
	for _, i := range list {
		if !i.options.Tile {
			continue
		}
		t := Tile{Name: i.name, App: i.manifest.Name, URL: i.url, Icon: i.manifest.Icon, EnvironmentID: i.env}
		for _, s := range i.steps {
			if s.Key == "monitor" && s.State == "done" {
				t.MonitorID = s.Ref
			}
		}
		out = append(out, t)
	}
	return out, nil
}
