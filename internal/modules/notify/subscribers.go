package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Contacts reaches contact methods, which package incidents owns: people
// keep their own under My on-call; external subscribers' are kept here.
type Contacts interface {
	// SubscriberContacts serves an external subscriber's contact methods:
	// op is list, save, delete, verify or test.
	SubscriberContacts(w http.ResponseWriter, r *http.Request, op, subscriberID, contactID string)
	// Reachable lists a person's (userID) or external subscriber's verified
	// contact methods.
	Reachable(ctx context.Context, userID, subscriberID string) ([]alerts.ContactRef, error)
	// Describe gives an external subscriber's contact method's kind and
	// hint (never its destination), or an error when it is gone.
	Describe(ctx context.Context, subscriberID, contactID string) (kind, hint string, err error)
}

// Subscriber is someone notifications reach: a person with an account
// (kind user, added automatically) or an external subscriber, who never
// signs in and is kept by those who manage notifications.
type Subscriber struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	UserID string `json:"userId,omitempty"`
	// Name is the person's username, or the external subscriber's name.
	Name      string     `json:"name"`
	Reference string     `json:"reference"`
	Locale    string     `json:"locale"`
	Timezone  string     `json:"timezone"`
	Version   int        `json:"version"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `json:"deletedAt"`
}

// SubscriberInput adds or changes an external subscriber.
type SubscriberInput struct {
	Name string `json:"name"`
	// Reference is the subscriber's ID elsewhere, such as a customer number.
	Reference string `json:"reference"`
	Locale    string `json:"locale"`
	// Timezone (IANA, such as Europe/London) is used for quiet hours and
	// daily digests; empty is UTC.
	Timezone string `json:"timezone"`
	Version  int    `json:"version"`
}

// Preferences are a subscriber's choices: a default, rows for event types
// (or globs such as gitlab.*) that override it, quiet hours and a mute.
type Preferences struct {
	Default PreferenceRow   `json:"default"`
	Types   []PreferenceRow `json:"types"`
	// QuietHours, when set, holds deliveries (not critical ones) until the
	// stretch ends.
	QuietHours *QuietHours `json:"quietHours"`
	// MutedUntil suppresses deliveries (not Required ones) until then.
	MutedUntil *time.Time `json:"mutedUntil"`
}

// PreferenceRow is the minimum level, the formats and the digest for an
// event type, or for every type (the default, event type *).
type PreferenceRow struct {
	EventType string `json:"eventType"`
	// MinLevel is info, warning or critical.
	MinLevel string `json:"minLevel"`
	// Formats are how the subscriber is reached: inbox, email, chat, push
	// and sms.
	Formats []string `json:"formats"`
	// Digest is off, 15m, 1h or daily (at 08:00 in the subscriber's time
	// zone); critical events are never held for a digest.
	Digest string `json:"digest"`
}

// QuietHours is a stretch of time on some days, in a time zone.
type QuietHours struct {
	Timezone string `json:"timezone"`
	// Days are 0–6, 0 Sunday.
	Days []int `json:"days"`
	// Start and End are HH:MM; End before Start crosses midnight.
	Start string `json:"start"`
	End   string `json:"end"`
}

var (
	formatsAll = []string{"inbox", "email", "chat", "push", "sms"}
	digests    = []string{"off", "15m", "1h", "daily"}
)

// defaults are the preferences of a subscriber who has set none: people
// get warnings and above everywhere but SMS; external subscribers, who
// have no inbox, get everything they gave a method for.
func defaults(kind string) PreferenceRow {
	if kind == "user" {
		return PreferenceRow{EventType: "*", MinLevel: "warning", Formats: []string{"inbox", "email", "chat", "push"}, Digest: "off"}
	}
	return PreferenceRow{EventType: "*", MinLevel: "info", Formats: []string{"email", "chat", "push", "sms"}, Digest: "off"}
}

// formatOfContact is the preference format a contact method's kind falls
// under.
func formatOfContact(kind string) string {
	switch kind {
	case "email", "sms":
		return kind
	}
	if alerts.KindGroup(kind) == "push" {
		return "push"
	}
	return "chat"
}

func (m *Module) registerSubscribers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me/notify/preferences", m.getMyPreferences)
	mux.HandleFunc("PUT /api/me/notify/preferences", m.putMyPreferences)
	mux.HandleFunc("PUT /api/me/notify/mute", m.putMyMute)
	mux.HandleFunc("GET /api/notify/subscribers", m.listSubscribers)
	mux.HandleFunc("POST /api/notify/subscribers", m.createSubscriber)
	mux.HandleFunc("GET /api/notify/subscribers/{id}", m.getSubscriber)
	mux.HandleFunc("PUT /api/notify/subscribers/{id}", m.updateSubscriber)
	mux.HandleFunc("DELETE /api/notify/subscribers/{id}", m.trashSubscriber)
	mux.HandleFunc("POST /api/notify/subscribers/{id}/restore", m.trashSubscriber)
	mux.HandleFunc("GET /api/notify/subscribers/{id}/preferences", m.getPreferences)
	mux.HandleFunc("PUT /api/notify/subscribers/{id}/preferences", m.putPreferences)
	mux.HandleFunc("GET /api/notify/subscribers/{id}/contact-methods", m.subscriberContacts("list"))
	mux.HandleFunc("POST /api/notify/subscribers/{id}/contact-methods", m.subscriberContacts("save"))
	mux.HandleFunc("PUT /api/notify/subscribers/{id}/contact-methods/{cid}", m.subscriberContacts("save"))
	mux.HandleFunc("DELETE /api/notify/subscribers/{id}/contact-methods/{cid}", m.subscriberContacts("delete"))
	mux.HandleFunc("POST /api/notify/subscribers/{id}/contact-methods/{cid}/verify", m.subscriberContacts("verify"))
	mux.HandleFunc("POST /api/notify/subscribers/{id}/contact-methods/{cid}/test", m.subscriberContacts("test"))
}

const subscriberColumns = `s.id::text,s.kind,COALESCE(s.user_id::text,''),CASE WHEN s.kind='user' THEN COALESCE(u.username,'') ELSE s.name END,
 s.reference,s.locale,s.timezone,s.version,s.created_at,s.updated_at,s.deleted_at`

const subscriberFrom = ` FROM notify_subscribers s LEFT JOIN users u ON u.id=s.user_id`

func scanSubscriber(row pgx.Row) (Subscriber, error) {
	var s Subscriber
	err := row.Scan(&s.ID, &s.Kind, &s.UserID, &s.Name, &s.Reference, &s.Locale, &s.Timezone, &s.Version, &s.CreatedAt, &s.UpdatedAt, &s.DeletedAt)
	return s, err
}

// ensureUsers adds a subscriber for every person who has none: people are
// subscribers automatically.
func ensureUsers(ctx context.Context, q queryer) error {
	// A demo's database is read-only (internal/demo): what is there stays.
	if platform.DatabaseReadOnly(ctx) {
		return nil
	}
	_, err := q.Exec(ctx, `INSERT INTO notify_subscribers(id,kind,user_id) SELECT gen_random_uuid(),'user',u.id FROM users u
 WHERE NOT EXISTS(SELECT 1 FROM notify_subscribers s WHERE s.user_id=u.id) ON CONFLICT DO NOTHING`)
	return err
}

// userSubscribers gives the subscriber IDs of active people, adding any
// that are missing.
func userSubscribers(ctx context.Context, q queryer, userIDs []string) ([]string, error) {
	if len(userIDs) == 0 {
		return []string{}, nil
	}
	if !platform.DatabaseReadOnly(ctx) {
		if _, err := q.Exec(ctx, `INSERT INTO notify_subscribers(id,kind,user_id) SELECT gen_random_uuid(),'user',u.id FROM users u
 WHERE u.id::text=ANY($1) AND NOT EXISTS(SELECT 1 FROM notify_subscribers s WHERE s.user_id=u.id) ON CONFLICT DO NOTHING`, userIDs); err != nil {
			return nil, err
		}
	}
	rows, err := q.Query(ctx, `SELECT s.id::text FROM notify_subscribers s JOIN users u ON u.id=s.user_id
 WHERE u.id::text=ANY($1) AND u.status='active' AND s.deleted_at IS NULL ORDER BY u.username`, userIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (m *Module) subscriber(ctx context.Context, q queryer, id string) (Subscriber, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Subscriber{}, pgx.ErrNoRows
	}
	return scanSubscriber(q.QueryRow(ctx, `SELECT `+subscriberColumns+subscriberFrom+` WHERE s.id=$1`, id))
}

func (m *Module) listSubscribers(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	if err := ensureUsers(ctx, m.DB); err != nil {
		platform.Error(w, 500, "Could not list subscribers")
		return
	}
	q := r.URL.Query()
	kind, trash, text := q.Get("kind"), q.Get("trash") == "1", strings.ToLower(strings.TrimSpace(q.Get("q")))
	rows, err := m.DB.Query(ctx, `SELECT `+subscriberColumns+subscriberFrom+`
 WHERE ($1='' OR s.kind=$1) AND (s.deleted_at IS NOT NULL)=$2 AND (s.kind='external' OR u.status IS DISTINCT FROM 'deleted')
 AND ($3='' OR position($3 in lower(CASE WHEN s.kind='user' THEN COALESCE(u.username,'') ELSE s.name||' '||s.reference END))>0)
 ORDER BY s.kind,lower(CASE WHEN s.kind='user' THEN COALESCE(u.username,'') ELSE s.name END) LIMIT 1000`, kind, trash, text)
	if err != nil {
		platform.Error(w, 500, "Could not list subscribers")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Subscriber, error) { return scanSubscriber(row) })
	if err != nil {
		platform.Error(w, 500, "Could not list subscribers")
		return
	}
	platform.JSON(w, 200, out)
}

func cleanSubscriber(in *SubscriberInput) error {
	in.Name, in.Reference = strings.TrimSpace(in.Name), strings.TrimSpace(in.Reference)
	in.Locale, in.Timezone = strings.TrimSpace(in.Locale), strings.TrimSpace(in.Timezone)
	if in.Name == "" || len(in.Name) > 80 {
		return inputError("A subscriber needs a name of up to 80 characters")
	}
	if len(in.Reference) > 200 {
		return inputError("reference must be under 200 characters")
	}
	if len(in.Locale) > 20 {
		return inputError("locale is a language tag such as en-GB")
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil || len(in.Timezone) > 64 {
			return inputError("timezone must be a time zone such as Europe/London")
		}
	}
	return nil
}

func (m *Module) createSubscriber(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in SubscriberInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := cleanSubscriber(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := uuid.NewString()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO notify_subscribers(id,kind,name,reference,locale,timezone,created_by) VALUES($1,'external',$2,$3,$4,$5,$6)`,
			id, in.Name, in.Reference, in.Locale, in.Timezone, nullUUID(platform.CurrentUser(r).ID)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "notify.subscriber.create", id, "success", nil, in)
	})
	if err != nil {
		platform.Error(w, 500, "Could not save the subscriber")
		return
	}
	s, _ := m.subscriber(ctx, m.DB, id)
	platform.JSON(w, 201, s)
}

