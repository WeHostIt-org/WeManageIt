package alerts

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

const inboxSchema = `CREATE TABLE user_notifications(id bigserial PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 alert_id bigint NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,event text NOT NULL CHECK(event IN ('open','resolve')),
 created_at timestamptz NOT NULL DEFAULT now(),read_at timestamptz);
CREATE INDEX user_notifications_unread ON user_notifications(user_id,created_at DESC) WHERE read_at IS NULL;
CREATE INDEX user_notifications_user ON user_notifications(user_id,created_at DESC);
CREATE TABLE user_notification_settings(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 min_level text NOT NULL DEFAULT 'warning' CHECK(min_level IN ('info','warning','critical')),types text[] NOT NULL DEFAULT '{}',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('alerts',3);`

// InboxItem is an alert opened or resolved, in one person's inbox,
// and when they read it.
type InboxItem struct {
	ID          int64      `json:"id"`
	AlertID     int64      `json:"alertId"`
	Event       string     `json:"event"`
	Type        string     `json:"type"`
	Level       string     `json:"level"`
	Title       string     `json:"title"`
	Message     string     `json:"message"`
	Environment string     `json:"environment"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReadAt      *time.Time `json:"readAt"`
}

// Inbox is a person's latest notifications and how many are unread.
type Inbox struct {
	Unread int         `json:"unread"`
	Items  []InboxItem `json:"items"`
}

// InboxSettings choose what reaches a person's inbox: alerts at MinLevel
// or above, of Types (all when empty).
type InboxSettings struct {
	MinLevel string   `json:"minLevel"`
	Types    []string `json:"types"`
}

// inbox adds an alert's event to the inbox of every active person whose
// settings select it. Everyone may see alerts.
func (m *Module) inbox(ctx context.Context, tx pgx.Tx, id int64, e Event, event string) error {
	if e.Type == Test {
		return nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,alert_id,event,created_at)
 SELECT u.id,$1,$2,$5 FROM users u LEFT JOIN user_notification_settings s ON s.user_id=u.id
 WHERE u.status='active' AND array_position(ARRAY['info','warning','critical'],$3::text)>=array_position(ARRAY['info','warning','critical'],COALESCE(s.min_level,'warning'))
 AND (s.types IS NULL OR cardinality(s.types)=0 OR $4::text=ANY(s.types))
 AND ($4::text<>'identity' OR u.role='admin' OR u.id::text=$6)`, id, event, e.Level, e.Type, m.now(), e.Details["userId"])
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	// Alerts are raised in the background, not through an API write, so the
	// inbox says itself that it changed: open bells and the desktop app's
	// notifications refresh on commit.
	return live.Publish(ctx, tx, "/notifications")
}

func (m *Module) listInbox(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	limit := 30
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 200 {
			platform.Error(w, 400, "limit must be from 0 to 200")
			return
		}
		limit = n
	}
	unreadOnly := r.URL.Query().Get("unread") == "true"
	out := Inbox{Items: []InboxItem{}}
	ctx := r.Context()
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM user_notifications WHERE user_id::text=$1 AND read_at IS NULL`, u.ID).Scan(&out.Unread); err != nil {
		platform.Error(w, 500, "Could not load notifications")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT n.id,a.id,n.event,a.type,a.level,a.title,a.message,COALESCE(e.name,''),n.created_at,n.read_at
 FROM user_notifications n JOIN alerts a ON a.id=n.alert_id LEFT JOIN environments e ON e.id=a.environment_id
 WHERE n.user_id::text=$1 AND (NOT $2 OR n.read_at IS NULL) ORDER BY n.created_at DESC,n.id DESC LIMIT $3`, u.ID, unreadOnly, limit)
	if err != nil {
		platform.Error(w, 500, "Could not load notifications")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var i InboxItem
		if err = rows.Scan(&i.ID, &i.AlertID, &i.Event, &i.Type, &i.Level, &i.Title, &i.Message, &i.Environment, &i.CreatedAt, &i.ReadAt); err != nil {
			platform.Error(w, 500, "Could not load notifications")
			return
		}
		out.Items = append(out.Items, i)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) readOne(w http.ResponseWriter, r *http.Request) {
	tag, err := m.DB.Exec(r.Context(), `UPDATE user_notifications SET read_at=COALESCE(read_at,$3) WHERE id::text=$1 AND user_id::text=$2`, r.PathValue("id"), platform.CurrentUser(r).ID, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Notification not found")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) readAll(w http.ResponseWriter, r *http.Request) {
	tag, err := m.DB.Exec(r.Context(), `UPDATE user_notifications SET read_at=$2 WHERE user_id::text=$1 AND read_at IS NULL`, platform.CurrentUser(r).ID, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not mark notifications read")
		return
	}
	platform.JSON(w, 200, map[string]int64{"read": tag.RowsAffected()})
}

func (m *Module) getInboxSettings(w http.ResponseWriter, r *http.Request) {
	s := InboxSettings{MinLevel: "warning", Types: []string{}}
	err := m.DB.QueryRow(r.Context(), `SELECT min_level,types FROM user_notification_settings WHERE user_id::text=$1`, platform.CurrentUser(r).ID).Scan(&s.MinLevel, &s.Types)
	if err != nil && err != pgx.ErrNoRows {
		platform.Error(w, 500, "Could not load notification settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveInboxSettings(w http.ResponseWriter, r *http.Request) {
	var in InboxSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if levels[in.MinLevel] == 0 {
		platform.Error(w, 400, "The minimum level must be info, warning or critical")
		return
	}
	if in.Types == nil {
		in.Types = []string{}
	}
	for _, t := range in.Types {
		if !slices.Contains(Types, t) {
			platform.Error(w, 400, "Unknown alert type "+t)
			return
		}
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO user_notification_settings(user_id,min_level,types,updated_at) VALUES($1,$2,$3,now())
 ON CONFLICT(user_id) DO UPDATE SET min_level=EXCLUDED.min_level,types=EXCLUDED.types,updated_at=now()`, platform.CurrentUser(r).ID, in.MinLevel, in.Types); err != nil {
		platform.Error(w, 500, "Could not save notification settings")
		return
	}
	platform.JSON(w, 200, in)
}
