package push

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/webpush"
)

// Message is one push message before it is written for a device. The
// lock screen shows it, so what a device gets is decided per device:
// without "show details" it says only what kind of thing happened.
type Message struct {
	// Kind is page, incident, alert, approval, work, oncall, change, test
	// or other.
	Kind  string
	Level string
	// Title and Body are the full text; Ref is a reference that names
	// nothing, such as INC-142.
	Title, Body, Ref string
	// Path is where the message opens in the app, Ack and Receipt the
	// links that acknowledge a page and confirm it arrived: paths only.
	Path, Ack, Receipt string
	// Tag replaces an earlier message of the same story on the device.
	Tag string
}

// payload is what the service worker reads (web/public/sw.js).
type payload struct {
	Title   string `json:"title"`
	Body    string `json:"body,omitempty"`
	URL     string `json:"url,omitempty"`
	Tag     string `json:"tag,omitempty"`
	Level   string `json:"level,omitempty"`
	Kind    string `json:"kind"`
	Ack     string `json:"ack,omitempty"`
	Receipt string `json:"receipt,omitempty"`
}

// plainTitles are what a device without details shows.
var plainTitles = map[string]string{"page": "On-Call Page", "incident": "Incident Update", "alert": "New Alert", "approval": "Approval Waiting",
	"work": "Work Update", "oncall": "On-Call Update", "change": "Change Event", "test": "Test Notification", "other": "New Notification"}

func (msg Message) payload(detail bool) []byte {
	p := payload{Title: plainTitles[msg.Kind], Body: "Open to read it.", URL: msg.Path, Tag: msg.Tag, Level: msg.Level, Kind: msg.Kind, Ack: msg.Ack, Receipt: msg.Receipt}
	if msg.Kind == "alert" && msg.Level == "critical" {
		p.Title = "Critical Alert"
	}
	if msg.Ref != "" {
		p.Body = msg.Ref + ". Open to read it."
	}
	if msg.Kind == "test" {
		p.Body = "Push notifications reach this device."
	} else if detail {
		p.Title, p.Body = clip(msg.Title, 120), clip(msg.Body, 300)
	}
	raw, _ := json.Marshal(p)
	if len(raw) > webpush.MaxPayload {
		// Only a very long address gets here; the app opens at its start.
		p.URL, p.Body = "/", ""
		raw, _ = json.Marshal(p)
	}
	return raw
}

func (msg Message) options() webpush.Options {
	o := webpush.Options{TTL: 24 * time.Hour, Urgency: "normal", Topic: msg.Tag}
	switch {
	case msg.Kind == "page":
		// A page an hour old has long gone to someone else.
		o.TTL, o.Urgency = time.Hour, "high"
	case msg.Level == "critical":
		o.Urgency = "high"
	case msg.Level == "info":
		o.Urgency = "low"
	}
	return o
}

// kindOf sorts an event type into the categories of a push message.
func kindOf(eventType string) string {
	if strings.HasPrefix(eventType, "alert.change_") || strings.HasPrefix(eventType, "change.") {
		return "change"
	}
	head, _, _ := strings.Cut(eventType, ".")
	switch head {
	case "alert", "incident", "approval", "work", "oncall":
		return head
	}
	return "other"
}

// local is an address of this app as a path, or "" for anyone else's: a
// push message only ever opens the app it came from.
func local(address, base string) string {
	if strings.HasPrefix(address, "#") {
		return "/" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	if u.Host != "" {
		own, err := url.Parse(base)
		if err != nil || !strings.EqualFold(u.Host, own.Host) || (u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
	} else if u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
		return ""
	}
	path := u.EscapedPath()
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if strings.HasPrefix(path, "//") {
		return ""
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		path += "#" + u.EscapedFragment()
	}
	return path
}

// FromNotification is the message for a notification of the alerts
// module's delivery, whose links are absolute addresses under base.
func FromNotification(n alerts.Notification, base string) Message {
	msg := Message{Kind: kindOf(n.Alert.Type), Level: n.Alert.Level, Title: n.Title, Body: n.Body, Tag: n.Key}
	if msg.Title == "" {
		msg.Title = n.Alert.Title
	}
	if msg.Body == "" {
		msg.Body = n.Alert.Message
	}
	if n.Event == "test" {
		msg.Kind = "test"
	} else if n.Alert.Type == "incident" {
		msg.Kind, msg.Ref = "incident", n.Alert.Details["Incident"]
		msg.Tag = "incident:" + msg.Ref
	}
	for _, l := range n.Links {
		switch l.Kind {
		case "acknowledge":
			msg.Ack = local(l.URL, base)
			msg.Kind = "page"
		case "receipt":
			msg.Receipt = local(l.URL, base)
		case "open":
			if msg.Path == "" {
				msg.Path = local(l.URL, base)
			}
		}
	}
	if msg.Path == "" {
		msg.Path = "/"
	}
	return msg
}

// Inbox sends new inbox entries to the devices that have no contact
// method: those registered inside a tenant, which get what lands in the
// person's inbox there and nothing else.
func (m *Module) Inbox(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT d.id::text,n.id,COALESCE(NULLIF(n.title,''),a.title,''),COALESCE(NULLIF(n.body,''),a.message,''),n.link,COALESCE(NULLIF(n.severity,''),a.level,'info'),n.context
 FROM push_devices d JOIN user_notifications n ON n.user_id=d.user_id AND n.tenant_id=d.tenant_id AND n.id>d.inbox_after LEFT JOIN alerts a ON a.id=n.alert_id
 WHERE d.contact_method_id IS NULL AND n.read_at IS NULL AND n.archived_at IS NULL AND n.created_at>now()-interval '1 day'
 AND EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=d.user_id AND x.tenant_id=d.tenant_id AND x.removed_at IS NULL)
 ORDER BY n.id LIMIT 100`)
	if err != nil {
		return err
	}
	type entry struct {
		device                           string
		id                               int64
		title, body, link, level, source string
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (entry, error) {
		var e entry
		err := row.Scan(&e.device, &e.id, &e.title, &e.body, &e.link, &e.level, &e.source)
		return e, err
	})
	if err != nil {
		return err
	}
	base := m.base(ctx)
	for _, e := range list {
		// The cursor moves first: a push that fails is not repeated, and the
		// entry stays unread in the inbox.
		tag, err := m.DB.Exec(ctx, `UPDATE push_devices SET inbox_after=$2 WHERE id::text=$1 AND inbox_after<$2`, e.device, e.id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		d, err := scanDevice(m.DB.QueryRow(ctx, deviceSelect+` WHERE d.id::text=$1`, e.device))
		if err != nil {
			continue
		}
		path := local(e.link, base)
		if path == "" {
			path = "/"
		}
		kind := "other"
		if strings.EqualFold(e.source, "Work") {
			kind = "work"
		}
		sendCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		_ = m.send(sendCtx, d, Message{Kind: kind, Level: e.level, Title: e.title, Body: e.body, Path: path, Tag: "inbox:" + tenant.ID(d.tenant).String()})
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}
