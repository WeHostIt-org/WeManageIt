package incidents

import (
	"context"
	"errors"
	"net/http"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// owner is who a contact method belongs to: a person (their own methods,
// under My on-call) or one of Notifications' external subscribers, people
// without accounts whose methods those who manage notifications keep.
type owner struct {
	// col is the owning column, user_id or subscriber_id.
	col string
	id  string
	// audit prefixes the audit actions.
	audit string
	// codeHelp says where a verification code is entered.
	codeHelp string
}

func userOwner(r *http.Request) owner {
	return owner{col: "user_id", id: platform.CurrentUser(r).ID, audit: "incident.contact",
		codeHelp: "Enter this code in My on-call to verify this contact method. It expires in 15 minutes."}
}

func subscriberOwner(id string) owner {
	return owner{col: "subscriber_id", id: id, audit: "notify.subscriber.contact",
		codeHelp: "Give this code to the person who added this address to WeManageIt. It expires in 15 minutes."}
}

// SubscriberContacts serves an external subscriber's contact methods for
// Notifications, which has already checked the subscriber and the
// caller's right: op is list, save (contactID "" adds one), delete, verify
// or test. Requests and answers are as for /api/me/contact-methods.
func (m *Module) SubscriberContacts(w http.ResponseWriter, r *http.Request, op, subscriberID, contactID string) {
	o := subscriberOwner(subscriberID)
	switch op {
	case "list":
		m.listContactsOf(w, r, o)
	case "save":
		m.saveContactOf(w, r, o, contactID)
	case "delete":
		m.deleteContactOf(w, r, o, contactID)
	case "verify":
		m.verifyContactOf(w, r, o, contactID)
	case "test":
		m.testContactOf(w, r, o, contactID)
	default:
		platform.Error(w, 404, "Not found")
	}
}

// Reachable lists the verified contact methods of a person (userID) or an
// external subscriber, oldest first.
func (m *Module) Reachable(ctx context.Context, userID, subscriberID string) ([]alerts.ContactRef, error) {
	col, id := "user_id", userID
	if userID == "" {
		col, id = "subscriber_id", subscriberID
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,label FROM contact_methods WHERE `+col+`::text=$1 AND verified_at IS NOT NULL ORDER BY created_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []alerts.ContactRef{}
	for rows.Next() {
		var c alerts.ContactRef
		if err := rows.Scan(&c.ID, &c.Kind, &c.Label); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Describe gives an external subscriber's contact method's kind and hint,
// for the unsubscribe page; never its destination.
func (m *Module) Describe(ctx context.Context, subscriberID, contactID string) (string, string, error) {
	var kind, hint string
	err := m.DB.QueryRow(ctx, `SELECT kind,hint FROM contact_methods WHERE id::text=$1 AND subscriber_id::text=$2`, contactID, subscriberID).Scan(&kind, &hint)
	return kind, hint, err
}

// SendToContact delivers a Notifications message to one verified contact
// method, as pages are sent: email and SMS through the paging provider
// that applies (or the instance's mail settings), others to the stored
// destination through the guarded client. The error never holds the
// destination.
func (m *Module) SendToContact(ctx context.Context, id string, n alerts.Notification) error {
	var kind, sealed, ownerID string
	err := m.DB.QueryRow(ctx, `SELECT kind,destination,COALESCE(user_id,subscriber_id)::text FROM contact_methods WHERE id::text=$1 AND verified_at IS NOT NULL`, id).Scan(&kind, &sealed, &ownerID)
	if err != nil {
		return errors.New("the contact method was removed or is not verified")
	}
	f, err := m.openContact(ownerID, sealed)
	if err != nil {
		return errors.New("the stored contact method could not be read")
	}
	// A template's text replaces the standard text everywhere, including
	// email sent through the instance's mail settings.
	if n.Title != "" {
		n.Alert.Title = n.Title
	}
	if n.Body != "" {
		n.Alert.Message = n.Body
	}
	ctx = alerts.WithFromAddress(alerts.WithFromName(ctx, n.FromName), n.FromAddress)
	if err = m.sendContact(ctx, ownerID, "", kind, f, n); err != nil {
		msg := scrub(err.Error())
		_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET last_result=$2 WHERE id::text=$1`, id, msg)
		return errors.New(msg)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET last_result='sent',last_sent_at=now() WHERE id::text=$1`, id)
	return nil
}

// ScheduleExists says whether an on-call schedule exists.
func (m *Module) ScheduleExists(ctx context.Context, scheduleID string) bool {
	_, _, err := m.loadSchedule(own(ctx), m.DB, scheduleID)
	return err == nil
}

// OnCallNow is who a schedule puts on call now: one person, or none.
func (m *Module) OnCallNow(ctx context.Context, scheduleID string) ([]string, error) {
	_, ro, err := m.loadSchedule(own(ctx), m.DB, scheduleID)
	if errors.Is(err, errNotFound) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if u, _ := ro.at(m.now()); u != "" {
		return []string{u}, nil
	}
	return []string{}, nil
}
