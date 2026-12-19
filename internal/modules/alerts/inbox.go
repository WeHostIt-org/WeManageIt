package alerts

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sections"
)

// ofTenant keeps the inbox rows n of the request's tenant (tenant.Of): a
// person in several tenants, or platform staff who are also members of a
// tenant, see each tenant's notifications only there. Inside a tenant the
// database confines the query to the tenant anyway (docs/TENANCY.md). The
// column is read through to_jsonb so a schema without tenancy (this
// package's own tests) reads every row as the platform's.
func ofTenant(r *http.Request) string {
	return ` AND COALESCE((to_jsonb(n)->>'tenant_id')::bigint,1)=` + tenant.Of(r.Context()).String() + ` `
}

const inboxSchema = `CREATE TABLE user_notifications(id bigserial PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 alert_id bigint NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,event text NOT NULL CHECK(event IN ('open','resolve')),
 created_at timestamptz NOT NULL DEFAULT now(),read_at timestamptz);
CREATE INDEX user_notifications_unread ON user_notifications(user_id,created_at DESC) WHERE read_at IS NULL;
CREATE INDEX user_notifications_user ON user_notifications(user_id,created_at DESC);
CREATE TABLE user_notification_settings(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 min_level text NOT NULL DEFAULT 'warning' CHECK(min_level IN ('info','warning','critical')),types text[] NOT NULL DEFAULT '{}',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('alerts',3);`

