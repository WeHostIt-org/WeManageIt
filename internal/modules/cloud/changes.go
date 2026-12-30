package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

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
var changeKinds = map[string]bool{"resize": true, "stop": true, "start": true, "reboot": true, "rescue": true, "unrescue": true, "rebuild": true, "snapshot": true}

// sentOnce are the changes that are never sent again after a lost answer:
// a second reboot, rebuild or snapshot is another one, not the same.
var sentOnce = map[string]bool{"reboot": true, "rescue": true, "unrescue": true, "rebuild": true, "snapshot": true}

const changeChoices = "Resize, stop, start, reboot, rescue, end rescue, rebuild or snapshot"

// ChangeInput asks for a change of a server. Type is the new size of a
// resize. Confirm is the server's name, typed, for a change that
// interrupts it (stop, reboot, rescue, rebuild) or needs it stopped
// (resize). Image is what a rebuild installs: an image of the catalog, or
// one of this server's own snapshots by its ID here (SnapshotID). SSHKeys
// are the keys, by their IDs here, that may sign in to the rescue system.
type ChangeInput struct {
	Kind       string   `json:"kind"`
	Type       string   `json:"type"`
	Confirm    string   `json:"confirm"`
	Image      string   `json:"image"`
	SnapshotID string   `json:"snapshotId"`
	SSHKeys    []string `json:"sshKeys"`
	// Name is a snapshot's; empty names it after the server and the day.
	Name string `json:"name"`
	// Check answers what would be done, with every check, and does nothing.
	// Restart lets it judge a resize or a start as if the server was
	// stopped already, for a Flow that stops it first.
	Check   bool `json:"check"`
	Restart bool `json:"restart"`
}

// interrupts says whether a change stops what runs on the server, or
// needs it stopped: it asks for the typed name and a recent sign-in.
func interrupts(kind string) bool {
	return kind == "stop" || kind == "resize" || kind == "reboot" || kind == "rescue" || kind == "unrescue" || kind == "rebuild"
}

// changeable says why a server may not be resized, stopped or started
// through WeManageIt, from its record and what the provider last reported
// (status), or "" when it may.
func changeable(s Server, c Connection, kind, typ, status string) string {
	switch {
	case s.Origin != "created" || s.Ownership != "this" || s.ExternalID == "":
		return "WeManageIt changes only servers it created itself"
	case s.PoolID != "" && kind != "reboot" && kind != "snapshot":
		return "This server is its pool's; change the pool instead"
	case !c.Actions:
		return "This connection does not allow changes"
	case !slicesContains([]string{"booting", "enrolled", "enrol_failed"}, s.State):
		return "This server cannot be changed in its current state"
	}
	info, _ := providerInfo(c.Provider)
	if ability := map[string]string{"reboot": "reboot", "rescue": "rescue", "unrescue": "rescue", "rebuild": "rebuild", "snapshot": "snapshot"}[kind]; ability != "" && !slicesContains(info.Abilities, ability) {
		return info.Label + " has no such action in its API"
	}
	switch kind {
	case "reboot":
		if status != "running" {
			return "The server is not running"
		}
	case "rescue":
		if s.Rescue {
			return "The server is already in its rescue system"
		}
		if status != "running" {
			return "Start the server before rescuing it"
		}
	case "unrescue":
		if !s.Rescue {
			return "The server is not in its rescue system"
		}
	case "rebuild":
		switch {
		case !c.Destroy:
			return "A rebuild erases the server's disk, and this connection does not allow destroying"
		case s.Protected || s.ProviderProtected:
			return "This server is protected"
		case s.Rescue:
			return "End the rescue system first"
		}
	case "snapshot":
		if status != "running" && status != "off" {
			return "Wait until the server is running or stopped"
		}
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
		return changeChoices
	}
	return ""
}

// changeServer asks for a change of a server.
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
		platform.Error(w, 400, changeChoices)
		return
	}
	// A rebuild erases the server: it needs the separated right as a
	// destroy does.
	if in.Kind == "rebuild" && !m.may(ctx, u, DestroyRight) {
		platform.Error(w, 403, "Rebuilding erases a server, so it needs the Destroy Cloud Servers right")
		return
	}
	sv, ok := m.visible(w, r, viewer{user: u, admin: true}, r.PathValue("id"))
	if !ok {
		return
	}
	a := m.asker(w, r, in.Check)
	o, code, msg := m.requestChange(ctx, u, sv, in, changeOptions{asker: a}, func(details map[string]any) platform.AuditEntry {
		return platform.Entry(r, "cloud.server."+in.Kind, sv.ID, "success", details)
	})
	a.answer(w, o, code, msg)
}

