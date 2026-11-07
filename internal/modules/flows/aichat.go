package flows

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/modules/routes"
)

// Chat nodes start a run for each message of a chat: the hosted page at
// /chat/<path>, or the widget a site embeds with /chat-widget.js. The
// route (surface chat, routes/chat.go) streams the run's reply back as
// server-sent events. A public chat runs as whoever last saved the Flow,
// as Webhook and Form runs do; a signed-in chat runs as the person
// chatting, who needs run access to the Flow (PrepareTrigger checks that
// for whoever the route starts the run as), and their sessions are their
// own: the session ID is prefixed with their user ID.

const (
	chatType       = "trigger.chat"
	maxChatMessage = 32 << 10
	maxSessionID   = 200
)

func init() { registerNode(chatTrigger{}) }

type chatTrigger struct{}

func (chatTrigger) Spec() NodeSpec {
	return NodeSpec{Type: chatType, Version: 1, Title: "Chat", Group: "trigger", Trigger: true, Mode: "once", Icon: "message-square", Docs: "flow-nodes/chat-trigger.md",
		Description: "Starts the Flow for each chat message, from its page at /chat/<path> or a site's chat widget; the item is chatInput and sessionId.",
		Parameters: []ParamSpec{
			{Name: "path", Label: "Path", Type: "string", Required: true, Description: "The chat's address below /chat, such as /ops-assistant."},
			{Name: "title", Label: "Title", Type: "string", Default: "Ask WeManageIt"},
			{Name: "welcome", Label: "Welcome message", Type: "markdown", Default: "Hello. What can I help you with?"},
			{Name: "placeholder", Label: "Placeholder", Type: "string", Default: "Type a message"},
			{Name: "auth", Label: "Who may chat", Type: "options", Options: []string{"user", "none"}, Default: "user",
				Description: "Signed-in users, who chat as themselves, or anyone with the link or widget, who chats as the Flow's owner."},
			{Name: "allowedOrigins", Label: "Allowed origins", Type: "string", ShowWhen: show("auth", "none"),
				Description: "Sites that may embed the widget, such as https://status.example.com, separated by commas. Empty allows only this server's own page."},
		}}
}
func (chatTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }
func (chatTrigger) Check(n *Node, problem func(string, ...any)) {
	path := strings.ToLower(strings.Trim(paramString(n, "path"), "/ "))
	if _, err := routes.CleanPath(paramString(n, "path")); err != nil || path == "" || strings.Contains(path, ":") {
		problem("give a path such as /ops-assistant, of letters, digits, . _ ~ and -")
	} else if path == "widget.js" || path == "messages" || strings.HasSuffix(path, "/messages") {
		problem("/chat/widget.js and paths ending in /messages are taken; choose another path")
	}
	checkOption(n, "auth", []string{"user", "none"}, problem)
	if utf8.RuneCountInString(paramString(n, "title")) > 100 || utf8.RuneCountInString(paramString(n, "welcome")) > 2000 || utf8.RuneCountInString(paramString(n, "placeholder")) > 100 {
		problem("keep the title and placeholder to 100 characters and the welcome message to 2000")
	}
	if _, err := chatOrigins(n); err != nil {
		problem("allowed origins: %v", err)
	}
}
func (chatTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) { return one(c.input0()), nil }

// chatOrigins are the sites a public chat's widget may run on.
func chatOrigins(n *Node) ([]string, error) {
	var out []string
	for _, o := range strings.FieldsFunc(paramString(n, "allowedOrigins"), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
			return nil, fmt.Errorf("%s is not an origin such as https://example.com", o)
		}
		out = append(out, u.Scheme+"://"+strings.ToLower(u.Host))
	}
	if len(out) > 20 {
		return nil, errors.New("allow at most 20 origins")
	}
	return out, nil
}

// chatItem is the item a chat message gives the Chat node.
func chatItem(req map[string]any) (map[string]any, error) {
	body, _ := req["body"].(map[string]any)
	msg, _ := body["message"].(string)
	session, _ := body["sessionId"].(string)
	msg = strings.TrimSpace(msg)
	switch {
	case msg == "":
		return nil, errors.New("Send a message")
	case len(msg) > maxChatMessage:
		return nil, errors.New("Send a message of up to 32 KiB")
	case session == "" || len(session) > maxSessionID || strings.ContainsAny(session, "\r\n\x00"):
		return nil, errors.New("Send the chat's session ID")
	}
	item := map[string]any{"chatInput": msg, "sessionId": session}
	if u, ok := req["user"].(map[string]any); ok {
		item["sessionId"] = str(u["id"]) + ":" + session
		item["user"] = u
	}
	return item, nil
}

// Chat describes a Chat node's chat, for its page and widget.
func (m *Module) Chat(ctx context.Context, flowID, nodeID string) (map[string]any, error) {
	_, n, err := m.triggerNode(ctx, flowID, nodeID)
	if err != nil || n.Type != chatType {
		return nil, errors.New("This chat is not available")
	}
	origins, _ := chatOrigins(n)
	if origins == nil {
		origins = []string{}
	}
	title := strings.TrimSpace(paramString(n, "title"))
	if title == "" {
		title = "Chat"
	}
	return map[string]any{"title": title, "welcome": paramString(n, "welcome"), "placeholder": orName(paramString(n, "placeholder"), "Type a message"),
		"public": optionOr(n, "auth", "user") == "none", "allowedOrigins": origins}, nil
}