// InboxItem is a notification in one person's inbox: an alert opened or
// resolved (Event open or resolve), or a Notifications event a route sent
// them (Event "event", with EventID, Body and Link). Context says where it
// came from.
type InboxItem struct {
	ID          int64      `json:"id"`
	AlertID     *int64     `json:"alertId"`
	EventID     *int64     `json:"eventId"`
	Event       string     `json:"event"`
	Type        string     `json:"type"`
	Level       string     `json:"level"`
	Title       string     `json:"title"`
	Message     string     `json:"message"`
	Link        string     `json:"link"`
	Context     string     `json:"context"`
	Environment string     `json:"environment"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReadAt      *time.Time `json:"readAt"`
	ArchivedAt  *time.Time `json:"archivedAt"`
	// scope is the alert's server and resource, for read-time scoping.
	envID, resourceKind, resourceID string
	// eventType is a Notifications event's type, for hidden sections.
	eventType string
}

// Inbox is a person's latest notifications and how many are unread (not
// archived or snoozed).
type Inbox struct {
	Unread int         `json:"unread"`
	Items  []InboxItem `json:"items"`
}

// InboxSettings choose what reaches a person's inbox: alerts at MinLevel
// or above, of Types (all when empty). With Notifications, they are kept
// as the person's default preference and one row per type.
type InboxSettings struct {
	MinLevel string   `json:"minLevel"`
	Types    []string `json:"types"`
}

// InboxPrefs is Notifications' side of the inbox: whose inbox an alert
// reaches, by their preferences, and the old settings kept in them.
type InboxPrefs interface {
	// InboxUsers lists the active people whose preferences put an alert
	// of the level and type in their inbox.
	InboxUsers(ctx context.Context, tx pgx.Tx, level, alertType string) ([]string, error)
	InboxSettings(ctx context.Context, userID string) (InboxSettings, error)
	SaveInboxSettings(ctx context.Context, r *http.Request, userID string, s InboxSettings) error
}

// InboxEntry is a Notifications event for one person's inbox.
type InboxEntry struct {
	UserID   string
	EventID  int64
	Title    string
	Body     string
	Link     string
	Severity string
	Context  string
}

// AddInbox puts a Notifications event in a person's inbox, and tells their
// open pages, once tx commits.
func (m *Module) AddInbox(ctx context.Context, tx pgx.Tx, e InboxEntry) error {
	if _, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,created_at)
 VALUES($1,$2,'event',$3,$4,$5,$6,$7,$8)`, e.UserID, e.EventID, clipText(e.Title, 500), clipText(e.Body, 4000), e.Link, e.Severity, clipText(e.Context, 200), m.now()); err != nil {
		return err
	}
	return live.Publish(ctx, tx, "/notifications")
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// inbox adds an alert's event to the inbox of every active person whose
// preferences (or, without Notifications, settings) select it. Identity
// alerts reach administrators and the person they are about. Who may see
// an alert about a resource is decided when the inbox is read.
func (m *Module) inbox(ctx context.Context, tx pgx.Tx, id int64, e Event, event string) error {
	if e.Type == Test {
		return nil
	}
	var err error
	var tag pgconn.CommandTag
	// An account-security notice about a tenant member who is not platform
	// staff, raised inside their tenant, goes to their tenant's inbox (as
	// a self-contained item: the alert itself is the platform's); everyone
	// else's rows are the platform's.
	member := ""
	if origin := originOf(ctx); e.Type == Identity && origin != tenant.Platform && e.Details["userId"] != "" {
		var n int64
		n, err = m.tenantInbox(ctx, tx, origin, e)
		if err != nil {
			return err
		}
		if n > 0 {
			member = e.Details["userId"]
		}
	}
	if m.Prefs != nil {
		var users []string
		if users, err = m.Prefs.InboxUsers(ctx, tx, e.Level, e.Type); err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, `INSERT INTO user_notifications(user_id,alert_id,event,created_at)
 SELECT u.id,$1,$2,$3 FROM users u WHERE u.id::text=ANY($4) AND u.status='active' AND ($5::text NOT IN ('identity','tenant_quota') OR u.role='admin' OR ($5::text='identity' AND u.id::text=$6))
 AND u.id::text<>$7`,
			id, event, m.now(), users, e.Type, e.Details["userId"], member)
	} else {
		tag, err = tx.Exec(ctx, `INSERT INTO user_notifications(user_id,alert_id,event,created_at)
 SELECT u.id,$1,$2,$5 FROM users u LEFT JOIN user_notification_settings s ON s.user_id=u.id
 WHERE u.status='active' AND array_position(ARRAY['info','warning','critical'],$3::text)>=array_position(ARRAY['info','warning','critical'],COALESCE(s.min_level,'warning'))
 AND (s.types IS NULL OR cardinality(s.types)=0 OR $4::text=ANY(s.types))
 AND ($4::text NOT IN ('identity','tenant_quota') OR u.role='admin' OR ($4::text='identity' AND u.id::text=$6)) AND u.id::text<>$7`, id, event, e.Level, e.Type, m.now(), e.Details["userId"], member)
	}
	if err != nil || tag.RowsAffected() == 0 && member == "" {
		return err
	}
	// Alerts are raised in the background, not through an API write, so the
	// inbox says itself that it changed: open bells and the desktop app's
	// notifications refresh on commit.
	return live.Publish(ctx, tx, "/notifications")
}