// changeOptions say how a change was asked for: Origin schedule is the
// snapshot schedule's own, which waits for no approval because the
// schedule was a person's decision.
type changeOptions struct {
	Origin string
	*asker
}

// snapshotMonthly estimates a snapshot's month from the whole disk, the
// most it can hold; ok is false when the price is not known.
func (m *Module) snapshotMonthly(ctx context.Context, sv Server) (int64, bool) {
	p := m.unitPrice(ctx, m.DB, sv.ProviderID, priceSnapshotGB)
	return p * int64(sv.DiskGB), p > 0 && sv.DiskGB > 0
}

// monthlyRail checks more monthly cost against the connection's rail,
// under its lock.
func (m *Module) monthlyRail(ctx context.Context, tx pgx.Tx, c Connection, more int64, exclude string) error {
	_, total, err := usage(ctx, tx, c.ID, exclude)
	if err != nil {
		return err
	}
	if most, _ := parseMicros(c.MaxMonthly); total+more > most {
		return railError{msg: fmt.Sprintf("This would bring the estimated monthly cost to %s %s, above the connection's %s", formatMicros(total+more), c.Currency, c.MaxMonthly)}
	}
	return nil
}

// prepare completes a change's request: what a rebuild installs, who may
// sign in to the rescue system, a snapshot's name.
func (m *Module) prepare(ctx context.Context, sv Server, c Connection, in ChangeInput, req map[string]string) (int, string) {
	switch in.Kind {
	case "resize":
		req["type"], req["from"] = in.Type, sv.Type
	case "rescue":
		if c.Provider != Hetzner {
			break
		}
		keys, err := m.resourceIDs(ctx, c.ID, "ssh-key", "", in.SSHKeys)
		if err != nil {
			return 400, err.Error()
		}
		if len(keys) == 0 {
			return 400, "Choose at least one SSH key: the rescue system is reached only with it"
		}
		req["sshKeys"] = strings.Join(keys, ",")
	case "rebuild":
		if in.SnapshotID != "" {
			var ext, name string
			if m.DB.QueryRow(ctx, `SELECT external_id,name FROM cloud_resources WHERE id::text=$1 AND provider_id::text=$2 AND kind='snapshot' AND origin='created' AND server_id::text=$3 AND gone_at IS NULL AND status='available'`,
				in.SnapshotID, c.ID, sv.ID).Scan(&ext, &name) != nil {
				return 400, "Choose one of this server's own snapshots"
			}
			req["image"], req["imageName"] = ext, "snapshot "+name
			break
		}
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind='image' AND item=$2)`, c.ID, in.Image).Scan(&ok)
		if !ok {
			return 400, "Choose an image from the connection's catalog"
		}
		req["image"], req["imageName"] = in.Image, in.Image
	case "snapshot":
		name := clip(in.Name, 80)
		if name == "" {
			name = sv.Name + " " + m.now().UTC().Format("2006-01-02 15:04")
		}
		if !nameRE.MatchString(name) {
			return 400, "The snapshot's name has letters, digits, spaces and simple punctuation"
		}
		req["snapshot"] = name
	}
	return 0, ""
}

// requestChange asks for a change of a server as u: every check of a
// person's change applies, whoever asks.
func (m *Module) requestChange(ctx context.Context, u platform.User, sv Server, in ChangeInput, opts changeOptions, audit func(details map[string]any) platform.AuditEntry) (Operation, int, string) {
	const failed = "Could not ask for the change"
	fail := func(code int, msg string) (Operation, int, string) { return Operation{}, code, msg }
	if in.Kind != "resize" {
		in.Type = ""
	}
	st, _, err := m.settings(ctx)
	if err != nil {
		return fail(500, "Could not read the Cloud settings")
	}
	if st.Paused {
		return fail(409, errPaused.Error())
	}
	c, err := m.connection(ctx, sv.ProviderID)
	if err != nil {
		return fail(404, "There is no such provider connection")
	}
	assumed := func(status string) string {
		if in.Check && in.Restart && (in.Kind == "resize" || in.Kind == "start") && status == "running" {
			return "off"
		}
		return status
	}
	if why := changeable(sv, c, in.Kind, in.Type, assumed(sv.Status)); why != "" {
		return fail(409, why)
	}
	if opts.Origin == "" && !in.Check && interrupts(in.Kind) && strings.TrimSpace(in.Confirm) != sv.Name {
		return fail(400, "Type the server's name, "+sv.Name+", to confirm")
	}
	req := map[string]string{"name": sv.Name, "externalId": sv.ExternalID, "location": sv.Location}
	if code, msg := m.prepare(ctx, sv, c, in, req); code != 0 {
		return fail(code, msg)
	}
	// The provider's own record, fresh: its tags prove it is WeManageIt's,
	// and its status is the one judged.
	p, _, err := m.provider(ctx, c.ID)
	if err != nil {
		return fail(502, err.Error())
	}
	x, found, err := m.ownedForChange(ctx, p, sv)
	if err != nil || !found {
		if err == nil {
			err = errors.New("The provider no longer has this server")
		}
		return fail(409, clip(err.Error(), 300))
	}
	if why := changeable(sv, c, in.Kind, in.Type, assumed(x.Status)); why != "" {
		return fail(409, why)
	}
	if interrupts(in.Kind) && !opts.asker.signedIn() {
		return fail(-1, "")
	}
	label := changeLabel(in.Kind, sv.Name, firstNonEmpty(in.Type, req["imageName"]), c.Name)
	servers := []string{}
	if sv.EnvironmentID != "" {
		servers = append(servers, sv.EnvironmentID)
	}
	if err := m.gate(ctx, u, "cloud.server."+in.Kind, label, servers, opts.Origin != ""); err != nil {
		return fail(409, err.Error())
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return fail(500, failed)
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		return fail(500, failed)
	}
	var monthly int64
	switch in.Kind {
	case "resize":
		// The rails with the new size in place of the old.
		monthly, _, _, err = m.checkRails(ctx, tx, c, in.Type, sv.Location, sv.ID)
	case "snapshot":
		var known bool
		if monthly, known = m.snapshotMonthly(ctx, sv); !known {
			return fail(409, "The price of a snapshot is not known; read the catalog again")
		}
		err = m.monthlyRail(ctx, tx, c, monthly, "")
	}
	if err != nil {
		var re railError
		if errors.As(err, &re) {
			return fail(409, re.msg)
		}
		return fail(500, failed)
	}
	shown := label
	if in.Kind == "resize" {
		shown += " (now " + sv.Type + "), about " + formatMicros(monthly) + " " + c.Currency + " a month"
	}
	if done, code, msg := m.settle(ctx, opts.asker, u, shown, c.Currency, monthly, in.Kind, sv.ID, req); done {
		return fail(code, msg)
	}
	opID, state, origin, approvedBy := platform.ID(), "queued", firstNonEmpty(opts.Origin, "manual"), opts.asker.approvedBy(st)
	if opts.Origin == "" && approvedBy == "" && (st.ApproveChange || in.Kind == "rebuild" && st.ApproveDestroy) {
		state = "approval"
	}
	raw, _ := json.Marshal(req)
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,origin,state,request,monthly,requested_by,requested_by_id,created_at,answered_by)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, opID, c.ID, sv.ID, in.Kind, origin, state, raw, monthly, u.Username, u.ID, m.now().UTC(), approvedBy); err != nil {
		if strings.Contains(err.Error(), "cloud_operations_one_open") {
			return fail(409, "This server already has a change waiting")
		}
		return fail(500, failed)
	}
	if state == "approval" {
		text := fmt.Sprintf("%s asks to %s.", u.Username, strings.ToLower(label[:1])+label[1:])
		if in.Kind == "rebuild" {
			text += " Everything on the server's disk is erased."
		}
		if err := m.openApproval(ctx, tx, st, u, opID, label, text); err != nil {
			return fail(409, err.Error())
		}
	}
	details := map[string]any{"operation": opID, "connection": c.Name, "name": sv.Name, "externalId": sv.ExternalID, "approval": state == "approval"}
	if approvedBy != "" {
		details["approvedBy"] = approvedBy
	}
	switch in.Kind {
	case "resize":
		details["from"], details["to"], details["monthly"] = sv.Type, in.Type, formatMicros(monthly)+" "+c.Currency
	case "rebuild":
		details["image"] = req["imageName"]
	case "snapshot":
		details["snapshot"], details["monthly"] = req["snapshot"], formatMicros(monthly)+" "+c.Currency
	}
	if err = platform.WriteAudit(ctx, tx, audit(details)); err != nil {
		return fail(500, failed)
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return fail(500, failed)
	}
	m.syncSoon("")
	o, _ := m.operation(ctx, opID)
	return o, 0, ""
}

func changeLabel(kind, name, typ, conn string) string {
	switch kind {
	case "resize":
		return "Resize cloud server " + name + " to " + typ + " on " + conn
	case "stop":
		return "Stop cloud server " + name + " on " + conn
	case "reboot":
		return "Reboot cloud server " + name + " on " + conn
	case "rescue":
		return "Restart cloud server " + name + " into its rescue system on " + conn
	case "unrescue":
		return "Restart cloud server " + name + " out of its rescue system on " + conn
	case "rebuild":
		return "Rebuild cloud server " + name + " with " + typ + " on " + conn
	case "snapshot":
		return "Snapshot cloud server " + name + " on " + conn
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
	if o.kind == "resize" || o.kind == "snapshot" {
		// The rails again, under the lock: prices, other servers and the
		// rails themselves may have changed while it waited. The change
		// itself is already counted (usage counts waiting ones).
		if o.kind == "resize" {
			_, _, _, err = m.checkRails(ctx, tx, c, o.request["type"], o.request["location"], o.server)
		} else {
			err = m.monthlyRail(ctx, tx, c, 0, "")
		}
		if err != nil {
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
	if err := m.gate(ctx, platform.User{ID: o.requestedByID, Username: o.requestedBy}, "cloud.server."+o.kind, changeLabel(o.kind, sv.Name, firstNonEmpty(o.request["type"], o.request["imageName"]), c.Name), servers, o.origin != "manual"); err != nil {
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
	undo := func() {}
	switch {
	case o.kind == "resize":
		err = p.Resize(ctx, sv.ExternalID, o.request["type"])
	case sentOnce[o.kind]:
		var act ActInput
		if act, undo, err = m.actInput(ctx, sv, o); err != nil {
			m.finish(ctx, o, "failed", "", clip(err.Error(), 200)+"; nothing was sent", "")
			return nil
		}
		err = p.Act(ctx, sv.ExternalID, o.kind, act)
	default:
		err = p.Power(ctx, sv.ExternalID, o.kind)
	}
	if err != nil {
		var pe *ProviderError
		if errors.As(err, &pe) && pe.Definite {
			undo()
			answer := pe.Error()
			if strings.Contains(answer, "cloud-config") || strings.Contains(answer, "onboarding") {
				// A provider may repeat the request, the new key included.
				answer = fmt.Sprintf("The provider answered %d; its message repeated the request and is not kept", pe.Status)
			}
			m.finish(ctx, o, "failed", "", "The provider refused the change", answer)
			m.alert(ctx, "cloud-operation:"+o.id, "warning", "Changing cloud server "+sv.Name+" failed", clip(answer, 300))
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
	answer := map[string]string{"resize": "Resized to " + o.request["type"], "stop": "Stopping", "start": "Starting", "reboot": "Rebooting", "rescue": "Restarting into the rescue system",
		"unrescue": "Restarting from its own disk", "rebuild": "Rebuilding with " + o.request["imageName"], "snapshot": "Taking snapshot " + o.request["snapshot"]}[o.kind]
	switch o.kind {
	case "rescue", "unrescue":
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET rescue=$2 WHERE id::text=$1`, o.server, o.kind == "rescue")
	case "rebuild":
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET rescue=false,image=$2 WHERE id::text=$1`, o.server, clip(o.request["imageName"], 64))
	case "snapshot":
		// The snapshot is written for a while yet; the next reads show it.
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_providers SET resources_at=NULL WHERE id::text=$1`, o.provider)
	}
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
	if sentOnce[o.kind] {
		m.reconcileOnce(ctx, p, o, sv)
		return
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

// actInput is what a change that is sent once sends. For a rebuild that
// installs the agent again it issues the single-use key and puts the
// server back to booting before anything is sent; undo takes that back
// when the provider certainly did nothing.
func (m *Module) actInput(ctx context.Context, sv Server, o opRow) (ActInput, func(), error) {
	undo := func() {}
	in := ActInput{Image: o.request["image"]}
	if k := o.request["sshKeys"]; k != "" {
		in.SSHKeys = strings.Split(k, ",")
	}
	_, installation, err := m.settings(ctx)
	if err != nil {
		return in, undo, errors.New("Could not read the Cloud settings")
	}
	switch o.kind {
	case "snapshot":
		in.Name = snapshotName(o.request["snapshot"], o.id)
		in.Tags = map[string]string{tagInstall: installation, tagServer: sv.ID, tagOp: o.id}
	case "rebuild":
		info, _ := providerInfo(sv.Provider)
		if !slicesContains(info.Abilities, "reinstall") {
			break
		}
		st, _, err := m.settings(ctx)
		if err != nil {
			return in, undo, errors.New("Could not read the Cloud settings")
		}
		ttl := time.Duration(st.EnrolMinutes) * time.Minute
		var key MachineInstall
		switch {
		case sv.EnvironmentID != "" && m.Reinstall != nil:
			key, err = m.Reinstall(ctx, "Cloud: "+sv.Name, sv.EnvironmentID, ttl)
		case sv.EnvironmentID == "" && m.Install != nil:
			key, err = m.Install(ctx, "Cloud: "+sv.Name, sv.Name, ttl, true)
		default:
			err = errors.New("Servers cannot enrol in this edition")
		}
		if err != nil {
			return in, undo, err
		}
		var base *Baseline
		if st.Baseline {
			// Hardened again as when it was created, with the rules its
			// firewall template has now.
			var template string
			_ = m.DB.QueryRow(ctx, `SELECT COALESCE(request->>'firewallTemplate','') FROM cloud_operations WHERE server_id::text=$1 AND kind='create' LIMIT 1`, sv.ID).Scan(&template)
			base = &Baseline{Rules: m.templateRules(ctx, template)}
		}
		if in.UserData, err = userData(key, sv.Name, base); err != nil {
			m.revoke(ctx, key.KeyID)
			return in, undo, err
		}
		var before struct {
			key, state string
			by         *time.Time
		}
		if err = m.DB.QueryRow(ctx, `SELECT key_id,state,enrol_by FROM cloud_servers WHERE id::text=$1`, sv.ID).Scan(&before.key, &before.state, &before.by); err == nil {
			_, err = m.DB.Exec(ctx, `UPDATE cloud_servers SET key_id=$2,state='booting',enrol_by=$3 WHERE id::text=$1`, sv.ID, key.KeyID, key.ExpiresAt)
		}
		if err != nil {
			m.revoke(ctx, key.KeyID)
			return in, undo, errors.New("Could not record the new key")
		}
		undo = func() {
			m.revoke(ctx, key.KeyID)
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE cloud_servers SET key_id=$2,state=$3,enrol_by=$4 WHERE id::text=$1 AND key_id=$5`, sv.ID, before.key, before.state, before.by, key.KeyID)
		}
	}
	return in, undo, nil
}

func (m *Module) revoke(ctx context.Context, key string) {
	if key != "" && m.RevokeKey != nil {
		_ = m.RevokeKey(context.WithoutCancel(ctx), key)
	}
}

// reconcileOnce follows a change that is never sent again: a snapshot is
// looked for by its operation; what cannot be seen at the provider ends as
// not confirmed.
func (m *Module) reconcileOnce(ctx context.Context, p Provider, o opRow, sv Server) {
	if o.sentAt != nil && m.now().Sub(*o.sentAt) < changeSettle {
		return
	}
	switch o.kind {
	case "snapshot":
		if r, found, err := m.findSnapshot(ctx, p, o.id, sv.ExternalID); err == nil && found {
			m.finish(ctx, o, "done", "", "", "Found snapshot "+r.ID+" after the answer was lost")
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_providers SET resources_at=NULL WHERE id::text=$1`, o.provider)
			return
		}
		if o.sentAt != nil && m.now().Sub(*o.sentAt) < recoveryWindow {
			return
		}
	case "rescue", "unrescue":
		if x, found, err := m.ownedForChange(ctx, p, sv); err == nil && found && o.kind == "rescue" && x.Rescue {
			m.changed(ctx, o, x)
			return
		}
	}
	m.finish(ctx, o, "failed", "", "The provider's answer did not arrive, and the change was not sent again. Look at the server", "")
	m.alert(ctx, "cloud-operation:"+o.id, "warning", "Changing cloud server "+sv.Name+" is not confirmed", "The provider's answer to "+strings.ToLower(changeLabel(o.kind, sv.Name, o.request["imageName"], "its connection"))+" did not arrive, and it was not sent again. Look at the server.")
}

// findSnapshot looks an operation's snapshot up at the provider: it names
// the operation and was taken of the server.
func (m *Module) findSnapshot(ctx context.Context, p Provider, op, server string) (Resource, bool, error) {
	list, err := p.Resources(ctx)
	if err != nil {
		return Resource{}, false, err
	}
	for _, r := range list {
		if r.Kind == "snapshot" && r.Tags[tagOp] == op && r.Attached == server {
			return r, true, nil
		}
	}
	return Resource{}, false, nil
}
