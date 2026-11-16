package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// eventSchema records the IDs of pushed events (Event Grid) for a day, so
// a redelivered or replayed event starts no second run.
const eventSchema = `
CREATE TABLE IF NOT EXISTS event_trigger_events(trigger_id uuid NOT NULL REFERENCES event_triggers(id) ON DELETE CASCADE,event_key text NOT NULL,
 received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(trigger_id,event_key));
CREATE INDEX IF NOT EXISTS event_trigger_events_age ON event_trigger_events(trigger_id,received_at);
INSERT INTO module_migrations VALUES('triggers-sec14-events',1);`

// eventWindow is how long an event ID is remembered: Event Grid retries a
// delivery for up to a day.
const eventWindow = 24 * time.Hour

// migrateEvents adds the event ID table once.
func migrateEvents(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='triggers-sec14-events' AND version=1)`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, err := tx.Exec(ctx, eventSchema)
	return err
}

// eventKey identifies a pushed event: its id with the topic (Event Grid
// schema) or source (CloudEvents) it came from, hashed to a fixed length.
// Events without an id are not deduplicated.
func eventKey(ev map[string]any) string {
	id, _ := ev["id"].(string)
	if strings.TrimSpace(id) == "" {
		return ""
	}
	origin, _ := ev["source"].(string)
	if origin == "" {
		origin, _ = ev["topic"].(string)
	}
	sum := sha256.Sum256([]byte(origin + "\n" + id))
	return hex.EncodeToString(sum[:])
}

// errDuplicateEvent reports an event whose ID was seen within eventWindow.
var errDuplicateEvent = errors.New("event already received")

// pushToken is the token an Event Grid delivery presents: a header
// ("Authorization: Bearer <token>" or X-WMI-Token, set as delivery
// attributes on the subscription) is preferred and wins over ?token=, which
// stays for endpoints set up before headers were supported.
func pushToken(r *http.Request) string {
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		if t := strings.TrimSpace(a[7:]); t != "" {
			return t
		}
	}
	if t := r.Header.Get("X-WMI-Token"); t != "" {
		return t
	}
	return r.URL.Query().Get("token")
}

// validToken compares a presented token with the trigger's in constant time.
func validToken(presented, want string) bool {
	return want != "" && presented != "" && hmac.Equal([]byte(presented), []byte(want))
}

// tokenPurpose binds a sealed trigger token to its row. Tokens are sealed
// at rest like other credentials (audit 2026-11 I-6); the API still shows
// them, in the address or endpoint they belong in.
const tokenPurpose = "triggers.token"

// sealToken seals a new token for trigger id.
func (m *Module) sealToken(id, tok string) string {
	if m.Vault == nil {
		return tok
	}
	return m.Vault.SealFor(tokenPurpose, id, tok)
}

// tokenOf is a trigger's token in the clear. A token stored before tokens
// were sealed is plain hex and reads as it is until sealPlainTokens runs.
func (m *Module) tokenOf(t Trigger) string {
	if m.Vault == nil || !strings.HasPrefix(t.token, "v2:") {
		return t.token
	}
	plain, _, err := m.Vault.OpenFor(tokenPurpose, t.ID, t.token)
	if err != nil {
		return ""
	}
	return plain
}

// sealPlainTokens seals the tokens stored in the clear, once at start.
func (m *Module) sealPlainTokens(ctx context.Context, tx pgx.Tx) error {
	if m.Vault == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT id::text,token FROM event_triggers WHERE token<>'' AND token NOT LIKE 'v2:%'`)
	if err != nil {
		return err
	}
	plain := map[string]string{}
	for rows.Next() {
		var id, tok string
		if err := rows.Scan(&id, &tok); err != nil {
			rows.Close()
			return err
		}
		plain[id] = tok
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, tok := range plain {
		if _, err := tx.Exec(ctx, `UPDATE event_triggers SET token=$2 WHERE id::text=$1`, id, m.sealToken(id, tok)); err != nil {
			return err
		}
	}
	return nil
}

// rotateToken replaces the token of a trigger that has one (Event Grid
// endpoints and SMTP addresses): the old one stops working at once.
func (m *Module) rotateToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	t, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Trigger not found")
		return
	}
	if t.Kind != "eventgrid" && !(t.Kind == "email" && str(t.Config, "mode") == "smtp") {
		platform.Error(w, 400, "Only Event Grid and SMTP email triggers have a token")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE event_triggers SET token=$2,updated_at=now() WHERE id::text=$1`, t.ID, m.sealToken(t.ID, token()))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 500, "Could not rotate the token")
		return
	}
	platform.Audit(m.DB, r, "trigger.token.rotate", t.ID, "success")
	if t, err = m.load(r.Context(), t.ID); err != nil {
		platform.Error(w, 500, "Could not load the trigger")
		return
	}
	platform.JSON(w, 200, m.public(r.Context(), t))
}
