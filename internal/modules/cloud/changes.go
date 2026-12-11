package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Resizing, stopping and starting a server WeManageIt created (CP2's
// lifecycle). Each is an operation like a create or destroy: asked for by a
// person with the Create Cloud Servers right on a connection that allows
// changes, checked against the kill switch, the change calendar, the rails
// (for a resize) and the provider's own tags, approved when Settings ask,
// and sent at most once by the active Core's executor, which checks
// everything again just before it sends. Found servers, Unknown servers and
// a pool's servers are never changed this way.

// schemaV4 lets operations resize, stop and start servers, and adds the
// setting that sends them to Approvals.
const schemaV4 = `
ALTER TABLE cloud_operations DROP CONSTRAINT IF EXISTS cloud_operations_kind_check;
ALTER TABLE cloud_operations ADD CONSTRAINT cloud_operations_kind_check CHECK(kind IN ('create','destroy','resize','stop','start'));
ALTER TABLE cloud_settings ADD COLUMN approve_change boolean NOT NULL DEFAULT true;
INSERT INTO module_migrations VALUES('cloud',4);`

// changeKinds are the operations of this file.
var changeKinds = map[string]bool{"resize": true, "stop": true, "start": true}

// ChangeInput asks to resize, stop or start a server. Type is the new size
// of a resize. Confirm is the server's name, typed, for a change that
// interrupts it (stop) or needs it stopped (resize).
type ChangeInput struct {
	Kind    string `json:"kind"`
	Type    string `json:"type"`
	Confirm string `json:"confirm"`
}

// interrupts says whether a change stops what runs on the server, or
// needs it stopped: it asks for the typed name and a recent sign-in.
func interrupts(kind string) bool { return kind == "stop" || kind == "resize" }

// changeable says why a server may not be resized, stopped or started
// through WeManageIt, from its record and what the provider last reported
// (status), or "" when it may.
func changeable(s Server, c Connection, kind, typ, status string) string {
	switch {
	case s.Origin != "created" || s.Ownership != "this" || s.ExternalID == "":
		return "WeManageIt changes only servers it created itself"
	case s.PoolID != "":
		return "This server is its pool's; change the pool instead"
	case !c.Actions:
		return "This connection does not allow changes"
	case !slicesContains([]string{"booting", "enrolled", "enrol_failed"}, s.State):
		return "This server cannot be changed in its current state"
	}
	switch kind {
	case "stop":
		if status == "off" {
			return "The server is already stopped"
		}
	case "start":
		if status != "off" {
			return "The server is not stopped"
		}
	case "resize":
		switch {
		case typ == "":
			return "Choose the new size"
		case typ == s.Type:
			return "The server already has this size"
		case status != "off":
			return "Stop the server before resizing it"
		}
	default:
		return "Resize, stop or start"
	}
	return ""
}

// changeServer asks for a resize, stop or start.
func (m *Module) changeServer(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Changing cloud servers needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in ChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Type = strings.TrimSpace(in.Type)
	if !changeKinds[in.Kind] || len(in.Type) > 100 {
		platform.Error(w, 400, "Resize, stop or start")
		return
	}
	if in.Kind != "resize" {
		in.Type = ""
	}
	sv, ok := m.visible(w, r, viewer{user: u, admin: true}, r.PathValue("id"))
	if !ok {
		return
	}
	st, _, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloud settings")
		return
	}
	if st.Paused {
		platform.Error(w, 409, errPaused.Error())
		return
	}
	c, err := m.connection(ctx, sv.ProviderID)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if why := changeable(sv, c, in.Kind, in.Type, sv.Status); why != "" {
		platform.Error(w, 409, why)
		return
	}
	if interrupts(in.Kind) && strings.TrimSpace(in.Confirm) != sv.Name {
		platform.Error(w, 400, "Type the server's name, "+sv.Name+", to confirm")
		return
	}
	// The provider's own record, fresh: its tags prove it is WeManageIt's,
	// and its status is the one judged.
	p, _, err := m.provider(ctx, c.ID)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	x, found, err := m.ownedForChange(ctx, p, sv)
	if err != nil || !found {
		if err == nil {
			err = errors.New("The provider no longer has this server")
		}
		platform.Error(w, 409, clip(err.Error(), 300))
		return
	}
	if why := changeable(sv, c, in.Kind, in.Type, x.Status); why != "" {
		platform.Error(w, 409, why)
		return
	}
	if interrupts(in.Kind) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	label := changeLabel(in.Kind, sv.Name, in.Type, c.Name)
	servers := []string{}
	if sv.EnvironmentID != "" {
		servers = append(servers, sv.EnvironmentID)
	}
	if err := m.gate(ctx, u, "cloud.server."+in.Kind, label, servers, false); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not ask for the change")
		return
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		platform.Error(w, 500, "Could not ask for the change")
		return
	}
	var monthly int64
	if in.Kind == "resize" {
		// The rails with the new size in place of the old.
		if monthly, _, _, err = m.checkRails(ctx, tx, c, in.Type, sv.Location, sv.ID); err != nil {
			var re railError
			if errors.As(err, &re) {
				platform.Error(w, 409, re.msg)
				return
			}
			platform.Error(w, 500, "Could not ask for the change")
			return
		}
	}
	opID, state := platform.ID(), "queued"
	if st.ApproveChange {
		state = "approval"
	}
	req, _ := json.Marshal(map[string]string{"name": sv.Name, "externalId": sv.ExternalID, "type": in.Type, "from": sv.Type, "location": sv.Location})
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,request,monthly,requested_by,requested_by_id,created_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10)`, opID, c.ID, sv.ID, in.Kind, state, req, monthly, u.Username, u.ID, m.now().UTC()); err != nil {
		if strings.Contains(err.Error(), "cloud_operations_one_open") {
			platform.Error(w, 409, "This server already has a change waiting")
			return
		}
		platform.Error(w, 500, "Could not ask for the change")
		return
	}
	if state == "approval" {
		if err := m.openApproval(ctx, tx, st, u, opID, label, fmt.Sprintf("%s asks to %s.", u.Username, strings.ToLower(label[:1])+label[1:])); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	details := map[string]any{"operation": opID, "connection": c.Name, "name": sv.Name, "externalId": sv.ExternalID, "approval": state == "approval"}
	if in.Kind == "resize" {
		details["from"], details["to"], details["monthly"] = sv.Type, in.Type, formatMicros(monthly)+" "+c.Currency
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "cloud.server."+in.Kind, sv.ID, "success", details)); err != nil {
		platform.Error(w, 500, "Could not ask for the change")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not ask for the change")
		return
	}
	m.syncSoon("")
	o, _ := m.operation(ctx, opID)
	platform.JSON(w, 202, o)
}

func changeLabel(kind, name, typ, conn string) string {
	switch kind {
	case "resize":
		return "Resize cloud server " + name + " to " + typ + " on " + conn
	case "stop":
		return "Stop cloud server " + name + " on " + conn
	}
	return "Start cloud server " + name + " on " + conn
}

// ownedForChange is owned without the destroy's own refusals (delete
// protection and data volumes do not keep a server from being stopped,
// started or resized): the tags must still prove WeManageIt created it.
func (m *Module) ownedForChange(ctx context.Context, p Provider, s Server) (Machine, bool, error) {
	_, installation, err := m.settings(ctx)
	if err != nil {
		return Machine{}, false, err
	}
	x, found, err := p.Get(ctx, s.ExternalID)
	if err != nil || !found {
		return x, found, err
	}
	if x.Tags[tagInstall] != installation || x.Tags[tagServer] != s.ID || x.ID != s.ExternalID {
		return x, true, errOwnership
	}
	return x, true, nil
}

// runChange sends one resize, stop or start, after checking everything
// again: the kill switch and the claim under the connection's lock, the
// rails (a resize), the record, the change calendar, and the provider's
// tags and status read just before the request.
func (m *Module) runChange(ctx context.Context, id string) error {
	st, _, err := m.settings(ctx)
	if err != nil || st.Paused {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var provider string
	if err = tx.QueryRow(ctx, `SELECT provider_id::text FROM cloud_operations WHERE id::text=$1`, id).Scan(&provider); err != nil {
		return err
	}
	if err = m.lockProvider(ctx, tx, provider); err != nil {
		return err
	}
	var paused bool
	if err = tx.QueryRow(ctx, `SELECT paused FROM cloud_settings WHERE id FOR SHARE`).Scan(&paused); err != nil || paused {
		return err
	}
	o, ok, err := m.claim(ctx, tx, id)
	if err != nil || !ok {
		return err
	}
	refuse := func(msg string) error {
		if _, err := tx.Exec(ctx, `UPDATE cloud_operations SET state='queued',sent_at=NULL WHERE id::text=$1`, o.id); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		m.finish(ctx, o, "failed", "", msg+"; nothing was sent", "")
		return nil
	}
	c, err := m.connection(ctx, o.provider)
	if err != nil {
		return refuse("The connection is gone")
	}
	if o.kind == "resize" {
		// The rails again, under the lock: prices, other servers and the
		// rails themselves may have changed while it waited.
		if _, _, _, err := m.checkRails(ctx, tx, c, o.request["type"], o.request["location"], o.server); err != nil {
			var re railError
			if errors.As(err, &re) {
				return refuse(re.msg)
			}
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	p, _, err := m.provider(ctx, o.provider)
	if err != nil {
		m.finish(ctx, o, "failed", "", clip(err.Error(), 200)+"; nothing was sent", "")
		return nil
	}
	return m.sendChange(ctx, p, o)
}

// mayChange is checked from fresh records immediately before every
// request, the first and any sent again after a lost answer.
func (m *Module) mayChange(ctx context.Context, o opRow, sv Server, status string) string {
	st, _, err := m.settings(ctx)
	if err != nil {
		return "Could not read the Cloud settings"
	}
	if st.Paused {
		return errPaused.Error()
	}
	c, err := m.connection(ctx, o.provider)
	if err != nil || sv.ProviderID != o.provider {
		return "The connection is gone"
	}
	if sv.ID != o.server || sv.ExternalID == "" || sv.ExternalID != o.request["externalId"] {
		return "The server's record no longer names the server this change was asked for"
	}
	if o.kind == "resize" && sv.Type != o.request["from"] {
		return "The server's size changed since this was asked for"
	}
	if why := changeable(sv, c, o.kind, o.request["type"], status); why != "" {
		return why
	}
	servers := []string{}
	if sv.EnvironmentID != "" {
		servers = append(servers, sv.EnvironmentID)
	}
	if err := m.gate(ctx, platform.User{ID: o.requestedByID, Username: o.requestedBy}, "cloud.server."+o.kind, changeLabel(o.kind, sv.Name, o.request["type"], c.Name), servers, false); err != nil {
		return "The change calendar refuses it now: " + clip(err.Error(), 200)
	}
	return ""
}

// done says whether the provider already shows a change as made.
func changeDone(kind, typ string, x Machine) bool {
	switch kind {
	case "stop":
		return x.Status == "off"
	case "start":
		return x.Status == "running"
	case "resize":
		return x.Type == typ
	}
	return false
}

func (m *Module) sendChange(ctx context.Context, p Provider, o opRow) error {
	sv, err := m.server(ctx, o.server)
	if err != nil {
		m.finish(ctx, o, "failed", "", "The server's record is gone; nothing was sent", "")
		return nil
	}
	x, found, err := m.ownedForChange(ctx, p, sv)
	switch {
	case err == nil && !found:
		m.finish(ctx, o, "failed", "", "The provider no longer has the server; nothing was sent", "")
		return nil
	case errors.Is(err, errOwnership):
		msg := "The provider's tags on this server do not prove WeManageIt created it; nothing was sent"
		m.finish(ctx, o, "failed", "", msg, "")
		m.alert(ctx, "cloud-operation:"+o.id, "critical", "Cloud server "+sv.Name+" was not changed", msg)
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET ownership='claimed' WHERE id::text=$1`, sv.ID)
		return nil
	case errors.Is(err, errUncertain):
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET state='sent',message=$2 WHERE id::text=$1 AND state IN ('sending','sent')`, o.id, clip(err.Error(), 300))
		return nil
	case err != nil:
		m.finish(ctx, o, "failed", "", clip(err.Error(), 300)+"; nothing was sent", "")
		return nil
	}
	// Sent before and already made (the answer was lost): done, never sent
	// again.
	if o.attempts > 1 && changeDone(o.kind, o.request["type"], x) {
		m.changed(ctx, o, x)
		return nil
	}
	// The provider's status is the one judged; a stop of a server that is
	// already off is done without sending anything.
	if o.kind == "stop" && x.Status == "off" || o.kind == "start" && x.Status == "running" {
		m.changed(ctx, o, x)
		return nil
	}
	if why := m.mayChange(ctx, o, sv, x.Status); why != "" {
		if o.attempts > 1 {
			why = "The change was not confirmed, and was not sent again: " + why + ". Check the provider account"
			m.alert(ctx, "cloud-operation:"+o.id, "warning", "Changing cloud server "+sv.Name+" is not confirmed", clip(why, 300))
			m.finish(ctx, o, "failed", "", why, "")
			return nil
		}
		m.finish(ctx, o, "failed", "", why+"; nothing was sent", "")
		return nil
	}
	if o.kind == "resize" {
		err = p.Resize(ctx, sv.ExternalID, o.request["type"])
	} else {
		err = p.Power(ctx, sv.ExternalID, o.kind)
	}
	if err != nil {
		var pe *ProviderError
		if errors.As(err, &pe) && pe.Definite {
			m.finish(ctx, o, "failed", "", "The provider refused the change", pe.Error())
			m.alert(ctx, "cloud-operation:"+o.id, "warning", "Changing cloud server "+sv.Name+" failed", clip(pe.Error(), 300))
			return nil
		}
		// The answer did not arrive. The next round reads the server: a
		// change already made is done; otherwise it is checked again and
		// sent again, at most three times.
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET state='sent',message=$2 WHERE id::text=$1 AND state IN ('sending','sent')`, o.id, clip(err.Error(), 300))
		return nil
	}
	m.changed(ctx, o, x)
	return nil
}

