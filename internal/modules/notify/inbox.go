package notify

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// schemaInbox (version 4) keeps the old inbox settings as preferences:
// each person's minimum level becomes their default's, and when they chose
// alert types, the inbox moves from the default to one row per type.
const schemaInbox = `INSERT INTO notify_subscribers(id,kind,user_id) SELECT gen_random_uuid(),'user',u.id FROM users u
 WHERE NOT EXISTS(SELECT 1 FROM notify_subscribers s WHERE s.user_id=u.id) ON CONFLICT DO NOTHING;
DO $$ BEGIN
 IF to_regclass('user_notification_settings') IS NOT NULL THEN
  CREATE TEMP TABLE notify_old_inbox ON COMMIT DROP AS SELECT s.id AS subscriber_id,x.min_level,x.types FROM user_notification_settings x
   JOIN notify_subscribers s ON s.user_id=x.user_id WHERE NOT EXISTS(SELECT 1 FROM notify_preferences p WHERE p.subscriber_id=s.id);
  INSERT INTO notify_preferences(subscriber_id,event_type,min_level,formats,digest)
   SELECT o.subscriber_id,'alert.'||t,NULL,ARRAY['chat','email','inbox','push'],NULL FROM notify_old_inbox o,unnest(o.types) t WHERE cardinality(o.types)>0
   ON CONFLICT DO NOTHING;
  INSERT INTO notify_preferences(subscriber_id,event_type,min_level,formats,digest)
   SELECT o.subscriber_id,'*',o.min_level,CASE WHEN cardinality(o.types)=0 THEN ARRAY['chat','email','inbox','push'] ELSE ARRAY['chat','email','push'] END,NULL
   FROM notify_old_inbox o ON CONFLICT DO NOTHING;
 END IF;
END $$;
INSERT INTO module_migrations VALUES('notify',4);`

// userSubscriber is a person's own subscriber, added when missing.
func (m *Module) userSubscriber(ctx context.Context, q queryer, userID string) (Subscriber, error) {
	ids, err := userSubscribers(ctx, q, []string{userID})
	if err != nil {
		return Subscriber{}, err
	}
	if len(ids) == 0 {
		return Subscriber{}, errors.New("no such person")
	}
	return m.subscriber(ctx, q, ids[0])
}

// wantsInbox says whether preferences put an event of the type and level
// in the inbox now: the inbox format, at or above the minimum level, and
// not muted (unless required).
func (p Preferences) wantsInbox(eventType, level string, now time.Time, required bool) bool {
	row := p.rowFor(eventType)
	if !slices.Contains(row.Formats, "inbox") {
		return false
	}
	if required {
		return true
	}
	return levelRank[level] >= levelRank[row.MinLevel] && (p.MutedUntil == nil || !p.MutedUntil.After(now))
}

