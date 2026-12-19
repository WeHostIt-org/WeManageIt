package work

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Work leftovers for stage 8 (WK10): performance indexes, plugin
// extension points beyond issue panels, desk on-call, portal branding
// and the chat connector.

// schemaV16 adds what WK10 stores.
const schemaV16 = `
ALTER TABLE work_settings ADD COLUMN plugin_grants jsonb NOT NULL DEFAULT '{}';
ALTER TABLE work_projects ADD COLUMN portal_logo bytea CHECK(portal_logo IS NULL OR length(portal_logo)<=524288);
ALTER TABLE work_projects ADD COLUMN portal_logo_type text NOT NULL DEFAULT '' CHECK(portal_logo_type IN ('','image/png'));
ALTER TABLE work_projects ADD COLUMN chat jsonb NOT NULL DEFAULT '{}';
ALTER TABLE work_field_defs ADD COLUMN plugin_type text NOT NULL DEFAULT '' CHECK(length(plugin_type)<=200);
ALTER TABLE work_field_defs DROP CONSTRAINT IF EXISTS work_field_defs_type_check;
ALTER TABLE work_request_types ADD COLUMN plugin_form text NOT NULL DEFAULT '' CHECK(length(plugin_form)<=200);
ALTER TABLE work_field_defs ADD CONSTRAINT work_field_defs_type_check CHECK(type IN ('text','longtext','number','date','datetime','select','multiselect','cascading','user','group','label','checkbox','url','version','asset','alert','runbook','money','duration','plugin'));
`

// indexesV16 records the version. The issue list's indexes newest first
// and by creation (WMI-1898) are built online at start, without blocking
// writes, with the tenant indexes (tenancy.TenantIndexes).
const indexesV16 = `
INSERT INTO module_migrations VALUES('work',16);`

// Portal branding.

// portalAccents are the tones a desk's portal may take, each a theme
// token (support.css).
var portalAccents = []string{"default", "calm", "warm", "plain"}

// Logo limits: an upload is at most 200 KB, a PNG or JPEG of 16 to 1024
// pixels a side, decoded (its size read before its pixels) and stored
// re-encoded as PNG, which drops metadata and anything a browser could
// sniff, as tenant logos are.
const (
	portalLogoBytes  = 200 << 10
	portalLogoStored = 512 << 10
)

// DeskLogo is an uploaded logo: a base64 PNG or JPEG.
type DeskLogo struct {
	Data string `json:"data"`
}

func cleanLogo(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > portalLogoBytes {
		return nil, refuse(413, "A logo is at most 200 KB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, refuse(400, "A logo is a PNG or JPEG image")
	}
	if w, h := cfg.Width, cfg.Height; w < 16 || h < 16 || w > 1024 || h > 1024 || w > 8*h || h > 8*w {
		return nil, refuse(400, "A logo is 16 to 1024 pixels a side, and at most eight times as wide as it is tall")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, refuse(400, "A logo is a PNG or JPEG image")
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, img); err != nil || out.Len() > portalLogoStored {
		return nil, refuse(400, "This image is too detailed to store; use a smaller or simpler one")
	}
	return out.Bytes(), nil
}

// portalLogo serves a desk's logo to people who may use the desk: a PNG
// re-encoded when stored.
func (m *Module) portalLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if !m.portalRead(w, r, v) {
		return
	}
	p, _, err := m.deskFor(ctx, v, r.PathValue("desk"))
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	var data []byte
	var ctype string
	if err := m.DB.QueryRow(ctx, `SELECT portal_logo,portal_logo_type FROM work_projects WHERE tenant_id=$1 AND id=$2::uuid AND portal_logo IS NOT NULL`, tenantOf(ctx), p.ID).Scan(&data, &ctype); err != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(data)
}

// putDeskLogo stores a desk's logo (project administrators).
func (m *Module) putDeskLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change its service desk")
		return
	}
	var in DeskLogo
	if !platform.Decode(w, r, &in) {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil {
		platform.Error(w, 400, "data is a base64 image")
		return
	}
	data, err := cleanLogo(raw)
	if err != nil {
		fail(w, err, "Logo")
		return
	}
	ctype := "image/png"
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET portal_logo=$3,portal_logo_type=$4,updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid`, tenantOf(ctx), p.ID, data, ctype); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.desk.logo", p.Key, "success", nil, map[string]any{"type": ctype, "size": len(data)})
	})
	if err != nil {
		fail(w, err, "Service desk")
		return
	}
	platform.JSON(w, 200, m.deskOf(ctx, m.DB, p.ID))
}

// clearDeskLogo takes a desk's logo off its portal.
func (m *Module) clearDeskLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change its service desk")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET portal_logo=NULL,portal_logo_type='',updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid`, tenantOf(ctx), p.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.desk.logo", p.Key, "success", nil, map[string]any{"removed": true})
	})
	if err != nil {
		fail(w, err, "Service desk")
		return
	}
	platform.JSON(w, 200, m.deskOf(ctx, m.DB, p.ID))
}

// Chat connector.

