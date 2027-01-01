package chatops

import (
	"context"
	"log/slog"
	"slices"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The public status command answers anyone in the chat, linked or not, with
// what a public status page already shows. Nothing else is read, and nobody
// acts as anyone.

// PublicCommand is its setting. Page is the status page's ID, and Channels
// the IDs of the channels it answers in; none means everywhere the bot is.
type PublicCommand struct {
	On       bool     `json:"on"`
	Page     string   `json:"page"`
	Channels []string `json:"channels"`
}

// PublicPage is a public status page as it is now.
type PublicPage struct {
	Title, URL string
	// State is operational, maintenance, partial, major or something else,
	// and Words says it.
	State, Words string
	// Up and Down are the services that work and that do not; Other are the
	// rest, with their state.
	Up, Down, Other []string
	Incidents       []string
}

func (x PublicCommand) check() error {
	for _, id := range x.Channels {
		if !uuidPattern.MatchString(id) {
			return refuse(400, "Public status: channels are the IDs of listed channels")
		}
	}
	if (x.On || x.Page != "") && !uuidPattern.MatchString(x.Page) {
		return refuse(400, "Public status: choose a status page")
	}
	return nil
}

// publicIn says whether a connection's people have /status.
func (c Config) publicIn(x Connection) bool {
	return c.Public.On && x.tenant == tenant.Platform && (len(c.Public.Channels) == 0 ||
		slices.ContainsFunc(x.Channels, func(ch Channel) bool { return slices.Contains(c.Public.Channels, ch.ID) }))
}

// answersPublic says whether the command is one anyone may use here.
func (s *session) answersPublic(cmd parsed, linked bool) bool {
	if !s.cfg.publicIn(s.c) || (len(s.cfg.Public.Channels) > 0 && !slices.Contains(s.cfg.Public.Channels, s.ch.ID)) {
		return false
	}
	return cmd.name == "public" || (cmd.name == "status" && !linked)
}

func (s *session) publicStatus(ctx context.Context) {
	msg := Message{Title: "Status", Lines: []string{"The status could not be read. Try again shortly."}}
	outcome, detail := "failed", "the status page could not be read"
	if s.m.PublicStatus != nil {
		page, ok, err := s.m.PublicStatus(ctx, s.cfg.Public.Page)
		switch {
		case err != nil:
			slog.ErrorContext(ctx, "ChatOps: the public status could not be read", "error", err)
		case !ok:
			detail = "the status page is not published"
			msg.Lines = []string{"There is no public status page now."}
		default:
			outcome, detail = "done", ""
			msg = page.message()
		}
	}
	if s.m.allow(ctx, "public:"+digest(s.c.ID, s.e.UserID), 1) {
		s.m.record(ctx, s.c, s.e, platform.User{}, "public status", outcome, detail)
	}
	s.m.reply(ctx, s.c, s.e, msg)
}

func (x PublicPage) message() Message {
	msg := Message{Title: x.Title, Lines: []string{x.Words + "."}, Color: colors[map[string]string{"operational": "green", "major": "red", "partial": "amber", "maintenance": "amber"}[x.State]]}
	for _, t := range x.Incidents {
		if len(msg.Lines) == 6 {
			break
		}
		msg.Lines = append(msg.Lines, "🔔 "+clip(oneLine(t), 150))
	}
	if len(x.Down) > 0 {
		msg.Lines = append(msg.Lines, "❌ "+few(x.Down, 20))
	}
	if len(x.Other) > 0 {
		msg.Lines = append(msg.Lines, "⚠️ "+few(x.Other, 20))
	}
	if len(x.Up) > 0 {
		msg.Lines = append(msg.Lines, "✅ "+few(x.Up, 30))
	}
	if x.URL != "" {
		msg.Links = []Link{{"Open Status Page", x.URL}}
	}
	return msg
}
