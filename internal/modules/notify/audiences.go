package notify

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Audience is who a Send step reaches through subscribers' own contact
// methods: a hand-made list, an IAM group, whoever an on-call schedule
// puts on call at the time, or the people given a permission on a
// resource.
type Audience struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Kind is list, group, oncall or resource.
	Kind string      `json:"kind"`
	Ref  AudienceRef `json:"ref"`
	// Members are a list's subscribers.
	Members []string `json:"members"`
	// Reaches is how many subscribers it reaches now (in lists).
	Reaches *int `json:"reaches,omitempty"`
	// Follows names what a group, on-call or resource audience follows.
	Follows   string     `json:"follows,omitempty"`
	Version   int        `json:"version"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `json:"deletedAt"`
}

// AudienceRef is what a group, on-call or resource audience follows.
type AudienceRef struct {
	GroupID      string `json:"groupId,omitempty"`
	ScheduleID   string `json:"scheduleId,omitempty"`
	ResourceKind string `json:"resourceKind,omitempty"`
	ResourceID   string `json:"resourceId,omitempty"`
}

// AudienceInput adds or changes an audience.
type AudienceInput struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Kind        string      `json:"kind"`
	Ref         AudienceRef `json:"ref"`
	Members     []string    `json:"members"`
	Version     int         `json:"version"`
}

// Recipient is someone an audience reaches now, and how: what their
// default preferences take, their contact methods and what holds or
// suppresses deliveries to them now.
type Recipient struct {
	SubscriberID string `json:"subscriberId"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	// MinLevel is the lowest level they get: info, warning or critical.
	MinLevel string `json:"minLevel"`
	// Inbox says whether they get it in their WeManageIt inbox.
	Inbox bool `json:"inbox"`
	// Contacts are their verified contact methods.
	Contacts []RecipientContact `json:"contacts"`
	// QuietHours are theirs, or null; QuietUntil is when the stretch they
	// are in ends, or null outside it. Critical events pass.
	QuietHours *QuietHours `json:"quietHours"`
	QuietUntil *time.Time  `json:"quietUntil"`
	// MutedUntil is set while they mute notifications.
	MutedUntil *time.Time `json:"mutedUntil"`
	// Exceptions is how many event types they have other preferences for.
	Exceptions int `json:"exceptions"`
}

// RecipientContact is a verified contact method of a recipient.
type RecipientContact struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Off is why it gets nothing by default: preference (they do not take
	// the format) or unsubscribed; empty when it is used.
	Off string `json:"off"`
}

var audienceKinds = []string{"list", "group", "oncall", "resource"}

func (m *Module) registerAudiences(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/audiences", m.listAudiences)
	mux.HandleFunc("POST /api/notify/audiences", m.saveAudience)
	mux.HandleFunc("GET /api/notify/audiences/{id}", m.getAudience)
	mux.HandleFunc("PUT /api/notify/audiences/{id}", m.saveAudience)
	mux.HandleFunc("DELETE /api/notify/audiences/{id}", m.trashAudience)
	mux.HandleFunc("POST /api/notify/audiences/{id}/restore", m.trashAudience)
	mux.HandleFunc("GET /api/notify/audiences/{id}/resolve", m.resolveAudience)
}

const audienceColumns = `id::text,name,description,kind,ref,
 ARRAY(SELECT subscriber_id::text FROM notify_audience_members WHERE audience_id=a.id ORDER BY subscriber_id),version,created_at,updated_at,deleted_at`

func scanAudience(row pgx.Row) (Audience, error) {
	var a Audience
	err := row.Scan(&a.ID, &a.Name, &a.Description, &a.Kind, &a.Ref, &a.Members, &a.Version, &a.CreatedAt, &a.UpdatedAt, &a.DeletedAt)
	if a.Members == nil {
		a.Members = []string{}
	}
	return a, err
}

func (m *Module) audience(ctx context.Context, q queryer, id string) (Audience, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Audience{}, pgx.ErrNoRows
	}
	return scanAudience(q.QueryRow(ctx, `SELECT `+audienceColumns+` FROM notify_audiences a WHERE id=$1`, id))
}