// InboxUsers lists the active people whose preferences put an alert in
// their inbox (as event type alert.<type>), for the alerts module.
func (m *Module) InboxUsers(ctx context.Context, tx pgx.Tx, level, alertType string) ([]string, error) {
	if err := ensureUsers(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+subscriberColumns+subscriberFrom+` WHERE s.kind='user' AND u.status='active' AND s.deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	subs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Subscriber, error) { return scanSubscriber(row) })
	if err != nil {
		return nil, err
	}
	out := []string{}
	// Alerts from a section the person does not see stay out of their inbox,
	// unless critical.
	silencer := sections.NewSilencer(tx)
	for _, s := range subs {
		p, err := preferences(ctx, tx, s)
		if err != nil {
			return nil, err
		}
		if p.wantsInbox(AlertType(alertType), level, m.now(), false) && !silencer.Silenced(ctx, s.UserID, AlertType(alertType), level) {
			out = append(out, s.UserID)
		}
	}
	return out, nil
}

// InboxSettings reads the old inbox settings from a person's preferences:
// the default's minimum level, and the alert types whose rows hold the
// inbox when the default does not.
func (m *Module) InboxSettings(ctx context.Context, userID string) (alerts.InboxSettings, error) {
	out := alerts.InboxSettings{MinLevel: "warning", Types: []string{}}
	s, err := m.userSubscriber(ctx, m.DB, userID)
	if err != nil {
		return out, err
	}
	p, err := preferences(ctx, m.DB, s)
	if err != nil {
		return out, err
	}
	out.MinLevel = p.Default.MinLevel
	if slices.Contains(p.Default.Formats, "inbox") {
		return out, nil
	}
	for _, t := range alerts.Types {
		if row := p.rowFor(AlertType(t)); row.EventType == AlertType(t) && slices.Contains(row.Formats, "inbox") {
			out.Types = append(out.Types, t)
		}
	}
	return out, nil
}

// SaveInboxSettings keeps the old inbox settings in a person's
// preferences: the minimum level is the default's; no types puts the inbox
// in the default; types move it to one row per alert type.
func (m *Module) SaveInboxSettings(ctx context.Context, r *http.Request, userID string, in alerts.InboxSettings) error {
	s, err := m.userSubscriber(ctx, m.DB, userID)
	if err != nil {
		return err
	}
	p, err := preferences(ctx, m.DB, s)
	if err != nil {
		return err
	}
	p.Default.MinLevel = in.MinLevel
	without := slices.DeleteFunc(slices.Clone(p.Default.Formats), func(f string) bool { return f == "inbox" })
	if len(in.Types) == 0 {
		p.Default.Formats = append(without, "inbox")
	} else if len(without) > 0 {
		p.Default.Formats = without
	}
	rows := []PreferenceRow{}
	for _, x := range p.Types {
		name, isAlert := cutAlert(x.EventType)
		if isAlert && slices.Contains(alerts.Types, name) {
			x.Formats = slices.DeleteFunc(slices.Clone(x.Formats), func(f string) bool { return f == "inbox" })
			// A row left saying only what the default says goes.
			if x.MinLevel == "" && x.Digest == "" && (len(x.Formats) == 0 || slices.Equal(sorted(x.Formats), sorted(without))) {
				continue
			}
		}
		rows = append(rows, x)
	}
	for _, t := range in.Types {
		i := slices.IndexFunc(rows, func(x PreferenceRow) bool { return x.EventType == AlertType(t) })
		if i < 0 {
			rows = append(rows, PreferenceRow{EventType: AlertType(t), Formats: append(slices.Clone(without), "inbox")})
			continue
		}
		if len(rows[i].Formats) == 0 {
			rows[i].Formats = slices.Clone(without)
		}
		rows[i].Formats = append(rows[i].Formats, "inbox")
	}
	p.Types = rows
	return m.savePreferences(ctx, r, s, &p)
}

func sorted(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return out
}

func cutAlert(eventType string) (string, bool) {
	const prefix = "alert."
	if len(eventType) > len(prefix) && eventType[:len(prefix)] == prefix {
		return eventType[len(prefix):], true
	}
	return "", false
}

// ---- my notifications ---------------------------------------------------------

// MyPreferences are a person's own preferences, with what the page needs
// beside them: the formats they have a verified contact method for (the
// inbox always), and the routes that send to people as Required.
type MyPreferences struct {
	Preferences
	SubscriberID   string   `json:"subscriberId"`
	Reachable      []string `json:"reachable"`
	RequiredRoutes []string `json:"requiredRoutes"`
}

// MuteInput mutes a person's notifications until a time, or unmutes them
// (until null).
type MuteInput struct {
	Until *time.Time `json:"until"`
}

func (m *Module) myPreferences(ctx context.Context, userID string) (MyPreferences, error) {
	s, err := m.userSubscriber(ctx, m.DB, userID)
	if err != nil {
		return MyPreferences{}, err
	}
	p, err := preferences(ctx, m.DB, s)
	if err != nil {
		return MyPreferences{}, err
	}
	out := MyPreferences{Preferences: p, SubscriberID: s.ID, Reachable: []string{"inbox"}, RequiredRoutes: []string{}}
	if m.Contacts != nil {
		contacts, err := m.Contacts.Reachable(ctx, userID, "")
		if err != nil {
			return out, err
		}
		for _, c := range contacts {
			if f := formatOfContact(c.Kind); f != "" && !slices.Contains(out.Reachable, f) {
				out.Reachable = append(out.Reachable, f)
			}
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT name FROM notify_routes WHERE deleted_at IS NULL AND enabled
 AND EXISTS(SELECT 1 FROM jsonb_array_elements(steps) x WHERE x->>'kind'='send' AND (x->>'required')::boolean) ORDER BY priority,name`)
	if err != nil {
		return out, err
	}
	if out.RequiredRoutes, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return out, err
	}
	return out, nil
}

func (m *Module) getMyPreferences(w http.ResponseWriter, r *http.Request) {
	p, err := m.myPreferences(r.Context(), platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not read your preferences")
		return
	}
	platform.JSON(w, 200, p)
}

// putMyPreferences saves a person's own preferences; the mute is kept, as
// it is set apart.
func (m *Module) putMyPreferences(w http.ResponseWriter, r *http.Request) {
	var in Preferences
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	s, err := m.userSubscriber(ctx, m.DB, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not save your preferences")
		return
	}
	old, err := preferences(ctx, m.DB, s)
	if err != nil {
		platform.Error(w, 500, "Could not save your preferences")
		return
	}
	in.MutedUntil = old.MutedUntil
	if err := m.savePreferences(ctx, r, s, &in); err != nil {
		var ie inputError
		if errors.As(err, &ie) {
			platform.Error(w, 400, err.Error())
			return
		}
		platform.Error(w, 500, "Could not save your preferences")
		return
	}
	m.getMyPreferences(w, r)
}

// putMyMute mutes a person's notifications (not Required ones) until a
// time up to 31 days ahead, or unmutes them. It applies at once.
func (m *Module) putMyMute(w http.ResponseWriter, r *http.Request) {
	var in MuteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	now := m.now()
	if in.Until != nil && (!in.Until.After(now) || in.Until.After(now.Add(31*24*time.Hour))) {
		platform.Error(w, 400, "until is a time within the next 31 days, or null to unmute")
		return
	}
	ctx := r.Context()
	s, err := m.userSubscriber(ctx, m.DB, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not mute")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO notify_quiet_hours(subscriber_id,muted_until) VALUES($1,$2)
 ON CONFLICT(subscriber_id) DO UPDATE SET muted_until=$2`, s.ID, in.Until); err != nil {
			return err
		}
		detail := "unmuted"
		if in.Until != nil {
			detail = in.Until.UTC().Format(time.RFC3339)
		}
		return platform.AuditTx(ctx, tx, r, "notify.mute", s.ID, "success", nil, map[string]string{"until": detail})
	})
	if err != nil {
		platform.Error(w, 500, "Could not mute")
		return
	}
	m.getMyPreferences(w, r)
}

// inboxLink is the inbox's link to an event's page.
func inboxLink(id int64) string {
	return "#Notification%20events?event=" + strconv.FormatInt(id, 10)
}
