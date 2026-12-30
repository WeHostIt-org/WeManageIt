package alerts

import (
	"strconv"
	"strings"
	"time"
)

// Uptime messages often go where customers read them. Unless a Channel
// asks for technical details they are written plainly: the service's name,
// whether it works and since when. Error texts, addresses, vantage points,
// server names and links into this app stay out.

// detailed says whether an Alerter's uptime messages carry technical
// details. Without a choice, chat channels get plain ones and everything
// else (email, push, webhooks, paging) keeps the details. ChatOps channels
// are the team's own.
func detailed(a Alerter) bool {
	if a.TechnicalDetails != nil {
		return *a.TechnicalDetails
	}
	group := builtinGroups[a.Kind]
	if k := kindOf(a.Kind); group == "" && k != nil {
		group = k.Group
	}
	return group != "chat" || a.Kind == "chatops"
}

// Plain rewrites an uptime notification for readers outside the team; any
// other notification is returned as it is. A template's own title and text
// are kept.
func Plain(n Notification) Notification {
	a := n.Alert
	name := a.ResourceName
	if name == "" {
		name = "A service"
	}
	resolved := n.Event == "resolve"
	var title, body string
	switch a.Type {
	case UptimeMonitor:
		switch {
		case resolved:
			title, body = "✅ "+name+" is back up", "The service is working normally again."
			if a.ResolvedAt != nil {
				if d := a.ResolvedAt.Sub(a.StartedAt); d >= time.Minute {
					body += " It was unavailable for " + spell(d) + "."
				}
			}
		case strings.HasSuffix(a.Title, " is still down"):
			title, body = "🔴 "+name+" is still down", "The service is still unavailable."
		default:
			title, body = "🔴 "+name+" is down", "The service is currently unavailable."
		}
	case UptimeCertificate:
		// Its title names only the service and the days left.
		if resolved {
			title, body = "✅ "+name+": renewal complete", "No further action is needed."
		} else {
			title, body = "⚠️ "+a.Title, "The service is working normally. A renewal is needed soon."
			if strings.HasSuffix(a.Title, " has expired") {
				body = "Some visitors may see a warning until it is renewed."
			}
		}
	case UptimePath:
		if resolved {
			title, body = "✅ Monitoring of "+name+" is back to normal", "The service itself was not affected."
		} else {
			title, body = "⚠️ Monitoring of "+name+" is limited", "The service itself is working. Only our monitoring is affected."
		}
	case UptimeCore:
		if resolved {
			title, body = "✅ Our monitoring is back to normal", "Status updates are up to date again."
		} else {
			title, body = "⚠️ Our monitoring is having trouble", "Status updates may be delayed. This does not mean that a service is down."
		}
	default:
		return n
	}
	if n.Title == "" {
		n.Title = title
	}
	if n.Body == "" {
		n.Body = body + "\nTime: " + n.when()
	}
	// Webhooks and cards also carry the alert's own fields.
	n.Alert.Title, n.Alert.Message = n.Title, n.Body
	n.Alert.Details, n.Alert.Environment, n.Alert.EnvironmentID, n.Alert.ResourceID = nil, "", "", ""
	n.Changes, n.Plain = nil, true
	links := []Link{}
	for _, l := range n.Links {
		if l.Kind == "unsubscribe" {
			links = append(links, l)
		}
	}
	n.Links = links
	return n
}

// spell writes a duration in words, to the minute: "2 hours 5 minutes".
func spell(d time.Duration) string {
	minutes := int(d.Round(time.Minute) / time.Minute)
	out := []string{}
	for _, u := range []struct {
		size int
		name string
	}{{24 * 60, "day"}, {60, "hour"}, {1, "minute"}} {
		if n := minutes / u.size; n > 0 {
			s := strconv.Itoa(n) + " " + u.name
			if n > 1 {
				s += "s"
			}
			out = append(out, s)
			minutes %= u.size
		}
	}
	return strings.Join(out, " ")
}
