package alerts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/textproto"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Attachment is a file sent with a notification, such as a report's CSV.
// Email carries it as a MIME attachment; other Alerters carry no files and
// send Detail, the detail that links to the same content, instead.
type Attachment struct {
	Name        string
	ContentType string
	Data        []byte
	// Detail is the key of the detail that links to this file; email
	// leaves that detail out, since the file is attached.
	Detail string
}

// Attachment limits: what one notification may carry.
const (
	MaxAttachmentBytes = 5 << 20
	maxAttachmentTotal = 15 << 20
	maxAttachments     = 20
)

var attachmentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._()-]{0,120}$`)

// attachmentSchema keeps attachments with their alert until the deliveries
// that need them are done; idempotent, so it needs no migration number.
const attachmentSchema = `CREATE TABLE IF NOT EXISTS alert_attachments(
 id bigserial PRIMARY KEY,
 alert_id bigint NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
 name text NOT NULL, content_type text NOT NULL, detail text NOT NULL DEFAULT '',
 data bytea NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS alert_attachments_alert ON alert_attachments(alert_id);`

// checkAttachments refuses attachments over the limits or with names that
// could break a MIME header.
func checkAttachments(list []Attachment) error {
	if len(list) > maxAttachments {
		return fmt.Errorf("at most %d attachments", maxAttachments)
	}
	total := 0
	for _, a := range list {
		if !attachmentName.MatchString(a.Name) {
			return fmt.Errorf("invalid attachment name %q", a.Name)
		}
		if _, _, err := mime.ParseMediaType(a.ContentType); err != nil || strings.ContainsAny(a.ContentType, "\r\n") {
			return fmt.Errorf("invalid attachment type %q", a.ContentType)
		}
		if len(a.Data) > MaxAttachmentBytes {
			return fmt.Errorf("attachment %s is larger than %d MiB", a.Name, MaxAttachmentBytes>>20)
		}
		total += len(a.Data)
	}
	if total > maxAttachmentTotal {
		return errors.New("attachments are larger than 15 MiB together")
	}
	return nil
}

func storeAttachments(ctx context.Context, tx pgx.Tx, alertID int64, list []Attachment) error {
	if len(list) == 0 {
		return nil
	}
	if err := checkAttachments(list); err != nil {
		return err
	}
	for _, a := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO alert_attachments(alert_id,name,content_type,detail,data) VALUES($1,$2,$3,$4,$5)`, alertID, a.Name, a.ContentType, a.Detail, a.Data); err != nil {
			return err
		}
	}
	return nil
}

// attachments reads an alert's attachments.
func (m *Module) attachments(ctx context.Context, alertID int64) ([]Attachment, error) {
	rows, err := m.DB.Query(ctx, `SELECT name, content_type, detail, data FROM alert_attachments WHERE alert_id=$1 ORDER BY id`, alertID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Attachment, error) {
		var a Attachment
		err := row.Scan(&a.Name, &a.ContentType, &a.Detail, &a.Data)
		return a, err
	})
}

// pruneAttachments drops attachments whose deliveries are all finished
// (sent or given up), and any older than 30 days.
func (m *Module) pruneAttachments(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM alert_attachments t WHERE t.created_at < now() - interval '30 days'
 OR (t.created_at < now() - interval '1 hour' AND NOT EXISTS (SELECT 1 FROM alert_deliveries d WHERE d.alert_id=t.alert_id AND d.state IN ('pending','failed')))`)
}

// withoutDetails returns the notification without the details its
// attachments stand in for.
func withoutDetails(n Notification) Notification {
	if len(n.Attachments) == 0 {
		return n
	}
	details := map[string]string{}
	for k, v := range n.Alert.Details {
		details[k] = v
	}
	for _, a := range n.Attachments {
		if a.Detail != "" {
			delete(details, a.Detail)
		}
	}
	n.Alert.Details = details
	return n
}

// mimeBody is a plain-text body with attachments as multipart/mixed: the
// Content-Type header value and the body.
func mimeBody(text string, list []Attachment) (string, string) {
	var b strings.Builder
	w := multipart.NewWriter(&b)
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "8bit")
	part, _ := w.CreatePart(h)
	_, _ = part.Write([]byte(crlf(text) + "\r\n"))
	for _, a := range list {
		h := textproto.MIMEHeader{}
		// The stored type may carry parameters (charset); name joins them.
		mt, params, err := mime.ParseMediaType(a.ContentType)
		if err != nil {
			mt, params = "application/octet-stream", map[string]string{}
		}
		params["name"] = a.Name
		h.Set("Content-Type", mime.FormatMediaType(mt, params))
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
		h.Set("Content-Transfer-Encoding", "base64")
		part, _ := w.CreatePart(h)
		enc := base64.StdEncoding.EncodeToString(a.Data)
		for len(enc) > 76 {
			_, _ = part.Write([]byte(enc[:76] + "\r\n"))
			enc = enc[76:]
		}
		_, _ = part.Write([]byte(enc + "\r\n"))
	}
	_ = w.Close()
	return "multipart/mixed; boundary=" + w.Boundary(), b.String()
}

func crlf(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}