func (m *Module) listAudiences(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+audienceColumns+` FROM notify_audiences a WHERE (deleted_at IS NOT NULL)=$1 ORDER BY lower(name)`, r.URL.Query().Get("trash") == "1")
	if err != nil {
		platform.Error(w, 500, "Could not list audiences")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Audience, error) { return scanAudience(row) })
	if err != nil {
		platform.Error(w, 500, "Could not list audiences")
		return
	}
	for i := range out {
		if out[i].DeletedAt == nil {
			if ids, err := m.reach(r.Context(), m.DB, out[i]); err == nil {
				n := len(ids)
				out[i].Reaches = &n
			}
			out[i].Follows = m.follows(r.Context(), out[i])
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getAudience(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	a, err := m.audience(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Audience not found")
		return
	}
	a.Follows = m.follows(r.Context(), a)
	platform.JSON(w, 200, a)
}

// cleanAudience checks an input; only what the kind uses is kept.
func (m *Module) cleanAudience(ctx context.Context, in *AudienceInput) error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Name == "" || len(in.Name) > 80 {
		return inputError("An audience needs a name of up to 80 characters")
	}
	if len(in.Description) > 500 {
		return inputError("description must be under 500 characters")
	}
	if !slices.Contains(audienceKinds, in.Kind) {
		return inputError("kind is list, group, oncall or resource")
	}
	ref := AudienceRef{}
	members := []string{}
	isID := func(s string) bool { _, err := uuid.Parse(s); return err == nil }
	switch in.Kind {
	case "list":
		if len(in.Members) > 1000 {
			return inputError("A list holds at most 1000 subscribers")
		}
		for _, id := range in.Members {
			if !isID(id) {
				return inputError("members are subscriber IDs")
			}
			if !slices.Contains(members, id) {
				members = append(members, id)
			}
		}
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM notify_subscribers WHERE id::text=ANY($1)`, members).Scan(&n); err != nil {
			return err
		}
		if n != len(members) {
			return inputError("members name subscribers that do not exist")
		}
	case "group":
		if !isID(in.Ref.GroupID) {
			return inputError("A group audience needs ref.groupId")
		}
		ref.GroupID = in.Ref.GroupID
	case "oncall":
		if !isID(in.Ref.ScheduleID) {
			return inputError("An on-call audience needs ref.scheduleId")
		}
		ref.ScheduleID = in.Ref.ScheduleID
	case "resource":
		in.Ref.ResourceID = strings.TrimSpace(in.Ref.ResourceID)
		if !refKind.MatchString(in.Ref.ResourceKind) || in.Ref.ResourceID == "" || len(in.Ref.ResourceID) > 200 {
			return inputError("A resource audience needs ref.resourceKind and ref.resourceId")
		}
		ref.ResourceKind, ref.ResourceID = in.Ref.ResourceKind, in.Ref.ResourceID
	}
	in.Ref, in.Members = ref, members
	return nil
}

func (m *Module) saveAudience(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in AudienceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	creating := id == ""
	if !creating {
		current, err := m.audience(ctx, m.DB, id)
		if err != nil {
			platform.Error(w, 404, "Audience not found")
			return
		}
		if current.DeletedAt != nil {
			platform.Error(w, 409, "Restore the audience from Trash before changing it")
			return
		}
		if in.Version == 0 {
			platform.Error(w, 400, "Current version required")
			return
		}
		id = current.ID
	}
	if err := m.cleanAudience(ctx, &in); err != nil {
		var ie inputError
		if errors.As(err, &ie) {
			platform.Error(w, 400, err.Error())
		} else {
			platform.Error(w, 500, "Could not check the audience")
		}
		return
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		action := "notify.audience.update"
		if creating {
			id, action = uuid.NewString(), "notify.audience.create"
			if _, err := tx.Exec(ctx, `INSERT INTO notify_audiences(id,name,description,kind,ref,created_by) VALUES($1,$2,$3,$4,$5,$6)`,
				id, in.Name, in.Description, in.Kind, in.Ref, nullUUID(platform.CurrentUser(r).ID)); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE notify_audiences SET name=$2,description=$3,kind=$4,ref=$5,version=version+1,updated_at=now() WHERE id=$1 AND version=$6 AND deleted_at IS NULL`,
				id, in.Name, in.Description, in.Kind, in.Ref, in.Version)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errConflict
			}
			if _, err := tx.Exec(ctx, `DELETE FROM notify_audience_members WHERE audience_id=$1`, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO notify_audience_members(audience_id,subscriber_id) SELECT $1,unnest($2::uuid[])`, id, in.Members); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, in)
	})
	if errors.Is(err, errConflict) {
		platform.Error(w, 409, "The audience changed since you loaded it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the audience")
		return
	}
	a, _ := m.audience(ctx, m.DB, id)
	status := 200
	if creating {
		status = 201
	}
	platform.JSON(w, status, a)
}

func (m *Module) trashAudience(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	ctx := r.Context()
	action, query := "notify.audience.restore", `UPDATE notify_audiences SET deleted_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NOT NULL RETURNING name`
	if r.Method == "DELETE" {
		action, query = "notify.audience.delete", `UPDATE notify_audiences SET deleted_at=now(),version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NULL RETURNING name`
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, query, r.PathValue("id")).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, r.PathValue("id"), "success", nil, map[string]string{"name": name})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Audience not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not change the audience")
		return
	}
	a, _ := m.audience(ctx, m.DB, r.PathValue("id"))
	platform.JSON(w, 200, a)
}

// reach is the subscribers an audience reaches now, in a stable order:
// subscribers in Trash and people who are not active are left out.
func (m *Module) reach(ctx context.Context, q queryer, a Audience) ([]string, error) {
	switch a.Kind {
	case "list":
		rows, err := q.Query(ctx, `SELECT s.id::text FROM notify_audience_members x JOIN notify_subscribers s ON s.id=x.subscriber_id
 LEFT JOIN users u ON u.id=s.user_id WHERE x.audience_id=$1 AND s.deleted_at IS NULL AND (s.kind='external' OR u.status='active') ORDER BY s.created_at,s.id`, a.ID)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	case "group":
		rows, err := q.Query(ctx, `SELECT user_id::text FROM iam_group_members WHERE group_id::text=$1`, a.Ref.GroupID)
		if err != nil {
			return nil, err
		}
		users, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		return userSubscribers(ctx, q, users)
	case "oncall":
		if m.OnCall == nil {
			return []string{}, nil
		}
		users, err := m.OnCall(ctx, a.Ref.ScheduleID)
		if err != nil {
			return nil, err
		}
		return userSubscribers(ctx, q, users)
	case "resource":
		if m.Concerned == nil {
			return []string{}, nil
		}
		users, err := m.Concerned(ctx, a.Ref.ResourceKind, a.Ref.ResourceID)
		if err != nil {
			return nil, err
		}
		return userSubscribers(ctx, q, users)
	}
	return []string{}, nil
}

func (m *Module) resolveAudience(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	a, err := m.audience(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Audience not found")
		return
	}
	ids, err := m.reach(ctx, m.DB, a)
	if err != nil {
		platform.Error(w, 500, "Could not work out who the audience reaches")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+subscriberColumns+subscriberFrom+` WHERE s.id::text=ANY($1)`, ids)
	if err != nil {
		platform.Error(w, 500, "Could not work out who the audience reaches")
		return
	}
	subs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Subscriber, error) { return scanSubscriber(row) })
	if err != nil {
		platform.Error(w, 500, "Could not work out who the audience reaches")
		return
	}
	byID := map[string]Subscriber{}
	for _, s := range subs {
		byID[s.ID] = s
	}
	out := []Recipient{}
	for _, id := range ids {
		rec, err := m.recipient(ctx, m.DB, byID[id])
		if err != nil {
			platform.Error(w, 500, "Could not work out how the audience is reached")
			return
		}
		out = append(out, rec)
	}
	platform.JSON(w, 200, out)
}

// recipient says how a subscriber is reached now by an event of a type they
// have no preferences of its own for (sendSubscriber decides the same way).
func (m *Module) recipient(ctx context.Context, q queryer, s Subscriber) (Recipient, error) {
	out := Recipient{SubscriberID: s.ID, Kind: s.Kind, Name: s.Name, Contacts: []RecipientContact{}}
	prefs, err := preferences(ctx, q, s)
	if err != nil {
		return out, err
	}
	out.MinLevel, out.QuietHours, out.Exceptions = prefs.Default.MinLevel, prefs.QuietHours, len(prefs.Types)
	out.Inbox = s.Kind == "user" && slices.Contains(prefs.Default.Formats, "inbox")
	now := m.now()
	if prefs.MutedUntil != nil && prefs.MutedUntil.After(now) {
		out.MutedUntil = prefs.MutedUntil
	}
	if qh := prefs.QuietHours; qh != nil {
		if quiet, end := quietUntil(Step{Timezone: qh.Timezone, Days: qh.Days, Start: qh.Start, End: qh.End}, now); quiet {
			out.QuietUntil = &end
		}
	}
	if m.Contacts == nil {
		return out, nil
	}
	contacts, err := m.Contacts.Reachable(ctx, s.UserID, map[bool]string{true: s.ID}[s.Kind == "external"])
	if err != nil {
		return out, err
	}
	rows, err := q.Query(ctx, `SELECT contact_method_id::text FROM notify_unsubscribes WHERE subscriber_id=$1 AND event_type='*'`, s.ID)
	if err != nil {
		return out, err
	}
	unsubscribed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return out, err
	}
	for _, c := range contacts {
		off := ""
		switch {
		case slices.Contains(unsubscribed, c.ID):
			off = "unsubscribed"
		case !slices.Contains(prefs.Default.Formats, formatOfContact(c.Kind)):
			off = "preference"
		}
		out.Contacts = append(out.Contacts, RecipientContact{Kind: c.Kind, Label: c.Label, Off: off})
	}
	return out, nil
}