func (m *Module) getSubscriber(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	s, err := m.subscriber(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Subscriber not found")
		return
	}
	platform.JSON(w, 200, s)
}

// external loads an external subscriber that may be changed: people keep
// their own details, and subscribers in Trash are restored first.
func (m *Module) external(w http.ResponseWriter, r *http.Request) (Subscriber, bool) {
	s, err := m.subscriber(r.Context(), m.DB, r.PathValue("id"))
	switch {
	case err != nil:
		platform.Error(w, 404, "Subscriber not found")
	case s.Kind != "external":
		platform.Error(w, 409, "People keep their own contact methods and preferences, under My on-call and My Notifications")
	case s.DeletedAt != nil:
		platform.Error(w, 409, "Restore the subscriber from Trash first")
	default:
		return s, true
	}
	return s, false
}

func (m *Module) updateSubscriber(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in SubscriberInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, ok := m.external(w, r)
	if !ok {
		return
	}
	if in.Version == 0 {
		platform.Error(w, 400, "Current version required")
		return
	}
	if err := cleanSubscriber(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notify_subscribers SET name=$2,reference=$3,locale=$4,timezone=$5,version=version+1,updated_at=now() WHERE id=$1 AND version=$6`,
			s.ID, in.Name, in.Reference, in.Locale, in.Timezone, in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errConflict
		}
		return platform.AuditTx(ctx, tx, r, "notify.subscriber.update", s.ID, "success", nil, in)
	})
	if errors.Is(err, errConflict) {
		platform.Error(w, 409, "The subscriber changed since you loaded it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the subscriber")
		return
	}
	s, _ = m.subscriber(ctx, m.DB, s.ID)
	platform.JSON(w, 200, s)
}

var errConflict = errors.New("changed meanwhile")

func (m *Module) trashSubscriber(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	ctx := r.Context()
	del := r.Method == "DELETE"
	action, query := "notify.subscriber.restore", `UPDATE notify_subscribers SET deleted_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1 AND kind='external' AND deleted_at IS NOT NULL RETURNING name`
	if del {
		action, query = "notify.subscriber.delete", `UPDATE notify_subscribers SET deleted_at=now(),version=version+1,updated_at=now() WHERE id::text=$1 AND kind='external' AND deleted_at IS NULL RETURNING name`
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, query, r.PathValue("id")).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, r.PathValue("id"), "success", nil, map[string]string{"name": name})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "External subscriber not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not change the subscriber")
		return
	}
	s, _ := m.subscriber(ctx, m.DB, r.PathValue("id"))
	platform.JSON(w, 200, s)
}

// subscriberContacts passes an external subscriber's contact methods to
// package incidents, which keeps them as it keeps people's own.
func (m *Module) subscriberContacts(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if op == "list" && !allowed(w, r) || op != "list" && !manager(w, r) {
			return
		}
		if m.Contacts == nil {
			platform.Error(w, 503, "Contact methods are not available")
			return
		}
		s, ok := m.external(w, r)
		if !ok {
			return
		}
		m.Contacts.SubscriberContacts(w, r, op, s.ID, r.PathValue("cid"))
	}
}

// preferences reads a subscriber's preferences, filling in the defaults.
func preferences(ctx context.Context, q queryer, s Subscriber) (Preferences, error) {
	p := Preferences{Default: defaults(s.Kind), Types: []PreferenceRow{}}
	rows, err := q.Query(ctx, `SELECT event_type,COALESCE(min_level,''),COALESCE(formats,'{}'),COALESCE(digest,'') FROM notify_preferences WHERE subscriber_id=$1 ORDER BY event_type`, s.ID)
	if err != nil {
		return p, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PreferenceRow, error) {
		var x PreferenceRow
		return x, row.Scan(&x.EventType, &x.MinLevel, &x.Formats, &x.Digest)
	})
	if err != nil {
		return p, err
	}
	for _, x := range list {
		if x.EventType == "*" {
			if x.MinLevel != "" {
				p.Default.MinLevel = x.MinLevel
			}
			if len(x.Formats) > 0 {
				p.Default.Formats = x.Formats
			}
			if x.Digest != "" {
				p.Default.Digest = x.Digest
			}
			continue
		}
		p.Types = append(p.Types, x)
	}
	var tz string
	var days []int32
	var start, end *int
	err = q.QueryRow(ctx, `SELECT timezone,days,start_min,end_min,muted_until FROM notify_quiet_hours WHERE subscriber_id=$1`, s.ID).Scan(&tz, &days, &start, &end, &p.MutedUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if start != nil && end != nil {
		qh := &QuietHours{Timezone: tz, Start: clockOf(*start), End: clockOf(*end), Days: []int{}}
		for _, d := range days {
			qh.Days = append(qh.Days, int(d))
		}
		p.QuietHours = qh
	}
	return p, nil
}

func clockOf(minutes int) string {
	return time.Date(2000, 1, 1, minutes/60, minutes%60, 0, 0, time.UTC).Format("15:04")
}

func minutesOf(hhmm string) int {
	t, _ := time.Parse("15:04", hhmm)
	return t.Hour()*60 + t.Minute()
}

// rowFor is the preference row that applies to an event type: an exact
// row, else the matching glob with the longest fixed part, else the
// default. Empty settings in a row take the default's.
func (p Preferences) rowFor(eventType string) PreferenceRow {
	best, bestLen := -1, -1
	for i, x := range p.Types {
		if x.EventType == eventType {
			best = i
			break
		}
		if ok, _ := path.Match(x.EventType, eventType); ok {
			if n := len(strings.ReplaceAll(strings.ReplaceAll(x.EventType, "*", ""), "?", "")); n > bestLen {
				best, bestLen = i, n
			}
		}
	}
	row := p.Default
	if best < 0 {
		return row
	}
	x := p.Types[best]
	row.EventType = x.EventType
	if x.MinLevel != "" {
		row.MinLevel = x.MinLevel
	}
	if len(x.Formats) > 0 {
		row.Formats = x.Formats
	}
	if x.Digest != "" {
		row.Digest = x.Digest
	}
	return row
}

func cleanRow(x *PreferenceRow, isDefault bool) error {
	x.EventType = strings.ToLower(strings.TrimSpace(x.EventType))
	if isDefault {
		x.EventType = "*"
	} else if _, err := path.Match(x.EventType, ""); err != nil || x.EventType == "" || x.EventType == "*" || len(x.EventType) > 200 || strings.ContainsAny(x.EventType, " /") {
		return inputError("Each preference names an event type or a glob such as gitlab.*")
	}
	if x.MinLevel != "" && levelRank[x.MinLevel] == 0 {
		return inputError("minLevel is info, warning or critical")
	}
	if x.Digest != "" && !slices.Contains(digests, x.Digest) {
		return inputError("digest is off, 15m, 1h or daily")
	}
	for _, f := range x.Formats {
		if !slices.Contains(formatsAll, f) {
			return inputError("formats are inbox, email, chat, push and sms")
		}
	}
	slices.Sort(x.Formats)
	x.Formats = slices.Compact(x.Formats)
	return nil
}

func (m *Module) getPreferences(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	s, err := m.subscriber(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Subscriber not found")
		return
	}
	p, err := preferences(ctx, m.DB, s)
	if err != nil {
		platform.Error(w, 500, "Could not read the preferences")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) putPreferences(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in Preferences
	if !platform.Decode(w, r, &in) {
		return
	}
	s, ok := m.external(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := m.savePreferences(ctx, r, s, &in); err != nil {
		var ie inputError
		if errors.As(err, &ie) {
			platform.Error(w, 400, err.Error())
			return
		}
		platform.Error(w, 500, "Could not save the preferences")
		return
	}
	p, _ := preferences(ctx, m.DB, s)
	platform.JSON(w, 200, p)
}

// savePreferences replaces a subscriber's preferences.
func (m *Module) savePreferences(ctx context.Context, r *http.Request, s Subscriber, in *Preferences) error {
	if err := cleanRow(&in.Default, true); err != nil {
		return err
	}
	if len(in.Types) > 100 {
		return inputError("At most 100 event type preferences")
	}
	seen := map[string]bool{}
	for i := range in.Types {
		if err := cleanRow(&in.Types[i], false); err != nil {
			return err
		}
		if seen[in.Types[i].EventType] {
			return inputError("Each event type has one preference")
		}
		seen[in.Types[i].EventType] = true
	}
	if q := in.QuietHours; q != nil {
		if q.Timezone == "" {
			q.Timezone = "UTC"
		}
		if _, err := time.LoadLocation(q.Timezone); err != nil {
			return inputError("quietHours.timezone must be a time zone such as Europe/London")
		}
		if !clockTime.MatchString(q.Start) || !clockTime.MatchString(q.End) || q.Start == q.End {
			return inputError("quietHours.start and end are different times, HH:MM")
		}
		if len(q.Days) == 0 {
			return inputError("quietHours.days names at least one day, 0 (Sunday) to 6")
		}
		for _, d := range q.Days {
			if d < 0 || d > 6 {
				return inputError("quietHours.days are 0 (Sunday) to 6")
			}
		}
		slices.Sort(q.Days)
		q.Days = slices.Compact(q.Days)
	}
	return m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM notify_preferences WHERE subscriber_id=$1`, s.ID); err != nil {
			return err
		}
		for _, x := range append([]PreferenceRow{in.Default}, in.Types...) {
			if _, err := tx.Exec(ctx, `INSERT INTO notify_preferences(subscriber_id,event_type,min_level,formats,digest) VALUES($1,$2,NULLIF($3,''),$4,NULLIF($5,''))`,
				s.ID, x.EventType, x.MinLevel, x.Formats, x.Digest); err != nil {
				return err
			}
		}
		var start, end *int
		tz, days := "UTC", []int{0, 1, 2, 3, 4, 5, 6}
		if q := in.QuietHours; q != nil {
			a, b := minutesOf(q.Start), minutesOf(q.End)
			start, end, tz, days = &a, &b, q.Timezone, q.Days
		}
		if _, err := tx.Exec(ctx, `INSERT INTO notify_quiet_hours(subscriber_id,timezone,days,start_min,end_min,muted_until) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(subscriber_id) DO UPDATE SET timezone=$2,days=$3,start_min=$4,end_min=$5,muted_until=$6`, s.ID, tz, days, start, end, in.MutedUntil); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "notify.subscriber.preferences", s.ID, "success", nil, in)
	})
}