// tenantInbox puts an account-security notice in its subject's inbox in
// the tenant it was raised in, when the subject is an active member of
// that tenant and not platform staff. It reports the rows written.
func (m *Module) tenantInbox(ctx context.Context, tx pgx.Tx, origin tenant.ID, e Event) (int64, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,created_at,tenant_id)
 SELECT u.id,0,'event',$2,$3,'',$4,'Account security',$5,$6 FROM users u
 WHERE u.id::text=$1 AND u.status='active' AND u.role<>'admin'
 AND EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.tenant_id=$6 AND x.removed_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.tenant_id=1 AND x.removed_at IS NULL)`,
		e.Details["userId"], clipText(e.Title, 500), clipText(e.Message, 4000), e.Level, m.now(), int64(origin))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// inboxVisible says whether reach lets a person see an inbox item: an
// alert about a server or resource they cannot read is left out, as on
// the Alerts page.
func inboxVisible(i InboxItem, reach platform.Reach, admin bool) bool {
	if i.AlertID != nil && !admin && AdminOnlyKinds[i.resourceKind] {
		return false
	}
	if i.AlertID == nil || platform.Everything(reach) {
		return true
	}
	if i.envID != "" && !reach("server", i.envID) {
		return false
	}
	if kind, ok := permissionKinds[i.resourceKind]; ok && i.resourceID != "" && !reach(kind, i.resourceID) {
		return false
	}
	return true
}

const inboxColumns = `n.id,n.alert_id,n.event_id,n.event,COALESCE(a.type,''),COALESCE(NULLIF(n.severity,''),a.level,'info'),
 COALESCE(NULLIF(n.title,''),a.title,''),COALESCE(NULLIF(n.body,''),a.message,''),n.link,COALESCE(NULLIF(n.context,''),e.name,''),COALESCE(e.name,''),
 n.created_at,n.read_at,n.archived_at,COALESCE(a.environment_id::text,''),COALESCE(a.resource_kind,''),COALESCE(a.resource_id,'')`

// inboxSelect is inboxColumns and the type of a Notifications event, read
// only when Notifications is there to have recorded it.
func (m *Module) inboxSelect() string {
	if m.Prefs == nil {
		return inboxColumns + `,''`
	}
	return inboxColumns + `,COALESCE((SELECT x.type FROM notify_events x WHERE x.id=n.event_id),'')`
}

func scanInbox(row pgx.CollectableRow) (InboxItem, error) {
	var i InboxItem
	err := row.Scan(&i.ID, &i.AlertID, &i.EventID, &i.Event, &i.Type, &i.Level, &i.Title, &i.Message, &i.Link, &i.Context, &i.Environment,
		&i.CreatedAt, &i.ReadAt, &i.ArchivedAt, &i.envID, &i.resourceKind, &i.resourceID, &i.eventType)
	return i, err
}

// listInbox lists a person's inbox: tab all (the default; not archived,
// not snoozed), unread, or archived. unread=true is the old name for
// tab=unread.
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
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "all"
		if r.URL.Query().Get("unread") == "true" {
			tab = "unread"
		}
	}
	if tab != "all" && tab != "unread" && tab != "archived" {
		platform.Error(w, 400, "tab must be all, unread or archived")
		return
	}
	ctx := r.Context()
	reach := platform.Reaching(r, "read")
	// Notifications from sections the person does not see are left out,
	// except critical ones.
	hidden, _ := sections.ForUser(r.Context(), m.DB, u.ID)
	shown := func(i InboxItem) bool {
		t := i.eventType
		if i.AlertID != nil && i.Type != "" {
			t = "alert." + i.Type
		}
		return inboxVisible(i, reach, u.Role == "admin") && !hidden.Silenced(t, i.Level)
	}
	now := m.now()
	from := ` FROM user_notifications n LEFT JOIN alerts a ON a.id=n.alert_id LEFT JOIN environments e ON e.id=a.environment_id WHERE n.user_id::text=$1 ` + ofTenant(r)
	const active = ` AND n.archived_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until<=$2) `
	fail := func() { platform.Error(w, 500, "Could not load notifications") }
	rows, err := m.DB.Query(ctx, `SELECT `+m.inboxSelect()+from+active+` AND n.read_at IS NULL ORDER BY n.created_at DESC LIMIT 1000`, u.ID, now)
	if err != nil {
		fail()
		return
	}
	unread, err := pgx.CollectRows(rows, scanInbox)
	if err != nil {
		fail()
		return
	}
	out := Inbox{Items: []InboxItem{}}
	for _, i := range unread {
		if shown(i) {
			out.Unread++
		}
	}
	where := active
	switch tab {
	case "unread":
		where += ` AND n.read_at IS NULL`
	case "archived":
		where = ` AND n.archived_at IS NOT NULL AND $2::timestamptz IS NOT NULL`
	}
	// Read more than asked, since scoping may leave some out.
	rows, err = m.DB.Query(ctx, `SELECT `+m.inboxSelect()+from+where+` ORDER BY n.created_at DESC,n.id DESC LIMIT $3`, u.ID, now, limit*3+10)
	if err != nil {
		fail()
		return
	}
	list, err := pgx.CollectRows(rows, scanInbox)
	if err != nil {
		fail()
		return
	}
	for _, i := range list {
		if len(out.Items) < limit && shown(i) {
			out.Items = append(out.Items, i)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) readOne(w http.ResponseWriter, r *http.Request) {
	tag, err := m.DB.Exec(r.Context(), `UPDATE user_notifications n SET read_at=COALESCE(read_at,$3) WHERE id::text=$1 AND user_id::text=$2`+ofTenant(r), r.PathValue("id"), platform.CurrentUser(r).ID, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Notification not found")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) readAll(w http.ResponseWriter, r *http.Request) {
	tag, err := m.DB.Exec(r.Context(), `UPDATE user_notifications n SET read_at=$2 WHERE user_id::text=$1 AND read_at IS NULL AND archived_at IS NULL`+ofTenant(r), platform.CurrentUser(r).ID, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not mark notifications read")
		return
	}
	platform.JSON(w, 200, map[string]int64{"read": tag.RowsAffected()})
}

// InboxSnooze is how long a snooze lasts; 60 minutes when not given.
type InboxSnooze struct {
	Minutes int `json:"minutes"`
}

// inboxAction marks an item unread, archives or unarchives it, or snoozes
// it: a snoozed item leaves the list and comes back unread. Nothing is
// deleted.
func (m *Module) inboxAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := m.now()
		var set string
		var args []any
		switch action {
		case "unread":
			set = `read_at=NULL`
		case "archive":
			set = `archived_at=COALESCE(archived_at,$3),read_at=COALESCE(read_at,$3),snoozed_until=NULL`
			args = append(args, now)
		case "unarchive":
			set = `archived_at=NULL`
		case "snooze":
			in := InboxSnooze{Minutes: 60}
			if r.ContentLength > 0 && !platform.Decode(w, r, &in) {
				return
			}
			if in.Minutes < 1 || in.Minutes > 7*24*60 {
				platform.Error(w, 400, "minutes must be from 1 to 10080 (a week)")
				return
			}
			set = `snoozed_until=$3,read_at=NULL`
			args = append(args, now.Add(time.Duration(in.Minutes)*time.Minute))
		}
		tag, err := m.DB.Exec(r.Context(), `UPDATE user_notifications n SET `+set+` WHERE id::text=$1 AND user_id::text=$2`+ofTenant(r),
			append([]any{r.PathValue("id"), platform.CurrentUser(r).ID}, args...)...)
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 404, "Notification not found")
			return
		}
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

func (m *Module) getInboxSettings(w http.ResponseWriter, r *http.Request) {
	if m.Prefs != nil {
		s, err := m.Prefs.InboxSettings(r.Context(), platform.CurrentUser(r).ID)
		if err != nil {
			platform.Error(w, 500, "Could not load notification settings")
			return
		}
		platform.JSON(w, 200, s)
		return
	}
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
	if m.Prefs != nil {
		if err := m.Prefs.SaveInboxSettings(r.Context(), r, platform.CurrentUser(r).ID, in); err != nil {
			platform.Error(w, 500, "Could not save notification settings")
			return
		}
		platform.JSON(w, 200, in)
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO user_notification_settings(user_id,min_level,types,updated_at) VALUES($1,$2,$3,now())
 ON CONFLICT(user_id) DO UPDATE SET min_level=EXCLUDED.min_level,types=EXCLUDED.types,updated_at=now()`, platform.CurrentUser(r).ID, in.MinLevel, in.Types); err != nil {
		platform.Error(w, 500, "Could not save notification settings")
		return
	}
	platform.JSON(w, 200, in)
}
