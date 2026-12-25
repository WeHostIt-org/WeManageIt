package registries

import (
	"context"
	"net/http"
	"slices"

	"wemanageit/internal/platform"
)

// TokenHost lets a registry's credentials be sent to another host, where the
// registry says to sign in.
type TokenHost struct {
	Registry string `json:"registry"`
	Host     string `json:"host"`
}

// Settings are for every registry.
type Settings struct {
	// TokenHosts are the sign-in hosts besides each registry's own. The
	// well-known ones are there from the start.
	TokenHosts []TokenHost `json:"tokenHosts"`
	Version    int         `json:"version"`
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	s := Settings{TokenHosts: []TokenHost{}}
	if m.DB == nil {
		return s, nil
	}
	err := m.DB.QueryRow(ctx, `SELECT token_hosts,version FROM registry_settings`).Scan(&s.TokenHosts, &s.Version)
	return s, err
}

func (m *Module) tokenHost(ctx context.Context, registry, host string) (bool, error) {
	s, err := m.settings(ctx)
	return err == nil && slices.Contains(s.TokenHosts, TokenHost{registry, host}), err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the registry settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	list := []TokenHost{}
	for _, h := range in.TokenHosts {
		h.Registry, h.Host = normalize(h.Registry), normalize(h.Host)
		if !hostPattern.MatchString(h.Registry) || !hostPattern.MatchString(h.Host) || len(h.Registry) > 255 || len(h.Host) > 255 {
			platform.Error(w, 400, "A sign-in host is a registry and a host name, such as registry.example.com and git.example.com")
			return
		}
		if !slices.Contains(list, h) {
			list = append(list, h)
		}
	}
	if len(list) > 100 {
		platform.Error(w, 400, "At most 100 sign-in hosts")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the registry settings")
		return
	}
	defer tx.Rollback(ctx)
	before := Settings{}
	if err = tx.QueryRow(ctx, `SELECT token_hosts,version FROM registry_settings FOR UPDATE`).Scan(&before.TokenHosts, &before.Version); err != nil {
		platform.Error(w, 500, "Could not save the registry settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "Someone else changed the settings; reload and try again")
		return
	}
	after := Settings{TokenHosts: list, Version: in.Version + 1}
	if _, err = tx.Exec(ctx, `UPDATE registry_settings SET token_hosts=$1,version=$2`, list, after.Version); err == nil {
		// Named without the word token, whose values an audit entry redacts.
		hosts := func(s Settings) map[string]any {
			out := []string{}
			for _, h := range s.TokenHosts {
				out = append(out, h.Registry+" at "+h.Host)
			}
			return map[string]any{"signInHosts": out}
		}
		err = platform.AuditTx(ctx, tx, r, "registry.settings", "registries", "success", hosts(before), hosts(after))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the registry settings")
		return
	}
	platform.JSON(w, 200, after)
}