// changed closes a change the provider accepted (or already shows), and
// keeps the record's size and price in step with a resize at once, so the
// rails count the new price before the next read.
func (m *Module) changed(ctx context.Context, o opRow, x Machine) {
	answer := map[string]string{"resize": "Resized to " + o.request["type"], "stop": "Stopping", "start": "Starting"}[o.kind]
	if o.kind == "resize" {
		price, vcpus, memoryMB, known := m.priceOf(ctx, m.DB, o.provider, o.request["type"], o.request["location"])
		if known {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET type=$2,vcpus=$3,memory_mb=$4,monthly=$5 WHERE id::text=$1`, o.server, o.request["type"], vcpus, memoryMB, price)
		} else {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET type=$2 WHERE id::text=$1`, o.server, o.request["type"])
		}
	} else if changeDone(o.kind, "", x) {
		// Only what the provider showed: an accepted shutdown may still be
		// under way, and the next read records it.
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET status=$2 WHERE id::text=$1`, o.server, x.Status)
	}
	m.finish(ctx, o, "done", "", "", answer)
	m.syncSoon("")
}

// reconcileChange follows a change whose answer was lost: done when the
// provider shows it made, sent again (after every check) otherwise, and
// given up after three tries.
func (m *Module) reconcileChange(ctx context.Context, p Provider, o opRow) {
	sv, err := m.server(ctx, o.server)
	if err != nil {
		return
	}
	if o.request == nil {
		o.request = map[string]string{}
	}
	giveUp := func() {
		m.finish(ctx, o, "failed", "", "The provider did not confirm the change; it was not sent again. Check the provider account", "")
		m.alert(ctx, "cloud-operation:"+o.id, "warning", "Changing cloud server "+sv.Name+" is not confirmed", "Check the provider account.")
	}
	x, found, err := m.ownedForChange(ctx, p, sv)
	switch {
	case errors.Is(err, errUncertain):
		// The provider is not answering: wait, within the recovery window.
		if o.sentAt != nil && m.now().Sub(*o.sentAt) >= recoveryWindow {
			giveUp()
		}
		return
	case err != nil || !found:
		// Hand the ownership and gone cases to sendChange's answers.
		if o.attempts < 3 {
			_ = m.sendChange(ctx, p, o)
		} else {
			giveUp()
		}
		return
	case changeDone(o.kind, o.request["type"], x):
		m.changed(ctx, o, x)
		return
	}
	// Still moving (starting, migrating), or sent moments ago: wait rather
	// than ask again, until the recovery window ends.
	recent := o.sentAt != nil && m.now().Sub(*o.sentAt) < changeSettle
	if x.Status == "starting" || recent {
		if o.sentAt != nil && m.now().Sub(*o.sentAt) >= recoveryWindow {
			giveUp()
		}
		return
	}
	if o.attempts >= 3 {
		giveUp()
		return
	}
	// Sent again after every check, as a new attempt.
	now := m.now().UTC()
	if _, err := m.DB.Exec(ctx, `UPDATE cloud_operations SET attempts=attempts+1,sent_at=$2 WHERE id::text=$1 AND state IN ('sending','sent')`, o.id, now); err != nil {
		return
	}
	o.attempts++
	o.sentAt = &now
	_ = m.sendChange(ctx, p, o)
}

// changeSettle is how long a sent change is given to show before it is
// asked for again.
const changeSettle = 2 * time.Minute
