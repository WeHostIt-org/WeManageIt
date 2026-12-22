package alerts

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// Recipients lists the Alerters that would deliver an alert, by the rules
// that deliver it, without sending anything. Alerters the alert names that
// would not deliver it are listed with the reason. Destinations are
// described, never quoted.
func (m *Module) Recipients(ctx context.Context, e Event) ([]platform.ReviewRecipient, error) {
	list, err := m.alerters(ctx, m.DB, true)
	if err != nil {
		return nil, err
	}
	out := []platform.ReviewRecipient{}
	for _, a := range list {
		sends, named := a.matches(e), slices.Contains(e.Route, a.ID)
		if !sends && !named {
			continue
		}
		reach, detail := audience(a)
		if !sends {
			detail = "Its minimum level is higher than this alert"
			if !a.Enabled {
				detail = "Paused: receives nothing until it is turned on"
			}
		}
		out = append(out, platform.ReviewRecipient{Name: a.Name, Kind: kindLabel(a.Kind), Reach: reach, Detail: detail})
	}
	return out, nil
}

func kindLabel(kind string) string {
	if l := builtinLabels[kind]; l != "" {
		return l
	}
	if k := kindOf(kind); k != nil && k.Label != "" {
		return k.Label
	}
	return kind
}

// audience says who can read what an Alerter sends: public when anyone
// can, private when it goes to named people or a signed-in service, and
// unknown when only the destination's own settings decide.
func audience(a Alerter) (reach, detail string) {
	group := builtinGroups[a.Kind]
	if k := kindOf(a.Kind); group == "" && k != nil {
		group = k.Group
	}
	d := a.Destination
	switch {
	case a.Kind == "email":
		if len(d.To) == 1 {
			return "private", "1 address"
		}
		return "private", fmt.Sprintf("%d addresses", len(d.To))
	case a.Kind == "telegram" && strings.HasPrefix(d.ChatID, "@"):
		return "public", "A public channel: anyone can read it"
	case a.Kind == "ntfy" && d.Token == "" && d.Password == "":
		where := ""
		if u, err := url.Parse(d.URL); err == nil && u.Hostname() != "" {
			where = " on " + u.Hostname()
		}
		return "public", "A topic without a sign-in" + where + ": anyone who knows its name can read it"
	case group == "chat":
		return "unknown", "Everyone in the channel sees it"
	case a.Kind == "webhook", a.Kind == "apprise", group == "automation", group == "":
		return "unknown", "The service that receives it decides who sees it"
	}
	return "private", ""
}
