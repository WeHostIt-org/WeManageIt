package chatops

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
)

// Field is a fact under a message, such as its server.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// render writes a design's template; ok is false when it cannot be written
// or says nothing.
func render(src string, data map[string]any) (string, bool) {
	t, err := alerts.CompileTemplate("chatops", src)
	if err != nil {
		return "", false
	}
	out, err := alerts.RunTemplate(t, data)
	out = strings.TrimSpace(out)
	return out, err == nil && out != ""
}

// dress gives a message its design. One that fails leaves the message as it
// was, so nothing is lost to a mistake in a template.
func (c Config) dress(kind string, msg Message, data map[string]any) Message {
	d, ok := c.Messages[kind]
	if !ok {
		return msg
	}
	out := msg
	if d.Title != "" {
		title, ok := render(d.Title, data)
		if !ok {
			return msg
		}
		out.Title = clip(oneLine(title), 250)
	}
	if text := strings.TrimSpace(d.Text); text != "" && text != "{{.body}}" {
		body, ok := render(d.Text, data)
		if !ok {
			return msg
		}
		out.Lines, out.Code = strings.Split(clip(body, 1500), "\n"), false
		// Nobody confirms something the message does not say.
		if kind == "confirm" {
			for _, l := range msg.Lines {
				if !strings.Contains(body, l) {
					out.Lines = append(out.Lines, l)
				}
			}
		}
	}
	out.Color, out.Compact = colors[d.Color], d.Compact
	return out
}

func alertData(a alerts.Alert, zone *time.Location) map[string]any {
	at := a.StartedAt
	return map[string]any{"title": a.Title, "body": a.Message, "severity": a.Level, "id": a.ID, "receivedAt": at.In(zone).Format("Jan 2, 3:04 PM MST"),
		"subject": map[string]any{"name": subjectOf(a), "kind": a.ResourceKind}}
}

func subjectOf(a alerts.Alert) string {
	if a.Environment != "" {
		return a.Environment
	}
	return a.ResourceName
}

// dressAlert gives an alert's message the design of its event. The text of a
// template chosen in Notifications stays; colors, facts and buttons are the
// design's.
func (c Config) dressAlert(kind string, msg Message, n alerts.Notification) Message {
	d, ok := c.Messages[kind]
	if !ok {
		return msg
	}
	a := n.Alert
	x := c
	if n.Title != "" || n.Body != "" {
		plain := d
		plain.Title, plain.Text = "", ""
		x.Messages = map[string]Design{kind: plain}
	}
	out := x.dress(kind, msg, alertData(a, c.zone()))
	// The design names the server and the time itself, or shows them as
	// facts; the standard message's own lines for them go.
	if x.Messages[kind].Text == "" && n.Body == "" {
		out.Lines = slices.DeleteFunc(slices.Clone(out.Lines), func(l string) bool {
			return strings.HasPrefix(l, "Server: ") || strings.HasPrefix(l, "Alert #")
		})
	}
	for _, s := range d.Show {
		switch {
		case s == "server" && subjectOf(a) != "":
			out.Fields = append(out.Fields, Field{"Server", subjectOf(a)})
		case s == "level" && a.Level != "":
			out.Fields = append(out.Fields, Field{"Level", strings.ToUpper(a.Level[:1]) + a.Level[1:]})
		case s == "opened" && !a.StartedAt.IsZero():
			out.Fields = append(out.Fields, Field{"Opened", a.StartedAt.In(c.zone()).Format("Jan 2, 3:04 PM MST")})
		}
	}
	return out
}

// alertButtons are the buttons under an open alert in a channel: the
// design's, or the standard ones. Only what the channel allows is shown.
func (m *Module) alertButtons(ctx context.Context, c Config, ch Channel, a alerts.Alert) []Button {
	id := fmt.Sprint(a.ID)
	silences := a.Details["rule_uid"] != "" && m.serves("observability")
	d, designed := c.Messages["alert"]
	list := d.Buttons
	if !designed {
		list = []DesignButton{{Kind: "ack"}, {Kind: "silence"}, {Kind: "resolve"}, {Kind: "linked"}}
	}
	acts := slices.Contains(ch.Commands, "alert-actions")
	label := func(b DesignButton, standard string) string {
		if s := strings.TrimSpace(b.Label); s != "" {
			return s
		}
		return standard
	}
	var out []Button
	for _, b := range list {
		on := acts && !c.BuiltIn[b.Kind].Off
		switch {
		case b.Kind == "ack" && on:
			out = append(out, Button{Label: label(b, "Acknowledge"), Value: "do:ack:" + id, Command: "ack " + id})
		case b.Kind == "silence" && on && silences:
			out = append(out, Button{Label: label(b, "Silence 1 Hour"), Value: "do:silence:" + id, Command: "silence " + id})
		case b.Kind == "resolve" && on:
			out = append(out, Button{Label: label(b, "Resolve"), Value: "do:resolve:" + id, Command: "resolve " + id, Danger: true})
		case b.Kind == "command":
			if x, ok := c.ownID(b.Target); ok && !x.Off && slices.Contains(x.Channels, ch.ID) {
				out = append(out, Button{Label: label(b, x.Name), Value: "own:" + x.ID + ":" + id, Command: x.Name})
			}
		case b.Kind == "linked" && acts && m.RunbookFor != nil && m.serves("runbooks"):
			if book := m.RunbookFor(ctx, a); book != "" {
				out = append(out, Button{Label: label(b, "Start Runbook"), Value: "book:" + book + ":" + id})
			}
		case b.Kind == "runbook" && acts && m.serves("runbooks"):
			out = append(out, Button{Label: label(b, "Start Runbook"), Value: "book:" + b.Target + ":" + id})
		}
	}
	return out
}

// flat is a message for the platforms without colors and facts: the facts
// become lines.
func (msg Message) flat() Message {
	if len(msg.Fields) > 0 {
		msg.Lines = slices.Clone(msg.Lines)
		if msg.Compact {
			values := []string{}
			for _, f := range msg.Fields {
				values = append(values, f.Value)
			}
			msg.Lines = append(msg.Lines, strings.Join(values, " · "))
		} else {
			for _, f := range msg.Fields {
				msg.Lines = append(msg.Lines, f.Name+": "+f.Value)
			}
		}
	}
	msg.Fields, msg.Color, msg.Compact = nil, 0, false
	return msg
}