// ---- unsubscribe ---------------------------------------------------------------

// unsubscribeToken is the signed token in an external subscriber's
// unsubscribe link: the subscriber and contact method, and an HMAC of
// both. It does not expire, so a link in an old message keeps working.
func (m *Module) unsubscribeToken(subscriberID, contactID string) string {
	s, err1 := uuid.Parse(subscriberID)
	c, err2 := uuid.Parse(contactID)
	if err1 != nil || err2 != nil || m.Vault == nil {
		return ""
	}
	raw := append(s[:], c[:]...)
	mac := hmac.New(sha256.New, m.Vault.Derive("notify.unsubscribe"))
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(append(raw, mac.Sum(nil)[:16]...))
}

// readUnsubscribe checks a token and gives its subscriber and contact
// method.
func (m *Module) readUnsubscribe(token string) (string, string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 48 || m.Vault == nil {
		return "", "", false
	}
	// Messages that were sent keep their links, so tokens made under a
	// master key that was replaced still count. Whoever has such a key can
	// unsubscribe somebody with it, and nothing more.
	valid := false
	for _, key := range m.Vault.DeriveEver("notify.unsubscribe") {
		mac := hmac.New(sha256.New, key)
		mac.Write(raw[:32])
		valid = valid || hmac.Equal(mac.Sum(nil)[:16], raw[32:])
	}
	if !valid {
		return "", "", false
	}
	s, _ := uuid.FromBytes(raw[:16])
	c, _ := uuid.FromBytes(raw[16:32])
	return s.String(), c.String(), true
}

