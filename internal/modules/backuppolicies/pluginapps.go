package backuppolicies

import (
	"context"
	"path"
	"slices"

	"wemanageit/internal/imageref"
	"wemanageit/internal/pluginkit"
)

// AppBackup is the backup state of a container that runs one of a plugin's
// apps, and of each named volume it mounts (plugin API 24). The container
// is as protected as its weakest mount.
type AppBackup struct {
	App    string    `json:"app"`
	Server AppServer `json:"server"`
	PluginCoveredResource
	Volumes []PluginCoveredResource `json:"volumes"`
}

// AppServer is the server a container runs on.
type AppServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AppBackups is the backup state of every container that runs one of apps.
func AppBackups(ctx context.Context, m *Module, apps []pluginkit.App) ([]AppBackup, error) {
	c, err := CoverageOf(ctx, m, nil)
	if err != nil {
		return nil, err
	}
	return appBackups(c, apps), nil
}

func appBackups(c PluginCoverage, apps []pluginkit.App) []AppBackup {
	out := []AppBackup{}
	for _, s := range c.Servers {
		for _, r := range s.Resources {
			if r.Kind != "container" {
				continue
			}
			i := slices.IndexFunc(apps, func(a pluginkit.App) bool { return runsApp(a, r) })
			if i < 0 {
				continue
			}
			b := AppBackup{App: apps[i].ID, Server: AppServer{s.ID, s.Name}, PluginCoveredResource: r, Volumes: []PluginCoveredResource{}}
			for _, v := range s.Resources {
				if v.Kind == "volume" && slices.Contains(r.volumes, v.Name) {
					b.Volumes = append(b.Volumes, v)
				}
			}
			out = append(out, b)
		}
	}
	return out
}

// runsApp says whether a container is of an app: in its Compose project
// and of one of its images, where the app names them.
func runsApp(a pluginkit.App, r PluginCoveredResource) bool {
	if a.Project == "" && len(a.Images) == 0 {
		return false
	}
	if a.Project != "" {
		if ok, _ := path.Match(a.Project, r.project); !ok || r.project == "" {
			return false
		}
	}
	name, _, _ := imageref.Split(r.image)
	return len(a.Images) == 0 || slices.ContainsFunc(a.Images, func(p string) bool {
		ok, _ := path.Match(p, name)
		return ok
	})
}
