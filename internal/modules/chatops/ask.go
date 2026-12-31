package chatops

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// The AI Assistant in chat. It answers as the linked person, under the AI
// policy and permission rules, and only reads.

// Asked is the assistant's answer. Conversation is where it is kept.
type Asked struct{ Text, Note, By, Conversation string }

const (
	// askTime is how long an answer may take, and askAgain how long after
	// one a question goes on in the same conversation.
	askTime  = 4 * time.Minute
	askAgain = 30 * time.Minute
	// askRoom is how much of an answer chat shows; the page has all of it.
	askRoom = 1500
)

// asks says whether a command is a question for the assistant.
func (p parsed) asks() bool {
	if p.own != nil {
		return p.own.Kind == "shortcut" && strings.HasPrefix(p.own.Reply+" ", "ask ")
	}
	return p.name == "ask"
}

// ask has the assistant answer. A question soon after another in the same
// channel goes on in the same conversation.
func (s *session) ask(ctx context.Context, args []string) (Message, error) {
	question := strings.TrimSpace(strings.Join(args, " "))
	if question == "" {
		return Message{}, refuse(400, "Use ask <question>, such as ask why did web-01 alert last night?")
	}
	if s.m.Ask == nil {
		return Message{}, refuse(404, "The AI Assistant is not available here.")
	}
	select {
	case s.m.asking <- struct{}{}:
		defer func() { <-s.m.asking }()
	default:
		return Message{}, refuse(429, "The assistant is answering others now. Try again shortly.")
	}
	if s.e.Token == "" {
		// Discord shows by itself that an answer is on its way.
		s.m.reply(ctx, s.c, s.e, Message{Title: "One Moment", Lines: []string{"The assistant is looking into it."}})
	}
	var conversation string
	err := s.m.DB.QueryRow(ctx, `SELECT asked FROM chatops_links WHERE tenant_id=$1 AND id::text=$2 AND asked_channel=$3 AND asked_at>$4`, tenantOf(ctx), s.link, s.e.ChannelID, s.m.now().Add(-askAgain)).Scan(&conversation)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Message{}, err
	}
	got, err := s.m.Ask(tenant.AsPlatform(ctx), s.u, conversation, question)
	if err != nil {
		return Message{}, err
	}
	if _, err := s.m.DB.Exec(ctx, `UPDATE chatops_links SET asked=$3,asked_channel=$4,asked_at=$5 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), s.link, got.Conversation, s.e.ChannelID, s.m.now()); err != nil {
		return Message{}, err
	}
	msg := Message{Title: "AI Assistant", Links: s.appLink(ctx, "Open Conversation", "AI assistant")}
	msg.Lines = spoken(got.Text)
	if got.Note != "" {
		msg.Lines = append(msg.Lines, got.Note+".")
	}
	msg.Lines = append(msg.Lines, "Written by "+got.By+". It can be wrong.")
	return msg, nil
}

var (
	mdLink = regexp.MustCompile(`!?\[([^\]]*)\]\([^)\s]*\)`)
	mdHead = regexp.MustCompile(`(?m)^#{1,6}\s+`)
)

// spoken writes a reply as plain lines: links keep their words, and marks
// that chat platforms read differently go.
func spoken(text string) []string {
	text = mdHead.ReplaceAllString(mdLink.ReplaceAllString(text, "$1"), "")
	text = strings.NewReplacer("**", "", "__", "", "```", "").Replace(text)
	var out []string
	for l := range strings.SplitSeq(clip(strings.TrimSpace(text), askRoom), "\n") {
		if l = strings.TrimRight(l, " \r\t"); l != "" {
			out = append(out, l)
		}
	}
	return out
}