// ChatEvents are the issue events a project may post to chat.
var ChatEvents = []string{"created", "transitioned", "resolved", "commented", "updated", "sla_breached", "major"}

// ChatSettings post a project's issue events to a chat Alerter (Slack,
// Teams, Mattermost and the other chat kinds Alerts already reach): the
// key, summary, status and who acted, with a link; never descriptions or
// comment text.
type ChatSettings struct {
	AlerterID string   `json:"alerterId"`
	Events    []string `json:"events"`
	// Alerter names the Alerter (read only).
	Alerter string `json:"alerter,omitempty"`
}

// ChatPost is what Work asks to post.
type ChatPost struct {
	Key, Title, Text, Link, Level string
}

func (m *Module) chatOf(ctx context.Context, projectID string) ChatSettings {
	var raw []byte
	var s ChatSettings
	if m.DB.QueryRow(ctx, `SELECT chat FROM work_projects WHERE tenant_id=$1 AND id=$2::uuid`, tenantOf(ctx), projectID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	if s.Events == nil {
		s.Events = []string{}
	}
	return s
}

// getChat and putChat read and set a project's chat connector
// (administrators: Alerters are theirs).
func (m *Module) getChat(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !v.Admin {
		platform.Error(w, 403, "Only administrators see the chat connector")
		return
	}
	s := m.chatOf(ctx, p.ID)
	if s.AlerterID != "" && m.ChatName != nil {
		s.Alerter = m.ChatName(ctx, s.AlerterID)
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putChat(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !v.Admin {
		platform.Error(w, 403, "Only administrators change the chat connector")
		return
	}
	var in ChatSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Alerter = ""
	in.AlerterID = strings.TrimSpace(in.AlerterID)
	events := []string{}
	for _, e := range in.Events {
		if !slices.Contains(ChatEvents, e) {
			platform.Error(w, 400, "events are "+strings.Join(ChatEvents, ", "))
			return
		}
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	in.Events = events
	if in.AlerterID != "" {
		if len(in.AlerterID) > 100 || m.ChatName == nil || m.ChatName(ctx, in.AlerterID) == "" {
			platform.Error(w, 400, "Choose an enabled chat Alerter")
			return
		}
	}
	raw, _ := json.Marshal(in)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET chat=$3,updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid`, tenantOf(ctx), p.ID, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project.chat", p.Key, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Project")
		return
	}
	m.getChat(w, r)
}

// chatMarkup replaces the characters chat services read as markup with
// look-alikes, so text people wrote posts as plain text on every kind:
// no links (Markdown and Slack's <address|text>), emphasis, code or
// mentions, and it stays on one line.
var chatMarkup = strings.NewReplacer("<", "‹", ">", "›", "[", "［", "]", "］", "*", "∗", "_", "ˍ", "~", "∼", "`", "ˋ", "|", "¦", "\\", "∖",
	"@", "(at)", "&", "＆", "\n", " ", "\r", " ")

// chatAddress finds web and mail addresses, which chat services turn into
// links on their own.
var chatAddress = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9+.-]{1,15}://|www\.|mailto:)\S*`)

// chatText makes text people wrote safe to post to chat: addresses
// removed, markup characters replaced.
func chatText(s string) string {
	return chatMarkup.Replace(chatAddress.ReplaceAllString(s, "(address removed)"))
}

// postChat posts an issue event to the project's chat Alerter, after the
// change committed, in the background; at most 60 posts a minute a
// project.
func (m *Module) postChat(ctx context.Context, projectID, event string, data map[string]any) {
	if m.Chat == nil {
		return
	}
	s := m.chatOf(ctx, projectID)
	if s.AlerterID == "" || !slices.Contains(s.Events, event) {
		return
	}
	if err := m.allow(ctx, "project:"+projectID, "chat", 60); err != nil {
		return
	}
	str := func(k string) string {
		v, _ := data[k].(string)
		return Cut(chatText(v), 200)
	}
	verb := map[string]string{"created": "created", "transitioned": "moved to " + str("status"), "resolved": "resolved", "commented": "commented on",
		"updated": "updated", "sla_breached": "is past its due date:"}[event]
	who := str("actor")
	title := str("key") + ": " + str("summary")
	text := strings.TrimSpace(who + " " + verb + " " + str("key"))
	if who == "" {
		text = str("key") + " " + verb
	}
	link := ""
	if m.Base != nil {
		if b := strings.TrimRight(m.Base(ctx), "/"); b != "" {
			link = b + "/#work/" + str("key")
		}
	}
	level := "info"
	if event == "sla_breached" {
		level = "warning"
	}
	post := ChatPost{Key: "work:" + str("key") + ":" + event, Title: Cut(title, 250), Text: Cut(strings.TrimSpace(text+". Status: "+str("status")+"."), 500), Link: link, Level: level}
	bg := context.WithoutCancel(ctx)
	go func() {
		c, cancel := context.WithTimeout(bg, 30*time.Second)
		defer cancel()
		if err := m.Chat(c, s.AlerterID, post); err != nil {
			slog.Warn("work: chat post failed", "project", projectID, "error", err)
		}
	}()
}
