package alerts

import (
	"context"
	"errors"
	"regexp"
)

var chatChannelID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// The chatops kind posts through a ChatOps connection's bot (package
// chatops), so messages have buttons, a thread that follows the alert, and
// are edited when it resolves. The bot's secrets stay with the connection.
func init() {
	RegisterKind(&Kind{Name: "chatops", Label: "ChatOps Channel", Group: "chat", Format: "text",
		Fields: []KindField{{Key: "channel", Label: "Channel", Type: "chat-channel", Required: true, Hint: "A channel listed in a ChatOps connection. Messages get buttons there when the channel allows alert actions."}},
		Validate: func(f map[string]string) error {
			if !chatChannelID.MatchString(f["channel"]) {
				return errors.New("Choose a channel of a ChatOps connection")
			}
			return nil
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			if m.ChatPost == nil {
				return errors.New("ChatOps is not available here")
			}
			return m.ChatPost(ctx, f["channel"], n)
		}})
}
