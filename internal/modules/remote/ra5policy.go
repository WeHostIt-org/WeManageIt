package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"wemanageit/internal/platform"

	"wemanageit/internal/modules/changes"
)

// Calendar is what Remote Access needs from the Change Calendar.
type Calendar interface {
	WindowsOn(ctx context.Context, ids []string, t time.Time) (map[string]bool, error)
	Frozen(ctx context.Context, serverID string) (string, error)
	Windows(ctx context.Context) ([]changes.Window, error)
}

var extension = regexp.MustCompile(`^[a-z0-9][a-z0-9_+-]{0,15}$`)

// validateRA5 checks a policy's RA5 settings: the command policy, blocked
// extensions and Change Calendar windows.
func (m *Module) validateRA5(ctx context.Context, p *Policy) error {
	if p.Commands == nil {
		p.Commands = []CommandInput{}
	}
	if len(p.Commands) > maxCommandRules {
		return fmt.Errorf("Use at most %d command rules", maxCommandRules)
	}
	for i := range p.Commands {
		c := &p.Commands[i]
		c.Pattern = strings.TrimSpace(c.Pattern)
		c.Action = strings.ToLower(strings.TrimSpace(c.Action))
		if c.Pattern == "" || len(c.Pattern) > maxCommandPattern {
			return fmt.Errorf("Enter each command pattern, up to %d characters", maxCommandPattern)
		}
		if _, err := regexp.Compile(c.Pattern); err != nil {
			return fmt.Errorf("The command pattern %q is not a valid regular expression", c.Pattern)
		}
		if c.Action != "allow" && c.Action != "deny" && c.Action != "alert" {
			return errors.New("Choose allow, deny or alert for each command rule")
		}
	}
	exts := []string{}
	for _, e := range p.BlockedExtensions {
		e = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), "."))
		if e == "" {
			continue
		}
		if !extension.MatchString(e) {
			return fmt.Errorf("Enter file extensions such as exe or ps1, without dots or spaces: %q", e)
		}
		if !slices.Contains(exts, e) {
			exts = append(exts, e)
		}
	}
	if len(exts) > maxExtensions {
		return fmt.Errorf("Block at most %d file extensions", maxExtensions)
	}
	p.BlockedExtensions = exts
	ids := []string{}
	for _, w := range p.ChangeWindows {
		w = strings.ToLower(strings.TrimSpace(w))
		if w != "" && !slices.Contains(ids, w) {
			ids = append(ids, w)
		}
	}
	if len(ids) > maxChangeWindows {
		return fmt.Errorf("Name at most %d Change Calendar windows", maxChangeWindows)
	}
	if len(ids) > 0 {
		if m == nil || m.Calendar == nil {
			return errors.New("The Change Calendar is not available here")
		}
		list, err := m.Calendar.Windows(ctx)
		if err != nil {
			return errors.New("Could not read the Change Calendar")
		}
		for _, id := range ids {
			if !slices.ContainsFunc(list, func(w changes.Window) bool { return w.ID == id }) {
				return errors.New("Choose Change Calendar windows that exist and are enabled")
			}
		}
	}
	p.ChangeWindows = ids
	return nil
}

// frozen says why a change freeze closes a Server to the gate's person
// now, cached per Server for the gate's life; a calendar that cannot say
// closes it.
func (g *gate) frozen(ctx context.Context, m *Module, envID string) string {
	g.mu.Lock()
	why, seen := g.freeze[envID]
	g.mu.Unlock()
	if seen {
		return why
	}
	if m == nil || m.Calendar == nil {
		why = "The Change Calendar is not available, and a policy closes connections during change freezes"
	} else if reason, err := m.Calendar.Frozen(ctx, envID); err != nil {
		why = "Could not check the Change Calendar, and a policy closes connections during change freezes"
	} else if reason != "" {
		why = "A change freeze covers this Server: " + reason
	}
	g.mu.Lock()
	if g.freeze == nil {
		g.freeze = map[string]string{}
	}
	g.freeze[envID] = why
	g.mu.Unlock()
	return why
}

// listChangeWindows lists the Change Calendar windows a policy may name,
// for the policy editor (administrators).
func (m *Module) listChangeWindows(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators edit access policies")
		return
	}
	if m == nil || m.Calendar == nil {
		platform.JSON(w, 200, []changes.Window{})
		return
	}
	list, err := m.Calendar.Windows(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Change Calendar")
		return
	}
	platform.JSON(w, 200, list)
}