// unsubscribeLink is the address an external subscriber unsubscribes
// at, or "" when Core's address is unknown.
func (m *Module) unsubscribeLink(ctx context.Context, subscriberID, contactID string) string {
	if m.Base == nil {
		return ""
	}
	base := strings.TrimRight(m.Base(ctx), "/")
	token := m.unsubscribeToken(subscriberID, contactID)
	if base == "" || token == "" {
		return ""
	}
	return base + "/u/" + token
}

// Unsubscribed answers an unsubscribe.
type Unsubscribed struct {
	OK bool `json:"ok"`
}

// unsubscribe stops every notification to one contact method of an
// external subscriber. It needs only the signed token, and is audited.
func (m *Module) unsubscribe(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err == nil && r.PostForm.Has("n") {
		m.unsubscribeForm(w, r)
		return
	}
	subscriberID, contactID, ok := m.readUnsubscribe(r.PathValue("token"))
	if !ok {
		platform.Error(w, 404, "This unsubscribe link is not valid")
		return
	}
	if err := m.stopContact(r, subscriberID, contactID); err != nil {
		platform.Error(w, 500, "Could not unsubscribe")
		return
	}
	platform.JSON(w, 200, Unsubscribed{OK: true})
}

// stopContact records that an external subscriber's contact method gets
// no more notifications, audited once.
func (m *Module) stopContact(r *http.Request, subscriberID, contactID string) error {
	ctx := r.Context()
	return m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO notify_unsubscribes(subscriber_id,contact_method_id,event_type) SELECT id,$2,'*' FROM notify_subscribers WHERE id=$1
 ON CONFLICT DO NOTHING`, subscriberID, contactID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "notify.unsubscribe", subscriberID, "success", nil, map[string]string{"contactMethodId": contactID})
	})
}
